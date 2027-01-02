// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/core/site"
)

// pagesWorld is a blog world with the site's pages, in the mode it was
// made for.
type pagesWorld struct {
	*blogWorld
	pages *app.SitePages
}

func newPagesWorld(t *testing.T, m site.Mode) *pagesWorld {
	t.Helper()
	w := newBlogWorldIn(t, m)
	pages, err := app.NewSitePages(app.SitePagesDeps{
		Store: w.s, Clock: w.now, Renderer: w.blogRenderer, Settings: w.settings,
		Logger: slog.New(slog.NewJSONHandler(w.blogLogs, nil)), Mode: m,
	})
	if err != nil {
		t.Fatalf("NewSitePages: %v", err)
	}
	return &pagesWorld{blogWorld: w, pages: pages}
}

// frames is a text with a script, a frame from a host on the starter list
// of embed hosts and a frame from one that is not on it.
const frames = "Hello\n\n<script>alert(1)</script>\n\n" +
	`<iframe src="https://player.vimeo.com/video/1"></iframe>` + "\n\n" +
	`<iframe src="https://other.example/video/2"></iframe>` + "\n"

// pageEntries returns the old and new values of the history's entries of
// saved pages, oldest first, each as "old>new".
func (w *pagesWorld) pageEntries(t *testing.T) []string {
	t.Helper()
	rows, err := w.s.DB().QueryContext(t.Context(), `SELECT target_name, coalesce(old_value, ''), coalesce(new_value, '')
		FROM admin_history WHERE kind = 'page-saved' AND target_kind = 'page' ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for rows.Next() {
		var name, oldV, newV string
		if err := rows.Scan(&name, &oldV, &newV); err != nil {
			t.Fatal(errors.Join(err, rows.Close()))
		}
		out = append(out, name+":"+oldV+">"+newV)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestSitePageRendersAsUserPost: a page is drawn as a user's post is, by
// the same renderer with the site's embed hosts: no script, a frame from
// an embed host kept, one from any other host gone.
func TestSitePageRendersAsUserPost(t *testing.T) {
	t.Parallel()
	w := newPagesWorld(t, site.ModeMulti)
	ada := w.panelAdmin(t, "ada")
	if err := w.pages.Save(t.Context(), ada, app.PageAbout, frames, 0); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, ok, err := w.pages.Public(t.Context(), app.PageAbout)
	if err != nil || !ok {
		t.Fatalf("Public = %v, %t, %v; want the page", got, ok, err)
	}
	html := got.HTML.String()
	if strings.Contains(html, "<script") || strings.Contains(html, "alert(1)") {
		t.Errorf("the page keeps the script: %s", html)
	}
	if !strings.Contains(html, "https://player.vimeo.com/video/1") || strings.Contains(html, "other.example") {
		t.Errorf("the page's frames are not those of the embed hosts: %s", html)
	}
	if want := []string{"https://player.vimeo.com"}; !slices.Equal(got.FrameOrigins, want) || got.NeedsStyles || got.Updated.IsZero() {
		t.Errorf("the page needs frames %v, styles %t, updated %v; want %v, none", got.FrameOrigins, got.NeedsStyles,
			got.Updated, want)
	}
	embeds, err := w.settings.EmbedHosts(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	post, err := w.blogRenderer.Render(t.Context(), account.PublicID{}, render.Input{
		Text: frames, Trust: render.TrustOf(account.RoleUser), Embeds: embeds,
	})
	if err != nil || post.Body.String() != html {
		t.Errorf("a user's post of the text is drawn as %q, %v; the page as %q", post.Body.String(), err, html)
	}
}

// TestSitePageEmptyIsMissing: a page exists while it has text. Saving no
// text keeps its version, so a stale save is refused; saving none for a
// page with none changes nothing, and each change leaves one entry.
func TestSitePageEmptyIsMissing(t *testing.T) {
	t.Parallel()
	w := newPagesWorld(t, site.ModeMulti)
	ada := w.panelAdmin(t, "ada")
	ctx := t.Context()
	if _, ok, err := w.pages.Public(ctx, app.PagePrivacy); err != nil || ok {
		t.Fatalf("Public of a page never saved = %t, %v; want none", ok, err)
	}
	if err := w.pages.Save(ctx, ada, app.PagePrivacy, " \n", 0); err != nil {
		t.Fatalf("Save of no text: %v", err)
	}
	if err := w.pages.Save(ctx, ada, app.PagePrivacy, "We keep little.", 0); err != nil {
		t.Fatalf("Save: %v", err)
	}
	about, privacy, err := w.pages.Linked(ctx)
	if err != nil || about || !privacy {
		t.Errorf("Linked = %t, %t, %v; want the privacy page alone", about, privacy, err)
	}
	if err := w.pages.Save(ctx, ada, app.PagePrivacy, "", 1); err != nil {
		t.Fatalf("Save of no text over a page: %v", err)
	}
	if _, ok, err := w.pages.Public(ctx, app.PagePrivacy); err != nil || ok {
		t.Errorf("Public after the page was emptied = %t, %v; want none", ok, err)
	}
	if got, err := w.pages.Edit(ctx, ada.Session, app.PagePrivacy); err != nil || got != (app.SitePageText{Version: 2}) {
		t.Errorf("Edit after the page was emptied = %+v, %v; want no text at version 2", got, err)
	}
	if about, privacy, err := w.pages.Linked(ctx); err != nil || about || privacy {
		t.Errorf("Linked after the page was emptied = %t, %t, %v; want none", about, privacy, err)
	}
	// A save based on the version before the page was emptied is stale.
	if err := w.pages.Save(ctx, ada, app.PagePrivacy, "Late", 1); !isConflict(err) {
		t.Errorf("Save on the version before the page was emptied = %v, want *ConflictError", err)
	}
	if err := w.pages.Save(ctx, ada, app.PagePrivacy, "Again", 2); err != nil {
		t.Errorf("Save on the version of the emptied page: %v", err)
	}
	if want := []string{"privacy:>1", "privacy:1>2", "privacy:2>3"}; !slices.Equal(w.pageEntries(t), want) {
		t.Errorf("the history holds %v, want %v", w.pageEntries(t), want)
	}
}

// TestSitePageSingleUserMissing: a single-user site has no About or
// Privacy page, and the panel can't make one.
func TestSitePageSingleUserMissing(t *testing.T) {
	t.Parallel()
	w := newPagesWorld(t, site.ModeSingle)
	ada := w.panelAdmin(t, "ada")
	ctx := t.Context()
	if err := w.pages.Save(ctx, ada, app.PageAbout, "About me", 0); !isNotFound(err) {
		t.Errorf("Save = %v, want *app.NotFoundError", err)
	}
	if _, err := w.pages.Edit(ctx, ada.Session, app.PageAbout); !isNotFound(err) {
		t.Errorf("Edit = %v, want *app.NotFoundError", err)
	}
	if _, err := w.s.DB().ExecContext(ctx, `INSERT INTO site_pages (which, markdown, version, stamp, html, summary,
		display_title, tags, needs_maths, needs_code, needs_styles, signature_hidden, maths_failed, renderer_version,
		rendered_role, updated_at) VALUES ('about', 'x', 1, '', '<p>x</p>', 'x', 'x', '[]', 0, 0, 0, 0, 0, 1, 'user', 0)`); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := w.pages.Public(ctx, app.PageAbout); err != nil || ok {
		t.Errorf("Public = %t, %v; want none, as a multi-user site left it", ok, err)
	}
	if about, privacy, err := w.pages.Linked(ctx); err != nil || about || privacy {
		t.Errorf("Linked = %t, %t, %v; want none", about, privacy, err)
	}
}

// TestSitePageConflict: a save based on an old version is refused, holds
// the text saved since, and changes nothing; an entry holds the versions,
// not the text.
func TestSitePageConflict(t *testing.T) {
	t.Parallel()
	w := newPagesWorld(t, site.ModeMulti)
	ada, bob := w.panelAdmin(t, "ada"), w.panelAdmin(t, "bob")
	ctx := t.Context()
	if err := w.pages.Save(ctx, ada, app.PageAbout, "First", 0); err != nil {
		t.Fatal(err)
	}
	if err := w.pages.Save(ctx, bob, app.PageAbout, "Second", 1); err != nil {
		t.Fatal(err)
	}
	err := w.pages.Save(ctx, ada, app.PageAbout, "Third", 1)
	stale, ok := errors.AsType[*app.SitePageStaleError](err)
	if !isConflict(err) || !ok || stale.Theirs != (app.SitePageText{Markdown: "Second", Version: 2}) {
		t.Fatalf("Save on an old version = %v; want a *ConflictError holding Second at version 2", err)
	}
	got, err := w.pages.Edit(ctx, ada.Session, app.PageAbout)
	if err != nil || got != (app.SitePageText{Markdown: "Second", Version: 2}) {
		t.Errorf("Edit = %+v, %v; want Second at version 2", got, err)
	}
	if want := []string{"about:>1", "about:1>2"}; !slices.Equal(w.pageEntries(t), want) {
		t.Errorf("the history holds %v, want %v", w.pageEntries(t), want)
	}
}

// TestEmbedHostChangeRerenders: a change to the embed hosts draws the
// pages again in its own transaction, so a host taken off the list shows
// in no page's stored HTML, and one put back shows again.
func TestEmbedHostChangeRerenders(t *testing.T) {
	t.Parallel()
	w := newPagesWorld(t, site.ModeMulti)
	ada := w.panelAdmin(t, "ada")
	ctx := t.Context()
	vimeo, err := render.ParseEmbedHost("player.vimeo.com")
	if err != nil {
		t.Fatal(err)
	}
	if err := w.pages.Save(ctx, ada, app.PagePrivacy, frames, 0); err != nil {
		t.Fatal(err)
	}
	stored := func() string {
		var html string
		if err := w.s.DB().QueryRowContext(ctx, `SELECT html FROM site_pages WHERE which = 'privacy'`).Scan(&html); err != nil {
			t.Fatal(err)
		}
		return html
	}
	if _, _, err := w.settings.RemoveEmbedHost(ctx, app.ByOperator{}, w.jobs, vimeo); err != nil {
		t.Fatal(err)
	}
	if html := stored(); strings.Contains(html, "vimeo") {
		t.Errorf("after the host was removed the stored page holds %s", html)
	}
	if got, _, err := w.pages.Public(ctx, app.PagePrivacy); err != nil || len(got.FrameOrigins) != 0 {
		t.Errorf("Public after the host was removed = %v, %v; want no frames", got.FrameOrigins, err)
	}
	if _, _, err := w.settings.AddEmbedHost(ctx, app.ByOperator{}, w.jobs, vimeo); err != nil {
		t.Fatal(err)
	}
	if html := stored(); !strings.Contains(html, "https://player.vimeo.com/video/1") {
		t.Errorf("after the host was added again the stored page holds %s", html)
	}
}

// TestStaleSitePageStoredOnce: a page left stale by a change of the embed
// hosts made without the site's pages, as the command line makes one, is
// stored when its first reader draws it, as the version it was.
func TestStaleSitePageStoredOnce(t *testing.T) {
	t.Parallel()
	w := newPagesWorld(t, site.ModeMulti)
	ctx := t.Context()
	if err := w.pages.Save(ctx, w.panelAdmin(t, "ada"), app.PagePrivacy, frames, 0); err != nil {
		t.Fatal(err)
	}
	cli, err := app.NewSettings(w.s, w.now, slog.New(slog.DiscardHandler), site.ModeMulti, baseURL(t, httpsBase))
	if err != nil {
		t.Fatal(err)
	}
	vimeo, err := render.ParseEmbedHost("player.vimeo.com")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := cli.RemoveEmbedHost(ctx, app.ByOperator{}, w.jobs, vimeo); err != nil {
		t.Fatal(err)
	}
	const held = `SELECT count(*) FROM site_pages WHERE which = 'privacy' AND version = 1 AND html LIKE '%vimeo%'`
	if count(t, w.s, held) != 1 {
		t.Fatal("the page is not stale")
	}
	if got, ok, err := w.pages.Public(ctx, app.PagePrivacy); err != nil || !ok || len(got.FrameOrigins) != 0 {
		t.Errorf("Public = %v, %t, %v; want the page with no frames", got.FrameOrigins, ok, err)
	}
	const fresh = `SELECT count(*) FROM site_pages WHERE which = 'privacy' AND version = 1 AND html NOT LIKE '%vimeo%'`
	if count(t, w.s, fresh) != 1 {
		t.Error("the page drawn again was not stored")
	}
}
