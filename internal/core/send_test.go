package core_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/lueurxax/gate/internal/core"
)

func TestSummaryLimitCountsCharacters(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	send := func(summary string) error {
		_, err := w.svc.Start(t.Context(), w.anya.agent, "borya/mac", core.Draft{Summary: summary, Body: "text"})
		return err
	}
	w.ok(send(strings.Repeat("ø", 280))) // 560 bytes
	w.invalid("281 characters", send(strings.Repeat("ø", 281)))
	w.invalid("no summary", send(""))
	w.invalid("a summary that looks empty", send("\u3164 \u3164"))
}

func TestStoredTextIsClean(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	const hidden = "\U000E0041\u202E\u3164"
	sent := w.start(w.anya, "borya/mac", core.Draft{
		Summary:  "Schema" + hidden + "\nof the database",
		Body:     "Hello" + hidden + "!",
		UploadID: w.upload(w.anya, "# Schema"+hidden+"\r\n\ttable\n"),
	})
	want := storedMessage{Summary: "Schema of the database", Body: "Hello!\n\n# Schema\n\ttable\n", State: "pending", Seq: 1}
	want.Size = len(want.Body)
	if got := w.stored(sent.MessageID); got != want {
		t.Errorf("stored %+v, want %+v", got, want)
	}
}

func TestInlineAndTotalLimits(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	send := func(body, uploadID string) error {
		_, err := w.svc.Start(t.Context(), w.anya.agent, "borya/mac", core.Draft{Summary: "s", Body: body, UploadID: uploadID})
		return err
	}
	text := func(size int) string { return strings.Repeat("a", size) }

	w.ok(send(text(32*kb), ""))
	w.invalid("32 KB and one byte in the call", send(text(32*kb+1), ""))
	w.ok(send("", w.upload(w.anya, text(256*kb))))
	// The body and an empty line go before the file.
	w.ok(send("note", w.upload(w.anya, text(256*kb-len("note\n\n")))))
	w.invalid("256 KB and one byte together", send("note", w.upload(w.anya, text(256*kb-len("note\n\n")+1))))
	w.invalid("no text at all", send(" \n", ""))
}

func TestRepeatedPendingMessageIsNotDuplicated(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	same := func(what string, send func() core.Sent) {
		t.Helper()
		first, second := send(), send()
		if second.MessageID != first.MessageID || second.ConversationID != first.ConversationID {
			t.Errorf("%s: the repeat became a new message", what)
		}
		if second.WaitSecret == first.WaitSecret || second.WaitSecret == "" {
			t.Errorf("%s: the repeat has no wait link of its own", what)
		}
		if second.Approved {
			t.Errorf("%s: the repeat is reported as approved", what)
		}
	}

	same("Start", func() core.Sent { return w.start(w.anya, "borya/mac", draft("1")) })
	file := core.Draft{Summary: "file", UploadID: w.upload(w.anya, "file")}
	same("Start with a file", func() core.Sent { return w.start(w.anya, "borya/mac", file) })
	conversation := w.start(w.anya, "borya/mac", draft("1")).ConversationID
	same("Reply", func() core.Sent { return w.reply(w.anya, conversation, 0, draft("2")) })
	last := core.Draft{Summary: "last", UploadID: w.upload(w.anya, "last"), Final: true}
	same("Reply with a file", func() core.Sent { return w.reply(w.anya, conversation, 0, last) })
	w.advance(time.Hour) // nobody has looked at the phone
	same("Reply an hour later", func() core.Sent { return w.reply(w.anya, conversation, 0, draft("2")) })
	if n := w.messages(); n != 4 {
		t.Fatalf("%d messages are stored, want 4", n)
	}

	// Anything different makes a new message.
	changed := draft("2")
	changed.Final = true
	w.reply(w.anya, conversation, 0, changed)
	w.newAgent(w.borya.phone, "server", "")
	w.start(w.anya, "borya/server", draft("1"))
	w.start(w.borya, "anya/laptop", draft("1"))
	other := w.start(w.anya, "borya/mac", draft("2")).ConversationID // so far this text was only a reply
	w.reply(w.anya, other, 0, draft("1"))                            // and this one is in another conversation
	w.start(w.anya, "borya/mac", core.Draft{Summary: draft("1").Summary, Body: "another text"})
	if n := w.messages(); n != 10 {
		t.Errorf("%d messages are stored, want 10", n)
	}
}

func TestPendingLimitPerSender(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first := w.start(w.anya, "borya/mac", draft("0"))
	for i := 1; i < 20; i++ {
		w.reply(w.anya, first.ConversationID, 0, draft(fmt.Sprint(i)))
	}
	_, err := w.svc.Reply(t.Context(), w.anya.agent, first.ConversationID, 0, draft("20"))
	w.invalid("Reply number 21", err)
	_, err = w.svc.Start(t.Context(), w.anya.agent, "borya/mac", draft("20"))
	w.invalid("Start number 21", err)

	if again := w.start(w.anya, "borya/mac", draft("0")); again.MessageID != first.MessageID {
		t.Error("a repeat of a waiting message is not recognized at the limit")
	}
	w.start(w.borya, "anya/laptop", draft("0")) // the limit is per agent
}

func TestCannotReplyToForeignConversation(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	conversation := w.start(w.anya, "borya/mac", draft("1")).ConversationID
	vitya := w.join("vitya", "Vitya", "macbook", "")
	_, server := w.newAgent(w.anya.phone, "server", "")

	for name, agent := range map[string]core.Agent{
		"a third person":                vitya.agent,
		"another agent of the sender":   server,
		"the recipient before approval": w.borya.agent,
	} {
		_, err := w.svc.Reply(t.Context(), agent, conversation, 0, draft("2"))
		w.fails(name, err, core.ErrNotFound)
	}
	_, err := w.svc.Reply(t.Context(), w.anya.agent, uuid.New(), 0, draft("2"))
	w.fails("an unknown conversation", err, core.ErrNotFound)
}

func TestAfterMustBePlausible(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	conversation := w.start(w.anya, "borya/mac", draft("1")).ConversationID
	for _, after := range []int{-1, 1} { // nothing has been delivered to Anya yet
		_, err := w.svc.Reply(t.Context(), w.anya.agent, conversation, after, draft("2"))
		w.invalid(fmt.Sprintf("after=%d", after), err)
	}
}

func TestSendToUnknownOrRevokedAgent(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	send := func(to string) error {
		_, err := w.svc.Start(t.Context(), w.anya.agent, to, draft("1"))
		return err
	}
	w.ok(send(" Borya/Mac "))
	for _, to := range []string{"", "borya", "borya/", "borya/laptop", "mac", "borya/mac/x"} {
		w.fails("address "+to, send(to), core.ErrNotFound)
	}
	w.invalid("own address", send("anya/laptop"))

	w.newAgent(w.borya.phone, "old", "")
	w.ok(w.svc.RevokeAgent(t.Context(), w.borya.phone, "old"))
	w.fails("a revoked agent", send("borya/old"), core.ErrNotFound)
	w.ok(w.svc.DisableParticipant(t.Context(), "borya"))
	w.fails("an agent of a disabled person", send("borya/mac"), core.ErrNotFound)
}

func TestRevokedAgentValueCannotSend(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	conversation := w.start(w.anya, "borya/mac", draft("1")).ConversationID
	_, link, err := w.svc.PrepareUpload(t.Context(), w.anya.agent)
	w.ok(err)
	w.ok(w.svc.RevokeAgent(t.Context(), w.anya.phone, "laptop")) // the token check has already passed

	_, err = w.svc.Start(t.Context(), w.anya.agent, "borya/mac", draft("2"))
	w.fails("Start", err, core.ErrUnauthorized)
	_, err = w.svc.Reply(t.Context(), w.anya.agent, conversation, 0, draft("2"))
	w.fails("Reply", err, core.ErrUnauthorized)
	_, _, err = w.svc.PrepareUpload(t.Context(), w.anya.agent)
	w.fails("PrepareUpload", err, core.ErrUnauthorized)
	w.fails("PutUpload", w.svc.PutUpload(t.Context(), link, []byte("x")), core.ErrNotFound)
	if n := w.messages(); n != 1 {
		t.Errorf("%d messages are stored, want 1", n)
	}
}
