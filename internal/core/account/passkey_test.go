// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package account_test

import (
	"errors"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/pisati-platform/pisati/internal/core/account"
)

// TestPasskeyNumbers pins the approved numbers: at most 20 passkeys an
// account, each named in 1 to 64 characters, "Passkey" by default.
func TestPasskeyNumbers(t *testing.T) {
	if account.PasskeysPerAccount != 20 || account.MaxPasskeyNameChars != 64 {
		t.Errorf("PasskeysPerAccount = %d, MaxPasskeyNameChars = %d; want 20 and 64", account.PasskeysPerAccount,
			account.MaxPasskeyNameChars)
	}
	if got := account.DefaultPasskeyName().String(); got != "Passkey" {
		t.Errorf("DefaultPasskeyName = %q, want Passkey", got)
	}
}

func TestParsePasskeyName(t *testing.T) {
	for _, c := range []struct {
		name, in string
		err      error
	}{
		{name: "one character", in: "a"},
		{name: "a phone", in: "Anna's phone"},
		{name: "64 letters", in: strings.Repeat("a", 64)},
		{name: "64 characters of two bytes each", in: strings.Repeat("é", 64)},
		{name: "64 characters of four bytes each", in: strings.Repeat("\U0001F511", 64)},
		{name: "space inside", in: "work  laptop"},
		{name: "nothing", in: "", err: account.ErrPasskeyNameEmpty},
		{name: "white space alone", in: " \t 　", err: account.ErrPasskeyNameEmpty},
		{name: "65 letters", in: strings.Repeat("a", 65), err: account.ErrPasskeyNameLong},
		{name: "65 characters of two bytes each", in: strings.Repeat("é", 65), err: account.ErrPasskeyNameLong},
		{name: "not UTF-8", in: "caf\xe9", err: account.ErrPasskeyNameForm},
		{name: "a line break", in: "two\nlines", err: account.ErrPasskeyNameForm},
		{name: "a tab", in: "a\tb", err: account.ErrPasskeyNameForm},
		{name: "a NUL", in: "a\x00b", err: account.ErrPasskeyNameForm},
		{name: "an escape", in: "a\x1b[31mred", err: account.ErrPasskeyNameForm},
		{name: "a C1 control", in: "a\u0085b", err: account.ErrPasskeyNameForm},
	} {
		got, err := account.ParsePasskeyName(c.in)
		if c.err != nil {
			if !errors.Is(err, c.err) || got != (account.PasskeyName{}) {
				t.Errorf("%s: ParsePasskeyName = %q, %v; want no name and %v", c.name, got, err, c.err)
			}
			continue
		}
		if err != nil || got.String() != c.in {
			t.Errorf("%s: ParsePasskeyName = %q, %v; want the name as given", c.name, got, err)
		}
	}
	if (account.PasskeyName{}).String() != "" {
		t.Error("the zero PasskeyName is not empty")
	}
}

// FuzzParsePasskeyName: a name taken is valid UTF-8, of 1 to 64
// characters, not all white space, with no control character at all,
// and kept as it was given, so that it parses to itself; a name refused
// is refused for a reason it has, with one of the three errors.
func FuzzParsePasskeyName(f *testing.F) {
	for _, s := range []string{"a", "", " ", "caf\xe9", "a\x00", "a\nb", strings.Repeat("a", 65), strings.Repeat("é", 64)} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		n, err := account.ParsePasskeyName(s)
		chars := utf8.RuneCountInString(s)
		blank := strings.TrimSpace(s) == ""
		control := strings.ContainsFunc(s, unicode.IsControl)
		switch {
		case err == nil:
			if !utf8.ValidString(s) || chars < 1 || chars > account.MaxPasskeyNameChars || blank || control {
				t.Fatalf("ParsePasskeyName(%q) took a name that breaks a rule", s)
			}
			if n.String() != s {
				t.Fatalf("ParsePasskeyName(%q) = %q; want the name as given", s, n)
			}
			if again, err := account.ParsePasskeyName(n.String()); err != nil || again != n {
				t.Fatalf("ParsePasskeyName(%q) = %q, %v; want it to parse to itself", n, again, err)
			}
		case n != (account.PasskeyName{}):
			t.Fatalf("ParsePasskeyName(%q) refused it with %v, but gave the name %q", s, err, n)
		case errors.Is(err, account.ErrPasskeyNameForm):
			if utf8.ValidString(s) && !control {
				t.Fatalf("ParsePasskeyName(%q) refused it as not plain text, but it is", s)
			}
		case errors.Is(err, account.ErrPasskeyNameEmpty):
			if !utf8.ValidString(s) || !blank {
				t.Fatalf("ParsePasskeyName(%q) refused it as empty, but it is not", s)
			}
		case errors.Is(err, account.ErrPasskeyNameLong):
			if !utf8.ValidString(s) || chars <= account.MaxPasskeyNameChars {
				t.Fatalf("ParsePasskeyName(%q) refused it as too long, but it has %d characters", s, chars)
			}
		default:
			t.Fatalf("ParsePasskeyName(%q) refused it with %v, which is none of its errors", s, err)
		}
	})
}
