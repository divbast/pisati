// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"encoding/csv"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// subscribersPath is the address of the subscribers page of bw's blog,
// with rest after it.
func subscribersPath(bw blogWriter, rest string) string {
	return blogPath(bw.blog.PublicID, "/subscribers"+rest)
}

// confirmedSubscriber stores addr as a subscriber of bw's blog confirmed
// at the Unix millisecond at, with a public ID of its own, and returns it.
func (p *pisati) confirmedSubscriber(bw blogWriter, addr string, at int64) account.PublicID {
	p.t.Helper()
	id := p.subscriber(bw, addr)
	public := randomPublicID(p.t)
	p.exec(`UPDATE subscribers SET public_id = ?, confirmed_at = ?, expires_at = NULL, nonce = randomblob(16)
		WHERE id = ?`, public.String(), at, id)
	return public
}

// wantSubscribersHidden checks another account, bob, gets the 404 page for
// remove, the remove button of sub, ana's subscriber, and for sub's on no
// blog, and for the subscribers page and its export, of ana's blog and of
// none.
func wantSubscribersHidden(t *testing.T, p *pisati, ana, bob blogWriter, remove string, sub account.PublicID) {
	t.Helper()
	for _, target := range []string{remove, blogPath(randomPublicID(t), "/subscribers/"+sub.String()+"/remove")} {
		if w := p.post(target, url.Values{}, bob.cookie); w.Code != http.StatusNotFound {
			t.Errorf("another account's POST %s = %d, want 404", target, w.Code)
		}
	}
	for _, target := range []string{subscribersPath(ana, ""), subscribersPath(ana, "/export"), blogPath(randomPublicID(t), "/subscribers")} {
		if w := p.do(request{target: target, cookies: []*http.Cookie{bob.cookie}}); w.Code != http.StatusNotFound {
			t.Errorf("another account's GET %s = %d, want 404", target, w.Code)
		}
	}
}

// wantSubscribersMailOff checks a site with mail off has no subscribers
// page, export or remove button: the 404 page, which changes nothing.
func wantSubscribersMailOff(t *testing.T) {
	t.Helper()
	off := newPisati(t, options{})
	cy := off.writer("cy", account.RoleUser)
	for _, target := range []string{subscribersPath(cy, ""), subscribersPath(cy, "/export")} {
		if w := off.do(request{target: target, cookies: []*http.Cookie{cy.cookie}}); w.Code != http.StatusNotFound {
			t.Errorf("with mail off, GET %s = %d, want 404", target, w.Code)
		}
	}
	// With mail off there are no mail keys, so the row is a member's.
	gone := randomPublicID(t)
	off.exec(`INSERT INTO subscribers (public_id, blog_id, user_id, nonce, created_at, confirmed_at)
		VALUES (?, ?, ?, randomblob(16), 1, 1)`, gone.String(), int64(cy.blog.ID), int64(cy.acct.ID))
	if w := off.post(subscribersPath(cy, "/"+gone.String()+"/remove"), url.Values{}, cy.cookie); w.Code != http.StatusNotFound {
		t.Errorf("with mail off, the Remove POST = %d, want 404", w.Code)
	}
	if n := off.count(`SELECT count(*) FROM subscribers`); n != 1 {
		t.Error("with mail off, the Remove POST deleted the subscriber")
	}
}

// TestSubscribersOwnerOnly: the owner sees their blog's confirmed
// subscribers, 100 a page, the newest first, a member by username, with
// links to the older and newer pages; Remove deletes one and says so;
// another account's blog, and none, are the 404 page for the page, the
// button and the export, which change nothing; with mail off there is no
// page.
func TestSubscribersOwnerOnly(t *testing.T) {
	t.Parallel()
	l := msg.English
	p := newPisati(t, options{mail: true})
	ana := p.writer("ana", account.RoleUser)
	bob := p.writer("bob", account.RoleUser)
	p.setBlog(ana, "Notes", nil)
	ids := map[int]account.PublicID{}
	for n := 1; n <= 150; n++ {
		ids[n] = p.confirmedSubscriber(ana, fmt.Sprintf("r%03d@example.org", n), int64(n))
	}
	p.memberSubscriber(ana, int64(bob.acct.ID), 151)
	p.subscriber(ana, "waiting@example.org")

	w, doc := p.page(subscribersPath(ana, ""), http.StatusOK, ana.cookie)
	wantWriterPage(t, w, isolatedPage, "the subscribers page")
	if h := text(one(t, all(doc, "h1"), "the heading")); h != msg.SubscribersTitle(l, "Notes") {
		t.Errorf("the page is headed %q", h)
	}
	page := text(doc)
	if !strings.Contains(page, msg.SubscribersCount(l, 151)) || strings.Contains(page, "waiting@") {
		t.Errorf("the page does not count 151 confirmed subscribers, or shows a waiting one:\n%s", page)
	}
	if th := all(one(t, all(doc, "thead"), "the table's head"), "th"); len(th) == 0 || text(th[0]) != msg.SubscriberColumn(l) {
		t.Errorf("the first column is not headed %q", msg.SubscriberColumn(l))
	}
	rows := all(one(t, all(doc, "tbody"), "the table's body"), "tr")
	if len(rows) != 100 {
		t.Fatalf("the first page has %d rows, want 100", len(rows))
	}
	if got := text(all(rows[0], "th")[0]); got != "bob" {
		t.Errorf("the newest row shows %q, want the member bob", got)
	}
	if got := text(all(rows[1], "th")[0]); got != "r150@example.org" {
		t.Errorf("the second row shows %q, want r150@example.org", got)
	}
	if !strings.Contains(text(rows[1]), msg.DateTime(l, time.UnixMilli(150))) {
		t.Errorf("the second row does not say when it was confirmed:\n%s", text(rows[1]))
	}
	removes := byAttr(rows[1], "button", "aria-label", msg.SubscriberRemoveLabel(l, "r150@example.org"))
	if len(removes) != 1 || text(removes[0]) != msg.SubscriberRemove(l) {
		t.Error("the row's button is not named for its subscriber")
	}
	older := subscribersPath(ana, "?before="+ids[52].String())
	if links := linkTo(doc, older); len(links) != 1 || text(links[0]) != msg.SubscribersOlder(l) {
		t.Errorf("the first page does not link the older page %s", older)
	}
	if links := linkTo(doc, subscribersPath(ana, "/export")); len(links) != 1 || text(links[0]) != msg.SubscribersExport(l) {
		t.Error("the page does not link the export")
	}
	_, doc = p.page(older, http.StatusOK, ana.cookie)
	if n := len(all(one(t, all(doc, "tbody"), "the table's body"), "tr")); n != 51 {
		t.Errorf("the older page has %d rows, want 51", n)
	}
	if links := linkTo(doc, subscribersPath(ana, "")); len(links) != 1 || text(links[0]) != msg.SubscribersNewer(l) {
		t.Error("the older page does not link the newer, first page")
	}

	remove := subscribersPath(ana, "/"+ids[150].String()+"/remove")
	wantSubscribersHidden(t, p, ana, bob, remove, ids[150])
	if n := p.count(`SELECT count(*) FROM subscribers`); n != 152 {
		t.Fatalf("another account's requests left %d subscribers, want 152", n)
	}
	w = p.post(remove, url.Values{}, ana.cookie)
	if w.Code != http.StatusOK || !strings.Contains(text(parse(t, w)), msg.SubscriberRemoved(l)) {
		t.Fatalf("Remove = %d, not saying the subscriber is removed", w.Code)
	}
	if n := p.count(`SELECT count(*) FROM subscribers WHERE public_id = ?`, ids[150].String()); n != 0 {
		t.Error("Remove left the subscriber")
	}
	if n := p.count(`SELECT count(*) FROM subscribers`); n != 151 {
		t.Errorf("Remove left %d subscribers, want 151", n)
	}
	if w := p.do(request{target: subscribersPath(ana, "")}); w.Code != http.StatusSeeOther {
		t.Errorf("GET with no session = %d, want a redirect to sign in", w.Code)
	}

	wantSubscribersMailOff(t)
}

// TestNewsletterLinksSubscribers: the newsletter page links the blog's
// subscribers page, under the count line.
func TestNewsletterLinksSubscribers(t *testing.T) {
	t.Parallel()
	l := msg.English
	p := newPisati(t, options{mail: true})
	ana := p.writer("ana", account.RoleUser)
	_, doc := p.page(newsletterPath(ana), http.StatusOK, ana.cookie)
	links := linkTo(doc, subscribersPath(ana, ""))
	if len(links) != 1 || text(links[0]) != msg.SubscribersLink(l) {
		t.Fatalf("the newsletter page does not link %s as %q", subscribersPath(ana, ""), msg.SubscribersLink(l))
	}
	page := text(doc)
	if c, s := strings.Index(page, msg.NewsletterCount(l, 0)), strings.Index(page, msg.SubscribersLink(l)); c < 0 || s < c {
		t.Error("the link is not under the count line")
	}
}

// TestSubscribersEmpty: a blog with no confirmed subscriber says so, with
// no table.
func TestSubscribersEmpty(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{mail: true})
	ana := p.writer("ana", account.RoleUser)
	_, doc := p.page(subscribersPath(ana, ""), http.StatusOK, ana.cookie)
	if !strings.Contains(text(doc), msg.SubscribersEmpty(msg.English)) || len(all(doc, "table")) != 0 {
		t.Errorf("an empty blog's page:\n%s", text(doc))
	}
}

// TestCSVExport: the export is a CSV attachment named for the blog, never
// stored: the header address,member,confirmed, then each confirmed
// subscriber, the newest first, a member by username, the dates in RFC
// 3339 UTC, and a cell that starts as a formula escaped.
func TestCSVExport(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{mail: true})
	ana := p.writer("ana", account.RoleUser)
	bob := p.writer("bob", account.RoleUser)
	at := time.Date(2026, 12, 10, 8, 30, 0, 0, time.UTC)
	p.confirmedSubscriber(ana, "=cmd@example.org", at.UnixMilli())
	p.memberSubscriber(ana, int64(bob.acct.ID), at.Add(time.Minute).UnixMilli())
	w := p.do(request{target: subscribersPath(ana, "/export"), cookies: []*http.Cookie{ana.cookie}})
	if w.Code != http.StatusOK {
		t.Fatalf("the export = %d", w.Code)
	}
	wantCache(t, w, "no-store", "the export")
	if got, want := w.Header().Get("Content-Disposition"), `attachment; filename="subscribers-`+ana.blog.Name.String()+`.csv"`; got != want {
		t.Errorf("Content-Disposition %q, want %q", got, want)
	}
	if got := w.Header().Get("Content-Type"); got != "text/csv; charset=utf-8" {
		t.Errorf("Content-Type %q", got)
	}
	rows, err := csv.NewReader(w.Body).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	want := [][]string{
		{"address", "member", "confirmed"},
		{"", "bob", "2026-12-10T08:31:00Z"},
		{"'=cmd@example.org", "", "2026-12-10T08:30:00Z"},
	}
	if fmt.Sprint(rows) != fmt.Sprint(want) {
		t.Errorf("the export holds %q, want %q", rows, want)
	}
}
