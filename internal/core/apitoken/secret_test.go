// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package apitoken_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/apitoken"
	"github.com/pisati-platform/pisati/internal/core/auth"
)

// secretSeed is the bytes the tests make a secret from: text, so that a
// leak of them is easy to see. No test holds a secret's spelling.
const secretSeed = "pisati-api-token-test-bytes-32!!"

func newSecret(t testing.TB) apitoken.Secret {
	t.Helper()
	s, err := apitoken.NewSecret([32]byte([]byte(secretSeed)))
	if err != nil {
		t.Fatalf("NewSecret: %v", err)
	}
	return s
}

// TestSecretRoundTrip: a secret is spelt as the prefix and 43 characters
// of base64url, reads back from that spelling to the same secret, and is
// stored as the SHA-256 of its bytes; all zero bytes are refused.
func TestSecretRoundTrip(t *testing.T) {
	s := newSecret(t)
	text := s.Reveal()
	if !strings.HasPrefix(text, apitoken.Prefix) || len(text) != len(apitoken.Prefix)+43 {
		t.Fatalf("Reveal() is %d characters, want the prefix and 43", len(text))
	}
	if want := base64.RawURLEncoding.EncodeToString([]byte(secretSeed)); text[len(apitoken.Prefix):] != want {
		t.Error("Reveal() after the prefix is not the bytes in unpadded base64url")
	}
	back, ok := apitoken.ParseSecret(text)
	if !ok || back.Reveal() != text {
		t.Fatalf("ParseSecret(Reveal()) = %t, or gives another spelling", ok)
	}
	if want := auth.Digest(sha256.Sum256([]byte(secretSeed))); !back.Digest().Equal(want) || !s.Digest().Equal(want) {
		t.Error("Digest() is not the SHA-256 of the secret's bytes")
	}
	if _, err := apitoken.NewSecret([32]byte{}); err == nil {
		t.Error("NewSecret(zero bytes) = nil error, want one")
	}
	var zero apitoken.Secret
	if zero.Reveal() != "" {
		t.Error("the zero Secret reveals text, want none")
	}
}

// TestParseSecretRefuses: only the prefix and one token's 43 characters,
// exactly, are a secret.
func TestParseSecretRefuses(t *testing.T) {
	text := newSecret(t).Reveal()
	chars := text[len(apitoken.Prefix):]
	for name, in := range map[string]string{
		"no prefix":              chars,
		"another prefix":         "pisato_" + chars,
		"the prefix in capitals": strings.ToUpper(apitoken.Prefix) + chars,
		"42 characters":          apitoken.Prefix + chars[:42],
		"44 characters":          text + "A",
		"padding":                text + "=",
		"a space after it":       text + " ",
		"a space before it":      " " + text,
		"the prefix alone":       apitoken.Prefix,
		"nothing":                "",
	} {
		if got, ok := apitoken.ParseSecret(in); ok || got.Reveal() != "" {
			t.Errorf("ParseSecret(%s) = true, or a secret; want false and none", name)
		}
	}
}

// exportedField and unexportedField hold a secret as a field of another
// value does.
type exportedField struct {
	S apitoken.Secret `json:"s"`
}

type unexportedField struct {
	s apitoken.Secret
}

// addresses matches the address fmt prints for a func, as an unexported
// field shows one: its digits could hold a part of the secret by chance.
var addresses = regexp.MustCompile(`0x[0-9a-f]+`)

// TestSecretNeverPrints: fmt, with every verb, slog and encoding/json
// show a Secret as [redacted], alone and as another value's field, and
// never its spelling, its bytes or its digest in any form.
func TestSecretNeverPrints(t *testing.T) {
	s := newSecret(t)
	d := s.Digest()
	var leaks []string
	for _, b := range [][]byte{[]byte(secretSeed), d[:]} {
		leaks = append(leaks, string(b), hex.EncodeToString(b), strings.ToUpper(hex.EncodeToString(b)),
			base64.StdEncoding.EncodeToString(b), base64.RawURLEncoding.EncodeToString(b),
			strings.Trim(fmt.Sprintf("%d", b), "[]"))
	}
	leaks = append(leaks, s.Reveal())

	var shown []string
	for _, verb := range []string{"%v", "%s", "%+v", "%#v", "%q", "%x", "%X", "%d", "%10.3s"} {
		if got := fmt.Sprintf(verb, s); got != "[redacted]" {
			t.Errorf("fmt.Sprintf(%q, secret) = %q, want [redacted]", verb, got)
		}
		for _, x := range []any{&s, []apitoken.Secret{s}, exportedField{S: s}} {
			got := fmt.Sprintf(verb, x)
			if !strings.Contains(got, "[redacted]") {
				t.Errorf("fmt.Sprintf(%q, %T) = %q, want it to show [redacted]", verb, x, got)
			}
			shown = append(shown, got)
		}
		shown = append(shown, addresses.ReplaceAllString(fmt.Sprintf(verb, unexportedField{s: s}), "0x"))
	}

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
		log.Info("token", "secret", s, "exported", exportedField{S: s})
	}
	if !strings.Contains(text.String(), "secret=[redacted]") {
		t.Errorf("slog's text handler shows the secret as %q, want secret=[redacted]", text.String())
	}
	if want := `"secret":"[redacted]","exported":{"s":"[redacted]"}`; !strings.Contains(js.String(), want) {
		t.Errorf("slog's JSON handler shows the secret as %q, want %s", js.String(), want)
	}
	shown = append(shown, text.String(), js.String())

	field, err := json.Marshal(exportedField{S: s})
	if err != nil || string(field) != `{"s":"[redacted]"}` {
		t.Errorf("json.Marshal of a field = %s, %v; want {\"s\":\"[redacted]\"}", field, err)
	}
	shown = append(shown, string(field))

	for _, got := range shown {
		for _, leak := range leaks {
			if strings.Contains(got, leak) {
				t.Errorf("the secret shows, in a form of its own, in %q", got)
			}
		}
	}
}

// FuzzParseSecret: ParseSecret never panics, and what it takes reveals
// as the very text it read.
func FuzzParseSecret(f *testing.F) {
	text := newSecret(f).Reveal()
	for _, s := range []string{text, text[len(apitoken.Prefix):], text + "=", apitoken.Prefix, ""} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got, ok := apitoken.ParseSecret(s)
		if ok && got.Reveal() != s {
			t.Fatalf("ParseSecret took %q but reveals %q", s, got.Reveal())
		}
		if !ok && got.Reveal() != "" {
			t.Fatalf("ParseSecret refused %q but gave a secret", s)
		}
	})
}
