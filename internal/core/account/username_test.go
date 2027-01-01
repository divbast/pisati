// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package account_test

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/pisati-platform/pisati/internal/core/account"
)

// approvedReserved is the list of reserved usernames exactly as it was
// approved, in its own order, which is not quite Go's string order.
const approvedReserved = `about account accounts activitypub actor admin administrator admins all anonymous api app assets atom auth authorize blog blogs callback confirm contact css dashboard delete docs draft drafts edit enrol enroll everyone export favicon feed feeds followers following fonts ftp guest healthz help here home hostmaster img inbox index indieauth info instance invite invites js link links localhost login logout mail mailer-daemon me media metrics micropub mod moderator mods new nobody nodeinfo noc noreply no-reply null oauth official oidc operator outbox owner page pages pisati post postmaster posts privacy read reader recover register root rss search security server session sessions settings setup share sign-in sign-out sign-up signin signout signup site sitemap staff static status superuser support sysadmin system tag tags team terms timeline token tokens trusted undefined upload uploads user users waiting webfinger webmaster well-known www`

// wellFormed is a username's form, written out again here rather than
// taken from the package, so that the two must agree.
var wellFormed = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

func TestParseUsername(t *testing.T) {
	for _, c := range []struct {
		in   string
		want string
		err  error
	}{
		{in: "alice", want: "alice"},
		{in: "Alice", want: "alice"},
		{in: "ALICE-B0B", want: "alice-b0b"},
		{in: "AZ-az", want: "az-az"},
		{in: "a1", want: "a1"},
		{in: "42", want: "42"},
		{in: "a-b-c", want: "a-b-c"},
		{in: strings.Repeat("a", 30), want: strings.Repeat("a", 30)},
		{in: "", err: account.ErrUsernameLength},
		{in: "a", err: account.ErrUsernameLength},
		{in: "A", err: account.ErrUsernameLength},
		{in: strings.Repeat("a", 31), err: account.ErrUsernameLength},
		{in: strings.Repeat("a_", 16), err: account.ErrUsernameLength},
		{in: "-ab", err: account.ErrUsernameForm},
		{in: "ab-", err: account.ErrUsernameForm},
		{in: "a--b", err: account.ErrUsernameForm},
		{in: "--", err: account.ErrUsernameForm},
		{in: "a_b", err: account.ErrUsernameForm},
		{in: "a b", err: account.ErrUsernameForm},
		{in: "a.b", err: account.ErrUsernameForm},
		{in: " alice", err: account.ErrUsernameForm},
		{in: "alice\n", err: account.ErrUsernameForm},
		{in: "a\u0142ice", err: account.ErrUsernameForm},                 // a Polish l with a stroke
		{in: "\u0430lice", err: account.ErrUsernameForm},                 // a Cyrillic a
		{in: "\u212Aate", err: account.ErrUsernameForm},                  // the Kelvin sign, which Unicode lowers to k
		{in: "\u0130nes", err: account.ErrUsernameForm},                  // a dotted capital I, which Unicode lowers to i and a dot
		{in: "\uFF41\uFF42", err: account.ErrUsernameForm},               // a full-width a and b
		{in: "\xff\xfe", err: account.ErrUsernameForm},                   // not UTF-8
		{in: strings.Repeat("\u00E9", 16), err: account.ErrUsernameForm}, // 16 characters, 32 bytes
		{in: "admin", err: account.ErrUsernameReserved},
		{in: "Root", err: account.ErrUsernameReserved},
		{in: "ADMIN", err: account.ErrUsernameReserved},
		{in: "setup", err: account.ErrUsernameReserved},
		{in: "share", err: account.ErrUsernameReserved},
		{in: "sign-in", err: account.ErrUsernameReserved},
		{in: "well-known", err: account.ErrUsernameReserved},
		{in: "no-reply", err: account.ErrUsernameReserved},
		{in: "noc", err: account.ErrUsernameReserved},
	} {
		got, err := account.ParseUsername(c.in)
		if c.err != nil {
			if !errors.Is(err, c.err) || got != (account.Username{}) {
				t.Errorf("ParseUsername(%q) = %q, %v; want no username and %v", c.in, got, err, c.err)
			}
			continue
		}
		if err != nil || got.String() != c.want {
			t.Errorf("ParseUsername(%q) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
	var none account.Username
	if got := none.String(); got != "" {
		t.Errorf("the zero Username's String() = %q, want \"\": it is no username", got)
	}
}

// TestParseUsernameErrorsNeverRepeatTheInput holds each refusal to its
// fixed message.
func TestParseUsernameErrorsNeverRepeatTheInput(t *testing.T) {
	for _, in := range []string{"x", "zz_top_secret", "administrator"} {
		_, err := account.ParseUsername(in)
		if err == nil || strings.Contains(err.Error(), in) {
			t.Errorf("ParseUsername(%q) = %v; want an error that does not repeat the input", in, err)
		}
	}
}

func TestReservedNamesAreWellFormed(t *testing.T) {
	approved := strings.Fields(approvedReserved)
	got := account.ReservedNames()
	// BinarySearch finds nothing reliably in a list out of order, and a
	// name listed twice would show the list was edited carelessly.
	for i := 1; i < len(got); i++ {
		if got[i-1] >= got[i] {
			t.Errorf("the reserved names are not in strictly increasing order: %q, then %q", got[i-1], got[i])
		}
	}
	want := slices.Clone(approved)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("the reserved names are not the approved list:\n got %q\nwant %q", got, want)
	}
	for _, name := range approved {
		if !wellFormed.MatchString(name) {
			t.Errorf("the reserved name %q is not of a username's form, so it reserves nothing", name)
		}
		if n := utf8.RuneCountInString(name); n < account.MinUsernameChars || n > account.MaxUsernameChars {
			t.Errorf("the reserved name %q has %d characters, so it reserves nothing", name, n)
		}
		// Length and form are checked before the list, so a name refused
		// as reserved has passed both.
		if _, err := account.ParseUsername(name); !errors.Is(err, account.ErrUsernameReserved) {
			t.Errorf("ParseUsername(%q) = %v; want ErrUsernameReserved", name, err)
		}
		if _, err := account.ParseUsername(strings.ToUpper(name)); !errors.Is(err, account.ErrUsernameReserved) {
			t.Errorf("ParseUsername(%q) = %v; want ErrUsernameReserved", strings.ToUpper(name), err)
		}
	}
	// Names beside reserved ones are free.
	for _, name := range []string{"abou", "abouts", "admin-1", "no-replies", "nod", "signin2", "wwww", "zz"} {
		if _, err := account.ParseUsername(name); err != nil {
			t.Errorf("ParseUsername(%q) = %v; want a username", name, err)
		}
	}
}

func TestUsernameBounds(t *testing.T) {
	if account.MinUsernameChars != 2 || account.MaxUsernameChars != 30 {
		t.Errorf("a username has %d to %d characters; the design says 2 to 30",
			account.MinUsernameChars, account.MaxUsernameChars)
	}
}

// FuzzParseUsername checks that a name ParseUsername accepts obeys every
// rule and parses again to itself, and that each refusal is the one its
// rule gives.
func FuzzParseUsername(f *testing.F) {
	for _, s := range []string{"alice", "Alice", "a", "a-b", "-ab", "a--b", "admin", "ROOT", "\u212Aate", "\xff", strings.Repeat("z", 31)} {
		f.Add(s)
	}
	reserved := account.ReservedNames()
	f.Fuzz(func(t *testing.T, s string) {
		u, err := account.ParseUsername(s)
		n := utf8.RuneCountInString(s)
		lowered := lowerASCII(s)
		switch {
		case err == nil:
			name := u.String()
			if !wellFormed.MatchString(name) || len(name) < 2 || len(name) > 30 || slices.Contains(reserved, name) {
				t.Fatalf("ParseUsername(%q) = %q, which breaks a rule", s, name)
			}
			if name != lowered {
				t.Fatalf("ParseUsername(%q) = %q; want %q, with only A to Z lowered", s, name, lowered)
			}
			if again, err := account.ParseUsername(name); err != nil || again != u {
				t.Fatalf("ParseUsername(%q) = %q, %v; want it to parse to itself", name, again, err)
			}
			return
		case u != (account.Username{}):
			t.Fatalf("ParseUsername(%q) = %q, %v; want no username with the error", s, u, err)
		case errors.Is(err, account.ErrUsernameLength):
			if n >= 2 && n <= 30 {
				t.Fatalf("ParseUsername(%q), of %d characters: ErrUsernameLength", s, n)
			}
		case errors.Is(err, account.ErrUsernameForm):
			if n < 2 || n > 30 || wellFormed.MatchString(lowered) {
				t.Fatalf("ParseUsername(%q): ErrUsernameForm", s)
			}
		case errors.Is(err, account.ErrUsernameReserved):
			if !slices.Contains(reserved, lowered) {
				t.Fatalf("ParseUsername(%q): ErrUsernameReserved for a name not on the list", s)
			}
		default:
			t.Fatalf("ParseUsername(%q) = %v, which is none of its errors", s, err)
		}
	})
}

// lowerASCII lowers the letters A to Z alone, as a username is read.
func lowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return string(b)
}
