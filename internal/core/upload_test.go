package core_test

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/lueurxax/gate/internal/core"
)

func TestUploadRejectsNonText(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	_, link, err := w.svc.PrepareUpload(t.Context(), w.anya.agent)
	w.ok(err)
	for name, content := range map[string]string{
		"PNG":            "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR",
		"UTF-16":         "\xff\xfeh\x00i\x00",
		"zero byte":      "a\x00b",
		"empty file":     "",
		"invisible file": " \n\u3164\n",
		"too large":      strings.Repeat("a", 256*kb+1),
	} {
		w.invalid(name, w.svc.PutUpload(t.Context(), link, []byte(content)))
	}
	w.ok(w.svc.PutUpload(t.Context(), link, []byte("text"))) // a refused file doesn't spend the link

	binary := core.Draft{Summary: "s", Body: "a\x00b"}
	_, err = w.svc.Start(t.Context(), w.anya.agent, "borya/mac", binary)
	w.invalid("Start with a zero byte", err)
	conversation := w.start(w.anya, "borya/mac", draft("1")).ConversationID
	_, err = w.svc.Reply(t.Context(), w.anya.agent, conversation, 0, binary)
	w.invalid("Reply with a zero byte", err)
}

func TestUploadIsSingleUseAndExpires(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	send := func(summary, uploadID string) error {
		_, err := w.svc.Start(t.Context(), w.anya.agent, "borya/mac", core.Draft{Summary: summary, UploadID: uploadID})
		return err
	}

	id, link, err := w.svc.PrepareUpload(t.Context(), w.anya.agent)
	w.ok(err)
	w.invalid("a link without a file", send("early", id))
	w.ok(w.svc.PutUpload(t.Context(), link, []byte("first")))
	w.fails("the second file by the same link", w.svc.PutUpload(t.Context(), link, []byte("second")), core.ErrNotFound)
	w.ok(send("first", id))
	w.invalid("the same file in another message", send("second", id))

	unused := w.upload(w.anya, "file")
	_, late, err := w.svc.PrepareUpload(t.Context(), w.anya.agent)
	w.ok(err)
	w.advance(quarter + time.Second)
	w.invalid("a file from more than 15 minutes ago", send("late", unused))
	w.fails("a link from more than 15 minutes ago", w.svc.PutUpload(t.Context(), late, []byte("x")), core.ErrNotFound)

	w.fails("a made-up link", w.svc.PutUpload(t.Context(), "gtu_unknown", []byte("x")), core.ErrNotFound)
	w.invalid("a made-up ID", send("unknown", uuid.NewString()))
	w.invalid("an ID that is not a UUID", send("unknown", "file.md"))
	if n := w.messages(); n != 1 {
		t.Errorf("%d messages are stored, want 1", n)
	}
}

func TestUploadBelongsToAgent(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	id := w.upload(w.anya, "Anya's file")
	_, err := w.svc.Start(t.Context(), w.borya.agent, "anya/laptop", core.Draft{Summary: "s", UploadID: id})
	w.invalid("Borya sends Anya's file", err)
	w.start(w.anya, "borya/mac", core.Draft{Summary: "s", UploadID: id})
}

func TestUploadLimit(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	prepare := func() error {
		_, _, err := w.svc.PrepareUpload(t.Context(), w.anya.agent)
		return err
	}
	used := w.upload(w.anya, "file")
	for range 19 {
		w.ok(prepare())
	}
	w.invalid("upload number 21", prepare())
	w.start(w.anya, "borya/mac", core.Draft{Summary: "s", UploadID: used})
	w.ok(prepare()) // a sent file makes room
	w.invalid("upload number 21 again", prepare())
	w.advance(quarter)
	w.ok(prepare()) // so do the expired ones
}
