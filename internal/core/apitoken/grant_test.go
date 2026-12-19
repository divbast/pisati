// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package apitoken_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/divbast/pisati/internal/core/apitoken"
)

// TestScopeStrings checks the spelling used by token pages and the database.
func TestScopeStrings(t *testing.T) {
	for _, tc := range []struct {
		s    apitoken.Scope
		word string
	}{
		{apitoken.ScopeRead, "read"},
		{apitoken.ScopeCreate, "create"},
		{apitoken.ScopeUpdate, "update"},
		{apitoken.ScopeDelete, "delete"},
		{apitoken.ScopeDraft, "draft"},
	} {
		if got := tc.s.String(); got != tc.word {
			t.Errorf("Scope(%d).String() = %q, want %q", tc.s, got, tc.word)
		}
		if got, ok := apitoken.ParseScope(tc.word); !ok || got != tc.s {
			t.Errorf("ParseScope(%q) = %d, %t; want %d", tc.word, got, ok, tc.s)
		}
	}
	for _, w := range []string{"", "Read", "admin", "write"} {
		if got, ok := apitoken.ParseScope(w); ok {
			t.Errorf("ParseScope(%q) = %d, true; want false", w, got)
		}
	}
}

func TestScopes(t *testing.T) {
	s, err := apitoken.NewScopes(apitoken.ScopeDraft, apitoken.ScopeDelete, apitoken.ScopeRead, apitoken.ScopeDelete)
	if err != nil {
		t.Fatalf("NewScopes: %v", err)
	}
	if want := []apitoken.Scope{apitoken.ScopeRead, apitoken.ScopeDelete, apitoken.ScopeDraft}; !slices.Equal(s.List(), want) {
		t.Errorf("List() = %v, want %v", s.List(), want)
	}
	if !s.Has(apitoken.ScopeDelete) || s.Has(apitoken.ScopeCreate) {
		t.Errorf("Has: delete %t, create %t; want true, false", s.Has(apitoken.ScopeDelete), s.Has(apitoken.ScopeCreate))
	}

	if _, err := apitoken.NewScopes(); !errors.Is(err, apitoken.ErrNoScope) {
		t.Errorf("NewScopes() = %v, want ErrNoScope", err)
	}
	for _, bad := range []apitoken.Scope{0, apitoken.ScopeDraft + 1} {
		if _, err := apitoken.NewScopes(apitoken.ScopeRead, bad); err == nil {
			t.Errorf("NewScopes(read, %d) = nil error, want one", bad)
		}
	}
}

// TestReach: AllBlogs reaches every blog, and OnlyBlogs the ones it was
// given, a copy of them; none at all reaches nothing.
func TestReach(t *testing.T) {
	if !apitoken.AllBlogs().All() || apitoken.OnlyBlogs(1).All() || apitoken.OnlyBlogs().All() {
		t.Error("All() holds only for AllBlogs")
	}
	all, err := apitoken.NewScopes(apitoken.ScopeRead)
	if err != nil {
		t.Fatalf("NewScopes: %v", err)
	}
	ids := []int64{4, 5}
	g := apitoken.Grant{Scopes: all, Reach: apitoken.OnlyBlogs(ids...)}
	ids[0] = 9
	for id, want := range map[int64]apitoken.Verdict{4: apitoken.Allowed, 5: apitoken.Allowed, 9: apitoken.OutOfReach} {
		if got := apitoken.May(g, apitoken.ActRead, apitoken.Blog{ID: id}); got != want {
			t.Errorf("May(read, blog %d) = %d, want %d", id, got, want)
		}
	}
	none := apitoken.Grant{Scopes: all, Reach: apitoken.OnlyBlogs()}
	if got := apitoken.May(none, apitoken.ActRead, apitoken.Blog{ID: 4}); got != apitoken.OutOfReach {
		t.Errorf("May(read, blog 4) with no blogs = %d, want OutOfReach", got)
	}
}

func TestReachOne(t *testing.T) {
	for _, r := range []apitoken.Reach{apitoken.AllBlogs(), apitoken.OnlyBlogs(), apitoken.OnlyBlogs(1, 2)} {
		if id, ok := r.One(); ok {
			t.Errorf("One() = %d, true; want false", id)
		}
	}
	if id, ok := apitoken.OnlyBlogs(7).One(); !ok || id != 7 {
		t.Errorf("One() = %d, %t; want 7, true", id, ok)
	}
}
