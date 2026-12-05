// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/account"
	sitecfg "github.com/divbast/pisati/internal/core/site"
	"github.com/divbast/pisati/internal/web/msg"
)

// readerOn turns the reader on.
func (p *pisati) readerOn() {
	p.t.Helper()
	p.changeSite(func(s *sitecfg.Settings) { s.Reader = sitecfg.On })
}

// chorusOn turns Chorus on, which needs the reader.
func (p *pisati) chorusOn() {
	p.t.Helper()
	p.changeSite(func(s *sitecfg.Settings) { s.Reader, s.Chorus = sitecfg.On, sitecfg.On })
}

// linkByText returns the first link under n whose text is label, and whether
// there is one.
func linkByText(n *html.Node, label string) (string, bool) {
	for _, a := range all(n, "a") {
		if strings.TrimSpace(text(a)) == label {
			return attrOr(a, "href"), true
		}
	}
	return "", false
}

func TestLandingPage(t *testing.T) {
	t.Parallel()

	en := msg.English
	p := newPisati(t, options{})
	desc, err := sitecfg.ParseDescription("Notes <b>from</b> the river.")
	if err != nil {
		t.Fatal(err)
	}
	p.changeSite(func(s *sitecfg.Settings) { s.Name, s.Description = siteName(t, "Riverside Notes"), desc })
	for _, tt := range []struct {
		name           string
		signup         account.SignupMode
		reader         bool
		wantUp, wantRd bool
	}{
		{"closed, reader off", account.SignupClosed, false, false, false},
		{"approval, reader off", account.SignupApproval, false, true, false},
		{"open, reader on", account.SignupOpen, true, true, true},
		{"closed, reader on", account.SignupClosed, true, false, true},
	} {
		p.mode(tt.signup, account.InvitesByAdmins)
		p.changeSite(func(s *sitecfg.Settings) {
			s.Reader = sitecfg.Off
			if tt.reader {
				s.Reader = sitecfg.On
			}
		})
		w, doc := p.page("/", http.StatusOK)
		wantCache(t, w, "public, max-age=300", tt.name)
		wantNoScript(t, w, tt.name)
		if got := text(one(t, all(doc, "h1"), "h1")); got != "Riverside Notes" {
			t.Errorf("%s: the h1 is %q, want the site's name", tt.name, got)
		}
		if !strings.Contains(w.Body.String(), "Notes &lt;b&gt;from&lt;/b&gt; the river.") {
			t.Errorf("%s: the description is not shown as escaped text:\n%s", tt.name, w.Body.String())
		}
		if got, ok := linkByText(doc, msg.LandingSignIn(en)); !ok || got != "/login" {
			t.Errorf("%s: sign-in link %q, %t, want /login", tt.name, got, ok)
		}
		if got, ok := linkByText(doc, msg.LandingSignUp(en)); ok != tt.wantUp || (ok && got != "/signup") {
			t.Errorf("%s: sign-up link %q, %t, want one: %t", tt.name, got, ok, tt.wantUp)
		}
		if got, ok := linkByText(doc, msg.LandingReader(en)); ok != tt.wantRd || (ok && got != "/read") {
			t.Errorf("%s: reader link %q, %t, want one: %t", tt.name, got, ok, tt.wantRd)
		}
	}
}

// publishedReader returns a reader site with Uma's and Bob's public
// posts.
func publishedReader(t *testing.T, o options) (*pisati, blogWriter, blogWriter) {
	t.Helper()
	p := newPisati(t, o)
	uma := p.writer("uma", account.RoleUser)
	p.setBlog(uma, "Uma's notes", nil)
	p.publish(uma, "hello", app.Edit{Title: "Hello", Text: "About #rain. Use &lt;b&gt;x&lt;/b&gt; here.", Date: "2026-01-02T10:00"})
	bob := p.writer("bob", account.RoleUser)
	p.setBlog(bob, "Bob's log", nil)
	p.publish(bob, "dry", app.Edit{Title: "Dry", Text: "Sunny days.", Date: "2026-01-03T10:00"})
	return p, uma, bob
}

func TestChorusPutsTheReaderAtRoot(t *testing.T) {
	t.Parallel()

	p, _, _ := publishedReader(t, options{})
	p.chorusOn()
	w, doc := p.page("/", http.StatusOK)
	wantNoScript(t, w, "the reader at /")
	if got := text(one(t, all(doc, "h1"), "h1")); got != msg.ReaderTitle(msg.English) {
		t.Errorf("the h1 is %q, want the reader's", got)
	}
	if got := len(all(one(t, all(doc, "ol"), "the list"), "li")); got != 2 {
		t.Errorf("%d entries, want 2", got)
	}
	if _, ok := linkByText(doc, msg.LandingSignIn(msg.English)); !ok {
		t.Error("no sign-in link in the site bar")
	}
	if c := byAttr(doc, "link", "rel", "canonical"); len(c) != 1 || attrOr(c[0], "href") != origin+"/" {
		t.Errorf("canonical links %d, want one to %s/", len(c), origin)
	}
}

func TestReadRedirectsHomeInChorus(t *testing.T) {
	t.Parallel()

	p, _, _ := publishedReader(t, options{})
	p.readerOn()
	p.page("/read", http.StatusOK)
	p.chorusOn()
	wantMovedTo(t, p, "/read", http.StatusSeeOther, "/")
	// Its later pages and tags stay where they are.
	p.page("/read/tag/rain", http.StatusOK)
}

func TestReaderShowsSummariesAsText(t *testing.T) {
	t.Parallel()

	p, _, _ := publishedReader(t, options{})
	p.readerOn()
	w, doc := p.page("/read", http.StatusOK)
	if strings.Contains(w.Body.String(), "<b>") || len(all(doc, "b")) != 0 {
		t.Errorf("a summary was drawn as HTML:\n%s", w.Body.String())
	}
	if !strings.Contains(text(doc), "<b>x</b>") {
		t.Errorf("the summary does not show <b>x</b> as text:\n%s", text(doc))
	}
	csp := w.Header().Get("Content-Security-Policy")
	for _, bad := range []string{"img-src https:", "frame-src", "'unsafe-inline'", "nonce-"} {
		if strings.Contains(csp, bad) {
			t.Errorf("the policy %q holds %q", csp, bad)
		}
	}
	for _, n := range all(doc, "*") {
		if _, ok := attr(n, "style"); ok {
			t.Errorf("a %s has a style attribute", n.Data)
		}
	}
	wantNoScript(t, w, "the reader")
}

func TestReaderEntryShape(t *testing.T) {
	t.Parallel()

	p, _, _ := publishedReader(t, options{})
	p.readerOn()
	_, doc := p.page("/read", http.StatusOK)
	items := all(one(t, all(doc, "ol"), "the list"), "li")
	if len(items) != 2 {
		t.Fatalf("%d entries, want 2", len(items))
	}
	// Newest first: Bob's.
	first := items[0]
	for _, want := range []struct{ label, href string }{
		{"Dry", "/bob/dry"}, {msg.ReaderIn(msg.English, "Bob's log"), "/bob/"},
	} {
		if got, ok := linkByText(first, want.label); !ok || got != want.href {
			t.Errorf("link %q is %q, %t, want %q", want.label, got, ok, want.href)
		}
	}
	if !strings.Contains(text(first), msg.ReaderIn(msg.English, "Bob's log")) {
		t.Errorf("the entry does not say %q: %s", msg.ReaderIn(msg.English, "Bob's log"), text(first))
	}
	if len(all(first, "time")) != 1 {
		t.Errorf("the entry has %d dates, want 1", len(all(first, "time")))
	}
	if attrOr(first, "lang") != "en" || attrOr(first, "dir") != "auto" {
		t.Errorf("the entry's lang %q and dir %q, want en and auto", attrOr(first, "lang"), attrOr(first, "dir"))
	}
	form := one(t, byAttr(doc, "form", "role", "search"), "the search form")
	if attrOr(form, "method") != "get" || attrOr(form, "action") != "/read/search" {
		t.Errorf("the search form is %q %q, want get /read/search", attrOr(form, "method"), attrOr(form, "action"))
	}
	if len(all(doc, "link")) == 0 {
		t.Fatal("no link elements")
	}
	feeds := byAttr(doc, "link", "rel", "alternate")
	if len(feeds) != 2 || attrOr(feeds[0], "href") != origin+"/read/feed/atom" || attrOr(feeds[1], "href") != origin+"/read/feed/rss" {
		t.Errorf("%d feed links, want the reader's two", len(feeds))
	}
	if !strings.Contains(attrOr(feeds[0], "title"), msg.ReaderFeedTitle(msg.English, msg.SiteName(msg.English))) {
		t.Errorf("the feed link is titled %q", attrOr(feeds[0], "title"))
	}
	if c := byAttr(doc, "link", "rel", "canonical"); len(c) != 1 || attrOr(c[0], "href") != origin+"/read" {
		t.Errorf("canonical links want one to /read")
	}
	if m := byAttr(doc, "meta", "property", "og:title"); len(m) != 1 {
		t.Errorf("%d card titles, want 1", len(m))
	}
}

func TestReaderEntryNamesItsWriterOnlyInChorus(t *testing.T) {
	t.Parallel()

	p, _, _ := publishedReader(t, options{})
	p.readerOn()
	by := msg.ReaderBy(msg.English, "bob")
	_, doc := p.page("/read", http.StatusOK)
	if strings.Contains(text(doc), by) {
		t.Errorf("the reader says %q with Chorus off", by)
	}
	p.chorusOn()
	_, doc = p.page("/", http.StatusOK)
	if !strings.Contains(text(doc), by) || !strings.Contains(text(doc), msg.ReaderBy(msg.English, "uma")) {
		t.Errorf("Chorus does not name each writer:\n%s", text(doc))
	}
}

func TestReaderTagPage(t *testing.T) {
	t.Parallel()

	p, _, _ := publishedReader(t, options{})
	p.readerOn()
	_, doc := p.page("/read/tag/rain", http.StatusOK)
	if got := text(one(t, all(doc, "h1"), "h1")); got != msg.ReaderTagHeading(msg.English, "rain") {
		t.Errorf("the h1 is %q", got)
	}
	if got := len(all(one(t, all(doc, "ol"), "the list"), "li")); got != 1 {
		t.Errorf("%d entries tagged rain, want 1", got)
	}
	p.page("/read/tag/nothing", http.StatusNotFound)
	p.page("/read/page/2", http.StatusNotFound)
	p.page("/read/page/51", http.StatusNotFound)
}

func TestReaderEmptySaysSo(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	p.readerOn()
	_, doc := p.page("/read", http.StatusOK)
	if !strings.Contains(text(doc), msg.ReaderEmpty(msg.English)) || len(all(doc, "ol")) != 0 {
		t.Errorf("the empty reader says:\n%s", text(doc))
	}
}

func TestReaderOffIs404(t *testing.T) {
	t.Parallel()

	p, _, _ := publishedReader(t, options{})
	p.page("/read", http.StatusNotFound)
	p.page("/read/tag/rain", http.StatusNotFound)
	single := newPisati(t, options{mode: sitecfg.ModeSingle})
	single.page("/read", http.StatusNotFound)
}

func TestReaderOnAMembersOnlySite(t *testing.T) {
	t.Parallel()

	p, _, _ := publishedReader(t, options{})
	p.readerOn()
	p.changeSite(func(s *sitecfg.Settings) { s.MembersOnly = sitecfg.On })
	for _, target := range []string{"/read", "/read/tag/rain", "/read/page/2", "/read/tag/nothing"} {
		w := wantMovedTo(t, p, target, http.StatusSeeOther, "/login?next="+url.QueryEscape(target))
		wantCache(t, w, noStore, target)
	}
	// With Chorus on, /read and / both send a stranger to sign in.
	p.chorusOn()
	for _, target := range []string{"/", "/read"} {
		w := wantMovedTo(t, p, target, http.StatusSeeOther, "/login?next="+url.QueryEscape(target))
		wantCache(t, w, noStore, target+" in Chorus")
	}
	cleo := p.writer("cleo", account.RoleUser)
	wantMovedTo(t, p, "/read", http.StatusSeeOther, "/", cleo.cookie)
	w, _ := p.page("/", http.StatusOK, cleo.cookie)
	wantCache(t, w, noStore, "a member's reader")
	if got := w.Header().Get("X-Robots-Tag"); got != "noindex, nofollow" {
		t.Errorf("X-Robots-Tag %q, want it hidden", got)
	}
}

func TestLandingOnAMembersOnlySite(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	p.changeSite(func(s *sitecfg.Settings) { s.MembersOnly = sitecfg.On })
	w := wantMovedTo(t, p, "/", http.StatusSeeOther, "/login?next="+url.QueryEscape("/"))
	wantCache(t, w, noStore, "/")
	cleo := p.writer("cleo", account.RoleUser)
	w, _ = p.page("/", http.StatusOK, cleo.cookie)
	wantCache(t, w, noStore, "a member's landing page")
	if got := w.Header().Get("X-Robots-Tag"); got != "noindex, nofollow" {
		t.Errorf("X-Robots-Tag %q, want it hidden", got)
	}
}

func TestReaderLinksNoBlogStylesheet(t *testing.T) {
	t.Parallel()

	p, _, _ := publishedReader(t, options{})
	p.chorusOn()
	for _, target := range []string{"/", "/read/tag/rain"} {
		_, doc := p.page(target, http.StatusOK)
		if href, ok := cssLink(doc); ok {
			t.Errorf("%s links the blog stylesheet %s", target, href)
		}
		if len(classed(doc, "blog-frame")) != 0 {
			t.Errorf("%s has a blog frame", target)
		}
	}
}

func TestSiteBarOnBlogPagesInChorus(t *testing.T) {
	t.Parallel()

	p, _, _ := publishedReader(t, options{})
	for _, target := range []string{"/uma/", "/uma/hello", "/uma/tag/rain", "/uma/archive"} {
		if _, ok := p.siteBar(t, target); ok {
			t.Errorf("%s has a site bar with Chorus off", target)
		}
	}
	p.chorusOn()
	for _, target := range []string{"/uma/", "/uma/hello", "/uma/tag/rain", "/uma/archive"} {
		bar, ok := p.siteBar(t, target)
		if !ok {
			t.Errorf("%s has no site bar in Chorus", target)
			continue
		}
		if insideFrame(bar) {
			t.Errorf("%s: the site bar is inside the blog's frame", target)
		}
	}
}

// TestLandingOffersNoSignUpInSingleMode: in single mode the site has one
// account, so no sign-up is offered whatever the stored mode is.
func TestLandingOffersNoSignUpInSingleMode(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{mode: sitecfg.ModeSingle})
	p.mode(account.SignupOpen, account.InvitesByAdmins)
	_, doc := p.page("/", http.StatusOK)
	if _, ok := linkByText(doc, msg.LandingSignUp(msg.English)); ok {
		t.Error("the landing page offers sign-up in single mode")
	}
	if _, ok := linkByText(doc, msg.LandingSignIn(msg.English)); !ok {
		t.Error("the landing page offers no sign-in in single mode")
	}
}

// TestLandingSignedIn: a signed-in visitor is offered neither sign-in nor
// sign-up, but still the reader.
func TestLandingSignedIn(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	p.mode(account.SignupOpen, account.InvitesByAdmins)
	p.readerOn()
	cleo := p.writer("cleo", account.RoleUser)
	_, doc := p.page("/", http.StatusOK, cleo.cookie)
	for _, label := range []string{msg.LandingSignIn(msg.English), msg.LandingSignUp(msg.English)} {
		if _, ok := linkByText(doc, label); ok {
			t.Errorf("a signed-in visitor is offered %q", label)
		}
	}
	if _, ok := linkByText(doc, msg.LandingReader(msg.English)); !ok {
		t.Error("a signed-in visitor is not offered the reader")
	}
}

// TestLandingHasNoEmptyList: with no link to offer, the page has no list.
func TestLandingHasNoEmptyList(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	cleo := p.writer("cleo", account.RoleUser)
	_, doc := p.page("/", http.StatusOK, cleo.cookie)
	if n := len(all(doc, "ul")); n != 0 {
		t.Errorf("%d lists on a landing page with no link, want none", n)
	}
}

// TestChorusSecondPageLinksBackToRoot: in Chorus the "Newer posts" link
// of the reader's second page is the root, not /read.
func TestChorusSecondPageLinksBackToRoot(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	p.setBlog(uma, "Uma", nil)
	for i := range 21 {
		slug := "post-" + string(rune('a'+i))
		p.publish(uma, slug, app.Edit{Title: slug, Text: "Words."})
	}
	p.chorusOn()
	_, doc := p.page("/read/page/2", http.StatusOK)
	got, ok := linkByText(doc, msg.NewerPosts(msg.English))
	if !ok || got != "/" {
		t.Errorf("the newer link is %q, %t, want /", got, ok)
	}
	_, doc = p.page("/", http.StatusOK)
	if got, ok := linkByText(doc, msg.OlderPosts(msg.English)); !ok || got != "/read/page/2" {
		t.Errorf("the older link is %q, %t, want /read/page/2", got, ok)
	}
}

// TestReaderLastModifiedMovesOnPublish: a new post moves the reader's
// Last-Modified forward.
func TestReaderLastModifiedMovesOnPublish(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	clock := newTestClock(start)
	p := newPisati(t, options{clock: clock.now})
	uma := p.writer("uma", account.RoleUser)
	p.setBlog(uma, "Uma", nil)
	p.readerOn()
	w, _ := p.page("/read", http.StatusOK)
	if got := w.Header().Get("Last-Modified"); got != start.Format(http.TimeFormat) {
		t.Errorf("Last-Modified %q, want %q", got, start.Format(http.TimeFormat))
	}
	later := start.Add(time.Minute)
	clock.set(later)
	p.publish(uma, "hello", app.Edit{Title: "Hello", Text: "Words."})
	w, _ = p.page("/read", http.StatusOK)
	if got := w.Header().Get("Last-Modified"); got != later.Format(http.TimeFormat) {
		t.Errorf("after a publish Last-Modified %q, want %q", got, later.Format(http.TimeFormat))
	}
}

// TestLandingLastModifiedFollowsSignUpMode: the landing page, which
// offers sign-up by the stored mode, is last changed when the mode is.
func TestLandingLastModifiedFollowsSignUpMode(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	clock := newTestClock(start)
	p := newPisati(t, options{clock: clock.now})
	p.changeSite(func(*sitecfg.Settings) {})
	later := start.Add(3 * time.Hour)
	clock.set(later)
	p.mode(account.SignupOpen, account.InvitesByAdmins)
	w, _ := p.page("/", http.StatusOK)
	if got := w.Header().Get("Last-Modified"); got != later.Format(http.TimeFormat) {
		t.Errorf("Last-Modified %q after the sign-up mode changed, want %q", got, later.Format(http.TimeFormat))
	}
}

// TestSignUpPagesAreClosedInSingleMode: in single mode the sign-in page
// links no sign-up, the sign-up page reads as closed and an invite's page
// as one that does not work.
func TestSignUpPagesAreClosedInSingleMode(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{mode: sitecfg.ModeSingle})
	p.mode(account.SignupOpen, account.InvitesByAdmins)
	_, tok, err := p.invites.Make(t.Context(), &app.MakerOperator{}, app.InviteSpec{Uses: 1})
	if err != nil {
		t.Fatal(err)
	}
	_, doc := p.page("/login", http.StatusOK)
	if len(byAttr(doc, "a", "href", "/signup")) != 0 {
		t.Error("the sign-in page links the sign-up page in single mode")
	}
	_, doc = p.page("/signup", http.StatusOK)
	if len(all(mainOf(t, doc), "form")) != 0 || !strings.Contains(text(doc), msg.SignupClosed(msg.English)) {
		t.Errorf("the sign-up page is not the closed one:\n%s", text(doc))
	}
	_, doc = p.page("/invite/"+tok.Reveal(), http.StatusNotFound)
	if !strings.Contains(text(doc), msg.InviteDead(msg.English)) {
		t.Errorf("the invite's page is not the dead one:\n%s", text(doc))
	}
	w := p.postFrom(newAddress(), "/invite/"+tok.Reveal(), signupFields("una", ""))
	if w.Code != http.StatusNotFound {
		t.Errorf("POST of the invite = %d, want 404", w.Code)
	}
}

// TestUnreadableSiteSettingsAreNotDecidedByDefaults: when the site's
// settings cannot be read, the landing page and the reader answer the
// error page, kept by no cache, and never decide who may read by the
// defaults.
func TestUnreadableSiteSettingsAreNotDecidedByDefaults(t *testing.T) {
	t.Parallel()

	p, _, _ := publishedReader(t, options{})
	p.chorusOn()
	p.exec(hide("site_settings"))
	for _, target := range []string{"/", "/read"} {
		w := p.do(request{target: target})
		if w.Code != http.StatusInternalServerError {
			t.Errorf("GET %s = %d, want 500", target, w.Code)
		}
		wantCache(t, w, noStore, target)
	}
}
