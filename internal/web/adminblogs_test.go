// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/admin"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/post"
	sitecfg "github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// wandasStanding returns the standing and the reason of the blog wanda,
// as the panel reads them for the session c.
func (p *pisati) wandasStanding(c *http.Cookie) (blog.Standing, string) {
	p.t.Helper()
	n, err := blog.ParseName("wanda")
	if err != nil {
		p.t.Fatal(err)
	}
	v, err := p.panel.Blog(p.t.Context(), p.session(c), n, 0)
	if err != nil {
		p.t.Fatalf("Blog(wanda): %v", err)
	}
	return v.Row.Standing, v.Reason
}

// TestStandingForm: a blog's page offers the standing it is not in, with
// the writer's reason, which may be left out; a reason of more than 500
// characters is refused, saying the limit, the page coming back with what was typed and the
// standing unchanged.
func TestStandingForm(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	olive := p.signIn(p.account("olive", account.RoleOwner), auth.MethodPasskey, firefoxOnMac)
	p.writer("wanda", account.RoleUser)

	_, doc := p.page("/admin/blogs/wanda", http.StatusOK, olive)
	if got := postedForms(doc); len(got) != 1 || got[0] != "/admin/blogs/wanda/standing" {
		t.Fatalf("the blog's page posts to %q, want its standing form alone", got)
	}
	for _, want := range []string{"Hide the blog", "Suspend the blog", "Reason for the writer (optional)"} {
		if !strings.Contains(text(doc), want) {
			t.Errorf("the blog's page does not say %q", want)
		}
	}
	if most, _ := attr(field(t, doc, "reason"), "maxlength"); most != "500" {
		t.Errorf("the reason field takes %q characters, want 500", most)
	}
	if strings.Contains(text(doc), "Make normal again") {
		t.Error("a normal blog's page offers to make it normal")
	}

	w := p.adminPost("/admin/blogs/wanda/standing", "/admin/blogs/wanda",
		url.Values{"standing": {"hidden"}, "reason": {"Spam links"}}, olive)
	wantRedirect(t, w, "/admin/blogs/wanda?done=standing", "hiding with a reason")
	if st, why := p.wandasStanding(olive); st != blog.StandingHidden || why != "Spam links" {
		t.Errorf("standing %v, reason %q, want hidden, Spam links", st, why)
	}
	_, doc = p.page("/admin/blogs/wanda?done=standing", http.StatusOK, olive)
	if !strings.Contains(text(doc), "Make normal again") || !strings.Contains(text(doc), "Reason: Spam links") {
		t.Errorf("a hidden blog's page offers no way back, or does not show its reason:\n%s", text(doc))
	}

	w = p.adminPost("/admin/blogs/wanda/standing", "/admin/blogs/wanda", url.Values{"standing": {"normal"}}, olive)
	wantRedirect(t, w, "/admin/blogs/wanda?done=standing", "lifting with no reason")
	if st, why := p.wandasStanding(olive); st != blog.StandingNormal || why != "" {
		t.Errorf("standing %v, reason %q, want normal, none", st, why)
	}

	long := strings.Repeat("a", 501)
	w = p.adminPost("/admin/blogs/wanda/standing", "/admin/blogs/wanda",
		url.Values{"standing": {"suspended"}, "reason": {long}}, olive)
	if w.Code != http.StatusOK {
		t.Fatalf("a reason of 501 characters = %d, want the page again", w.Code)
	}
	doc = parse(t, w)
	wantAtFault(t, doc, msg.AdminReasonTooLong(msg.English, admin.MaxReason), "reason")
	if v, _ := attr(field(t, doc, "reason"), "value"); v != long {
		t.Errorf("the reason field holds %d characters, want the 501 typed", len(v))
	}
	if st, _ := p.wandasStanding(olive); st != blog.StandingNormal {
		t.Errorf("a refused reason left the blog %v", st)
	}

	for what, form := range map[string]url.Values{
		"a standing that is none": {"standing": {"bogus"}},
		"no standing":             {},
	} {
		if w := p.adminPost("/admin/blogs/wanda/standing", "/admin/blogs/wanda", form, olive); w.Code != http.StatusBadRequest {
			t.Errorf("%s = %d, want 400", what, w.Code)
		}
	}
	w = p.adminPost("/admin/blogs/nobody/standing", "/admin/blogs", url.Values{"standing": {"hidden"}}, olive)
	if w.Code != http.StatusNotFound {
		t.Errorf("a blog that is none = %d, want 404", w.Code)
	}
}

// TestAdminPostPage: an admin reads a published post of a password blog
// with no password, on a page that is not cross-origin isolated, as the
// public page is not; a draft, a post of a private blog and a post named
// under another blog are not found.
func TestAdminPostPage(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	olive := p.signIn(p.account("olive", account.RoleOwner), auth.MethodPasskey, firefoxOnMac)
	locked := p.writer("lola", account.RoleUser)
	p.setBlog(locked, "Lola", func(f *app.SettingsForm) {
		f.Visibility = "password"
		f.Password = phraseFor(locked)
	})
	id := p.publish(locked, "hello", app.Edit{
		Date:  post.NoDate{},
		Title: "Hello", Text: "Rain on the *roof*.\n\n" + `<iframe src="https://player.vimeo.com/video/1"></iframe>` + "\n",
	})
	draft := p.newPost(locked, app.Edit{Date: post.NoDate{}, Title: "Secret", Text: "Not yet.", Lang: "en"}, app.HowSave)
	hidden := p.writer("pia", account.RoleUser)
	p.setBlog(hidden, "Pia", func(f *app.SettingsForm) { f.Visibility = "private" })
	inPrivate := p.publish(hidden, "mine", app.Edit{Date: post.NoDate{}, Title: "Mine", Text: "Private words."})

	w, doc := p.page("/admin/blogs/lola/"+id.String(), http.StatusOK, olive)
	wantCache(t, w, noStore, "a post in the panel")
	if got := w.Header().Get("Cross-Origin-Embedder-Policy"); got != plainPage {
		t.Errorf("Cross-Origin-Embedder-Policy %q, want none: the page shows a post", got)
	}
	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "frame-src https://player.vimeo.com") {
		t.Errorf("the page's policy %q does not allow the post's frame origin", csp)
	}
	if !strings.Contains(text(doc), "Rain on the roof.") || !strings.Contains(text(doc), "Hello") {
		t.Errorf("the page does not show the post:\n%s", text(doc))
	}
	for what, target := range map[string]string{
		"a draft":                 "/admin/blogs/lola/" + draft.String(),
		"a post of a private":     "/admin/blogs/pia/" + inPrivate.String(),
		"a post under a blog not": "/admin/blogs/pia/" + id.String(),
	} {
		if w := p.do(request{target: target, cookies: []*http.Cookie{olive}}); w.Code != http.StatusNotFound {
			t.Errorf("%s = %d, want 404", what, w.Code)
		}
	}
}

// TestUntitledPostNamedInPanel: a post with no title and no words to make
// one from, as one image is, has a name on its blog's page, on a report's
// and on its own.
func TestUntitledPostNamedInPanel(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	olive := p.signIn(p.account("olive", account.RoleOwner), auth.MethodPasskey, firefoxOnMac)
	wanda := p.writer("wanda", account.RoleUser)
	id := p.publish(wanda, "picture", app.Edit{Text: "![](https://example.com/a.png)", Date: post.NoDate{}})
	report := p.report(wanda, "example.social", "", id)
	want := msg.Untitled(msg.English)
	target := "/admin/blogs/wanda/" + id.String()
	for _, from := range []string{"/admin/blogs/wanda", "/admin/reports/" + report.String()} {
		_, doc := p.page(from, http.StatusOK, olive)
		if got := text(one(t, byAttr(doc, "a", "href", target), from+": links to the post")); got != want {
			t.Errorf("%s: the link to the post reads %q, want %q", from, got, want)
		}
	}
	_, doc := p.page(target, http.StatusOK, olive)
	if got := text(one(t, all(doc, "h1"), "headings")); got != want {
		t.Errorf("the post's page is headed %q, want %q", got, want)
	}
	if got := text(one(t, all(doc, "title"), "titles")); !strings.HasPrefix(got, want) {
		t.Errorf("the post's page is titled %q, want it to start with %q", got, want)
	}
}

// TestSingleUserHasNoBlogPages: a single-user site's panel has no list of
// blogs and no blog page, which answer as missing pages do; its reports
// have their page; its search stays, for posts alone: a search of accounts
// or blogs, sent by hand, is not found, and a post it finds opens, with no
// link to a blog page.
func TestSingleUserHasNoBlogPages(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{mode: sitecfg.ModeSingle})
	sol := p.writer("sol", account.RoleOwner)
	c := sol.cookie
	p.indexed(p.publish(sol, "quixotic", app.Edit{Date: post.NoDate{}, Title: "Quixotic", Text: "A quixotic flower."}))
	for _, target := range []string{"/admin/blogs", "/admin/blogs/sol"} {
		if w := p.do(request{target: target, cookies: []*http.Cookie{c}}); w.Code != http.StatusNotFound {
			t.Errorf("%s = %d, want 404", target, w.Code)
		}
	}
	p.page("/admin/reports", http.StatusOK, c)
	_, doc := p.page("/admin/search", http.StatusOK, c)
	if len(byAttr(doc, "a", "href", "/admin/search")) == 0 {
		t.Error("the nav does not link to the search")
	}
	if got := len(byAttr(doc, "input", "type", "radio")); got != 1 || len(byAttr(doc, "input", "value", "posts")) != 1 {
		t.Errorf("the search offers %d choices, want posts alone", got)
	}
	for _, kind := range []string{"accounts", "blogs"} {
		w := p.adminPost("/admin/search", "/admin/search", url.Values{"kind": {kind}, "q": {"sol"}}, c)
		if w.Code != http.StatusNotFound {
			t.Errorf("a search of %s = %d, want 404", kind, w.Code)
		}
	}
	w := p.adminPost("/admin/search", "/admin/search", url.Values{"kind": {"posts"}, "q": {"quixotic"}}, c)
	if w.Code != http.StatusOK {
		t.Fatalf("a search of posts = %d, want 200", w.Code)
	}
	result := one(t, byText(parse(t, w), "a", "Quixotic"), "the result's link")
	href, _ := attr(result, "href")
	_, doc = p.page(href, http.StatusOK, c)
	for _, a := range all(doc, "a") {
		if h, _ := attr(a, "href"); strings.HasPrefix(h, "/admin/blogs") {
			t.Errorf("the post's page links to %q, which is no page here", h)
		}
	}
}
