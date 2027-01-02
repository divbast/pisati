// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// emailPath is the address of the email page of the post id, with rest
// after it.
func emailPath(id account.PublicID, rest string) string {
	return "/posts/" + id.String() + "/email" + rest
}

// offerNewsletter makes bw's blog public, with its newsletter on.
func (p *pisati) offerNewsletter(bw blogWriter) {
	p.t.Helper()
	p.exec(`UPDATE blogs SET visibility = 'public', mail_on = 1 WHERE id = ?`, int64(bw.blog.ID))
}

// TestPostEmailPage: the page of a post just published says when its
// newsletter goes, offers the box that stops it and the button that sends
// a test; the box saves, and the page then shows it ticked; it is the
// writer's alone, for a post alone.
func TestPostEmailPage(t *testing.T) {
	t.Parallel()
	l := msg.English
	p := newPisati(t, options{mail: true})
	ana := p.writer("ana", account.RoleUser)
	bob := p.writer("bob", account.RoleUser)
	p.giveAddress(ana.acct, "ana@example.org")
	p.offerNewsletter(ana)
	id := p.publish(ana, "hello", app.Edit{Date: post.NoDate{}, Title: "Hello", Text: "A post."})
	w, doc := p.page(emailPath(id, ""), http.StatusOK, ana.cookie)
	wantWriterPage(t, w, isolatedPage, "the email page")
	if h := text(one(t, all(doc, "h1"), "the heading")); h != msg.PostEmailTitle(l, "Hello") {
		t.Errorf("the page is headed %q, want %q", h, msg.PostEmailTitle(l, "Hello"))
	}
	if !strings.Contains(text(doc), strings.TrimSuffix(msg.PostEmailWaiting(l, "X"), "X.")) {
		t.Errorf("the page does not say when the newsletter goes:\n%s", text(doc))
	}
	if checked(t, doc, "skip") {
		t.Error("the box that stops the newsletter is ticked on a new post")
	}
	form := url.Values{"skip": {"on"}}
	w = p.post(emailPath(id, "/skip"), form, ana.cookie)
	wantRedirect(t, w, emailPath(id, ""), "the box saved")
	if _, doc = p.page(emailPath(id, ""), http.StatusOK, ana.cookie); !checked(t, doc, "skip") {
		t.Error("the page shows the box unticked after it was saved ticked")
	}
	p.post(emailPath(id, "/skip"), url.Values{}, ana.cookie)
	if _, doc = p.page(emailPath(id, ""), http.StatusOK, ana.cookie); checked(t, doc, "skip") {
		t.Error("the page shows the box ticked after it was saved unticked")
	}
	if w := p.post(emailPath(id, "/skip"), url.Values{"skip": {"yes"}}, ana.cookie); w.Code != http.StatusBadRequest {
		t.Errorf("a box that sends yes = %d, want 400", w.Code)
	}

	page := edit("A page")
	page.Kind, page.Menu = post.KindPage, "1"
	pageID := p.newPost(ana, page, app.HowPublish)
	for what, target := range map[string]string{
		"another account's post": emailPath(id, ""),
		"a page":                 emailPath(pageID, ""),
	} {
		cookie := ana.cookie
		if strings.HasPrefix(what, "another") {
			cookie = bob.cookie
		}
		if w := p.do(request{target: target, cookies: []*http.Cookie{cookie}}); w.Code != http.StatusNotFound {
			t.Errorf("%s: GET = %d, want 404", what, w.Code)
		}
	}
	if w := p.post(emailPath(id, "/test"), url.Values{}, bob.cookie); w.Code != http.StatusNotFound {
		t.Errorf("a test of another account's post = %d, want 404", w.Code)
	}
}

// TestPostEmailSaysWhyNotSent: the page of a newsletter that did not go
// says so, with the reason in the approved words.
func TestPostEmailSaysWhyNotSent(t *testing.T) {
	t.Parallel()
	l := msg.English
	p := newPisati(t, options{mail: true})
	ana := p.writer("ana", account.RoleUser)
	p.offerNewsletter(ana)
	id := p.publish(ana, "hello", app.Edit{Date: post.NoDate{}, Title: "Hello", Text: "A post."})
	for _, c := range []struct{ set, want string }{
		{`state = 'dropped', reason = 'skipped', finished_at = 1`, msg.PostEmailNot(l, msg.DropSkipped(l))},
		{`state = 'dropped', reason = 'mail-off', finished_at = 1`, msg.PostEmailNot(l, msg.DropMailOff(l))},
		{
			`state = 'partly', total = 7, sent = 5, dropped = 2, reason = 'relay-failing', finished_at = 1`,
			msg.PostEmailPartly(l, 5, 7, msg.DropRelayFailing(l)),
		},
		{
			`state = 'partly', total = 7, sent = 5, dropped = 2, reason = 'no-smtputf8', finished_at = 1`,
			msg.PostEmailPartly(l, 5, 7, msg.DropNoSMTPUTF8(l, 2)),
		},
		{`state = 'sending', total = 7, sent = 3`, msg.PostEmailSending(l, 3, 7)},
		{`state = 'sent', total = 7, sent = 7, finished_at = 1`, msg.PostEmailSent(l, 7)},
	} {
		p.exec(`UPDATE mailings SET state = 'waiting', finished_at = NULL, total = 0, sent = 0, dropped = 0, reason = ''`)
		p.exec(`UPDATE mailings SET ` + c.set)
		_, doc := p.page(emailPath(id, ""), http.StatusOK, ana.cookie)
		if !strings.Contains(text(doc), c.want) {
			t.Errorf("with the newsletter %s the page does not say %q:\n%s", c.set, c.want, text(doc))
		}
		if len(byAttr(doc, "input", "id", "skip")) != 0 {
			t.Errorf("with the newsletter %s the page still offers the box that stops it", c.set)
		}
	}
}

// TestPostEmailTest: the button sends the writer a test, which waits in
// the outbox for their own address, and leads to a page that says so, whose
// reload sends none; 5 an hour, the 6th is refused with 429
// and the line that says so; a writer with no address is told to add one,
// and given no button.
func TestPostEmailTest(t *testing.T) {
	t.Parallel()
	l := msg.English
	p := newPisati(t, options{mail: true})
	ana := p.writer("ana", account.RoleUser)
	p.offerNewsletter(ana)
	id := p.newPost(ana, app.Edit{Date: post.NoDate{}, Title: "Draft", Text: "A draft.", Lang: "en"}, app.HowSave)
	_, doc := p.page(emailPath(id, ""), http.StatusOK, ana.cookie)
	if !strings.Contains(text(doc), msg.PostEmailTestNoAddress(l)) || len(byAttr(doc, "form", "action", emailPath(id, "/test"))) != 0 {
		t.Error("the page of a writer with no address does not say to add one, or offers the button")
	}
	if w := p.post(emailPath(id, "/test"), url.Values{}, ana.cookie); w.Code != http.StatusOK {
		t.Errorf("a test with no address = %d, want 200 with the line that says to add one", w.Code)
	}
	p.giveAddress(ana.acct, "ana@example.org")
	_, doc = p.page(emailPath(id, ""), http.StatusOK, ana.cookie)
	if len(byAttr(doc, "form", "action", emailPath(id, "/test"))) != 1 {
		t.Fatal("the page of a writer with an address does not offer the button")
	}
	for i := range 5 {
		w := p.post(emailPath(id, "/test"), url.Values{}, ana.cookie)
		wantRedirect(t, w, emailPath(id, "")+"?tested", "a test")
		_, doc = p.page(emailPath(id, "")+"?tested", http.StatusOK, ana.cookie)
		if !strings.Contains(text(doc), msg.PostEmailTestSent(l, "ana@example.org")) {
			t.Fatalf("the page after test %d does not say %q", i+1, msg.PostEmailTestSent(l, "ana@example.org"))
		}
	}
	w := p.post(emailPath(id, "/test"), url.Values{}, ana.cookie)
	if secs, err := strconv.Atoi(w.Header().Get("Retry-After")); w.Code != http.StatusTooManyRequests || err != nil || secs <= 0 ||
		!strings.Contains(text(parse(t, w)), msg.PostEmailTestTooMany(l)) {
		t.Errorf("the 6th test = %d, Retry-After %q, want 429 with %q", w.Code, w.Header().Get("Retry-After"),
			msg.PostEmailTestTooMany(l))
	}
	if got := p.outboxKinds(); !slices.Equal(got, slices.Repeat([]string{"test"}, 5)) {
		t.Errorf("the outbox holds %q, want 5 tests", got)
	}
}

// TestPostEmailLinks: the pad and the posts list link to a post's email
// page when mail is on and its blog offers a newsletter, and not for a
// page, a blog that offers none, or a site with no mail.
func TestPostEmailLinks(t *testing.T) {
	t.Parallel()
	l := msg.English
	for name, c := range map[string]struct {
		mail, offer, page, want bool
	}{
		"mail on, offered":     {mail: true, offer: true, want: true},
		"mail on, not offered": {mail: true},
		"a page":               {mail: true, offer: true, page: true},
		"mail off":             {offer: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := newPisati(t, options{mail: c.mail})
			ana := p.writer("ana", account.RoleUser)
			if c.offer {
				p.offerNewsletter(ana)
			}
			e := app.Edit{Date: post.NoDate{}, Title: "Hello", Text: "A post.", Lang: "en", Slug: "hello"}
			if c.page {
				e.Kind, e.Menu = post.KindPage, "1"
			}
			id := p.newPost(ana, e, app.HowPublish)
			for _, target := range []string{padPath(id), blogPath(ana.blog.PublicID, "")} {
				_, doc := p.page(target, http.StatusOK, ana.cookie)
				got := slices.Contains(hrefs(doc), emailPath(id, ""))
				if got != c.want {
					t.Errorf("%s links to the email page: %t, want %t", target, got, c.want)
				}
				if c.want && !strings.Contains(text(doc), msg.PostEmailLink(l)) {
					t.Errorf("%s does not word the link %q", target, msg.PostEmailLink(l))
				}
			}
		})
	}
}
