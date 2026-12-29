package push_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/lueurxax/gate/internal/core"
	"github.com/lueurxax/gate/internal/dbtest"
	"github.com/lueurxax/gate/internal/push"
)

// world is a server where Anya's agent writes to Borya's, and Borya's phone
// takes notifications from Apple.
type world struct {
	t     *testing.T
	svc   *core.Service
	apple *apple
	down  atomic.Bool // there is no connection to Apple
	push  *push.APNs
	log   bytes.Buffer

	anya  core.Agent
	borya core.Phone
	sent  int
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{t: t, svc: core.New(dbtest.New(t), core.Options{}), apple: newApple(t)}
	w.push = newAPNs(t, func(c *push.APNsConfig) {
		c.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
			if w.down.Load() {
				return nil, errors.New("no route to host")
			}
			return w.apple.RoundTrip(r)
		})
	})
	_, w.anya = w.join("anya", "laptop")
	w.borya, _ = w.join("borya", "mac")
	w.register()
	return w
}

func (w *world) join(slug, agent string) (core.Phone, core.Agent) {
	w.t.Helper()
	ctx := w.t.Context()
	code, err := w.svc.CreateParticipant(ctx, slug, slug)
	w.ok(err)
	token, _, err := w.svc.Login(ctx, code, "ios")
	w.ok(err)
	phone, err := w.svc.AuthPhone(ctx, token)
	w.ok(err)
	token, err = w.svc.CreateAgent(ctx, phone, agent, "")
	w.ok(err)
	a, err := w.svc.AuthAgent(ctx, token)
	w.ok(err)
	return phone, a
}

func (w *world) ok(err error) {
	w.t.Helper()
	if err != nil {
		w.t.Fatalf("unexpected error: %v", err)
	}
}

func (w *world) register() {
	w.t.Helper()
	w.ok(w.svc.SetPushToken(w.t.Context(), w.borya, w.push.Service(), phoneToken))
}

func (w *world) message() uuid.UUID {
	w.t.Helper()
	w.sent++
	text := fmt.Sprintf("summary %d", w.sent)
	sent, err := w.svc.Start(w.t.Context(), w.anya, "borya/mac", core.Draft{Summary: text, Body: text})
	w.ok(err)
	return sent.MessageID
}

// deliver runs one round and returns when to look again and which messages
// Apple was asked to deliver.
func (w *world) deliver() (next time.Duration, asked []string) {
	w.t.Helper()
	next = push.Deliver(w.t.Context(), w.svc, w.push, slog.New(slog.NewTextHandler(&w.log, nil)))
	for _, r := range w.apple.received() {
		asked = append(asked, r.header.Get("Apns-Collapse-Id"))
	}
	return next, asked
}

func (w *world) due() int {
	w.t.Helper()
	due, err := w.svc.DuePushes(w.t.Context(), w.push.Service())
	w.ok(err)
	return len(due)
}

func TestAPNsAnswers(t *testing.T) {
	t.Parallel()
	const (
		sent    = "sent"
		dropped = "the phone is forgotten"
		waits   = "waits"
	)
	w := newWorld(t)
	w.message()
	for _, c := range []struct {
		status int
		reason string
		next   time.Duration
		result string
	}{
		{410, "Unregistered", 2 * time.Second, dropped},
		{410, "ExpiredToken", 2 * time.Second, dropped},
		{400, "BadDeviceToken", 2 * time.Second, dropped},
		{400, "DeviceTokenNotForTopic", 2 * time.Second, dropped},
		{429, "TooManyRequests", time.Minute, waits},
		{0, "no route to host", time.Minute, waits},
		{400, "BadTopic", 15 * time.Minute, waits},
		{403, "InvalidProviderToken", 15 * time.Minute, waits},
		{500, "InternalServerError", 15 * time.Minute, waits},
		{503, "Shutdown", 15 * time.Minute, waits},
		{200, "", 2 * time.Second, sent},
	} {
		w.register()
		w.message()
		w.log.Reset()
		w.down.Store(c.status == 0)
		w.apple.answers(max(c.status, 200), c.reason)
		before := w.due()

		next, asked := w.deliver()
		result := waits
		switch left := w.due(); {
		case left == 0 && len(asked) == before:
			result = sent
		case left == 0 && len(asked) == 1: // Apple asks not to repeat a dead token
			result = dropped
			w.register()
			if w.due() != before {
				t.Errorf("%d %s: messages are lost together with the token", c.status, c.reason)
			}
		case left != before || len(asked) > 1:
			result = fmt.Sprintf("%d of %d left, Apple was asked %d times", left, before, len(asked))
		}
		if next != c.next || result != c.result {
			t.Errorf("%d %s: %s, look again in %s; want: %s, %s", c.status, c.reason, result, next, c.result, c.next)
		}
		if log := w.log.String(); !strings.Contains(log, c.reason) || strings.Contains(log, phoneToken) || (c.result == sent) != (log == "") {
			t.Errorf("%d %s: the log must have the reason and not the token:\n%s", c.status, c.reason, log)
		}
	}
}

func TestDeliverSurvivesOutage(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	waiting, decided := w.message(), w.message()
	w.down.Store(true)
	if next, _ := w.deliver(); next != time.Minute || w.due() != 2 {
		t.Errorf("without a connection: look again in %s, %d messages wait; want a minute and 2", next, w.due())
	}

	_, err := w.svc.Decide(t.Context(), w.borya, core.Approve, core.ViaBulk, []uuid.UUID{decided})
	w.ok(err)
	w.down.Store(false)
	for round, want := range []string{waiting.String(), ""} {
		if next, asked := w.deliver(); next != 2*time.Second || strings.Join(asked, " ") != want {
			t.Errorf("round %d after the outage: notified about %q, look again in %s; want %q and 2 seconds", round+1, asked, next, want)
		}
	}
}

func TestDeliverSurvivesBrokenDatabase(t *testing.T) {
	t.Parallel()
	pool := dbtest.New(t)
	svc := core.New(pool, core.Options{})
	pool.Close()
	var log bytes.Buffer
	server := newApple(t)
	sender := newAPNs(t, func(c *push.APNsConfig) { c.Transport = server })
	if next := push.Deliver(t.Context(), svc, sender, slog.New(slog.NewTextHandler(&log, nil))); next != time.Minute || !strings.Contains(log.String(), "closed pool") {
		t.Errorf("look again in %s, want a minute; the log:\n%s", next, &log)
	}
}

func TestRunKeepsLooking(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	var log bytes.Buffer
	stopped := make(chan struct{})
	first := w.message()
	go func() {
		defer close(stopped)
		push.Run(ctx, w.svc, w.push, slog.New(slog.NewTextHandler(&log, nil)))
	}()
	arrives := func(message uuid.UUID) {
		t.Helper()
		for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(20 * time.Millisecond) {
			if got := w.apple.received(); len(got) > 0 {
				if about := got[0].header.Get("Apns-Collapse-Id"); len(got) != 1 || about != message.String() {
					t.Errorf("%d notifications, the first about %s, want one about %s", len(got), about, message)
				}
				return
			}
			if time.Now().After(deadline) {
				t.Fatal("no notification")
			}
		}
	}
	arrives(first)
	arrives(w.message())

	stop()
	select {
	case <-stopped:
	case <-time.After(20 * time.Second):
		t.Fatal("Run goes on")
	}
	push.Run(ctx, w.svc, w.push, slog.New(slog.NewTextHandler(&log, nil))) // stopped in the middle of its work
	if log.Len() > 0 {
		t.Errorf("stopping is not an error:\n%s", &log)
	}
}
