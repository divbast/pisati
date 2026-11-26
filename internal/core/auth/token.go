// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package auth

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"io"
)

// Digest is the SHA-256 of a token or a recovery code: what the database
// keeps in its place, so that someone who reads the database, or a
// backup, learns no secret from it. The zero Digest is the digest of no
// secret, such as a zero Token's: Equal matches it to nothing, itself
// included, so a Digest left unfilled matches no stored one.
type Digest [32]byte

// Equal reports whether d and other are the same digest, comparing them
// in constant time. It is false when either is the zero Digest.
func (d Digest) Equal(other Digest) bool {
	var zero Digest
	same := subtle.ConstantTimeCompare(d[:], other[:])
	// When d and other are the same, d is zero only if both are.
	empty := subtle.ConstantTimeCompare(d[:], zero[:])
	return same&^empty == 1
}

// tokenChars is how long a Token is spelt: 32 bytes in unpadded base64.
const tokenChars = 43

// tokenEncoding returns how a Token is spelt: unpadded base64url. Strict
// refuses a spelling whose two unused bits are set, so that a token has
// one spelling.
func tokenEncoding() *base64.Encoding {
	return base64.RawURLEncoding.Strict()
}

// Token is a 256-bit secret that a browser or a link carries, spelt as 43
// characters of unpadded base64url: a setup token's, an invite's, a
// one-time link's, a device cookie's or a session's. NewToken makes one
// from random bytes and ParseToken reads one back. Reveal gives its
// spelling, to send, and Digest what to store in its place.
//
// fmt (every verb), slog and encoding/json show a Token as [redacted],
// also when it sits in another value's unexported field. The zero Token
// is no token: its Reveal is "" and its Digest the zero Digest, which
// matches nothing. Tokens do not compare with ==.
type Token struct {
	// A function rather than the bytes, for the reason Password holds one:
	// fmt prints a function as its address.
	secret func() [32]byte
}

// NewToken returns the Token of b, 32 bytes the caller draws from
// crypto/rand, or an error wrapping ErrInvalid when every byte of b is
// zero, which is what a buffer never filled holds.
func NewToken(b [32]byte) (Token, error) {
	if b == ([32]byte{}) {
		return Token{}, refuseZero("NewToken", "a token", len(b))
	}
	return Token{secret: func() [32]byte { return b }}, nil
}

// ParseToken returns the Token that s spells, or false unless s is
// exactly 43 characters of unpadded base64url whose last leaves the two
// unused bits clear: the one spelling of 32 bytes, which is what Reveal
// gives. It also returns false for the spelling of 32 zero bytes, which
// NewToken never makes.
func ParseToken(s string) (Token, bool) {
	var b [32]byte
	if len(s) != tokenChars {
		return Token{}, false
	}
	// base64 skips newlines, so a spelling of 43 characters that holds one
	// decodes to fewer than 32 bytes.
	if n, err := tokenEncoding().Decode(b[:], []byte(s)); err != nil || n != len(b) {
		return Token{}, false
	}
	t, err := NewToken(b)
	return t, err == nil
}

// Reveal returns t's spelling, 43 characters of unpadded base64url, to
// send to the browser or put in a link; "" for the zero Token.
func (t Token) Reveal() string {
	if t.secret == nil {
		return ""
	}
	b := t.secret()
	return tokenEncoding().EncodeToString(b[:])
}

// Digest returns the SHA-256 of t's 32 bytes, to store in its place; the
// zero Digest for the zero Token.
func (t Token) Digest() Digest {
	if t.secret == nil {
		return Digest{}
	}
	b := t.secret()
	return sha256.Sum256(b[:])
}

// Format prints the Token as [redacted], whatever the verb and flags.
func (Token) Format(f fmt.State, _ rune) {
	io.WriteString(f, redacted) //nolint:errcheck // fmt.State writes into fmt's own buffer, which cannot fail, and Format has no error to return
}

// MarshalText returns [redacted], so encoding/json and slog's handlers,
// which use it, never show the token.
func (Token) MarshalText() ([]byte, error) {
	return []byte(redacted), nil
}

// refuseZero returns the error a constructor named fn returns when the n
// random bytes it was given for what are all zero.
func refuseZero(fn, what string, n int) error {
	return refuse("auth.%s was given %d bytes that are all zero, but %s is %d bytes from crypto/rand, which is a bug "+
		"in Pisati", fn, n, what, n)
}
