package core_test

import (
	"testing"

	"github.com/google/uuid"

	"github.com/lueurxax/gate/internal/core"
)

func TestWaitFiresOnApprovalNotOnArrival(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first := w.start(w.anya, "borya/mac", plain("1"))
	w.wantWait("nothing yet", first.WaitSecret, core.WaitQuiet)
	w.approve(w.borya, first.MessageID)
	w.wantWait("the agent's own message is approved", first.WaitSecret, core.WaitQuiet)

	answer := w.reply(w.borya, first.ConversationID, 1, plain("2"))
	w.wantWait("the answer has arrived", first.WaitSecret, core.WaitQuiet)
	w.approve(w.anya, answer.MessageID)
	if r := w.wantWait("the answer is approved", first.WaitSecret, core.WaitNews); r.ConversationID != first.ConversationID || r.After != 0 {
		t.Errorf("the wait points to %+v", r)
	}
	w.wantWait("Borya has no news", answer.WaitSecret, core.WaitQuiet)
}

func TestWaitIssuedAfterEventFiresAtOnce(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first := w.start(w.anya, "borya/mac", plain("1"))
	w.approve(w.borya, first.MessageID)
	one := w.reply(w.borya, first.ConversationID, 1, plain("2"))
	two := w.reply(w.borya, first.ConversationID, 1, plain("3"))
	w.approve(w.anya, one.MessageID)

	read := w.read(w.anya, first.ConversationID, 0)
	w.wantWait("everything is read", read.WaitSecret, core.WaitQuiet)
	w.approve(w.anya, two.MessageID)
	if r := w.wantWait("the second message in a row", read.WaitSecret, core.WaitNews); r.After != 1 {
		t.Errorf("after=%d, want 1", r.After)
	}
}

func TestOtherSessionReadingDoesNotStopWait(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first := w.start(w.anya, "borya/mac", plain("1")) // session A
	w.approve(w.borya, first.MessageID)
	w.approve(w.anya, w.reply(w.borya, first.ConversationID, 1, plain("2")).MessageID)

	other := w.read(w.anya, first.ConversationID) // session B
	w.wantWait("session B has read everything", other.WaitSecret, core.WaitQuiet)
	w.wantWait("session A still waits for the answer", first.WaitSecret, core.WaitNews)

	stale := w.reply(w.anya, first.ConversationID, 0, plain("3")) // session A hasn't seen the answer
	w.wantWait("session A writes without the answer", stale.WaitSecret, core.WaitNews)
	fresh := w.reply(w.anya, first.ConversationID, 1, plain("4"))
	w.wantWait("session B writes knowing the answer", fresh.WaitSecret, core.WaitQuiet)
}

func TestWaitFiresOnRejectionWithoutDetails(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first := w.start(w.anya, "borya/mac", plain("1"))
	w.decide(w.borya, core.Reject, first.MessageID)
	r := w.wantWait("after the rejection", first.WaitSecret, core.WaitClosed)
	if r.ConversationID != first.ConversationID || r.After != 0 {
		t.Errorf("the wait points to %+v", r)
	}
	c := w.read(w.anya, first.ConversationID, r.After)
	w.wantMessages("what the sender learns", c.Messages, "me | s1 |  | rejected")
	if c.Status != core.StatusRejected || c.WaitSecret != "" {
		t.Errorf("status %s, wait link %q; want rejected and none", c.Status, c.WaitSecret)
	}
}

func TestWaitOutlivesFinishing(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first := w.start(w.anya, "borya/mac", plain("1"))
	last := w.reply(w.anya, first.ConversationID, 0, final(plain("2")))
	w.approve(w.borya, last.MessageID)
	read := w.read(w.anya, first.ConversationID)
	w.wantWait("one message still waits", read.WaitSecret, core.WaitQuiet)
	w.approve(w.borya, first.MessageID)
	w.wantWait("all are decided", read.WaitSecret, core.WaitClosed)
}

func TestLastMessageIsNewsForItsReader(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first := w.start(w.anya, "borya/mac", plain("1"))
	w.approve(w.borya, first.MessageID)
	w.approve(w.anya, w.reply(w.borya, first.ConversationID, 1, final(plain("2"))).MessageID)
	w.wantWait("the last answer closes the conversation", first.WaitSecret, core.WaitNews)
	c := w.read(w.anya, first.ConversationID, 0)
	w.wantMessages("Anya reads it", c.Messages, "borya/mac | s2 | b2 | approved")
	if c.Status != core.StatusCompleted || c.WaitSecret != "" {
		t.Errorf("status %s, wait link %q; want completed and none", c.Status, c.WaitSecret)
	}
}

func TestWaitSurvivesRestart(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first := w.start(w.anya, "borya/mac", plain("1"))
	w.approve(w.borya, first.MessageID)
	w.approve(w.anya, w.reply(w.borya, first.ConversationID, 1, plain("2")).MessageID)
	watch := w.watch(w.borya)
	w.approve(w.borya, w.start(w.anya, "borya/mac", plain("3")).MessageID)
	w.svc = core.New(w.pool, core.Options{})
	w.wantWait("a new process", first.WaitSecret, core.WaitNews)
	w.wantWait("a new process, a new conversation", watch, core.WaitNews)
}

func TestWaitOfRevokedAgentIsUnknown(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first := w.start(w.anya, "borya/mac", plain("1"))
	w.approve(w.borya, first.MessageID)
	link := w.read(w.borya, first.ConversationID).WaitSecret
	watch := w.watch(w.anya)
	w.ok(w.svc.RevokeAgent(t.Context(), w.anya.phone, "laptop"))
	w.wantWait("RevokeAgent", first.WaitSecret, core.WaitUnknown)
	w.wantWait("RevokeAgent, new conversations", watch, core.WaitUnknown)
	w.wantWait("the other side", link, core.WaitClosed)
	w.ok(w.svc.DisableParticipant(t.Context(), "borya"))
	w.wantWait("DisableParticipant", link, core.WaitUnknown)
	w.wantWait("a made-up link", "gtw_unknown", core.WaitUnknown)
	w.wantWait("a token instead of a link", w.anya.agentToken, core.WaitUnknown)
}

func TestWatchFiresWhenNewConversationIsApproved(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	_, desk := w.newAgent(w.borya.phone, "desk", "")
	watch, sender, otherAgent := w.watch(w.borya), w.watch(w.anya), w.watch(person{agent: desk})
	w.wantWait("nothing yet", watch, core.WaitQuiet)
	first := w.start(w.anya, "borya/mac", plain("1"))
	w.wantWait("the message has arrived", watch, core.WaitQuiet)
	w.approve(w.borya, first.MessageID)
	if r := w.wantWait("the message is approved", watch, core.WaitNews); r.ConversationID != uuid.Nil {
		t.Errorf("the wait points to %+v, want no conversation: several may be new", r)
	}
	w.wantWait("the same owner has another agent", otherAgent, core.WaitQuiet)

	w.approve(w.anya, w.reply(w.borya, first.ConversationID, 1, plain("2")).MessageID)
	w.wantWait("an answer is no new conversation", sender, core.WaitQuiet)
}

func TestWatchIsSilentAboutWhatIsInTheList(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	watch := w.watch(w.borya)
	first := w.start(w.anya, "borya/mac", plain("1"))
	second := w.reply(w.anya, first.ConversationID, 0, plain("2"))
	w.approve(w.borya, second.MessageID)
	w.wantWait("the second message is approved first", watch, core.WaitNews)

	watch = w.watch(w.borya)
	w.wantWait("the conversation is in the list, still unread", watch, core.WaitQuiet)
	w.approve(w.borya, first.MessageID)
	w.wantWait("one more message in it", watch, core.WaitQuiet)
	w.approve(w.borya, w.start(w.anya, "borya/mac", plain("3")).MessageID)
	w.wantWait("one more conversation", watch, core.WaitNews)
}

func TestWatchStopsWhenAnotherSessionHasRead(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	watch := w.watch(w.borya)
	one, two := w.start(w.anya, "borya/mac", plain("1")), w.start(w.anya, "borya/mac", plain("2"))
	w.approve(w.borya, one.MessageID, two.MessageID)
	w.read(w.borya, one.ConversationID)
	w.wantWait("one of two is read", watch, core.WaitNews)
	w.read(w.borya, two.ConversationID)
	w.wantWait("both are read", watch, core.WaitQuiet)
	w.approve(w.borya, w.start(w.anya, "borya/mac", plain("3")).MessageID)
	w.wantWait("the next one", watch, core.WaitNews)
}

func TestWatchFiresOnConversationThatIsOverAtOnce(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	watch := w.watch(w.borya)
	w.decide(w.borya, core.Reject, w.start(w.anya, "borya/mac", plain("1")).MessageID)
	w.wantWait("a rejected one", watch, core.WaitQuiet)
	over := w.start(w.anya, "borya/mac", final(plain("2")))
	w.approve(w.borya, over.MessageID)
	w.wantStatus("nothing more is needed", over.ConversationID, core.StatusCompleted)
	w.wantWait("the agent still has to read it", watch, core.WaitNews)
}
