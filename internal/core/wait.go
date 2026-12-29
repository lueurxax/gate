package core

import (
	"context"
	"errors"
	"time"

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
	ConversationID uuid.UUID // zero when the link waits for new conversations
	After          int       // what the session has received before, see Read

	// Whose link it is and when it was made. When several sessions of an agent
	// wait for new conversations, only one of them has to learn of each.
	AgentID uuid.UUID
	Made    time.Time
}

// arrivedSQL joins the conversations that others have started with an agent to
// the first message its owner has approved in each. Those without one don't
// exist for the agent.
const arrivedSQL = `conversations n join messages f on f.conversation_id = n.id and f.recipient_id = n.to_agent_id and f.delivery_no = 1`

// CheckWait looks at a wait link once. It changes nothing, so any number of
// sessions can wait for the same conversation.
//
// A link for new conversations fires when there are more of them than before
// and something is unread: another session may have been faster.
func (s *Service) CheckWait(ctx context.Context, waitSecret string) (WaitResult, error) {
	if !secret.Is(waitSecret, secret.Wait) {
		return WaitResult{State: WaitUnknown}, nil
	}
	var (
		r            WaitResult
		news, closed bool
	)
	err := s.pool.QueryRow(ctx, `
		select coalesce(w.conversation_id, $2), w.seen, w.agent_id, w.created_at, c.closed_at is not null,
			case when w.conversation_id is null
				then (select count(*) > w.seen and bool_or(f.read_at is null) from `+arrivedSQL+` where n.to_agent_id = w.agent_id)
				else exists (select from messages where conversation_id = c.id and recipient_id = w.agent_id and delivery_no > w.seen)
			end
		from waits w left join conversations c on c.id = w.conversation_id join agents a on a.id = w.agent_id
		where w.secret_hash = $1 and a.revoked_at is null`, secret.Hash(waitSecret), uuid.Nil).
		Scan(&r.ConversationID, &r.After, &r.AgentID, &r.Made, &closed, &news)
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
