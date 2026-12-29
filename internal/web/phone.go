package web

import (
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"

	"github.com/lueurxax/gate/internal/core"
)

const (
	maxDecisions = 200
	maxLogin     = 1 << 10
)

// phone is json for requests that need the token of a phone.
func (s *server) phone(status int, fn func(http.ResponseWriter, *http.Request, core.Phone) (any, error)) http.HandlerFunc {
	return s.json(status, func(w http.ResponseWriter, r *http.Request) (any, error) {
		p, err := s.svc.AuthPhone(r.Context(), bearer(r))
		if err != nil {
			return nil, err
		}
		if !s.phones.allow(p.ID.String()) {
			return nil, errTooMany
		}
		return fn(w, r, p)
	})
}

// login reads the only body that comes without a token. So it gets less room
// and less time than the others.
func (s *server) login(w http.ResponseWriter, r *http.Request) (any, error) {
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(s.config.LoginWithin))
	r.Body = http.MaxBytesReader(w, r.Body, maxLogin)
	var in struct{ Code, Platform string }
	if err := readJSON(w, r, &in); err != nil {
		return nil, err
	}
	token, name, err := s.svc.Login(r.Context(), in.Code, in.Platform)
	return map[string]string{"token": token, "name": name}, err
}

func (s *server) listPending(_ http.ResponseWriter, r *http.Request, p core.Phone) (any, error) {
	messages, err := s.svc.Pending(r.Context(), p)
	return map[string]any{"messages": messages}, err
}

func (s *server) showPending(_ http.ResponseWriter, r *http.Request, p core.Phone) (any, error) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		return nil, core.ErrNotFound
	}
	return s.svc.PendingMessage(r.Context(), p, id)
}

func (s *server) decide(w http.ResponseWriter, r *http.Request, p core.Phone) (any, error) {
	var in struct {
		Verdict core.Verdict
		Via     core.Via
		IDs     []uuid.UUID
	}
	if err := readJSON(w, r, &in); err != nil {
		return nil, err
	}
	if len(in.IDs) > maxDecisions {
		return nil, core.InvalidError{Msg: fmt.Sprintf("No more than %d messages at once.", maxDecisions)}
	}
	results, err := s.svc.Decide(r.Context(), p, in.Verdict, in.Via, in.IDs)
	return map[string]any{"results": results}, err
}

func (s *server) listAgents(_ http.ResponseWriter, r *http.Request, p core.Phone) (any, error) {
	agents, err := s.svc.OwnAgents(r.Context(), p)
	return map[string]any{"agents": agents}, err
}

func (s *server) createAgent(w http.ResponseWriter, r *http.Request, p core.Phone) (any, error) {
	var in struct{ Slug, Description string }
	if err := readJSON(w, r, &in); err != nil {
		return nil, err
	}
	token, err := s.svc.CreateAgent(r.Context(), p, in.Slug, in.Description)
	// Claude Code refuses a name it already has and keeps the old token, so the
	// command removes that first. On a new laptop there is nothing to remove.
	command := fmt.Sprintf(`claude mcp remove --scope user gate; claude mcp add --scope user --transport http gate %s/mcp --header "Authorization: Bearer %s"`,
		s.config.PublicURL, token)
	// Codex replaces the old server together with its header. It has no option
	// for a header, so the command adds these lines to the settings itself.
	codex := fmt.Sprintf(`codex mcp add gate --url %s/mcp && printf '\n[mcp_servers.gate.http_headers]\nAuthorization = "Bearer %s"\n' >> "${CODEX_HOME:-$HOME/.codex}/config.toml"`,
		s.config.PublicURL, token)
	return map[string]string{"token": token, "connect_command": command, "codex_command": codex}, err
}

func (s *server) revokeAgent(_ http.ResponseWriter, r *http.Request, p core.Phone) (any, error) {
	return nil, s.svc.RevokeAgent(r.Context(), p, r.PathValue("slug"))
}

func (s *server) registerPush(w http.ResponseWriter, r *http.Request, p core.Phone) (any, error) {
	var in struct{ Service, Token string }
	if err := readJSON(w, r, &in); err != nil {
		return nil, err
	}
	if in.Service == "" || in.Service != s.config.PushService {
		return nil, core.InvalidError{Msg: "The server doesn't send notifications through this service."}
	}
	return nil, s.svc.SetPushToken(r.Context(), p, in.Service, in.Token)
}
