package core

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Verdict is what the owner decided about a message.
type Verdict string

const (
	Approve Verdict = "approve"
	Reject  Verdict = "reject"
)

// Via is where in the app the decision was made. Only statistics need it.
type Via string

const (
	ViaPush   Via = "push"
	ViaSingle Via = "single"
	ViaBulk   Via = "bulk"
)

// DecisionResult is what happened to one message: "approved", "rejected",
// "already_approved", "already_rejected", "gone" if it was withdrawn or has
// expired, or "not_found".
type DecisionResult struct {
	ID      uuid.UUID `json:"id"`
	Outcome string    `json:"outcome"`
}

// Decide applies the owner's verdict to each message separately, so one that
// is gone doesn't stop the others. Repeating a decision changes nothing.
func (s *Service) Decide(ctx context.Context, by Phone, v Verdict, via Via, ids []uuid.UUID) ([]DecisionResult, error) {
	if v != Approve && v != Reject {
		return nil, InvalidError{"verdict must be approve or reject."}
	}
	if via != ViaPush && via != ViaSingle && via != ViaBulk {
		return nil, InvalidError{"via must be push, single or bulk."}
	}
	results := make([]DecisionResult, 0, len(ids))
	for _, id := range ids {
		outcome, err := s.decide(ctx, by, v, via, id)
		if err != nil {
			return nil, err
		}
		results = append(results, DecisionResult{ID: id, Outcome: outcome})
	}
	return results, nil
}

func (s *Service) decide(ctx context.Context, by Phone, v Verdict, via Via, id uuid.UUID) (outcome string, err error) {
	err = s.write(ctx, func(tx pgx.Tx) error {
		if err := livePhone(ctx, tx, by); err != nil {
			return err
		}
		var (
			conversation uuid.UUID
			state        string
			final        bool
			status       Status
		)
		err := tx.QueryRow(ctx, `
			select m.conversation_id, m.state, m.final, c.status
			from messages m join conversations c on c.id = m.conversation_id join agents a on a.id = m.recipient_id
			where m.id = $1 and a.participant_id = $2`, id, by.ParticipantID).Scan(&conversation, &state, &final, &status)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			outcome = "not_found"
			return nil
		case err != nil:
			return err
		case state == "approved" || state == "rejected":
			outcome = "already_" + state
			return nil
		case state != "pending":
			outcome = "gone"
			return nil
		}

		if v == Approve {
			outcome = "approved"
			_, err = tx.Exec(ctx, `
				update messages m set state = 'approved', decided_at = $2, decided_via = $3, delivery_no = 1 + (
					select coalesce(max(delivery_no), 0) from messages
					where conversation_id = m.conversation_id and recipient_id = m.recipient_id)
				where id = $1`, id, s.now(), via)
		} else {
			outcome = "rejected"
			_, err = tx.Exec(ctx, `update messages set state = 'rejected', decided_at = $2, decided_via = $3 where id = $1`, id, s.now(), via)
		}
		if err != nil {
			return err
		}
		return s.moveOn(ctx, tx, conversation, status, v, final)
	})
	return outcome, err
}

// moveOn updates a conversation after a decision. A rejection closes it. The
// approval of its last message stops new ones, and those already sent wait for
// their own decisions. So the order of a bulk approval doesn't matter.
func (s *Service) moveOn(ctx context.Context, tx pgx.Tx, conversation uuid.UUID, status Status, v Verdict, final bool) error {
	if _, err := tx.Exec(ctx, `update conversations set last_activity_at = $2 where id = $1`, conversation, s.now()); err != nil {
		return err
	}
	if status == StatusOpen {
		if v == Reject {
			return s.closeConversations(ctx, tx, StatusRejected, "withdrawn", conversation)
		}
		if !final {
			return nil
		}
	}
	_, err := tx.Exec(ctx, `
		with left_over as (select from messages where conversation_id = $1 and state = 'pending')
		update conversations set
			status = case when exists (select from left_over) then 'finishing' else 'completed' end,
			closed_at = case when exists (select from left_over) then null else $2::timestamptz end
		where id = $1`, conversation, s.now())
	return err
}

// closeConversations ends conversations early. What still waits in them gets
// the state leftover. One that was finishing has had its last message
// approved, so it counts as completed.
func (s *Service) closeConversations(ctx context.Context, tx pgx.Tx, status Status, leftover string, ids ...uuid.UUID) error {
	if _, err := tx.Exec(ctx, `update messages set state = $2 where conversation_id = any($1) and state = 'pending'`, ids, leftover); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `
		update conversations set status = case status when 'finishing' then 'completed' else $2 end, closed_at = $3
		where id = any($1) and closed_at is null`, ids, status, s.now())
	return err
}
