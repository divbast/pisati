// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render_test

import (
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/render"
)

func TestTrustOf(t *testing.T) {
	for _, c := range []struct {
		role account.Role
		want render.Trust
	}{
		{role: account.RoleOwner, want: render.TrustRich},
		{role: account.RoleAdmin, want: render.TrustRich},
		{role: account.RoleTrusted, want: render.TrustRich},
		{role: account.RoleUser, want: render.TrustSafe},
		{role: 0, want: render.TrustSafe},
		{role: account.Role(99), want: render.TrustSafe},
	} {
		if got := render.TrustOf(c.role); got != c.want {
			t.Errorf("TrustOf(%d) = %v, want %v", c.role, got, c.want)
		}
	}
	var zero render.Trust
	if zero != render.TrustSafe {
		t.Errorf("the zero Trust is %v, want the safe set", zero)
	}
}

// spelt is a value of a closed set, as its String spells it.
type spelt interface {
	comparable
	String() string
}

// roundTrip checks that parse reads each of want's spellings back as
// that value, that the spellings are exactly those given, and that
// anything else is none, with the zero value.
func roundTrip[T spelt](t *testing.T, parse func(string) (T, bool), want map[T]string) {
	t.Helper()
	for v, s := range want {
		if v.String() != s {
			t.Errorf("%v.String() = %q, want %q", v, v.String(), s)
		}
		if got, ok := parse(s); !ok || got != v {
			t.Errorf("parse(%q) = %v, %t; want %v", s, got, ok, v)
		}
		for _, other := range []string{strings.ToUpper(s), s + " ", " " + s} {
			if got, ok := parse(other); ok || got != *new(T) {
				t.Errorf("parse(%q) = %v, %t; want none", other, got, ok)
			}
		}
	}
	for _, s := range []string{"", "\xff", "none"} {
		if got, ok := parse(s); ok || got != *new(T) {
			t.Errorf("parse(%q) = %v, %t; want none", s, got, ok)
		}
	}
}

func TestClosedSetsRoundTrip(t *testing.T) {
	t.Run("Trust", func(t *testing.T) {
		roundTrip(t, render.ParseTrust, map[render.Trust]string{render.TrustSafe: "safe", render.TrustRich: "rich"})
	})
	t.Run("Font", func(t *testing.T) {
		roundTrip(t, render.ParseFont, map[render.Font]string{
			render.FontSerif: "serif", render.FontSans: "sans", render.FontMono: "mono",
			render.FontWrap: "wrap", render.FontCode: "code",
		})
	})
	t.Run("Dir", func(t *testing.T) {
		roundTrip(t, render.ParseDir, map[render.Dir]string{
			render.DirAuto: "auto", render.DirLTR: "ltr", render.DirRTL: "rtl",
		})
	})
	t.Run("MathsSwitch", func(t *testing.T) {
		roundTrip(t, render.ParseMathsSwitch, map[render.MathsSwitch]string{render.MathsOff: "off", render.MathsOn: "on"})
	})
	// Zero is each set's default.
	if render.Trust(0) != render.TrustSafe || render.Font(0) != render.FontSerif ||
		render.Dir(0) != render.DirAuto || render.MathsSwitch(0) != render.MathsOff {
		t.Error("a closed set's zero value is not its default")
	}
	// A value past the last constant is spelt "".
	if render.Trust(9).String() != "" || render.Font(9).String() != "" ||
		render.Dir(9).String() != "" || render.MathsSwitch(9).String() != "" {
		t.Error("a value past a closed set's last constant has a spelling")
	}
}

func TestParseLang(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{in: "en", want: "en"},
		{in: "fa", want: "fa"},
		{in: "pt-BR", want: "pt-BR"},
		{in: "zh-Hant-TW", want: "zh-Hant-TW"},
		{in: "EN", want: "en"},
		{in: "Pt-BR", want: "pt-BR"},
		{in: "ast", want: "ast"},
		{in: "abc-12345678-12345678-12345678-1234", want: "abc-12345678-12345678-12345678-1234"}, // 35 bytes
	} {
		got, err := render.ParseLang(c.in)
		if err != nil || got.String() != c.want {
			t.Errorf("ParseLang(%q) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
	for _, in := range []string{
		"", "e", "english", "en_US", "en-", "-en", "en--US", " en", "en ", "en-123456789",
		"en-a-b-c-d-e",                         // five subtags after the first
		"abc-12345678-12345678-12345678-12345", // 36 bytes
		"\u0435n",                              // a Cyrillic e
		"\xff\xfe",
	} {
		got, err := render.ParseLang(in)
		if !errors.Is(err, render.ErrLangForm) || got != (render.Lang{}) {
			t.Errorf("ParseLang(%q) = %q, %v; want no language and ErrLangForm", in, got, err)
		}
	}
	if render.MaxLangBytes != 35 {
		t.Errorf("MaxLangBytes = %d, want 35 (RFC 5646)", render.MaxLangBytes)
	}
}

func TestDefaultLang(t *testing.T) {
	var zero render.Lang
	en, err := render.ParseLang("en")
	if err != nil {
		t.Fatal(err)
	}
	if render.DefaultLang().String() != "en" || zero.String() != "en" {
		t.Errorf("DefaultLang() = %q and the zero Lang = %q; want en for both", render.DefaultLang(), zero)
	}
	// One language, one value: en parsed, the default and the zero Lang
	// are all ==.
	if en != render.DefaultLang() || zero != render.DefaultLang() {
		t.Error("en, DefaultLang() and the zero Lang are not one value")
	}
}

// langForm is a language tag's form, written out again here rather than
// taken from the package, so that the two must agree.
var langForm = regexp.MustCompile(`^[a-z]{2,3}(-[A-Za-z0-9]{1,8}){0,4}$`)

// FuzzParseLang checks that a tag ParseLang accepts is of the form, 35
// bytes at most, differs from its input only in the first subtag's case,
// and parses again to itself.
func FuzzParseLang(f *testing.F) {
	for _, s := range []string{"en", "EN", "pt-BR", "zh-Hant-TW", "e", "en_US", "en-", strings.Repeat("a-", 20)} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		l, err := render.ParseLang(s)
		if err != nil {
			if !errors.Is(err, render.ErrLangForm) || l != (render.Lang{}) {
				t.Fatalf("ParseLang(%q) = %q, %v; want no language and ErrLangForm", s, l, err)
			}
			return
		}
		got := l.String()
		if !langForm.MatchString(got) || len(got) > 35 || !strings.EqualFold(got, s) || len(got) != len(s) {
			t.Fatalf("ParseLang(%q) = %q, which breaks a rule", s, got)
		}
		if again, err := render.ParseLang(got); err != nil || again != l {
			t.Fatalf("ParseLang(%q) = %q, %v; want it to parse to itself", got, again, err)
		}
	})
}
