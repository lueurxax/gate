package core_test

import (
	"testing"
	"time"

	"github.com/lueurxax/gate/internal/core"
)

const day = 24 * time.Hour

func (w *world) sweep() { w.t.Helper(); w.ok(w.svc.Sweep(w.t.Context())) }

func TestSweepPurgesAfter30Days(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	quiet := w.start(w.anya, "borya/mac", plain("1"))
	w.approve(w.borya, quiet.MessageID)
	w.reply(w.borya, quiet.ConversationID, 1, plain("2")) // nobody decides on it
	busy := w.start(w.anya, "borya/mac", plain("3"))
	over := w.start(w.anya, "borya/mac", final(plain("4")))
	w.approve(w.borya, over.MessageID)

	w.advance(29 * day)
	w.sweep()
	w.wantMessages("day 29, quiet", w.read(w.anya, quiet.ConversationID).Messages, "me | s1 | b1 | approved")
	w.wantMessages("day 29, over", w.read(w.anya, over.ConversationID).Messages, "me | s4 | b4 | approved")
	if got := w.pending(w.anya); len(got) != 1 || got[0].Summary != "s2" {
		t.Errorf("day 29: %+v wait for Anya", got)
	}
	w.approve(w.borya, busy.MessageID) // a decision counts as activity
	w.advance(day)
	w.sweep()

	c := w.read(w.anya, quiet.ConversationID)
	w.wantMessages("day 30, Anya", c.Messages, "me |  |  | approved")
	if c.Status != core.StatusExpired || !c.Purged || c.WaitSecret != "" {
		t.Errorf("day 30: %+v", c)
	}
	w.wantMessages("day 30, Borya", w.read(w.borya, quiet.ConversationID).Messages, "anya/laptop |  |  | approved", "me |  |  | expired")
	w.wantWait("day 30", quiet.WaitSecret, core.WaitClosed)
	if got := w.pending(w.anya); len(got) != 0 {
		t.Errorf("day 30: %+v still wait for Anya", got)
	}
	c = w.read(w.anya, over.ConversationID)
	w.wantMessages("day 30, over", c.Messages, "me |  |  | approved")
	if c.Status != core.StatusCompleted || !c.Purged {
		t.Errorf("day 30, over: %+v", c)
	}
	w.wantWait("closed 30 days ago", over.WaitSecret, core.WaitUnknown)

	c = w.read(w.anya, busy.ConversationID)
	w.wantMessages("day 30, busy", c.Messages, "me | s3 | b3 | approved")
	if c.Status != core.StatusOpen || c.Purged {
		t.Errorf("day 30, busy: %+v", c)
	}
	for name, p := range map[string]person{"Anya": w.anya, "Borya": w.borya} {
		if got := w.inbox(p).Conversations; len(got) != 2 { // over was closed long ago and has nothing to read
			t.Errorf("%s's agent has %+v in the inbox", name, got)
		}
	}
	w.advance(30 * day)
	w.sweep()
	w.wantWait("30 days after the end", quiet.WaitSecret, core.WaitUnknown)
}

func TestSweepCompletesFinishing(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first := w.start(w.anya, "borya/mac", plain("1"))
	w.approve(w.borya, w.reply(w.anya, first.ConversationID, 0, final(plain("2"))).MessageID)
	w.wantStatus("one still waits", first.ConversationID, core.StatusFinishing)
	w.advance(30 * day)
	w.sweep()
	w.wantStatus("nobody decided", first.ConversationID, core.StatusCompleted)
	w.wantMessages("nobody decided", w.read(w.anya, first.ConversationID, 0).Messages, "me |  |  | expired")
}

func TestSweepDropsExpiredUploads(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	sent := w.start(w.anya, "borya/mac", core.Draft{Summary: "s", UploadID: w.upload(w.anya, "# Plan")})
	w.upload(w.anya, "never used")
	count := func() (n int) {
		t.Helper()
		w.ok(w.pool.QueryRow(t.Context(), `select count(*) from uploads`).Scan(&n))
		return n
	}
	w.advance(quarter - time.Second)
	w.sweep()
	if n := count(); n != 2 {
		t.Errorf("%d uploads are left before their time, want 2", n)
	}
	w.advance(time.Second)
	w.sweep()
	if n := count(); n != 0 {
		t.Errorf("%d expired uploads are left", n)
	}
	w.approve(w.borya, sent.MessageID)
	w.wantMessages("the message", w.read(w.borya, sent.ConversationID).Messages, "anya/laptop | s | # Plan | approved")
}

func TestSweepDropsOldWatches(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	old := w.watch(w.borya)
	w.advance(29 * day)
	young := w.watch(w.borya)
	w.sweep()
	w.wantWait("day 29", old, core.WaitQuiet)
	w.advance(day)
	w.sweep()
	w.wantWait("day 30", old, core.WaitUnknown)
	w.wantWait("made a day ago", young, core.WaitQuiet)
}
