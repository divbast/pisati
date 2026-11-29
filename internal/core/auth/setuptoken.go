// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package auth

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
)

// SetupTokenMinBytes is the fewest bytes a setup token holds, once its
// base64 is decoded: 32, which is 256 bits, as openssl rand -base64 32
// writes them.
const SetupTokenMinBytes = 32

// The ways ParseSetupToken refuses a setup token. Each is returned as it
// is, unwrapped, so its message is fixed and never holds the token.
var (
	// ErrSetupTokenShort is a setup token, written in base64, of fewer than
	// SetupTokenMinBytes bytes.
	ErrSetupTokenShort = errors.New("the setup token holds fewer than 32 bytes")
	// ErrSetupTokenForm is a setup token not written in base64, in one
	// alphabet, standard or URL.
	ErrSetupTokenForm = errors.New("the setup token is not written in base64")
	// ErrSetupTokenZero is a setup token whose bytes are all zero, which
	// no random source gives.
	ErrSetupTokenZero = errors.New("the setup token's bytes are all zero")
	// ErrSetupTokenCarriageReturn is a setup token whose line ends with a
	// carriage return, as some editors on Windows write one.
	ErrSetupTokenCarriageReturn = errors.New("the setup token's line ends with a carriage return")
)

// SetupToken is the secret the operator gives Pisati, in a file, so that
// a visitor who has it may make the site's first owner on the setup page.
// ParseSetupToken reads one; Matches says whether a visitor typed it.
// It keeps only the SHA-256 of the token's bytes, never the bytes.
//
// fmt (every verb), slog and encoding/json show a SetupToken as
// [redacted], also when it sits in another value's unexported field, as a
// Token does. The zero SetupToken is none configured: Configured is false
// for it, and it matches nothing. SetupTokens do not compare with ==.
type SetupToken struct {
	// A function rather than the digest, for the reason Token holds one:
	// fmt prints a function as its address.
	digest func() Digest
}

// ParseSetupToken returns the setup token text holds, as the operator
// writes one: at least SetupTokenMinBytes bytes in base64, of the standard
// alphabet or the URL one, padded or not, with one newline after it or
// none, as openssl rand -base64 32 writes it. A carriage return at the
// end of its line is ErrSetupTokenCarriageReturn. Any other line break, a
// space, a character of neither alphabet, characters of both, padding out
// of place, and bits the last character leaves unused set, are
// ErrSetupTokenForm; fewer bytes, ErrSetupTokenShort; bytes that are all
// zero, which no random source gives, ErrSetupTokenZero. It does not
// change text.
func ParseSetupToken(text []byte) (SetupToken, error) {
	b, err := decodeSetupToken(text)
	// Cleared as a best effort: the token's copies in memory are fewer,
	// though Go may have made others.
	defer clear(b)
	if err != nil {
		return SetupToken{}, err
	}
	d := Digest(sha256.Sum256(b))
	return SetupToken{digest: func() Digest { return d }}, nil
}

// decodeSetupToken returns the bytes text spells, as ParseSetupToken reads
// them, in a slice of its own, or ParseSetupToken's error.
func decodeSetupToken(text []byte) ([]byte, error) {
	text, _ = bytes.CutSuffix(text, []byte("\n"))
	if bytes.HasSuffix(text, []byte("\r")) {
		return nil, ErrSetupTokenCarriageReturn
	}
	// base64 skips line breaks wherever they are: any left is refused, so
	// that a token is read from its one line alone.
	if bytes.ContainsAny(text, "\r\n") {
		return nil, ErrSetupTokenForm
	}
	enc := setupTokenEncoding(text)
	b := make([]byte, enc.DecodedLen(len(text)))
	n, err := enc.Decode(b, text)
	if err != nil {
		clear(b)
		return nil, ErrSetupTokenForm
	}
	if n < SetupTokenMinBytes {
		clear(b)
		return nil, ErrSetupTokenShort
	}
	// OR'd byte by byte, so that the check takes the same time for every
	// token of its length.
	var seen byte
	for _, c := range b[:n] {
		seen |= c
	}
	if seen == 0 {
		clear(b)
		return nil, ErrSetupTokenZero
	}
	return b[:n], nil
}

// setupTokenEncoding returns the encoding text is written in: the URL
// alphabet when it holds - or _, and the standard one otherwise, which
// the two share but for those and + and /, so that text holding
// characters of both decodes in neither; padded when it ends with =. Each
// is strict, so that bits the last character leaves unused must be clear,
// and a token has one spelling in each.
func setupTokenEncoding(text []byte) *base64.Encoding {
	url, padded := bytes.ContainsAny(text, "-_"), bytes.HasSuffix(text, []byte("="))
	switch {
	case url && padded:
		return base64.URLEncoding.Strict()
	case url:
		return base64.RawURLEncoding.Strict()
	case padded:
		return base64.StdEncoding.Strict()
	}
	return base64.RawStdEncoding.Strict()
}

// Configured reports whether t is a setup token: false for the zero
// SetupToken alone.
func (t SetupToken) Configured() bool {
	return t.digest != nil
}

// Matches reports whether typed, what a visitor typed for the setup token,
// is t: whether it reads as ParseSetupToken reads a setup token, and holds
// the same bytes, written in either alphabet, padded or not. It compares
// their SHA-256 digests, in constant time. The zero SetupToken matches
// nothing.
func (t SetupToken) Matches(typed string) bool {
	if t.digest == nil {
		return false
	}
	b, err := decodeSetupToken([]byte(typed))
	defer clear(b)
	if err != nil {
		return false
	}
	return t.digest().Equal(sha256.Sum256(b))
}

// Format prints the SetupToken as [redacted], whatever the verb and flags.
func (SetupToken) Format(f fmt.State, _ rune) {
	io.WriteString(f, redacted) //nolint:errcheck // fmt.State writes into fmt's own buffer, which cannot fail, and Format has no error to return
}

// MarshalText returns [redacted], so encoding/json and slog's handlers,
// which use it, never show the token.
func (SetupToken) MarshalText() ([]byte, error) {
	return []byte(redacted), nil
}
