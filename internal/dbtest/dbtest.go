// Package dbtest gives every test a database of its own.
package dbtest

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/lueurxax/gate/internal/db"
)

const image = "postgres:18.7-alpine"

// New returns a pool on a fresh database with all migrations applied, and
// drops the database when the test ends. The server is TEST_DATABASE_URL or,
// if that is not set, one container per test process.
func New(t testing.TB) *pgxpool.Pool {
	t.Helper()
	srv, err := start()
	if err != nil {
		t.Fatalf("prepare PostgreSQL for tests: %v", err)
	}

	name := "gate_test_" + strings.ToLower(rand.Text())
	if _, err := srv.admin.Exec(t.Context(), "create database "+name+" template "+srv.template); err != nil {
		t.Fatalf("create a test database: %v", err)
	}
	pool, err := pgxpool.New(t.Context(), srv.url(name))
	if err != nil {
		t.Fatalf("connect to the test database: %v", err)
	}
	t.Cleanup(func() {
		pool.Close()
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute) // a busy computer may be slow
		defer cancel()
		if _, err := srv.admin.Exec(ctx, "drop database "+name+" with (force)"); err != nil {
			t.Errorf("drop the test database: %v", err)
		}
	})
	return pool
}

type server struct {
	base     url.URL
	admin    *pgxpool.Pool
	template string
}

func (s *server) url(database string) string {
	u := s.base
	u.Path = "/" + database
	q := u.Query()
	q.Set("pool_max_conns", "8") // many tests share the server
	u.RawQuery = q.Encode()
	return u.String()
}

var start = sync.OnceValues(func() (*server, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	address := os.Getenv("TEST_DATABASE_URL")
	if address == "" {
		c, err := postgres.Run(ctx, image,
			testcontainers.WithCmdArgs("-c", "synchronous_commit=off", "-c", "max_connections=300"),
			postgres.BasicWaitStrategies())
		if err != nil {
			return nil, err
		}
		if address, err = c.ConnectionString(ctx, "sslmode=disable"); err != nil {
			return nil, err
		}
	}
	base, err := url.Parse(address)
	if err != nil {
		return nil, fmt.Errorf("TEST_DATABASE_URL is not a URL")
	}

	s := &server{base: *base}
	if s.admin, err = pgxpool.New(ctx, address); err != nil {
		return nil, err
	}
	return s, s.prepareTemplate(ctx)
})

// prepareTemplate makes a database with the current schema that every test
// copies. Its name depends on the migrations, so test processes that share a
// server share the template too.
func (s *server) prepareTemplate(ctx context.Context) error {
	version, err := schemaVersion()
	if err != nil {
		return err
	}
	s.template = "gate_template_" + version

	conn, err := s.admin.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, "select pg_advisory_lock(hashtext($1))", s.template); err != nil {
		return err
	}
	defer func() { _, _ = conn.Exec(ctx, "select pg_advisory_unlock(hashtext($1))", s.template) }()

	// is_template is set last, so it means that the schema is complete.
	var ready bool
	err = conn.QueryRow(ctx, "select exists (select from pg_database where datname = $1 and datistemplate)", s.template).Scan(&ready)
	if err != nil || ready {
		return err
	}
	for _, sql := range []string{"drop database if exists " + s.template + " with (force)", "create database " + s.template} {
		if _, err := conn.Exec(ctx, sql); err != nil {
			return err
		}
	}
	pool, err := db.Open(ctx, s.url(s.template))
	if err != nil {
		return err
	}
	pool.Close()
	_, err = conn.Exec(ctx, "alter database "+s.template+" is_template true")
	return err
}

func schemaVersion() (string, error) {
	h := sha256.New()
	err := fs.WalkDir(db.Migrations, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(db.Migrations, path)
		_, _ = fmt.Fprintf(h, "%s\x00%s\x00", path, b)
		return err
	})
	return hex.EncodeToString(h.Sum(nil))[:12], err
}
