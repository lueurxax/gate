// Command gate passes messages between the agents of different people. Every
// message waits until the owner of the agent that receives it approves it.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lueurxax/gate/internal/core"
	"github.com/lueurxax/gate/internal/db"
)

const usage = `gate: AI agents exchange messages, and their owners approve every message.

  gate serve                  start the server
  gate invite --name "Anya"   invite a new participant
  gate invite --for anya      invite a new phone; the old ones are signed out
  gate disable anya           disable a participant: phones, invites and agents
  gate stats                  show how much time approvals take

Environment:
  DATABASE_URL   address of PostgreSQL
  PUBLIC_URL     address for agents and phones, such as https://gate.example.com
  LISTEN_ADDR    address to listen on, :8080 by default
  RULES          what all agents on this server must keep to, up to 300 characters

For notifications on iPhones, set all five:
  APNS_KEY          contents of the file AuthKey_ID.p8 from Apple
  APNS_KEY_ID       ID of this key
  APNS_TEAM_ID      ID of your Apple Developer team
  APNS_TOPIC        bundle ID of the app, such as com.example.gate
  APNS_ENVIRONMENT  production or sandbox
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
}

var errUsage = errors.New("wrong usage")

// run executes one command and returns the exit code.
func run(ctx context.Context, args []string, getenv func(string) string, out, errs io.Writer) int {
	err := dispatch(ctx, args, getenv, out)
	if errors.Is(err, errUsage) {
		_, _ = fmt.Fprint(errs, usage)
		return 2
	}
	if err != nil {
		_, _ = fmt.Fprintln(errs, "gate:", err)
		return 1
	}
	return 0
}

func dispatch(ctx context.Context, args []string, getenv func(string) string, out io.Writer) error {
	if len(args) == 0 {
		return errUsage
	}
	// with runs a command that needs only the database.
	with := func(do func(*core.Service) error) error {
		pool, err := open(ctx, getenv)
		if err != nil {
			return err
		}
		defer pool.Close()
		return do(core.New(pool, core.Options{}))
	}
	command, rest := args[0], args[1:]
	switch {
	case command == "serve" && len(rest) == 0:
		return serve(ctx, getenv, out)
	case command == "invite":
		flags := flag.NewFlagSet("invite", flag.ContinueOnError)
		flags.SetOutput(io.Discard)
		name, slug := flags.String("name", "", ""), flags.String("for", "", "")
		if flags.Parse(rest) != nil || flags.NArg() > 0 || (*name == "") == (*slug == "") {
			return errUsage
		}
		server, err := publicURL(getenv("PUBLIC_URL"))
		if err != nil {
			return err
		}
		return with(func(svc *core.Service) error { return invite(ctx, svc, server, *name, *slug, out) })
	case command == "disable" && len(rest) == 1:
		return with(func(svc *core.Service) error { return disable(ctx, svc, rest[0], out) })
	case command == "stats" && len(rest) == 0:
		return with(func(svc *core.Service) error { return stats(ctx, svc, out) })
	}
	return errUsage
}

func open(ctx context.Context, getenv func(string) string) (*pgxpool.Pool, error) {
	address := getenv("DATABASE_URL")
	if address == "" {
		return nil, errors.New("DATABASE_URL is not set")
	}
	return db.Open(ctx, address)
}
