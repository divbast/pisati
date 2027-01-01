// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	sitecfg "github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// newsletterPath is the address of the newsletter page of bw's blog.
func newsletterPath(bw blogWriter) string {
	return blogPath(bw.blog.PublicID, "/newsletter")
}

// newsletterForm is a form that turns the newsletter on, as the page's
// defaults ask for the rest.
func newsletterForm() url.Values {
	return url.Values{
		"newsletter-on": {"on"}, "newsletter-format": {"html"}, "newsletter-length": {"full"}, "hold": {"10"},
		"postal": {""}, "reply-to": {""},
	}
}

// publicBlog makes the blog of bw public.
func (p *pisati) publicBlog(bw blogWriter) {
	p.t.Helper()
	p.exec(`UPDATE blogs SET visibility = 'public' WHERE id = ?`, int64(bw.blog.ID))
}

// replyToLink gives the blog of bw's reply-to address a confirmation link,
// as the dispatcher does when it sends its message, and returns its path.
func (p *pisati) replyToLink(bw blogWriter) string {
	p.t.Helper()
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		p.t.Fatal(err)
	}
	s := base64.RawURLEncoding.EncodeToString(b)
	tok, ok := auth.ParseToken(s)
	if !ok {
		p.t.Fatalf("%q is no token", s)
	}
	d := tok.Digest()
	p.exec(`UPDATE blog_reply_to SET token = ?, expires_at = ? WHERE blog_id = ?`, d[:],
		p.clock().Add(app.ReplyToLinkLife).UnixMilli(), int64(bw.blog.ID))
	return "/_/reply-to/" + s
}

// TestNewsletterPageSaves: the page shows a new blog's defaults, saves
// what the form sends, and shows it again, saying so; a postal address of
// five lines the browser sent with CRLF is kept.
func TestNewsletterPageSaves(t *testing.T) {
	t.Parallel()
	l := msg.English
	p := newPisati(t, options{mail: true})
	ana := p.writer("ana", account.RoleUser)
	w, doc := p.page(newsletterPath(ana), http.StatusOK, ana.cookie)
	wantWriterPage(t, w, isolatedPage, "the newsletter page")
	if h := text(one(t, all(doc, "h1"), "the heading")); h != msg.NewsletterHeading(l) {
		t.Errorf("the page is headed %q", h)
	}
	if checked(t, doc, "newsletter-on") || !checked(t, doc, "newsletter-format-html") ||
		!checked(t, doc, "newsletter-length-full") || valueOf(t, doc, "hold") != "10" {
		t.Error("a new blog's newsletter page does not show the defaults: off, HTML, whole, 10 minutes")
	}
	if !strings.Contains(text(doc), msg.NewsletterCount(l, 0)) {
		t.Errorf("the page does not say %q", msg.NewsletterCount(l, 0))
	}

	form := newsletterForm()
	form.Set("newsletter-format", "text")
	form.Set("newsletter-length", "excerpt")
	form.Set("hold", "0")
	form.Set("postal", "1 Quay Street\r\nRiverside\r\nA\r\nB\r\nC")
	form.Set("reply-to", "Replies@Example.org")
	w = p.post(newsletterPath(ana), form, ana.cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("POST = %d, want 200", w.Code)
	}
	doc = parse(t, w)
	if !strings.Contains(text(doc), msg.NewsletterSaved(l)) {
		t.Errorf("the answer to a save does not say %q", msg.NewsletterSaved(l))
	}
	if !checked(t, doc, "newsletter-on") || !checked(t, doc, "newsletter-format-text") ||
		!checked(t, doc, "newsletter-length-excerpt") || valueOf(t, doc, "hold") != "0" ||
		valueOf(t, doc, "postal") != "1 Quay Street\nRiverside\nA\nB\nC" || valueOf(t, doc, "reply-to") != "Replies@example.org" {
		t.Errorf("the page after a save does not show what was sent:\n%s", text(doc))
	}
	if !strings.Contains(text(doc), msg.NewsletterReplyToPending(l, "Replies@example.org")) {
		t.Error("the page does not say the reply-to address waits to be confirmed")
	}
	if got := p.outboxKinds(); !slices.Equal(got, []string{"reply-to-confirm"}) {
		t.Errorf("the outbox holds %q, want the reply-to confirmation", got)
	}
	// A form with the box left unticked turns it off.
	off := newsletterForm()
	off.Del("newsletter-on")
	if w := p.post(newsletterPath(ana), off, ana.cookie); w.Code != http.StatusOK || checked(t, parse(t, w), "newsletter-on") {
		t.Errorf("a form with the box unticked = %d, and the page shows it ticked", w.Code)
	}
	if n := p.count(`SELECT mail_on FROM blogs WHERE id = ?`, int64(ana.blog.ID)); n != 0 {
		t.Error("a form with the box unticked left the newsletter on")
	}
	if w := p.post(newsletterPath(ana), form, ana.cookie); w.Code != http.StatusOK {
		t.Fatalf("POST = %d, want 200", w.Code)
	}
	// A reload shows the saved state, with no saved line.
	_, doc = p.page(newsletterPath(ana), http.StatusOK, ana.cookie)
	if strings.Contains(text(doc), msg.NewsletterSaved(l)) || !checked(t, doc, "newsletter-on") {
		t.Error("a later GET says it saved, or does not show the settings")
	}
}

// TestNewsletterPageRefusals: each field the form gets wrong is said so
// beside it, in the approved words, with what was typed kept, and nothing
// is stored.
func TestNewsletterPageRefusals(t *testing.T) {
	t.Parallel()
	l := msg.English
	p := newPisati(t, options{mail: true})
	ana := p.writer("ana", account.RoleUser)
	for _, c := range []struct {
		name, id, value, problem string
	}{
		{"a hold of letters", "hold", "ten", msg.NewsletterHoldInvalid(l)},
		{"a hold past a day", "hold", "1441", msg.NewsletterHoldInvalid(l)},
		{"six lines of postal address", "postal", "1\n2\n3\n4\n5\n6", msg.NewsletterPostalInvalid(l)},
		{"a reply-to that is no address", "reply-to", "not an address", msg.EmailInvalid(l)},
		{"a reply-to that is not ASCII", "reply-to", "ana\u00e9@example.org", msg.NewsletterReplyToASCII(l)},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := p.post(newsletterPath(ana), with(newsletterForm(), c.id, c.value), ana.cookie)
			if w.Code != http.StatusOK {
				t.Fatalf("POST = %d, want 200", w.Code)
			}
			doc := parse(t, w)
			wantAtFault(t, doc, c.problem, c.id)
			if got := valueOf(t, doc, c.id); got != c.value {
				t.Errorf("the field %s shows %q after a refusal, want what was typed, %q", c.id, got, c.value)
			}
			if n := p.count(`SELECT mail_on FROM blogs WHERE id = ?`, int64(ana.blog.ID)); n != 0 {
				t.Error("a refused form turned the newsletter on")
			}
			if there := p.count(`SELECT count(*) FROM blog_reply_to`); there != 0 {
				t.Error("a refused form stored a reply-to address")
			}
		})
	}
	// A choice no page offers is the 400 page.
	for _, c := range []struct{ id, value string }{{"newsletter-format", "pdf"}, {"newsletter-length", "half"}} {
		if w := p.post(newsletterPath(ana), with(newsletterForm(), c.id, c.value), ana.cookie); w.Code != http.StatusBadRequest {
			t.Errorf("POST with %s %q = %d, want 400", c.id, c.value, w.Code)
		}
	}
}

// TestNewsletterPausedLines: the page says, in the approved words, why a
// blog that is on offers nothing, a suspended one's among them, and what
// it does when it is only paused: the subscribers it keeps, counted.
func TestNewsletterPausedLines(t *testing.T) {
	t.Parallel()
	l := msg.English
	p := newPisati(t, options{mail: true})
	ana := p.writer("ana", account.RoleUser)
	shows := func(what string, want ...string) {
		t.Helper()
		_, doc := p.page(newsletterPath(ana), http.StatusOK, ana.cookie)
		got := text(doc)
		for _, line := range []string{
			msg.NewsletterPausedSite(l), msg.NewsletterPausedVisibility(l), msg.NewsletterPausedOff(l), msg.BlogSuspended(l),
		} {
			if has := strings.Contains(got, line); has != slices.Contains(want, line) {
				t.Errorf("%s: the page says %q: %t, want %t", what, line, has, !has)
			}
		}
	}
	shows("an unlisted blog, off", msg.NewsletterPausedVisibility(l))
	p.publicBlog(ana)
	shows("a public blog, off", msg.NewsletterPausedOff(l))
	if w := p.post(newsletterPath(ana), newsletterForm(), ana.cookie); w.Code != http.StatusOK {
		t.Fatalf("POST = %d", w.Code)
	}
	shows("a public blog, on")
	p.changeSite(func(s *sitecfg.Settings) { s.Subscriptions = sitecfg.Off })
	shows("the site's switch off", msg.NewsletterPausedSite(l))
	p.changeSite(func(s *sitecfg.Settings) { s.Subscriptions = sitecfg.On })
	p.exec(`UPDATE blogs SET standing = 'suspended' WHERE id = ?`, int64(ana.blog.ID))
	shows("a suspended blog", msg.BlogSuspended(l))
}

// TestNewsletterCountPage: the page counts the confirmed subscribers.
func TestNewsletterCountPage(t *testing.T) {
	t.Parallel()
	l := msg.English
	p := newPisati(t, options{mail: true})
	ana := p.writer("ana", account.RoleUser)
	bea := p.writer("bea", account.RoleUser)
	p.exec(`INSERT INTO subscribers (public_id, blog_id, user_id, nonce, created_at, confirmed_at) VALUES (?, ?, ?, ?, 1, 1)`,
		"aaaaaaaaaaaaaaaaaaaaaaaaaa", int64(ana.blog.ID), int64(bea.acct.ID), make([]byte, 16))
	_, doc := p.page(newsletterPath(ana), http.StatusOK, ana.cookie)
	if !strings.Contains(text(doc), msg.NewsletterCount(l, 1)) {
		t.Errorf("the page does not say %q:\n%s", msg.NewsletterCount(l, 1), text(doc))
	}
}

// TestNewsletterMembersOnlyLine: on a members-only site, the page says
// that only its members can subscribe, each with their own address.
func TestNewsletterMembersOnlyLine(t *testing.T) {
	t.Parallel()
	l := msg.English
	p := newPisati(t, options{mail: true})
	ana := p.writer("ana", account.RoleUser)
	_, doc := p.page(newsletterPath(ana), http.StatusOK, ana.cookie)
	if strings.Contains(text(doc), msg.NewsletterMembersOnly(l)) {
		t.Error("an open site's page says it is for members only")
	}
	p.changeSite(func(s *sitecfg.Settings) { s.MembersOnly = sitecfg.On })
	_, doc = p.page(newsletterPath(ana), http.StatusOK, ana.cookie)
	if !strings.Contains(text(doc), msg.NewsletterMembersOnly(l)) {
		t.Error("a members-only site's page does not say so")
	}
}

// TestNewsletterHiddenWhenMailOff: with mail off the page and its form
// are 404, and no page links to it.
func TestNewsletterHiddenWhenMailOff(t *testing.T) {
	t.Parallel()
	for _, mailOn := range []bool{false, true} {
		p := newPisati(t, options{mail: mailOn})
		ana := p.writer("ana", account.RoleUser)
		link := newsletterPath(ana)
		_, blogs := p.page("/blogs", http.StatusOK, ana.cookie)
		_, settings := p.page(blogPath(ana.blog.PublicID, "/settings"), http.StatusOK, ana.cookie)
		linked := slices.Contains(hrefs(blogs), link) && slices.Contains(hrefs(settings), link)
		unlinked := !slices.Contains(hrefs(blogs), link) && !slices.Contains(hrefs(settings), link)
		if mailOn && !linked || !mailOn && !unlinked {
			t.Errorf("mail %t: the blogs list links to the newsletter page: %t, the settings: %t", mailOn,
				slices.Contains(hrefs(blogs), link), slices.Contains(hrefs(settings), link))
		}
		want := http.StatusNotFound
		if mailOn {
			want = http.StatusOK
		}
		if w := p.do(request{target: link, cookies: []*http.Cookie{ana.cookie}}); w.Code != want {
			t.Errorf("mail %t: GET the page = %d, want %d", mailOn, w.Code, want)
		}
		if w := p.post(link, newsletterForm(), ana.cookie); w.Code != want {
			t.Errorf("mail %t: POST the form = %d, want %d", mailOn, w.Code, want)
		}
		if !mailOn {
			if n := p.count(`SELECT mail_on FROM blogs WHERE id = ?`, int64(ana.blog.ID)); n != 0 {
				t.Error("a form posted with mail off turned the newsletter on")
			}
		}
	}
}

// TestNewsletterOfAnotherAccountIsMissing: another account's blog, and
// none, answer the same 404 page, and the form changes nothing.
func TestNewsletterOfAnotherAccountIsMissing(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{mail: true})
	ana := p.writer("ana", account.RoleUser)
	bob := p.writer("bob", account.RoleUser)
	other := blogWriter{acct: ana.acct, cookie: bob.cookie, blog: ana.blog}
	for _, target := range []string{newsletterPath(ana), blogPath(randomPublicID(t), "/newsletter"), "/blogs/nope/newsletter"} {
		if w := p.do(request{target: target, cookies: []*http.Cookie{other.cookie}}); w.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", target, w.Code)
		}
		if w := p.post(target, newsletterForm(), other.cookie); w.Code != http.StatusNotFound {
			t.Errorf("POST %s = %d, want 404", target, w.Code)
		}
	}
	if n := p.count(`SELECT mail_on FROM blogs WHERE id = ?`, int64(ana.blog.ID)); n != 0 {
		t.Error("another account turned the newsletter on")
	}
	if w := p.do(request{target: newsletterPath(ana)}); w.Code != http.StatusSeeOther {
		t.Errorf("GET with no session = %d, want a redirect to sign in", w.Code)
	}
}

// TestReplyToPage: the page of the link shows the address and the blog and
// changes nothing; its button confirms the address, once; a link that does
// not work says so, with the same page, status 200, whatever the reason.
func TestReplyToPage(t *testing.T) {
	t.Parallel()
	l := msg.English
	p := newPisati(t, options{mail: true})
	ana := p.writer("ana", account.RoleUser)
	form := newsletterForm()
	form.Set("reply-to", "replies@example.org")
	if w := p.post(newsletterPath(ana), form, ana.cookie); w.Code != http.StatusOK {
		t.Fatalf("POST = %d", w.Code)
	}
	link := p.replyToLink(ana)
	before := p.snapshot()
	for _, req := range []request{
		{target: link},
		{method: http.MethodHead, target: link},
		{target: link, header: map[string]string{"Sec-Purpose": "prefetch"}},
	} {
		w := p.do(req)
		if w.Code != http.StatusOK {
			t.Fatalf("%s %s = %d, want 200", req.method, req.target, w.Code)
		}
		if w.Header().Get("Referrer-Policy") != "no-referrer" {
			t.Errorf("the link's page is sent with Referrer-Policy %q, want no-referrer", w.Header().Get("Referrer-Policy"))
		}
	}
	_, doc := p.page(link, http.StatusOK)
	got := text(doc)
	if !strings.Contains(got, msg.ReplyToConfirmTitle(l)) || !strings.Contains(got, msg.ReplyToConfirmBody(l, "replies@example.org", "ana")) {
		t.Errorf("the link's page does not ask to use the address for the blog:\n%s", got)
	}
	if after := p.snapshot(); after != before {
		t.Error("showing the link's page changed the database")
	}

	w := p.post(link, url.Values{})
	if w.Code != http.StatusOK || !strings.Contains(text(parse(t, w)), msg.ReplyToConfirmed(l, "replies@example.org")) {
		t.Fatalf("POST of the link = %d, %q; want 200 and the address confirmed", w.Code, text(parse(t, w)))
	}
	_, page := p.page(newsletterPath(ana), http.StatusOK, ana.cookie)
	if valueOf(t, page, "reply-to") != "replies@example.org" || strings.Contains(text(page), msg.NewsletterReplyToPending(l, "replies@example.org")) {
		t.Error("the newsletter page does not show the address as confirmed")
	}

	// A used link, a wrong one and a malformed one are the same page.
	gone := p.do(request{target: link})
	for _, target := range []string{"/_/reply-to/" + strings.Repeat("A", 43), "/_/reply-to/short"} {
		if w := p.do(request{target: target}); w.Code != http.StatusOK || unNonced(w).Body.String() != unNonced(gone).Body.String() {
			t.Errorf("GET %s = %d, and a page that differs from a used link's", target, w.Code)
		}
	}
	if gone.Code != http.StatusOK || !strings.Contains(text(parse(t, gone)), msg.LinkGoneTitle(l)) {
		t.Errorf("a used link does not say it no longer works: %d", gone.Code)
	}
	if w := p.post(link, url.Values{}); w.Code != http.StatusOK || !strings.Contains(text(parse(t, w)), msg.LinkGoneTitle(l)) {
		t.Errorf("a second POST = %d, want the page that says the link no longer works", w.Code)
	}
}

// TestReplyToPageWithMailOff: the link's page is there with mail off, and
// says it no longer works.
func TestReplyToPageWithMailOff(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	target := "/_/reply-to/" + strings.Repeat("A", 43)
	for _, w := range []*httptest.ResponseRecorder{p.do(request{target: target}), p.post(target, url.Values{})} {
		if w.Code != http.StatusOK || !strings.Contains(text(parse(t, w)), msg.LinkGoneTitle(msg.English)) {
			t.Errorf("the link's page with mail off = %d, want 200 and the page that says it no longer works", w.Code)
		}
	}
}
