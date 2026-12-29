package web

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/google/uuid"

	"github.com/lueurxax/gate/internal/core"
)

// wait answers the background command of an agent. It keeps the request open
// until something happens. Everything but an event is a 503, which makes curl
// ask again: it would take an empty 200 for news.
func (s *server) wait(w http.ResponseWriter, r *http.Request) {
	enough := time.After(s.config.WaitFor)
	poll := time.NewTicker(s.config.WaitPoll)
	defer poll.Stop()
	for {
		result, err := s.svc.CheckWait(r.Context(), r.PathValue("secret"))
		if err != nil {
			s.broken(r.Context(), "can't check a wait", "error", err)
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if result.State != core.WaitUnknown && result.ConversationID == uuid.Nil { // the link waits for new conversations
			if s.line.wakes(result.AgentID, result.Made, result.State == core.WaitNews) {
				say(w, http.StatusOK, "There is a new conversation. Call check_inbox with wait=true.")
				return
			}
			result.State = core.WaitQuiet
		}
		switch result.State {
		case core.WaitNews:
			say(w, http.StatusOK, fmt.Sprintf("Something new in conversation %s. Call read_conversation with after=%d.", result.ConversationID, result.After))
			return
		case core.WaitClosed:
			say(w, http.StatusOK, fmt.Sprintf("Conversation %s is closed. Call read_conversation with after=%d for the outcome.", result.ConversationID, result.After))
			return
		case core.WaitUnknown:
			say(w, http.StatusOK, "This wait link is no longer valid. Call check_inbox.")
			return
		}
		select {
		case <-poll.C:
			continue
		case <-enough:
		case <-s.config.Stopping:
		case <-r.Context().Done():
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
}

// upload takes a file by a one-time link.
func (s *server) upload(w http.ResponseWriter, r *http.Request) {
	link := r.PathValue("secret")
	err := s.svc.CheckUpload(r.Context(), link)
	if err == nil {
		var body []byte
		if body, err = io.ReadAll(http.MaxBytesReader(w, r.Body, core.MaxText)); err == nil {
			err = s.svc.PutUpload(r.Context(), link, body)
		}
	}
	invalid, isInvalid := errors.AsType[core.InvalidError](err)
	_, isTooLarge := errors.AsType[*http.MaxBytesError](err)
	switch {
	case err == nil:
		say(w, http.StatusOK, "Uploaded. Now pass upload_id.")
	case isTooLarge:
		say(w, http.StatusRequestEntityTooLarge, "The file is larger than 256 KB.")
	case isInvalid:
		say(w, http.StatusUnprocessableEntity, invalid.Msg)
	case errors.Is(err, os.ErrDeadlineExceeded):
		say(w, http.StatusRequestTimeout, "The file took too long to arrive. Run the command again.")
	case errors.Is(err, core.ErrNotFound):
		say(w, http.StatusNotFound, "This upload link is unknown, used or expired. Call prepare_upload again.")
	default:
		s.broken(r.Context(), "can't store an upload", "error", err)
		say(w, http.StatusInternalServerError, "Internal error. Run the command again.")
	}
}

// say answers a command that an agent has run.
func say(w http.ResponseWriter, status int, text string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, text+"\n")
}
