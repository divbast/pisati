// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/post"
)

// TestSaveStampsTheBlogOnlyWhenReadersSeeIt: a save of a published post
// records that its blog changed only when what readers see of it does,
// its slug, kind, menu place, date, state or public revision, and never
// for a change to the working copy alone, so that the blog's pages keep
// their Last-Modified while nothing on them moves.
func TestSaveStampsTheBlogOnlyWhenReadersSeeIt(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	start := w.now().Truncate(time.Millisecond)
	id := w.create(t, alice, titled("Hello", "First words"), app.HowPublish)
	want := start.UnixMilli()
	if got := blogChangedAt(t, w.blogWorld, alice.blog.PublicID); got != want {
		t.Fatalf("the publish left changed_at %d, want %d", got, want)
	}
	steps := []struct {
		what  string
		edit  app.Edit
		how   app.How
		stamp bool
	}{
		{"a save of the working copy alone", titled("Hello", "Second words"), app.HowSave, false},
		{"an autosave", titled("Hello", "Third words"), app.HowAutosave, false},
		{"a save of a new date", app.Edit{
			Title: "Hello", Text: "Third words", Lang: "en", Date: formDate("2026-01-02T10:00"),
		}, app.HowSave, true},
		{"a save of a new slug", app.Edit{
			Title: "Hello", Text: "Third words", Lang: "en", Date: formDate("2026-01-02T10:00"), Slug: "greeting",
		}, app.HowSave, true},
		{"an update", app.Edit{
			Title: "Hello", Text: "Fourth words", Lang: "en", Date: formDate("2026-01-02T10:00"), Slug: "greeting",
		}, app.HowPublish, true},
		{"a save of the same settings", app.Edit{
			Title: "Hello again", Text: "Fifth words", Lang: "en", Date: formDate("2026-01-02T10:00"), Slug: "greeting",
		}, app.HowSave, false},
	}
	version := post.Version(1)
	for i, s := range steps {
		at := start.Add(time.Duration(i+1) * time.Minute)
		w.clock.set(at)
		version = w.saved(t, alice, id, version, s.edit, s.how).Version
		if s.stamp {
			want = at.UnixMilli()
		}
		if got := blogChangedAt(t, w.blogWorld, alice.blog.PublicID); got != want {
			t.Errorf("after %s changed_at = %d, want %d", s.what, got, want)
		}
	}
	// A change saved by a clock that stepped back keeps the later time.
	w.clock.set(start)
	w.saved(t, alice, id, version, titled("Hello", "Sixth words"), app.HowPublish)
	if got := blogChangedAt(t, w.blogWorld, alice.blog.PublicID); got != want {
		t.Errorf("after an update at an earlier time changed_at = %d, want %d still", got, want)
	}
}
