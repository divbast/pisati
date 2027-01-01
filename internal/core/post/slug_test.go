// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package post_test

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
)

// mustSlug returns s as a Slug, or fails t.
func mustSlug(t *testing.T, s string) post.Slug {
	t.Helper()
	sl, err := post.ParseSlug(s)
	if err != nil {
		t.Fatalf("ParseSlug(%q): %v", s, err)
	}
	return sl
}

// mustTitle returns s as a Title, or fails t.
func mustTitle(t *testing.T, s string) post.Title {
	t.Helper()
	ti, err := post.ParseTitle(s)
	if err != nil {
		t.Fatalf("ParseTitle(%q): %v", s, err)
	}
	return ti
}

func TestParseSlug(t *testing.T) {
	for _, tc := range []struct {
		in, want string
		err      error
	}{
		{in: "tag", err: post.ErrSlugReserved},
		{in: "TAGS", err: post.ErrSlugReserved},
		{in: "feed", err: post.ErrSlugReserved},
		{in: "page", err: post.ErrSlugReserved},
		{in: " Share! ", err: post.ErrSlugReserved},
		{in: "about", want: "about"},
		{in: "Hello World", want: "hello-world"},
		{in: "tags-2", want: "tags-2"},
		{in: "!!!", err: post.ErrSlugEmpty},
		{in: "", err: post.ErrSlugEmpty},
		{in: strings.Repeat("abc ", 30), want: strings.TrimSuffix(strings.Repeat("abc-", 20), "-")},
	} {
		sl, err := post.ParseSlug(tc.in)
		if !errors.Is(err, tc.err) || sl.String() != tc.want {
			t.Errorf("ParseSlug(%q) = %q, %v; want %q, %v", tc.in, sl, err, tc.want, tc.err)
		}
	}
}

func TestReservedListsMatchThePlan(t *testing.T) {
	for _, tc := range []struct {
		name string
		list func() []string
		want string
	}{
		{"ReservedRoutes", post.ReservedRoutes, "archive archives atom css draft drafts edit feed feeds page pages " +
			"preview rss search share sitemap static subscribe tag tags unlock unsubscribe"},
		{"RootRoutes", post.RootRoutes, "account actor admin api auth blogs enrol inbox invite link login logout " +
			"media nodeinfo oauth oidc outbox posts read setup share signup static uploads users"},
	} {
		got := tc.list()
		if strings.Join(got, " ") != tc.want {
			t.Fatalf("%s() = %q, want %q", tc.name, got, tc.want)
		}
		if !slices.IsSorted(got) {
			t.Fatalf("%s() = %q, not sorted", tc.name, got)
		}
		for _, r := range got {
			if render.Slugify(r, render.MaxSlugRunes) != r {
				t.Errorf("%s: %q is not a slug", tc.name, r)
			}
		}
		first := got[0]
		got[0] = "changed"
		if tc.list()[0] != first {
			t.Fatalf("%s returns its own list, not a copy", tc.name)
		}
	}
}

func TestSlugRefusesRootRoutes(t *testing.T) {
	for _, s := range []string{"login", "read", "api", "unlock", "Inbox", "users"} {
		if sl, err := post.ParseSlug(s); !errors.Is(err, post.ErrSlugReserved) {
			t.Errorf("ParseSlug(%q) = %q, %v; want %v", s, sl, err, post.ErrSlugReserved)
		}
	}
	for _, s := range []string{"about", "contact", "privacy", "help"} {
		if sl, err := post.ParseSlug(s); err != nil || sl.String() != s {
			t.Errorf("ParseSlug(%q) = %q, %v; want it kept", s, sl, err)
		}
	}
}

func TestUniqueSlugSkipsRootRoutes(t *testing.T) {
	base, ok := post.SlugFrom(mustTitle(t, "Read"), "")
	if !ok {
		t.Fatal("SlugFrom gave no slug for Read")
	}
	got, err := post.UniqueSlug(base, func(post.Slug) (bool, error) { return false, nil })
	if err != nil || got.String() != "read-2" {
		t.Fatalf("UniqueSlug(read) = %q, %v; want read-2", got, err)
	}
}

func TestSlugFrom(t *testing.T) {
	ten := "One two three four five six seven eight nine ten"
	for _, tc := range []struct {
		name, title, summary, want string
		ok                         bool
	}{
		{"the title", "A Title", ten, "a-title", true},
		{"no title", "", ten, "one-two-three-four-five-six-seven-eight", true},
		{"a title with no letters", "🎉", "Hello there", "hello-there", true},
		{"a reserved title", "Tags", "", "tags", true},
		{"nothing", "", "", "", false},
		{"no letters anywhere", "!!", "?? …", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sl, ok := post.SlugFrom(mustTitle(t, tc.title), tc.summary)
			if ok != tc.ok || sl.String() != tc.want {
				t.Fatalf("SlugFrom(%q, %q) = %q, %t; want %q, %t", tc.title, tc.summary, sl, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestFallbackSlug(t *testing.T) {
	id, err := account.NewPublicID([16]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16})
	if err != nil {
		t.Fatal(err)
	}
	got := post.FallbackSlug(id)
	if want := id.String()[:8]; got.String() != want {
		t.Fatalf("FallbackSlug(%s) = %q, want %q", id, got, want)
	}
	if again := mustSlug(t, got.String()); again != got {
		t.Fatalf("FallbackSlug(%s) = %q, which ParseSlug reads as %q", id, got, again)
	}
	if got := post.FallbackSlug(account.PublicID{}); got != (post.Slug{}) {
		t.Fatalf("FallbackSlug of no ID = %q, want none", got)
	}
}

// takenSet answers whether a slug is taken from a set, and counts the
// questions.
type takenSet struct {
	slugs map[string]bool
	asked []string
}

func (s *takenSet) taken(sl post.Slug) (bool, error) {
	s.asked = append(s.asked, sl.String())
	return s.slugs[sl.String()], nil
}

func TestUniqueSlug(t *testing.T) {
	words := strings.TrimSuffix(strings.Repeat("abcd-", 16), "-") // 79 characters
	long := strings.Repeat("x", post.MaxSlugRunes)
	for _, tc := range []struct {
		name, base string
		taken      []string
		want       string
	}{
		{"free", "a-title", nil, "a-title"},
		{"taken", "a-title", []string{"a-title"}, "a-title-2"},
		{"the next taken too", "a-title", []string{"a-title", "a-title-2"}, "a-title-3"},
		{"words at the limit", words, []string{words}, strings.TrimSuffix(strings.Repeat("abcd-", 15), "-") + "-2"},
		{"one word at the limit", long, []string{long}, long[:post.MaxSlugRunes-2] + "-2"},
		{"a reserved route", "tags", nil, "tags-2"},
		{"a reserved route taken", "tags", []string{"tags-2"}, "tags-3"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			set := &takenSet{slugs: map[string]bool{}}
			for _, s := range tc.taken {
				set.slugs[s] = true
			}
			base, ok := post.SlugFrom(mustTitle(t, tc.base), "")
			if !ok {
				t.Fatalf("SlugFrom(%q) gave none", tc.base)
			}
			got, err := post.UniqueSlug(base, set.taken)
			if err != nil || got.String() != tc.want {
				t.Fatalf("UniqueSlug(%q) = %q, %v; want %q", tc.base, got, err, tc.want)
			}
			if n := utf8.RuneCountInString(got.String()); n > post.MaxSlugRunes {
				t.Fatalf("UniqueSlug(%q) = %q, %d characters", tc.base, got, n)
			}
			if slices.ContainsFunc(set.asked, func(s string) bool { return slices.Contains(post.ReservedRoutes(), s) }) {
				t.Fatalf("UniqueSlug asked about a reserved route: %q", set.asked)
			}
			if again := mustSlug(t, got.String()); again != got {
				t.Fatalf("UniqueSlug(%q) = %q, which ParseSlug reads as %q", tc.base, got, again)
			}
		})
	}
}

func TestUniqueSlugExhausted(t *testing.T) {
	asked := 0
	_, err := post.UniqueSlug(mustSlug(t, "a"), func(post.Slug) (bool, error) {
		asked++
		return true, nil
	})
	if !errors.Is(err, post.ErrSlugsExhausted) {
		t.Fatalf("UniqueSlug with every slug taken = %v, want ErrSlugsExhausted", err)
	}
	if asked != post.MaxSlugTries || post.MaxSlugTries != 1000 {
		t.Fatalf("UniqueSlug asked %d times, want %d (1,000)", asked, post.MaxSlugTries)
	}
}

func TestUniqueSlugLastTry(t *testing.T) {
	last := "a-" + strconv.Itoa(post.MaxSlugTries)
	got, err := post.UniqueSlug(mustSlug(t, "a"), func(s post.Slug) (bool, error) {
		return s.String() != last, nil
	})
	if err != nil || got.String() != last {
		t.Fatalf("UniqueSlug = %q, %v; want %q", got, err, last)
	}
}

func TestUniqueSlugReturnsTheQueryError(t *testing.T) {
	query := errors.New("the database is closed")
	_, err := post.UniqueSlug(mustSlug(t, "a"), func(post.Slug) (bool, error) {
		return false, query
	})
	if !errors.Is(err, query) {
		t.Fatalf("UniqueSlug = %v, want the query's error", err)
	}
}

func TestUniqueSlugOfNone(t *testing.T) {
	_, err := post.UniqueSlug(post.Slug{}, func(post.Slug) (bool, error) {
		t.Fatal("UniqueSlug asked about no slug")
		return false, nil
	})
	if !errors.Is(err, post.ErrSlugEmpty) {
		t.Fatalf("UniqueSlug(none) = %v, want ErrSlugEmpty", err)
	}
}

// TestRootListHoldsActor: the site's actor is served at /actor, so no
// slug may be that word.
func TestRootListHoldsActor(t *testing.T) {
	if !slices.Contains(post.RootRoutes(), "actor") {
		t.Errorf("RootRoutes() = %q, want actor in it", post.RootRoutes())
	}
	if sl, err := post.ParseSlug("actor"); !errors.Is(err, post.ErrSlugReserved) {
		t.Errorf("ParseSlug(actor) = %q, %v; want %v", sl, err, post.ErrSlugReserved)
	}
}
