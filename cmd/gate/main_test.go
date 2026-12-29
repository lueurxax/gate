package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"maps"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lueurxax/gate/internal/core"
	"github.com/lueurxax/gate/internal/dbtest"
	"github.com/lueurxax/gate/internal/web"
)

// output collects what a command prints, also while it is still running.
type output struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.b.Write(p)
}

func (o *output) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.b.String()
}

// command runs gate with the given environment and returns the exit code and
// everything it has printed.
func command(ctx context.Context, env map[string]string, args ...string) (code int, out, errors string) {
	var o, e output
	code = run(ctx, args, func(name string) string { return env[name] }, &o, &e)
	return code, o.String(), e.String()
}

func newEnv(t *testing.T) (map[string]string, *core.Service) {
	pool := dbtest.New(t)
	return map[string]string{"DATABASE_URL": pool.Config().ConnString(), "PUBLIC_URL": "https://gate.example/"}, core.New(pool, core.Options{})
}

func TestInviteNameTakenPointsToFor(t *testing.T) {
	t.Parallel()
	env, svc := newEnv(t)
	code, out, errs := command(t.Context(), env, "invite", "--name", "Anya")
	link := regexp.MustCompile(`(?m)^gate://join\?server=https%3A%2F%2Fgate\.example&code=(gti_\S+)$`).FindStringSubmatch(out)
	if code != 0 || link == nil || !strings.Contains(out, "▄") || !strings.Contains(out, "anya") {
		t.Fatalf("invite: %d\n%s%s", code, out, errs)
	}
	phone, name, err := svc.Login(t.Context(), link[1], "ios")
	if err != nil || name != "Anya" {
		t.Fatalf("the invite doesn't work: %q, %v", name, err)
	}

	// A namesake must not get into somebody else's account.
	code, out, errs = command(t.Context(), env, "invite", "--name", "Anya")
	if code != 1 || !strings.Contains(errs, "--for anya") || strings.Contains(out, "gti_") {
		t.Errorf("the name is taken: %d\n%s%s", code, out, errs)
	}
	if _, err := svc.AuthPhone(t.Context(), phone); err != nil {
		t.Errorf("Anya's phone is cut off: %v", err)
	}
	code, out, errs = command(t.Context(), env, "invite", "--for", "anya")
	if code != 0 || !strings.Contains(out, "gti_") {
		t.Errorf("a new phone: %d\n%s%s", code, out, errs)
	}
	if _, err := svc.AuthPhone(t.Context(), phone); err == nil {
		t.Error("the old phone still works")
	}
	if code, _, errs = command(t.Context(), env, "invite", "--for", "vitya"); code != 1 || !strings.Contains(errs, "vitya") {
		t.Errorf("an unknown person: %d %s", code, errs)
	}
}

func TestDisableAndStats(t *testing.T) {
	t.Parallel()
	env, svc := newEnv(t)
	invite, err := svc.CreateParticipant(t.Context(), "anya", "Anya")
	if err != nil {
		t.Fatal(err)
	}
	phone, _, err := svc.Login(t.Context(), invite, "ios")
	if err != nil {
		t.Fatal(err)
	}
	if code, out, errs := command(t.Context(), env, "stats"); code != 0 || !strings.HasPrefix(out, "Conversations: 0, messages: 0\n") {
		t.Errorf("stats: %d\n%s%s", code, out, errs)
	}
	if code, out, errs := command(t.Context(), env, "disable", "anya"); code != 0 {
		t.Errorf("disable: %d\n%s%s", code, out, errs)
	}
	if _, err := svc.AuthPhone(t.Context(), phone); err == nil {
		t.Error("the phone of a disabled person still works")
	}
	if code, _, errs := command(t.Context(), env, "disable", "vitya"); code != 1 || !strings.Contains(errs, "vitya") {
		t.Errorf("an unknown person: %d %s", code, errs)
	}
}

func TestWrongCommandsExplainThemselves(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{nil, {"help"}, {"invite"}, {"invite", "--name", "Anya", "--for", "anya"}, {"disable"}, {"disable", "a", "b"}, {"invite", "anya"}, {"serve", "now"}} {
		if code, _, errs := command(t.Context(), nil, args...); code != 2 || !strings.Contains(errs, "gate invite --name") || !strings.Contains(errs, "\n  RULES ") {
			t.Errorf("gate %v: %d %q, want 2 and the usage", args, code, errs)
		}
	}
	for _, name := range []string{"stats", "serve"} {
		if code, _, errs := command(t.Context(), map[string]string{"PUBLIC_URL": "https://gate.example"}, name); code != 1 || !strings.Contains(errs, "DATABASE_URL") {
			t.Errorf("gate %s without a database: %d %s", name, code, errs)
		}
	}
}

func TestPublicURLIsChecked(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"https://gate.example":   "https://gate.example",
		"https://gate.example/":  "https://gate.example",
		"https://gate.example:8": "https://gate.example:8",
		"http://localhost:8080":  "http://localhost:8080",
		"http://127.0.0.1:8080/": "http://127.0.0.1:8080",
	} {
		if got, err := publicURL(in); err != nil || got != want {
			t.Errorf("%s: %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{
		"", "gate.example", "http://gate.example", "http://localhost.evil.example", "ftp://gate.example", "https://",
		"https://gate.example/path", "https://gate.example?a=b", "https://gate.example#a", "https://user@gate.example", "https://gate.example/;ls", "https://$(ls)",
	} {
		if got, err := publicURL(bad); err == nil || !strings.Contains(err.Error(), "PUBLIC_URL") {
			t.Errorf("%q: %q, %v; want an error about PUBLIC_URL", bad, got, err)
		}
	}
	env := map[string]string{"DATABASE_URL": "postgres://nowhere.invalid/x", "PUBLIC_URL": "http://gate.example"}
	for _, args := range [][]string{{"serve"}, {"invite", "--name", "Anya"}} {
		if code, _, errs := command(t.Context(), env, args...); code != 1 || !strings.Contains(errs, "PUBLIC_URL") {
			t.Errorf("gate %v: %d %s", args, code, errs)
		}
	}
}

func TestRulesReachAgentsOrStopServer(t *testing.T) {
	t.Parallel()
	env, svc := newEnv(t)
	env["RULES"] = strings.Repeat("ø", web.MaxRules+1)
	ctx, stop := context.WithTimeout(t.Context(), 20*time.Second) // a server that has started would run forever
	defer stop()
	if code, _, errs := command(ctx, env, "serve"); code != 1 || !strings.Contains(errs, "RULES has 301 characters") || !strings.Contains(errs, "300") {
		t.Errorf("rules that don't fit: %d %s", code, errs)
	}

	most := strings.Repeat("ø", web.MaxRules-len("Only plans and dates."))
	env["RULES"] = "  Only plans\n  and dates." + most + "\n" // as a block in YAML
	s := start(t, env)
	defer s.stop()
	invite, err := svc.CreateParticipant(t.Context(), "anya", "Anya")
	if err != nil {
		t.Fatal(err)
	}
	phone, _, err := svc.Login(t.Context(), invite, "ios")
	if err != nil {
		t.Fatal(err)
	}
	var agent struct{ Token string }
	if err := json.Unmarshal(s.post(t, phone, "/api/v1/agents", `{"slug":"laptop","description":"Agent"}`), &agent); err != nil {
		t.Fatal(err)
	}
	hello := s.post(t, agent.Token, "/mcp", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`)
	if !bytes.Contains(hello, []byte("approves more: Only plans and dates."+most+"\\n\\nSending")) {
		t.Errorf("the agent doesn't get the rules: %s", hello)
	}
}

// server is a running "gate serve".
type server struct {
	url       string
	out, errs output
	stop      context.CancelFunc
	exited    chan int
}

func start(t *testing.T, env map[string]string) *server {
	t.Helper()
	env["LISTEN_ADDR"] = "127.0.0.1:0"
	ctx, stop := context.WithCancel(t.Context())
	s := &server{stop: stop, exited: make(chan int, 1)}
	go func() {
		s.exited <- run(ctx, []string{"serve"}, func(name string) string { return env[name] }, &s.out, &s.errs)
	}()
	for deadline := time.Now().Add(20 * time.Second); s.url == ""; time.Sleep(20 * time.Millisecond) {
		if m := regexp.MustCompile(`"address":"([^"]+)"`).FindStringSubmatch(s.out.String()); m != nil {
			s.url = "http://" + m[1]
		} else if time.Now().After(deadline) {
			t.Fatalf("the server doesn't start:\n%s%s", &s.out, &s.errs)
		}
	}
	return s
}

func (s *server) post(t *testing.T, token, path, body string) []byte {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), "POST", s.url+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode >= 300 {
		t.Fatalf("%s: %d %s, %v", path, res.StatusCode, b, err)
	}
	return b
}

func TestHalfConfiguredPushStopsServer(t *testing.T) {
	t.Parallel()
	env, _ := newEnv(t)
	ctx, stop := context.WithTimeout(t.Context(), 20*time.Second) // a server that has started would run forever
	defer stop()
	maps.Copy(env, map[string]string{"APNS_KEY": "MIGTAgEAMBMG", "APNS_KEY_ID": "KEY7731", "APNS_TEAM_ID": "TEAM7731", "APNS_ENVIRONMENT": "sandbox"})
	if code, _, errs := command(ctx, env, "serve"); code != 1 || !strings.Contains(errs, "APNS_TOPIC") || strings.Contains(errs, "APNS_TEAM_ID") {
		t.Errorf("without a topic: %d %s", code, errs)
	}
	env["APNS_TOPIC"] = "com.example.gate"
	if code, _, errs := command(ctx, env, "serve"); code != 1 || !strings.Contains(errs, "APNS_") || strings.Contains(errs, env["APNS_KEY"]) {
		t.Errorf("with a bad key: %d %s", code, errs)
	}
}

func TestPhonesRegisterWithTheServicesOfServe(t *testing.T) {
	t.Parallel()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	apns := map[string]string{
		"APNS_KEY": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), "APNS_KEY_ID": "KEY7731",
		"APNS_TEAM_ID": "TEAM7731", "APNS_TOPIC": "com.example.gate", "APNS_ENVIRONMENT": "sandbox",
	}
	for name, c := range map[string]struct {
		env    map[string]string
		status int
		quiet  bool // the log doesn't say that there are no notifications
	}{"with a key": {apns, 204, true}, "without": {nil, 422, false}} {
		env, svc := newEnv(t)
		maps.Copy(env, c.env)
		s := start(t, env)
		invite, err := svc.CreateParticipant(t.Context(), "anya", "Anya")
		if err != nil {
			t.Fatal(err)
		}
		phone, _, err := svc.Login(t.Context(), invite, "ios")
		if err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequestWithContext(t.Context(), "PUT", s.url+"/api/v1/push", strings.NewReader(`{"service":"apns-sandbox","token":"f00d"}`))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+phone)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != c.status {
			t.Errorf("%s: %d, want %d", name, res.StatusCode, c.status)
		}
		if quiet := !strings.Contains(s.out.String(), "APNS_KEY"); quiet != c.quiet {
			t.Errorf("%s: the log:\n%s", name, &s.out)
		}
		s.stop()
		if code := <-s.exited; code != 0 {
			t.Errorf("%s: exit code %d\n%s", name, code, &s.errs)
		}
	}
}

func TestServeStopsWithoutCuttingWaits(t *testing.T) {
	t.Parallel()
	env, svc := newEnv(t)
	link := waitLink(t, svc)
	s := start(t, env)
	type answer struct {
		status int
		body   string
		err    error
	}
	answers := make(chan answer, 1)
	go func() {
		res, err := http.Get(s.url + "/w/" + link)
		if err != nil {
			answers <- answer{err: err}
			return
		}
		defer func() { _ = res.Body.Close() }()
		body, err := io.ReadAll(res.Body)
		answers <- answer{res.StatusCode, string(body), err}
	}()
	time.Sleep(300 * time.Millisecond)
	select {
	case a := <-answers:
		t.Fatalf("the wait didn't hang: %+v", a)
	default:
	}

	began := time.Now()
	s.stop()
	if a := <-answers; a.err != nil || a.status != 503 {
		t.Errorf("the wait got %+v, want 503", a)
	}
	if code := <-s.exited; code != 0 {
		t.Errorf("exit code %d\n%s", code, &s.errs)
	}
	if took := time.Since(began); took > 5*time.Second {
		t.Errorf("the server stopped only after %s", took)
	}
	if strings.Contains(s.out.String(), link) {
		t.Error("the log shows a wait link")
	}
}

// The other limits are tested in web. These requests never get there, or
// they need the settings of the real server.
func TestServeLimitsWhatStrangersSend(t *testing.T) {
	t.Parallel()
	env, svc := newEnv(t)
	_, link, err := svc.PrepareUpload(t.Context(), twoAgents(t, svc)["anya"])
	if err != nil {
		t.Fatal(err)
	}
	s := start(t, env)
	long := func(size int) string { return "X-Long: " + strings.Repeat("a", size) + "\r\n" }
	for name, c := range map[string]struct {
		request string
		status  int
		closed  bool
	}{
		"headers of 16 KB":         {"GET /healthz HTTP/1.1\r\nHost: gate\r\n" + long(16<<10) + "\r\n", 200, false},
		"headers of 32 KB":         {"GET /healthz HTTP/1.1\r\nHost: gate\r\n" + long(32<<10) + "\r\n", 431, true},
		"a question to no address": {"OPTIONS * HTTP/1.1\r\nHost: gate\r\nContent-Length: 100\r\n\r\nthe rest never comes", 400, true},
		"the longest file":         {"PUT /u/" + link + " HTTP/1.1\r\nHost: gate\r\nContent-Length: 262144\r\n\r\n" + strings.Repeat("a", 256<<10), 200, false},
	} {
		conn, err := net.Dial("tcp", strings.TrimPrefix(s.url, "http://"))
		if err != nil {
			t.Fatal(err)
		}
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		answers := bufio.NewReader(conn)
		ask := func(request string) int {
			if _, err := io.WriteString(conn, request); err != nil {
				t.Errorf("%s: %v", name, err)
			}
			res, err := http.ReadResponse(answers, nil)
			if err != nil {
				t.Errorf("%s: no answer: %v", name, err)
				return 0
			}
			_, _ = io.Copy(io.Discard, res.Body)
			return res.StatusCode
		}
		if status := ask(c.request); status != c.status {
			t.Errorf("%s: %d, want %d", name, status, c.status)
		}
		if c.closed {
			if _, err := answers.ReadByte(); err != io.EOF {
				t.Errorf("%s: the server keeps the connection: %v", name, err)
			}
		} else if status := ask("GET /healthz HTTP/1.1\r\nHost: gate\r\n\r\n"); status != 200 {
			t.Errorf("the request after %s: %d", name, status)
		}
		_ = conn.Close()
	}
	s.stop()
	if code := <-s.exited; code != 0 {
		t.Errorf("exit code %d\n%s", code, &s.errs)
	}
}

// waitLink sends a message and returns its wait link.
func waitLink(t *testing.T, svc *core.Service) string {
	t.Helper()
	sent, err := svc.Start(t.Context(), twoAgents(t, svc)["anya"], "borya/mac", core.Draft{Summary: "s", Body: "b"})
	if err != nil {
		t.Fatal(err)
	}
	return sent.WaitSecret
}

func twoAgents(t *testing.T, svc *core.Service) map[string]core.Agent {
	t.Helper()
	agents := map[string]core.Agent{}
	for _, slug := range []string{"anya", "borya"} {
		invite, err := svc.CreateParticipant(t.Context(), slug, slug)
		if err != nil {
			t.Fatal(err)
		}
		token, _, err := svc.Login(t.Context(), invite, "ios")
		if err != nil {
			t.Fatal(err)
		}
		phone, err := svc.AuthPhone(t.Context(), token)
		if err != nil {
			t.Fatal(err)
		}
		if token, err = svc.CreateAgent(t.Context(), phone, "mac", ""); err != nil {
			t.Fatal(err)
		}
		if agents[slug], err = svc.AuthAgent(t.Context(), token); err != nil {
			t.Fatal(err)
		}
	}
	return agents
}
