// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
)

// preview returns bw's preview of the post id, failing the test on an
// error.
func (w *postWorld) preview(t *testing.T, bw blogWriter, id account.PublicID) app.Preview {
	t.Helper()
	p, err := w.posts.Preview(t.Context(), w.sess(t, bw), id)
	if err != nil {
		t.Fatalf("Preview: %v", err)
	}
	return p
}

// TestPreviewShowsWorkingCopy: a preview shows the working copy, an
// autosave of a published post's included, and says which it is.
func TestPreviewShowsWorkingCopy(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)

	draft := w.create(t, alice, titled("Plans", "A *draft*."), app.HowSave)
	p := w.preview(t, alice, draft)
	if p.Mode != app.PreviewDraft || p.Post.Copy.Title != "Plans" ||
		!strings.Contains(p.Render.Body.String(), "<em>draft</em>") {
		t.Errorf("the draft's preview: mode %d, title %q, body %q", p.Mode, p.Post.Copy.Title, p.Render.Body)
	}
	if !p.Date.IsZero() {
		t.Errorf("a draft never published shows the date %v, want none", p.Date)
	}
	if p.Blog.Blog.PublicID != alice.blog.PublicID || p.Blog.CSS == "" {
		t.Errorf("the preview's blog is %s with the CSS file %q, want %s and its file", p.Blog.Blog.PublicID,
			p.Blog.CSS, alice.blog.PublicID)
	}

	published := w.create(t, alice, text("What readers see."), app.HowPublish)
	w.saved(t, alice, published, 1, text("What is not saved yet."), app.HowAutosave)
	p = w.preview(t, alice, published)
	if p.Mode != app.PreviewChanges {
		t.Errorf("the published post's preview has the mode %d, want PreviewChanges", p.Mode)
	}
	if _, ok := p.Post.Post.State.(post.Published); !ok {
		t.Errorf("the published post's preview shows it as %T", p.Post.Post.State)
	}
	if first, ok := p.Post.Post.FirstPublic.Time(); !ok || !p.Date.Equal(first) {
		t.Errorf("the published post's preview shows the date %v, want when it first went public", p.Date)
	}
	if body := p.Render.Body.String(); !strings.Contains(body, "What is not saved yet.") ||
		strings.Contains(body, "What readers see.") {
		t.Errorf("the published post's preview shows %q, want the autosaved copy", body)
	}

	bob := w.writer(t, "bob", account.RoleUser)
	if _, err := w.posts.Preview(t.Context(), w.sess(t, bob), draft); !isNotFound(err) {
		t.Errorf("bob's preview of alice's draft: %v, want *app.NotFoundError", err)
	}
}

// TestPreviewCacheFollowsVersion: the render of a working copy is kept
// and served again while the copy is at the same version; an autosave
// draws it once more.
func TestPreviewCacheFollowsVersion(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, text("First."), app.HowSave)
	pid := w.row(t, id).id

	w.preview(t, alice, id)
	if n := w.count(t, `SELECT count(*) FROM working_renders WHERE post_id = ? AND version = 1`, pid); n != 1 {
		t.Fatalf("after a preview, %d renders of version 1 are kept, want 1", n)
	}
	// A kept render that a new one would replace: a second view that
	// drew one would not show it.
	const marker = "<p>kept, not drawn again</p>"
	exec(t, w.s, `UPDATE working_renders SET html = ? WHERE post_id = ?`, marker, pid)
	if got := w.preview(t, alice, id).Render.Body.String(); got != marker {
		t.Errorf("a second preview shows %q, want the kept render", got)
	}

	w.saved(t, alice, id, 1, text("Second."), app.HowAutosave)
	if got := w.preview(t, alice, id).Render.Body.String(); !strings.Contains(got, "Second.") {
		t.Errorf("the preview after an autosave shows %q, want the new copy", got)
	}
	if n := w.count(t, `SELECT count(*) FROM working_renders WHERE post_id = ? AND version = 2`, pid); n != 1 {
		t.Errorf("after the autosave's preview, %d renders of version 2 are kept, want 1", n)
	}
	exec(t, w.s, `UPDATE working_renders SET html = ? WHERE post_id = ?`, marker, pid)
	if got := w.preview(t, alice, id).Render.Body.String(); got != marker {
		t.Errorf("the next preview shows %q, want the kept render", got)
	}
}

// TestSharedPreview: a working share link shows the draft's working copy
// as a shared preview; a link that does not work shows nothing.
func TestSharedPreview(t *testing.T) {
	t.Parallel()
	w := newShareWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, text("Shared."), app.HowSave)
	issued := w.share(t, alice, id)
	w.saved(t, alice, id, 1, text("Shared, then changed."), app.HowAutosave)

	p, err := w.posts.SharedPreview(t.Context(), issued.Token)
	if err != nil {
		t.Fatalf("SharedPreview: %v", err)
	}
	if p.Mode != app.PreviewShared || p.Post.Post.PublicID != id ||
		!strings.Contains(p.Render.Body.String(), "Shared, then changed.") {
		t.Errorf("the shared preview: mode %d, post %s, body %q", p.Mode, p.Post.Post.PublicID, p.Render.Body)
	}
	var other auth.Token
	if _, err := w.posts.SharedPreview(t.Context(), other); !isNotFound(err) {
		t.Errorf("SharedPreview of no token: %v, want *app.NotFoundError", err)
	}
	w.saved(t, alice, id, 2, text("Out."), app.HowPublish)
	if _, err := w.posts.SharedPreview(t.Context(), issued.Token); !isNotFound(err) {
		t.Errorf("SharedPreview once published: %v, want *app.NotFoundError", err)
	}
}

// TestPreviewThroughEndlessAutosaves: a writer whose autosaves land
// during every draw still gets a preview, of a copy as it was read, and
// no error.
func TestPreviewThroughEndlessAutosaves(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, text("Edit 1."), app.HowSave)
	draws, v := 0, post.Version(1)
	app.SetAfterDraw(w.posts, func() {
		draws++
		w.saved(t, alice, id, v, text("Edit "+strconv.Itoa(draws+1)+"."), app.HowAutosave)
		v++
	})
	p := w.preview(t, alice, id)
	if !strings.Contains(p.Render.Body.String(), "Edit ") || draws == 0 {
		t.Errorf("after %d draws, the preview shows %q", draws, p.Render.Body)
	}
	if !strings.Contains(p.Render.Body.String(), p.Post.Copy.Text) {
		t.Errorf("the preview shows %q, which is not the copy it names, %q", p.Render.Body, p.Post.Copy.Text)
	}
}

// TestPreviewThroughAutosavesAfterEachKeep: a writer whose autosave lands
// after each keep of a preview's draw, every time, still gets a preview,
// at once, of the copy that draw was made for: at most previewTries
// draws, never an error.
func TestPreviewThroughAutosavesAfterEachKeep(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, text("Edit 1."), app.HowSave)
	draws, keeps, v := 0, 0, post.Version(1)
	app.SetAfterDraw(w.posts, func() { draws++ })
	app.SetAfterKeep(w.posts, func() {
		keeps++
		w.saved(t, alice, id, v, text("Edit "+strconv.Itoa(keeps+1)+"."), app.HowAutosave)
		v++
	})
	p, err := w.posts.Preview(t.Context(), w.sess(t, alice), id)
	if err != nil {
		t.Fatalf("Preview: %v", err)
	}
	if draws == 0 || draws > app.PreviewTries {
		t.Errorf("%d draws, want 1 to %d", draws, app.PreviewTries)
	}
	if !strings.Contains(p.Render.Body.String(), p.Post.Copy.Text) {
		t.Errorf("the preview shows %q, which is not the copy it names, %q", p.Render.Body, p.Post.Copy.Text)
	}
}

// TestSharedPreviewWithdrawnWhileDrawn: a link withdrawn while its draft
// is drawn shows nothing, as the link and the post are read together.
func TestSharedPreviewWithdrawnWhileDrawn(t *testing.T) {
	t.Parallel()
	w := newShareWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, text("Shared."), app.HowSave)
	issued := w.share(t, alice, id)
	app.SetAfterDraw(w.posts, func() {
		if err := w.shares.Withdraw(t.Context(), w.sess(t, alice), id); err != nil {
			t.Errorf("Withdraw: %v", err)
		}
	})
	if p, err := w.posts.SharedPreview(t.Context(), issued.Token); !isNotFound(err) {
		t.Errorf("SharedPreview of a link withdrawn while drawn = %q, %v; want *app.NotFoundError", p.Render.Body, err)
	}
}

// TestPreviewMakesAMissingCSSFile: a blog with no CSS row has its file
// made, with no custom CSS, rather than failing.
func TestPreviewMakesAMissingCSSFile(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, text("Plain."), app.HowSave)
	exec(t, w.s, `DELETE FROM blog_css`)
	p := w.preview(t, alice, id)
	if p.Blog.CSS == "" || w.count(t, `SELECT count(*) FROM blog_css WHERE hash = ?`, p.Blog.CSS) != 1 {
		t.Errorf("the preview names the CSS file %q, which is not kept", p.Blog.CSS)
	}
}

// TestPreviewDrawsBlogTextsBeforeItsTransaction: a preview draws its
// blog's stale texts before the write that keeps them; when the embed
// hosts change between, it keeps nothing, draws them again on its next
// read, and serves them fresh.
func TestPreviewDrawsBlogTextsBeforeItsTransaction(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, text("A post."), app.HowSave)
	exec(t, w.s, `UPDATE blogs SET render_stamp = 'old' WHERE public_id = ?`, alice.blog.PublicID.String())
	draws := 0
	app.SetAfterBlogDraw(w.posts, func() {
		draws++
		if draws == 1 {
			exec(t, w.s, `DELETE FROM embed_hosts WHERE host = 'player.vimeo.com'`)
		}
	})
	w.preview(t, alice, id)
	if draws != 2 {
		t.Errorf("the blog's texts were drawn %d times, want twice: once before the change, once after", draws)
	}
	left := slices.DeleteFunc(render.StarterEmbedHosts(), func(h render.EmbedHost) bool {
		return h.String() == "player.vimeo.com"
	})
	hosts, err := render.NewEmbedHosts(left)
	if err != nil {
		t.Fatal(err)
	}
	var stamp string
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT render_stamp FROM blogs WHERE public_id = ?`,
		alice.blog.PublicID.String()).Scan(&stamp); err != nil {
		t.Fatal(err)
	}
	if want := app.BlogTextsStamp(testFingerprint(), render.TrustSafe, hosts).String(); stamp != want {
		t.Errorf("the blog's texts are stamped %q, want %q, for the embed hosts now", stamp, want)
	}
}
