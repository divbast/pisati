// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package post_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
)

// revisions returns n saved revisions, numbered 1 to n and saved a minute
// apart, oldest first, then a public and a scheduled one older than all
// of them.
func revisions(n int) []post.RevisionInfo {
	var rs []post.RevisionInfo
	for i := range n {
		rs = append(rs, post.RevisionInfo{ID: post.RevisionID(i + 1), Role: post.RoleSaved, Saved: now.Add(time.Duration(i) * time.Minute)})
	}
	return append(rs,
		post.RevisionInfo{ID: 1001, Role: post.RolePublic, Saved: before},
		post.RevisionInfo{ID: 1002, Role: post.RoleScheduled, Saved: before},
	)
}

func TestPrune(t *testing.T) {
	if post.RevisionsKept != 50 {
		t.Fatalf("RevisionsKept = %d, want 50", post.RevisionsKept)
	}
	rs := revisions(53)
	slices.Reverse(rs)
	given := slices.Clone(rs)
	if got, want := post.Prune(rs, post.RevisionsKept), []post.RevisionID{1, 2, 3}; !slices.Equal(got, want) {
		t.Fatalf("Prune(53 saved) = %v, want %v", got, want)
	}
	if !slices.Equal(rs, given) {
		t.Fatal("Prune changed the revisions it was given")
	}
	for _, n := range []int{0, 1, 50} {
		if got := post.Prune(revisions(n), post.RevisionsKept); len(got) != 0 {
			t.Errorf("Prune(%d saved) = %v, want none", n, got)
		}
	}
	if got := post.Prune(revisions(3), 0); !slices.Equal(got, []post.RevisionID{1, 2, 3}) {
		t.Errorf("Prune(3 saved, keep 0) = %v, want every saved one", got)
	}
	if got := post.Prune(revisions(3), -1); !slices.Equal(got, []post.RevisionID{1, 2, 3}) {
		t.Errorf("Prune(3 saved, keep -1) = %v, want every saved one", got)
	}
	same := []post.RevisionInfo{
		{ID: 7, Role: post.RoleSaved, Saved: now},
		{ID: 9, Role: post.RoleSaved, Saved: now},
		{ID: 8, Role: post.RoleSaved, Saved: now},
	}
	if got := post.Prune(same, 1); !slices.Equal(got, []post.RevisionID{7, 8}) {
		t.Errorf("Prune of revisions saved at one time = %v, want the lower IDs, [7 8]", got)
	}
}

// share returns a share link made at made.
func share(made time.Time) post.ShareLink {
	return post.NewShareLink(made)
}

func TestShareLive(t *testing.T) {
	if post.ShareLifetime != 7*24*time.Hour {
		t.Fatalf("ShareLifetime = %v, want 7 days", post.ShareLifetime)
	}
	if l := share(now); !l.Made.Equal(now) || !l.Expires.Equal(now.Add(post.ShareLifetime)) {
		t.Fatalf("NewShareLink(%v) = %+v", now, l)
	}
	for _, tc := range []struct {
		name   string
		link   post.ShareLink
		at     time.Time
		p      post.Post
		writer account.State
		want   bool
	}{
		{"a fresh draft's", share(now), now, draft(t), account.StateActive, true},
		{"a day before it expires", share(now), now.Add(post.ShareLifetime - time.Second), draft(t), account.StateActive, true},
		{"an unpublished draft's", share(now), now, unpublished(draft(t), before), account.StateActive, true},
		{"expired", share(now), now.Add(post.ShareLifetime), draft(t), account.StateActive, false},
		{"long expired", share(before), now, draft(t), account.StateActive, false},
		{"published", share(now), now, published(draft(t), now), account.StateActive, false},
		{"scheduled", share(now), now, scheduled(draft(t), future), account.StateActive, false},
		{"writer disabled", share(now), now, draft(t), account.StateDisabled, false},
		{"writer pending", share(now), now, draft(t), account.StatePending, false},
		{"writer with no state", share(now), now, draft(t), 0, false},
	} {
		if got := post.ShareLive(tc.link, tc.at, tc.p, tc.writer); got != tc.want {
			t.Errorf("ShareLive(%s) = %t, want %t", tc.name, got, tc.want)
		}
	}
}

func TestCanShare(t *testing.T) {
	for _, tc := range []struct {
		name string
		p    post.Post
		err  error
	}{
		{"a draft", draft(t), nil},
		{"the zero post", post.Post{}, nil},
		{"scheduled", scheduled(draft(t), future), post.ErrNotDraft},
		{"published", published(draft(t), now), post.ErrNotDraft},
	} {
		if err := post.CanShare(tc.p); !errors.Is(err, tc.err) {
			t.Errorf("CanShare(%s) = %v, want %v", tc.name, err, tc.err)
		}
	}
}

func TestCanAdd(t *testing.T) {
	for _, tc := range []struct {
		name         string
		k            post.Kind
		posts, pages int
		err          error
	}{
		{"a first post", post.KindPost, 0, 0, nil},
		{"a first page", post.KindPage, 0, 0, nil},
		{"the last post", post.KindPost, post.MaxPosts - 1, 0, nil},
		{"a post past the limit", post.KindPost, post.MaxPosts, 0, post.ErrPostLimit},
		{"a post past the limit, pages counted", post.KindPost, post.MaxPosts - 10, 10, post.ErrPostLimit},
		{"the last page", post.KindPage, 0, post.MaxPages - 1, nil},
		{"a page past the page limit", post.KindPage, 0, post.MaxPages, post.ErrPageLimit},
		{"a post when the pages are full", post.KindPost, 0, post.MaxPages, nil},
		{"a page past the limit of both", post.KindPage, post.MaxPosts - 1, 1, post.ErrPostLimit},
	} {
		if err := post.CanAdd(tc.k, tc.posts, tc.pages); !errors.Is(err, tc.err) {
			t.Errorf("CanAdd(%s) = %v, want %v", tc.name, err, tc.err)
		}
	}
}

func TestLimits(t *testing.T) {
	for _, tc := range []struct {
		name      string
		got, want int
	}{
		{"MaxSlugRunes", post.MaxSlugRunes, render.MaxSlugRunes},
		{"MaxTextBytes", post.MaxTextBytes, render.MaxTextBytes},
		{"SlugWords", post.SlugWords, 8},
		{"MaxOldSlugs", post.MaxOldSlugs, 20},
		{"MaxPages", post.MaxPages, 50},
		{"MaxPosts", post.MaxPosts, 10_000},
		{"MaxTitleChars", post.MaxTitleChars, 200},
		{"MinMenuPlace", post.MinMenuPlace, 1},
		{"MaxMenuPlace", post.MaxMenuPlace, 50},
		{"MaxSlugTries", post.MaxSlugTries, 1000},
	} {
		if tc.got != tc.want {
			t.Errorf("%s = %d, want %d", tc.name, tc.got, tc.want)
		}
	}
}
