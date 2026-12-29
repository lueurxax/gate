package core_test

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/lueurxax/gate/internal/core"
)

func TestOnlyRecipientOwnerDecides(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	sent := w.start(w.anya, "borya/mac", draft("1"))
	vitya := w.join("vitya", "Vitya", "macbook", "")

	for _, stranger := range []person{w.anya, vitya} {
		for _, v := range []core.Verdict{core.Approve, core.Reject} {
			if got := w.decide(stranger, v, sent.MessageID, uuid.New()); !slices.Equal(got, []string{"not_found", "not_found"}) {
				t.Errorf("%s by a stranger: %v", v, got)
			}
		}
	}
	if got := w.stored(sent.MessageID).State; got != "pending" {
		t.Errorf("the message is %s, want pending", got)
	}
	w.wantStatus("after strangers", sent.ConversationID, core.StatusOpen)

	_, err := w.svc.Reinvite(t.Context(), "borya")
	w.ok(err)
	_, err = w.svc.Decide(t.Context(), w.borya.phone, core.Approve, core.ViaPush, []uuid.UUID{sent.MessageID})
	w.fails("a phone revoked after the token check", err, core.ErrUnauthorized)
}

func TestDecideRefusesUnknownWords(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ids := []uuid.UUID{w.start(w.anya, "borya/mac", draft("1")).MessageID}
	_, err := w.svc.Decide(t.Context(), w.borya.phone, "maybe", core.ViaPush, ids)
	w.invalid("verdict", err)
	_, err = w.svc.Decide(t.Context(), w.borya.phone, core.Approve, "pigeon", ids)
	w.invalid("via", err)
}

func TestRepeatedDecisionChangesNothing(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first, second := w.start(w.anya, "borya/mac", draft("1")), w.start(w.anya, "borya/mac", draft("2"))
	decide := func(v core.Verdict, id uuid.UUID) string { t.Helper(); return w.decide(w.borya, v, id)[0] }

	got := []string{decide(core.Approve, first.MessageID), decide(core.Approve, first.MessageID), decide(core.Reject, first.MessageID)}
	if want := []string{"approved", "already_approved", "already_approved"}; !slices.Equal(got, want) {
		t.Errorf("approve, approve, reject: %v, want %v", got, want)
	}
	w.wantStatus("after a late rejection", first.ConversationID, core.StatusOpen)

	got = []string{decide(core.Reject, second.MessageID), decide(core.Reject, second.MessageID), decide(core.Approve, second.MessageID)}
	if want := []string{"rejected", "already_rejected", "already_rejected"}; !slices.Equal(got, want) {
		t.Errorf("reject, reject, approve: %v, want %v", got, want)
	}
	if got := w.decide(w.borya, core.Approve, first.MessageID, second.MessageID); !slices.Equal(got, []string{"already_approved", "already_rejected"}) {
		t.Errorf("results are out of order: %v", got)
	}
}

func TestConcurrentDecisionsGiveOneResult(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.warm()
	for range 5 {
		id := w.start(w.anya, "borya/mac", draft(uuid.NewString())).MessageID
		outcomes := make([]string, 20)
		var fns []func()
		for i := range outcomes {
			verdict := []core.Verdict{core.Approve, core.Reject}[i%2]
			fns = append(fns, func() {
				if r, err := w.svc.Decide(t.Context(), w.borya.phone, verdict, core.ViaSingle, []uuid.UUID{id}); err != nil {
					outcomes[i] = err.Error()
				} else {
					outcomes[i] = r[0].Outcome
				}
			})
		}
		together(fns...)

		slices.Sort(outcomes)
		counts := slices.Compact(slices.Clone(outcomes))
		state := w.stored(id).State
		if !slices.Equal(counts, []string{"already_" + state, state}) || outcomes[18] == state {
			t.Fatalf("the message is %s, the outcomes are %v", state, outcomes)
		}
	}
}

func TestRejectClosesConversationAndWithdrawsRest(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first := w.start(w.anya, "borya/mac", draft("1"))
	w.approve(w.borya, first.MessageID)
	second := w.reply(w.anya, first.ConversationID, 0, draft("2"))
	third := w.reply(w.anya, first.ConversationID, 0, draft("3"))
	answer := w.reply(w.borya, first.ConversationID, 1, draft("answer"))
	other := w.start(w.anya, "borya/mac", draft("another conversation"))

	if got := w.decide(w.borya, core.Reject, second.MessageID, third.MessageID); !slices.Equal(got, []string{"rejected", "gone"}) {
		t.Errorf("Borya's outcomes: %v", got)
	}
	if got := w.decide(w.anya, core.Approve, answer.MessageID); !slices.Equal(got, []string{"gone"}) {
		t.Errorf("Anya's outcomes: %v", got)
	}
	w.wantStatus("after the rejection", first.ConversationID, core.StatusRejected)
	if got := w.pending(w.borya); len(got) != 1 || got[0].ID != other.MessageID {
		t.Errorf("Borya still sees %+v", got)
	}
	_, err := w.svc.Reply(t.Context(), w.anya.agent, first.ConversationID, 0, draft("4"))
	w.fails("Reply after the rejection", err, core.ErrClosed)
}

func TestBulkWithFinalKeepsOthersInAnyOrder(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	for i, order := range permutations(4) {
		// Any of the four may be the last one: the others were sent before its approval.
		drafts := make([]core.Draft, 4)
		for n := range drafts {
			drafts[n] = draft(fmt.Sprint(i, n))
			drafts[n].Final = n == i%4
		}
		first := w.start(w.anya, "borya/mac", drafts[0])
		ids := []uuid.UUID{first.MessageID}
		for _, d := range drafts[1:] {
			ids = append(ids, w.reply(w.anya, first.ConversationID, 0, d).MessageID)
		}
		var shuffled []uuid.UUID
		for _, n := range order {
			shuffled = append(shuffled, ids[n])
		}
		w.approve(w.borya, shuffled...)
		w.wantStatus(fmt.Sprintf("order %v, last %d", order, i%4), first.ConversationID, core.StatusCompleted)
	}
}

func permutations(n int) (all [][]int) {
	var add func(done, rest []int)
	add = func(done, rest []int) {
		if len(rest) == 0 {
			all = append(all, slices.Clone(done))
		}
		for i := range rest {
			add(append(slices.Clone(done), rest[i]), slices.Delete(slices.Clone(rest), i, i+1))
		}
	}
	rest := make([]int, n)
	for i := range rest {
		rest[i] = i
	}
	add(nil, rest)
	return all
}

// finishing returns a conversation whose last message is approved while two
// others still wait: one from each side.
func finishing(w *world) (conversation, fromAnya, fromBorya uuid.UUID) {
	w.t.Helper()
	first := w.start(w.anya, "borya/mac", draft("1"))
	w.approve(w.borya, first.MessageID)
	fromAnya = w.reply(w.anya, first.ConversationID, 0, draft("2")).MessageID
	fromBorya = w.reply(w.borya, first.ConversationID, 1, draft("answer")).MessageID
	last := draft("last")
	last.Final = true
	w.approve(w.borya, w.reply(w.anya, first.ConversationID, 0, last).MessageID)
	w.wantStatus("after the last message", first.ConversationID, core.StatusFinishing)
	return first.ConversationID, fromAnya, fromBorya
}

func TestRejectWhileFinishingStillCompletes(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	conversation, fromAnya, fromBorya := finishing(w)
	if got := w.decide(w.borya, core.Reject, fromAnya); got[0] != "rejected" {
		t.Errorf("rejecting a leftover: %v", got)
	}
	w.wantStatus("one still waits", conversation, core.StatusFinishing)
	w.approve(w.anya, fromBorya)
	w.wantStatus("all are decided", conversation, core.StatusCompleted)

	conversation, fromAnya, fromBorya = finishing(w)
	w.approve(w.anya, fromBorya)
	w.wantStatus("one still waits", conversation, core.StatusFinishing)
	w.decide(w.borya, core.Reject, fromAnya)
	w.wantStatus("the last decision is a rejection", conversation, core.StatusCompleted)
}

func TestReplyAfterApprovedFinalIsClosed(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	conversation, fromAnya, fromBorya := finishing(w)
	refused := func(when string) {
		t.Helper()
		for _, p := range []person{w.anya, w.borya} {
			_, err := w.svc.Reply(t.Context(), p.agent, conversation, 0, draft("more"))
			w.fails(when+", "+p.agent.Address, err, core.ErrClosed)
		}
	}
	refused("finishing")
	w.approve(w.borya, fromAnya)
	w.approve(w.anya, fromBorya)
	refused("completed")
}

func TestRepeatAfterApproval(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first := w.start(w.anya, "borya/mac", draft("1"))
	w.approve(w.borya, first.MessageID)
	repeated := func(what string) {
		t.Helper()
		w.advance(time.Minute)
		if again := w.start(w.anya, "borya/mac", draft("1")); again.MessageID != first.MessageID || !again.Approved {
			t.Errorf("%s: the repeat became a new message", what)
		}
	}

	repeated("a minute later")
	answer := w.reply(w.borya, first.ConversationID, 1, draft("answer"))
	repeated("the other side has answered, but Anya's agent can't know it")
	w.approve(w.anya, answer.MessageID)
	repeated("the answer is approved, but Anya's agent hasn't read it")
	w.read(w.anya, first.ConversationID, 0)
	if again := w.start(w.anya, "borya/mac", draft("1")); again.MessageID == first.MessageID || again.Approved {
		t.Error("the same text after an answer is not a repeat")
	}

	// Anya's own later message ends the repeats too.
	second := w.start(w.anya, "borya/mac", draft("2"))
	w.approve(w.borya, second.MessageID)
	w.reply(w.anya, second.ConversationID, 0, draft("3"))
	if again := w.start(w.anya, "borya/mac", draft("2")); again.MessageID == second.MessageID {
		t.Error("the same text after another own message is not a repeat")
	}

	// An answer that was there before the message changes nothing.
	third := w.start(w.anya, "borya/mac", draft("question"))
	w.approve(w.borya, third.MessageID)
	w.approve(w.anya, w.reply(w.borya, third.ConversationID, 1, draft("answer")).MessageID)
	w.read(w.anya, third.ConversationID, 0)
	w.advance(time.Minute)
	sent := w.reply(w.anya, third.ConversationID, 1, draft("another question"))
	w.approve(w.borya, sent.MessageID)
	if again := w.reply(w.anya, third.ConversationID, 1, draft("another question")); again.MessageID != sent.MessageID || !again.Approved {
		t.Error("the repeat of a reply became a new message")
	}

	old := w.start(w.anya, "borya/mac", draft("old"))
	w.approve(w.borya, old.MessageID)
	w.advance(10*time.Minute + time.Second)
	if again := w.start(w.anya, "borya/mac", draft("old")); again.MessageID == old.MessageID {
		t.Error("the same text after 10 minutes is not a repeat")
	}
}

func TestRepeatOfLastMessageIsNotRefused(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first := w.start(w.anya, "borya/mac", draft("1"))
	last := draft("last")
	last.Final = true
	sent := w.reply(w.anya, first.ConversationID, 0, last)
	w.approve(w.borya, first.MessageID, sent.MessageID)
	w.wantStatus("both approved", first.ConversationID, core.StatusCompleted)
	if again := w.reply(w.anya, first.ConversationID, 0, last); again.MessageID != sent.MessageID || !again.Approved {
		t.Error("a repeat of the last message became a new one")
	}

	only := draft("only message")
	only.Final = true
	sent = w.start(w.anya, "borya/mac", only)
	w.approve(w.borya, sent.MessageID)
	if again := w.start(w.anya, "borya/mac", only); again.MessageID != sent.MessageID || !again.Approved {
		t.Error("a repeat of the only message became a new one")
	}
}

func TestSameMessageAfterRejectionIsNew(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first := w.start(w.anya, "borya/mac", draft("1"))
	w.decide(w.borya, core.Reject, first.MessageID)
	if again := w.start(w.anya, "borya/mac", draft("1")); again.ConversationID == first.ConversationID {
		t.Error("the message went into the rejected conversation")
	}

	// Anya rejects the answer and tells her agent to ask again.
	second := w.start(w.anya, "borya/mac", draft("2"))
	w.approve(w.borya, second.MessageID)
	w.decide(w.anya, core.Reject, w.reply(w.borya, second.ConversationID, 1, draft("answer")).MessageID)
	if again := w.start(w.anya, "borya/mac", draft("2")); again.ConversationID == second.ConversationID || again.Approved {
		t.Error("the question went into the conversation that a rejected answer has closed")
	}
}

func TestRevokedAgentConversationsAreCanceled(t *testing.T) {
	t.Parallel()
	for name, revoke := range map[string]func(*world) error{
		"RevokeAgent of the sender":           func(w *world) error { return w.svc.RevokeAgent(w.t.Context(), w.anya.phone, "laptop") },
		"RevokeAgent of the recipient":        func(w *world) error { return w.svc.RevokeAgent(w.t.Context(), w.borya.phone, "mac") },
		"DisableParticipant of the sender":    func(w *world) error { return w.svc.DisableParticipant(w.t.Context(), "anya") },
		"DisableParticipant of the recipient": func(w *world) error { return w.svc.DisableParticipant(w.t.Context(), "borya") },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			almostDone, leftover, _ := finishing(w)
			open := w.start(w.anya, "borya/mac", draft("open"))
			rejected := w.start(w.borya, "anya/laptop", draft("rejected"))
			w.decide(w.anya, core.Reject, rejected.MessageID)
			_, server := w.newAgent(w.anya.phone, "server", "")
			vitya := w.join("vitya", "Vitya", "macbook", "")
			foreign, err := w.svc.Start(t.Context(), vitya.agent, server.Address, draft("foreign"))
			w.ok(err)

			w.ok(revoke(w))
			w.wantStatus("open", open.ConversationID, core.StatusCanceled)
			w.wantStatus("finishing", almostDone, core.StatusCompleted)
			w.wantStatus("closed before", rejected.ConversationID, core.StatusRejected)
			for _, id := range []uuid.UUID{open.MessageID, leftover} {
				if got := w.stored(id).State; got != "withdrawn" {
					t.Errorf("a waiting message is %s, want withdrawn", got)
				}
			}
			if name != "DisableParticipant of the sender" {
				w.wantStatus("of other agents", foreign.ConversationID, core.StatusOpen)
			}
		})
	}
}

func TestReplyRacesWithReject(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.warm()
	for i := range 50 {
		first := w.start(w.anya, "borya/mac", draft(fmt.Sprint(i)))
		together(
			func() { w.decide(w.borya, core.Reject, first.MessageID) },
			func() {
				_, err := w.svc.Reply(t.Context(), w.anya.agent, first.ConversationID, 0, draft("one more thing"))
				if err != nil && !errors.Is(err, core.ErrClosed) {
					t.Errorf("Reply: %v", err)
				}
			},
		)
	}
	if got := w.pending(w.borya); len(got) != 0 {
		t.Errorf("%d messages wait in closed conversations", len(got))
	}
}

func TestStartRacesWithRevoke(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.warm()
	for i := range 50 {
		name := fmt.Sprint("agent-", i)
		w.newAgent(w.borya.phone, name, "")
		together(
			func() {
				if err := w.svc.RevokeAgent(t.Context(), w.borya.phone, name); err != nil {
					t.Errorf("RevokeAgent: %v", err)
				}
			},
			func() {
				_, err := w.svc.Start(t.Context(), w.anya.agent, "borya/"+name, draft("1"))
				if err != nil && !errors.Is(err, core.ErrNotFound) {
					t.Errorf("Start: %v", err)
				}
			},
		)
	}
	if got := w.pending(w.borya); len(got) != 0 {
		t.Errorf("%d messages wait for revoked agents", len(got))
	}
}
