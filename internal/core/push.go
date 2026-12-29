package core

import (
	"context"
	"regexp"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// loginDelay is how long a new login stays unannounced. If it is an old phone
// that has signed in again, by then it has sent its token and isn't warned
// about itself.
const loginDelay = time.Minute

var pushToken = regexp.MustCompile(`^[A-Za-z0-9_:-]{1,512}$`)

// Push is one notification for one phone.
type Push struct {
	PhoneID   uuid.UUID
	Token     string
	MessageID uuid.UUID // zero if it is about a login
	LoginAt   time.Time // zero if it is about a message
}

// SetPushToken says where the notifications of a phone go. A token belongs to
// a device, so after a new login it leaves the phone that had it before.
func (s *Service) SetPushToken(ctx context.Context, by Phone, service, token string) error {
	if !pushToken.MatchString(token) {
		return InvalidError{"This doesn't look like a token for notifications."}
	}
	return s.write(ctx, func(tx pgx.Tx) error {
		if err := livePhone(ctx, tx, by); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `update phones set push_service = null, push_token = null
			where push_service = $1 and push_token = $2`, service, token); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `update phones set push_service = $1, push_token = $2 where id = $3`, service, token, by.ID)
		return err
	})
}

// DuePushes lists what the phones of this service haven't been told yet, the
// oldest first: messages that wait for a decision and logins from other phones.
// A revoked phone hears only about logins: it may be the real one, and the new
// one a thief's.
func (s *Service) DuePushes(ctx context.Context, service string) ([]Push, error) {
	rows, _ := s.pool.Query(ctx, `
		select p.id, p.push_token, m.id, null, m.created_at
		from messages m join agents a on a.id = m.recipient_id join phones p on p.participant_id = a.participant_id
		where m.state = 'pending' and m.notified_at is null and p.push_service = $1 and p.revoked_at is null
		union all
		select p.id, p.push_token, null, l.at, l.at
		from phones p cross join lateral (
			select max(n.created_at) as at from phones n
			where n.participant_id = p.participant_id and n.created_at > coalesce(p.warned_at, p.created_at) and n.created_at <= $2) l
		where p.push_service = $1 and l.at is not null
		order by 5`, service, s.now().Add(-loginDelay))
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (p Push, err error) {
		var (
			message *uuid.UUID
			login   *time.Time
		)
		if err = row.Scan(&p.PhoneID, &p.Token, &message, &login, nil); err != nil {
			return Push{}, err
		}
		if message != nil {
			p.MessageID = *message
		}
		if login != nil {
			p.LoginAt = *login
		}
		return p, nil
	})
}

// PushSent takes a notification off the list.
func (s *Service) PushSent(ctx context.Context, p Push) error {
	return s.write(ctx, func(tx pgx.Tx) (err error) {
		if p.LoginAt.IsZero() {
			_, err = tx.Exec(ctx, `update messages set notified_at = $2 where id = $1`, p.MessageID, s.now())
		} else {
			_, err = tx.Exec(ctx, `update phones set warned_at = $2 where id = $1`, p.PhoneID, p.LoginAt)
		}
		return err
	})
}

// DropPushToken forgets the token of a phone that can't be reached with it
// anymore, unless the phone has sent another one since.
func (s *Service) DropPushToken(ctx context.Context, p Push) error {
	return s.write(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `update phones set push_service = null, push_token = null where id = $1 and push_token = $2`, p.PhoneID, p.Token)
		return err
	})
}
