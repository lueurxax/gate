package core

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// Stats shows where the time goes: into people's approvals or into the work of
// agents.
type Stats struct {
	Conversations, Messages int

	MedianDecision time.Duration // from the arrival of a message to the decision on it
	// WaitingShare is the part of their time that completed conversations have
	// spent with at least one message waiting for approval.
	WaitingShare float64
	ByVia        map[Via]int // decisions by the place where they were made

	// Would it be safe to approve only the first message of a conversation?
	FirstRejected, FirstDecided int
	LaterRejected, LaterDecided int
}

func (s *Service) Stats(ctx context.Context) (Stats, error) {
	stats := Stats{ByVia: map[Via]int{}}
	err := s.read(ctx, func(tx pgx.Tx) error {
		var seconds float64
		err := tx.QueryRow(ctx, `
			select (select count(*) from conversations), count(*),
				coalesce(percentile_cont(0.5) within group (order by extract(epoch from decided_at - created_at)), 0),
				count(*) filter (where seq = 1 and state = 'rejected'), count(*) filter (where seq = 1 and decided_at is not null),
				count(*) filter (where seq > 1 and state = 'rejected'), count(*) filter (where seq > 1 and decided_at is not null)
			from messages`).Scan(&stats.Conversations, &stats.Messages, &seconds,
			&stats.FirstRejected, &stats.FirstDecided, &stats.LaterRejected, &stats.LaterDecided)
		if err != nil {
			return err
		}
		stats.MedianDecision = time.Duration(seconds * float64(time.Second))

		// Messages can wait at the same time, so their waits are merged first.
		err = tx.QueryRow(ctx, `
			select coalesce(sum(extract(epoch from waited.total)) / nullif(sum(extract(epoch from c.closed_at - c.created_at)), 0), 0)::float8
			from conversations c cross join lateral (
				select sum(upper(part) - lower(part)) as total from (
					select unnest(range_agg(tstzrange(created_at, coalesce(decided_at, c.closed_at)))) as part
					from messages where conversation_id = c.id
				) parts
			) waited
			where c.status = 'completed'`).Scan(&stats.WaitingShare)
		if err != nil {
			return err
		}

		rows, _ := tx.Query(ctx, `select decided_via, count(*) from messages where decided_via is not null group by decided_via`)
		var (
			via Via
			n   int
		)
		_, err = pgx.ForEachRow(rows, []any{&via, &n}, func() error {
			stats.ByVia[via] = n
			return nil
		})
		return err
	})
	if err != nil {
		return Stats{}, err
	}
	return stats, nil
}
