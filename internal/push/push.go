// Package push tells people on their phones that something needs them.
package push

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/lueurxax/gate/internal/core"
)

// How soon to look at the queue again.
const (
	usual        = 2 * time.Second
	afterFailure = time.Minute
	// Apple asks for this after a 5xx. Everything else it refuses is a mistake
	// in our settings, and that doesn't go away sooner either.
	afterRefusal = 15 * time.Minute
)

// Sender delivers notifications through one service. Android needs another one.
type Sender interface {
	Service() string // the word that phones send to PUT /api/v1/push
	Send(ctx context.Context, p core.Push) error
}

// ErrDeadToken says that this token will never work again. The phone sends a
// new one when the app starts.
var ErrDeadToken = errors.New("the phone no longer takes notifications with this token")

// RefusedError is an answer of the service that is not about the phone.
type RefusedError struct {
	Status int
	Reason string
}

func (e RefusedError) Error() string {
	return fmt.Sprintf("the service answered %d %s", e.Status, e.Reason)
}

// Run delivers notifications until ctx ends.
func Run(ctx context.Context, svc *core.Service, s Sender, log *slog.Logger) {
	for {
		next := Deliver(ctx, svc, s, log)
		select {
		case <-time.After(next):
		case <-ctx.Done():
			return
		}
	}
}

// Deliver sends everything that is due and says when to look again. Before
// each notification it reads the queue anew: what the owner has decided in the
// meantime is not in it anymore.
func Deliver(ctx context.Context, svc *core.Service, s Sender, log *slog.Logger) (next time.Duration) {
	for {
		due, err := svc.DuePushes(ctx, s.Service())
		if err == nil && len(due) == 0 {
			return usual
		}
		if err == nil {
			err = deliver(ctx, svc, s, log, due[0])
		}
		if err == nil {
			continue
		}
		if ctx.Err() == nil { // otherwise the server is stopping
			log.Error("notifications don't go out", "service", s.Service(), "error", err)
		}
		if refused, ok := errors.AsType[RefusedError](err); ok && refused.Status != http.StatusTooManyRequests {
			return afterRefusal
		}
		return afterFailure
	}
}

func deliver(ctx context.Context, svc *core.Service, s Sender, log *slog.Logger, p core.Push) error {
	err := s.Send(ctx, p)
	if errors.Is(err, ErrDeadToken) {
		log.Warn("a phone gets no notifications until its app is opened", "phone", p.PhoneID, "error", err)
		return svc.DropPushToken(ctx, p)
	}
	if err != nil {
		return err
	}
	return svc.PushSent(ctx, p)
}
