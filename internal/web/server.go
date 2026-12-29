// Package web is the HTTP side of gate: the phone API, MCP for agents and the
// one-time links. It reads requests, calls core and writes answers. The rules
// are all in core.
package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/time/rate"

	"github.com/lueurxax/gate/internal/core"
)

// MaxRules leaves room for the rest of the instructions, see instructionsFit in
// the tests.
const MaxRules = 300

type Config struct {
	PublicURL string // how agents reach the server, without a slash at the end
	Log       *slog.Logger

	// Rules are what the person who runs the server tells all agents, in one line
	// of up to MaxRules characters. They come before what an owner asks for.
	Rules string

	// PushService is how phones call the service that takes our notifications.
	// Empty if there is none.
	PushService string

	WaitFor  time.Duration   // how long one wait request hangs, 45 seconds by default
	WaitPoll time.Duration   // how often it looks for news, every 2 seconds by default
	Stopping <-chan struct{} // closed when the server is about to stop

	MaxOpen     int           // how many requests may be open at the same time, 500 by default
	MaxLogins   int           // how many of these may be logins, 100 by default
	LoginWithin time.Duration // how long the body of a login may take to arrive, 5 seconds by default

	Now func() time.Time // the clock for what is kept only in memory: the limits and the line. time.Now by default
}

type server struct {
	svc            *core.Service
	pool           *pgxpool.Pool
	config         Config
	phones, agents *limiter
	line           *line
}

// Handler returns everything that gate serves over HTTP.
func Handler(svc *core.Service, pool *pgxpool.Pool, c Config) http.Handler {
	if c.Log == nil {
		c.Log = slog.Default()
	}
	if c.WaitFor == 0 {
		// Some load balancers cut a connection that is silent for 50 seconds.
		// An agent must get an answer before that.
		c.WaitFor = 45 * time.Second
	}
	if c.WaitPoll == 0 {
		c.WaitPoll = 2 * time.Second
	}
	if c.MaxOpen == 0 {
		c.MaxOpen = 500
	}
	if c.MaxLogins == 0 {
		c.MaxLogins = 100
	}
	if c.LoginWithin == 0 {
		c.LoginWithin = 5 * time.Second
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	s := &server{
		svc: svc, pool: pool, config: c,
		phones: newLimiter(c.Now, 5, 20),
		// All sessions of a laptop share a token, and each spends four or five
		// requests just to connect.
		agents: newLimiter(c.Now, 5, 100),
		line:   newLine(c.Now),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("GET /readyz", s.ready)
	// A login is the only request that a stranger can keep open. With a limit of
	// its own it leaves room for the people who are signed in.
	mux.Handle("POST /api/v1/login", s.limited(c.MaxLogins, s.json(http.StatusOK, s.login)))
	mux.HandleFunc("GET /api/v1/pending", s.phone(http.StatusOK, s.listPending))
	mux.HandleFunc("GET /api/v1/pending/{id}", s.phone(http.StatusOK, s.showPending))
	mux.HandleFunc("POST /api/v1/decisions", s.phone(http.StatusOK, s.decide))
	mux.HandleFunc("GET /api/v1/agents", s.phone(http.StatusOK, s.listAgents))
	mux.HandleFunc("POST /api/v1/agents", s.phone(http.StatusCreated, s.createAgent))
	mux.HandleFunc("DELETE /api/v1/agents/{slug}", s.phone(http.StatusNoContent, s.revokeAgent))
	mux.HandleFunc("PUT /api/v1/push", s.phone(http.StatusNoContent, s.registerPush))
	mux.Handle("/mcp", s.mcp())
	mux.HandleFunc("GET /w/{secret}", s.wait)
	mux.HandleFunc("PUT /u/{secret}", s.upload)
	return s.logged(impatient(s.limited(c.MaxOpen, mux)))
}

func (s *server) ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.pool.Ping(ctx); err != nil {
		http.Error(w, "the database doesn't answer", http.StatusServiceUnavailable)
	}
}

// logged writes one line per request. It names the route and never the path:
// some paths are secrets.
func (s *server) logged(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		began := time.Now()
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		seen := &recorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(seen, r)

		level := slog.LevelInfo
		quiet := r.Pattern == "GET /w/{secret}" && seen.status == http.StatusServiceUnavailable
		if quiet || r.Pattern == "GET /healthz" || r.Pattern == "GET /readyz" {
			level = slog.LevelDebug // these come around the clock and say nothing
		}
		s.config.Log.LogAttrs(context.WithoutCancel(r.Context()), level, "request",
			slog.String("route", route(r)), slog.Int("status", seen.status), slog.Duration("took", time.Since(began)))
	})
}

// broken logs an error that is ours. When the client has gone, everything it
// asked for ends with an error, and nothing is broken.
func (s *server) broken(ctx context.Context, what string, details ...any) {
	if ctx.Err() == nil {
		s.config.Log.Error(what, details...)
	}
}

func route(r *http.Request) string {
	if r.Pattern == "" || r.Pattern == "/" {
		return "unknown"
	}
	return r.Pattern
}

type recorder struct {
	http.ResponseWriter
	status int
}

func (r *recorder) WriteHeader(status int) {
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

// Unwrap lets http.ResponseController reach the real writer.
func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

var (
	errBadRequest = errors.New("the request can't be read")
	errTooSlow    = errors.New("the request takes too long")
	errTooMany    = errors.New("too many requests")
	errBusy       = errors.New("too many requests are open")
)

// json turns a function into a handler that answers with JSON.
func (s *server) json(status int, fn func(http.ResponseWriter, *http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := fn(w, r)
		switch {
		case err != nil:
			s.fail(w, r, err)
		case status == http.StatusNoContent:
			w.WriteHeader(status)
		default:
			writeJSON(w, status, body)
		}
	}
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(body) // fails only when the client has gone
}

// fail explains an error to the person who holds the phone.
func (s *server) fail(w http.ResponseWriter, r *http.Request, err error) {
	// net/http cancels a request whose body is too slow, but its client is still there.
	if r.Context().Err() != nil && !errors.Is(err, errTooSlow) {
		w.WriteHeader(499) // the client has gone, only the log will see this
		return
	}
	status, code, message := http.StatusInternalServerError, "internal", "Something went wrong on the server. Try again."
	invalid, isInvalid := errors.AsType[core.InvalidError](err)
	_, isTooLarge := errors.AsType[*http.MaxBytesError](err)
	switch {
	case isInvalid:
		status, code, message = http.StatusUnprocessableEntity, "invalid", invalid.Msg
	case isTooLarge:
		status, code, message = http.StatusRequestEntityTooLarge, "too_large", "The request is too large."
	case errors.Is(err, errBadRequest):
		status, code, message = http.StatusBadRequest, "bad_request", "The request can't be read."
	case errors.Is(err, errTooSlow):
		status, code, message = http.StatusRequestTimeout, "timeout", "The request took too long. Try again."
	case errors.Is(err, errTooMany):
		w.Header().Set("Retry-After", "10")
		status, code, message = http.StatusTooManyRequests, "rate_limited", "Too many requests. Wait a moment."
	case errors.Is(err, errBusy):
		w.Header().Set("Retry-After", "10")
		status, code, message = http.StatusServiceUnavailable, "busy", "The server is busy. Wait a moment."
	case errors.Is(err, core.ErrUnauthorized):
		status, code, message = http.StatusUnauthorized, "unauthorized", "This login no longer works. Ask for a new invite."
	case errors.Is(err, core.ErrNotFound):
		status, code, message = http.StatusNotFound, "not_found", "Not found. It may have been decided or deleted already."
	case errors.Is(err, core.ErrTaken):
		status, code, message = http.StatusConflict, "taken", "This name is already taken."
	default:
		s.broken(r.Context(), "a request failed", "route", route(r), "error", err)
	}
	writeJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": message}})
}

const maxRequest = 64 << 10

// readJSON reads the body to its end, so that the connection stays usable.
func readJSON(w http.ResponseWriter, r *http.Request, v any) error {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxRequest))
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return err
	}
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return errTooSlow
	}
	if err != nil || json.Unmarshal(body, v) != nil {
		return errBadRequest
	}
	return nil
}

func bearer(r *http.Request) string {
	scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
	if !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	return strings.TrimSpace(token)
}

// limiter gives every key its own allowance of requests.
type limiter struct {
	now   func() time.Time
	limit rate.Limit
	burst int

	mu   sync.Mutex
	keys map[string]*rate.Limiter
}

func newLimiter(now func() time.Time, limit rate.Limit, burst int) *limiter {
	return &limiter{now: now, limit: limit, burst: burst, keys: map[string]*rate.Limiter{}}
}

func (l *limiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	one, ok := l.keys[key]
	if !ok {
		if len(l.keys) >= 1000 { // forget those that have been quiet for long enough
			maps.DeleteFunc(l.keys, func(_ string, old *rate.Limiter) bool { return old.TokensAt(now) >= float64(l.burst) })
		}
		one = rate.NewLimiter(l.limit, l.burst)
		l.keys[key] = one
	}
	return one.AllowN(now, 1)
}
