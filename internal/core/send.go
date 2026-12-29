package core

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/lueurxax/gate/internal/secret"
)

const (
	maxSummary   = 280        // characters
	maxInline    = 32 * 1024  // bytes of Draft.Body
	MaxText      = 256 * 1024 // bytes of the whole text
	maxPending   = 20         // messages of one agent that wait for approval
	repeatWindow = 10 * time.Minute
)

// Draft is a message before it is sent.
type Draft struct {
	Summary  string // for the person
	Body     string // for the agent
	UploadID string // a file, it goes after Body
	Final    bool   // nothing more is needed, and the conversation may close
}

// Sent says what became of a draft.
type Sent struct {
	ConversationID, MessageID uuid.UUID
	Approved                  bool   // it repeats a message that is already approved
	WaitSecret                string // opens the wait for an answer
}

// Status is the state of a conversation. It is over unless it is open or
// finishing, that is waiting for decisions after its last message.
type Status string

const (
	StatusOpen      Status = "open"
	StatusFinishing Status = "finishing"
	StatusCompleted Status = "completed"
	StatusRejected  Status = "rejected"
	StatusExpired   Status = "expired"
	StatusCanceled  Status = "canceled"
)

// Start sends the first message of a new conversation.
func (s *Service) Start(ctx context.Context, from Agent, to string, d Draft) (Sent, error) {
	return s.send(ctx, from, d, func(tx pgx.Tx) (thread, error) {
		person, agent, _ := strings.Cut(strings.ToLower(strings.TrimSpace(to)), "/")
		th := thread{status: StatusOpen}
		err := tx.QueryRow(ctx, `select a.id from agents a join participants p on p.id = a.participant_id
			where p.slug = $1 and a.slug = $2 and a.revoked_at is null`, person, agent).Scan(&th.other)
		if errors.Is(err, pgx.ErrNoRows) {
			return thread{}, ErrNotFound
		}
		if th.other == from.ID {
			return thread{}, InvalidError{"This is your own address. Choose another agent from list_agents."}
		}
		return th, err
	})
}

// Reply sends one more message of a conversation. after is the last delivery
// number that the caller has received: a newer one ends the wait at once.
func (s *Service) Reply(ctx context.Context, from Agent, conversationID uuid.UUID, after int, d Draft) (Sent, error) {
	return s.send(ctx, from, d, func(tx pgx.Tx) (thread, error) {
		th, err := findThread(ctx, tx, from, conversationID)
		if err != nil {
			return thread{}, err
		}
		th.seen = after
		return th, th.checkAfter(after)
	})
}

// thread is a conversation as one of its agents sees it.
type thread struct {
	id        uuid.UUID // zero for a conversation that doesn't exist yet
	other     uuid.UUID // the agent on the other side
	with      string    // its address
	status    Status
	purged    bool
	delivered int // the last delivery number on this side
	seen      int // the last one that the caller has received
}

// checkAfter refuses a cursor that this agent can't have received.
func (th thread) checkAfter(after int) error {
	if after < 0 || after > th.delivered {
		return InvalidError{"after must be the last cursor you received in this conversation, or 0 if you have none."}
	}
	return nil
}

func (th thread) closed() bool { return th.status != StatusOpen && th.status != StatusFinishing }

// findThread finds a conversation of this agent. The agent it is addressed to
// doesn't know about it until its owner approves the first message.
func findThread(ctx context.Context, tx pgx.Tx, a Agent, id uuid.UUID) (thread, error) {
	th := thread{id: id}
	var started bool
	err := tx.QueryRow(ctx, `
		select c.status, c.purged_at is not null, c.from_agent_id = $2, o.id, p.slug || '/' || o.slug,
			(select coalesce(max(delivery_no), 0) from messages where conversation_id = c.id and recipient_id = $2)
		from conversations c
			join agents o on o.id = case c.from_agent_id when $2 then c.to_agent_id else c.from_agent_id end
			join participants p on p.id = o.participant_id
		where c.id = $1 and $2 in (c.from_agent_id, c.to_agent_id)`, id, a.ID).
		Scan(&th.status, &th.purged, &started, &th.other, &th.with, &th.delivered)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !started && th.delivered == 0 {
		return thread{}, ErrNotFound
	}
	return th, err
}

// send puts a draft into the conversation that find returns.
func (s *Service) send(ctx context.Context, from Agent, d Draft, find func(pgx.Tx) (thread, error)) (Sent, error) {
	var sent Sent
	err := s.write(ctx, func(tx pgx.Tx) error {
		if err := liveAgent(ctx, tx, from); err != nil {
			return err
		}
		th, err := find(tx)
		if err != nil {
			return err
		}
		l, err := s.compose(ctx, tx, from, d)
		if err != nil {
			return err
		}
		var repeat bool
		if sent, repeat, err = s.findRepeat(ctx, tx, from, th, l); err != nil {
			return err
		}
		if !repeat {
			if sent, err = s.store(ctx, tx, from, th, l); err != nil {
				return err
			}
		}
		sent.WaitSecret, err = s.newWait(ctx, tx, from, sent.ConversationID, th.seen)
		return err
	})
	if err != nil {
		return Sent{}, err
	}
	return sent, nil
}

// letter is a draft that has been checked and put together.
type letter struct {
	summary, text string
	final         bool
	upload        upload
}

func (s *Service) compose(ctx context.Context, tx pgx.Tx, from Agent, d Draft) (letter, error) {
	l := letter{summary: cleanLine(d.Summary), text: cleanText(d.Body), final: d.Final}
	switch n := utf8.RuneCountInString(l.summary); {
	case n == 0:
		return letter{}, InvalidError{"summary is required: one or two sentences for the other person, up to 280 characters."}
	case n > maxSummary:
		return letter{}, InvalidError{fmt.Sprintf("summary has %d characters, the limit is %d. Shorten it.", n, maxSummary)}
	}
	if strings.ContainsRune(d.Body, 0) {
		return letter{}, InvalidError{"body contains zero bytes, so it is not a text."}
	}
	if len(l.text) > maxInline {
		return letter{}, InvalidError{"body is larger than 32 KB. Save the text to a file and send it with prepare_upload."}
	}
	if strings.TrimSpace(l.text) == "" {
		l.text = ""
	}
	if d.UploadID != "" {
		var err error
		if l.upload, err = s.findUpload(ctx, tx, from, d.UploadID); err != nil {
			return letter{}, err
		}
		if l.text != "" {
			l.text += "\n\n"
		}
		l.text += l.upload.text
	}
	if l.text == "" {
		return letter{}, InvalidError{"The message has no text. Pass body, upload_id or both."}
	}
	if len(l.text) > MaxText {
		return letter{}, InvalidError{"The message is larger than 256 KB. Shorten it or send it in parts."}
	}
	return l, nil
}

// findRepeat looks for the same message sent before. An agent that lost the
// connection sends its message again, and the owner must not see it twice:
// rejecting the copy would close the conversation. A message counts as a repeat
// of one that still waits, or of one approved in the last minutes, unless the
// sender has written or read something in this conversation since. After a
// rejected answer the same first message starts a new conversation.
func (s *Service) findRepeat(ctx context.Context, tx pgx.Tx, from Agent, th thread, l letter) (sent Sent, found bool, err error) {
	err = tx.QueryRow(ctx, `
		select m.id, m.conversation_id, m.state = 'approved'
		from messages m join conversations c on c.id = m.conversation_id
		where m.sender_id = $1 and m.recipient_id = $2 and m.summary = $3 and m.body = $4 and m.final = $5
			and case when $6 then m.seq = 1 and c.status <> 'rejected' else c.id = $7 end
			and (m.state = 'pending' or m.state = 'approved' and m.created_at > $8 and not exists (
				select from messages o where o.conversation_id = m.conversation_id and (
					o.sender_id = m.sender_id and o.seq > m.seq or
					o.recipient_id = m.sender_id and o.read_at > m.created_at)))
		order by m.created_at desc limit 1`,
		from.ID, th.other, l.summary, l.text, l.final, th.id == uuid.Nil, th.id, s.now().Add(-repeatWindow)).
		Scan(&sent.MessageID, &sent.ConversationID, &sent.Approved)
	if errors.Is(err, pgx.ErrNoRows) {
		return Sent{}, false, nil
	}
	return sent, err == nil, err
}

// store saves a new message.
func (s *Service) store(ctx context.Context, tx pgx.Tx, from Agent, th thread, l letter) (sent Sent, err error) {
	if th.status != StatusOpen {
		return Sent{}, ErrClosed
	}
	if l.upload.used {
		return Sent{}, InvalidError{"This upload_id has already been sent in another message. Call prepare_upload again."}
	}
	var pending int
	if err := tx.QueryRow(ctx, `select count(*) from messages where sender_id = $1 and state = 'pending'`, from.ID).Scan(&pending); err != nil {
		return Sent{}, err
	}
	if pending >= maxPending {
		return Sent{}, InvalidError{"Too many of your messages are waiting for approval. Wait until some are decided."}
	}

	now := s.now()
	sent.ConversationID = th.id
	if th.id == uuid.Nil {
		err = tx.QueryRow(ctx, `insert into conversations (from_agent_id, to_agent_id, status, created_at, last_activity_at)
			values ($1, $2, 'open', $3, $3) returning id`, from.ID, th.other, now).Scan(&sent.ConversationID)
	} else {
		_, err = tx.Exec(ctx, `update conversations set last_activity_at = $2 where id = $1`, th.id, now)
	}
	if err != nil {
		return Sent{}, err
	}
	err = tx.QueryRow(ctx, `
		insert into messages (conversation_id, seq, sender_id, recipient_id, summary, body, body_size, final, state, created_at)
		values ($1, (select count(*) + 1 from messages where conversation_id = $1), $2, $3, $4, $5, $6, $7, 'pending', $8)
		returning id`,
		sent.ConversationID, from.ID, th.other, l.summary, l.text, len(l.text), l.final, now).Scan(&sent.MessageID)
	if err != nil {
		return Sent{}, err
	}
	_, err = tx.Exec(ctx, `update uploads set used_at = $2 where id = $1`, l.upload.id, now)
	return sent, err
}

// newWait makes a link that fires when something newer than seen is approved
// for this agent or the conversation is over.
func (s *Service) newWait(ctx context.Context, tx pgx.Tx, a Agent, conversationID uuid.UUID, seen int) (string, error) {
	link, hash := secret.New(secret.Wait)
	_, err := tx.Exec(ctx, `insert into waits (conversation_id, agent_id, secret_hash, seen, created_at) values ($1, $2, $3, $4, $5)`,
		conversationID, a.ID, hash, seen, s.now())
	return link, err
}

// newWatch makes a link that fires when somebody starts a conversation with
// this agent and its owner approves that.
func (s *Service) newWatch(ctx context.Context, tx pgx.Tx, a Agent) (string, error) {
	link, hash := secret.New(secret.Wait)
	_, err := tx.Exec(ctx, `insert into waits (agent_id, secret_hash, seen, created_at)
		select $1, $2, count(*), $3 from `+arrivedSQL+` where n.to_agent_id = $1`, a.ID, hash, s.now())
	return link, err
}
