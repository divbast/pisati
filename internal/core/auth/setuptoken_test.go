// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package auth_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"slices"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/auth"
)

// The bytes the setup token tests are made from: text, so that a leak of
// them is easy to see, and spelt at run time, so that no spelling of a
// token sits in the source for a secret scanner to take for one.
const (
	setupSeed  = "pisati-setup-token-test-~~~???!!"
	otherSeed  = "another-setup-token-of-32-bytes!"
	longerSeed = "a-setup-token-of-forty-eight-bytes-is-also-fine!"
)

// opensslText is what openssl rand -base64 32 writes for seed: its bytes
// in standard base64, padded, and one newline.
func opensslText(seed string) string {
	return base64.StdEncoding.EncodeToString([]byte(seed)) + "\n"
}

func parseSetupToken(t testing.TB, text string) auth.SetupToken {
	t.Helper()
	tok, err := auth.ParseSetupToken([]byte(text))
	if err != nil {
		t.Fatalf("ParseSetupToken: %v", err)
	}
	return tok
}

func TestParseSetupToken(t *testing.T) {
	t.Parallel()

	seed := []byte(setupSeed)
	std := base64.StdEncoding.EncodeToString(seed)
	short := []byte(setupSeed[:31])
	// The last of 43 unpadded characters carries 2 bits that 32 bytes leave
	// unused; one that sets them is no one spelling of any bytes.
	raw := base64.RawStdEncoding.EncodeToString(seed)
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	unused := raw[:42] + string(alphabet[strings.IndexByte(alphabet, raw[42])|1])

	accepted := []struct{ name, text string }{
		{"openssl rand -base64 32: 44 characters and a newline", opensslText(setupSeed)},
		{"44 characters and no newline", std},
		{"standard base64, unpadded", raw},
		{"base64url, unpadded", base64.RawURLEncoding.EncodeToString(seed)},
		{"base64url, padded", base64.URLEncoding.EncodeToString(seed) + "\n"},
		{"48 bytes", opensslText(longerSeed)},
	}
	for _, c := range accepted {
		tok, err := auth.ParseSetupToken([]byte(c.text))
		if err != nil || !tok.Configured() || !tok.Matches(c.text) {
			t.Errorf("%s: ParseSetupToken = configured %t, %v, matching its own text %t; want a token, nil, true",
				c.name, tok.Configured(), err, tok.Matches(c.text))
		}
	}

	refused := []struct {
		name, text string
		want       error
	}{
		{"31 bytes, as openssl rand -base64 31 writes them", opensslText(string(short)), auth.ErrSetupTokenShort},
		{"31 bytes in base64url", base64.RawURLEncoding.EncodeToString(short), auth.ErrSetupTokenShort},
		{"nothing", "", auth.ErrSetupTokenShort},
		{"a newline alone", "\n", auth.ErrSetupTokenShort},
		{"not base64!", "not base64!", auth.ErrSetupTokenForm},
		{"two newlines after it", std + "\n\n", auth.ErrSetupTokenForm},
		{"a carriage return and a newline after it", std + "\r\n", auth.ErrSetupTokenCarriageReturn},
		{"a carriage return alone after it", std + "\r", auth.ErrSetupTokenCarriageReturn},
		{"a carriage return inside it", std[:20] + "\r" + std[20:], auth.ErrSetupTokenForm},
		{"a newline inside it", std[:20] + "\n" + std[20:], auth.ErrSetupTokenForm},
		{"a space before it", " " + std, auth.ErrSetupTokenForm},
		{"a space after it", std + " ", auth.ErrSetupTokenForm},
		{"both alphabets", "+" + base64.RawURLEncoding.EncodeToString(seed)[1:42] + "_", auth.ErrSetupTokenForm},
		{"one = too many", std + "=", auth.ErrSetupTokenForm},
		{"padding where none belongs", raw[:40] + "====", auth.ErrSetupTokenForm},
		{"= inside it", std[:20] + "=" + std[21:], auth.ErrSetupTokenForm},
		{"the unused bits set", unused, auth.ErrSetupTokenForm},
		{"32 zero bytes", base64.StdEncoding.EncodeToString(make([]byte, 32)) + "\n", auth.ErrSetupTokenZero},
		{"48 zero bytes in base64url", base64.RawURLEncoding.EncodeToString(make([]byte, 48)), auth.ErrSetupTokenZero},
		{"31 zero bytes", base64.StdEncoding.EncodeToString(make([]byte, 31)), auth.ErrSetupTokenShort},
	}
	for _, c := range refused {
		tok, err := auth.ParseSetupToken([]byte(c.text))
		if err != c.want { //nolint:errorlint // ParseSetupToken returns its sentinels unwrapped, as its doc says, which this holds it to
			t.Errorf("%s: ParseSetupToken error %v, want %v itself", c.name, err, c.want)
		}
		if tok.Configured() || tok.Matches(c.text) {
			t.Errorf("%s: ParseSetupToken gave a token, configured %t, want the zero SetupToken", c.name, tok.Configured())
		}
		if err != nil && strings.Contains(err.Error(), strings.TrimSpace(c.text)) && strings.TrimSpace(c.text) != "" {
			t.Errorf("%s: the error %q repeats the text", c.name, err)
		}
	}

	// One byte not zero is enough.
	almost := make([]byte, 32)
	almost[31] = 1
	if _, err := auth.ParseSetupToken([]byte(base64.StdEncoding.EncodeToString(almost))); err != nil {
		t.Errorf("31 zero bytes and a one: ParseSetupToken error %v, want none", err)
	}

	// The text is the caller's: ParseSetupToken changes none of it.
	text := []byte(opensslText(setupSeed))
	before := bytes.Clone(text)
	parseSetupToken(t, string(text))
	if _, err := auth.ParseSetupToken(text); err != nil || !bytes.Equal(text, before) {
		t.Errorf("ParseSetupToken changed its text to %q, or refused it: %v", text, err)
	}
}

func TestSetupTokenMatches(t *testing.T) {
	t.Parallel()

	seed := []byte(setupSeed)
	tok := parseSetupToken(t, opensslText(setupSeed))
	for _, typed := range []string{
		opensslText(setupSeed),
		base64.StdEncoding.EncodeToString(seed),
		base64.RawStdEncoding.EncodeToString(seed),
		base64.URLEncoding.EncodeToString(seed),
		base64.RawURLEncoding.EncodeToString(seed),
	} {
		if !tok.Matches(typed) {
			t.Errorf("Matches(%q) = false, want true: the same bytes, in either alphabet, padded or not", typed)
		}
	}

	std := base64.StdEncoding.EncodeToString(seed)
	changed := []byte(std)
	changed[10] ^= 'a' ^ 'b'
	for _, typed := range []string{
		"",
		"\n",
		opensslText(otherSeed),
		base64.StdEncoding.EncodeToString(seed[:31]),
		base64.StdEncoding.EncodeToString(append(bytes.Clone(seed), '!')),
		string(changed),
		" " + std,
		std + " ",
		"not base64!",
	} {
		if tok.Matches(typed) {
			t.Errorf("Matches(%q) = true, want false", typed)
		}
	}

	var zero auth.SetupToken
	if zero.Configured() {
		t.Error("the zero SetupToken is configured, want none")
	}
	for _, typed := range []string{"", "\n", std, opensslText(setupSeed)} {
		if zero.Matches(typed) {
			t.Errorf("the zero SetupToken matches %q, want nothing", typed)
		}
	}
	if !tok.Configured() {
		t.Error("a parsed SetupToken is not configured")
	}
}

func TestSetupTokenRedacted(t *testing.T) {
	t.Parallel()

	seed := []byte(setupSeed)
	tok := parseSetupToken(t, opensslText(setupSeed))
	digest := sha256.Sum256(seed)
	leaks := forms(seed, base64.StdEncoding.EncodeToString(seed), base64.RawURLEncoding.EncodeToString(seed))
	assertRedacted(t, tok, append(leaks, forms(digest[:])...)...)
}

// FuzzParseSetupToken holds ParseSetupToken to its rules for any text: it
// refuses with one of its two errors and the zero SetupToken, or it gives
// a token of at least 32 bytes that matches the text, and the same bytes
// in either alphabet, padded or not, and nothing else.
func FuzzParseSetupToken(f *testing.F) {
	seed := []byte(setupSeed)
	for _, s := range []string{
		opensslText(setupSeed),
		base64.StdEncoding.EncodeToString(seed),
		base64.RawURLEncoding.EncodeToString(seed),
		base64.URLEncoding.EncodeToString(seed) + "\n",
		opensslText(longerSeed),
		opensslText(setupSeed[:31]),
		"",
		"\n",
		"not base64!",
		base64.StdEncoding.EncodeToString(seed) + "\r\n",
		base64.StdEncoding.EncodeToString(seed)[:20] + "\n" + base64.StdEncoding.EncodeToString(seed)[20:],
		"+" + base64.RawURLEncoding.EncodeToString(seed)[1:],
		base64.StdEncoding.EncodeToString(make([]byte, 32)) + "\n",
		base64.RawURLEncoding.EncodeToString(make([]byte, 64)),
	} {
		f.Add([]byte(s))
	}
	f.Fuzz(func(t *testing.T, text []byte) {
		before := bytes.Clone(text)
		tok, err := auth.ParseSetupToken(text)
		if !bytes.Equal(text, before) {
			t.Fatalf("ParseSetupToken changed its text from %q to %q", before, text)
		}
		if err != nil {
			checkRefusal(t, text, tok, err)
			return
		}
		b, decodes := decodeLeniently(text)
		if !decodes || len(b) < auth.SetupTokenMinBytes || allZero(b) {
			t.Fatalf("ParseSetupToken(%q) took it, but it decodes to %x, %t", text, b, decodes)
		}
		if !tok.Configured() || !tok.Matches(string(text)) {
			t.Fatalf("ParseSetupToken(%q) gave a token that is configured %t, or does not match its text", text, tok.Configured())
		}
		for _, enc := range []*base64.Encoding{
			base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding,
		} {
			if s := enc.EncodeToString(b); !tok.Matches(s) {
				t.Fatalf("the token of %q does not match %q, the same bytes", text, s)
			}
		}
		other := bytes.Clone(b)
		other[len(other)-1] ^= 1
		if s := base64.StdEncoding.EncodeToString(other); tok.Matches(s) {
			t.Fatalf("the token of %q matches %q, other bytes", text, s)
		}
	})
}

// allZero reports whether every byte of b is zero.
func allZero(b []byte) bool {
	return !slices.ContainsFunc(b, func(c byte) bool { return c != 0 })
}

// checkRefusal fails t unless err, with which ParseSetupToken refused
// text, is one of its four and fits text, and tok is no token.
func checkRefusal(t *testing.T, text []byte, tok auth.SetupToken, err error) {
	t.Helper()
	b, decodes := decodeLeniently(text)
	if err != auth.ErrSetupTokenShort && err != auth.ErrSetupTokenForm && err != auth.ErrSetupTokenZero && //nolint:errorlint // its sentinels come unwrapped, as its doc says
		err != auth.ErrSetupTokenCarriageReturn { //nolint:errorlint // as above
		t.Fatalf("ParseSetupToken(%q) error %v, which is none of its four", text, err)
	}
	if err == auth.ErrSetupTokenCarriageReturn && !bytes.HasSuffix(bytes.TrimSuffix(text, []byte("\n")), []byte("\r")) { //nolint:errorlint // as above
		t.Fatalf("ParseSetupToken(%q) found a carriage return ending its line, but none does", text)
	}
	if tok.Configured() || tok.Matches(string(text)) {
		t.Fatalf("ParseSetupToken(%q) refused it with %v, but gave a token", text, err)
	}
	if err == auth.ErrSetupTokenShort && (!decodes || len(b) >= auth.SetupTokenMinBytes) { //nolint:errorlint // as above
		t.Fatalf("ParseSetupToken(%q) found it short, but it decodes to %d bytes, %t", text, len(b), decodes)
	}
	if err == auth.ErrSetupTokenZero && (!decodes || len(b) < auth.SetupTokenMinBytes || !allZero(b)) { //nolint:errorlint // as above
		t.Fatalf("ParseSetupToken(%q) found it all zero, but it decodes to %x, %t", text, b, decodes)
	}
}

// decodeLeniently returns the bytes text spells in base64, either
// alphabet, padded or not, after one newline at its end, or false when it
// spells none: what ParseSetupToken reads, without its strictness about
// the bits the last character leaves unused, which this test leaves to
// ParseSetupToken alone.
func decodeLeniently(text []byte) ([]byte, bool) {
	s, _ := strings.CutSuffix(string(text), "\n")
	if strings.ContainsAny(s, "\r\n") || (strings.ContainsAny(s, "-_") && strings.ContainsAny(s, "+/")) {
		return nil, false
	}
	s = strings.NewReplacer("-", "+", "_", "/").Replace(s)
	enc := base64.RawStdEncoding
	if strings.HasSuffix(s, "=") {
		enc = base64.StdEncoding
	}
	b, err := enc.DecodeString(s)
	if err != nil {
		return nil, false
	}
	return b, true
}
