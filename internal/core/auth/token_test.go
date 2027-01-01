// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package auth_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/auth"
)

// The bytes the tests make each secret from: text, so that a leak of them
// is easy to see.
const (
	tokenSeed    = "pisati-token-test-bytes-32-long!"
	recoverySeed = "pisati-recovery"
	rfcKeySeed   = "12345678901234567890" // RFC 4226 Appendix D's and RFC 6238 Appendix B's SHA-1 key
)

func newToken(t testing.TB, b [32]byte) auth.Token {
	t.Helper()
	tok, err := auth.NewToken(b)
	if err != nil {
		t.Fatalf("NewToken: %v", err)
	}
	return tok
}

func TestToken(t *testing.T) {
	b := [32]byte([]byte(tokenSeed))
	tok := newToken(t, b)
	s := tok.Reveal()
	if want := base64.RawURLEncoding.EncodeToString(b[:]); s != want || len(s) != 43 {
		t.Fatalf("NewToken(…).Reveal() = %q, want the 43 characters of unpadded base64url %q", s, want)
	}
	back, ok := auth.ParseToken(s)
	if !ok {
		t.Fatalf("ParseToken(%q) refused the spelling Reveal gave", s)
	}
	if back.Reveal() != s {
		t.Errorf("ParseToken(%q).Reveal() = %q, want the input", s, back.Reveal())
	}
	if want := auth.Digest(sha256.Sum256(b[:])); tok.Digest() != want || back.Digest() != want {
		t.Errorf("Digest() = %x and, parsed back, %x; want SHA-256 of the bytes, %x", tok.Digest(), back.Digest(), want)
	}

	// The last of the 43 characters carries 2 bits that 32 bytes leave
	// unused; the one spelling leaves them clear.
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	last := strings.IndexByte(alphabet, s[42])
	for _, c := range []struct{ name, s string }{
		{"empty", ""},
		{"42 characters", s[:42]},
		{"44 characters", s + "A"},
		{"padded", base64.URLEncoding.EncodeToString(b[:])},
		{"a +", "+" + s[1:]},
		{"a /", "/" + s[1:]},
		{"an unused bit set", s[:42] + string(alphabet[last|1])},
		{"a newline among 43 characters", s[:21] + "\n" + s[22:]},
		{"a space", " " + s[1:]},
		{"32 bytes that are all zero", strings.Repeat("A", 43)},
	} {
		if got, ok := auth.ParseToken(c.s); ok || got.Reveal() != "" {
			t.Errorf("%s: ParseToken(%q) = %q, %v; want the zero Token, false", c.name, c.s, got.Reveal(), ok)
		}
	}

	var zero auth.Token
	if zero.Reveal() != "" || zero.Digest() != (auth.Digest{}) {
		t.Errorf("the zero Token reveals %q with digest %x, want \"\" and the zero Digest", zero.Reveal(), zero.Digest())
	}
}

func TestDigestEqual(t *testing.T) {
	a := auth.Digest(sha256.Sum256([]byte("a")))
	b := auth.Digest(sha256.Sum256([]byte("b")))
	var zero auth.Digest
	for _, c := range []struct {
		name string
		x, y auth.Digest
		want bool
	}{
		{"the same digest", a, a, true},
		{"two digests", a, b, false},
		{"a digest and the zero Digest", a, zero, false},
		{"the zero Digest and a digest", zero, a, false},
		// A Digest never filled, such as a zero Token's, matches nothing.
		{"the zero Digest and itself", zero, zero, false},
	} {
		if got := c.x.Equal(c.y); got != c.want {
			t.Errorf("%s: Equal = %v, want %v", c.name, got, c.want)
		}
	}
}

// TestNewRefusesZeroBytes: bytes that are all zero are what a buffer the
// caller forgot to fill from crypto/rand holds.
func TestNewRefusesZeroBytes(t *testing.T) {
	if tok, err := auth.NewToken([32]byte{}); !errors.Is(err, auth.ErrInvalid) || tok.Reveal() != "" {
		t.Errorf("NewToken(all zero) = %q, %v; want the zero Token and ErrInvalid", tok.Reveal(), err)
	}
	if c, err := auth.NewRecoveryCode([15]byte{}); !errors.Is(err, auth.ErrInvalid) || c.Reveal() != "" {
		t.Errorf("NewRecoveryCode(all zero) = %q, %v; want the zero RecoveryCode and ErrInvalid", c.Reveal(), err)
	}
	if k, err := auth.NewTOTPKey([20]byte{}); !errors.Is(err, auth.ErrInvalid) || k.Raw() != nil {
		t.Errorf("NewTOTPKey(all zero) = %x, %v; want the zero TOTPKey and ErrInvalid", k.Raw(), err)
	}
	// One byte set is enough.
	if _, err := auth.NewToken([32]byte{31: 1}); err != nil {
		t.Errorf("NewToken(one byte set) = %v, want it accepted", err)
	}
	if _, err := auth.NewRecoveryCode([15]byte{14: 1}); err != nil {
		t.Errorf("NewRecoveryCode(one byte set) = %v, want it accepted", err)
	}
	if _, err := auth.NewTOTPKey([20]byte{19: 1}); err != nil {
		t.Errorf("NewTOTPKey(one byte set) = %v, want it accepted", err)
	}
}

// exportedField and unexportedField hold a secret as a field of another
// value does.
type exportedField[T any] struct {
	S T `json:"s"`
}

type unexportedField[T any] struct {
	s T
}

// addresses matches the address fmt prints for a func, as an unexported
// field shows one: its digits could hold a short secret by chance.
var addresses = regexp.MustCompile(`0x[0-9a-f]+`)

func TestSecretsRedacted(t *testing.T) {
	tb := [32]byte([]byte(tokenSeed))
	tok := newToken(t, tb)
	rb := [15]byte([]byte(recoverySeed))
	rc, err := auth.NewRecoveryCode(rb)
	if err != nil {
		t.Fatalf("NewRecoveryCode: %v", err)
	}
	key := rfcKey(t)
	code := parseCode(t, "287082")

	assertRedacted(t, tok, forms(tb[:], tok.Reveal())...)
	assertRedacted(t, rc, forms(rb[:], rc.Reveal(), strings.ReplaceAll(rc.Reveal(), "-", ""))...)
	assertRedacted(t, key, forms([]byte(rfcKeySeed), key.Base32())...)
	assertRedacted(t, code, forms([]byte("287082"), "287082")...)
	assertRedacted(t, katPepper(t), forms([]byte(katPepperSeed))...)
}

// forms returns the ways a secret could show: its spellings, and its
// bytes as they are, in hex, in base64 and base32, and as the numbers fmt
// prints for a byte slice.
func forms(b []byte, spellings ...string) []string {
	return append(spellings, string(b), hex.EncodeToString(b), strings.ToUpper(hex.EncodeToString(b)),
		base64.StdEncoding.EncodeToString(b), base64.RawURLEncoding.EncodeToString(b),
		base32.StdEncoding.EncodeToString(b), strings.Trim(fmt.Sprintf("%d", b), "[]"))
}

// assertRedacted checks that v shows as [redacted] to fmt, slog and
// encoding/json, alone and as another value's field, and that no form of
// its secret, leaks, shows anywhere.
func assertRedacted[T any](t *testing.T, v T, leaks ...string) {
	t.Helper()
	var shown []string
	for _, verb := range []string{"%v", "%s", "%+v", "%#v", "%q", "%x", "%X", "%d", "%10.3s"} {
		if got := fmt.Sprintf(verb, v); got != "[redacted]" {
			t.Errorf("fmt.Sprintf(%q, %T) = %q, want [redacted]", verb, v, got)
		}
		for _, x := range []any{&v, []T{v}, exportedField[T]{S: v}} {
			got := fmt.Sprintf(verb, x)
			if !strings.Contains(got, "[redacted]") {
				t.Errorf("fmt.Sprintf(%q, %T) = %q, want it to show [redacted]", verb, x, got)
			}
			shown = append(shown, got)
		}
	}
	// fmt cannot call Format on an unexported field: it prints the
	// field's own fields, which hold only a func, as its address.
	for _, verb := range []string{"%v", "%s", "%+v", "%#v", "%q"} {
		shown = append(shown, addresses.ReplaceAllString(fmt.Sprintf(verb, unexportedField[T]{s: v}), "0x"))
	}
	shown = append(shown, fmt.Sprint(v), fmt.Errorf("checking %v: %w", v, auth.ErrInvalid).Error())

	// Without the time, which holds digits that could spell a short
	// secret by chance.
	untimed := &slog.HandlerOptions{ReplaceAttr: func(groups []string, a slog.Attr) slog.Attr {
		if len(groups) == 0 && a.Key == slog.TimeKey {
			return slog.Attr{}
		}
		return a
	}}
	var text, js bytes.Buffer
	for _, log := range []*slog.Logger{
		slog.New(slog.NewTextHandler(&text, untimed)), slog.New(slog.NewJSONHandler(&js, untimed)),
	} {
		log.Info("sign-in", "secret", v, "exported", exportedField[T]{S: v})
	}
	if strings.Contains(text.String(), "time=") || strings.Contains(js.String(), `"time"`) {
		t.Errorf("slog wrote the time: %q, %q", text.String(), js.String())
	}
	if !strings.Contains(text.String(), "secret=[redacted]") {
		t.Errorf("slog's text handler shows %T as %q, want secret=[redacted]", v, text.String())
	}
	if want := `"secret":"[redacted]","exported":{"s":"[redacted]"}`; !strings.Contains(js.String(), want) {
		t.Errorf("slog's JSON handler shows %T as %q, want %s", v, js.String(), want)
	}
	shown = append(shown, text.String(), js.String())

	alone, err := json.Marshal(v)
	if err != nil || string(alone) != `"[redacted]"` {
		t.Errorf("json.Marshal(%T) = %s, %v; want \"[redacted]\"", v, alone, err)
	}
	field, err := json.Marshal(exportedField[T]{S: v})
	if err != nil || string(field) != `{"s":"[redacted]"}` {
		t.Errorf("json.Marshal of %T in an exported field = %s, %v; want {\"s\":\"[redacted]\"}", v, field, err)
	}
	shown = append(shown, string(alone), string(field))

	for _, s := range shown {
		for _, leak := range leaks {
			if strings.Contains(s, leak) {
				t.Errorf("%T's secret shows, as %q, in %q", v, leak, s)
			}
		}
	}
}

// FuzzParseToken checks ParseToken against its rule, 43 characters of
// unpadded base64url with the unused bits clear and not all zero, and
// that a token it accepts has the one spelling: its Reveal is the input.
func FuzzParseToken(f *testing.F) {
	b := [32]byte([]byte(tokenSeed))
	s := base64.RawURLEncoding.EncodeToString(b[:])
	for _, seed := range []string{s, s[:42], s + "A", s + "=", "+" + s[1:], strings.Repeat("A", 43), "", s[:21] + "\n" + s[22:]} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, s string) {
		tok, ok := auth.ParseToken(s)
		b, err := base64.RawURLEncoding.Strict().DecodeString(s)
		want := len(s) == 43 && err == nil && len(b) == 32 && [32]byte(b) != [32]byte{}
		if ok != want {
			t.Fatalf("ParseToken(%q) = %v, want %v", s, ok, want)
		}
		if !ok {
			if tok.Reveal() != "" {
				t.Fatalf("ParseToken(%q) refused it but returned %q, want the zero Token", s, tok.Reveal())
			}
			return
		}
		if tok.Reveal() != s {
			t.Fatalf("ParseToken(%q).Reveal() = %q, want the input", s, tok.Reveal())
		}
		if tok.Digest() != auth.Digest(sha256.Sum256(b)) {
			t.Fatalf("ParseToken(%q).Digest() is not SHA-256 of its bytes", s)
		}
	})
}
