package core_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/lueurxax/gate/internal/core"
)

func TestPendingContentIsInvisibleToAgent(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	sent := w.start(w.anya, "borya/mac", plain("1"))
	hidden := func(when string, waiting int) {
		t.Helper()
		if got := w.inbox(w.borya); len(got.Conversations) != 0 || got.WaitingForOwner != waiting {
			t.Errorf("%s: Borya's agent sees %+v, want only the number %d", when, got, waiting)
		}
		_, err := w.svc.Read(t.Context(), w.borya.agent, sent.ConversationID, nil)
		w.fails(when+": Read", err, core.ErrNotFound)
	}
	hidden("before the decision", 1)
	w.decide(w.borya, core.Reject, sent.MessageID)
	hidden("after a rejection", 0)

	// An answer that waits changes nothing for the other side but the number.
	first := w.start(w.anya, "borya/mac", plain("2"))
	w.approve(w.borya, first.MessageID)
	read, inbox := w.read(w.anya, first.ConversationID), w.inbox(w.anya)
	w.advance(time.Hour)
	w.reply(w.borya, first.ConversationID, 1, plain("3"))
	readNow, inboxNow := w.read(w.anya, first.ConversationID), w.inbox(w.anya)
	if inbox.WaitingForOwner != 0 || inboxNow.WaitingForOwner != 1 || readNow.WaitingForOwner != 1 {
		t.Errorf("waiting for Anya: %d, then %d and %d", inbox.WaitingForOwner, inboxNow.WaitingForOwner, readNow.WaitingForOwner)
	}
	if !slices.Equal(inbox.Conversations, inboxNow.Conversations) {
		t.Errorf("the inbox has changed from %+v to %+v", inbox.Conversations, inboxNow.Conversations)
	}
	if !slices.Equal(read.Messages, readNow.Messages) || read.Cursor != readNow.Cursor || read.Status != readNow.Status {
		t.Errorf("the conversation has changed from %+v to %+v", read, readNow)
	}
}

func TestSenderSeesOwnPendingMessage(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	sent := w.start(w.anya, "borya/mac", plain("1"))
	c := w.read(w.anya, sent.ConversationID)
	w.wantMessages("before the decision", c.Messages, "me | s1 | b1 | pending")
	if c.With != "borya/mac" || c.Status != core.StatusOpen || c.ID != sent.ConversationID || c.Cursor != 0 {
		t.Errorf("Read = %+v", c)
	}
	w.approve(w.borya, sent.MessageID)
	w.wantMessages("after the approval", w.read(w.anya, sent.ConversationID).Messages, "me | s1 | b1 | approved")
	w.read(w.borya, sent.ConversationID)
	w.wantMessages("after reading", w.read(w.anya, sent.ConversationID).Messages, "me | s1 | b1 | read")
}

func TestReadWithoutAfterGivesWholeConversation(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first := w.start(w.anya, "borya/mac", plain("1"))
	w.approve(w.borya, first.MessageID)
	answer := w.reply(w.borya, first.ConversationID, 1, plain("2"))
	w.reply(w.borya, first.ConversationID, 1, plain("3"))
	w.approve(w.anya, answer.MessageID)
	w.reply(w.anya, first.ConversationID, 1, final(plain("4")))

	for range 2 { // a new session sees the same
		c := w.read(w.anya, first.ConversationID)
		w.wantMessages("Anya", c.Messages[:1], "me | s1 | b1 | approved")
		if len(c.Messages) != 3 || c.Messages[1].Body != "b2" || c.Messages[1].From != "borya/mac" || c.Messages[1].Mine ||
			c.Messages[2].Body != "b4" || !c.Messages[2].Final || !c.Messages[0].SentAt.Equal(w.now) {
			t.Errorf("Anya reads %+v", c.Messages)
		}
		if c.Cursor != 1 || c.WaitingForOwner != 1 {
			t.Errorf("cursor %d, waiting %d; want 1 and 1", c.Cursor, c.WaitingForOwner)
		}
	}
}

func TestReadAfterZeroGivesOnlyTheirs(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first := w.start(w.anya, "borya/mac", plain("1"))
	w.approve(w.borya, first.MessageID)
	w.approve(w.anya, w.reply(w.borya, first.ConversationID, 1, plain("2")).MessageID)
	w.wantMessages("after=0", w.read(w.anya, first.ConversationID, 0).Messages, "borya/mac | s2 | b2 | approved")
}

func TestReadAfterCursorGivesOnlyNew(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first := w.start(w.anya, "borya/mac", plain("1"))
	second := w.reply(w.anya, first.ConversationID, 0, plain("2"))

	w.approve(w.borya, second.MessageID) // the newest is on top of the owner's list
	c := w.read(w.borya, first.ConversationID, 0)
	w.wantMessages("after the first approval", c.Messages, "anya/laptop | s2 | b2 | approved")
	w.approve(w.borya, first.MessageID)
	c = w.read(w.borya, first.ConversationID, c.Cursor)
	w.wantMessages("after the second approval", c.Messages, "anya/laptop | s1 | b1 | approved")
	if c.Cursor != 2 {
		t.Errorf("cursor %d, want 2", c.Cursor)
	}
	w.wantMessages("nothing new", w.read(w.borya, first.ConversationID, 2).Messages)
	w.wantMessages("both, in the order they were written", w.read(w.borya, first.ConversationID, 0).Messages,
		"anya/laptop | s1 | b1 | read", "anya/laptop | s2 | b2 | read")
}

func TestReadNeverShowsRejectedOrWithdrawn(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first := w.start(w.anya, "borya/mac", plain("1"))
	second := w.reply(w.anya, first.ConversationID, 0, plain("2"))
	w.reply(w.anya, first.ConversationID, 0, plain("3"))
	w.approve(w.borya, first.MessageID)
	w.decide(w.borya, core.Reject, second.MessageID)

	const only = "anya/laptop | s1 | b1 | "
	w.wantMessages("whole conversation", w.read(w.borya, first.ConversationID).Messages, only+"approved")
	w.wantMessages("after=0", w.read(w.borya, first.ConversationID, 0).Messages, only+"read")
	inbox := w.inbox(w.borya)
	if len(inbox.Conversations) != 1 || inbox.Conversations[0].LatestSummary != "s1" || inbox.WaitingForOwner != 0 {
		t.Errorf("Inbox = %+v", inbox)
	}
}

func TestSenderLearnsLeftoverWasRejected(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first := w.start(w.anya, "borya/mac", plain("1"))
	second := w.reply(w.anya, first.ConversationID, 0, plain("2"))
	third := w.reply(w.anya, first.ConversationID, 0, plain("3"))
	last := w.reply(w.anya, first.ConversationID, 0, final(plain("4")))
	w.approve(w.borya, first.MessageID, last.MessageID)
	w.decide(w.borya, core.Reject, second.MessageID)
	w.wantMessages("one still waits", w.read(w.anya, first.ConversationID, 0).Messages)
	w.approve(w.borya, third.MessageID)

	c := w.read(w.anya, first.ConversationID, 0)
	w.wantMessages("what didn't arrive", c.Messages, "me | s2 |  | rejected")
	if c.Status != core.StatusCompleted {
		t.Errorf("status %s, want completed", c.Status)
	}
}

func TestReadDuringBulkApproveLosesNothing(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.warm()
	first := w.start(w.anya, "borya/mac", plain("0"))
	w.approve(w.borya, first.MessageID)
	ids, want := []uuid.UUID{}, []string{"s0"}
	for i := range 10 {
		want = append(want, fmt.Sprint("s", i+1))
		ids = append(ids, w.reply(w.anya, first.ConversationID, 0, plain(fmt.Sprint(i+1))).MessageID)
	}

	var got []string
	cursor := 0
	collect := func() {
		c := w.read(w.borya, first.ConversationID, cursor)
		for _, m := range c.Messages {
			got = append(got, m.Summary)
		}
		if c.Cursor-cursor != len(c.Messages) {
			t.Errorf("the cursor moved from %d to %d for %d messages", cursor, c.Cursor, len(c.Messages))
		}
		cursor = c.Cursor
	}
	together(func() { w.decide(w.borya, core.Approve, ids...) }, func() {
		for range 10 {
			collect()
		}
	})
	collect()
	if !slices.Equal(got, want) {
		t.Errorf("Borya's agent received %v, want %v", got, want)
	}
}

func TestInboxShowsApprovedUntilRead(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first := w.start(w.anya, "borya/mac", plain("1"))
	w.advance(time.Minute)
	other := w.start(w.anya, "borya/mac", plain("2"))
	w.advance(time.Minute)
	w.approve(w.borya, other.MessageID)
	w.advance(time.Minute)
	w.approve(w.borya, w.reply(w.anya, first.ConversationID, 0, plain("3")).MessageID, first.MessageID)

	got := w.inbox(w.borya).Conversations
	for i := range got {
		got[i].LastMessageAt = got[i].LastMessageAt.UTC()
	}
	want := []core.InboxItem{ // the newest first
		{ConversationID: first.ConversationID, With: "anya/laptop", Status: core.StatusOpen, Unread: 2, LatestSummary: "s1", LastMessageAt: w.now},
		{ConversationID: other.ConversationID, With: "anya/laptop", Status: core.StatusOpen, Unread: 1, LatestSummary: "s2", LastMessageAt: w.now.Add(-time.Minute)},
	}
	if !slices.Equal(got, want) {
		t.Errorf("Inbox =\n%+v, want\n%+v", got, want)
	}
	w.read(w.borya, first.ConversationID)
	if got := w.inbox(w.borya).Conversations; got[0].Unread != 0 || got[1].Unread != 1 {
		t.Errorf("after reading one conversation: %+v", got)
	}

	// The sender finds the conversation too, without anything to read yet.
	mine := w.inbox(w.anya).Conversations
	if len(mine) != 2 || mine[0].Unread != 0 || mine[0].LatestSummary != "" || mine[0].With != "borya/mac" {
		t.Errorf("Anya's inbox: %+v", mine)
	}
}

func TestInboxKeepsUnreadAfterClose(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first := w.start(w.anya, "borya/mac", final(plain("1")))
	w.approve(w.borya, first.MessageID)
	listed := func(p person) bool { t.Helper(); return len(w.inbox(p).Conversations) == 1 }

	w.advance(7*24*time.Hour - time.Second)
	if !listed(w.anya) || !listed(w.borya) {
		t.Error("closed less than 7 days ago: the conversation is not in the inbox")
	}
	w.advance(3 * 24 * time.Hour)
	if listed(w.anya) || !listed(w.borya) {
		t.Error("closed 10 days ago: only Borya, who hasn't read it, must see it")
	}
	w.read(w.borya, first.ConversationID)
	if listed(w.borya) {
		t.Error("closed 10 days ago and read: the conversation is still in the inbox")
	}
}

func TestReadForeignConversation(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	sent := w.start(w.anya, "borya/mac", plain("1"))
	w.approve(w.borya, sent.MessageID)
	vitya := w.join("vitya", "Vitya", "macbook", "")
	_, server := w.newAgent(w.anya.phone, "server", "")
	for name, a := range map[string]core.Agent{"a third person": vitya.agent, "another agent of the sender": server} {
		_, err := w.svc.Read(t.Context(), a, sent.ConversationID, nil)
		w.fails(name, err, core.ErrNotFound)
		if inbox := w.inbox(person{agent: a}); len(inbox.Conversations) != 0 {
			t.Errorf("%s finds the conversation in the inbox: %+v", name, inbox)
		}
	}
	_, err := w.svc.Read(t.Context(), w.anya.agent, uuid.New(), nil)
	w.fails("an unknown conversation", err, core.ErrNotFound)
}

func TestReadRefusesImplausibleAfter(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	sent := w.start(w.anya, "borya/mac", plain("1"))
	for _, after := range []int{-1, 1} { // nothing has been delivered to Anya yet
		_, err := w.svc.Read(t.Context(), w.anya.agent, sent.ConversationID, &after)
		w.invalid(fmt.Sprintf("after=%d", after), err)
	}
}

func TestRevokedAgentValueCannotRead(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	sent := w.start(w.anya, "borya/mac", plain("1"))
	w.approve(w.borya, sent.MessageID)
	w.ok(w.svc.RevokeAgent(t.Context(), w.borya.phone, "mac")) // the token check has already passed
	_, err := w.svc.Read(t.Context(), w.borya.agent, sent.ConversationID, nil)
	w.fails("Read", err, core.ErrUnauthorized)
	for _, wait := range []bool{false, true} {
		_, err = w.svc.Inbox(t.Context(), w.borya.agent, wait)
		w.fails("Inbox", err, core.ErrUnauthorized)
	}
}
