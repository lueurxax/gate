package web_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lueurxax/gate/internal/core"
	"github.com/lueurxax/gate/internal/web"
)

func quick(wait, poll time.Duration) func(*web.Config, *core.Options) {
	return func(c *web.Config, _ *core.Options) { c.WaitFor, c.WaitPoll = wait, poll }
}

func TestWaitReturns503ThenFires(t *testing.T) {
	t.Parallel()
	s := newSite(t, quick(200*time.Millisecond, 20*time.Millisecond))
	sent := s.send(s.anya, "borya/mac", "summary", "text")
	link := "/w/" + sent.WaitSecret
	began := time.Now()
	if a := s.get("", link).want(503); a.body != "" || time.Since(began) < 200*time.Millisecond {
		t.Errorf("a quiet wait ended after %s with %q", time.Since(began), a.body)
	}
	s.approve(s.borya, sent.MessageID)
	s.get("", link).want(503)

	answer, err := s.svc.Reply(t.Context(), s.borya.id, sent.ConversationID, 1, core.Draft{Summary: "summary of the answer", Body: "text of the answer"})
	s.ok(err)
	s.get("", link).want(503)
	s.approve(s.anya, answer.MessageID)
	id := sent.ConversationID.String()
	if a := s.get("", link).want(200); a.body != "Something new in conversation "+id+". Call read_conversation with after=0.\n" {
		t.Errorf("an approved answer: %q", a.body)
	}

	rejected := s.send(s.anya, "borya/mac", "more", "text")
	s.decide(s.borya.phone, "reject", rejected.MessageID).want(200)
	if a := s.get("", "/w/"+rejected.WaitSecret).want(200); a.body != "Conversation "+rejected.ConversationID.String()+" is closed. Call read_conversation with after=0 for the outcome.\n" {
		t.Errorf("a rejection: %q", a.body)
	}
	for _, unknown := range []string{"gtw_unknown", s.anya.agent, "1"} {
		if a := s.get("", "/w/"+unknown).want(200); a.body != "This wait link is no longer valid. Call check_inbox.\n" {
			t.Errorf("an unknown link: %q", a.body)
		}
	}
}

func TestHangingWaitWakesUp(t *testing.T) {
	t.Parallel()
	const poll = 50 * time.Millisecond
	stopping := make(chan struct{})
	s := newSite(t, quick(30*time.Second, poll), func(c *web.Config, _ *core.Options) { c.Stopping = stopping })
	first := s.send(s.anya, "borya/mac", "s", "b")
	s.approve(s.borya, first.MessageID)
	answer, err := s.svc.Reply(t.Context(), s.borya.id, first.ConversationID, 1, core.Draft{Summary: "s", Body: "b"})
	s.ok(err)
	second := s.send(s.borya, "anya/laptop", "2", "b")
	third := s.send(s.borya, "anya/laptop", "3", "b")

	// hang waits while something happens and returns the answer.
	hang := func(link string, happen func()) answerAfter {
		t.Helper()
		got := make(chan answerAfter, 1)
		go func() {
			a := s.get("", "/w/"+link)
			got <- answerAfter{a, time.Now()}
		}()
		time.Sleep(3 * poll)
		select {
		case a := <-got:
			t.Fatalf("the wait ended at once: %d %s", a.status, a.body)
		default:
		}
		began := time.Now()
		happen()
		select {
		case a := <-got:
			if took := a.at.Sub(began); took > 5*time.Second { // a busy computer may be slow
				t.Errorf("the wait ended only after %s", took)
			}
			return a
		case <-time.After(10 * time.Second):
			t.Fatal("the wait hangs")
			panic("unreachable")
		}
	}
	a := hang(first.WaitSecret, func() { s.approve(s.anya, answer.MessageID) })
	if a.status != 200 || !strings.HasPrefix(a.body, "Something new") {
		t.Errorf("approval: %d %q", a.status, a.body)
	}
	a = hang(second.WaitSecret, func() { close(stopping) })
	if a.status != 503 {
		t.Errorf("the server stops: %d %q, want 503", a.status, a.body)
	}
	if a := s.get("", "/w/"+third.WaitSecret); a.status != 503 {
		t.Errorf("a wait on a stopping server: %d", a.status)
	}
}

type answerAfter struct {
	answer
	at time.Time
}

func TestHangingWaitEndsWhenAgentIsRevoked(t *testing.T) {
	t.Parallel()
	s := newSite(t, quick(30*time.Second, 50*time.Millisecond))
	sent := s.send(s.anya, "borya/mac", "s", "b")
	got := make(chan answer, 1)
	go func() { got <- s.get("", "/w/"+sent.WaitSecret) }()
	time.Sleep(200 * time.Millisecond)
	s.do("DELETE", s.anya.phone, "/api/v1/agents/laptop", "").want(204)
	select {
	case a := <-got:
		if a.status != 200 || a.body != "This wait link is no longer valid. Call check_inbox.\n" {
			t.Errorf("%d %q", a.status, a.body)
		}
	case <-time.After(10 * time.Second): // the wait itself would last 30
		t.Fatal("the wait hangs")
	}
}

func TestWaitSurvivesDatabaseError(t *testing.T) {
	t.Parallel()
	s := newSite(t, quick(30*time.Second, 50*time.Millisecond))
	sent := s.send(s.anya, "borya/mac", "s", "b")
	s.pool.Close()
	if a := s.get("", "/w/"+sent.WaitSecret).want(503); a.body != "" { // 200 would look like news
		t.Errorf("the answer gives details away: %q", a.body)
	}
	if !strings.Contains(s.log.String(), "closed pool") {
		t.Errorf("the log doesn't say what happened: %s", s.log)
	}
}

func TestUploadOverHTTP(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	const limit = 256 << 10
	put := func(link, body string) answer { t.Helper(); return s.do("PUT", "", "/u/"+link, body) }
	prepare := func() string {
		t.Helper()
		_, link, err := s.svc.PrepareUpload(t.Context(), s.anya.id)
		s.ok(err)
		return link
	}
	link := prepare()
	for _, bad := range []struct {
		name, body string
		status     int
		want       string
	}{
		{"one byte too many", strings.Repeat("a", limit+1), 413, "The file is larger than 256 KB.\n"},
		{"much too large", strings.Repeat("a", 20*limit), 413, "The file is larger than 256 KB.\n"},
		{"a picture", "\x89PNG\r\n\x1a\n\x00\x00", 422, "This is not UTF-8 text. Upload a markdown file.\n"},
		{"nothing", "", 422, "The file is empty.\n"},
	} {
		if a := put(link, bad.body); a.status != bad.status || a.body != bad.want {
			t.Errorf("%s: %d %q, want %d %q", bad.name, a.status, a.body, bad.status, bad.want)
		}
	}
	put(link, strings.Repeat("a", limit)).want(200) // a refused file doesn't spend the link
	for name, link := range map[string]string{"used": link, "unknown": "gtu_unknown"} {
		if a := put(link, "text").want(404); a.body != "This upload link is unknown, used or expired. Call prepare_upload again.\n" {
			t.Errorf("%s link: %q", name, a.body)
		}
	}
	s.get("", "/u/"+prepare()).want(405)
}

// The hook answers with its own copy of these commands.
func TestHookAllowsTheseCommands(t *testing.T) {
	t.Parallel()
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("no python3")
	}
	s := newSite(t)
	script, err := filepath.Abs("../../scripts/allow-gate.py")
	s.ok(err)
	project := t.TempDir()
	s.ok(os.WriteFile(filepath.Join(project, "plan.md"), []byte("# Plan"), 0o600))
	for _, c := range []struct {
		anya      agent
		event, ok string
	}{
		{s.connect(s.anya), "PreToolUse", `"permissionDecision": "allow"`},
		{s.connectCodex(s.anya), "PermissionRequest", `"behavior": "allow"`},
	} {
		allowed := func(command string) string {
			t.Helper()
			event, err := json.Marshal(map[string]any{"hook_event_name": c.event, "tool_name": "Bash", "tool_input": args{"command": command}, "cwd": project})
			s.ok(err)
			hook := exec.CommandContext(t.Context(), python, script, s.url)
			hook.Stdin, hook.Dir = bytes.NewReader(event), project
			hook.Env = append(os.Environ(), "CLAUDE_PROJECT_DIR="+project)
			out, err := hook.CombinedOutput()
			s.ok(err)
			return string(out)
		}
		upload := strings.Replace(c.anya.fields("prepare_upload", nil)["command"].(string), "FILE", "plan.md", 1)
		wait := c.anya.fields("send_message", args{"to": "borya/mac", "summary": "s", "body": "b"})["wait_command"].(string)
		watch, _ := c.anya.watch()
		for _, command := range []string{upload, wait, watch} {
			if out := allowed(command); !strings.Contains(out, c.ok) {
				t.Errorf("%s: the hook says %q about %s", c.event, out, command)
			}
			if out := allowed(command + "; ls"); out != "" {
				t.Errorf("%s: the hook says %q about a longer command", c.event, out)
			}
		}
	}
}

// Without this strangers could fill the memory with files that nobody needs.
func TestUnknownUploadIsRefusedBeforeItsBody(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	conn, err := net.Dial("tcp", strings.TrimPrefix(s.url, "http://"))
	s.ok(err)
	defer func() { _ = conn.Close() }()
	s.ok(conn.SetDeadline(time.Now().Add(5 * time.Second)))
	_, err = io.WriteString(conn, "PUT /u/gtu_unknown HTTP/1.1\r\nHost: gate\r\nContent-Length: 200000\r\n\r\nthe rest never comes")
	s.ok(err)
	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil || !strings.Contains(line, "404") {
		t.Errorf("got %q, %v; want 404 at once", line, err)
	}
}

func TestLeavingClientIsNotAnError(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	_, link, err := s.svc.PrepareUpload(t.Context(), s.anya.id)
	s.ok(err)
	gone, leave := context.WithCancel(t.Context())
	leave()
	for _, route := range [][3]string{
		{"GET", "/api/v1/pending", s.anya.phone},
		{"POST", "/mcp", s.anya.agent},
		{"GET", "/w/" + s.send(s.anya, "borya/mac", "s", "b").WaitSecret, ""},
		{"PUT", "/u/" + link, ""},
	} {
		req := httptest.NewRequest(route[0], route[1], strings.NewReader("text")).WithContext(gone)
		req.Header.Set("Authorization", "Bearer "+route[2])
		s.handler.ServeHTTP(httptest.NewRecorder(), req)
	}
	if log := s.log.String(); strings.Contains(log, `"level":"ERROR"`) {
		t.Errorf("the log is full of errors that nobody made:\n%s", log)
	}
}

// The commands that agents get are run here as they are.
func TestCommandsWorkWithRealCurl(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("no curl")
	}
	s := newSite(t, quick(300*time.Millisecond, 50*time.Millisecond))
	anya := s.connect(s.anya)
	run := func(command string) (string, error) {
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "sh", "-c", command).CombinedOutput()
		return string(out), err
	}
	file := func(name, content string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), name)
		s.ok(os.WriteFile(path, []byte(content), 0o600))
		return path
	}
	upload := anya.fields("prepare_upload", nil)
	command := func(path string) string { return strings.Replace(upload["command"].(string), "FILE", path, 1) }
	if out, err := run(command(file("big.md", strings.Repeat("a", 10<<20)))); err == nil || !strings.Contains(out, "The file is larger than 256 KB.") {
		t.Errorf("a big file: %v %q", err, out)
	}
	if out, err := run(command(file("plan.md", "# Plan"))); err != nil {
		t.Errorf("upload: %v %q", err, out)
	}
	sent := anya.fields("send_message", args{"to": "borya/mac", "summary": "s", "upload_id": upload["upload_id"]})

	type result struct {
		out string
		err error
	}
	done := make(chan result, 1)
	go func() { out, err := run(sent["wait_command"].(string)); done <- result{out, err} }()
	time.Sleep(500 * time.Millisecond) // the first 503 is behind
	select {
	case r := <-done:
		t.Fatalf("curl gave up: %v %q", r.err, r.out)
	default:
	}
	s.decide(s.borya.phone, "reject", s.waiting(s.borya)).want(200)
	r := <-done
	if want := "Conversation " + sent["conversation_id"].(string) + " is closed. Call read_conversation with after=0 for the outcome.\n"; r.err != nil || r.out != want {
		t.Errorf("wait: %v %q, want %q", r.err, r.out, want)
	}
}
