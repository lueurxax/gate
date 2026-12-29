package core_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lueurxax/gate/internal/core"
)

const apns = "apns"

// register gives gate a place to send the notifications of a phone to.
func (w *world) register(p core.Phone, token string) {
	w.t.Helper()
	w.ok(w.svc.SetPushToken(w.t.Context(), p, apns, token))
}

// due checks what has to be sent now.
func (w *world) due(when string, want ...core.Push) {
	w.t.Helper()
	got, err := w.svc.DuePushes(w.t.Context(), apns)
	w.ok(err)
	w.same(when, got, want)
}

func (w *world) same(when string, got, want []core.Push) {
	w.t.Helper()
	if !slices.EqualFunc(got, want, func(a, b core.Push) bool {
		return a.PhoneID == b.PhoneID && a.Token == b.Token && a.MessageID == b.MessageID && a.LoginAt.Equal(b.LoginAt)
	}) {
		w.t.Errorf("%s: due are %+v, want %+v", when, got, want)
	}
}

func about(p core.Phone, token string, sent core.Sent) core.Push {
	return core.Push{PhoneID: p.ID, Token: token, MessageID: sent.MessageID}
}

func TestPushIsDueUntilSent(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.register(w.anya.phone, "a")
	w.register(w.borya.phone, "b")
	first := about(w.borya.phone, "b", w.start(w.anya, "borya/mac", draft("1")))
	w.advance(time.Second)
	second := about(w.anya.phone, "a", w.start(w.borya, "anya/laptop", draft("2")))
	w.due("the older one goes first", first, second)
	w.due("nothing has been sent yet", first, second)

	w.ok(w.svc.PushSent(t.Context(), first))
	w.due("one has been sent", second)
	if other, err := w.svc.DuePushes(t.Context(), "fcm"); err != nil || len(other) != 0 {
		t.Errorf("another service gets %+v, %v", other, err)
	}
}

func TestDecidedMessageIsNotPushed(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.register(w.borya.phone, "b")
	push := func(sent core.Sent) core.Push {
		w.advance(time.Second)
		return about(w.borya.phone, "b", sent)
	}
	approved := w.start(w.anya, "borya/mac", draft("1"))
	first := push(approved)
	rejected := w.start(w.anya, "borya/mac", draft("2"))
	second := push(rejected)
	third := push(w.reply(w.anya, rejected.ConversationID, 0, draft("3"))) // the rejection withdraws it
	w.due("all wait for a decision", first, second, third)
	w.decide(w.borya, core.Approve, approved.MessageID)
	w.decide(w.borya, core.Reject, rejected.MessageID)
	w.due("nothing waits for a decision")
}

func TestOnlyLivePhoneIsPushed(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	sent := w.start(w.anya, "borya/mac", draft("1"))
	w.due("the phone hasn't said where to send")
	w.register(w.borya.phone, "old")
	w.due("now it has", about(w.borya.phone, "old", sent))

	code, err := w.svc.Reinvite(t.Context(), "borya")
	w.ok(err)
	w.due("the phone is revoked")
	w.fails("a revoked phone registers", w.svc.SetPushToken(t.Context(), w.borya.phone, apns, "x"), core.ErrUnauthorized)
	_, phone := w.login(code)
	w.due("the new phone hasn't said where to send")
	w.register(phone, "new")
	w.due("the message has waited for the new phone", about(phone, "new", sent))
}

func TestRepeatedMessageIsPushedOnce(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.register(w.borya.phone, "b")
	push := about(w.borya.phone, "b", w.start(w.anya, "borya/mac", draft("1")))
	w.start(w.anya, "borya/mac", draft("1")) // the agent didn't get the answer and sent it again
	w.due("one message", push)
	w.ok(w.svc.PushSent(t.Context(), push))
	w.start(w.anya, "borya/mac", draft("1"))
	w.due("the owner knows about it")
}

func TestOldPhonesLearnOfLogin(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	relogin := func() (core.Phone, time.Time) {
		code, err := w.svc.Reinvite(t.Context(), "anya")
		w.ok(err)
		_, phone := w.login(code)
		return phone, w.now
	}
	// delivered tells the server that a warning has arrived, and returns it.
	delivered := func(p core.Phone, token string, at time.Time) core.Push {
		push := core.Push{PhoneID: p.ID, Token: token, LoginAt: at}
		w.ok(w.svc.PushSent(t.Context(), push))
		return push
	}
	w.register(w.anya.phone, "1")
	w.register(w.borya.phone, "b") // has nothing to do with Anya's logins

	w.advance(time.Hour)
	second, at := relogin()
	w.register(second, "2")
	w.advance(time.Minute - time.Second)
	w.due("it may be the first phone again, it gets a minute to say so")
	w.advance(time.Second)
	push := core.Push{PhoneID: w.anya.phone.ID, Token: "1", LoginAt: at}
	w.due("a minute later", push)
	if other, err := w.svc.DuePushes(t.Context(), "fcm"); err != nil || len(other) != 0 {
		t.Errorf("another service gets %+v, %v", other, err)
	}
	w.ok(w.svc.PushSent(t.Context(), push))
	w.due("the first phone knows")

	_, at = relogin()
	w.advance(30 * time.Second)
	fourth, later := relogin()
	w.register(fourth, "4")
	message := about(fourth, "4", w.start(w.borya, "anya/laptop", draft("1")))
	w.advance(30 * time.Second)
	due, err := w.svc.DuePushes(t.Context(), apns)
	w.ok(err)
	want := []core.Push{delivered(w.anya.phone, "1", at), delivered(second, "2", at), message}
	slices.SortFunc(due[:min(2, len(due))], func(a, b core.Push) int { return strings.Compare(a.Token, b.Token) }) // equally old
	w.same("all phones before the third one, and then a newer message", due, want)
	w.ok(w.svc.PushSent(t.Context(), message))
	w.due("the fourth phone gets its minute too")
	w.advance(30 * time.Second)
	due, err = w.svc.DuePushes(t.Context(), apns)
	w.ok(err)
	slices.SortFunc(due, func(a, b core.Push) int { return strings.Compare(a.Token, b.Token) })
	w.same("the third login hasn't hidden the fourth", due, []core.Push{delivered(w.anya.phone, "1", later), delivered(second, "2", later)})
}

func TestSamePhoneIsNotWarned(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.register(w.borya.phone, "same")
	code, err := w.svc.Reinvite(t.Context(), "borya")
	w.ok(err)
	_, phone := w.login(code)
	w.register(phone, "same")
	w.advance(time.Hour)
	w.due("it is the phone that has signed in")
	w.due("a message comes once", about(phone, "same", w.start(w.anya, "borya/mac", draft("1"))))
}

func TestDeadTokenIsDropped(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.register(w.borya.phone, "dead")
	sent := w.start(w.anya, "borya/mac", draft("1"))
	dead := about(w.borya.phone, "dead", sent)
	w.ok(w.svc.DropPushToken(t.Context(), dead))
	w.due("there is no place to send to")

	w.register(w.borya.phone, "fresh")
	w.ok(w.svc.DropPushToken(t.Context(), dead)) // the answer about the old token came late
	w.due("the message has waited", about(w.borya.phone, "fresh", sent))
}

func TestPushTokenIsChecked(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	for _, token := range []string{"", strings.Repeat("a", 513), "a b", "a/b", "../a", "a?b", "a\n", "tøken"} {
		w.invalid(fmt.Sprintf("token %.10q", token), w.svc.SetPushToken(t.Context(), w.anya.phone, apns, token))
	}
	w.register(w.anya.phone, strings.Repeat("a", 512))
	w.register(w.anya.phone, "aZ09_:-")
}
