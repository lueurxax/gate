// Package db connects to PostgreSQL and keeps its schema up to date.
package db

import (
	"context"
	"embed"
	"fmt"
	"io/fs"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

//go:embed migrations/*.sql
var migrations embed.FS

// Migrations holds the SQL files that Open applies.
var Migrations, _ = fs.Sub(migrations, "migrations") // the path is fixed, so it can't fail

// Open connects to the database and applies the migrations it doesn't have yet.
func Open(ctx context.Context, url string) (*pgxpool.Pool, error) {
	config, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, fmt.Errorf("read the database address: %w", err)
	}
	// All changes wait for one lock (see core.Service), so a transaction whose
	// process froze must not stay open.
	config.ConnConfig.RuntimeParams["idle_in_transaction_session_timeout"] = "30s"
	if config.ConnConfig.ConnectTimeout == 0 { // not set in the address
		config.ConnConfig.ConnectTimeout = 5 * time.Second
	}
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return nil, fmt.Errorf("connect to the database: %w", err)
	}
	if err := migrate(ctx, pool); err != nil {
		pool.Close()
		return nil, fmt.Errorf("apply migrations: %w", err)
	}
	return pool, nil
}

func migrate(ctx context.Context, pool *pgxpool.Pool) error {
	conn := stdlib.OpenDBFromPool(pool)
	p, err := goose.NewProvider(goose.DialectPostgres, conn, Migrations)
	if err != nil {
		_ = conn.Close()
		return err
	}
	defer func() { _ = p.Close() }() // closes conn, the pool stays open
	has, knows, err := p.GetVersions(ctx)
	if err != nil {
		return err
	}
	if has > knows {
		return fmt.Errorf("the database has version %d, but this server knows only %d: start a newer server", has, knows)
	}
	_, err = p.Up(ctx)
	return err
}
