// Package secret creates the random strings that give access to gate:
// invites, tokens and one-time links. Only their hashes are stored.
package secret

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"strings"
)

// Kind is the prefix that tells what a secret is for.
type Kind string

const (
	Invite Kind = "gti_"
	Phone  Kind = "gtp_"
	Agent  Kind = "gta_"
	Wait   Kind = "gtw_"
	Upload Kind = "gtu_"
)

// New returns a random secret and the hash to store instead of it.
func New(k Kind) (plain string, hash []byte) {
	var b [32]byte
	_, _ = rand.Read(b[:]) // never fails: it crashes the program instead
	plain = string(k) + base64.RawURLEncoding.EncodeToString(b[:])
	return plain, Hash(plain)
}

// Hash returns what the database keeps. The secrets are random and long, so a
// plain SHA-256 is enough: there is nothing to guess.
func Hash(plain string) []byte {
	h := sha256.Sum256([]byte(plain))
	return h[:]
}

// Is tells whether plain looks like a secret of this kind.
func Is(plain string, k Kind) bool {
	return strings.HasPrefix(plain, string(k))
}
