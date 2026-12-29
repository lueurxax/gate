package core_test

import (
	"math"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/lueurxax/gate/internal/core"
)

func TestStatsMatchScenario(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	empty, err := w.svc.Stats(t.Context())
	w.ok(err)
	if want := (core.Stats{ByVia: map[core.Via]int{}}); !reflect.DeepEqual(empty, want) {
		t.Errorf("without messages: %+v", empty)
	}

	began := w.now
	at := func(minute int) { w.now = began.Add(time.Duration(minute) * time.Minute) }
	decide := func(p person, v core.Verdict, via core.Via, id uuid.UUID) {
		t.Helper()
		_, err := w.svc.Decide(t.Context(), p.phone, v, via, []uuid.UUID{id})
		w.ok(err)
	}

	first := w.start(w.anya, "borya/mac", plain("1"))
	w.start(w.anya, "borya/mac", plain("nobody decides"))
	refused := w.start(w.anya, "borya/mac", plain("refused"))
	at(4)
	decide(w.borya, core.Reject, core.ViaPush, refused.MessageID)
	at(10)
	decide(w.borya, core.Approve, core.ViaSingle, first.MessageID)
	// Two messages wait at once: 20 to 50 and 30 to 40.
	at(20)
	answer := w.reply(w.borya, first.ConversationID, 1, plain("2"))
	at(30)
	extra := w.reply(w.anya, first.ConversationID, 0, plain("3"))
	at(40)
	decide(w.borya, core.Approve, core.ViaPush, extra.MessageID)
	at(50)
	decide(w.anya, core.Approve, core.ViaBulk, answer.MessageID)
	at(60)
	last := w.reply(w.anya, first.ConversationID, 1, final(plain("4")))
	at(70)
	decide(w.borya, core.Approve, core.ViaBulk, last.MessageID)

	broken := w.start(w.borya, "anya/laptop", plain("5"))
	at(71)
	decide(w.anya, core.Approve, core.ViaSingle, broken.MessageID)
	reply := w.reply(w.anya, broken.ConversationID, 1, plain("6"))
	at(73)
	decide(w.borya, core.Reject, core.ViaSingle, reply.MessageID)
	w.advance(30 * day)
	w.sweep() // one conversation expires, all texts are gone

	got, err := w.svc.Stats(t.Context())
	w.ok(err)
	if math.Abs(got.WaitingShare-50.0/70) > 1e-9 {
		t.Errorf("WaitingShare = %v, want 50 of 70 minutes", got.WaitingShare)
	}
	got.WaitingShare = 0
	want := core.Stats{
		Conversations: 4, Messages: 8,
		MedianDecision: 10 * time.Minute, // of 1, 2, 4, 10, 10, 10, 30
		ByVia:          map[core.Via]int{core.ViaPush: 2, core.ViaSingle: 3, core.ViaBulk: 2},
		FirstRejected:  1, FirstDecided: 3, LaterRejected: 1, LaterDecided: 4,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Stats =\n%+v, want\n%+v", got, want)
	}
}
