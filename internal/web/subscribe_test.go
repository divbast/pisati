// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/auth"
	sitecfg "github.com/divbast/pisati/internal/core/site"
	"github.com/divbast/pisati/internal/mailkit"
	"github.com/divbast/pisati/internal/testtier"
	"github.com/divbast/pisati/internal/web/msg"

	"golang.org/x/net/html"
)

// subscribePath is where the subscribe form of bw's blog posts.
func subscribePath(bw blogWriter) string {
	return "/_/subscribe/" + bw.blog.PublicID.String()
}

// offering makes bw's blog public, titled Notes, and turns its newsletter
// on.
func (p *pisati) offering(bw blogWriter) {
	p.t.Helper()
	p.setBlog(bw, "Notes", nil)
	p.publicBlog(bw)
	if w := p.post(newsletterPath(bw), newsletterForm(), bw.cookie); w.Code != http.StatusOK {
		p.t.Fatalf("turning the newsletter on: %d", w.Code)
	}
	p.exec(`DELETE FROM mail_outbox`)
}

// subscribe posts typed to the subscribe form of bw's blog, by a reader
// with the cookies given.
func (p *pisati) subscribe(bw blogWriter, typed string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	p.t.Helper()
	return p.post(subscribePath(bw), url.Values{"email": {typed}}, cookies...)
}

// subscriber stores addr as a subscriber of bw's blog, waiting for its
// confirmation, and returns its ID.
func (p *pisati) subscriber(bw blogWriter, addr string) int64 {
	p.t.Helper()
	parsed, err := mailkit.ParseAddress(addr)
	if err != nil {
		p.t.Fatal(err)
	}
	public := make([]byte, 16)
	if _, err := rand.Read(public); err != nil {
		p.t.Fatal(err)
	}
	p.exec(`INSERT INTO subscribers (public_id, blog_id, address, lookup, created_at, expires_at)
		VALUES (?, ?, x'', ?, 1, ?)`, fmt.Sprintf("%x", public), int64(bw.blog.ID), p.mailKeys.AddressLookup(parsed),
		p.clock().Add(app.SubscribeLinkLife).UnixMilli())
	id := int64(p.count(`SELECT max(id) FROM subscribers`))
	sealed, err := p.keys.Seal([]byte(parsed.String()), app.SubscriberAddressField().Assoc(id))
	if err != nil {
		p.t.Fatal(err)
	}
	p.exec(`UPDATE subscribers SET address = ? WHERE id = ?`, sealed, id)
	return id
}

// confirmed confirms the subscriber id, as its link's button does.
func (p *pisati) confirmed(id int64) {
	p.t.Helper()
	p.exec(`UPDATE subscribers SET confirmed_at = 1, expires_at = NULL, nonce = randomblob(16) WHERE id = ?`, id)
}

// subscriptionLink gives the subscriber id a confirmation link, live for
// app.SubscribeLinkLife from the site's clock, as the dispatcher does when
// it sends its message, and returns its path.
func (p *pisati) subscriptionLink(id int64) string {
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
	p.exec(`UPDATE subscribers SET confirm_token = ?, expires_at = ? WHERE id = ?`, d[:],
		p.clock().Add(app.SubscribeLinkLife).UnixMilli(), id)
	return "/_/subscription/" + s
}

// subscribeForms returns the subscribe forms of doc: the sections that
// hold them, by their class.
func subscribeForms(doc *html.Node) []*html.Node {
	return byAttr(doc, "section", "class", "subscribe")
}

// subscribeCase is one state a subscription meets: what it is, how a new
// site is put in it, the outbox it should leave, and whether its blog
// offers subscriptions by address.
type subscribeCase struct {
	what  string
	setup func(*pisati, blogWriter)
	want  []string
	offer bool
}

// subscribeAddr is the address the identical-answer tests subscribe.
const subscribeAddr = "reader@example.org"

// subscribeAnswers subscribes subscribeAddr in each case, each on a site
// of its own whose one blog has the public ID of the first, and returns
// the answers and, for each blog that offers subscriptions, the page each
// lands on, every CSP nonce dropped. Each writes one subscribe window and
// leaves the outbox the case says.
func subscribeAnswers(t *testing.T, cases []subscribeCase) (answers, landings []*httptest.ResponseRecorder) {
	t.Helper()
	var blogID string
	for _, c := range cases {
		p := newPisati(t, options{mail: true})
		ana := p.writer("ana", account.RoleUser)
		p.offering(ana)
		if blogID == "" {
			blogID = ana.blog.PublicID.String()
		}
		// Each blog has the one public ID, so that each answer can be
		// the same, byte for byte.
		p.exec(`UPDATE blogs SET public_id = ? WHERE id = ?`, blogID, int64(ana.blog.ID))
		ana.blog.PublicID, _ = account.ParsePublicID(blogID)
		c.setup(p, ana)
		p.exec(`DELETE FROM mail_outbox`)
		p.exec(`DELETE FROM mail_windows`)

		w := p.subscribe(ana, subscribeAddr)
		if want := subscribePath(ana) + "/sent"; w.Code != http.StatusSeeOther || w.Header().Get("Location") != want {
			t.Errorf("%s: %d to %q, want 303 to %s", c.what, w.Code, w.Header().Get("Location"), want)
		}
		answers = append(answers, unNonced(w))
		if got := p.outboxKinds(); !slices.Equal(got, c.want) {
			t.Errorf("%s: outbox %q, want %q", c.what, got, c.want)
		}
		if n := p.count(`SELECT count(*) FROM mail_windows WHERE purpose = 'subscribe'`); n != 1 {
			t.Errorf("%s: %d subscribe windows written, want 1", c.what, n)
		}
		if c.offer {
			landings = append(landings, unNonced(p.do(request{target: subscribePath(ana) + "/sent"})))
		}
	}
	for i := range answers[1:] {
		sameAnswer(t, cases[i+1].what+": the answer", answers[0], answers[i+1])
	}
	for i := range landings[1:] {
		sameAnswer(t, fmt.Sprintf("the page after answer %d", i+2), landings[0], landings[i+1])
	}
	return answers, landings
}

// freshAddress is the case of an address the blog has never seen.
var freshAddress = subscribeCase{"a new address", func(*pisati, blogWriter) {}, []string{"subscribe-confirm"}, true}

// TestSubscribeAnswersAreIdentical: a new address, one waiting, one
// confirmed, and an address for a blog that offers nothing each get the
// same answer, byte for byte: 303 to the page that says a link may be on
// its way, which reads the same for each blog that offers subscriptions.
// Each writes one subscribe window; only a new and a waiting address
// queue a confirmation. TestSubscribeAnswerAtCapIsIdentical adds a blog
// at its cap.
func TestSubscribeAnswersAreIdentical(t *testing.T) {
	t.Parallel()
	_, landings := subscribeAnswers(t, []subscribeCase{
		freshAddress,
		{"a waiting address", func(p *pisati, bw blogWriter) { p.subscriber(bw, subscribeAddr) }, []string{"subscribe-confirm"}, true},
		{"a confirmed address", func(p *pisati, bw blogWriter) { p.confirmed(p.subscriber(bw, subscribeAddr)) }, nil, true},
		{"a blog that offers nothing", func(p *pisati, bw blogWriter) {
			p.exec(`UPDATE blogs SET mail_on = 0 WHERE id = ?`, int64(bw.blog.ID))
		}, nil, false},
		{"no such blog", func(p *pisati, bw blogWriter) {
			// The blog moves to another public ID, so none has the one
			// posted to.
			p.exec(`UPDATE blogs SET public_id = lower(hex(randomblob(16))) WHERE id = ?`, int64(bw.blog.ID))
		}, nil, false},
		{"an address for a members-only site's blog", func(p *pisati, _ blogWriter) {
			p.changeSite(func(s *sitecfg.Settings) { s.MembersOnly = sitecfg.On })
		}, nil, false},
	})
	l := msg.English
	if got := text(parse(t, landings[0])); !strings.Contains(got, msg.SubscribeSentBody(l, "Notes")) ||
		!strings.Contains(got, msg.SubscribeBack(l, "Notes")) {
		t.Errorf("the page after a subscription does not say a link may be on its way:\n%s", got)
	}
}

// TestSubscribeAnswerAtCapIsIdentical: an address for a blog at its cap
// of subscribers gets the answer a new address does, byte for byte, and
// lands on the same page, with nothing queued. Filling the blog takes
// seconds.
func TestSubscribeAnswerAtCapIsIdentical(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	subscribeAnswers(t, []subscribeCase{
		freshAddress,
		{"a blog at its cap", func(p *pisati, bw blogWriter) {
			p.exec(`WITH RECURSIVE k(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM k WHERE n < ?)
				INSERT INTO subscribers (public_id, blog_id, address, lookup, nonce, created_at, confirmed_at)
				SELECT lower(hex(randomblob(16))), ?, x'00', randomblob(32), randomblob(16), 1, 1 FROM k`,
				app.MaxSubscribers, int64(bw.blog.ID))
		}, nil, true},
	})
}

// TestSubscribeGetChangesNothing: the link's page, fetched twice, by HEAD
// and as a prefetch, changes nothing anywhere, and shows the blog, the
// address and the button; the button confirms; a second press, a bad
// token or a link past its time says the link no longer works, 200.
func TestSubscribeGetChangesNothing(t *testing.T) {
	t.Parallel()
	l := msg.English
	p := newPisati(t, options{mail: true})
	ana := p.writer("ana", account.RoleUser)
	p.offering(ana)
	link := p.subscriptionLink(p.subscriber(ana, "Reader@example.org"))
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
	_, doc := p.page(link, http.StatusOK)
	if h := text(one(t, all(doc, "h1"), "the heading")); h != msg.SubscriptionConfirmTitle(l, "Notes") {
		t.Errorf("the link's page is headed %q", h)
	}
	if got := text(doc); !strings.Contains(got, msg.SubscriptionConfirmBody(l, "Reader@example.org")) ||
		!strings.Contains(got, msg.SubscriptionConfirmButton(l)) {
		t.Errorf("the link's page does not show the address and the button:\n%s", got)
	}
	w := p.post(link, url.Values{})
	if w.Code != http.StatusOK || !strings.Contains(text(parse(t, w)), msg.SubscriptionConfirmed(l, "Notes")) {
		t.Fatalf("the button: %d\n%s", w.Code, w.Body)
	}
	if n := p.count(`SELECT count(*) FROM subscribers WHERE confirmed_at IS NOT NULL AND confirm_token IS NULL
		AND expires_at IS NULL AND length(nonce) = 16`); n != 1 {
		t.Errorf("%d subscribers confirmed, want 1", n)
	}
	gone := text(parse(t, p.post(link, url.Values{})))
	if !strings.Contains(gone, msg.LinkGoneTitle(l)) {
		t.Errorf("a second press does not say the link no longer works:\n%s", gone)
	}
	late := p.subscriptionLink(p.subscriber(ana, "late@example.org"))
	p.exec(`UPDATE subscribers SET expires_at = ? WHERE address IS NOT NULL AND confirmed_at IS NULL`, p.clock().UnixMilli())
	for _, target := range []string{late, "/_/subscription/short", "/_/subscription/" + aToken} {
		w, doc := p.page(target, http.StatusOK)
		if !strings.Contains(text(doc), msg.LinkGoneTitle(l)) {
			t.Errorf("GET %s does not say the link no longer works", target)
		}
		wantCache(t, w, "no-store", target)
	}
	off := newPisati(t, options{})
	if _, doc := off.page(link, http.StatusOK); !strings.Contains(text(doc), msg.LinkGoneTitle(l)) {
		t.Error("with mail off, the link's page does not say the link no longer works")
	}
}

// TestFormOnlyWhenOffered: an offering blog's pages show the subscribe
// form in their footer, and in a post where it marks it, in place of the
// mark; a private blog, a site with subscriptions off, a blog whose
// writer is disabled, a blog with its newsletter off and a site that
// sends no mail show neither, nor the mark.
func TestFormOnlyWhenOffered(t *testing.T) {
	t.Parallel()
	const text = "Before.\n\n<!--emailsub-->\n\nAfter."
	p := newPisati(t, options{mail: true})
	ana := p.writer("ana", account.RoleUser)
	p.offering(ana)
	p.publish(ana, "hello", app.Edit{Title: "Hello", Text: text})
	for _, target := range []string{"/ana/", "/ana/archive", "/ana/hello"} {
		_, doc := p.page(target, http.StatusOK)
		footer := one(t, byAttr(doc, "footer", "class", "blog-footer"), target+": footers")
		form := one(t, byAttr(footer, "form", "action", subscribePath(ana)), target+": footer forms")
		if valueOfAttr(one(t, all(form, "input"), target+": inputs"), "name") != "email" {
			t.Errorf("%s: the footer's form takes no address", target)
		}
	}
	_, doc := p.page("/ana/hello", http.StatusOK)
	body := one(t, byAttr(doc, "div", "class", "post-body"), "post bodies")
	if n := len(subscribeForms(body)); n != 1 {
		t.Errorf("the post shows %d subscribe forms where it marks one, want 1", n)
	}
	if strings.Contains(renderNode(body), "data-pisati") {
		t.Error("the post still holds the mark")
	}
	if got := trimmedText(body); !strings.HasPrefix(got, "Before.") || !strings.HasSuffix(got, "After.") {
		t.Errorf("the post's text around the form is %q", got)
	}

	for _, c := range []struct {
		what   string
		change func(*pisati, blogWriter)
	}{
		{"a private blog", func(p *pisati, bw blogWriter) {
			p.exec(`UPDATE blogs SET visibility = 'private' WHERE id = ?`, int64(bw.blog.ID))
		}},
		{"subscriptions off on the site", func(p *pisati, _ blogWriter) {
			p.changeSite(func(s *sitecfg.Settings) { s.Subscriptions = sitecfg.Off })
		}},
		{"a disabled writer", func(p *pisati, bw blogWriter) {
			p.exec(`UPDATE users SET state = 'disabled' WHERE id = ?`, int64(bw.acct.ID))
		}},
		{"the newsletter off", func(p *pisati, bw blogWriter) {
			p.exec(`UPDATE blogs SET mail_on = 0 WHERE id = ?`, int64(bw.blog.ID))
		}},
	} {
		p := newPisati(t, options{mail: true})
		ana := p.writer("ana", account.RoleUser)
		p.offering(ana)
		p.publish(ana, "hello", app.Edit{Title: "Hello", Text: text})
		c.change(p, ana)
		p.exec(`UPDATE blogs SET changed_at = changed_at + 1000`)
		wantNoForm(t, p, c.what, ana)
	}
	off := newPisati(t, options{})
	uma := off.writer("ana", account.RoleUser)
	off.setBlog(uma, "Notes", nil)
	off.exec(`UPDATE blogs SET mail_on = 1 WHERE id = ?`, int64(uma.blog.ID))
	off.publish(uma, "hello", app.Edit{Title: "Hello", Text: text})
	wantNoForm(t, off, "mail off", uma)
	// No route takes the post: the reading routes' GET answers its path.
	if w := off.subscribe(uma, "reader@example.org"); w.Code != http.StatusNotFound && w.Code != http.StatusMethodNotAllowed {
		t.Errorf("with mail off, the form's post is %d, want 404 or 405", w.Code)
	}
}

// wantNoForm fails the test unless the pages of bw's blog, to a reader
// who may read them, show no subscribe form and no mark.
func wantNoForm(t *testing.T, p *pisati, what string, bw blogWriter) {
	t.Helper()
	for _, target := range []string{"/ana/", "/ana/hello"} {
		w := p.do(request{target: target, cookies: []*http.Cookie{bw.cookie}})
		if w.Code != http.StatusOK {
			// A page its reader may not read shows nothing at all.
			continue
		}
		body := w.Body.String()
		for _, s := range []string{"data-pisati", "emailsub", `class="subscribe"`, "/_/subscribe/"} {
			if strings.Contains(body, s) {
				t.Errorf("%s: GET %s holds %q", what, target, s)
			}
		}
	}
}

// TestFormSaysOwnerSeesAddress: the form's hint names the blog's owner,
// who sees each address that subscribes, and describes the field.
func TestFormSaysOwnerSeesAddress(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{mail: true})
	ana := p.writer("ana", account.RoleUser)
	p.offering(ana)
	_, doc := p.page("/ana/", http.StatusOK)
	hint := one(t, byAttr(doc, "p", "id", "subscribe-hint"), "hints")
	if got, want := trimmedText(hint), msg.SubscribeHint(msg.English, "ana"); got != want {
		t.Errorf("the hint is %q, want %q", got, want)
	}
	input := one(t, byAttr(doc, "input", "id", "subscribe-email"), "address fields")
	if valueOfAttr(input, "aria-describedby") != "subscribe-hint" {
		t.Error("the hint does not describe the field")
	}
	label := one(t, byAttr(doc, "label", "for", "subscribe-email"), "labels")
	if trimmedText(label) != msg.SubscribeLabel(msg.English) {
		t.Errorf("the field is labelled %q", trimmedText(label))
	}
}

// TestWorksWithoutScript: the pages that show the form load no script, the
// form is a plain post of one field, and a browser that runs none
// subscribes with it; text that is no address is shown the form again,
// its problem said first.
func TestWorksWithoutScript(t *testing.T) {
	t.Parallel()
	l := msg.English
	p := newPisati(t, options{mail: true})
	ana := p.writer("ana", account.RoleUser)
	p.offering(ana)
	_, doc := p.page("/ana/", http.StatusOK)
	if n := len(all(doc, "script")); n != 0 {
		t.Errorf("the blog's page loads %d scripts", n)
	}
	form := one(t, byAttr(doc, "form", "action", subscribePath(ana)), "forms")
	if valueOfAttr(form, "method") != "post" {
		t.Error("the form is not a post")
	}
	if w := p.subscribe(ana, "reader@example.org"); w.Code != http.StatusSeeOther {
		t.Errorf("a plain post of the form = %d, want 303", w.Code)
	}
	w := p.subscribe(ana, "not an address")
	if w.Code != http.StatusOK {
		t.Fatalf("text that is no address = %d, want 200", w.Code)
	}
	doc = parse(t, w)
	if n := len(all(doc, "script")); n != 0 {
		t.Errorf("the form shown again loads %d scripts", n)
	}
	alert := one(t, byAttr(doc, "p", "role", "alert"), "problems")
	if trimmedText(alert) != msg.SubscribeInvalid(l) {
		t.Errorf("the problem is %q", trimmedText(alert))
	}
	input := one(t, byAttr(doc, "input", "name", "email"), "address fields")
	if valueOfAttr(input, "aria-invalid") != "true" || valueOfAttr(input, "value") != "not an address" {
		t.Error("the field shown again is not marked invalid, or lost what was typed")
	}
	if n := p.count(`SELECT count(*) FROM subscribers`); n != 1 {
		t.Errorf("%d subscribers, want the one address", n)
	}
	wantCache(t, w, "no-store", "the form shown again")
}

// TestSubscribeLimiter: the eleventh post of the form within ten seconds,
// from one address, is held back, saying how long to wait.
func TestSubscribeLimiter(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{mail: true})
	ana := p.writer("ana", account.RoleUser)
	p.offering(ana)
	for i := range 10 {
		if w := p.subscribe(ana, fmt.Sprintf("reader%d@example.org", i)); w.Code != http.StatusSeeOther {
			t.Fatalf("post %d = %d, want 303", i+1, w.Code)
		}
	}
	w := p.subscribe(ana, "reader10@example.org")
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("the eleventh post = %d, want 429", w.Code)
	}
	seconds, err := strconv.Atoi(w.Header().Get("Retry-After"))
	if err != nil || seconds < 1 {
		t.Fatalf("Retry-After %q", w.Header().Get("Retry-After"))
	}
	if got, want := text(parse(t, w)), msg.SubscribeTooMany(msg.English, seconds); !strings.Contains(got, want) {
		t.Errorf("the refusal does not say %q:\n%s", want, got)
	}
	if n := p.count(`SELECT count(*) FROM subscribers`); n != 10 {
		t.Errorf("%d subscribers, want 10", n)
	}
}

// TestSubscribeMembersOnly: on a members-only site a visitor who is no
// member sees no form, and their post of an address changes nothing; a
// member with an address sees one button, which subscribes them at once,
// once however often they press it; a member with none is sent to add
// one.
func TestSubscribeMembersOnly(t *testing.T) {
	t.Parallel()
	l := msg.English
	p := newPisati(t, options{mail: true})
	ana := p.writer("ana", account.RoleUser)
	p.offering(ana)
	p.publish(ana, "hello", app.Edit{Title: "Hello", Text: "Before.\n\n<!--emailsub-->\n\nAfter."})
	mia := p.writer("mia", account.RoleUser)
	p.giveAddress(mia.acct, "mia@example.org")
	nia := p.writer("nia", account.RoleUser)
	p.changeSite(func(s *sitecfg.Settings) { s.MembersOnly = sitecfg.On })

	w := p.do(request{target: "/ana/hello"})
	if strings.Contains(w.Body.String(), "/_/subscribe/") {
		t.Error("a visitor who is no member is offered a form")
	}
	if w := p.subscribe(ana, "reader@example.org"); w.Code != http.StatusSeeOther {
		t.Errorf("a post of an address = %d, want 303", w.Code)
	}

	_, doc := p.page("/ana/hello", http.StatusOK, mia.cookie)
	forms := byAttr(doc, "form", "action", subscribePath(ana))
	if len(forms) != 2 {
		t.Fatalf("a member with an address sees %d forms, want the footer's and the post's", len(forms))
	}
	for _, f := range forms {
		if len(byAttr(f, "input", "name", "email")) != 0 || trimmedText(one(t, all(f, "button"), "buttons")) != msg.SubscribeAsMember(l) {
			t.Error("a member's form is not one button")
		}
	}
	for range 2 {
		w := p.post(subscribePath(ana), url.Values{"member": {"1"}}, mia.cookie)
		if w.Code != http.StatusOK || !strings.Contains(text(parse(t, w)), msg.SubscribedAsMember(l)) {
			t.Fatalf("a member's press = %d\n%s", w.Code, w.Body)
		}
		wantMemberPage(t, parse(t, w), "a member's press")
	}
	if n := p.count(`SELECT count(*) FROM subscribers WHERE user_id = ? AND confirmed_at IS NOT NULL`, int64(mia.acct.ID)); n != 1 {
		t.Errorf("%d subscriptions of the member, want 1", n)
	}

	_, doc = p.page("/ana/", http.StatusOK, nia.cookie)
	link := one(t, byAttr(doc, "a", "href", "/account/email"), "links to add an address")
	if trimmedText(link) != msg.SubscribeNeedsAddress(l) {
		t.Errorf("the link says %q", trimmedText(link))
	}
	w = p.post(subscribePath(ana), url.Values{"member": {"1"}}, nia.cookie)
	if w.Code != http.StatusOK || len(byAttr(parse(t, w), "a", "href", "/account/email")) != 1 {
		t.Errorf("a press by a member with no address = %d, want the link to add one", w.Code)
	}
	wantMemberPage(t, parse(t, w), "a press by a member with no address")
	if w := p.post(subscribePath(ana), url.Values{"member": {"1"}}); w.Code != http.StatusSeeOther {
		t.Errorf("a member's form posted with no session = %d, want 303", w.Code)
	}
	if n := p.count(`SELECT count(*) FROM subscribers`); n != 1 {
		t.Errorf("%d subscribers, want the one member", n)
	}
	if got := p.outboxKinds(); len(got) != 0 {
		t.Errorf("the outbox holds %q", got)
	}
}

// wantMemberPage fails the test unless doc, the answer to a member's
// press, is shaped as the other subscribe pages are: headed as the form
// is, with the way back to the blog, Notes, at /ana/.
func wantMemberPage(t *testing.T, doc *html.Node, what string) {
	t.Helper()
	l := msg.English
	if h := trimmedText(one(t, all(doc, "h1"), what+": headings")); h != msg.SubscribeHeading(l) {
		t.Errorf("%s: headed %q", what, h)
	}
	back := one(t, byAttr(doc, "a", "href", "/ana/"), what+": links back")
	if trimmedText(back) != msg.SubscribeBack(l, "Notes") {
		t.Errorf("%s: the link back says %q", what, trimmedText(back))
	}
}

// TestSubscribeMemberFull: on a members-only site, a member pressing the
// button of a blog at its cap of subscribers is told it takes no more,
// on the page the other answers have, and is not subscribed. Filling the
// blog takes seconds.
func TestSubscribeMemberFull(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	l := msg.English
	p := newPisati(t, options{mail: true})
	ana := p.writer("ana", account.RoleUser)
	p.offering(ana)
	mia := p.writer("mia", account.RoleUser)
	p.giveAddress(mia.acct, "mia@example.org")
	p.changeSite(func(s *sitecfg.Settings) { s.MembersOnly = sitecfg.On })
	p.exec(`WITH RECURSIVE k(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM k WHERE n < ?)
		INSERT INTO subscribers (public_id, blog_id, address, lookup, nonce, created_at, confirmed_at)
		SELECT lower(hex(randomblob(16))), ?, x'00', randomblob(32), randomblob(16), 1, 1 FROM k`,
		app.MaxSubscribers, int64(ana.blog.ID))
	w := p.post(subscribePath(ana), url.Values{"member": {"1"}}, mia.cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("the press = %d, want 200", w.Code)
	}
	doc := parse(t, w)
	if got := text(doc); !strings.Contains(got, msg.SubscribeMemberFull(l)) || strings.Contains(got, msg.SubscribedAsMember(l)) {
		t.Errorf("the answer does not say the blog takes no more:\n%s", got)
	}
	wantMemberPage(t, doc, "a full blog")
	if n := p.count(`SELECT count(*) FROM subscribers WHERE user_id = ?`, int64(mia.acct.ID)); n != 0 {
		t.Errorf("the member has %d subscriptions, want none", n)
	}
}

// valueOfAttr returns the value of n's attribute key, "" for none.
func valueOfAttr(n *html.Node, key string) string {
	v, _ := attr(n, key)
	return v
}

// trimmedText returns the text of n, its spaces trimmed.
func trimmedText(n *html.Node) string {
	return strings.TrimSpace(text(n))
}

// renderNode returns n as HTML.
func renderNode(n *html.Node) string {
	var b strings.Builder
	if err := html.Render(&b, n); err != nil {
		return ""
	}
	return b.String()
}

// TestAnswerThemeComesBack: the theme form of a page that answers a post
// comes back to the page the post came from, as its Referer names it, or
// to the blog's page when it names none, never to the post's own path,
// which no GET serves.
func TestAnswerThemeComesBack(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{mail: true})
	ana := p.writer("ana", account.RoleUser)
	p.offering(ana)
	themeNext := func(w *httptest.ResponseRecorder) string {
		t.Helper()
		form := one(t, byAttr(parse(t, w), "form", "data-theme-form", ""), "theme forms")
		return valueOfAttr(one(t, byAttr(form, "input", "name", "next"), "next fields"), "value")
	}
	body := url.Values{"email": {"not an address"}}.Encode()
	for _, c := range []struct {
		name, referer, want string
	}{
		{"from the blog's page", origin + "/ana/", "/ana/"},
		{"from a post", origin + "/ana/welcome", "/ana/welcome"},
		{"with no Referer", "", "/ana/"},
		{"from elsewhere", "https://elsewhere.example/ana/", "/ana/"},
	} {
		w := p.do(request{
			method: http.MethodPost, target: subscribePath(ana), body: body,
			header: map[string]string{"Referer": c.referer},
		})
		if w.Code != http.StatusOK {
			t.Fatalf("%s: %d, want the form again", c.name, w.Code)
		}
		if got := themeNext(w); got != c.want {
			t.Errorf("%s: the theme form comes back to %q, want %q", c.name, got, c.want)
		}
	}
}
