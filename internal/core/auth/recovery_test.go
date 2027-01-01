// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package auth_test

import (
	"crypto/sha256"
	"encoding/base32"
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/auth"
)

// displayForm is how Reveal writes a recovery code: 24 characters of RFC
// 4648 base32 in four groups of six.
var displayForm = regexp.MustCompile(`^[A-Z2-7]{6}(-[A-Z2-7]{6}){3}$`)

func TestRecoveryCodesPerSetIsTheApprovedValue(t *testing.T) {
	if auth.RecoveryCodesPerSet != 10 {
		t.Errorf("RecoveryCodesPerSet = %d, want 10", auth.RecoveryCodesPerSet)
	}
}

func TestParseRecoveryCodeForms(t *testing.T) {
	// A code that holds O, I and B, which a user may type as 0, 1 and 8.
	const display = "BOI2A7-HOB3IK-QI4BOZ-X5O6BI"
	want := parseRecoveryCode(t, display)
	if got := want.Reveal(); got != display {
		t.Fatalf("ParseRecoveryCode(%q).Reveal() = %q, want the input", display, got)
	}
	digits := strings.NewReplacer("O", "0", "I", "1", "B", "8")
	for _, c := range []struct{ name, in string }{
		{"the display form", display},
		{"lower case", strings.ToLower(display)},
		{"without hyphens", strings.ReplaceAll(display, "-", "")},
		{"with spaces for hyphens", strings.ReplaceAll(display, "-", " ")},
		{"with spaces around it", "  " + display + " "},
		{"with a space between each character", strings.Join(strings.Split(strings.ReplaceAll(display, "-", ""), ""), " ")},
		{"with 0, 1 and 8 for O, I and B", digits.Replace(display)},
		{"in lower case, with 0, 1 and 8 and no hyphens", strings.ToLower(digits.Replace(strings.ReplaceAll(display, "-", "")))},
		{"with hyphens and spaces mixed", "BOI2A7 - HOB3IK -QI4BOZ- X5O6BI"},
	} {
		got, err := auth.ParseRecoveryCode(c.in)
		if err != nil {
			t.Errorf("%s: ParseRecoveryCode(%q) = %v, want it read as %s", c.name, c.in, err, display)
			continue
		}
		if !got.Digest().Equal(want.Digest()) || got.Reveal() != display {
			t.Errorf("%s: ParseRecoveryCode(%q) = %s, want %s with the same digest", c.name, c.in, got.Reveal(), display)
		}
	}

	for _, c := range []struct{ name, in string }{
		{"empty", ""},
		{"hyphens and spaces alone", "------ -"},
		{"23 characters", display[:len(display)-1]},
		{"25 characters", display + "A"},
		{"a 9, which base32 does not use", "9" + display[1:]},
		{"an =", display[:len(display)-1] + "="},
		{"a tab", "\t" + display},
		{"a newline for a character", display[:3] + "\n" + display[4:]},
		{"a full-width letter", "\uff22" + display[1:]},
		{"an accented letter", "\u00c9" + display[1:]},
		{"15 bytes that are all zero", "AAAAAA-AAAAAA-AAAAAA-AAAAAA"},
	} {
		got, err := auth.ParseRecoveryCode(c.in)
		if !isRecoveryCodeForm(err) || got.Reveal() != "" {
			t.Errorf("%s: ParseRecoveryCode(%q) = %q, %v; want the zero RecoveryCode and ErrRecoveryCodeForm", c.name, c.in,
				got.Reveal(), err)
		}
	}
}

func TestRecoveryCodeRoundTrip(t *testing.T) {
	b := [15]byte([]byte(recoverySeed))
	c, err := auth.NewRecoveryCode(b)
	if err != nil {
		t.Fatalf("NewRecoveryCode: %v", err)
	}
	r := c.Reveal()
	if !displayForm.MatchString(r) {
		t.Fatalf("NewRecoveryCode(…).Reveal() = %q, want %v", r, displayForm)
	}
	if want := auth.Digest(sha256.Sum256(b[:])); c.Digest() != want {
		t.Errorf("NewRecoveryCode(…).Digest() = %x, want SHA-256 of its 15 bytes, %x", c.Digest(), want)
	}
	back := parseRecoveryCode(t, r)
	if back.Digest() != c.Digest() || back.Reveal() != r {
		t.Errorf("ParseRecoveryCode(%q) = %s, not the code it was revealed from", r, back.Reveal())
	}
	if got, want := strings.ReplaceAll(r, "-", ""), base32.StdEncoding.EncodeToString(b[:]); got != want {
		t.Errorf("Reveal() without hyphens = %q, want RFC 4648 base32 of the bytes, %q", got, want)
	}

	var zero auth.RecoveryCode
	if zero.Reveal() != "" || zero.Digest() != (auth.Digest{}) {
		t.Errorf("the zero RecoveryCode reveals %q with digest %x, want \"\" and the zero Digest", zero.Reveal(), zero.Digest())
	}
}

func parseRecoveryCode(t testing.TB, s string) auth.RecoveryCode {
	t.Helper()
	c, err := auth.ParseRecoveryCode(s)
	if err != nil {
		t.Fatalf("ParseRecoveryCode(%q): %v", s, err)
	}
	return c
}

// isRecoveryCodeForm reports whether err is ErrRecoveryCodeForm as it is,
// with its fixed message.
func isRecoveryCodeForm(err error) bool {
	return errors.Is(err, auth.ErrRecoveryCodeForm) && err.Error() == auth.ErrRecoveryCodeForm.Error()
}

// typedCode returns s read as the rule reads a typed recovery code: spaces
// and hyphens dropped, ASCII letters in upper case, and 0, 1 and 8 as O, I
// and B.
func typedCode(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == ' ' || r == '-':
			return -1
		case 'a' <= r && r <= 'z':
			return r - 'a' + 'A'
		case r == '0':
			return 'O'
		case r == '1':
			return 'I'
		case r == '8':
			return 'B'
		}
		return r
	}, s)
}

// FuzzParseRecoveryCode checks ParseRecoveryCode against its rule, that
// its one error is ErrRecoveryCodeForm, and that a code it accepts is
// revealed in the display form, which parses back to the same digest.
func FuzzParseRecoveryCode(f *testing.F) {
	for _, s := range []string{
		"BOI2A7-HOB3IK-QI4BOZ-X5O6BI", "boi2a7hob3ikqi4bozx5o6bi", "801 2A7-H083 1K", "AAAAAA-AAAAAA-AAAAAA-AAAAAA",
		"", "9OI2A7-HOB3IK-QI4BOZ-X5O6BI", "BOI\n2A7-HOB3IK-QI4BOZ-X5O6B",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		c, err := auth.ParseRecoveryCode(s)
		typed := typedCode(s)
		want := len(typed) == 24 && strings.Trim(typed, "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567") == "" &&
			typed != strings.Repeat("A", 24)
		if (err == nil) != want {
			t.Fatalf("ParseRecoveryCode(%q) = %v, want it accepted: %v", s, err, want)
		}
		if err != nil {
			if !isRecoveryCodeForm(err) || c.Reveal() != "" {
				t.Fatalf("ParseRecoveryCode(%q) = %q, %v; want the zero RecoveryCode and ErrRecoveryCodeForm", s, c.Reveal(), err)
			}
			return
		}
		r := c.Reveal()
		if !displayForm.MatchString(r) || strings.ReplaceAll(r, "-", "") != typed {
			t.Fatalf("ParseRecoveryCode(%q).Reveal() = %q, want %q in %v", s, r, typed, displayForm)
		}
		again, err := auth.ParseRecoveryCode(r)
		if err != nil || !again.Digest().Equal(c.Digest()) {
			t.Fatalf("ParseRecoveryCode(%q) = %v, not the digest of %q", r, err, s)
		}
	})
}
