// Package core holds all the rules of gate: who may do what, and what reaches
// an agent and when. Every method is one transaction.
package core

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var (
	ErrUnauthorized = errors.New("unauthorized")
	ErrNotFound     = errors.New("not found")
	ErrTaken        = errors.New("already taken")
	ErrClosed       = errors.New("the conversation is closed")
)

// InvalidError tells the caller what is wrong with the request. Msg is safe to
// show, both to an agent and to a person.
type InvalidError struct{ Msg string }

func (e InvalidError) Error() string { return e.Msg }

type Options struct {
	Now func() time.Time // time.Now by default
}

type Service struct {
	pool *pgxpool.Pool
	now  func() time.Time
}

func New(pool *pgxpool.Pool, o Options) *Service {
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Service{pool: pool, now: o.Now}
}

const writeLock = 0x67617465 // "gate"

// write runs one change. Changes never overlap: each starts by taking the same
// lock, so it sees the result of all earlier ones, and what it has checked
// can't become wrong before it commits. For a few people this is fast enough.
func (s *Service) write(ctx context.Context, fn func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock($1)`, writeLock); err != nil {
			return err
		}
		return fn(tx)
	})
}

// read runs queries that all see the database at the same moment.
func (s *Service) read(ctx context.Context, fn func(pgx.Tx) error) error {
	return pgx.BeginTxFunc(ctx, s.pool, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, fn)
}
