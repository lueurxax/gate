package core_test

import (
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/lueurxax/gate/internal/core"
)

func TestPendingShowsOnlyOwnIncoming(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	vitya := w.join("vitya", "Vitya", "macbook", "")
	began := w.now
	first := w.start(w.anya, "borya/mac", core.Draft{Summary: "first", Body: "bødy"}) // 5 bytes
	w.advance(time.Minute)
	last := w.reply(w.anya, first.ConversationID, 0, core.Draft{Summary: "last", Body: "ok", Final: true})
	w.advance(time.Minute)
	other := w.start(vitya, "borya/mac", core.Draft{Summary: "from Vitya", Body: "abc"})
	w.start(w.borya, "anya/laptop", draft("outgoing"))
	w.start(w.anya, "vitya/macbook", draft("not for Borya"))

	got := w.pending(w.borya)
	for i := range got { // the monotonic clock and the zone don't matter
		got[i].CreatedAt = got[i].CreatedAt.UTC()
	}
	want := []core.PendingMessage{
		{ID: other.MessageID, ConversationID: other.ConversationID, FromOwner: "Vitya", From: "vitya/macbook", To: "borya/mac",
			Summary: "from Vitya", BodySize: 3, First: true, CreatedAt: began.Add(2 * time.Minute)},
		{ID: last.MessageID, ConversationID: first.ConversationID, FromOwner: "Anya", From: "anya/laptop", To: "borya/mac",
			Summary: "last", BodySize: 2, Final: true, CreatedAt: began.Add(time.Minute)},
		{ID: first.MessageID, ConversationID: first.ConversationID, FromOwner: "Anya", From: "anya/laptop", To: "borya/mac",
			Summary: "first", BodySize: 5, First: true, CreatedAt: began},
	}
	if !slices.Equal(got, want) {
		t.Errorf("Pending =\n%+v, want\n%+v", got, want)
	}

	w.approve(w.borya, first.MessageID)
	if got := w.pending(w.borya); len(got) != 2 {
		t.Errorf("after an approval %d messages wait, want 2", len(got))
	}
}

func TestOwnAgentsAlsoNeedApproval(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.newAgent(w.anya.phone, "server", "")
	sent := w.start(w.anya, "anya/server", draft("to herself"))
	if got := w.pending(w.anya); len(got) != 1 || got[0].ID != sent.MessageID || got[0].To != "anya/server" {
		t.Errorf("Anya sees %+v", got)
	}
	if got := w.stored(sent.MessageID).State; got != "pending" {
		t.Errorf("the message is %s, want pending", got)
	}
}

func TestPendingDetailShowsEarlierMessages(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first := w.start(w.anya, "borya/mac", core.Draft{Summary: "s1", Body: "b1"})
	w.approve(w.borya, first.MessageID)
	w.reply(w.borya, first.ConversationID, 1, core.Draft{Summary: "s2", Body: "b2"})
	third := w.reply(w.anya, first.ConversationID, 0, core.Draft{Summary: "s3", Body: "b3", Final: true})
	w.reply(w.anya, first.ConversationID, 0, draft("later"))
	w.start(w.anya, "borya/mac", draft("another conversation"))

	got, err := w.svc.PendingMessage(t.Context(), w.borya.phone, third.MessageID)
	w.ok(err)
	if got.ID != third.MessageID || got.Summary != "s3" || got.Body != "b3" || !got.Final || got.First || got.FromOwner != "Anya" {
		t.Errorf("PendingMessage = %+v", got)
	}
	var earlier []core.OwnerMessage
	for _, m := range got.Earlier {
		m.CreatedAt = time.Time{}
		earlier = append(earlier, m)
	}
	want := []core.OwnerMessage{
		{From: "anya/laptop", Summary: "s1", Body: "b1", State: "approved"},
		{From: "borya/mac", Summary: "s2", Body: "b2", State: "pending"},
	}
	if !slices.Equal(earlier, want) {
		t.Errorf("Earlier = %+v, want %+v", earlier, want)
	}

	for name, check := range map[string]struct {
		by core.Phone
		id uuid.UUID
	}{
		"the sender's owner": {w.anya.phone, third.MessageID},
		"a decided message":  {w.borya.phone, first.MessageID},
		"an unknown message": {w.borya.phone, uuid.New()},
	} {
		_, err := w.svc.PendingMessage(t.Context(), check.by, check.id)
		w.fails(name, err, core.ErrNotFound)
	}
}

func TestRevokedPhoneSeesNothing(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	sent := w.start(w.anya, "borya/mac", draft("1"))
	_, err := w.svc.Reinvite(t.Context(), "borya") // the token check has already passed
	w.ok(err)
	_, err = w.svc.Pending(t.Context(), w.borya.phone)
	w.fails("Pending", err, core.ErrUnauthorized)
	_, err = w.svc.PendingMessage(t.Context(), w.borya.phone, sent.MessageID)
	w.fails("PendingMessage", err, core.ErrUnauthorized)
}
