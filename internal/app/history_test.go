// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// wantNotFound fails the test unless err is an *app.NotFoundError.
func wantNotFound(t *testing.T, what string, err error) {
	t.Helper()
	if _, ok := errors.AsType[*app.NotFoundError](err); !ok {
		t.Errorf("%s: %v, want *app.NotFoundError", what, err)
	}
}

// historyPost makes alice's post with three revisions: public "one",
// saved at at+1s, saved "two" at at+2s and saved "three" at at+3s; its
// working copy is "three", at version 3.
func historyPost(t *testing.T, w *postWorld, alice blogWriter) account.PublicID {
	t.Helper()
	w.clock.set(at.Add(time.Second))
	id := w.create(t, alice, titled("First", "one"), app.HowPublish)
	w.clock.set(at.Add(2 * time.Second))
	w.saved(t, alice, id, 1, titled("Second", "two"), app.HowSave)
	w.clock.set(at.Add(3 * time.Second))
	w.saved(t, alice, id, 2, titled("Third", "three"), app.HowSave)
	return id
}

// TestHistory: a post's history lists its revisions newest first, each
// with its number within the post, its role and when it was kept; and
// the post's title and version. Another account's post, and none, are
// not found.
func TestHistory(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	bob := w.writer(t, "bob", account.RoleUser)
	id := historyPost(t, w, alice)

	h, err := w.posts.History(t.Context(), w.sess(t, alice), id)
	if err != nil {
		t.Fatalf("History: %v", err)
	}
	want := []app.RevisionItem{
		{Number: 3, Role: post.RoleSaved, Saved: at.Add(3 * time.Second)},
		{Number: 2, Role: post.RoleSaved, Saved: at.Add(2 * time.Second)},
		{Number: 1, Role: post.RolePublic, Saved: at.Add(time.Second)},
	}
	if !slices.EqualFunc(h.Revisions, want, func(a, b app.RevisionItem) bool {
		return a.Number == b.Number && a.Role == b.Role && a.Saved.Equal(b.Saved)
	}) {
		t.Errorf("History lists %+v, want %+v", h.Revisions, want)
	}
	if h.Title != "Third" || h.Version != 3 {
		t.Errorf("History is of %q at version %d, want Third at 3", h.Title, h.Version)
	}
	_, err = w.posts.History(t.Context(), w.sess(t, bob), id)
	wantNotFound(t, "bob's History of alice's post", err)

	// A post with no title takes its newest revision's display title.
	untitled := w.create(t, alice, text("Just words. And more."), app.HowSave)
	if h, err := w.posts.History(t.Context(), w.sess(t, alice), untitled); err != nil || h.Title != "Just words." {
		t.Errorf("the History of an untitled post is titled %q (%v), want its display title", h.Title, err)
	}
}

// TestCompareRevision: comparing a revision gives its words against the
// working copy's, with the revision and the post's version; a number the
// post has no revision of, and another account's post, are not found.
func TestCompareRevision(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	bob := w.writer(t, "bob", account.RoleUser)
	id := historyPost(t, w, alice)

	c, err := w.posts.Compare(t.Context(), w.sess(t, alice), id, 2)
	if err != nil {
		t.Fatalf("Compare: %v", err)
	}
	if c.Revision.Number != 2 || c.Revision.Role != post.RoleSaved || !c.Revision.Saved.Equal(at.Add(2*time.Second)) ||
		c.Version != 3 {
		t.Errorf("Compare is of %+v at version %d, want revision 2 at 3", c.Revision, c.Version)
	}
	want := [][]part{{{kind: app.DiffChanged}, {app.DiffRemoved, "two"}, {app.DiffAdded, "three"}}}
	if got := shape(c.Comparison); !slices.EqualFunc(got, want, slices.Equal) {
		t.Errorf("Compare = %q, want %q", got, want)
	}
	if c, err := w.posts.Compare(t.Context(), w.sess(t, alice), id, 3); err != nil || !c.Comparison.Same() {
		t.Errorf("the newest revision, the working copy's text, compares as %+v (%v), want the same", c, err)
	}
	for _, rev := range []app.RevisionNumber{0, -1, 4} {
		_, err := w.posts.Compare(t.Context(), w.sess(t, alice), id, rev)
		wantNotFound(t, "Compare of a revision the post lacks", err)
	}
	_, err = w.posts.Compare(t.Context(), w.sess(t, bob), id, 1)
	wantNotFound(t, "bob's Compare of alice's post", err)

	// The comparison carries the working copy's language and direction,
	// which the page marks the texts with.
	w.saved(t, alice, id, 3, app.Edit{Date: post.NoDate{}, Text: "سلام", Lang: "fa", Dir: render.DirRTL}, app.HowAutosave)
	if c, err := w.posts.Compare(t.Context(), w.sess(t, alice), id, 1); err != nil || c.Lang.String() != "fa" ||
		c.Dir != render.DirRTL {
		t.Errorf("Compare is in %q, %v (%v), want fa, rtl", c.Lang, c.Dir, err)
	}
}

// TestRestore: restoring a revision writes its copy to the working copy,
// one version on; it keeps no revision, and leaves the public revision,
// the post's state and its slug as they were. The same restore sent
// again on the same version changes nothing.
func TestRestore(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	bob := w.writer(t, "bob", account.RoleUser)
	id := historyPost(t, w, alice)
	before, revs := w.row(t, id), w.revisions(t, id)

	w.clock.set(at.Add(time.Minute))
	res, _, err := w.posts.Restore(t.Context(), w.sess(t, alice), id, 1, 3)
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if s := wantSaved(t, "Restore", res, 4); !s.At.Equal(at.Add(time.Minute)) {
		t.Errorf("Restore saved at %v", s.At)
	}
	after := w.row(t, id)
	if after.body != "one" || after.title != "First" || after.version != 4 {
		t.Errorf("the working copy is %q titled %q at %d, want revision 1's at 4", after.body, after.title, after.version)
	}
	if after.slug != before.slug || after.state != before.state || after.firstPublic != before.firstPublic {
		t.Errorf("Restore changed the post's settings: %+v, before %+v", after, before)
	}
	if got := w.revisions(t, id); !slices.Equal(got, revs) {
		t.Errorf("the revisions are %+v, want them as they were, %+v", got, revs)
	}
	again, _, err := w.posts.Restore(t.Context(), w.sess(t, alice), id, 1, 3)
	if err != nil {
		t.Fatalf("Restore sent again: %v", err)
	}
	wantSaved(t, "Restore sent again", again, 4)
	if r := w.row(t, id); r.version != 4 {
		t.Errorf("the restore sent again moved the post to version %d", r.version)
	}

	_, _, err = w.posts.Restore(t.Context(), w.sess(t, alice), id, 9, 4)
	wantNotFound(t, "Restore of a revision the post lacks", err)
	_, _, err = w.posts.Restore(t.Context(), w.sess(t, bob), id, 2, 4)
	wantNotFound(t, "bob's Restore of alice's post", err)
	if r := w.row(t, id); r.body != "one" || r.version != 4 {
		t.Errorf("a refused restore changed the post: %q at %d", r.body, r.version)
	}
}

// TestRestoreStale: a restore based on a version the post has moved on
// from is stale, holding the working copy saved meanwhile, and writes
// nothing.
func TestRestoreStale(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := historyPost(t, w, alice)
	w.saved(t, alice, id, 3, titled("Elsewhere", "typed elsewhere"), app.HowAutosave)
	revs := w.revisions(t, id)

	res, kept, err := w.posts.Restore(t.Context(), w.sess(t, alice), id, 1, 3)
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	st := wantStale(t, "Restore on 3", res)
	// The revision's copy comes with the answer, so the page of two
	// versions needs no second read, which a prune could answer with none.
	if kept.Text.String() != "one" || kept.Title.String() != "First" {
		t.Errorf("the stale restore holds the revision's copy %q titled %q, want revision 1's", kept.Text, kept.Title)
	}
	if st.Theirs.Text != "typed elsewhere" || st.Theirs.Title != "Elsewhere" || st.Theirs.Version != 4 {
		t.Errorf("the stale restore shows %+v, want the copy at 4", st.Theirs)
	}
	if r := w.row(t, id); r.body != "typed elsewhere" || r.version != 4 {
		t.Errorf("the stale restore changed the post: %q at %d", r.body, r.version)
	}
	if got := w.revisions(t, id); !slices.Equal(got, revs) {
		t.Errorf("the stale restore changed the revisions: %+v", got)
	}
}
