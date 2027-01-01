// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package apitoken

import (
	"fmt"
	"io"
	"strings"

	"github.com/pisati-platform/pisati/internal/core/auth"
)

// Prefix starts every token's spelling, so that a token is known for
// what it is wherever it turns up, by a person or a secret scanner.
const Prefix = "pisati_"

// redacted is how a Secret shows, as an auth.Token does.
const redacted = "[redacted]"

// Secret is a token itself: an auth.Token, 256 bits, spelt as Prefix and
// the Token's 43 characters of unpadded base64url. NewSecret makes one
// from random bytes and ParseSecret reads one back. Reveal gives its
// spelling, to show its writer once, and Digest what to store in its
// place.
//
// fmt (every verb), slog and encoding/json show a Secret as [redacted],
// as they show an auth.Token, also when a Secret sits in another value's
// field. The zero Secret is no token: its Reveal is "" and its Digest
// the zero Digest, which matches nothing.
type Secret struct {
	token auth.Token
}

// NewSecret returns the Secret of b, 32 bytes the caller draws from
// crypto/rand, or an error wrapping auth.ErrInvalid when every byte of b
// is zero.
func NewSecret(b [32]byte) (Secret, error) {
	t, err := auth.NewToken(b)
	if err != nil {
		return Secret{}, fmt.Errorf("apitoken: %w", err)
	}
	return Secret{token: t}, nil
}

// ParseSecret returns the Secret that s spells, or false unless s is
// exactly Prefix and a spelling auth.ParseToken takes: nothing before
// it, nothing after it, and no other case.
func ParseSecret(s string) (Secret, bool) {
	rest, ok := strings.CutPrefix(s, Prefix)
	if !ok {
		return Secret{}, false
	}
	t, ok := auth.ParseToken(rest)
	if !ok {
		return Secret{}, false
	}
	return Secret{token: t}, true
}

// Reveal returns s's spelling, Prefix and 43 characters, to show its
// writer once; "" for the zero Secret.
func (s Secret) Reveal() string {
	t := s.token.Reveal()
	if t == "" {
		return ""
	}
	return Prefix + t
}

// Digest returns the SHA-256 of s's 32 bytes, to store in its place; the
// zero Digest for the zero Secret.
func (s Secret) Digest() auth.Digest {
	return s.token.Digest()
}

// Format prints the Secret as [redacted], whatever the verb and flags.
func (Secret) Format(f fmt.State, _ rune) {
	io.WriteString(f, redacted) //nolint:errcheck // fmt.State writes into fmt's own buffer, which cannot fail, and Format has no error to return
}

// MarshalText returns [redacted], so encoding/json and slog's handlers,
// which use it, never show the token.
func (Secret) MarshalText() ([]byte, error) {
	return []byte(redacted), nil
}
