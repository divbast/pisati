// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package blog_test

import (
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/blog"
)

// spelt is a value of a closed set, as its String spells it.
type spelt interface {
	comparable
	String() string
}

// spelling is a closed set's value and how String spells it.
type spelling[T spelt] struct {
	s string
	v T
}

// roundTrip checks that parse reads each spelling in want back as its
// value, and that anything else is none, with the zero value.
func roundTrip[T spelt](t *testing.T, parse func(string) (T, bool), want []spelling[T]) {
	t.Helper()
	for _, w := range want {
		s, v := w.s, w.v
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
	t.Run("Visibility", func(t *testing.T) {
		roundTrip(t, blog.ParseVisibility, []spelling[blog.Visibility]{
			{"public", blog.VisibilityPublic},
			{"unlisted", blog.VisibilityUnlisted},
			{"private", blog.VisibilityPrivate},
			{"password", blog.VisibilityPassword},
		})
		if blog.Visibility(0).String() != "" {
			t.Error("the zero Visibility has a spelling; it is unspecified")
		}
	})
	t.Run("Format", func(t *testing.T) {
		roundTrip(t, blog.ParseFormat, []spelling[blog.Format]{
			{"blog", blog.FormatBlog}, {"novel", blog.FormatNovel}, {"notebook", blog.FormatNotebook},
		})
	})
	t.Run("Width", func(t *testing.T) {
		roundTrip(t, blog.ParseWidth, []spelling[blog.Width]{
			{"medium", blog.WidthMedium}, {"narrow", blog.WidthNarrow}, {"wide", blog.WidthWide},
		})
	})
	t.Run("Scheme", func(t *testing.T) {
		roundTrip(t, blog.ParseScheme, []spelling[blog.Scheme]{
			{"system", blog.SchemeSystem}, {"light", blog.SchemeLight}, {"dark", blog.SchemeDark},
		})
	})
	if blog.GopherOn.String() != "on" || blog.GopherOff.String() != "off" {
		t.Errorf("the Gopher switch is spelt %q and %q, want on and off", blog.GopherOn, blog.GopherOff)
	}
	if blog.GopherSwitch(0) != blog.GopherOn || blog.Format(0) != blog.FormatBlog || blog.Width(0) != blog.WidthMedium || blog.Scheme(0) != blog.SchemeSystem {
		t.Error("a closed set's zero value is not its default")
	}
	if blog.Visibility(9).String() != "" || blog.Format(9).String() != "" ||
		blog.Width(9).String() != "" || blog.Scheme(9).String() != "" || blog.GopherSwitch(9).String() != "" {
		t.Error("a value past a closed set's last constant has a spelling")
	}
}

func TestNeedsPassword(t *testing.T) {
	for v, want := range map[blog.Visibility]bool{
		0: false, blog.VisibilityPublic: false, blog.VisibilityUnlisted: false,
		blog.VisibilityPrivate: false, blog.VisibilityPassword: true, blog.Visibility(9): false,
	} {
		if got := v.NeedsPassword(); got != want {
			t.Errorf("%q.NeedsPassword() = %t, want %t", v, got, want)
		}
	}
}

// TestParseFeedContent: the two spellings read back, the zero value is the
// whole post, and a new blog's feed holds whole posts.
func TestParseFeedContent(t *testing.T) {
	roundTrip(t, blog.ParseFeedContent, []spelling[blog.FeedContent]{
		{"full", blog.FeedFull}, {"excerpt", blog.FeedExcerpt},
	})
	if blog.FeedContent(0) != blog.FeedFull || blog.FeedContent(9).String() != "" {
		t.Error("the zero FeedContent is not FeedFull, or a value past the last has a spelling")
	}
	name, err := blog.ParseName("writer")
	if err != nil {
		t.Fatalf("ParseName: %v", err)
	}
	if got := blog.DefaultSettings(name, blog.VisibilityPublic).Feed; got != blog.FeedFull {
		t.Errorf("a new blog's feed is %v, want full", got)
	}
}

// TestOnePerAccount: one an account is the default, and what single mode
// allows.
func TestOnePerAccount(t *testing.T) {
	if got := blog.OnePerAccount(); got != (blog.PerAccount{}) || got.Count() != 1 || got.String() != "1" {
		t.Errorf("OnePerAccount = %v, want 1, the zero PerAccount", got)
	}
}
