package core_test

import (
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lueurxax/gate/internal/core"
	"github.com/lueurxax/gate/internal/dbtest"
)

// world is a server with two people, Anya and Borya. Each has a phone and one
// agent: anya/laptop and borya/mac. Time moves only when a test moves it.
type world struct {
	t    *testing.T
	pool *pgxpool.Pool
	svc  *core.Service
	now  time.Time

	anya, borya person
}

type person struct {
	phone      core.Phone
	phoneToken string
	agent      core.Agent
	agentToken string
}

func newWorld(t *testing.T) *world {
	t.Helper()
	w := &world{t: t, pool: dbtest.New(t), now: time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)}
	w.svc = core.New(w.pool, core.Options{Now: func() time.Time { return w.now }})
	w.anya = w.join("anya", "Anya", "laptop", "Anya's laptop")
	w.borya = w.join("borya", "Borya", "mac", "Borya's Mac")
	return w
}

func (w *world) join(slug, name, agent, description string) person {
	w.t.Helper()
	code, err := w.svc.CreateParticipant(w.t.Context(), slug, name)
	w.ok(err)
	var p person
	p.phoneToken, p.phone = w.login(code)
	p.agentToken, p.agent = w.newAgent(p.phone, agent, description)
	return p
}

func (w *world) login(code string) (string, core.Phone) {
	w.t.Helper()
	token, _, err := w.svc.Login(w.t.Context(), code, "ios")
	w.ok(err)
	phone, err := w.svc.AuthPhone(w.t.Context(), token)
	w.ok(err)
	return token, phone
}

func (w *world) newAgent(by core.Phone, slug, description string) (string, core.Agent) {
	w.t.Helper()
	token, err := w.svc.CreateAgent(w.t.Context(), by, slug, description)
	w.ok(err)
	agent, err := w.svc.AuthAgent(w.t.Context(), token)
	w.ok(err)
	return token, agent
}

func (w *world) advance(d time.Duration) { w.now = w.now.Add(d) }

func (w *world) ok(err error) {
	w.t.Helper()
	if err != nil {
		w.t.Fatalf("unexpected error: %v", err)
	}
}

// fails checks that err is the wanted one.
func (w *world) fails(what string, err, want error) {
	w.t.Helper()
	if !errors.Is(err, want) {
		w.t.Errorf("%s: got error %v, want %v", what, err, want)
	}
}

// invalid checks that err explains to the caller what is wrong.
func (w *world) invalid(what string, err error) {
	w.t.Helper()
	if e, ok := errors.AsType[core.InvalidError](err); !ok || e.Msg == "" {
		w.t.Errorf("%s: got error %v, want an InvalidError with a text", what, err)
	}
}

const (
	kb      = 1024
	quarter = 15 * time.Minute // how long an upload link lives
)

// draft is a small valid message.
func draft(text string) core.Draft {
	return core.Draft{Summary: "Summary: " + text, Body: "Text: " + text}
}

func (w *world) start(from person, to string, d core.Draft) core.Sent {
	w.t.Helper()
	sent, err := w.svc.Start(w.t.Context(), from.agent, to, d)
	w.ok(err)
	return sent
}

func (w *world) reply(from person, conversation uuid.UUID, after int, d core.Draft) core.Sent {
	w.t.Helper()
	sent, err := w.svc.Reply(w.t.Context(), from.agent, conversation, after, d)
	w.ok(err)
	return sent
}

// upload puts a file on the server and returns its upload ID.
func (w *world) upload(p person, content string) string {
	w.t.Helper()
	id, link, err := w.svc.PrepareUpload(w.t.Context(), p.agent)
	w.ok(err)
	w.ok(w.svc.PutUpload(w.t.Context(), link, []byte(content)))
	return id
}

type storedMessage struct {
	Summary, Body, State string
	Size, Seq            int
}

func (w *world) stored(message uuid.UUID) (m storedMessage) {
	w.t.Helper()
	w.ok(w.pool.QueryRow(w.t.Context(), `select summary, body, state, body_size, seq from messages where id = $1`, message).
		Scan(&m.Summary, &m.Body, &m.State, &m.Size, &m.Seq))
	return m
}

func (w *world) messages() (n int) {
	w.t.Helper()
	w.ok(w.pool.QueryRow(w.t.Context(), `select count(*) from messages`).Scan(&n))
	return n
}

// decide applies a verdict and returns the outcomes in the order of ids.
func (w *world) decide(p person, v core.Verdict, ids ...uuid.UUID) (outcomes []string) {
	w.t.Helper()
	results, err := w.svc.Decide(w.t.Context(), p.phone, v, core.ViaBulk, ids)
	w.ok(err)
	for i, r := range results {
		if r.ID != ids[i] {
			w.t.Errorf("result %d is about another message", i)
		}
		outcomes = append(outcomes, r.Outcome)
	}
	return outcomes
}

func (w *world) approve(p person, ids ...uuid.UUID) {
	w.t.Helper()
	for i, outcome := range w.decide(p, core.Approve, ids...) {
		if outcome != "approved" {
			w.t.Fatalf("approving message %d of %d: %s", i+1, len(ids), outcome)
		}
	}
}

func (w *world) status(conversation uuid.UUID) (s core.Status) {
	w.t.Helper()
	w.ok(w.pool.QueryRow(w.t.Context(), `select status from conversations where id = $1`, conversation).Scan(&s))
	return s
}

func (w *world) wantStatus(what string, conversation uuid.UUID, want core.Status) {
	w.t.Helper()
	if got := w.status(conversation); got != want {
		w.t.Errorf("%s: the conversation is %s, want %s", what, got, want)
	}
}

func (w *world) pending(p person) []core.PendingMessage {
	w.t.Helper()
	list, err := w.svc.Pending(w.t.Context(), p.phone)
	w.ok(err)
	return list
}

// warm opens all connections of the pool, so that goroutines really overlap.
func (w *world) warm() {
	w.t.Helper()
	for range w.pool.Config().MaxConns {
		c, err := w.pool.Acquire(w.t.Context())
		w.ok(err)
		defer c.Release()
	}
}

// together runs the functions at the same time and waits for them.
func together(fns ...func()) {
	var ready, done sync.WaitGroup
	ready.Add(len(fns))
	for _, fn := range fns {
		done.Go(func() {
			ready.Done()
			ready.Wait()
			fn()
		})
	}
	done.Wait()
}

// read reads a conversation from the start, or after the given cursor.
func (w *world) read(p person, conversation uuid.UUID, after ...int) core.Conversation {
	w.t.Helper()
	var cursor *int
	if len(after) > 0 {
		cursor = &after[0]
	}
	c, err := w.svc.Read(w.t.Context(), p.agent, conversation, cursor)
	w.ok(err)
	return c
}

// wantMessages compares messages written as "from | summary | body | state".
func (w *world) wantMessages(what string, got []core.ReadMessage, want ...string) {
	w.t.Helper()
	var lines []string
	for _, m := range got {
		from := m.From
		if m.Mine {
			from = "me"
		}
		lines = append(lines, from+" | "+m.Summary+" | "+m.Body+" | "+m.State)
	}
	if !slices.Equal(lines, want) {
		w.t.Errorf("%s: got %q, want %q", what, lines, want)
	}
}

func (w *world) inbox(p person) core.AgentInbox {
	w.t.Helper()
	inbox, err := w.svc.Inbox(w.t.Context(), p.agent, false)
	w.ok(err)
	return inbox
}

// watch returns a link that waits for new conversations.
func (w *world) watch(p person) string {
	w.t.Helper()
	inbox, err := w.svc.Inbox(w.t.Context(), p.agent, true)
	w.ok(err)
	return inbox.WaitSecret
}

func (w *world) wantWait(what, link string, want core.WaitState) core.WaitResult {
	w.t.Helper()
	r, err := w.svc.CheckWait(w.t.Context(), link)
	w.ok(err)
	if r.State != want {
		w.t.Errorf("%s: the wait is %v, want %v", what, r.State, want)
	}
	return r
}

// plain is a draft whose summary and body are easy to compare.
func plain(text string) core.Draft { return core.Draft{Summary: "s" + text, Body: "b" + text} }

func final(d core.Draft) core.Draft {
	d.Final = true
	return d
}
