// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package post_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/post"
)

// The times the decision tests use: now, and times on either side of it.
var (
	now    = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	past   = now.Add(-48 * time.Hour)
	before = now.Add(-30 * 24 * time.Hour)
	future = now.Add(48 * time.Hour)
	later  = now.Add(96 * time.Hour)
)

// draft returns a draft post with the slug a.
func draft(t *testing.T) post.Post {
	t.Helper()
	return post.Post{ID: 1, Kind: post.KindPost, State: post.Draft{}, Slug: mustSlug(t, "a"), Version: 3}
}

// published returns p published first at first.
func published(p post.Post, first time.Time) post.Post {
	p.State = post.Published{First: first}
	p.FirstPublic = post.NewFirstPublic(first)
	return p
}

// dated returns p with the writer's date at.
func dated(p post.Post, at time.Time) post.Post {
	p.Date = post.NewWriterDate(at)
	return p
}

// scheduled returns p scheduled at at, which is also its date.
func scheduled(p post.Post, at time.Time) post.Post {
	p = dated(p, at)
	p.State = post.Scheduled{At: at}
	return p
}

// page returns p as a page.
func page(p post.Post) post.Post {
	p.Kind = post.KindPage
	return p
}

// in returns p in state s.
func in(p post.Post, s post.State) post.Post {
	p.State = s
	return p
}

// unpublished returns p as a draft that was first public at first.
func unpublished(p post.Post, first time.Time) post.Post {
	p.FirstPublic = post.NewFirstPublic(first)
	return p
}

func TestPublishDecides(t *testing.T) {
	public := []post.Effect{post.KeepRevision{As: post.RolePublic}, post.EndShareLink{}}
	for _, tc := range []struct {
		name    string
		in      post.Post
		want    post.Post
		effects []post.Effect
		err     error
	}{
		{
			name: "a draft with no date is published now",
			in:   draft(t), want: published(draft(t), now), effects: public,
		},
		{
			name: "a draft with a past date is published now, with that date",
			in:   dated(draft(t), past), want: published(dated(draft(t), past), now), effects: public,
		},
		{
			name: "a draft dated now is published",
			in:   dated(draft(t), now), want: published(dated(draft(t), now), now), effects: public,
		},
		{
			name: "a draft with a future date is scheduled at it",
			in:   dated(draft(t), future), want: scheduled(draft(t), future),
			effects: []post.Effect{post.KeepRevision{As: post.RoleScheduled}, post.QueuePublish{At: future}, post.EndShareLink{}},
		},
		{
			name: "a published post stays published and keeps its first time",
			in:   published(draft(t), before), want: published(draft(t), before), effects: public,
		},
		{
			name: "a published post with a future date stays published",
			in:   published(dated(draft(t), future), before), want: published(dated(draft(t), future), before), effects: public,
		},
		{
			name: "a published post whose first time only its state holds keeps it",
			in:   in(draft(t), post.Published{First: before}), want: published(draft(t), before), effects: public,
		},
		{
			name: "a scheduled post moved to a later time is scheduled again",
			in:   dated(scheduled(draft(t), future), later), want: scheduled(draft(t), later),
			effects: []post.Effect{post.KeepRevision{As: post.RoleScheduled}, post.QueuePublish{At: later}, post.EndShareLink{}},
		},
		{
			name: "a scheduled post moved into the past is published now",
			in:   dated(scheduled(draft(t), future), past), want: published(dated(draft(t), past), now),
			effects: []post.Effect{post.RetireRevision{Role: post.RoleScheduled}, post.KeepRevision{As: post.RolePublic}, post.EndShareLink{}},
		},
		{
			name: "a scheduled post whose time came is published now",
			in:   scheduled(draft(t), past), want: published(dated(draft(t), past), now),
			effects: []post.Effect{post.RetireRevision{Role: post.RoleScheduled}, post.KeepRevision{As: post.RolePublic}, post.EndShareLink{}},
		},
		{
			name: "an unpublished draft keeps the time it was first public",
			in:   unpublished(draft(t), before), want: published(draft(t), before), effects: public,
		},
		{
			name: "the zero post is a draft",
			in:   post.Post{}, want: published(post.Post{}, now), effects: public,
		},
		{
			name: "a page with no date is published",
			in:   page(draft(t)), want: published(page(draft(t)), now), effects: public,
		},
		{
			name: "a page with a future date is refused",
			in:   page(dated(draft(t), future)), want: page(dated(draft(t), future)), err: post.ErrPageScheduled,
		},
		{
			name: "a published page with a future date is refused",
			in:   page(published(dated(draft(t), future), before)), want: page(published(dated(draft(t), future), before)), err: post.ErrPageScheduled,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, effects, err := post.Publish(tc.in, now)
			if !errors.Is(err, tc.err) {
				t.Fatalf("Publish = %v, want %v", err, tc.err)
			}
			if got != tc.want {
				t.Fatalf("Publish = %+v, want %+v", got, tc.want)
			}
			if !slices.Equal(effects, tc.effects) {
				t.Fatalf("Publish's effects = %#v, want %#v", effects, tc.effects)
			}
		})
	}
}

func TestPublishedUnpublishedPublishedKeepsFirst(t *testing.T) {
	p, _, err := post.Publish(draft(t), before)
	if err != nil {
		t.Fatal(err)
	}
	p, _, err = post.Unpublish(p)
	if err != nil {
		t.Fatal(err)
	}
	if first, ok := p.FirstPublic.Time(); !ok || !first.Equal(before) {
		t.Fatalf("an unpublished post's first public time = %v, %t; want %v", first, ok, before)
	}
	p, _, err = post.Publish(p, now)
	if err != nil {
		t.Fatal(err)
	}
	if p.State != (post.Published{First: before}) {
		t.Fatalf("published again: %#v, want first public at %v", p.State, before)
	}
}

func TestUnpublish(t *testing.T) {
	for _, tc := range []struct {
		name    string
		in      post.Post
		want    post.Post
		effects []post.Effect
		err     error
	}{
		{
			name: "published", in: published(draft(t), before), want: unpublished(draft(t), before),
			effects: []post.Effect{post.RetireRevision{Role: post.RolePublic}},
		},
		{
			name: "scheduled", in: scheduled(draft(t), future), want: dated(draft(t), future),
			effects: []post.Effect{post.RetireRevision{Role: post.RoleScheduled}},
		},
		{name: "a draft", in: draft(t), want: draft(t), err: post.ErrIsDraft},
		{name: "the zero post", in: post.Post{}, want: post.Post{}, err: post.ErrIsDraft},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, effects, err := post.Unpublish(tc.in)
			if !errors.Is(err, tc.err) || got != tc.want || !slices.Equal(effects, tc.effects) {
				t.Fatalf("Unpublish = %+v, %#v, %v; want %+v, %#v, %v", got, effects, err, tc.want, tc.effects, tc.err)
			}
		})
	}
}

func TestRename(t *testing.T) {
	a, b := mustSlug(t, "a"), mustSlug(t, "b")
	for _, tc := range []struct {
		name    string
		in      post.Post
		effects []post.Effect
	}{
		{"published keeps its old slug", published(draft(t), before), []post.Effect{post.KeepOldSlug{Slug: a}}},
		{"a draft does not", draft(t), nil},
		{"an unpublished draft does not", unpublished(draft(t), before), nil},
		{"a scheduled post does not", scheduled(draft(t), future), nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, effects := post.Rename(tc.in, b)
			want := tc.in
			want.Slug = b
			if got != want || !slices.Equal(effects, tc.effects) {
				t.Fatalf("Rename = %+v, %#v; want %+v, %#v", got, effects, want, tc.effects)
			}
		})
	}
	if got, effects := post.Rename(published(draft(t), before), a); got.Slug != a || effects != nil {
		t.Fatalf("Rename to the same slug = %+v, %#v; want no effect", got, effects)
	}
}

func TestDue(t *testing.T) {
	states := []struct {
		name  string
		state post.State
		// due is what an active writer's post gets; held is what one of a
		// writer who is not active gets.
		due, held post.DueVerdict
	}{
		{"a draft", post.Draft{}, post.DueNothing, post.DueNothing},
		{"the zero state", nil, post.DueNothing, post.DueNothing},
		{"published", post.Published{First: before}, post.DueNothing, post.DueNothing},
		{"scheduled, time reached", post.Scheduled{At: past}, post.DueNow, post.DueHeld},
		{"scheduled, at its time", post.Scheduled{At: now}, post.DueNow, post.DueHeld},
		{"scheduled, not yet", post.Scheduled{At: future}, post.DueLater, post.DueLater},
	}
	writers := []struct {
		name   string
		state  account.State
		active bool
	}{
		{"active", account.StateActive, true},
		{"pending", account.StatePending, false},
		{"disabled", account.StateDisabled, false},
		{"no state", 0, false},
	}
	for _, s := range states {
		for _, w := range writers {
			t.Run(s.name+", writer "+w.name, func(t *testing.T) {
				want := s.held
				if w.active {
					want = s.due
				}
				if got := post.Due(in(draft(t), s.state), w.state, blog.StandingNormal, now); got != want {
					t.Fatalf("Due = %v, want %v", got, want)
				}
			})
		}
	}
}

// TestDueHeldWhenSuspended: a scheduled post whose time has come is held
// while its blog is suspended, and while its standing was never read, as
// for a writer who is not active; a hidden blog's publishes. One whose
// time has not come is due later whatever the standing.
func TestDueHeldWhenSuspended(t *testing.T) {
	for st, want := range map[blog.Standing]post.DueVerdict{
		blog.StandingNormal:    post.DueNow,
		blog.StandingHidden:    post.DueNow,
		blog.StandingSuspended: post.DueHeld,
		blog.Standing(0):       post.DueHeld,
	} {
		p := in(draft(t), post.Scheduled{At: past})
		if got := post.Due(p, account.StateActive, st, now); got != want {
			t.Errorf("Due(%q) = %v, want %v", st, got, want)
		}
		later := in(draft(t), post.Scheduled{At: future})
		if got := post.Due(later, account.StateActive, st, now); got != post.DueLater {
			t.Errorf("Due(%q, not yet) = %v, want DueLater", st, got)
		}
	}
}

func TestOverdue(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state post.State
		want  bool
	}{
		{"scheduled, time passed", post.Scheduled{At: past}, true},
		{"scheduled, at its time", post.Scheduled{At: now}, true},
		{"scheduled, not yet", post.Scheduled{At: future}, false},
		{"a draft", post.Draft{}, false},
		{"published", post.Published{First: past}, false},
		{"the zero state", nil, false},
	} {
		if got := post.Overdue(in(draft(t), tc.state), now); got != tc.want {
			t.Errorf("Overdue(%s) = %t, want %t", tc.name, got, tc.want)
		}
	}
}

func TestStateName(t *testing.T) {
	for _, tc := range []struct {
		state post.State
		want  string
	}{
		{post.Draft{}, "draft"},
		{nil, "draft"},
		{post.Scheduled{At: future}, "scheduled"},
		{post.Published{First: past}, "published"},
	} {
		if got := post.StateName(tc.state); got != tc.want {
			t.Errorf("StateName(%#v) = %q, want %q", tc.state, got, tc.want)
		}
	}
}

func TestRescheduleDecides(t *testing.T) {
	for _, tc := range []struct {
		name    string
		in      post.Post
		want    post.Post
		effects []post.Effect
	}{
		{
			name: "a scheduled post given a later future date is scheduled then",
			in:   dated(scheduled(draft(t), future), later), want: scheduled(draft(t), later),
			effects: []post.Effect{post.QueuePublish{At: later}},
		},
		{
			name: "a scheduled post given an earlier future date is scheduled then",
			in:   dated(scheduled(draft(t), later), future), want: scheduled(draft(t), future),
			effects: []post.Effect{post.QueuePublish{At: future}},
		},
		{
			name: "a scheduled post whose date is its time stays as it is",
			in:   scheduled(draft(t), future), want: scheduled(draft(t), future),
		},
		{
			name: "a scheduled post given a past date keeps its time",
			in:   dated(scheduled(draft(t), future), past), want: dated(scheduled(draft(t), future), past),
		},
		{
			name: "a scheduled post given no date keeps its time",
			in:   in(draft(t), post.Scheduled{At: future}), want: in(draft(t), post.Scheduled{At: future}),
		},
		{
			name: "a draft with a future date is not scheduled",
			in:   dated(draft(t), future), want: dated(draft(t), future),
		},
		{
			name: "a published post with a future date stays published",
			in:   dated(published(draft(t), past), future), want: dated(published(draft(t), past), future),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, effects := post.Reschedule(tc.in, now)
			if got != tc.want || !slices.Equal(effects, tc.effects) {
				t.Errorf("Reschedule = %+v, %v; want %+v, %v", got, effects, tc.want, tc.effects)
			}
		})
	}
}

func TestPublishDue(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   post.Post
		want post.Post
	}{
		{
			name: "a scheduled post never public is first public now",
			in:   scheduled(draft(t), past), want: dated(published(draft(t), now), past),
		},
		{
			name: "a scheduled post public before keeps its first time",
			in:   scheduled(unpublished(draft(t), before), past), want: dated(published(draft(t), before), past),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := post.PublishDue(tc.in, now); got != tc.want {
				t.Errorf("PublishDue = %+v, want %+v", got, tc.want)
			}
		})
	}
}
