// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/apitoken"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/testtier"
)

func richText(s string) app.Edit {
	e := text(s)
	e.Rich = true
	return e
}

func (w *postWorld) wantCopy(t *testing.T, alice blogWriter, id account.PublicID, want app.Edit, version post.Version) app.Edit {
	t.Helper()
	v, err := w.posts.Get(t.Context(), w.sess(t, alice), id)
	if err != nil {
		t.Fatal(err)
	}
	if v.Copy.Text != want.Text || v.Copy.Rich != want.Rich || v.Copy.Version != version {
		t.Fatalf("got %q (rich %t) at %d, want %q (rich %t) at %d", v.Copy.Text, v.Copy.Rich, v.Copy.Version, want.Text, want.Rich, version)
	}
	return v.Copy.Edit
}

func TestFirstRichSaveKeepsTheStoredCopy(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, text("a"), app.HowAutosave)
	w.saved(t, alice, id, 1, richText("b"), app.HowAutosave)
	w.wantCopy(t, alice, id, richText("b"), 2)
	revs := w.revisions(t, id)
	if len(revs) != 1 || revs[0].body != "a" || revs[0].role != "saved" || !strings.Contains(revs[0].html, "<p>a</p>") {
		t.Fatalf("want a drawn saved revision of a, got %+v", revs)
	}
}

func TestLaterRichSavesKeepNothing(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, text("a"), app.HowAutosave)
	w.saved(t, alice, id, 1, richText("b"), app.HowAutosave)
	w.saved(t, alice, id, 2, richText("c"), app.HowAutosave)
	w.wantCopy(t, alice, id, richText("c"), 3)
	if revs := w.revisions(t, id); len(revs) != 1 || revs[0].body != "a" {
		t.Fatalf("want only a, got %+v", revs)
	}
}

func TestRichSaveAfterThePadKeepsAgain(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, text("a"), app.HowAutosave)
	w.saved(t, alice, id, 1, richText("b"), app.HowAutosave)
	w.saved(t, alice, id, 2, text("d"), app.HowAutosave)
	w.wantCopy(t, alice, id, text("d"), 3)
	w.saved(t, alice, id, 3, richText("e"), app.HowAutosave)
	w.wantCopy(t, alice, id, richText("e"), 4)
	if revs := w.revisions(t, id); len(revs) != 2 || revs[0].body != "a" || revs[1].body != "d" {
		t.Fatalf("want a then d, got %+v", revs)
	}
}

func TestRichSaveKeepsNothingAlreadyKept(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, text("a"), app.HowSave)
	w.saved(t, alice, id, 1, richText("b"), app.HowAutosave)
	w.wantCopy(t, alice, id, richText("b"), 2)
	if revs := w.revisions(t, id); len(revs) != 1 || revs[0].body != "a" {
		t.Fatalf("want only a, got %+v", revs)
	}
}

func TestRichSaveFromTheSaveButton(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, text("a"), app.HowAutosave)
	w.saved(t, alice, id, 1, richText("b"), app.HowSave)
	wantSaved(t, "duplicate save", w.save(t, alice, id, 1, richText("b"), app.HowSave), 2)
	w.wantCopy(t, alice, id, richText("b"), 2)
	if revs := w.revisions(t, id); len(revs) != 2 || revs[0].body != "a" || revs[1].body != "b" {
		t.Fatalf("want a then b, got %+v", revs)
	}
}

func TestRichSaveRefusedWhenStoredCannotBeDrawn(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, text("a"), app.HowAutosave)
	deep := text(strings.Repeat("> ", 513) + "a")
	w.saved(t, alice, id, 1, deep, app.HowAutosave)
	_, err := w.posts.Save(t.Context(), w.sess(t, alice), id, 2, richText("b"), app.HowAutosave)
	if _, ok := errors.AsType[*app.RevisionNotKeptError](err); !ok {
		t.Fatalf("want RevisionNotKeptError, got %v", err)
	}
	w.wantCopy(t, alice, id, deep, 2)
	if revs := w.revisions(t, id); len(revs) != 0 {
		t.Fatalf("unexpected revisions %+v", revs)
	}
	w.saved(t, alice, id, 2, text("b"), app.HowAutosave)
	w.wantCopy(t, alice, id, text("b"), 3)
}

func TestStaleRichSaveKeepsNothing(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, text("a"), app.HowAutosave)
	w.saved(t, alice, id, 1, text("b"), app.HowAutosave)
	wantStale(t, "old base", w.save(t, alice, id, 1, richText("c"), app.HowAutosave))
	// One save loses a race. The other claims a version reached only during the race.
	for _, tc := range []struct{ current, base post.Version }{{2, 2}, {3, 4}} {
		posts := w.newPosts(t, w.postJobs)
		app.SetBeforeWrite(posts, func() { w.saved(t, alice, id, tc.current, text("other"), app.HowAutosave) })
		res, err := posts.Save(t.Context(), w.sess(t, alice), id, tc.base, richText("c"), app.HowAutosave)
		if err != nil {
			t.Fatal(err)
		}
		wantStale(t, "another save before the write", res)
	}
	w.wantCopy(t, alice, id, text("other"), 4)
	if revs := w.revisions(t, id); len(revs) != 0 {
		t.Fatalf("unexpected revisions %+v", revs)
	}
}

func TestNewPostFromTheRichEditor(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, richText("a"), app.HowAutosave)
	w.wantCopy(t, alice, id, richText("a"), 1)
	st := wantStale(t, "old base", w.save(t, alice, id, 0, text("b"), app.HowAutosave))
	if !st.Theirs.Rich || len(w.revisions(t, id)) != 0 {
		t.Fatal("want a rich working copy and no revisions")
	}
}

func TestOtherWritersClearTheMark(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, text("a"), app.HowSave)
	w.saved(t, alice, id, 1, richText("b"), app.HowAutosave)
	res, _, err := w.posts.Restore(t.Context(), w.sess(t, alice), id, 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	wantSaved(t, "restore", res, 3)
	w.wantCopy(t, alice, id, text("a"), 3)
	w.saved(t, alice, id, 3, richText("c"), app.HowAutosave)
	// Micropub starts with the stored edit and clears its destination.
	e := w.wantCopy(t, alice, id, richText("c"), 4)
	e.Blog, e.Text = account.PublicID{}, "d"
	tok := w.tokenOf(t, alice, apitoken.AllBlogs(), apitoken.ScopeUpdate)
	res, err = w.posts.Save(t.Context(), tok, id, 4, e, app.HowSave)
	if err != nil {
		t.Fatal(err)
	}
	wantSaved(t, "token save", res, 5)
	w.wantCopy(t, alice, id, text("d"), 5)
}

func TestRichPublishDrawsTheStoredCopyInItsOwnBlog(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	second := w.secondBlog(t, alice, "second", "UTC")
	id := w.create(t, alice, text("a #moving"), app.HowAutosave)
	w.saved(t, alice, id, 1, e2(richText("b #moving"), second.PublicID), app.HowPublish)
	revs := w.revisions(t, id)
	if len(revs) != 2 || revs[0].role != "saved" || revs[0].renderedRole != "user" ||
		!strings.Contains(revs[0].html, "/alice/tag/moving") || revs[1].role != "public" ||
		!strings.Contains(revs[1].html, "/second/tag/moving") {
		t.Fatalf("want the saved copy drawn in alice and the public copy in second, got %+v", revs)
	}
}

func TestRichAutosaveRequeuesStoredMaths(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newPostWorld(t)
	w.renderer, _ = newRendererOf(t, w.s, testFingerprint(), noTimeEngineOptions())
	w.posts = w.newPosts(t, w.postJobs)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, text("a"), app.HowAutosave)
	exec(t, w.s, "UPDATE blogs SET maths = 1 WHERE public_id = ?", alice.blog.PublicID.String())
	w.saved(t, alice, id, 1, text("Maths: $x$"), app.HowAutosave)
	w.saved(t, alice, id, 2, richText("b"), app.HowAutosave)
	if revs := w.revisions(t, id); len(revs) != 1 || !strings.Contains(revs[0].html, "math-failed") ||
		len(w.postJobsFor(w.row(t, id).id)) != 1 {
		t.Fatalf("want one saved revision with maths to draw again, got %+v", revs)
	}
}

// Each visit to the page changes the title first, which the pad sends as
// its own save, and then the text, which the rich editor sends. The text
// stays the rich editor's throughout, so only the pad's original is kept.
func TestTitleSaveLeavesTheTextsOrigin(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, text("ORIGINAL"), app.HowAutosave)
	v := post.Version(1)
	w.saved(t, alice, id, v, richText("rich 0"), app.HowAutosave)
	for i := 1; i <= 3; i++ {
		title := text(fmt.Sprintf("rich %d", i-1))
		title.Title = fmt.Sprintf("title %d", i)
		v++
		w.saved(t, alice, id, v, title, app.HowAutosave)
		body := richText(fmt.Sprintf("rich %d", i))
		body.Title = title.Title
		v++
		w.saved(t, alice, id, v, body, app.HowAutosave)
	}
	if revs := w.revisions(t, id); len(revs) != 1 || revs[0].body != "ORIGINAL" {
		t.Errorf("%d revisions, want the original alone", len(revs))
	}
}
