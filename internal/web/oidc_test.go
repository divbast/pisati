// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// providerButtons returns the forms of doc that post to action, whose
// one button says text.
func providerButtons(doc *html.Node, action, label string) []*html.Node {
	var found []*html.Node
	for _, f := range byAttr(doc, "form", "action", action) {
		for _, b := range all(f, "button") {
			if strings.TrimSpace(text(b)) == label {
				found = append(found, f)
			}
		}
	}
	return found
}

// openSignup sets the site's sign-up mode to open.
func (p *pisati) openSignup() {
	p.t.Helper()
	if _, err := p.settings.Change(p.t.Context(), func(s *account.Settings) error {
		s.Signup = account.SignupOpen
		return nil
	}); err != nil {
		p.t.Fatal(err)
	}
}

// startProvider posts the sign-in page's provider button, with cookies,
// and returns the answer, the authorize URL its page sends the browser
// to, and its flow cookie.
func (p *pisati) startProvider(target string, form url.Values, cookies ...*http.Cookie) (string, *http.Cookie) {
	p.t.Helper()
	w := p.post(target, form, cookies...)
	if w.Code != http.StatusOK {
		p.t.Fatalf("POST %s = %d, want 200; body:\n%s", target, w.Code, w.Body.String())
	}
	doc := parse(p.t, w)
	var to string
	for _, m := range byAttr(doc, "meta", "http-equiv", "refresh") {
		content, _ := attr(m, "content")
		after, ok := strings.CutPrefix(content, "0;url=")
		if !ok {
			p.t.Fatalf("the meta refresh's content is %q, want 0;url= and the provider's URL", content)
		}
		to = after
	}
	if to == "" {
		p.t.Fatal("the page holds no meta refresh")
	}
	flow, ok := setCookie(p.t, w, p.flows.CookieName())
	if !ok {
		p.t.Fatal("the start set no flow cookie")
	}
	return to, flow
}

// callback brings the provider's answer to the authorize URL to back to
// the site, with the flow cookie and cookies.
// followAnswer fails the test unless w, the answer to a callback, sends the
// browser on to the answer page, and returns that page as the browser
// gets it, with cookies and those w sets.
func (p *pisati) followAnswer(w *httptest.ResponseRecorder, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	p.t.Helper()
	loc := w.Header().Get("Location")
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(loc, "/oidc/answer?") {
		p.t.Fatalf("the callback = %d to %q, want 303 to the answer page", w.Code, loc)
	}
	return p.do(request{target: loc, cookies: withSet(w, cookies)})
}

// withSet returns cookies, each replaced by the one of its name that w
// sets, and with every other w sets, as a browser holds them after w;
// those w expires are left out.
func withSet(w *httptest.ResponseRecorder, cookies []*http.Cookie) []*http.Cookie {
	held := map[string]*http.Cookie{}
	for _, c := range cookies {
		held[c.Name] = c
	}
	for _, c := range w.Result().Cookies() {
		if c.MaxAge < 0 {
			delete(held, c.Name)
			continue
		}
		held[c.Name] = c
	}
	out := make([]*http.Cookie, 0, len(held))
	for _, c := range held {
		out = append(out, c)
	}
	return out
}

func (p *pisati) callback(to string, flow *http.Cookie, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	p.t.Helper()
	t, ok := p.t.(*testing.T)
	if !ok {
		p.t.Fatal("a callback needs a test's *testing.T")
	}
	target := p.fake.follow(t, to)
	return p.do(request{target: target, cookies: append([]*http.Cookie{flow}, cookies...)})
}

func TestProviderButton(t *testing.T) {
	t.Parallel()
	l := msg.English

	p := newPisati(t, options{oidc: true})
	_, doc := p.page("/login?next=%2Faccount%2Finvites", http.StatusOK)
	forms := providerButtons(doc, "/oidc/start", msg.ProviderSignInButton(l, "Example ID"))
	if len(forms) != 1 {
		t.Fatalf("the sign-in page has %d provider buttons, want 1", len(forms))
	}
	if next := byAttr(forms[0], "input", "name", "next"); len(next) != 1 {
		t.Error("the provider's form does not carry the page's next")
	}

	none := newPisati(t, options{})
	_, doc = none.page("/login", http.StatusOK)
	if forms := byAttr(doc, "form", "action", "/oidc/start"); len(forms) != 0 {
		t.Error("a site with no provider offers a provider's button")
	}
	if w := none.post("/oidc/start", url.Values{}); w.Code != http.StatusNotFound {
		t.Errorf("POST /oidc/start with no provider = %d, want 404", w.Code)
	}
}

func TestProviderStartPage(t *testing.T) {
	t.Parallel()
	l := msg.English

	p := newPisati(t, options{oidc: true})
	w := p.post("/oidc/start", url.Values{"next": {"/account/invites"}})
	if w.Code != http.StatusOK {
		t.Fatalf("POST /oidc/start = %d, want 200, as a meta refresh, not a redirect", w.Code)
	}
	wantCache(t, w, noStore, "the page that sends the browser to the provider")
	if rp := w.Header().Get("Referrer-Policy"); rp != "no-referrer" {
		t.Errorf("Referrer-Policy = %q, want no-referrer", rp)
	}
	if loc := w.Header().Get("Location"); loc != "" {
		t.Errorf("the start answers with a Location, %q", loc)
	}
	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "form-action 'self'") {
		t.Errorf("the start's policy %q no longer holds form-action 'self'", csp)
	}
	to, _ := p.startProvider("/oidc/start", url.Values{})
	u, err := url.Parse(to)
	if err != nil || !strings.HasPrefix(to, p.fake.issuer+"/authorize?") || u.Query().Get("code_challenge_method") != "S256" {
		t.Errorf("the meta refresh goes to %q, want the provider's authorize endpoint", to)
	}
	doc := parse(t, w)
	links := all(doc, "a")
	found := false
	for _, a := range links {
		href, _ := attr(a, "href")
		if strings.HasPrefix(href, p.fake.issuer+"/authorize?") && text(a) == msg.ProviderSignInButton(l, "Example ID") {
			found = true
		}
	}
	if !found {
		t.Error("the page holds no plain link to the provider, saying Sign in with Example ID")
	}
}

func TestProviderCallback(t *testing.T) {
	t.Parallel()
	l := msg.English

	t.Run("a sign-in", func(t *testing.T) {
		t.Parallel()

		p := newPisati(t, options{oidc: true})
		p.openSignup()
		p.fake.set(map[string]any{"preferred_username": "xena", "amr": []string{"mfa"}})
		to, flow := p.startProvider("/oidc/start", url.Values{"next": {"/account/invites"}})
		w := p.callback(to, flow)
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/account/invites" {
			t.Fatalf("the callback = %d to %q, want 303 to the page next named", w.Code, w.Header().Get("Location"))
		}
		wantCache(t, w, noStore, "the callback")
		sid, ok := setCookie(t, w, p.sessions.CookieName())
		if !ok || !p.loads(sid.Value) {
			t.Error("the callback set no session cookie of a live session")
		}
		if _, ok := setCookie(t, w, p.throttle.CookieName()); !ok {
			t.Error("the callback set no device cookie")
		}
	})

	t.Run("a refusal", func(t *testing.T) {
		t.Parallel()

		p := newPisati(t, options{oidc: true})
		to, flow := p.startProvider("/oidc/start", url.Values{})
		target := p.fake.follow(t, to)
		target = strings.Replace(target, "state=", "state=x", 1)
		answered := p.do(request{target: target, cookies: []*http.Cookie{flow}})
		w := p.followAnswer(answered, flow)
		if w.Code != http.StatusOK || !strings.Contains(text(parse(t, w)), msg.ProviderFailed(l, "Example ID")) {
			t.Errorf("a callback of another state = %d, want the sign-in page saying %q", w.Code,
				msg.ProviderFailed(l, "Example ID"))
		}
		if c, ok := setCookie(t, answered, p.flows.CookieName()); !ok || c.MaxAge >= 0 {
			t.Error("a refused callback does not expire the flow cookie")
		}
	})

	t.Run("a username to choose", func(t *testing.T) {
		t.Parallel()

		p := newPisati(t, options{oidc: true})
		p.openSignup()
		p.account("taken", account.RoleUser)
		p.fake.set(map[string]any{"preferred_username": "taken"})
		to, flow := p.startProvider("/oidc/start", url.Values{})
		w := p.callback(to, flow)
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/oidc/username" {
			t.Fatalf("the callback = %d to %q, want 303 to /oidc/username", w.Code, w.Header().Get("Location"))
		}
		choose, ok := setCookie(t, w, p.flows.CookieName())
		if !ok {
			t.Fatal("no flow cookie for the username's step")
		}
		_, doc := p.page("/oidc/username", http.StatusOK, choose)
		if h := text(one(t, all(doc, "h1"), "h1")); h != msg.ChooseUsernameTitle(l) {
			t.Errorf("the page is headed %q, want %q", h, msg.ChooseUsernameTitle(l))
		}
		if !strings.Contains(text(doc), msg.ChooseUsernameIntro(l, "Example ID")) {
			t.Error("the page does not say why it asks")
		}
		w2 := p.post("/oidc/username", url.Values{"username": {"taken"}}, choose)
		if w2.Code != http.StatusOK || !strings.Contains(text(parse(t, w2)), msg.InvalidReason(l, app.Taken)) {
			t.Errorf("a name taken = %d, want the page again saying %q", w2.Code, msg.InvalidReason(l, app.Taken))
		}
		w2 = p.post("/oidc/username", url.Values{"username": {"  yuri  "}}, choose)
		if w2.Code != http.StatusSeeOther {
			t.Fatalf("a free name = %d, want 303", w2.Code)
		}
		if _, found, err := p.accounts.Find(t.Context(), mustUsername(t, "yuri")); err != nil || !found {
			t.Errorf("Find(yuri) = %t, %v; want the account made", found, err)
		}
		// Any other browser is sent to sign in.
		if w := p.do(request{target: "/oidc/username"}); w.Code != http.StatusSeeOther {
			t.Errorf("GET /oidc/username with no flow = %d, want 303", w.Code)
		}
	})

	t.Run("sign-up closed", func(t *testing.T) {
		t.Parallel()

		p := newPisati(t, options{oidc: true})
		p.fake.set(map[string]any{"preferred_username": "zed"})
		to, flow := p.startProvider("/oidc/start", url.Values{})
		w := p.followAnswer(p.callback(to, flow))
		if w.Code != http.StatusForbidden || !strings.Contains(text(parse(t, w)), msg.SignupClosed(l)) {
			t.Errorf("a first sign-in while closed = %d, want 403 saying %q", w.Code, msg.SignupClosed(l))
		}
	})
}

// mustUsername returns s as a Username.
func mustUsername(t *testing.T, s string) account.Username {
	t.Helper()
	u, err := account.ParseUsername(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestAccountLinksProvider(t *testing.T) {
	t.Parallel()
	l := msg.English

	p := newPisati(t, options{oidc: true})
	_, sid := p.linker("ada")
	_, doc := p.page("/account", http.StatusOK, sid)
	if forms := providerButtons(doc, "/account/oidc/link", msg.LinkButton(l)); len(forms) != 1 {
		t.Fatalf("the security page has %d Link buttons, want 1", len(forms))
	}
	p.fake.set(map[string]any{"sub": "ada-at-provider"})
	to, flow := p.startProvider("/account/oidc/link", linkForm(), sid)
	w := p.callback(to, flow, sid)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/account?changed" {
		t.Fatalf("the link's callback = %d to %q, want 303 to /account?changed", w.Code, w.Header().Get("Location"))
	}
	now, ok := setCookie(t, w, p.sessions.CookieName())
	if !ok {
		t.Fatal("the link gave the session no new cookie")
	}
	_, doc = p.page("/account", http.StatusOK, now)
	if !strings.Contains(text(doc), msg.ProviderLinked(l, "Example ID")) {
		t.Errorf("the security page does not say %q", msg.ProviderLinked(l, "Example ID"))
	}
	if forms := providerButtons(doc, "/account/oidc/unlink", msg.UnlinkButton(l)); len(forms) != 1 {
		t.Fatalf("the security page has %d Unlink buttons, want 1", len(forms))
	}
	_, doc = p.page("/account/confirm", http.StatusOK, now)
	if forms := providerButtons(doc, "/account/confirm/oidc", msg.ProviderSignInButton(l, "Example ID")); len(forms) != 1 {
		t.Errorf("the confirm page of a linked account has %d provider buttons, want 1", len(forms))
	}
	w2 := p.post("/account/oidc/unlink", linkForm(), now)
	if w2.Code != http.StatusSeeOther || w2.Header().Get("Location") != "/account?changed" {
		t.Errorf("Unlink = %d to %q, want 303 to /account?changed", w2.Code, w2.Header().Get("Location"))
	}

	t.Run("a link with no session goes to sign in", func(t *testing.T) {
		t.Parallel()

		if w := p.post("/account/oidc/link", url.Values{}); w.Code != http.StatusSeeOther ||
			!strings.HasPrefix(w.Header().Get("Location"), "/login") {
			t.Errorf("POST /account/oidc/link with no session = %d to %q, want 303 to sign in", w.Code,
				w.Header().Get("Location"))
		}
	})
}

func TestInviteOffersProvider(t *testing.T) {
	t.Parallel()
	l := msg.English

	p := newPisati(t, options{oidc: true})
	_, invite := p.operatorInvite(1)
	tok := invite.Reveal()
	w0, doc := p.page("/invite/"+tok, http.StatusOK)
	var forms []*html.Node
	for _, f := range all(doc, "form") {
		if via := byAttr(f, "input", "name", "via"); len(via) == 1 {
			forms = append(forms, f)
		}
	}
	if len(forms) != 1 || !strings.Contains(text(forms[0]), msg.ProviderSignInButton(l, "Example ID")) {
		t.Fatalf("the invite's page has %d provider forms, want 1", len(forms))
	}
	if strings.Contains(w0.Body.String(), tok) {
		t.Error("the invite's page writes its token")
	}
	p.fake.set(map[string]any{"preferred_username": "bea", "amr": []string{"mfa"}})
	to, flow := p.startProvider("/invite/"+tok, url.Values{"via": {"provider"}})
	if w := p.callback(to, flow); w.Code != http.StatusSeeOther {
		t.Errorf("an invite's sign-in with the provider = %d, want 303, signed in, though sign-up is closed", w.Code)
	}
}

// linkerPhrase is the password of the accounts the tests link through
// the security page.
const linkerPhrase = "a passphrase of some length"

// linkForm is what the security page's Link and Unlink forms post for an
// account whose password is linkerPhrase: its current password.
func linkForm() url.Values {
	return url.Values{string(app.FieldCurrentPassword): {linkerPhrase}}
}

// linker makes the account name, with the password linkerPhrase and an
// app, and returns it with a full session's cookie, fresh, as the tests
// that link it through the security page need.
func (p *pisati) linker(name string) (account.Account, *http.Cookie) {
	p.t.Helper()
	a := p.account(name, account.RoleUser)
	p.password(a, linkerPhrase)
	p.totp(a)
	return a, p.signIn(a, auth.MethodPasswordTOTP, auth.Agent{})
}

// linked returns an account of p linked to the fake provider's account
// subject, as a link stores it, with a passkey, and a full session's
// cookie, fresh.
func (p *pisati) linked(name, subject string) (account.Account, *http.Cookie) {
	p.t.Helper()
	a := p.account(name, account.RoleUser)
	p.passkey(a)
	p.exec(`INSERT INTO oidc_identities (user_id, issuer, subject, created_at) VALUES (?, ?, ?, 1)`, a.ID, p.fake.issuer,
		subject)
	return a, p.signIn(a, auth.MethodPasskey, auth.Agent{})
}

func TestProviderAnswers(t *testing.T) {
	t.Parallel()
	l := msg.English

	t.Run("a step-up through the provider", func(t *testing.T) {
		t.Parallel()

		p := newPisati(t, options{oidc: true})
		_, sid := p.linked("bo", "bo-at-provider")
		p.fake.set(map[string]any{"sub": "bo-at-provider", "amr": []string{"mfa"}, "auth_time": time.Now().Unix()})
		to, flow := p.startProvider("/account/confirm/oidc", url.Values{"next": {"/account/invites"}}, sid)
		if q := mustQuery(t, to); q.Get("prompt") != "login" || q.Get("max_age") != "0" {
			t.Errorf("the step-up asked with prompt=%q max_age=%q, want login and 0", q.Get("prompt"), q.Get("max_age"))
		}
		w := p.callback(to, flow, sid)
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/account/invites" {
			t.Errorf("the step-up's callback = %d to %q, want 303 to the page next named", w.Code, w.Header().Get("Location"))
		}
	})

	t.Run("a step-up refused goes back to the confirm page", func(t *testing.T) {
		t.Parallel()

		p := newPisati(t, options{oidc: true})
		_, sid := p.linked("cy", "cy-at-provider")
		p.fake.set(map[string]any{"sub": "cy-at-provider", "amr": []string{"mfa"}})
		to, flow := p.startProvider("/account/confirm/oidc", url.Values{}, sid)
		w := p.followAnswer(p.callback(to, flow, sid), sid)
		if doc := parse(t, w); w.Code != http.StatusOK || text(one(t, all(doc, "h1"), "h1")) != msg.ConfirmTitle(l) ||
			!strings.Contains(text(doc), msg.ProviderFailed(l, "Example ID")) {
			t.Errorf("a step-up with no auth_time = %d, want the confirm page saying %q", w.Code, msg.ProviderFailed(l, "Example ID"))
		}
	})

	t.Run("a provider account in use", func(t *testing.T) {
		t.Parallel()

		p := newPisati(t, options{oidc: true})
		p.linked("di", "shared")
		_, sid := p.linker("ed")
		p.fake.set(map[string]any{"sub": "shared"})
		to, flow := p.startProvider("/account/oidc/link", linkForm(), sid)
		w := p.followAnswer(p.callback(to, flow, sid), sid)
		if w.Code != http.StatusOK || !strings.Contains(text(parse(t, w)), msg.ProviderInUse(l, "Example ID")) {
			t.Errorf("a link of an account in use = %d, want the account page saying %q", w.Code, msg.ProviderInUse(l, "Example ID"))
		}
	})

	t.Run("a second step", func(t *testing.T) {
		t.Parallel()

		p := newPisati(t, options{oidc: true})
		a, _ := p.linked("fi", "fi-at-provider")
		p.totp(a)
		p.fake.set(map[string]any{"sub": "fi-at-provider"})
		to, flow := p.startProvider("/oidc/start", url.Values{})
		if w := p.callback(to, flow); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/login/code" {
			t.Errorf("a sign-in of an account with TOTP = %d to %q, want 303 to the second step", w.Code,
				w.Header().Get("Location"))
		}
	})

	t.Run("a passkey to prove", func(t *testing.T) {
		t.Parallel()

		p := newPisati(t, options{oidc: true})
		p.linked("gu", "gu-at-provider")
		p.fake.set(map[string]any{"sub": "gu-at-provider"})
		to, flow := p.startProvider("/oidc/start", url.Values{})
		w := p.followAnswer(p.callback(to, flow))
		if w.Code != http.StatusOK || text(one(t, all(parse(t, w), "h1"), "h1")) != msg.ProveTitle(l) {
			t.Errorf("a sign-in of an account with a passkey alone = %d, want the page that asks for it", w.Code)
		}
	})

	t.Run("an application waits", func(t *testing.T) {
		t.Parallel()

		p := newPisati(t, options{oidc: true})
		p.mode(account.SignupApproval, account.InvitesByAdmins)
		p.fake.set(map[string]any{"preferred_username": "hal", "amr": []string{"mfa"}})
		to, flow := p.startProvider("/oidc/start", url.Values{})
		w := p.callback(to, flow)
		choose, ok := setCookie(t, w, p.flows.CookieName())
		if w.Code != http.StatusSeeOther || !ok {
			t.Fatalf("a first sign-in in approval mode = %d, want 303 to its note", w.Code)
		}
		_, doc := p.page("/oidc/username", http.StatusOK, choose)
		if len(byAttr(doc, "textarea", "name", "note")) != 1 {
			t.Error("the page asks for no note")
		}
		w = p.followAnswer(p.post("/oidc/username", url.Values{"username": {"hal"}, "note": {"I write."}}, choose))
		if w.Code != http.StatusOK || text(one(t, all(parse(t, w), "h1"), "h1")) != msg.WaitingTitle(l) {
			t.Errorf("the application = %d, want the waiting page", w.Code)
		}
	})

	t.Run("an unreachable provider", func(t *testing.T) {
		t.Parallel()

		p := newPisati(t, options{oidc: true})
		_, sid := p.linker("ivy")
		p.fake.srv.Close()
		want := msg.ProviderUnreachable(l, "Example ID")
		for target, form := range map[string]url.Values{"/oidc/start": {}, "/account/oidc/link": linkForm()} {
			w := p.post(target, form, sid)
			if w.Code != http.StatusOK || !strings.Contains(text(parse(t, w)), want) {
				t.Errorf("POST %s with the provider down = %d, want the page saying %q", target, w.Code, want)
			}
		}
	})
}

// mustQuery returns the query of the URL raw.
func mustQuery(t *testing.T, raw string) url.Values {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return u.Query()
}

func TestProviderRefusalsOnPages(t *testing.T) {
	t.Parallel()
	l := msg.English

	t.Run("an application with no note", func(t *testing.T) {
		t.Parallel()

		p := newPisati(t, options{oidc: true})
		p.mode(account.SignupApproval, account.InvitesByAdmins)
		p.fake.set(map[string]any{"preferred_username": "jan"})
		to, flow := p.startProvider("/oidc/start", url.Values{})
		choose, ok := setCookie(t, p.callback(to, flow), p.flows.CookieName())
		if !ok {
			t.Fatal("no flow cookie for the username's step")
		}
		w := p.post("/oidc/username", url.Values{"username": {"jan"}, "note": {"  "}}, choose)
		doc := parse(t, w)
		if w.Code != http.StatusOK || len(byAttr(doc, "p", "id", "note-error")) != 1 {
			t.Errorf("an application with no note = %d, want the page again saying so beside the note", w.Code)
		}
	})

	t.Run("a username step that has ended", func(t *testing.T) {
		t.Parallel()

		p := newPisati(t, options{oidc: true})
		w := p.followAnswer(p.post("/oidc/username", url.Values{"username": {"kim"}}))
		if w.Code != http.StatusOK || text(one(t, all(parse(t, w), "h1"), "h1")) != msg.StartOverTitle(l) {
			t.Errorf("a username with no flow = %d, want the page that says to start again", w.Code)
		}
	})

	t.Run("an unlink of the last way to sign in", func(t *testing.T) {
		t.Parallel()

		p := newPisati(t, options{oidc: true})
		p.openSignup()
		p.fake.set(map[string]any{"preferred_username": "lia", "amr": []string{"mfa"}})
		to, flow := p.startProvider("/oidc/start", url.Values{})
		sid, ok := setCookie(t, p.callback(to, flow), p.sessions.CookieName())
		if !ok {
			t.Fatal("the sign-in set no session")
		}
		w := p.post("/account/oidc/unlink", url.Values{}, sid)
		if w.Code != http.StatusOK || !strings.Contains(text(parse(t, w)), msg.LastMethodCannotGo(l)) {
			t.Errorf("an unlink of the last way to sign in = %d, want the page saying %q", w.Code, msg.LastMethodCannotGo(l))
		}
	})

	t.Run("a step-up with no session", func(t *testing.T) {
		t.Parallel()

		p := newPisati(t, options{oidc: true})
		if w := p.post("/account/confirm/oidc", url.Values{}); w.Code != http.StatusSeeOther {
			t.Errorf("POST /account/confirm/oidc with no session = %d, want 303 to sign in", w.Code)
		}
	})
}

// TestLinkFormsAskForTheCurrent: the security page's Link and Unlink
// forms each ask first for the account's current password, as a change of
// a passkey does. A wrong one gets the page again, saying so beside the
// form's field, and goes to no provider; with the right one, the link
// goes to the provider.
func TestLinkFormsAskForTheCurrent(t *testing.T) {
	t.Parallel()
	l := msg.English

	p := newPisati(t, options{oidc: true})
	_, sid := p.linker("una")
	_, doc := p.page("/account", http.StatusOK, sid)
	if fields := byAttr(doc, "input", "id", "link-provider-current"); len(fields) != 1 {
		t.Fatalf("the Link form has %d current-password fields, want 1", len(fields))
	}
	wrong := url.Values{string(app.FieldCurrentPassword): {"not una's password"}}
	w := p.post("/account/oidc/link", wrong, sid)
	if w.Code != http.StatusOK {
		t.Fatalf("a link with a wrong password = %d, want 200 and the page again", w.Code)
	}
	doc = parse(t, w)
	if len(byAttr(doc, "meta", "http-equiv", "refresh")) != 0 {
		t.Error("a link with a wrong password went to the provider")
	}
	field := byAttr(doc, "input", "id", "link-provider-current")
	invalid := ""
	if len(field) == 1 {
		invalid, _ = attr(field[0], "aria-invalid")
	}
	if invalid != "true" || !strings.Contains(text(doc), msg.ConfirmWrong(l)) {
		t.Errorf("a link with a wrong password: the field is not marked wrong, or the page does not say %q",
			msg.ConfirmWrong(l))
	}
	p.fake.set(map[string]any{"sub": "una-at-provider"})
	to, flow := p.startProvider("/account/oidc/link", linkForm(), sid)
	now, ok := setCookie(t, p.callback(to, flow, sid), p.sessions.CookieName())
	if !ok {
		t.Fatal("the link gave the session no new cookie")
	}
	_, doc = p.page("/account", http.StatusOK, now)
	if fields := byAttr(doc, "input", "id", "unlink-provider-current"); len(fields) != 1 {
		t.Fatalf("the Unlink form has %d current-password fields, want 1", len(fields))
	}
	if w := p.post("/account/oidc/unlink", wrong, now); w.Code != http.StatusOK ||
		!strings.Contains(text(parse(t, w)), msg.ConfirmWrong(l)) {
		t.Errorf("an unlink with a wrong password = %d, want 200 and the page saying %q", w.Code, msg.ConfirmWrong(l))
	}
}

// spendNewAccounts makes as many accounts through first sign-ins with
// the provider, in open mode, as the limit of new accounts lets one
// address make at once, failing the test unless each is made.
func (p *pisati) spendNewAccounts(t *testing.T) {
	t.Helper()
	p.openSignup()
	burst := httpx.NewAccountLimiterOptions().Burst
	for i := range burst {
		name := fmt.Sprintf("new-%d", i)
		p.fake.set(map[string]any{"sub": name + "-at-provider", "preferred_username": name, "amr": []string{"mfa"}})
		to, flow := p.startProvider("/oidc/start", url.Values{})
		w := p.callback(to, flow)
		if _, made := p.find(name); w.Code != http.StatusSeeOther || !made {
			t.Fatalf("new account %d of %d = %d, made %t; want 303 and the account", i+1, burst, w.Code, made)
		}
	}
}

// TestProviderAccountsPassTheNewAccountLimit: the accounts a first
// sign-in with the provider makes at once, in open mode, pass the limit
// of new accounts from one address, as the sign-up form's do: past it,
// the callback makes no account.
func TestProviderAccountsPassTheNewAccountLimit(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{oidc: true})
	p.spendNewAccounts(t)
	p.fake.set(map[string]any{"sub": "past-at-provider", "preferred_username": "past", "amr": []string{"mfa"}})
	to, flow := p.startProvider("/oidc/start", url.Values{})
	p.callback(to, flow)
	if _, made := p.find("past"); made {
		t.Error("a new account past the limit was made")
	}
}

// TestCallbackNewAccountRefusalRedirects: the callback whose account the
// limit of new accounts holds back answers, as every answer of the
// callback does, with a redirect to the answer page, which no cache
// keeps, so that the callback's address is never a page's; that page
// answers 429, with Retry-After, saying to try again later. The callback
// sent again redirects again, and is never answered in place.
func TestCallbackNewAccountRefusalRedirects(t *testing.T) {
	t.Parallel()
	l := msg.English

	p := newPisati(t, options{oidc: true})
	p.spendNewAccounts(t)
	p.fake.set(map[string]any{"sub": "past-at-provider", "preferred_username": "past", "amr": []string{"mfa"}})
	to, flow := p.startProvider("/oidc/start", url.Values{})
	a := p.answer(t, to, flow)
	wantNoAnswer(t, a)
	wantCache(t, a.w, noStore, "the callback held back")
	loc, err := url.Parse(a.w.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	if q := loc.Query(); loc.Path != "/oidc/answer" || q.Get("shown") != "too-many" || q.Get("purpose") != "sign-in" {
		t.Errorf("the callback held back sends the browser to %q, want /oidc/answer, shown too-many, for a sign-in", loc)
	}
	page := p.followAnswer(a.w, flow)
	retry, err := strconv.Atoi(page.Header().Get("Retry-After"))
	body := text(parse(t, page))
	if page.Code != http.StatusTooManyRequests || err != nil || retry <= 0 ||
		!strings.Contains(body, msg.TooManyTitle(l)) || !strings.Contains(body, msg.TooManyBody(l)) {
		t.Errorf("the answer page = %d, Retry-After %q; want 429, a wait above 0 s, and the page saying %q", page.Code,
			page.Header().Get("Retry-After"), msg.TooManyBody(l))
	}
	again := p.do(request{target: a.target, cookies: []*http.Cookie{flow}})
	if again.Code != http.StatusSeeOther {
		t.Errorf("the callback sent again = %d, want 303 to a page of its own", again.Code)
	}
	if _, made := p.find("past"); made {
		t.Error("a new account past the limit was made")
	}
}

// TestOIDCAnswerWithoutProvider: on a site that offers no provider, the
// page a provider's callback sends the browser on to is the site's 404
// page, whatever its query names.
func TestOIDCAnswerWithoutProvider(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	for _, query := range []string{"shown=failed&purpose=sign-in", "shown=too-many&purpose=sign-in&wait=60"} {
		w := p.do(request{target: "/oidc/answer?" + query})
		if w.Code != http.StatusNotFound || !strings.Contains(text(parse(t, w)), msg.NotFoundTitle(msg.English)) {
			t.Errorf("GET /oidc/answer?%s with no provider = %d, want the 404 page", query, w.Code)
		}
	}
}
