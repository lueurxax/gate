package web_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/lueurxax/gate/internal/core"
	"github.com/lueurxax/gate/internal/secret"
	"github.com/lueurxax/gate/internal/web"
)

func TestLoginApproveFlow(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	code, err := s.svc.Reinvite(t.Context(), "borya")
	s.ok(err)
	login := s.post("", "/api/v1/login", `{"code":"`+code+`","platform":"android"}`).want(200)
	if login.text("name") != "Borya" {
		t.Errorf("login answered %s", login.body)
	}
	phone := login.text("token")
	s.get(s.borya.phone, "/api/v1/pending").want(401) // the old phone
	wantJSON(t, "nothing waits", s.get(phone, "/api/v1/pending").want(200), `{"messages":[]}`)

	sent := s.send(s.anya, "borya/mac", "Schema", "bødy") // 5 bytes
	fields := fmt.Sprintf(`"id":%q,"conversation_id":%q,"from_owner":"Anya","from":"anya/laptop","to":"borya/mac",
		"summary":"Schema","body_size":5,"final":false,"first":true,"created_at":"*"`, sent.MessageID, sent.ConversationID)
	wantJSON(t, "the list", s.get(phone, "/api/v1/pending").want(200), `{"messages":[{`+fields+`}]}`)
	wantJSON(t, "one message", s.get(phone, "/api/v1/pending/"+sent.MessageID.String()).want(200), `{`+fields+`,"body":"bødy","earlier":[]}`)

	wantJSON(t, "the decision", s.decide(phone, "approve", sent.MessageID).want(200),
		fmt.Sprintf(`{"results":[{"id":%q,"outcome":"approved"}]}`, sent.MessageID))
	c, err := s.svc.Read(t.Context(), s.borya.id, sent.ConversationID, nil)
	s.ok(err)
	if len(c.Messages) != 1 || c.Messages[0].Body != "bødy" {
		t.Errorf("Borya's agent reads %+v", c.Messages)
	}

	reply, err := s.svc.Reply(t.Context(), s.anya.id, sent.ConversationID, 0, core.Draft{Summary: "More", Body: "b", Final: true})
	s.ok(err)
	wantJSON(t, "earlier messages", s.get(phone, "/api/v1/pending/"+reply.MessageID.String()).want(200),
		fmt.Sprintf(`{"id":%q,"conversation_id":%q,"from_owner":"Anya","from":"anya/laptop","to":"borya/mac","summary":"More",
			"body_size":1,"final":true,"first":false,"created_at":"*","body":"b","earlier":[
			{"from":"anya/laptop","summary":"Schema","body":"bødy","state":"read","final":false,"created_at":"*"}]}`, reply.MessageID, sent.ConversationID))
}

// By default Go writes each < in JSON as six characters, so a message of 256 KB
// could take the memory of 1.5 MB, several times.
func TestTextReachesPhoneAsItIs(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	sent := s.send(s.anya, "borya/mac", "Schema", "<a> & <b>")
	if got := s.get(s.borya.phone, "/api/v1/pending/"+sent.MessageID.String()).want(200); !strings.Contains(got.body, `"<a> & <b>"`) {
		t.Errorf("the phone gets %s", got.body)
	}
}

func TestAgentsAreManagedFromPhone(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	created := s.post(s.anya.phone, "/api/v1/agents", `{"slug":"Server","description":"Anya's server"}`).want(201)
	token := created.text("token")
	want := `claude mcp remove --scope user gate; claude mcp add --scope user --transport http gate ` + s.url + `/mcp --header "Authorization: Bearer ` + token + `"`
	if got := created.text("connect_command"); got != want {
		t.Errorf("connect_command = %s, want %s", got, want)
	}
	wantJSON(t, "agents", s.get(s.anya.phone, "/api/v1/agents").want(200), `{"agents":[
		{"slug":"laptop","description":"Agent","created_at":"*","last_seen_at":"*"},
		{"slug":"server","description":"Anya's server","created_at":"*","last_seen_at":null}]}`)

	if got := s.post(s.anya.phone, "/api/v1/agents", `{"slug":"server"}`).want(409).text("error.code"); got != "taken" {
		t.Errorf("error code %q, want taken", got)
	}
	bad := s.post(s.anya.phone, "/api/v1/agents", `{"slug":"two words"}`).want(422)
	if bad.text("error.code") != "invalid" || bad.text("error.message") == "" {
		t.Errorf("a bad name: %s", bad.body)
	}
	s.do("DELETE", s.borya.phone, "/api/v1/agents/server", "").want(404)
	s.do("DELETE", s.anya.phone, "/api/v1/agents/server", "").want(204)
	s.do("DELETE", s.anya.phone, "/api/v1/agents/server", "").want(404)
	if _, err := s.svc.AuthAgent(t.Context(), token); err == nil {
		t.Error("the revoked token still works")
	}
}

func TestAgentTokenGets401OnPhoneAPI(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	sent := s.send(s.borya, "anya/laptop", "s", "b")
	id := sent.MessageID.String()
	for _, route := range [][3]string{
		{"GET", "/api/v1/pending", ""},
		{"GET", "/api/v1/pending/" + id, ""},
		{"POST", "/api/v1/decisions", `{"verdict":"approve","via":"bulk","ids":["` + id + `"]}`},
		{"GET", "/api/v1/agents", ""},
		{"POST", "/api/v1/agents", `{"slug":"spy"}`},
		{"DELETE", "/api/v1/agents/laptop", ""},
		{"PUT", "/api/v1/push", `{"service":"apns","token":"f00d"}`},
	} {
		for name, token := range map[string]string{"agent token": s.anya.agent, "no token": "", "made-up token": "gtp_unknown"} {
			if a := s.do(route[0], token, route[1], route[2]); a.status != 401 || a.text("error.code") != "unauthorized" {
				t.Errorf("%s %s with %s: %d %s", route[0], route[1], name, a.status, a.body)
			}
		}
	}
	s.do("GET", "", "/api/v1/pending", "", "Authorization", "Basic "+s.anya.phone).want(401)
	if waits, err := s.svc.Inbox(t.Context(), s.anya.id, false); err != nil || waits.WaitingForOwner != 1 {
		t.Errorf("the message is decided without a phone: %+v, %v", waits, err)
	}
}

func TestMixedDecisionsReturnPerMessageResults(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	first, second := s.send(s.anya, "borya/mac", "1", "b").MessageID, s.send(s.anya, "borya/mac", "2", "b").MessageID
	s.decide(s.borya.phone, "reject", first).want(200)
	unknown := uuid.New()
	wantJSON(t, "mixed", s.decide(s.borya.phone, "approve", first, unknown, second).want(200), fmt.Sprintf(`{"results":[
		{"id":%q,"outcome":"already_rejected"},{"id":%q,"outcome":"not_found"},{"id":%q,"outcome":"approved"}]}`, first, unknown, second))

	many := make([]uuid.UUID, 201)
	s.decide(s.borya.phone, "approve", many[:200]...).want(200)
	s.decide(s.borya.phone, "approve", many...).want(422)
	s.decide(s.borya.phone, "maybe", unknown).want(422)
	for _, broken := range []string{"", "{", `{"verdict":"approve","via":"bulk","ids":["1"]}`} {
		if a := s.post(s.borya.phone, "/api/v1/decisions", broken).want(400); a.text("error.code") != "bad_request" {
			t.Errorf("%q: %s", broken, a.body)
		}
	}
}

// Nobody can guess a code. But the server can't tell a stranger from a new
// participant, so a limit would let the stranger close the door for everybody.
func TestWrongCodesDoNotBlockLogin(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	login := func(code string) answer { return s.post("", "/api/v1/login", `{"code":"`+code+`","platform":"ios"}`) }
	for range 50 {
		wrong, _ := secret.New(secret.Invite)
		login(wrong).want(401)
	}
	code, err := s.svc.CreateParticipant(t.Context(), "vitya", "Vitya")
	if err != nil {
		t.Fatal(err)
	}
	login(code).want(200)
}

func TestTokenIsRateLimited(t *testing.T) {
	t.Parallel()
	var clock atomic.Int64
	s := newSite(t, frozen(&clock))
	pending := func() answer { return s.get(s.anya.phone, "/api/v1/pending") }
	if got := statuses(25, pending); got[200] != 19 || got[429] != 6 { // one has gone to create the agent
		t.Errorf("25 requests at once: %v, want 19 answers and 6 refusals", got)
	}
	if a := pending().want(429); a.text("error.code") != "rate_limited" || a.header.Get("Retry-After") == "" {
		t.Errorf("the refusal: %v %s", a.header, a.body)
	}
	s.get(s.borya.phone, "/api/v1/pending").want(200)
	clock.Add(int64(time.Second))
	if got := statuses(8, pending); got[200] != 5 || got[429] != 3 {
		t.Errorf("a second later: %v, want 5 answers and 3 refusals", got)
	}
}

func TestLongBodyGets413(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	padded := func(body string, size int) string { return body + strings.Repeat(" ", size-len(body)) }
	s.post("", "/api/v1/login", padded(login, 1<<10)).want(401)
	if a := s.post("", "/api/v1/login", padded(login, 1<<10+1)).want(413); a.text("error.code") != "too_large" {
		t.Errorf("answer: %s", a.body)
	}
	const agent = `{"slug":"server"}`
	s.post(s.anya.phone, "/api/v1/agents", padded(agent, 64<<10+1)).want(413)
	s.post(s.anya.phone, "/api/v1/agents", padded(agent, 64<<10)).want(201)
}

func TestReadyzFailsWithoutDatabase(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	s.get("", "/healthz").want(200)
	s.get("", "/readyz").want(200)
	s.pool.Close()
	s.get("", "/healthz").want(200)
	s.get("", "/readyz").want(503)
}

func TestInternalErrorsAreHidden(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	s.pool.Close()
	a := s.get(s.anya.phone, "/api/v1/pending").want(500)
	if a.text("error.code") != "internal" || strings.Contains(a.body, "pool") {
		t.Errorf("the answer gives details away: %s", a.body)
	}
	if !strings.Contains(s.log.String(), "closed pool") {
		t.Errorf("the log doesn't say what happened: %s", s.log)
	}
}

func TestAccessLogHasRouteNotSecret(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	id := s.send(s.anya, "borya/mac", marker, marker).MessageID.String()
	s.get(s.borya.phone, "/api/v1/pending/"+id).want(200)
	s.get("", "/no/such/place-gta_abc?token=gtp_abc").want(404)

	log := s.log.String()
	for _, secret := range []string{"gti_", "gtp_", "gta_", id, marker} {
		if strings.Contains(log, secret) {
			t.Errorf("the log contains %q:\n%s", secret, log)
		}
	}
	for _, want := range []string{`"route":"POST /api/v1/login"`, `"route":"GET /api/v1/pending/{id}"`, `"route":"unknown"`, `"status":404`} {
		if !strings.Contains(log, want) {
			t.Errorf("the log lacks %s:\n%s", want, log)
		}
	}
}

func TestPhoneRegistersForPush(t *testing.T) {
	t.Parallel()
	register := func(s *site, service, token string) answer {
		return s.do("PUT", s.borya.phone, "/api/v1/push", `{"service":"`+service+`","token":"`+token+`"}`)
	}
	s := newSite(t, func(c *web.Config, _ *core.Options) { c.PushService = "apns" })
	register(s, "apns", "f00d").want(204)
	register(s, "apns-sandbox", "beef").want(422) // this server would never use it
	register(s, "apns", "").want(422)

	id := s.send(s.anya, "borya/mac", "s", "b").MessageID
	due, err := s.svc.DuePushes(t.Context(), "apns")
	s.ok(err)
	if len(due) != 1 || due[0].MessageID != id || due[0].Token != "f00d" {
		t.Errorf("due are %+v, want one about %s for the phone f00d", due, id)
	}
	if log := s.log.String(); strings.Contains(log, "f00d") || !strings.Contains(log, `"route":"PUT /api/v1/push"`) {
		t.Errorf("the log must have the route and not the token:\n%s", log)
	}

	silent := newSite(t) // sends no notifications
	register(silent, "apns", "f00d").want(422)
	register(silent, "", "f00d").want(422)
}

func TestAnswersAreNotCached(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	for _, a := range []answer{s.get(s.anya.phone, "/api/v1/agents"), s.get("", "/api/v1/agents"), s.get("", "/nowhere")} {
		if a.header.Get("Cache-Control") != "no-store" {
			t.Errorf("Cache-Control = %q for %d", a.header.Get("Cache-Control"), a.status)
		}
	}
}

// wantJSON compares an answer with the expected JSON. "*" stands for any
// string that isn't empty.
func wantJSON(t *testing.T, what string, a answer, want string) {
	t.Helper()
	if got := a.header.Get("Content-Type"); got != "application/json" {
		t.Errorf("%s: Content-Type %q", what, got)
	}
	var g, w any
	if err := json.Unmarshal([]byte(a.body), &g); err != nil {
		t.Fatalf("%s: %v: %s", what, err, a.body)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("%s: bad expectation: %v", what, err)
	}
	if !matches(g, w) {
		t.Errorf("%s:\n got %s\nwant %s", what, a.body, want)
	}
}

func matches(got, want any) bool {
	switch want := want.(type) {
	case map[string]any:
		object, ok := got.(map[string]any)
		if !ok || len(object) != len(want) {
			return false
		}
		for key := range want {
			if value, ok := object[key]; !ok || !matches(value, want[key]) {
				return false
			}
		}
		return true
	case []any:
		list, ok := got.([]any)
		if !ok || len(list) != len(want) {
			return false
		}
		for i := range want {
			if !matches(list[i], want[i]) {
				return false
			}
		}
		return true
	case string:
		if text, ok := got.(string); ok && want == "*" {
			return text != ""
		}
	}
	return reflect.DeepEqual(got, want)
}
