package web_test

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/lueurxax/gate/internal/core"
	"github.com/lueurxax/gate/internal/web"
)

// wire is a connection without an HTTP client: no decent client would send
// what these tests need.
type wire struct {
	t *testing.T
	c net.Conn
	r *bufio.Reader
}

func (s *site) dial(t *testing.T) *wire {
	t.Helper()
	c, err := net.Dial("tcp", strings.TrimPrefix(s.url, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return &wire{t, c, bufio.NewReader(c)}
}

func (w *wire) send(text string) {
	w.t.Helper()
	if _, err := io.WriteString(w.c, text); err != nil {
		w.t.Fatalf("the server doesn't take %q: %v", text, err)
	}
}

// answer reads the next answer, which must not take long.
func (w *wire) answer() answer {
	w.t.Helper()
	_ = w.c.SetReadDeadline(time.Now().Add(30 * time.Second)) // a busy computer may be slow
	res, err := http.ReadResponse(w.r, nil)
	if err != nil {
		w.t.Fatalf("no answer: %v", err)
	}
	body, err := io.ReadAll(res.Body)
	if err != nil {
		w.t.Fatalf("half an answer: %v", err)
	}
	return answer{w.t, res.StatusCode, res.Header, string(body)}
}

func (w *wire) wantClosed() {
	w.t.Helper()
	if _, err := w.r.ReadByte(); !errors.Is(err, io.EOF) {
		w.t.Errorf("the server keeps the connection: %v", err)
	}
}

// request writes the head of a request.
func request(line, token string, headers ...string) string {
	head := line + " HTTP/1.1\r\nHost: gate\r\n"
	if token != "" {
		head += "Authorization: Bearer " + token + "\r\n"
	}
	for _, header := range headers {
		head += header + "\r\n"
	}
	return head + "\r\n"
}

func withBody(line, token, body string) string {
	return request(line, token, fmt.Sprintf("Content-Length: %d", len(body))) + body
}

// login can be read and is refused with a 401.
const login = `{"code":"gti_unknown","platform":"ios"}`

// Without this a stranger could fill the memory with requests that never end.
func TestUnreadBodyIsNotAwaited(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	for _, route := range []struct {
		line, token string
		status      int
	}{
		{"POST /no/such/place", "", 404},
		{"POST /w/gtw_unknown", "", 405},
		{"GET /w/gtw_unknown", "", 200},
		{"PUT /u/gtu_unknown", "", 404},
		{"POST /api/v1/decisions", "gtp_unknown", 401},
		{"GET /api/v1/pending", "", 401},
		{"POST /mcp", "gta_unknown", 401},
		{"GET /healthz", "", 200},
		{"GET /readyz", "", 200},
	} {
		for name, rest := range map[string]string{
			"length": request(route.line, route.token, "Content-Length: 200000") + "the rest never comes",
			"chunks": request(route.line, route.token, "Transfer-Encoding: chunked") + "5\r\nthe r\r\n",
			"expect": request(route.line, route.token, "Content-Length: 200000", "Expect: 100-continue"),
		} {
			t.Run(route.line+" "+name, func(t *testing.T) {
				t.Parallel()
				conn := s.dial(t)
				conn.send(rest)
				conn.answer().want(route.status)
				conn.wantClosed()
			})
		}
	}
}

// net/http listens to a connection while a request is being served, to notice
// that the client has gone. Whoever disturbs it then breaks all the requests
// that follow on this connection.
func TestConnectionServesNextRequest(t *testing.T) {
	t.Parallel()
	var clock atomic.Int64
	began := time.Now()
	s := newSite(t, func(c *web.Config, _ *core.Options) {
		c.Now = func() time.Time { return began.Add(time.Duration(clock.Add(1)) * time.Second) } // no request is one too many
	})
	for range 10 {
		s.send(s.anya, "borya/mac", strings.Repeat("long ", 50), "b") // net/http sends an answer over 2 KB before its handler ends
	}
	ids := `"` + strings.Repeat(uuid.NewString()+`","`, 99) + uuid.NewString() + `"`
	decisions := `{"verdict":"approve","via":"bulk","ids":[` + ids + `]}`
	conn := s.dial(t)
	for range 5 {
		for name, c := range map[string]struct {
			parts  []string // that arrive one by one
			status int
		}{
			"no body":         {[]string{request("GET /api/v1/agents", s.borya.phone)}, 200},
			"a body":          {[]string{withBody("POST /api/v1/login", "", login)}, 401},
			"a late body":     {[]string{request("POST /api/v1/login", "", fmt.Sprintf("Content-Length: %d", len(login))), login[:10], login[10:]}, 401},
			"chunks":          {[]string{request("POST /api/v1/decisions", s.borya.phone, "Transfer-Encoding: chunked") + fmt.Sprintf("%x\r\n", len(decisions)) + decisions, "\r\n", "0\r\n\r\n"}, 200},
			"an unread body":  {[]string{withBody("POST /no/such/place", "", "text")}, 404},
			"and long answer": {[]string{withBody("GET /api/v1/pending", s.borya.phone, "text")}, 200},
		} {
			for i, part := range c.parts {
				if i > 0 {
					time.Sleep(10 * time.Millisecond)
				}
				conn.send(part)
			}
			if a := conn.answer(); a.status != c.status || a.header.Get("Connection") != "" {
				t.Fatalf("%s: %d, Connection: %q, want %d on a connection that stays: %s", name, a.status, a.header.Get("Connection"), c.status, a.body)
			}
			conn.send(request("GET /api/v1/agents", s.borya.phone)) // asks the database
			if a := conn.answer(); a.status != 200 {
				t.Fatalf("the request after %s: %d %s", name, a.status, a.body)
			}
		}
	}
}

func TestSlowLoginIsCutOff(t *testing.T) {
	t.Parallel()
	s := newSite(t, func(c *web.Config, _ *core.Options) { c.LoginWithin = 200 * time.Millisecond })
	conn := s.dial(t)
	began := time.Now()
	conn.send(request("POST /api/v1/login", "", "Content-Length: 100") + `{"code":`)
	a := conn.answer().want(408)
	if took := time.Since(began); took < 200*time.Millisecond {
		t.Errorf("the login had only %s", took)
	}
	wantJSON(t, "a slow login", a, `{"error":{"code":"timeout","message":"The request took too long. Try again."}}`)
	conn.wantClosed()
	if log := s.log.String(); strings.Contains(log, `"level":"ERROR"`) || !strings.Contains(log, `"status":408`) {
		t.Errorf("the log must have the status and no error of ours:\n%s", log)
	}
}

func TestSlowUploadIsCutOff(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	server := httptest.NewUnstartedServer(s.handler)
	server.Config.ReadTimeout = 200 * time.Millisecond
	server.Start()
	t.Cleanup(server.Close)
	s.url = server.URL
	_, link, err := s.svc.PrepareUpload(t.Context(), s.anya.id)
	s.ok(err)
	conn := s.dial(t)
	conn.send(request("PUT /u/"+link, "", "Content-Length: 100") + "# Plan")
	if a := conn.answer().want(408); a.body != "The file took too long to arrive. Run the command again.\n" {
		t.Errorf("a slow upload: %q", a.body)
	}
	if log := s.log.String(); strings.Contains(log, `"level":"ERROR"`) {
		t.Errorf("the log has an error that isn't ours:\n%s", log)
	}
	s.do("PUT", "", "/u/"+link, "# Plan").want(200) // the same command
}

// The five seconds are for the body. The database may need longer.
func TestLoginMayTakeLongerThanItsBody(t *testing.T) {
	t.Parallel()
	const within = 200 * time.Millisecond
	var slow atomic.Bool
	s := newSite(t, func(c *web.Config, o *core.Options) {
		c.LoginWithin = within
		o.Now = func() time.Time {
			if slow.Load() {
				time.Sleep(2 * within)
			}
			return time.Now()
		}
	})
	code, err := s.svc.Reinvite(t.Context(), "borya")
	s.ok(err)
	slow.Store(true)
	conn := s.dial(t)
	conn.send(withBody("POST /api/v1/login", "", `{"code":"`+code+`","platform":"ios"}`))
	conn.answer().want(200)
}

func TestOpenRequestsAreLimited(t *testing.T) {
	t.Parallel()
	s := newSite(t, quick(30*time.Second, 10*time.Millisecond), func(c *web.Config, _ *core.Options) { c.MaxOpen = 2 })
	list := func() answer { t.Helper(); return s.get(s.anya.phone, "/api/v1/pending") }

	// A wait counts too. It is open as soon as it has asked the database.
	link := s.send(s.anya, "borya/mac", "s", "b").WaitSecret
	asked := s.pool.Stat().AcquireCount()
	waiting := s.dial(t)
	waiting.send(request("GET /w/"+link, ""))
	for deadline := time.Now().Add(5 * time.Second); s.pool.Stat().AcquireCount() == asked; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the wait doesn't begin")
		}
	}
	list().want(200)

	// So is a login that has been told to go on.
	slow := s.dial(t)
	slow.send(request("POST /api/v1/login", "", fmt.Sprintf("Content-Length: %d", len(login)), "Expect: 100-continue"))
	slow.answer().want(100)
	refused := list().want(503)
	wantJSON(t, "one request too many", refused, `{"error":{"code":"busy","message":"The server is busy. Wait a moment."}}`)
	if refused.header.Get("Retry-After") == "" {
		t.Error("no Retry-After")
	}
	s.get("", "/w/"+link).want(503)
	s.get("", "/no/such/place").want(503)
	s.get("", "/healthz").want(200)
	s.get("", "/readyz").want(200)

	slow.send(login)
	slow.answer().want(401)
	list().want(200)
}

// Anybody can begin many logins and send them slowly. Then there is no room for
// another one, but those who are signed in notice nothing.
func TestSlowLoginsLeaveRoomForOthers(t *testing.T) {
	t.Parallel()
	s := newSite(t, func(c *web.Config, _ *core.Options) { c.MaxOpen, c.MaxLogins = 3, 2 })
	begin := func() answer {
		conn := s.dial(t)
		conn.send(request("POST /api/v1/login", "", fmt.Sprintf("Content-Length: %d", len(login)), "Expect: 100-continue"))
		return conn.answer()
	}
	begin().want(100)
	begin().want(100)
	refused := begin().want(503)
	wantJSON(t, "one login too many", refused, `{"error":{"code":"busy","message":"The server is busy. Wait a moment."}}`)
	s.get(s.anya.phone, "/api/v1/pending").want(200)
}
