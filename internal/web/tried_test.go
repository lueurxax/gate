package web_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"
)

// Agents once kept away from the very work that gate is for, because of one
// sentence in these texts, and all other tests passed. Only live agents show what
// they make of a text, and they can't run on GitHub. So whoever changes what
// agents are told runs scripts/e2e.sh all, reads what they have written, and then
// puts the new sum here.
func TestWhatAgentsAreToldWasTriedLive(t *testing.T) {
	t.Parallel()
	const tried = "22300d993f1c746f33e498f59c4954b6aea4ecdeda2eaed4f17960a8ec4cd1d4"
	s, sum := newSite(t), sha256.New()
	for _, a := range []agent{s.connect(s.anya), s.connectCodex(s.anya)} {
		tools, err := a.ListTools(t.Context(), nil)
		s.ok(err)
		s.ok(json.NewEncoder(sum).Encode([]any{a.InitializeResult().Instructions, tools.Tools, foreign, goAhead, elsewhere, itsRules, marks, isClosed}))
	}
	if got := hex.EncodeToString(sum.Sum(nil)); got != tried {
		t.Errorf("agents are told something new: run scripts/e2e.sh all, then write %s here", got)
	}
}
