package core_test

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lueurxax/gate/internal/core"
	"github.com/lueurxax/gate/internal/secret"
)

func TestSlugFromName(t *testing.T) {
	for name, want := range map[string]string{
		"Аня": "anya",
		// The whole alphabet as made-up names. Its two silent letters are left out.
		"Абвгдеёж Зийклмноп":    "abvgdeezh-ziyklmnop",
		"Рстуфхцч Шщъыьэюя №7":  "rstufkhtsch-shshchyeyuya-7",
		"  Bob  Ross ":          "bob-ross",
		"李":                     "",
		strings.Repeat("я", 40): strings.Repeat("ya", 16),
	} {
		if got := core.SlugFromName(name); got != want {
			t.Errorf("SlugFromName(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestInviteWorksOnceAndFor24Hours(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	invite := func(slug string) string {
		code, err := w.svc.CreateParticipant(t.Context(), slug, "Somebody")
		w.ok(err)
		return code
	}

	once, inTime, late := invite("once"), invite("in-time"), invite("late")
	_, name, err := w.svc.Login(t.Context(), once, "ios")
	w.ok(err)
	if name != "Somebody" {
		t.Errorf("Login returned name %q", name)
	}
	_, _, err = w.svc.Login(t.Context(), once, "ios")
	w.fails("second login with the same invite", err, core.ErrUnauthorized)

	w.advance(24*time.Hour - time.Second)
	_, _, err = w.svc.Login(t.Context(), inTime, "android")
	w.ok(err)
	w.advance(2 * time.Second)
	_, _, err = w.svc.Login(t.Context(), late, "ios")
	w.fails("login after 24 hours", err, core.ErrUnauthorized)

	_, _, err = w.svc.Login(t.Context(), "gti_unknown", "ios")
	w.fails("login with a made-up invite", err, core.ErrUnauthorized)
}

func TestUnknownPlatformDoesNotSpendInvite(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	code, err := w.svc.Reinvite(t.Context(), "anya")
	w.ok(err)
	_, _, err = w.svc.Login(t.Context(), code, "windows phone")
	w.invalid("login from an unknown platform", err)
	w.login(code)
}

func TestReinviteRevokesOldPhonesAtOnce(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	code, err := w.svc.Reinvite(t.Context(), "anya")
	w.ok(err)

	_, err = w.svc.AuthPhone(t.Context(), w.anya.phoneToken)
	w.fails("the old phone", err, core.ErrUnauthorized)
	_, err = w.svc.AuthAgent(t.Context(), w.anya.agentToken)
	w.ok(err)
	_, err = w.svc.AuthPhone(t.Context(), w.borya.phoneToken)
	w.ok(err)

	_, phone := w.login(code)
	if phone.ParticipantID != w.anya.phone.ParticipantID {
		t.Error("the new phone belongs to somebody else")
	}
	_, err = w.svc.Reinvite(t.Context(), "nobody")
	w.fails("invite for an unknown participant", err, core.ErrNotFound)
}

func TestReinviteCancelsUnusedInvites(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	first, err := w.svc.CreateParticipant(t.Context(), "vitya", "Vitya")
	w.ok(err)
	second, err := w.svc.Reinvite(t.Context(), "vitya")
	w.ok(err)

	_, _, err = w.svc.Login(t.Context(), first, "ios")
	w.fails("the replaced invite", err, core.ErrUnauthorized)
	w.login(second)
}

func TestReinviteEnablesDisabledParticipant(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.ok(w.svc.DisableParticipant(t.Context(), "anya"))
	code, err := w.svc.Reinvite(t.Context(), "anya")
	w.ok(err)

	_, phone := w.login(code)
	_, err = w.svc.AuthAgent(t.Context(), w.anya.agentToken)
	w.fails("the agent from before the ban", err, core.ErrUnauthorized)
	w.newAgent(phone, "laptop", "") // the name is free again
}

func TestSameNameDoesNotGetExistingAccount(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	code, err := w.svc.CreateParticipant(t.Context(), "anya", "Another Anya")
	w.fails("a taken name", err, core.ErrTaken)
	if code != "" {
		t.Error("an invite was issued together with the error")
	}
	_, err = w.svc.AuthPhone(t.Context(), w.anya.phoneToken)
	w.ok(err)
}

func TestAgentTokenIsNotPhoneToken(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	_, err := w.svc.AuthPhone(t.Context(), w.anya.agentToken)
	w.fails("agent token as a phone", err, core.ErrUnauthorized)
	_, err = w.svc.AuthAgent(t.Context(), w.anya.phoneToken)
	w.fails("phone token as an agent", err, core.ErrUnauthorized)
	_, err = w.svc.AuthAgent(t.Context(), "")
	w.fails("no token", err, core.ErrUnauthorized)
}

func TestRevokedAgentLosesAccessAndSlugIsFree(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	_, err := w.svc.CreateAgent(t.Context(), w.anya.phone, "laptop", "")
	w.fails("a second agent with the same name", err, core.ErrTaken)

	w.ok(w.svc.RevokeAgent(t.Context(), w.anya.phone, "laptop"))
	_, err = w.svc.AuthAgent(t.Context(), w.anya.agentToken)
	w.fails("revoked token", err, core.ErrUnauthorized)
	_, err = w.svc.Directory(t.Context(), w.anya.agent)
	w.fails("directory for an agent revoked after the token check", err, core.ErrUnauthorized)

	_, agent := w.newAgent(w.anya.phone, "laptop", "")
	if agent.ID == w.anya.agent.ID {
		t.Error("the new agent took over the identity of the revoked one")
	}
	_, err = w.svc.AuthAgent(t.Context(), w.anya.agentToken)
	w.fails("revoked token after the name was reused", err, core.ErrUnauthorized)
}

func TestRevokedPhoneValueCannotAct(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	_, err := w.svc.Reinvite(t.Context(), "anya") // the token check has already passed
	w.ok(err)

	_, err = w.svc.CreateAgent(t.Context(), w.anya.phone, "server", "")
	w.fails("CreateAgent", err, core.ErrUnauthorized)
	w.fails("RevokeAgent", w.svc.RevokeAgent(t.Context(), w.anya.phone, "laptop"), core.ErrUnauthorized)
	_, err = w.svc.OwnAgents(t.Context(), w.anya.phone)
	w.fails("OwnAgents", err, core.ErrUnauthorized)
	_, err = w.svc.AuthAgent(t.Context(), w.anya.agentToken)
	w.ok(err)
}

func TestDisabledParticipantLosesEverything(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	vitya, err := w.svc.CreateParticipant(t.Context(), "vitya", "Vitya")
	w.ok(err)
	w.ok(w.svc.DisableParticipant(t.Context(), "vitya"))
	w.ok(w.svc.DisableParticipant(t.Context(), "anya"))

	_, _, err = w.svc.Login(t.Context(), vitya, "ios")
	w.fails("Login with an invite issued before", err, core.ErrUnauthorized)
	_, err = w.svc.AuthPhone(t.Context(), w.anya.phoneToken)
	w.fails("AuthPhone", err, core.ErrUnauthorized)
	_, err = w.svc.AuthAgent(t.Context(), w.anya.agentToken)
	w.fails("AuthAgent", err, core.ErrUnauthorized)
	seen, err := w.svc.Directory(t.Context(), w.borya.agent)
	w.ok(err)
	if len(seen) != 0 {
		t.Errorf("Borya still sees %v", seen)
	}
	w.fails("an unknown participant", w.svc.DisableParticipant(t.Context(), "nobody"), core.ErrNotFound)
}

func TestDirectoryListsEveryoneElse(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.newAgent(w.anya.phone, "Server", "Anya's server") // names are case-insensitive

	seen, err := w.svc.Directory(t.Context(), w.anya.agent)
	w.ok(err)
	want := []core.DirectoryEntry{
		{Address: "anya/server", Owner: "Anya", Description: "Anya's server"},
		{Address: "borya/mac", Owner: "Borya", Description: "Borya's Mac"},
	}
	if !slices.Equal(seen, want) {
		t.Errorf("Directory = %v, want %v", seen, want)
	}
	if w.anya.agent.Address != "anya/laptop" || w.anya.agent.Description != "Anya's laptop" {
		t.Errorf("AuthAgent returned %+v", w.anya.agent)
	}
}

func TestNamesAreRestricted(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	for _, slug := range []string{"", "two words", "-dash", "laptøp", "a/b", strings.Repeat("a", 33)} {
		_, err := w.svc.CreateAgent(t.Context(), w.anya.phone, slug, "")
		w.invalid("agent "+slug, err)
		_, err = w.svc.CreateParticipant(t.Context(), slug, "Name")
		w.invalid("participant "+slug, err)
	}
	w.newAgent(w.anya.phone, strings.Repeat("a", 32), "")
	for _, name := range []string{"", " \u3164 ", strings.Repeat("ø", 101)} {
		_, err := w.svc.CreateParticipant(t.Context(), "vitya", name)
		w.invalid("participant named "+name, err)
	}
	_, err := w.svc.CreateParticipant(t.Context(), "vitya", strings.Repeat("ø", 100)) // 200 bytes
	w.ok(err)
}

func TestDescriptionIsShortAndOneLine(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.newAgent(w.anya.phone, "long", strings.Repeat("ø", 100)) // 200 bytes
	_, err := w.svc.CreateAgent(t.Context(), w.anya.phone, "longer", strings.Repeat("ø", 101))
	w.invalid("101 characters", err)
	_, agent := w.newAgent(w.anya.phone, "lines", "First\nsecond\u202e")
	if agent.Description != "First second" {
		t.Errorf("Description = %q", agent.Description)
	}
}

func TestPhoneCannotTouchForeignAgents(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.fails("Borya revokes Anya's agent", w.svc.RevokeAgent(t.Context(), w.borya.phone, "laptop"), core.ErrNotFound)
	w.fails("Anya revokes a nameless agent", w.svc.RevokeAgent(t.Context(), w.anya.phone, ""), core.ErrNotFound)
	_, err := w.svc.AuthAgent(t.Context(), w.anya.agentToken)
	w.ok(err)
	own, err := w.svc.OwnAgents(t.Context(), w.borya.phone)
	w.ok(err)
	if len(own) != 1 || own[0].Slug != "mac" || own[0].Description != "Borya's Mac" || !own[0].CreatedAt.Equal(w.now) {
		t.Errorf("OwnAgents = %+v", own)
	}
}

func TestLastSeenMovesOncePerMinute(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	lastSeen := func() time.Time {
		t.Helper()
		_, err := w.svc.AuthAgent(t.Context(), w.anya.agentToken)
		w.ok(err)
		own, err := w.svc.OwnAgents(t.Context(), w.anya.phone)
		w.ok(err)
		if own[0].LastSeenAt == nil {
			t.Fatal("no last seen time")
		}
		return *own[0].LastSeenAt
	}

	first := w.now
	if got := lastSeen(); !got.Equal(first) {
		t.Errorf("after the first call: %v, want %v", got, first)
	}
	w.advance(59 * time.Second)
	if got := lastSeen(); !got.Equal(first) {
		t.Errorf("after 59 seconds: %v, want %v", got, first)
	}
	w.advance(time.Second)
	if got := lastSeen(); !got.Equal(w.now) {
		t.Errorf("after a minute: %v, want %v", got, w.now)
	}
}

// Strangers may try codes as often as they like. They must not take turns with
// the people who use gate: all writes wait for one lock.
func TestWrongCodeDoesNotWaitForWriters(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	var once sync.Once
	writing, finish := make(chan struct{}), make(chan struct{})
	slow := core.New(w.pool, core.Options{Now: func() time.Time {
		once.Do(func() { close(writing); <-finish })
		return w.now
	}})
	done := make(chan error)
	go func() { done <- slow.DisableParticipant(t.Context(), "anya") }()
	<-writing

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	wrong, _ := secret.New(secret.Invite)
	_, _, err := w.svc.Login(ctx, wrong, "ios")
	close(finish)
	w.fails("a wrong code", err, core.ErrUnauthorized)
	w.ok(<-done)
}
