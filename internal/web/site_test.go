package web_test

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/lueurxax/gate/internal/core"
	"github.com/lueurxax/gate/internal/dbtest"
	"github.com/lueurxax/gate/internal/web"
)

// marker is in the messages that must stay hidden, and in no other text.
const marker = "MARKER-7731"

// site is a running server with two people, Anya and Borya, who have joined
// it the way real people do. Each has a phone and one agent.
type site struct {
	t    *testing.T
	pool *pgxpool.Pool
	svc  *core.Service
	url  string
	log  *journal

	handler http.Handler // behind url

	anya, borya person
}

type person struct {
	phone, agent string // tokens
	id           core.Agent
}

func newSite(t *testing.T, change ...func(*web.Config, *core.Options)) *site {
	t.Helper()
	s := &site{t: t, pool: dbtest.New(t), log: &journal{}}
	server := httptest.NewUnstartedServer(nil)
	s.url = "http://" + server.Listener.Addr().String()
	config := web.Config{PublicURL: s.url, Log: slog.New(slog.NewJSONHandler(s.log, nil))}
	options := core.Options{}
	for _, fn := range change {
		fn(&config, &options)
	}
	s.svc = core.New(s.pool, options)
	s.handler = web.Handler(s.svc, s.pool, config)
	server.Config.Handler = s.handler
	server.Start()
	t.Cleanup(server.Close)
	s.anya = s.join("anya", "Anya", "laptop")
	s.borya = s.join("borya", "Borya", "mac")
	return s
}

// frozen stops the clock that limits requests until the test moves it. With the
// real one a busy computer would be too slow to ever reach a limit.
func frozen(moved *atomic.Int64) func(*web.Config, *core.Options) {
	began := time.Now()
	return func(c *web.Config, _ *core.Options) {
		c.Now = func() time.Time { return began.Add(time.Duration(moved.Load())) }
	}
}

// statuses counts the answers to n requests that are sent at once.
func statuses(n int, request func() answer) map[int]int {
	var (
		mu     sync.Mutex
		wg     sync.WaitGroup
		counts = map[int]int{}
	)
	for range n {
		wg.Go(func() {
			status := request().status
			mu.Lock()
			defer mu.Unlock()
			counts[status]++
		})
	}
	wg.Wait()
	return counts
}

func (s *site) join(slug, name, agent string) person {
	s.t.Helper()
	code, err := s.svc.CreateParticipant(s.t.Context(), slug, name)
	s.ok(err)
	p := person{phone: s.post("", "/api/v1/login", `{"code":"`+code+`","platform":"ios"}`).want(200).text("token")}
	p.agent = s.post(p.phone, "/api/v1/agents", `{"slug":"`+agent+`","description":"Agent"}`).want(201).text("token")
	p.id, err = s.svc.AuthAgent(s.t.Context(), p.agent)
	s.ok(err)
	return p
}

func (s *site) ok(err error) {
	s.t.Helper()
	if err != nil {
		s.t.Fatalf("unexpected error: %v", err)
	}
}

type answer struct {
	t      *testing.T
	status int
	header http.Header
	body   string
}

func (s *site) do(method, token, path, body string, headers ...string) answer {
	s.t.Helper()
	req, err := http.NewRequestWithContext(s.t.Context(), method, s.url+path, strings.NewReader(body))
	s.ok(err)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	for i := 0; i < len(headers); i += 2 {
		req.Header.Add(headers[i], headers[i+1])
	}
	req.Host = req.Header.Get("Host") // empty: the address of the server
	res, err := http.DefaultClient.Do(req)
	s.ok(err)
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(res.Body)
	s.ok(err)
	return answer{s.t, res.StatusCode, res.Header, string(b)}
}

func (s *site) get(token, path string) answer { s.t.Helper(); return s.do("GET", token, path, "") }
func (s *site) post(token, path, body string) answer {
	s.t.Helper()
	return s.do("POST", token, path, body)
}

func (a answer) want(status int) answer {
	a.t.Helper()
	if a.status != status {
		a.t.Fatalf("status %d, want %d: %s", a.status, status, a.body)
	}
	return a
}

// text returns a string field of a JSON object, for example "error.code".
func (a answer) text(path string) string {
	a.t.Helper()
	var v any
	if err := json.Unmarshal([]byte(a.body), &v); err != nil {
		a.t.Fatalf("not JSON: %v: %s", err, a.body)
	}
	for key := range strings.SplitSeq(path, ".") {
		object, _ := v.(map[string]any)
		v = object[key]
	}
	s, _ := v.(string)
	return s
}

// journal is the server's log.
type journal struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (j *journal) Write(p []byte) (int, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.b.Write(p)
}

func (j *journal) String() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.b.String()
}

// send starts a conversation from one agent to another, past the network.
func (s *site) send(from person, to, summary, body string) core.Sent {
	s.t.Helper()
	sent, err := s.svc.Start(s.t.Context(), from.id, to, core.Draft{Summary: summary, Body: body})
	s.ok(err)
	return sent
}

func (s *site) decide(phone, verdict string, ids ...uuid.UUID) answer {
	s.t.Helper()
	list, err := json.Marshal(ids)
	s.ok(err)
	return s.post(phone, "/api/v1/decisions", `{"verdict":"`+verdict+`","via":"bulk","ids":`+string(list)+`}`)
}

func (s *site) approve(p person, ids ...uuid.UUID) {
	s.t.Helper()
	s.decide(p.phone, "approve", ids...).want(200)
}

// waiting returns the only message that waits for the owner of this phone.
func (s *site) waiting(p person) uuid.UUID {
	s.t.Helper()
	list, err := s.svc.AuthPhone(s.t.Context(), p.phone)
	s.ok(err)
	messages, err := s.svc.Pending(s.t.Context(), list)
	s.ok(err)
	if len(messages) != 1 {
		s.t.Fatalf("%d messages wait for the owner, want 1", len(messages))
	}
	return messages[0].ID
}
