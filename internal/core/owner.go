package core

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// PendingMessage is a message that waits for the owner's decision.
type PendingMessage struct {
	ID             uuid.UUID `json:"id"`
	ConversationID uuid.UUID `json:"conversation_id"`
	FromOwner      string    `json:"from_owner"`
	From           string    `json:"from"`
	To             string    `json:"to"`
	Summary        string    `json:"summary"`
	BodySize       int       `json:"body_size"` // in bytes: shows that there is more than the summary
	Final          bool      `json:"final"`     // the last message of the conversation
	First          bool      `json:"first"`
	CreatedAt      time.Time `json:"created_at"`
}

// PendingDetail is the same message with everything the owner may want to read
// before the decision.
type PendingDetail struct {
	PendingMessage
	Body    string         `json:"body"`
	Earlier []OwnerMessage `json:"earlier"`
}

type OwnerMessage struct {
	From      string    `json:"from"`
	Summary   string    `json:"summary"`
	Body      string    `json:"body"`
	State     string    `json:"state"`
	Final     bool      `json:"final"`
	CreatedAt time.Time `json:"created_at"`
}

const pendingSQL = `
	select m.id, m.conversation_id, fp.name, fp.slug || '/' || fa.slug, tp.slug || '/' || ta.slug,
		m.summary, m.body_size, m.final, m.seq = 1, m.created_at
	from messages m
		join agents fa on fa.id = m.sender_id join participants fp on fp.id = fa.participant_id
		join agents ta on ta.id = m.recipient_id join participants tp on tp.id = ta.participant_id
	where m.state = 'pending' and tp.id = $1`

// Pending lists what waits for this owner, the newest first.
func (s *Service) Pending(ctx context.Context, p Phone) (messages []PendingMessage, err error) {
	err = s.read(ctx, func(tx pgx.Tx) error {
		if err := livePhone(ctx, tx, p); err != nil {
			return err
		}
		rows, _ := tx.Query(ctx, pendingSQL+` order by m.created_at desc, m.seq desc`, p.ParticipantID)
		messages, err = pgx.CollectRows(rows, pgx.RowToStructByPos[PendingMessage])
		return err
	})
	return messages, err
}

// PendingMessage returns one of them with its text and the messages that were
// sent in the conversation before it.
func (s *Service) PendingMessage(ctx context.Context, p Phone, id uuid.UUID) (d PendingDetail, err error) {
	err = s.read(ctx, func(tx pgx.Tx) error {
		if err := livePhone(ctx, tx, p); err != nil {
			return err
		}
		rows, _ := tx.Query(ctx, pendingSQL+` and m.id = $2`, p.ParticipantID, id)
		d.PendingMessage, err = pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[PendingMessage])
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		rows, _ = tx.Query(ctx, `
			select p.slug || '/' || a.slug, m.summary, m.body, `+stateSQL+`, m.final, m.created_at
			from messages m join agents a on a.id = m.sender_id join participants p on p.id = a.participant_id
			where m.conversation_id = $1 and m.seq <= (select seq from messages where id = $2) order by m.seq`, d.ConversationID, id)
		all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[OwnerMessage])
		if err != nil {
			return err
		}
		last := len(all) - 1 // the message itself
		d.Body, d.Earlier = all[last].Body, all[:last]
		return nil
	})
	if err != nil {
		return PendingDetail{}, err
	}
	return d, nil
}

// stateSQL is the state of message m as people and agents see it.
const stateSQL = `case when m.read_at is null then m.state else 'read' end`
