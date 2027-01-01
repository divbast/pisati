// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/web"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// oneClickBody is the body of an RFC 8058 POST.
const oneClickBody = "List-Unsubscribe=One-Click"

// unsubscribeLink returns the path of the unsubscribe link of the
// confirmed subscriber id, as a newsletter carries it.
func (p *pisati) unsubscribeLink(id int64) string {
	p.t.Helper()
	var public string
	var nonce []byte
	if err := p.store.DB().QueryRowContext(p.t.Context(), `SELECT public_id, nonce FROM subscribers WHERE id = ?`, id).
		Scan(&public, &nonce); err != nil {
		p.t.Fatal(err)
	}
	pid, ok := account.ParsePublicID(public)
	if !ok {
		// The tests' rows may hold another spelling: they get a public ID.
		pid = randomPublicID(p.t)
		p.exec(`UPDATE subscribers SET public_id = ? WHERE id = ?`, pid.String(), id)
	}
	return "/_/unsubscribe/" + p.mailKeys.UnsubscribeToken(pid, nonce)
}

// memberSubscriber makes the account user a member subscriber of bw's
// blog, confirmed at confirmed, and returns its ID.
func (p *pisati) memberSubscriber(bw blogWriter, user int64, confirmed int64) int64 {
	p.t.Helper()
	p.exec(`INSERT INTO subscribers (public_id, blog_id, user_id, nonce, created_at, confirmed_at)
		VALUES (?, ?, ?, randomblob(16), 1, ?)`, randomPublicID(p.t).String(), int64(bw.blog.ID), user, confirmed)
	return int64(p.count(`SELECT max(id) FROM subscribers`))
}

// madeUpUnsubscribe is the path of an unsubscribe link of the right shape
// that no subscriber has.
func madeUpUnsubscribe(t *testing.T) string {
	t.Helper()
	b := make([]byte, 48)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	id := randomPublicID(t).Bytes()
	copy(b, id[:])
	return "/_/unsubscribe/" + base64.RawURLEncoding.EncodeToString(b)
}

// headerless is the request headers an RFC 8058 POST from a mail
// client's server carries: neither Sec-Fetch-Site nor Origin.
func headerless(contentType string) map[string]string {
	return map[string]string{"Sec-Fetch-Site": "", "Origin": "", "Content-Type": contentType}
}

// oneClickMultipart returns a multipart/form-data body that asks for one
// click, and its content type.
func oneClickMultipart(t *testing.T) (body, contentType string) {
	t.Helper()
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	if err := mw.WriteField("List-Unsubscribe", "One-Click"); err != nil {
		t.Fatal(err)
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.String(), mw.FormDataContentType()
}

// TestOneClickUnsubscribe: the RFC 8058 POST, with neither Sec-Fetch-Site
// nor Origin, urlencoded or multipart, is answered 200 with an empty body,
// and the subscriber, an address or a member, is gone; a headerless POST
// whose form is not one click is refused as cross-origin, 403, and so is
// a cross-site browser's POST, the subscriber kept. The path passes the
// cross-origin check without its headers but keeps the page limiter.
func TestOneClickUnsubscribe(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{mail: true})
	ana := p.writer("ana", account.RoleUser)
	bob := p.writer("bob", account.RoleUser)
	p.offering(ana)
	reader := p.subscriber(ana, "reader@example.org")
	p.confirmed(reader)
	link := p.unsubscribeLink(reader)
	member := p.unsubscribeLink(p.memberSubscriber(ana, int64(bob.acct.ID), 2))
	multi := p.subscriber(ana, "multi@example.org")
	p.confirmed(multi)
	multiLink := p.unsubscribeLink(multi)

	for _, req := range []request{
		{method: http.MethodPost, target: link, body: "foo=bar", header: headerless("application/x-www-form-urlencoded")},
		{method: http.MethodPost, target: link, body: "", header: headerless("application/x-www-form-urlencoded")},
		{method: http.MethodPost, target: link, body: oneClickBody, header: map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://elsewhere.example"}},
		{method: http.MethodPost, target: link, body: oneClickBody, header: map[string]string{"Sec-Fetch-Site": "", "Origin": "https://elsewhere.example"}},
	} {
		if w := p.do(req); w.Code != http.StatusForbidden {
			t.Errorf("POST %q with %v = %d, want 403", req.body, req.header, w.Code)
		}
	}
	big := strings.Repeat("x", 70<<10)
	_, ct := oneClickMultipart(t)
	boundary := strings.TrimPrefix(ct, "multipart/form-data; boundary=")
	large := "--" + boundary + "\r\nContent-Disposition: form-data; name=\"List-Unsubscribe\"\r\n\r\nOne-Click" + big +
		"\r\n--" + boundary + "--\r\n"
	if w := p.do(request{method: http.MethodPost, target: link, body: large, length: -1, header: headerless(ct)}); w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("a multipart POST past the limit = %d, want 413", w.Code)
	}
	// A multipart body with no part is no one-click form.
	if w := p.do(request{method: http.MethodPost, target: link, body: "--nope", header: headerless(ct)}); w.Code != http.StatusForbidden {
		t.Errorf("a multipart POST with no part = %d, want 403", w.Code)
	}
	if n := p.count(`SELECT count(*) FROM subscribers`); n != 3 {
		t.Fatalf("refused POSTs left %d subscribers, want 3", n)
	}
	for what, target := range map[string]string{"an address": link, "a member": member} {
		w := p.do(request{
			method: http.MethodPost, target: target, body: oneClickBody,
			header: headerless("application/x-www-form-urlencoded"),
		})
		if w.Code != http.StatusOK || w.Body.Len() != 0 {
			t.Errorf("the RFC 8058 POST for %s = %d with %d bytes, want 200 and an empty body", what, w.Code, w.Body.Len())
		}
	}
	body, ct := oneClickMultipart(t)
	if w := p.do(request{method: http.MethodPost, target: multiLink, body: body, header: headerless(ct)}); w.Code != http.StatusOK ||
		w.Body.Len() != 0 {
		t.Errorf("the multipart RFC 8058 POST = %d with %d bytes, want 200 and an empty body", w.Code, w.Body.Len())
	}
	if n := p.count(`SELECT count(*) FROM subscribers`); n != 0 {
		t.Errorf("the RFC 8058 POSTs left %d subscribers, want none", n)
	}

	r := httptest.NewRequestWithContext(t.Context(), http.MethodPost, link, strings.NewReader(oneClickBody))
	if !web.OneClickPost(r) || !web.HeaderlessPost(r) || web.FederationRoute(r) {
		t.Errorf("the unsubscribe POST: OneClickPost %t, HeaderlessPost %t, FederationRoute %t; want true, true, false",
			web.OneClickPost(r), web.HeaderlessPost(r), web.FederationRoute(r))
	}
	for _, target := range []string{"/_/unsubscribe/", "/_/unsubscribe/a/b", "/_/subscription/" + aToken} {
		if web.OneClickPost(httptest.NewRequestWithContext(t.Context(), http.MethodPost, target, nil)) {
			t.Errorf("OneClickPost names a POST to %s", target)
		}
	}
	if web.OneClickPost(httptest.NewRequestWithContext(t.Context(), http.MethodGet, link, nil)) {
		t.Error("OneClickPost names a GET")
	}
	inbox := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/inbox", nil)
	if web.HeaderlessPost(inbox) != web.ServerPost(inbox) || !web.HeaderlessPost(inbox) {
		t.Error("HeaderlessPost does not name the inbox's POST")
	}
}

// TestTokenPagesAnswerAlike: a subscriber's link, a made-up one, one
// that is no token and one whose subscriber is erased get the same page,
// byte for byte, the same button answer, and the same RFC 8058 answer.
func TestTokenPagesAnswerAlike(t *testing.T) {
	t.Parallel()
	l := msg.English
	links := func(p *pisati, ana blogWriter) map[string]string {
		valid := p.subscriber(ana, "reader@example.org")
		p.confirmed(valid)
		erased := p.subscriber(ana, "erased@example.org")
		p.confirmed(erased)
		gone := p.unsubscribeLink(erased)
		p.exec(`DELETE FROM subscribers WHERE id = ?`, erased)
		return map[string]string{
			"valid": p.unsubscribeLink(valid), "made up": madeUpUnsubscribe(t), "no token": "/_/unsubscribe/" + aToken,
			"erased": gone,
		}
	}
	p := newPisati(t, options{mail: true})
	ana := p.writer("ana", account.RoleUser)
	p.offering(ana)
	byWhat := links(p, ana)
	var pages, buttons, oneClicks []*httptest.ResponseRecorder
	var names []string
	for _, what := range []string{"valid", "made up", "no token", "erased"} {
		names = append(names, what)
		pages = append(pages, unNonced(p.do(request{target: byWhat[what]})))
	}
	for _, what := range names {
		buttons = append(buttons, unNonced(p.post(byWhat[what], url.Values{})))
	}
	if n := p.count(`SELECT count(*) FROM subscribers`); n != 0 {
		t.Fatalf("the button left %d subscribers, want the valid one gone", n)
	}
	byWhat = links(p, ana)
	for _, what := range names {
		oneClicks = append(oneClicks, unNonced(p.do(request{
			method: http.MethodPost, target: byWhat[what], body: oneClickBody,
			header: headerless("application/x-www-form-urlencoded"),
		})))
	}
	if n := p.count(`SELECT count(*) FROM subscribers`); n != 0 {
		t.Fatalf("the RFC 8058 POST left %d subscribers, want the valid one gone", n)
	}
	for i := range names[1:] {
		sameAnswer(t, names[i+1]+": the page", pages[0], pages[i+1])
		sameAnswer(t, names[i+1]+": the button", buttons[0], buttons[i+1])
		sameAnswer(t, names[i+1]+": the RFC 8058 POST", oneClicks[0], oneClicks[i+1])
	}
	page := parse(t, pages[0])
	if h := text(one(t, all(page, "h1"), "the heading")); h != msg.UnsubscribeTitle(l) {
		t.Errorf("the page is headed %q", h)
	}
	if got := text(page); !strings.Contains(got, msg.UnsubscribeBody(l)) || !strings.Contains(got, msg.UnsubscribeButton(l)) {
		t.Errorf("the page does not ask and offer the button:\n%s", got)
	}
	if got := text(parse(t, buttons[0])); buttons[0].Code != http.StatusOK || !strings.Contains(got, msg.Unsubscribed(l)) {
		t.Errorf("the button = %d:\n%s", buttons[0].Code, got)
	}
	wantCache(t, pages[0], "no-store", "the unsubscribe page")
	wantCache(t, buttons[0], "no-store", "the button's answer")
	if got := pages[0].Header().Get("Referrer-Policy"); got != "no-referrer" {
		t.Errorf("the page's Referrer-Policy is %q", got)
	}
	off := newPisati(t, options{})
	if _, doc := off.page(byWhat["valid"], http.StatusOK); !strings.Contains(text(doc), msg.LinkGoneTitle(l)) {
		t.Error("with mail off, the unsubscribe page does not say the link no longer works")
	}
}

// TestGetChangesNothing: the unsubscribe link's page, fetched twice, by
// HEAD and as a prefetch, from a client with no cookies, changes nothing
// anywhere, and the link still works afterwards.
func TestGetChangesNothing(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{mail: true})
	ana := p.writer("ana", account.RoleUser)
	p.offering(ana)
	reader := p.subscriber(ana, "reader@example.org")
	p.confirmed(reader)
	link := p.unsubscribeLink(reader)
	before := p.snapshot()
	for _, req := range []request{
		{target: link},
		{target: link},
		{method: http.MethodHead, target: link},
		{target: link, header: map[string]string{"Sec-Purpose": "prefetch"}},
		{target: link, header: map[string]string{"Purpose": "prefetch"}},
	} {
		if w := p.do(req); w.Code != http.StatusOK {
			t.Errorf("%s %s: %d, want 200", req.method, req.target, w.Code)
		}
	}
	if after := p.snapshot(); after != before {
		t.Errorf("GETs of the link changed the database:\n%s\n---\n%s", before, after)
	}
	if w := p.post(link, url.Values{}); w.Code != http.StatusOK {
		t.Fatalf("the button = %d", w.Code)
	}
	if n := p.count(`SELECT count(*) FROM subscribers`); n != 0 {
		t.Error("the link no longer worked after the GETs")
	}
}
