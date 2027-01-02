// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/mailkit"
	"github.com/pisati-platform/pisati/internal/passkeytest"
	"github.com/pisati-platform/pisati/internal/web/msg"

	"golang.org/x/net/html"
)

// giveAddress stores addr as a's confirmed address.
func (p *pisati) giveAddress(a account.Account, addr string) {
	p.t.Helper()
	parsed, err := mailkit.ParseAddress(addr)
	if err != nil {
		p.t.Fatal(err)
	}
	sealed, err := p.keys.Seal([]byte(parsed.String()), app.AccountAddressField().Assoc(int64(a.ID)))
	if err != nil {
		p.t.Fatal(err)
	}
	p.exec(`INSERT INTO account_addresses (user_id, address, lookup, confirmed_at) VALUES (?, ?, ?, 1)`, a.ID, sealed,
		p.mailKeys.AddressLookup(parsed))
}

// mailedLink gives the newest change of a the link the column names, as
// the dispatcher does when it sends its message, and returns its path
// under prefix.
func (p *pisati) mailedLink(a account.Account, column, prefix string) string {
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
	p.exec(`UPDATE address_changes SET `+column+` = ? WHERE id = (SELECT max(id) FROM address_changes WHERE user_id = ?)`,
		d[:], a.ID)
	return prefix + s
}

// snapshot returns every row of every table, as text.
func (p *pisati) snapshot() string {
	p.t.Helper()
	var b strings.Builder
	for _, table := range slices.Sorted(maps.Keys(p.schemaTables())) {
		fmt.Fprintf(&b, "%s: %v\n", table, p.tableRows(table))
	}
	return b.String()
}

// unNonced returns w with every CSP nonce dropped, which each answer
// draws afresh.
func unNonced(w *httptest.ResponseRecorder) *httptest.ResponseRecorder {
	out := httptest.NewRecorder()
	out.Code = w.Code
	for k, vs := range w.Header() {
		for _, v := range vs {
			out.Header().Add(k, cspNonce.ReplaceAllString(v, "nonce"))
		}
	}
	out.Body.WriteString(cspNonce.ReplaceAllString(w.Body.String(), "nonce"))
	return out
}

// TestEmailAnswersAreIdentical: a request for an address no account
// holds, for the account's own, and for another account's gets the same
// answer, byte for byte: 303 to the page that says a link may be on its
// way. The page it lands on is the same for an address no account holds
// and for another account's, but for the address itself: each waits as
// the account's pending address. Each tells the old address; the first
// alone gets a confirmation, the second tells its holder instead; the
// account's own changes nothing.
func TestEmailAnswersAreIdentical(t *testing.T) {
	t.Parallel()
	var answers, landings []*httptest.ResponseRecorder
	for _, c := range []struct {
		addr string
		want []string
	}{
		{"new@example.org", []string{"address-confirm", "address-changing"}},
		{"pia@example.org", nil},
		{"olga@example.org", []string{"address-changing", "address-taken"}},
	} {
		p := newPisati(t, options{mail: true})
		pia := p.account("pia", account.RoleUser)
		p.giveAddress(pia, "pia@example.org")
		p.giveAddress(p.account("olga", account.RoleUser), "olga@example.org")
		session := p.signIn(pia, auth.MethodPasskey, firefoxOnMac)
		w := p.post("/account/email", url.Values{"email": {c.addr}}, session)
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/account/email?sent" {
			t.Errorf("%s: %d to %q, want 303 to /account/email?sent", c.addr, w.Code, w.Header().Get("Location"))
		}
		answers = append(answers, unNonced(w))
		if got := p.outboxKinds(); !slices.Equal(got, c.want) {
			t.Errorf("%s: outbox %q, want %q", c.addr, got, c.want)
		}
		landing := p.do(request{target: "/account/email?sent", cookies: []*http.Cookie{session}})
		landings = append(landings, asAddress(unNonced(landing), c.addr))
	}
	for i, w := range answers[1:] {
		sameAnswer(t, fmt.Sprintf("request %d", i+2), answers[0], w)
	}
	sameAnswer(t, "the page after a request for another account's address", landings[0], landings[2])
	if !strings.Contains(landings[0].Body.String(), msg.EmailPending(msg.English, "pending@example.invalid")) {
		t.Errorf("the page after a request shows no pending address:\n%s", landings[0].Body)
	}
}

// asAddress returns w with addr made pending@example.invalid.
func asAddress(w *httptest.ResponseRecorder, addr string) *httptest.ResponseRecorder {
	out := httptest.NewRecorder()
	out.Code = w.Code
	for k, vs := range w.Header() {
		for _, v := range vs {
			out.Header().Add(k, strings.ReplaceAll(v, addr, "pending@example.invalid"))
		}
	}
	out.Body.WriteString(strings.ReplaceAll(w.Body.String(), addr, "pending@example.invalid"))
	return out
}

// outboxKinds returns the kinds of the outbox's rows, in order.
func (p *pisati) outboxKinds() []string {
	p.t.Helper()
	var out []string
	for _, r := range p.tableRows("mail_outbox") {
		out = append(out, fmt.Sprint(r["kind"]))
	}
	return out
}

// TestEmailConfirmIsAPost: the link's page, fetched twice, by HEAD and as
// a prefetch, changes nothing anywhere; its button confirms the address;
// a second press, a bad token or a link past its day says the link no
// longer works, 200.
func TestEmailConfirmIsAPost(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{mail: true})
	pia := p.account("pia", account.RoleUser)
	session := p.signIn(pia, auth.MethodPasskey, firefoxOnMac)
	if w := p.post("/account/email", url.Values{"email": {"pia@example.org"}}, session); w.Code != http.StatusSeeOther {
		t.Fatalf("the request: %d", w.Code)
	}
	link := p.mailedLink(pia, "confirm_token", "/_/email/")
	report := p.mailedLink(pia, "report_token", "/_/email-report/")
	before := p.snapshot()
	l := msg.English
	for _, req := range []request{
		{target: link},
		{target: link},
		{method: http.MethodHead, target: link},
		{target: link, header: map[string]string{"Sec-Purpose": "prefetch"}},
		{target: link, header: map[string]string{"Purpose": "prefetch"}},
		{target: report},
	} {
		w := p.do(req)
		if w.Code != http.StatusOK {
			t.Errorf("%s %s: %d, want 200", req.method, req.target, w.Code)
		}
	}
	if after := p.snapshot(); after != before {
		t.Errorf("the link's page changed the database:\n%s\nwant:\n%s", after, before)
	}
	_, doc := p.page(link, http.StatusOK)
	if got := text(doc); !strings.Contains(got, msg.EmailConfirmBody(l, "pia@example.org")) {
		t.Errorf("the link's page says %q", got)
	}
	_, doc = p.page(report, http.StatusOK)
	if got := text(doc); !strings.Contains(got, msg.ReportBody(l)) {
		t.Errorf("the report page says %q", got)
	}
	w := p.post(link, url.Values{})
	if got := text(parse(t, w)); w.Code != http.StatusOK || !strings.Contains(got, msg.EmailConfirmed(l, "pia@example.org")) {
		t.Errorf("the button: %d, %q", w.Code, got)
	}
	_, doc = p.page("/account/email", http.StatusOK, session)
	if got := text(doc); !strings.Contains(got, msg.EmailCurrent(l, "pia@example.org")) {
		t.Errorf("the email page after the confirmation says %q", got)
	}
	gone := func(what string, w *httptest.ResponseRecorder) {
		t.Helper()
		if got := text(parse(t, w)); w.Code != http.StatusOK || !strings.Contains(got, msg.LinkGoneTitle(l)) {
			t.Errorf("%s: %d, %q; want 200 and the page that says the link no longer works", what, w.Code, got)
		}
	}
	gone("a second press", p.post(link, url.Values{}))
	gone("its page after", p.do(request{target: link}))
	gone("a bad token", p.do(request{target: "/_/email/" + strings.Repeat("A", 43)}))
	gone("a malformed token", p.do(request{target: "/_/email-report/nonsense"}))

	if w := p.post("/account/email", url.Values{"email": {"late@example.org"}}, session); w.Code != http.StatusSeeOther {
		t.Fatalf("the second request: %d", w.Code)
	}
	late := p.mailedLink(pia, "confirm_token", "/_/email/")
	p.exec(`UPDATE address_changes SET confirm_by = ? WHERE id = (SELECT max(id) FROM address_changes)`,
		time.Now().Add(-time.Millisecond).UnixMilli())
	gone("a link past its day", p.do(request{target: late}))
	gone("a press past its day", p.post(late, url.Values{}))
}

// TestEmailPageHiddenWhenMailOff: with mail off the account page has no
// link to the email page, which is not there, and the links' pages say
// the link no longer works; with mail on, the account page links to it.
func TestEmailPageHiddenWhenMailOff(t *testing.T) {
	t.Parallel()
	l := msg.English
	for _, on := range []bool{false, true} {
		p := newPisati(t, options{mail: on})
		pia := p.account("pia", account.RoleUser)
		session := p.signIn(pia, auth.MethodPasskey, firefoxOnMac)
		_, doc := p.page("/account", http.StatusOK, session)
		linked := slices.ContainsFunc(all(doc, "a"), func(a *html.Node) bool {
			href, _ := attr(a, "href")
			return href == "/account/email"
		})
		if linked != on {
			t.Errorf("mail on %t: the account page links to the email page: %t", on, linked)
		}
		if on {
			continue
		}
		p.page("/account/email", http.StatusNotFound, session)
		if w := p.post("/account/email", url.Values{"email": {"pia@example.org"}}, session); w.Code != http.StatusNotFound &&
			w.Code != http.StatusMethodNotAllowed {
			t.Errorf("a post to the email page with mail off: %d", w.Code)
		}
		_, doc = p.page("/_/email/"+strings.Repeat("A", 43), http.StatusOK)
		if got := text(doc); !strings.Contains(got, msg.LinkGoneTitle(l)) {
			t.Errorf("a link's page with mail off says %q", got)
		}
	}
}

// TestEmailPageAsksForTheFactor: an account with an app types a code
// with the address; a wrong one, or an address of no form, is the page
// again, saying so beside its field, and nothing is sent.
func TestEmailPageAsksForTheFactor(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{mail: true})
	pia := p.account("pia", account.RoleUser)
	key := p.totp(pia)
	session := p.signIn(pia, auth.MethodPasswordTOTP, firefoxOnMac)
	l := msg.English
	_, doc := p.page("/account/email", http.StatusOK, session)
	if got := text(doc); !strings.Contains(got, msg.EmailCodeLabel(l)) || !strings.Contains(got, msg.EmailNone(l)) {
		t.Errorf("the page of an account with an app says %q", got)
	}
	for _, c := range []struct {
		form url.Values
		want string
	}{
		{url.Values{"email": {"pia@example.org"}, "current-code": {p.otherCode()}}, msg.EmailWrongCode(l)},
		{url.Values{"email": {"not an address"}, "current-code": {p.code(key)}}, msg.EmailInvalid(l)},
	} {
		w := p.post("/account/email", c.form, session)
		if got := text(parse(t, w)); w.Code != http.StatusOK || !strings.Contains(got, c.want) {
			t.Errorf("%v: %d, %q; want the page saying %q", c.form, w.Code, got, c.want)
		}
	}
	if n := p.count(`SELECT count(*) FROM mail_outbox`); n != 0 {
		t.Errorf("refused requests queued %d messages", n)
	}
	w := p.post("/account/email", url.Values{"email": {"pia@example.org"}, "current-code": {p.code(key)}}, session)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("the right code: %d, want 303", w.Code)
	}
	_, doc = p.page("/account/email?sent", http.StatusOK, session)
	if got := text(doc); !strings.Contains(got, msg.EmailSent(l)) {
		t.Errorf("the page after a request says %q", got)
	}

	cora := p.account("cora", account.RoleUser)
	p.passkey(cora)
	_, doc = p.page("/account/email", http.StatusOK, p.signIn(cora, auth.MethodPasskey, firefoxOnMac))
	if got := text(doc); !strings.Contains(got, msg.EmailPasskeyHint(l)) || strings.Contains(got, msg.EmailCodeLabel(l)) {
		t.Errorf("the page of an account with a passkey alone says %q", got)
	}
	forms := all(doc, "form")
	if !slices.ContainsFunc(forms, func(f *html.Node) bool {
		action, _ := attr(f, "action")
		return action == "/account/email" && slices.ContainsFunc(all(f, "input"), func(in *html.Node) bool {
			name, _ := attr(in, "name")
			return name == "email"
		}) && slices.ContainsFunc(all(f, "input"), func(in *html.Node) bool {
			name, _ := attr(in, "name")
			return name == "credential"
		})
	}) {
		t.Error("no passkey form on the page posts the address with the credential")
	}
}

// TestReportEndsALaterRequest: an address changed from A to X and
// confirmed, then asked from X to Y; the report of the first change from
// A's inbox leaves Y's link saying it no longer works, and A stays.
func TestReportEndsALaterRequest(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{mail: true})
	pia := p.account("pia", account.RoleUser)
	p.giveAddress(pia, "a@example.org")
	l := msg.English
	ask := func(addr string) {
		t.Helper()
		if w := p.post("/account/email", url.Values{"email": {addr}}, p.signIn(pia, auth.MethodPasskey, firefoxOnMac)); w.Code != http.StatusSeeOther {
			t.Fatalf("the request for %s: %d", addr, w.Code)
		}
	}
	ask("x@example.org")
	report := p.mailedLink(pia, "report_token", "/_/email-report/")
	if w := p.post(p.mailedLink(pia, "confirm_token", "/_/email/"), url.Values{}); w.Code != http.StatusOK {
		t.Fatalf("the confirmation of x: %d", w.Code)
	}
	ask("y@example.org")
	later := p.mailedLink(pia, "confirm_token", "/_/email/")
	if w := p.post(report, url.Values{}); !strings.Contains(text(parse(t, w)), msg.Reported(l)) {
		t.Fatalf("the report: %d, %q", w.Code, text(parse(t, w)))
	}
	for what, w := range map[string]*httptest.ResponseRecorder{
		"its page": p.do(request{target: later}), "its button": p.post(later, url.Values{}),
	} {
		if got := text(parse(t, w)); w.Code != http.StatusOK || !strings.Contains(got, msg.LinkGoneTitle(l)) {
			t.Errorf("y's link after the report, %s: %d, %q; want the page that says it no longer works", what, w.Code, got)
		}
	}
	_, doc := p.page("/account/email", http.StatusOK, p.signIn(pia, auth.MethodPasskey, firefoxOnMac))
	if got := text(doc); !strings.Contains(got, msg.EmailCurrent(l, "a@example.org")) || strings.Contains(got, "y@example.org") {
		t.Errorf("the email page after the report says %q, want a@example.org alone", got)
	}
}

// TestAddressFormsLeaveTheCheckToTheServer: every form with an address
// field, the blog's subscribe form and the account's address forms, by
// code and by passkey, carries novalidate, as the browsers' own check
// refuses letters beyond ASCII before the @, and the server takes such
// an address.
func TestAddressFormsLeaveTheCheckToTheServer(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{mail: true})
	ana := p.writer("ana", account.RoleUser)
	p.offering(ana)
	pia := p.account("pia", account.RoleUser)
	p.totp(pia)
	cora := p.account("cora", account.RoleUser)
	p.passkey(cora)
	pages := []struct {
		name string
		path string
		with []*http.Cookie
	}{
		{"the blog's page", "/ana/", nil},
		{"the address page by code", "/account/email", []*http.Cookie{p.signIn(pia, auth.MethodPasswordTOTP, firefoxOnMac)}},
		{"the address page by passkey", "/account/email", []*http.Cookie{p.signIn(cora, auth.MethodPasskey, firefoxOnMac)}},
	}
	for _, c := range pages {
		_, doc := p.page(c.path, http.StatusOK, c.with...)
		found := 0
		for _, f := range all(doc, "form") {
			if !slices.ContainsFunc(all(f, "input"), func(in *html.Node) bool { return valueOfAttr(in, "type") == "email" }) {
				continue
			}
			found++
			if _, ok := attr(f, "novalidate"); !ok {
				t.Errorf("%s: the form to %q has an address field but no novalidate", c.name, valueOfAttr(f, "action"))
			}
		}
		if found == 0 {
			t.Errorf("%s has no form with an address field", c.name)
		}
	}
	if w := p.subscribe(ana, "élodie@example.org"); w.Code != http.StatusSeeOther {
		t.Errorf("élodie@example.org = %d, want 303", w.Code)
	}
}

// TestEmailPageWrongPasskey: the email page says that a passkey that
// proves nothing did not work, and speaks of no code.
func TestEmailPageWrongPasskey(t *testing.T) {
	t.Parallel()
	l := msg.English
	p := newPisati(t, options{mail: true})
	cora := p.enrolPasskey("cora")
	full := p.signIn(cora, auth.MethodPasskey, firefoxOnMac)
	opts, flow := p.options("/account/confirm/passkey/options", full)
	unverified, err := p.authn.Get(opts, nil, passkeytest.Answer{Unverified: true})
	if err != nil {
		t.Fatal(err)
	}
	w := p.ceremony("/account/email", unverified, url.Values{"email": {"cora@example.org"}}, full, flow)
	got := text(parse(t, w))
	if w.Code != http.StatusOK || !strings.Contains(got, msg.PasskeyFailed(l)) || strings.Contains(got, msg.EmailWrongCode(l)) {
		t.Errorf("a passkey that proves nothing = %d, and the page says %q; want 200 and %q", w.Code, got, msg.PasskeyFailed(l))
	}
}
