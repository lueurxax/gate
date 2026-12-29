package db_test

import (
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/pressly/goose/v3"

	"github.com/lueurxax/gate/internal/db"
	"github.com/lueurxax/gate/internal/dbtest"
)

func TestOpenAppliesMigrationsTwice(t *testing.T) {
	first := dbtest.New(t) // migrations are already applied here
	if _, err := first.Exec(t.Context(), `insert into participants (slug, name, created_at) values ('bjorn', 'Bjørn', now())`); err != nil {
		t.Fatal(err)
	}

	second, err := db.Open(t.Context(), first.Config().ConnString())
	if err != nil {
		t.Fatalf("second Open: %v", err)
	}
	defer second.Close()

	var name string
	if err := second.QueryRow(t.Context(), `select name from participants where slug = 'bjorn'`).Scan(&name); err != nil || name != "Bjørn" {
		t.Errorf("data after the second Open: %q, %v", name, err)
	}
}

// An older server may be started by mistake after an update. It must not work
// with a database it doesn't understand.
func TestOpenRefusesNewerDatabase(t *testing.T) {
	pool := dbtest.New(t)
	if _, err := pool.Exec(t.Context(), `
		insert into participants (slug, name, created_at) values ('anya', 'Anya', now());
		insert into goose_db_version (version_id, is_applied) values (99999, true)`); err != nil {
		t.Fatal(err)
	}
	files, err := fs.Glob(db.Migrations, "*.sql")
	if err != nil {
		t.Fatal(err)
	}
	known, err := goose.NumericComponent(files[len(files)-1])
	if err != nil {
		t.Fatal(err)
	}

	opened, err := db.Open(t.Context(), pool.Config().ConnString())
	if err == nil {
		opened.Close()
		t.Fatal("the server works with a database that is newer")
	}
	for _, version := range []int64{99999, known} {
		if !regexp.MustCompile(fmt.Sprintf(`\b%d\b`, version)).MatchString(err.Error()) {
			t.Errorf("the error doesn't name version %d: %v", version, err)
		}
	}
	var name string
	if err := pool.QueryRow(t.Context(), `select name from participants`).Scan(&name); err != nil || name != "Anya" {
		t.Errorf("data after the refusal: %q, %v", name, err)
	}
}

// Without a limit a server whose database is gone hangs in silence.
func TestConnectTimeoutHasDefault(t *testing.T) {
	address := dbtest.New(t).Config().ConnString()
	for setting, want := range map[string]time.Duration{"": 5 * time.Second, "&connect_timeout=7": 7 * time.Second} {
		pool, err := db.Open(t.Context(), address+setting)
		if err != nil {
			t.Fatal(err)
		}
		if got := pool.Config().ConnConfig.ConnectTimeout; got != want {
			t.Errorf("with %q: %s, want %s", setting, got, want)
		}
		pool.Close()
	}
}

// All changes wait for one lock. A process that froze inside a transaction must
// not hold it until somebody restarts the database.
func TestAbandonedTransactionIsEnded(t *testing.T) {
	pool, err := db.Open(t.Context(), dbtest.New(t).Config().ConnString())
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var limit string
	if err := pool.QueryRow(t.Context(), `show idle_in_transaction_session_timeout`).Scan(&limit); err != nil || limit == "0" {
		t.Errorf("limit for an idle transaction: %q, %v", limit, err)
	}
}

func TestStatesAreRestricted(t *testing.T) {
	pool := dbtest.New(t)
	_, err := pool.Exec(t.Context(), `
		with p as (insert into participants (slug, name, created_at) values ('anya', 'Anya', now()) returning id),
		a as (insert into agents (participant_id, slug, description, secret_hash, created_at)
			select id, 'laptop', '', 'a', now() from p returning id),
		b as (insert into agents (participant_id, slug, description, secret_hash, created_at)
			select id, 'server', '', 'b', now() from p returning id)
		select 1`)
	if err != nil {
		t.Fatal(err)
	}

	const conversation = `insert into conversations (from_agent_id, to_agent_id, status, created_at, last_activity_at, closed_at)
		select a.id, b.id, $1, now(), now(), $2 from agents a, agents b where a.slug = 'laptop' and b.slug = 'server'`
	if _, err := pool.Exec(t.Context(), conversation, "open", nil); err != nil {
		t.Fatalf("a known status is refused: %v", err)
	}
	wantCheckViolation(t, "conversation status", func() error {
		_, err := pool.Exec(t.Context(), conversation, "paused", time.Now())
		return err
	})

	const message = `insert into messages (conversation_id, seq, sender_id, recipient_id, summary, body, body_size, final, state, created_at)
		select id, $1, from_agent_id, to_agent_id, 's', 'b', 1, false, $2, now() from conversations`
	if _, err := pool.Exec(t.Context(), message, 1, "pending"); err != nil {
		t.Fatalf("a known state is refused: %v", err)
	}
	wantCheckViolation(t, "message state", func() error {
		_, err := pool.Exec(t.Context(), message, 2, "read")
		return err
	})
}

func wantCheckViolation(t *testing.T, what string, insert func() error) {
	t.Helper()
	var pgErr *pgconn.PgError
	if err := insert(); !errors.As(err, &pgErr) || pgErr.Code != "23514" {
		t.Errorf("unknown %s: got %v, want a check violation", what, err)
	}
}
