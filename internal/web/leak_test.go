package web_test

import (
	"strings"
	"testing"
	"time"

	"github.com/lueurxax/gate/internal/core"
)

func TestNothingLeaksBeforeApproval(t *testing.T) {
	t.Parallel()
	s := newSite(t, quick(50*time.Millisecond, 10*time.Millisecond))
	anya, borya := s.connect(s.anya), s.connect(s.borya)
	opened := s.send(s.anya, "borya/mac", "Start", "Plain text")
	s.approve(s.borya, opened.MessageID)
	open := opened.ConversationID.String()
	link := s.waitOf(borya, open)
	_, watch := borya.watch()

	// Two messages carry the marker: in a new conversation and in the open one.
	fresh := anya.fields("send_message", args{"to": "borya/mac", "summary": marker, "body": "Text " + marker})["conversation_id"].(string)
	reply, err := s.svc.Reply(t.Context(), s.anya.id, opened.ConversationID, 0, core.Draft{Summary: "And " + marker, Body: marker})
	s.ok(err)

	check := func(when, waiting string) {
		t.Helper()
		seen := map[string]string{
			"check_inbox":  borya.text("check_inbox", nil),
			"and wait":     borya.text("check_inbox", args{"wait": true}),
			"list_agents":  borya.text("list_agents", nil),
			"read all":     borya.text("read_conversation", args{"conversation_id": open}),
			"read new":     borya.text("read_conversation", args{"conversation_id": open, "after": 1}),
			"wait":         s.get("", "/w/"+link).body,
			"watch":        s.get("", watch).body,
			"the log":      s.log.String(),
			"wrong cursor": failure(borya, "read_conversation", args{"conversation_id": open, "after": 2}),
			"wrong reply":  failure(borya, "reply", args{"conversation_id": open, "after": 2, "summary": "s", "body": "b"}),
			"stranger":     failure(borya, "read_conversation", args{"conversation_id": fresh}),
			"blind reply":  failure(borya, "reply", args{"conversation_id": fresh, "after": 0, "summary": "s", "body": "b"}),
		}
		for where, text := range seen {
			if strings.Contains(text, marker) {
				t.Errorf("%s: %s shows the message:\n%s", when, where, text)
			}
		}
		if seen["watch"] != "" {
			t.Errorf("%s: the wait for new conversations says %q", when, seen["watch"])
		}
		if seen["stranger"] != "No such conversation. Call check_inbox." || seen["blind reply"] != seen["stranger"] {
			t.Errorf("%s: Borya's agent learns of a conversation: %q, %q", when, seen["stranger"], seen["blind reply"])
		}
		for _, where := range []string{"check_inbox", "and wait", "read all", "read new"} {
			if strings.Contains(seen[where], fresh) || !strings.Contains(strings.ReplaceAll(seen[where], `"`, ""), "waiting_for_your_owner: "+waiting) {
				t.Errorf("%s: %s must show only the number %s:\n%s", when, where, waiting, seen[where])
			}
		}
	}
	check("before the decision", "2")
	if got := anya.text("read_conversation", args{"conversation_id": fresh}); !strings.Contains(got, "waiting for the other owner's approval") || strings.Count(got, marker) != 2 {
		t.Errorf("the sender doesn't see its own message:\n%s", got)
	}

	phone, err := s.svc.AuthPhone(t.Context(), s.borya.phone)
	s.ok(err)
	pending, err := s.svc.Pending(t.Context(), phone)
	s.ok(err)
	for _, m := range pending {
		if m.ID != reply.MessageID {
			s.decide(s.borya.phone, "reject", m.ID).want(200)
		}
	}
	check("after the first rejection", "1")
	s.decide(s.borya.phone, "reject", reply.MessageID).want(200)
	check("after both rejections", "0")
}

func failure(a agent, tool string, in args) string {
	a.t.Helper()
	text, failed := a.call(tool, in)
	if !failed {
		a.t.Errorf("%s(%v) must fail: %s", tool, in, text)
	}
	return text
}

// waitOf reads a conversation and returns its wait link.
func (s *site) waitOf(a agent, conversation string) string {
	s.t.Helper()
	_, link, ok := strings.Cut(a.text("read_conversation", args{"conversation_id": conversation}), "/w/")
	if !ok {
		s.t.Fatal("no wait link")
	}
	link, _, _ = strings.Cut(link, "\n")
	return link
}
