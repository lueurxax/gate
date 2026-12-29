package secret_test

import (
	"bytes"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/lueurxax/gate/internal/secret"
)

func TestNewSecretsDiffer(t *testing.T) {
	a, aHash := secret.New(secret.Agent)
	b, bHash := secret.New(secret.Agent)

	if a == b || bytes.Equal(aHash, bHash) {
		t.Fatalf("two secrets are the same: %q and %q", a, b)
	}
	// The prefix and 32 random bytes in base64url without padding.
	if !strings.HasPrefix(a, "gta_") || len(a) != len("gta_")+43 {
		t.Errorf("unexpected shape: %q", a)
	}
}

func TestHashIsStableAndHidesPlain(t *testing.T) {
	const want = "85dcc667f9799c41b3183b31cedd49e871d534719293f053e4adafc806451453" // printf 'gtp_example' | shasum -a 256
	if got := hex.EncodeToString(secret.Hash("gtp_example")); got != want {
		t.Errorf("Hash = %s, want %s", got, want)
	}

	plain, hash := secret.New(secret.Phone)
	if !bytes.Equal(hash, secret.Hash(plain)) {
		t.Error("New returned a hash that doesn't match its own secret")
	}
	if len(hash) != 32 || bytes.Contains(hash, []byte(plain)) {
		t.Errorf("the hash gives the secret away or has a wrong size: %d bytes", len(hash))
	}
}

func TestIsChecksKind(t *testing.T) {
	agent, _ := secret.New(secret.Agent)
	if !secret.Is(agent, secret.Agent) {
		t.Error("an agent token is not recognized as one")
	}
	for _, other := range []secret.Kind{secret.Invite, secret.Phone, secret.Wait, secret.Upload} {
		if secret.Is(agent, other) {
			t.Errorf("an agent token passes as %q", other)
		}
	}
}
