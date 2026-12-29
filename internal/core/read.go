package core

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// inboxTTL is how long a closed conversation without news stays in the inbox.
const inboxTTL = 7 * 24 * time.Hour

// Conversation is a conversation as one of its agents may see it: messages
// from the other side appear only after the owner's approval.
type Conversation struct {
	ID       uuid.UUID
	With     string // the address of the other agent
	Status   Status
	Purged   bool          // the texts are deleted, see Sweep
	Messages []ReadMessage // in the order they were sent
	Cursor   int           // the number of the last message delivered to this agent

	// WaitingForOwner counts all messages to this agent that its owner hasn't
	// decided on, without saying which conversations they are from.
	WaitingForOwner int
	WaitSecret      string // empty when the conversation is over
}

type ReadMessage struct {
	From                 string
	Mine                 bool
	Summary, Body, State string
	Final                bool
	SentAt               time.Time
}

// Read returns a conversation and marks what it delivers as read. Without
// after it returns everything, the agent's own messages too, so a new session
// can pick up the context. With after it returns only the other side's
// messages with a greater number and, once the conversation is over, the
// agent's own messages that didn't get through, without their text.
func (s *Service) Read(ctx context.Context, a Agent, conversationID uuid.UUID, after *int) (Conversation, error) {
	c := Conversation{ID: conversationID}
	err := s.write(ctx, func(tx pgx.Tx) error {
		if err := liveAgent(ctx, tx, a); err != nil {
			return err
		}
		th, err := findThread(ctx, tx, a, conversationID)
		if err != nil {
			return err
		}
		if after != nil {
			if err := th.checkAfter(*after); err != nil {
				return err
			}
		}
		c.With, c.Status, c.Purged, c.Cursor = th.with, th.status, th.purged, th.delivered

		rows, _ := tx.Query(ctx, `
			select p.slug || '/' || f.slug, m.sender_id = $2, m.summary,
				case when m.sender_id = $2 and $3::integer is not null then '' else m.body end,
				`+stateSQL+`, m.final, m.created_at
			from messages m join agents f on f.id = m.sender_id join participants p on p.id = f.participant_id
			where m.conversation_id = $1 and (
				m.recipient_id = $2 and m.state = 'approved' and m.delivery_no > coalesce($3, 0) or
				m.sender_id = $2 and ($3 is null or $4 and m.state in ('rejected', 'withdrawn', 'expired')))
			order by m.seq`, conversationID, a.ID, after, th.closed())
		if c.Messages, err = pgx.CollectRows(rows, pgx.RowToStructByPos[ReadMessage]); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `update messages set read_at = $3
			where conversation_id = $1 and recipient_id = $2 and state = 'approved' and read_at is null`, conversationID, a.ID, s.now())
		if err != nil {
			return err
		}
		if c.WaitingForOwner, err = waitingForOwner(ctx, tx, a); err != nil {
			return err
		}
		if !th.closed() {
			c.WaitSecret, err = s.newWait(ctx, tx, a, conversationID, th.delivered)
		}
		return err
	})
	if err != nil {
		return Conversation{}, err
	}
	return c, nil
}

func waitingForOwner(ctx context.Context, tx pgx.Tx, a Agent) (n int, err error) {
	err = tx.QueryRow(ctx, `select count(*) from messages where recipient_id = $1 and state = 'pending'`, a.ID).Scan(&n)
	return n, err
}

// AgentInbox is what an agent finds when it asks for news.
type AgentInbox struct {
	Conversations   []InboxItem // the newest first
	WaitingForOwner int         // see Conversation
	WaitSecret      string      // opens the wait for new conversations, empty if nobody asked for it
}

// InboxItem describes a conversation only by what its agent may know: its own
// messages and the approved ones from the other side.
type InboxItem struct {
	ConversationID uuid.UUID `json:"conversation_id"`
	With           string    `json:"with"`
	Status         Status    `json:"status"`
	Unread         int       `json:"unread"`
	LatestSummary  string    `json:"latest_summary"` // of the last approved message, written by the other side
	LastMessageAt  time.Time `json:"last_message_at"`
}

// Inbox lists the conversations that go on, those closed in the last days and
// any with unread messages whose text is still kept. With wait it also makes a
// link, which fires for every conversation that isn't in this list yet.
func (s *Service) Inbox(ctx context.Context, a Agent, wait bool) (inbox AgentInbox, err error) {
	run := s.read
	if wait {
		run = s.write
	}
	err = run(ctx, func(tx pgx.Tx) error {
		if err := liveAgent(ctx, tx, a); err != nil {
			return err
		}
		// last_at is null when the agent has written nothing and nothing is
		// approved for it: then it must not know about the conversation.
		rows, _ := tx.Query(ctx, `
			select c.id, p.slug || '/' || o.slug, c.status, m.unread, coalesce(m.latest, ''), m.last_at
			from conversations c
				join agents o on o.id = case c.from_agent_id when $1 then c.to_agent_id else c.from_agent_id end
				join participants p on p.id = o.participant_id
				cross join lateral (
					select count(*) filter (where recipient_id = $1 and state = 'approved' and read_at is null) as unread,
						(array_agg(summary order by delivery_no desc) filter (where recipient_id = $1 and state = 'approved'))[1] as latest,
						max(case when sender_id = $1 then created_at when state = 'approved' then decided_at end) as last_at
					from messages where conversation_id = c.id
				) m
			where $1 in (c.from_agent_id, c.to_agent_id) and m.last_at is not null
				and (c.closed_at is null or c.closed_at > $2 or m.unread > 0 and c.purged_at is null)
			order by m.last_at desc`, a.ID, s.now().Add(-inboxTTL))
		if inbox.Conversations, err = pgx.CollectRows(rows, pgx.RowToStructByPos[InboxItem]); err != nil {
			return err
		}
		if inbox.WaitingForOwner, err = waitingForOwner(ctx, tx, a); err != nil {
			return err
		}
		if wait {
			inbox.WaitSecret, err = s.newWatch(ctx, tx, a)
		}
		return err
	})
	if err != nil {
		return AgentInbox{}, err
	}
	return inbox, nil
}
