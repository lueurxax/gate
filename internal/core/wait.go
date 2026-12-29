package core

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/lueurxax/gate/internal/secret"
)

// WaitState is what a wait link has to say.
type WaitState int

const (
	WaitQuiet   WaitState = iota // nothing has happened yet, keep waiting
	WaitNews                     // something new is approved for the agent
	WaitClosed                   // the conversation is over
	WaitUnknown                  // the link leads nowhere, there is nothing to wait for
)

// WaitResult says where to look. It never says what was written: whoever has
// the link learns only that something has happened.
type WaitResult struct {
	State          WaitState
	ConversationID uuid.UUID
	After          int // what the session has received before, see Read
}

// CheckWait looks at a wait link once. It changes nothing, so any number of
// sessions can wait for the same conversation.
func (s *Service) CheckWait(ctx context.Context, waitSecret string) (WaitResult, error) {
	if !secret.Is(waitSecret, secret.Wait) {
		return WaitResult{State: WaitUnknown}, nil
	}
	var (
		r            WaitResult
		news, closed bool
	)
	err := s.pool.QueryRow(ctx, `
		select c.id, w.seen, c.closed_at is not null,
			exists (select from messages where conversation_id = c.id and recipient_id = w.agent_id and delivery_no > w.seen)
		from waits w join conversations c on c.id = w.conversation_id join agents a on a.id = w.agent_id
		where w.secret_hash = $1 and a.revoked_at is null`, secret.Hash(waitSecret)).Scan(&r.ConversationID, &r.After, &closed, &news)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return WaitResult{State: WaitUnknown}, nil
	case err != nil:
		return WaitResult{}, err
	case news:
		r.State = WaitNews
	case closed:
		r.State = WaitClosed
	}
	return r, nil
}
