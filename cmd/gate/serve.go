package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/lueurxax/gate/internal/core"
	"github.com/lueurxax/gate/internal/push"
	"github.com/lueurxax/gate/internal/web"
)

const (
	sweepEvery = 5 * time.Minute
	stopWithin = 10 * time.Second // for the requests that are being served
)

func serve(ctx context.Context, getenv func(string) string, out io.Writer) error {
	server, err := publicURL(getenv("PUBLIC_URL"))
	if err != nil {
		return err
	}
	address := getenv("LISTEN_ADDR")
	if address == "" {
		address = ":8080"
	}
	rules, err := agentRules(getenv("RULES"))
	if err != nil {
		return err
	}
	log := slog.New(slog.NewJSONHandler(out, nil))
	apns, err := newAPNs(getenv)
	if err != nil {
		return err
	}

	pool, err := open(ctx, getenv)
	if err != nil {
		return err
	}
	defer pool.Close()
	svc := core.New(pool, core.Options{})

	stopping := make(chan struct{})
	config := web.Config{PublicURL: server, Log: log, Stopping: stopping, Rules: rules}
	if apns != nil {
		config.PushService = apns.Service()
	} else {
		log.Warn("phones get no notifications: there is no APNS_KEY")
	}
	h := &http.Server{
		Handler:           web.Handler(svc, pool, config),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       time.Minute,
		WriteTimeout:      2 * time.Minute, // a wait hangs for 45 seconds
		IdleTimeout:       2 * time.Minute,
		MaxHeaderBytes:    16 << 10, // net/http adds 4 KB to it
		ErrorLog:          slog.NewLogLogger(log.Handler(), slog.LevelWarn),
		// net/http would answer "OPTIONS *" by itself, past the limits of
		// web.Handler, and wait for a body.
		DisableGeneralOptionsHandler: true,
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return err
	}
	log.Info("listening", "address", listener.Addr().String(), "public_url", server)
	failed := make(chan error, 1)
	go func() { failed <- h.Serve(listener) }()

	var background sync.WaitGroup
	defer background.Wait() // before the pool closes
	background.Go(func() { sweep(ctx, svc, log) })
	if apns != nil {
		background.Go(func() { push.Run(ctx, svc, apns, log) })
	}

	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	log.Info("stopping")
	close(stopping) // agents that wait for an answer come back to the next process
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), stopWithin)
	defer cancel()
	return h.Shutdown(finish)
}

// sweep deletes old texts and links now and then, until ctx ends.
func sweep(ctx context.Context, svc *core.Service, log *slog.Logger) {
	timer := time.NewTicker(sweepEvery)
	defer timer.Stop()
	for {
		if err := svc.Sweep(ctx); err != nil && ctx.Err() == nil {
			log.Error("can't delete old data", "error", err)
		}
		select {
		case <-timer.C:
		case <-ctx.Done():
			return
		}
	}
}

// agentRules puts the rules of the server into one line and refuses what doesn't
// fit into the instructions: a program may cut off the end without a warning.
func agentRules(text string) (string, error) {
	text = strings.Join(strings.Fields(text), " ")
	if n := utf8.RuneCountInString(text); n > web.MaxRules {
		return "", fmt.Errorf("RULES has %d characters, and agents can get only %d", n, web.MaxRules)
	}
	return text, nil
}

// newAPNs returns nil if nothing is set: then gate works without notifications.
func newAPNs(getenv func(string) string) (*push.APNs, error) {
	values := map[string]string{}
	var missing []string
	for _, name := range []string{"APNS_KEY", "APNS_KEY_ID", "APNS_TEAM_ID", "APNS_TOPIC", "APNS_ENVIRONMENT"} {
		if values[name] = getenv(name); values[name] == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) == len(values) {
		return nil, nil
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("notifications also need %s", strings.Join(missing, ", "))
	}
	apns, err := push.NewAPNs(push.APNsConfig{
		Key: values["APNS_KEY"], KeyID: values["APNS_KEY_ID"], TeamID: values["APNS_TEAM_ID"],
		Topic: values["APNS_TOPIC"], Environment: values["APNS_ENVIRONMENT"],
	})
	if err != nil {
		return nil, fmt.Errorf("wrong APNS_* settings: %w", err)
	}
	return apns, nil
}

var hostPattern = regexp.MustCompile(`^[A-Za-z0-9.-]+(:\d+)?$`)

// publicURL checks the address that goes into the commands for agents. With
// http a proxy would answer with a redirect, which curl takes for success:
// then every wait would end at once, without any error.
func publicURL(address string) (string, error) {
	address = strings.TrimSuffix(address, "/")
	u, err := url.Parse(address)
	if err == nil && address == u.Scheme+"://"+u.Host && hostPattern.MatchString(u.Host) &&
		(u.Scheme == "https" || u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1")) {
		return address, nil
	}
	return "", errors.New("PUBLIC_URL must look like https://gate.example.com, without a path. http works only for localhost and 127.0.0.1")
}
