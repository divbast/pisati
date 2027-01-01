// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package post_test

import (
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/pisati-platform/pisati/internal/core/post"
)

func FuzzParseSlug(f *testing.F) {
	for _, s := range []string{"about", "Hello, World!", "tags", "TAGS", "!!!", "", "ﷺ", "a\u202Eb"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		sl, err := post.ParseSlug(s)
		if err != nil {
			if sl != (post.Slug{}) {
				t.Fatalf("ParseSlug(%q) refused it with %v, but gave %q", s, err, sl)
			}
			return
		}
		if again, err := post.ParseSlug(sl.String()); err != nil || again != sl {
			t.Fatalf("ParseSlug(%q) = %q, which ParseSlug reads as %q, %v", s, sl, again, err)
		}
		if n := utf8.RuneCountInString(sl.String()); n == 0 || n > post.MaxSlugRunes {
			t.Fatalf("ParseSlug(%q) = %q, %d characters", s, sl, n)
		}
		if slices.Contains(post.ReservedRoutes(), sl.String()) {
			t.Fatalf("ParseSlug(%q) = %q, a reserved route", s, sl)
		}
	})
}

func FuzzParseTitle(f *testing.F) {
	for _, s := range []string{"A title", "  padded  ", "a\nb", "a\u202Eb", "می\u200Cخواهم", "\xff", ""} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		ti, err := post.ParseTitle(s)
		if err != nil {
			if ti != (post.Title{}) {
				t.Fatalf("ParseTitle(%q) refused it with %v, but gave %q", s, err, ti)
			}
			return
		}
		if again, err := post.ParseTitle(ti.String()); err != nil || again != ti {
			t.Fatalf("ParseTitle(%q) = %q, which ParseTitle reads as %q, %v", s, ti, again, err)
		}
		if ti.String() != strings.TrimSpace(ti.String()) || utf8.RuneCountInString(ti.String()) > post.MaxTitleChars {
			t.Fatalf("ParseTitle(%q) = %q", s, ti)
		}
	})
}

func FuzzParseText(f *testing.F) {
	for _, s := range []string{"text", "a\r\nb", "a\rb\n", "\r\r\n", "\xff", ""} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		x, err := post.ParseText(s)
		if err != nil {
			if x != (post.Text{}) {
				t.Fatalf("ParseText(%q) refused it with %v, but gave %q", s, err, x)
			}
			return
		}
		if again, err := post.ParseText(x.String()); err != nil || again != x {
			t.Fatalf("ParseText(%q) = %q, which ParseText reads as %q, %v", s, x, again, err)
		}
		if strings.Contains(x.String(), "\r") || !utf8.ValidString(x.String()) || len(x.String()) > post.MaxTextBytes {
			t.Fatalf("ParseText(%q) = %q", s, x)
		}
		if strings.Count(x.String(), "\n") != strings.Count(s, "\n")+strings.Count(s, "\r")-strings.Count(s, "\r\n") {
			t.Fatalf("ParseText(%q) = %q, with another count of line breaks", s, x)
		}
	})
}

func FuzzParseMenuPlace(f *testing.F) {
	for _, s := range []string{"1", "50", "0", "51", "-1", "+7", "07", "", "x"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		p, err := post.ParseMenuPlace(s)
		if err != nil {
			if p != (post.MenuPlace{}) {
				t.Fatalf("ParseMenuPlace(%q) refused it with %v, but gave %q", s, err, p)
			}
			return
		}
		if again, err := post.ParseMenuPlace(p.String()); err != nil || again != p {
			t.Fatalf("ParseMenuPlace(%q) = %q, which ParseMenuPlace reads as %q, %v", s, p, again, err)
		}
		if n, ok := p.Number(); !ok || n < post.MinMenuPlace || n > post.MaxMenuPlace {
			t.Fatalf("ParseMenuPlace(%q) = %d", s, n)
		}
	})
}

// spelt is a value of a closed set, as its String spells it.
type spelt interface {
	comparable
	String() string
}

// fuzzSpelt checks that parse takes each spelling String gives, as that
// value, and refuses anything else, with the zero value.
func fuzzSpelt[T spelt](f *testing.F, parse func(string) (T, bool), seeds ...string) {
	for _, s := range append(seeds, "", " ", "\xff", "Post", "page ") {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		v, ok := parse(s)
		var zero T
		switch {
		case !ok && v != zero:
			t.Fatalf("parse(%q) refused it, but gave %v", s, v)
		case ok && v.String() != s:
			t.Fatalf("parse(%q) = %v, whose String is %q", s, v, v.String())
		}
	})
}

func FuzzParseKind(f *testing.F) {
	fuzzSpelt(f, post.ParseKind, "post", "page")
}

func FuzzParseRevisionRole(f *testing.F) {
	fuzzSpelt(f, post.ParseRevisionRole, "saved", "scheduled", "public")
}
