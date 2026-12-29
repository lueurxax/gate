package core

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// retention is how long texts are kept after the last message or decision.
const retention = 30 * 24 * time.Hour

// Sweep deletes what has outlived its time: uploads whose links have expired,
// the texts of conversations where nothing has happened for 30 days, and old
// wait links. A session that has waited 30 days for a new conversation gets
// another link when it asks. The rest of a message stays for good: who wrote
// it to whom and when, its size and the decision. Stats needs some of that.
func (s *Service) Sweep(ctx context.Context) error {
	return s.write(ctx, func(tx pgx.Tx) error {
		now, old := s.now(), s.now().Add(-retention)
		if _, err := tx.Exec(ctx, `delete from uploads where expires_at <= $1`, now); err != nil {
			return err
		}
		rows, _ := tx.Query(ctx, `update conversations set purged_at = $1 where last_activity_at <= $2 and purged_at is null returning id`, now, old)
		quiet, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			return err
		}
		if err := s.closeConversations(ctx, tx, StatusExpired, "expired", quiet...); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `update messages set summary = '', body = '' where conversation_id = any($1)`, quiet); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `delete from waits w where case when w.conversation_id is null then w.created_at <= $1
			else exists (select from conversations c where c.id = w.conversation_id and c.closed_at <= $1) end`, old)
		return err
	})
}
