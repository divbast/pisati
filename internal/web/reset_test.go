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
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/web/msg"

	"golang.org/x/net/html"
)

// resetPhrase is the new password the reset tests set.
const resetPhrase = "a new password that is long enough"

// resetFields returns the reset link's form: raw as the new password, and
// code, when not "", as the second factor's code.
func resetFields(raw, code string) url.Values {
	v := url.Values{}
	v.Set("password", raw)
	if code != "" {
		v.Set("current-code", code)
	}
	return v
}

// resetLink gives a a reset link, live for app.ResetLinkLife from the
// site's clock, as the dispatcher does when it sends the reset message,
// and returns its path.
func (p *pisati) resetLink(a account.Account) string {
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
	p.exec(`INSERT INTO reset_tokens (user_id, token, made_at, expires_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (user_id) DO UPDATE SET token = excluded.token, expires_at = excluded.expires_at`,
		a.ID, d[:], p.clock().UnixMilli(), p.clock().Add(app.ResetLinkLife).UnixMilli())
	return "/login/reset/" + s
}

// TestResetAnswersAreIdentical: a name no account has, an account with no
// address, an address waiting unconfirmed, a passkey-only account's
// address, a disabled account and one that may reset each get the same
// answer, byte for byte: 303 to the page that says a link may be on its
// way, which reads the same. Each writes one mail window; only the last
// queues the link's message.
func TestResetAnswersAreIdentical(t *testing.T) {
	t.Parallel()
	var answers, landings []*httptest.ResponseRecorder
	for _, c := range []struct {
		typed string
		want  []string
	}{
		{"nobody", nil},
		{"nora", nil},
		{"una@example.org", nil},
		{"cora@example.org", nil},
		{"dora", nil},
		{"pia@example.org", []string{"reset"}},
	} {
		p := newPisati(t, options{mail: true})
		pia, _ := p.withCode("pia")
		p.giveAddress(pia, "pia@example.org")
		p.withCode("nora")
		una, unaKey := p.withCode("una")
		if w := p.post("/account/email", url.Values{"email": {"una@example.org"}, "current-code": {p.code(unaKey)}},
			p.signIn(una, auth.MethodPasswordTOTP, firefoxOnMac)); w.Code != http.StatusSeeOther {
			t.Fatalf("una's request for an address: %d", w.Code)
		}
		cora := p.account("cora", account.RoleUser)
		p.passkey(cora)
		p.giveAddress(cora, "cora@example.org")
		dora, _ := p.withCode("dora")
		p.giveAddress(dora, "dora@example.org")
		p.exec(`UPDATE users SET state = 'disabled' WHERE id = ?`, dora.ID)
		p.exec(`DELETE FROM mail_outbox`)
		p.exec(`DELETE FROM mail_windows`)

		w := p.post("/login/reset", url.Values{"username": {c.typed}})
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/login/reset?sent" {
			t.Errorf("%s: %d to %q, want 303 to /login/reset?sent", c.typed, w.Code, w.Header().Get("Location"))
		}
		answers = append(answers, unNonced(w))
		if got := p.outboxKinds(); !slices.Equal(got, c.want) {
			t.Errorf("%s: outbox %q, want %q", c.typed, got, c.want)
		}
		if n := p.count(`SELECT count(*) FROM mail_windows WHERE purpose = 'reset'`); n != 1 {
			t.Errorf("%s: %d reset windows written, want 1", c.typed, n)
		}
		landings = append(landings, unNonced(p.do(request{target: "/login/reset?sent"})))
	}
	for i := range answers[1:] {
		sameAnswer(t, fmt.Sprintf("request %d", i+2), answers[0], answers[i+1])
		sameAnswer(t, fmt.Sprintf("the page after request %d", i+2), landings[0], landings[i+1])
	}
	if got := text(parse(t, landings[0])); !strings.Contains(got, msg.ResetSent(msg.English)) {
		t.Errorf("the page after a request does not say a link may be on its way:\n%s", got)
	}
}

// TestResetGetChangesNothing: the link's page, fetched twice, by HEAD and
// as a prefetch, changes nothing anywhere, and the link still works after.
func TestResetGetChangesNothing(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{mail: true})
	pia, key := p.withCode("pia")
	p.giveAddress(pia, "pia@example.org")
	link := p.resetLink(pia)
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
		t.Errorf("the link's page changed the database:\n%s\nwant:\n%s", after, before)
	}
	w, doc := p.page(link, http.StatusOK)
	wantCache(t, w, noStore, "the reset link's page")
	if got := w.Header().Get("Referrer-Policy"); got != "no-referrer" {
		t.Errorf("the reset link's page has Referrer-Policy %q, want no-referrer", got)
	}
	l := msg.English
	if got := text(doc); !strings.Contains(got, msg.ResetFormTitle(l)) || !strings.Contains(got, msg.ResetCodeLabel(l)) {
		t.Errorf("the link's page says %q", got)
	}
	w = p.post(link, resetFields(resetPhrase, p.code(key)))
	if got := text(parse(t, w)); w.Code != http.StatusOK || !strings.Contains(got, msg.ResetDone(l)) {
		t.Errorf("the link's form after its page was fetched: %d, %q", w.Code, got)
	}
}

// TestResetFormAnswers: the form refuses the new password alone and a
// wrong code, saying so, and a password the rules refuse beside its
// field; too many wrong codes is 429, saying how long to wait; the right
// code sets the password, after which the link no longer works.
func TestResetFormAnswers(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{mail: true})
	pia, key := p.withCode("pia")
	p.giveAddress(pia, "pia@example.org")
	link := p.resetLink(pia)
	l := msg.English
	for what, form := range map[string]url.Values{
		"the password alone": resetFields(resetPhrase, ""),
		"a wrong code":       resetFields(resetPhrase, p.otherCode()),
	} {
		w := p.post(link, form)
		if got := text(parse(t, w)); w.Code != http.StatusOK || !strings.Contains(got, msg.ResetWrong(l)) {
			t.Errorf("%s: %d, %q; want the page saying %q", what, w.Code, got, msg.ResetWrong(l))
		}
	}
	w := p.post(link, resetFields("short", p.code(key)))
	if got := text(parse(t, w)); w.Code != http.StatusOK || !strings.Contains(got, msg.PasswordTooShort(l)) {
		t.Errorf("a short password: %d, %q", w.Code, got)
	}
	var held *httptest.ResponseRecorder
	for range 20 {
		if held = p.post(link, resetFields(resetPhrase, p.otherCode())); held.Code == http.StatusTooManyRequests {
			break
		}
	}
	if held.Code != http.StatusTooManyRequests || held.Header().Get("Retry-After") == "" ||
		!strings.Contains(text(parse(t, held)), "Too many tries.") {
		t.Errorf("many wrong codes: %d, Retry-After %q, %q", held.Code, held.Header().Get("Retry-After"), text(parse(t, held)))
	}
}

// TestResetDone: the right code sets the password and says so; the link
// then no longer works.
func TestResetDone(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{mail: true})
	pia, key := p.withCode("pia")
	p.giveAddress(pia, "pia@example.org")
	session := p.signIn(pia, auth.MethodPasswordTOTP, firefoxOnMac)
	link := p.resetLink(pia)
	l := msg.English
	w := p.post(link, resetFields(resetPhrase, p.code(key)))
	if got := text(parse(t, w)); w.Code != http.StatusOK || !strings.Contains(got, msg.ResetDone(l)) {
		t.Fatalf("the right code: %d, %q", w.Code, got)
	}
	if p.loads(session.Value) {
		t.Error("pia's session outlived the reset")
	}
	for what, w := range map[string]*httptest.ResponseRecorder{
		"its page": p.do(request{target: link}), "its form": p.post(link, resetFields(resetPhrase, "")),
	} {
		if got := text(parse(t, w)); w.Code != http.StatusOK || !strings.Contains(got, msg.LinkGoneTitle(l)) {
			t.Errorf("the spent link, %s: %d, %q", what, w.Code, got)
		}
	}
}

// TestResetPageHiddenWhenMailOff: with mail off the sign-in page has no
// link to the reset page, which is not there, and a link's page says it no
// longer works; with mail on, the sign-in page links to it, and it asks
// for a username or an address.
func TestResetPageHiddenWhenMailOff(t *testing.T) {
	t.Parallel()
	l := msg.English
	for _, on := range []bool{false, true} {
		p := newPisati(t, options{mail: on})
		_, doc := p.page("/login", http.StatusOK)
		linked := slices.ContainsFunc(all(doc, "a"), func(a *html.Node) bool {
			href, _ := attr(a, "href")
			return href == "/login/reset" && text(a) == msg.ForgotLink(l)
		})
		if linked != on {
			t.Errorf("mail on %t: the sign-in page links to the reset page: %t", on, linked)
		}
		if on {
			_, doc = p.page("/login/reset", http.StatusOK)
			if got := text(doc); !strings.Contains(got, msg.ResetLabel(l)) || !strings.Contains(got, msg.ResetNoMail(l)) {
				t.Errorf("the reset page says %q", got)
			}
			continue
		}
		p.page("/login/reset", http.StatusNotFound)
		if w := p.post("/login/reset", url.Values{"username": {"pia"}}); w.Code != http.StatusNotFound &&
			w.Code != http.StatusMethodNotAllowed {
			t.Errorf("a post to the reset page with mail off: %d", w.Code)
		}
		_, doc = p.page("/login/reset/"+strings.Repeat("A", 43), http.StatusOK)
		if got := text(doc); !strings.Contains(got, msg.LinkGoneTitle(l)) {
			t.Errorf("a reset link's page with mail off says %q", got)
		}
	}
}

// TestNoScriptPasskeyLine: the link's page of an account that gives a
// passkey runs the passkey ceremony, its options asked of the link's own
// path, which answers them, and says in a noscript line that it needs
// JavaScript; the page of an account that gives a code has no such line.
func TestNoScriptPasskeyLine(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{mail: true})
	l := msg.English
	cora := p.account("cora", account.RoleUser)
	p.password(cora, phrase)
	p.passkey(cora)
	p.giveAddress(cora, "cora@example.org")
	link := p.resetLink(cora)
	w, doc := p.page(link, http.StatusOK)
	noscripts := all(doc, "noscript")
	if len(noscripts) != 1 || !strings.Contains(w.Body.String(), msg.ResetPasskeyNoScript(l)) {
		t.Errorf("the passkey account's link page has %d noscript elements, want one saying %q:\n%s", len(noscripts),
			msg.ResetPasskeyNoScript(l), w.Body)
	}
	forms := byAttr(doc, "form", "data-passkey", "get")
	if len(forms) != 1 {
		t.Fatalf("the page has %d passkey forms, want 1", len(forms))
	}
	if got, _ := attr(forms[0], "data-options"); got != link+"?step=options" {
		t.Errorf("the form asks for its options at %q, want %q", got, link+"?step=options")
	}
	if !slices.ContainsFunc(all(forms[0], "input"), func(in *html.Node) bool {
		name, _ := attr(in, "name")
		return name == "password"
	}) {
		t.Error("the passkey form does not post the new password")
	}
	if got := text(doc); !strings.Contains(got, msg.ResetPasskeyHint(l)) {
		t.Errorf("the page says %q", got)
	}
	p.options(link + "?step=options")
	for _, q := range []string{"?step=other", "?step=options&step=options", "?x=1"} {
		if w := p.do(request{method: http.MethodPost, target: link + q}); w.Code != http.StatusNotFound {
			t.Errorf("a post to the link with the query %s: %d, want 404", q, w.Code)
		}
	}

	pia, _ := p.withCode("pia")
	p.giveAddress(pia, "pia@example.org")
	piaLink := p.resetLink(pia)
	_, doc = p.page(piaLink, http.StatusOK)
	if n := len(all(doc, "noscript")); n != 0 {
		t.Errorf("the code account's link page has %d noscript elements, want none", n)
	}
	if w := p.do(request{method: http.MethodPost, target: piaLink + "?step=options"}); w.Code != http.StatusNotFound {
		t.Errorf("passkey options for an account that gives a code: %d, want 404", w.Code)
	}
}

// TestResetLinkWithQuery: a reset link a mail client opens with a query
// added, such as utm_source, shows its form, which posts to the link's
// path alone, so that the right code still sets the password.
func TestResetLinkWithQuery(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{mail: true})
	pia, key := p.withCode("pia")
	p.giveAddress(pia, "pia@example.org")
	link := p.resetLink(pia)
	_, doc := p.page(link+"?utm_source=x", http.StatusOK)
	form := one(t, slices.DeleteFunc(all(doc, "form"), func(f *html.Node) bool {
		_, theme := attr(f, "data-theme-form")
		return theme
	}), "reset forms")
	action := valueOfAttr(form, "action")
	if action != link {
		t.Fatalf("the form posts to %q, want the link's path, %q", action, link)
	}
	w := p.post(action, resetFields(resetPhrase, p.code(key)))
	if got := text(parse(t, w)); w.Code != http.StatusOK || !strings.Contains(got, msg.ResetDone(msg.English)) {
		t.Errorf("the right code, posted to the form's action: %d, %q", w.Code, got)
	}
}

// TestResetHiddenWhenPasswordsOff: with mail on and password sign-in off,
// the reset page is not there, and a reset link, even one made while it
// was on, says it no longer works, its form setting nothing.
func TestResetHiddenWhenPasswordsOff(t *testing.T) {
	t.Parallel()
	l := msg.English
	p := newPisati(t, options{mail: true, oidc: true, passwords: config.PasswordSignInOff})
	p.page("/login/reset", http.StatusNotFound)
	if w := p.post("/login/reset", url.Values{"username": {"pia"}}); w.Code != http.StatusNotFound &&
		w.Code != http.StatusMethodNotAllowed {
		t.Errorf("a post to the reset page with password sign-in off: %d", w.Code)
	}
	pia, key := p.withCode("pia")
	p.giveAddress(pia, "pia@example.org")
	link := p.resetLink(pia)
	if _, doc := p.page(link, http.StatusOK); !strings.Contains(text(doc), msg.LinkGoneTitle(l)) {
		t.Errorf("a reset link's page with password sign-in off says %q", text(doc))
	}
	w := p.post(link, resetFields(resetPhrase, p.code(key)))
	if got := text(parse(t, w)); w.Code != http.StatusOK || !strings.Contains(got, msg.LinkGoneTitle(l)) {
		t.Errorf("a reset link's form with password sign-in off: %d, %q", w.Code, got)
	}
	if n := p.count(`SELECT count(*) FROM reset_tokens`); n != 1 {
		t.Errorf("%d reset tokens left, want the link unspent", n)
	}
}
