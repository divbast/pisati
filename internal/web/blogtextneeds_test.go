// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"net/http"
	"strings"
	"testing"

	"golang.org/x/net/html"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/web/msg"
)

// TestBlogTextsWidenThePolicy: a blog's signature and description need
// the page's policy widened as a post's text does, for an embed in a safe
// writer's signature and a style in a trusted writer's description, on the
// preview and on the share page; a post that leaves its signature out
// does not widen for it.
func TestBlogTextsWidenThePolicy(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	tess := p.writer("tess", account.RoleTrusted)
	settings := func(bw blogWriter, description, signature string) {
		t.Helper()
		if err := p.blogs.SaveSettings(t.Context(), p.session(bw.cookie), bw.blog.PublicID, app.SettingsForm{
			Title: "A blog", Description: description, Visibility: "unlisted", Format: "blog", Lang: "en",
			Dir: "auto", Zone: "UTC", Signature: signature, Accent: "250", Width: "medium", Scheme: "system", Feed: "full",
		}); err != nil {
			t.Fatalf("SaveSettings: %v", err)
		}
	}
	settings(uma, "", `<iframe src="https://player.vimeo.com/video/1" title="A film"></iframe>`)
	settings(tess, `<span style="color: red">Red</span> notes`, "Signed.")

	vimeo := func(n string) string { return previewCSP(n, "", "", "; frame-src https://player.vimeo.com", "") }
	styles := func(n string) string { return previewCSP(n, "", "", "", "; style-src-attr 'unsafe-inline'") }
	plain := func(n string) string { return previewCSP(n, "", "", "", "") }
	for _, tc := range []struct {
		name   string
		writer blogWriter
		text   string
		csp    func(string) string
		perms  string
	}{
		{"an embed in a safe writer's signature", uma, "A post.", vimeo, delegatedTo("https://player.vimeo.com")},
		{"a post without the signature", uma, "A post.\n\n<!--nosig-->", plain, stagePermissions},
		{"a style in a trusted writer's description", tess, "A post.", styles, stagePermissions},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := p.newPost(tc.writer, edit(tc.text), app.HowSave)
			for _, target := range []struct {
				what    string
				path    string
				cookies []*http.Cookie
			}{
				{"the preview", previewPath(id), []*http.Cookie{tc.writer.cookie}},
				{"the share page", p.share(tc.writer, id), nil},
			} {
				w := p.do(request{target: target.path, cookies: target.cookies})
				wantBlogPage(t, w, target.what)
				if got, want := w.Header().Get("Content-Security-Policy"), tc.csp(nonceOf(t, w)); got != want {
					t.Errorf("%s: Content-Security-Policy =\n%s\nwant\n%s", target.what, got, want)
				}
				if got := w.Header().Values("Permissions-Policy"); len(got) != 1 || got[0] != tc.perms {
					t.Errorf("%s: Permissions-Policy =\n%q\nwant\n%q", target.what, got, tc.perms)
				}
			}
		})
	}
}

// TestAccountBlogStaysAlertsOnlyAnAttempt: the line that says the blog
// named after the account stays is an alert only on the answer to an
// attempt to delete it, not on the page as it loads.
func TestAccountBlogStaysAlertsOnlyAnAttempt(t *testing.T) {
	t.Parallel()

	l := msg.English
	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	target := blogPath(uma.blog.PublicID, "/delete")
	stays := func(doc *html.Node) *html.Node {
		for _, n := range all(doc, "p") {
			if text(n) == msg.AccountBlogStays(l) {
				return n
			}
		}
		t.Fatal("the page does not say the blog stays")
		return nil
	}
	_, doc := p.page(target, http.StatusOK, uma.cookie)
	if role, ok := attr(stays(doc), "role"); ok {
		t.Errorf("on the page as it loads, the line has the role %q, want none", role)
	}
	w := p.deleteBlog(uma.blog.PublicID, "uma", uma.cookie)
	if role, _ := attr(stays(parse(t, w)), "role"); w.Code != http.StatusConflict || role != "alert" {
		t.Errorf("an attempt answers %d, the line's role %q; want 409 and alert", w.Code, role)
	}
}

// TestUntitledPreviewHasAHeading: the preview of a post with no title has
// its one h1 all the same, Untitled, for readers who move by headings,
// hidden from sight, so the page looks as the post does.
func TestUntitledPreviewHasAHeading(t *testing.T) {
	t.Parallel()

	l := msg.English
	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	id := p.newPost(uma, edit("No title here."), app.HowSave)
	_, doc := p.page(previewPath(id), http.StatusOK, uma.cookie)
	h := one(t, all(doc, "h1"), "the preview's heading")
	if text(h) != msg.Untitled(l) || !strings.Contains(attrOr(h, "class"), "visually-hidden") {
		t.Errorf("the heading is %q, class %q; want %q, visually hidden", text(h), attrOr(h, "class"), msg.Untitled(l))
	}
	titled := p.newPost(uma, app.Edit{Title: "A title", Text: "x", Lang: "en"}, app.HowSave)
	_, doc = p.page(previewPath(titled), http.StatusOK, uma.cookie)
	if h := one(t, all(doc, "h1"), "the preview's heading"); text(h) != "A title" ||
		strings.Contains(attrOr(h, "class"), "visually-hidden") {
		t.Errorf("a titled post's heading is %q, class %q", text(h), attrOr(h, "class"))
	}
}
