// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/net/html"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/passkeytest"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// options posts to path, a ceremony's options, with cookies, as the
// passkey script asks for them, and fails the test unless they come as
// JSON with 200; it returns them, and the flow cookie the answer sets,
// or the flow cookie of cookies when it sets none.
func (p *pisati) options(path string, cookies ...*http.Cookie) ([]byte, *http.Cookie) {
	p.t.Helper()
	w := p.do(request{method: http.MethodPost, target: path, cookies: cookies})
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/json" {
		p.t.Fatalf("POST %s = %d, %q; want 200 and JSON; body:\n%s", path, w.Code, w.Header().Get("Content-Type"),
			w.Body.String())
	}
	wantCache(p.t, w, noStore, "the options of "+path)
	flow, set := setCookie(p.t, w, "__Host-flow")
	if !set {
		for _, c := range cookies {
			if c.Name == "__Host-flow" {
				flow = c
			}
		}
	}
	return w.Body.Bytes(), flow
}

// ceremony posts form, with the response resp in its credential field, to
// path, as the passkey script submits its form, with cookies.
func (p *pisati) ceremony(path string, resp []byte, form url.Values, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	p.t.Helper()
	if form == nil {
		form = url.Values{}
	}
	form.Set("credential", string(resp))
	return p.post(path, form, cookies...)
}

// enrolPasskey makes the account name, which has no way to sign in yet,
// and sets it up with a passkey of the site's authenticator, as its first
// enrolment's page does, and returns the account.
func (p *pisati) enrolPasskey(name string) account.Account {
	p.t.Helper()
	a := p.account(name, account.RoleUser)
	p.exec(`UPDATE users SET enrolled_at = NULL WHERE id = ?`, a.ID)
	enrolling := p.signIn(a, auth.MethodEnrolment, firefoxOnMac)
	opts, flow := p.options("/enrol/passkey/options", enrolling)
	resp, err := p.authn.Create(opts, passkeytest.Answer{})
	if err != nil {
		p.t.Fatal(err)
	}
	w := p.ceremony("/enrol/passkey", resp, nil, enrolling, flow)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/account" {
		p.t.Fatalf("the enrolment's passkey = %d to %q, want 303 to /account; body:\n%s", w.Code,
			w.Header().Get("Location"), w.Body.String())
	}
	return a
}

// signInByPasskey signs in with the site's authenticator's newest passkey
// through the sign-in page's ceremony, as ans says, and returns the
// answer.
func (p *pisati) signInByPasskey(ans passkeytest.Answer, form url.Values) *httptest.ResponseRecorder {
	p.t.Helper()
	opts, flow := p.options("/login/passkey/options")
	resp, err := p.authn.Get(opts, nil, ans)
	if err != nil {
		p.t.Fatal(err)
	}
	return p.ceremony("/login/passkey", resp, form, flow)
}

// currentForm returns the form of the sign-in and security page that
// gives typed as the account's current password.
func currentForm(typed string) url.Values {
	v := url.Values{}
	v.Set(string(app.FieldCurrentPassword), typed)
	return v
}

// TestPasskeyOptions: each ceremony's options are POSTed, and answered as
// JSON that no cache keeps, with the flow cookie of a new ceremony; a GET
// finds the site's page that is not there; a POST from another origin is
// refused; and a body past 64 KiB is too large.
func TestPasskeyOptions(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	otto := p.enrolPasskey("otto")
	full := p.signIn(otto, auth.MethodPasskey, firefoxOnMac)
	nora := p.account("nora", account.RoleUser)
	enrolling := p.signIn(nora, auth.MethodEnrolment, firefoxOnMac)
	for path, cookies := range map[string][]*http.Cookie{
		"/login/passkey/options":           nil,
		"/enrol/passkey/options":           {enrolling},
		"/account/confirm/passkey/options": {full},
	} {
		t.Run(path, func(t *testing.T) {
			opts, flow := p.options(path, cookies...)
			if flow == nil || !json.Valid(opts) {
				t.Errorf("POST %s gave no flow cookie, or no JSON: %s", path, opts)
			}
			w := p.do(request{target: path, cookies: cookies})
			if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), msg.NotFoundTitle(msg.English)) {
				t.Errorf("GET %s = %d, want the site's 404 page", path, w.Code)
			}
			w = p.do(request{method: http.MethodPost, target: path, cookies: cookies, header: map[string]string{
				"Sec-Fetch-Site": "cross-site", "Origin": "https://elsewhere.example",
			}})
			if w.Code != http.StatusForbidden {
				t.Errorf("a POST of %s from another origin = %d, want 403", path, w.Code)
			}
			w = p.do(request{
				method: http.MethodPost, target: path, cookies: cookies,
				body: strings.Repeat("a", 64<<10+1),
			})
			if w.Code != http.StatusRequestEntityTooLarge {
				t.Errorf("a POST of %s with 64 KiB and a byte = %d, want 413", path, w.Code)
			}
		})
	}
}

// TestPasskeyFinishRefuses: a response that is not one is 400; one with
// no ceremony gets the page that says to start again; and a response sent
// a second time signs no one in.
func TestPasskeyFinishRefuses(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	p.enrolPasskey("otto")
	opts, flow := p.options("/login/passkey/options")
	resp, err := p.authn.Get(opts, nil, passkeytest.Answer{})
	if err != nil {
		t.Fatal(err)
	}
	if w := p.ceremony("/login/passkey", []byte("{not json"), nil, flow); w.Code != http.StatusBadRequest {
		t.Errorf("a response that is not JSON = %d, want 400", w.Code)
	}
	w := p.ceremony("/login/passkey", resp, nil)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), msg.StartOverTitle(msg.English)) {
		t.Errorf("a response with no ceremony = %d, want the page that says to start again", w.Code)
	}
	if w := p.ceremony("/login/passkey", resp, nil, flow); w.Code != http.StatusSeeOther {
		t.Fatalf("the response = %d, want 303", w.Code)
	}
	w = p.ceremony("/login/passkey", resp, nil, flow)
	if c, set := setCookie(t, w, "__Host-sid"); set && c.MaxAge > 0 {
		t.Errorf("the response sent again set a session: %d to %q", w.Code, w.Header().Get("Location"))
	}
}

// TestPasskeySignIn: a passkey signs its account in from the sign-in
// page, with a new session and a device cookie, to the page next names;
// one that proves nothing gets the sign-in page again, saying so.
func TestPasskeySignIn(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	p.enrolPasskey("otto")
	w := p.signInByPasskey(passkeytest.Answer{}, url.Values{"next": {"/account/invites"}})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/account/invites" {
		t.Fatalf("a passkey sign-in = %d to %q, want 303 to /account/invites", w.Code, w.Header().Get("Location"))
	}
	sid, ok := setCookie(t, w, "__Host-sid")
	if !ok || !p.loads(sid.Value) {
		t.Fatal("the passkey's sign-in set no live session")
	}
	if _, ok := setCookie(t, w, "__Host-device"); !ok {
		t.Error("the passkey's sign-in set no device cookie")
	}
	w = p.signInByPasskey(passkeytest.Answer{Unverified: true}, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("a refused passkey = %d, want 200", w.Code)
	}
	doc := parse(t, w)
	status := one(t, byAttr(doc, "p", "id", "passkey-sign-in-status"), "the passkey's status")
	if _, hidden := attr(status, "hidden"); hidden || text(status) != msg.PasskeyFailed(msg.English) {
		t.Errorf("the refused passkey's page says %q beside its button, hidden %t; want %q", text(status), hidden,
			msg.PasskeyFailed(msg.English))
	}
}

// TestPasskeySignInPage: the sign-in page offers a passkey first, by a
// form whose button the passkey script shows, as the heading of the
// password's form below it; it starts the browser's autofill only while
// the browser is in no flow of another kind; and its username field lets
// the browser fill a passkey in.
func TestPasskeySignInPage(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	_, doc := p.page("/login", http.StatusOK)
	form := one(t, byAttr(doc, "form", "data-passkey", "get"), "the passkey's form")
	for key, want := range map[string]string{
		"action": "/login/passkey", "data-options": "/login/passkey/options",
		"data-failed": msg.PasskeyFailed(msg.English), "data-unsupported": msg.PasskeyUnsupported(msg.English),
	} {
		if got, _ := attr(form, key); got != want {
			t.Errorf("the passkey's form has %s=%q, want %q", key, got, want)
		}
	}
	if _, autofill := attr(form, "data-autofill"); !autofill {
		t.Error("the sign-in page of a browser in no flow starts no autofill")
	}
	button := one(t, all(form, "button"), "the passkey's button")
	if _, hidden := attr(button, "hidden"); !hidden || text(button) != msg.PasskeySignInButton(msg.English) {
		t.Errorf("the passkey's button is %q, hidden %t; want %q, hidden", text(button), hidden,
			msg.PasskeySignInButton(msg.English))
	}
	heading := one(t, byAttr(doc, "h2", "data-passkey-shown", ""), "the password's heading")
	if _, hidden := attr(heading, "hidden"); !hidden || text(heading) != msg.PasswordSignInHeading(msg.English) {
		t.Errorf("the password's heading is %q, hidden %t", text(heading), hidden)
	}
	user := one(t, byAttr(doc, "input", "id", "username"), "the username field")
	if got, _ := attr(user, "autocomplete"); got != "username webauthn" {
		t.Errorf("the username field's autocomplete is %q, want username webauthn", got)
	}

	alice := p.account("alice", account.RoleUser)
	p.password(alice, phrase)
	p.totp(alice)
	w := p.post("/login", fields("alice", phrase, ""))
	flow, _ := setCookie(t, w, "__Host-flow")
	_, doc = p.page("/login", http.StatusOK, flow)
	form = one(t, byAttr(doc, "form", "data-passkey", "get"), "the passkey's form")
	if _, autofill := attr(form, "data-autofill"); autofill {
		t.Error("the sign-in page of a browser in its second step starts the autofill, which would end that step")
	}
}

// TestPasskeyPagesCarryScript: each page with a ceremony loads the
// passkey script, with the response's nonce and its integrity; a page
// with none does not.
func TestPasskeyPagesCarryScript(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	otto := p.enrolPasskey("otto")
	full := p.signIn(otto, auth.MethodPasskey, firefoxOnMac)
	nora := p.account("nora", account.RoleUser)
	enrolling := p.signIn(nora, auth.MethodEnrolment, firefoxOnMac)
	for _, tc := range []struct {
		target  string
		cookies []*http.Cookie
		want    bool
	}{
		{"/login", nil, true},
		{"/enrol", []*http.Cookie{enrolling}, true},
		{"/account/confirm", []*http.Cookie{full}, true},
		{"/account", []*http.Cookie{full}, true},
		{"/", nil, false},
		{"/signup", nil, false},
	} {
		w, doc := p.page(tc.target, http.StatusOK, tc.cookies...)
		var found *html.Node
		for _, s := range all(doc, "script") {
			if src, _ := attr(s, "src"); src == "/static/"+passkeyScript {
				found = s
			}
		}
		if found == nil {
			if tc.want {
				t.Errorf("%s loads no passkey script", tc.target)
			}
			continue
		}
		if !tc.want {
			t.Errorf("%s loads the passkey script", tc.target)
			continue
		}
		nonce, _ := attr(found, "nonce")
		integrity, _ := attr(found, "integrity")
		if nonce != nonceOf(t, w) || integrity != sri(build(manifest)[passkeyScript].Data) {
			t.Errorf("%s's passkey script has the nonce %q and integrity %q; want the response's and the file's",
				tc.target, nonce, integrity)
		}
	}
}

// TestScriptsOnlyWithTheirFields: a page loads the passkey script only
// when it holds a ceremony, and the strength script only when it holds a
// new password's field: the code page of an account with no passkey has
// no ceremony, nor the security page of an account that asks for its
// password before a change; the security page has no new password's
// field while password sign-in is off.
func TestScriptsOnlyWithTheirFields(t *testing.T) {
	t.Parallel()
	loads := func(doc *html.Node, file string) bool {
		return len(byAttr(doc, "script", "src", "/static/"+file)) == 1
	}
	p := newPisati(t, options{})
	alice := p.account("alice", account.RoleUser)
	p.password(alice, phrase)
	p.totp(alice)
	pia := p.account("pia", account.RoleUser)
	p.password(pia, phrase)
	p.totp(pia)
	p.passkey(pia)
	full := p.signIn(pia, auth.MethodPasswordTOTP, firefoxOnMac)
	for _, tc := range []struct {
		name, account string
		want          bool
	}{
		{"an account with no passkey", "alice", false},
		{"an account with a passkey", "pia", true},
	} {
		flow, _ := setCookie(t, p.post("/login", fields(tc.account, phrase, "")), "__Host-flow")
		_, doc := p.page("/login/code", http.StatusOK, flow)
		if got := loads(doc, passkeyScript); got != tc.want {
			t.Errorf("the code page of %s loads the passkey script: %t, want %t", tc.name, got, tc.want)
		}
	}
	_, doc := p.page("/account", http.StatusOK, full)
	if loads(doc, passkeyScript) {
		t.Error("the security page of an account that asks for its password loads the passkey script")
	}
	if !loads(doc, passwordScript) {
		t.Error("the security page with the form that changes the password loads no strength script")
	}

	off := newPisati(t, options{oidc: true, passwords: config.PasswordSignInOff})
	ivy := off.account("ivy", account.RoleUser)
	off.password(ivy, phrase)
	off.totp(ivy)
	off.passkey(ivy)
	_, doc = off.page("/account", http.StatusOK, off.signIn(ivy, auth.MethodPasskey, firefoxOnMac))
	if loads(doc, passwordScript) {
		t.Error("the security page with password sign-in off, which has no new password's field, loads the strength script")
	}
}

// TestPasskeysAtAnAddress: a site served at an IP address offers no
// passkeys: its sign-in page has no ceremony, and its ceremonies' paths
// are not there.
func TestPasskeysAtAnAddress(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{base: "http://127.0.0.1:8080"})
	w := p.do(request{target: "/login", host: "127.0.0.1:8080"})
	if w.Code != http.StatusOK {
		t.Fatalf("GET /login = %d", w.Code)
	}
	doc := parse(t, w)
	if forms := byAttr(doc, "form", "data-passkey", "get"); len(forms) != 0 {
		t.Error("a site at an IP address offers a passkey")
	}
	w = p.do(request{
		method: http.MethodPost, target: "/login/passkey/options", host: "127.0.0.1:8080",
		header: map[string]string{"Origin": "http://127.0.0.1:8080"},
	})
	if w.Code != http.StatusNotFound {
		t.Errorf("the options at an IP address = %d, want 404", w.Code)
	}
}

// TestPasskeySecurityPage: the sign-in and security page lists the
// account's passkeys, each with its name, when it was added and last
// used, and the forms that rename and remove it; it offers to add one;
// and asks an account whose one strong way to sign in is a single
// passkey to add another.
func TestPasskeySecurityPage(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	otto := p.enrolPasskey("otto")
	full := p.signIn(otto, auth.MethodPasskey, firefoxOnMac)
	_, doc := p.page("/account", http.StatusOK, full)
	section := one(t, byAttr(doc, "section", "aria-labelledby", "passkeys-heading"), "the passkeys' section")
	body := text(section)
	for _, want := range []string{
		msg.PasskeysHeading(msg.English), msg.SecondPasskeyPrompt(msg.English), "Passkey",
		msg.PasskeyNeverUsed(msg.English), "Added ",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the passkeys' section does not say %q:\n%s", want, body)
		}
	}
	infos, err := p.passkeys.List(t.Context(), otto.ID)
	if err != nil || len(infos) != 1 {
		t.Fatalf("List = %v, %v", infos, err)
	}
	id := infos[0].ID.String()
	rename := one(t, byAttr(section, "form", "action", "/account/passkeys/"+id+"/rename"), "the rename form")
	if name := one(t, byAttr(rename, "input", "name", "name"), "the name field"); name != nil {
		if v, _ := attr(name, "value"); v != "Passkey" {
			t.Errorf("the name field holds %q, want Passkey", v)
		}
	}
	remove := one(t, byAttr(section, "form", "action", "/account/passkeys/"+id+"/remove"), "the remove form")
	if ceremony, _ := attr(remove, "data-passkey"); ceremony != "get" {
		t.Errorf("a passkey-only account's remove form runs %q, want the step-up's ceremony", ceremony)
	}
	add := one(t, byAttr(section, "form", "action", "/account/passkeys"), "the add form")
	if ceremony, _ := attr(add, "data-passkey"); ceremony != "get" {
		t.Errorf("a passkey-only account's add form runs %q, want the step-up's ceremony", ceremony)
	}

	alice := p.account("alice", account.RoleUser)
	p.password(alice, phrase)
	p.totp(alice)
	p.passkey(alice)
	_, doc = p.page("/account", http.StatusOK, p.signIn(alice, auth.MethodPasswordTOTP, firefoxOnMac))
	section = one(t, byAttr(doc, "section", "aria-labelledby", "passkeys-heading"), "alice's passkeys' section")
	if strings.Contains(text(section), msg.SecondPasskeyPrompt(msg.English)) {
		t.Error("an account with a password and an app is asked for a second passkey")
	}
	add = one(t, byAttr(section, "form", "action", "/account/passkeys"), "alice's add form")
	one(t, byAttr(add, "input", "name", "current-password"), "the add form's current password")
}

// TestPasskeyAddFromSecurityPage: a fresh session gives its current
// password to add a passkey, then runs the ceremony on the page that adds
// it, which names it, and comes back to its account's page, which offers
// to sign out everywhere else; a wrong password is said beside its field.
func TestPasskeyAddFromSecurityPage(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	alice := p.account("alice", account.RoleUser)
	p.password(alice, phrase)
	p.totp(alice)
	full := p.signIn(alice, auth.MethodPasswordTOTP, firefoxOnMac)
	w := p.post("/account/passkeys", currentForm("wrong"), full)
	if w.Code != http.StatusOK {
		t.Fatalf("a wrong current password = %d, want the page again", w.Code)
	}
	doc := parse(t, w)
	field := one(t, byAttr(doc, "input", "id", "add-passkey-current"), "the add form's current password")
	if invalid, _ := attr(field, "aria-invalid"); invalid != "true" {
		t.Error("the wrong current password's field is not marked invalid")
	}
	described, _ := attr(field, "aria-describedby")
	if errText := one(t, byAttr(doc, "p", "id", described), "the field's error"); errText != nil &&
		text(errText) != msg.ConfirmWrong(msg.English) {
		t.Errorf("the field's error says %q, want %q", text(errText), msg.ConfirmWrong(msg.English))
	}

	w = p.post("/account/passkeys", currentForm(phrase), full)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/account/passkeys/new" {
		t.Fatalf("the right current password = %d to %q, want 303 to /account/passkeys/new", w.Code,
			w.Header().Get("Location"))
	}
	flow, _ := setCookie(t, w, "__Host-flow")
	_, doc = p.page("/account/passkeys/new", http.StatusOK, full, flow)
	form := one(t, byAttr(doc, "form", "data-passkey", "create"), "the add page's form")
	if action, _ := attr(form, "action"); action != "/enrol/passkey" {
		t.Errorf("the add page posts to %q, want /enrol/passkey", action)
	}
	opts, flow := p.options("/enrol/passkey/options", full, flow)
	resp, err := p.authn.Create(opts, passkeytest.Answer{})
	if err != nil {
		t.Fatal(err)
	}
	w = p.ceremony("/enrol/passkey", resp, url.Values{"name": {"Work laptop"}}, full, flow)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/account?changed" {
		t.Fatalf("the add = %d to %q, want 303 to /account?changed; body:\n%s", w.Code, w.Header().Get("Location"),
			w.Body.String())
	}
	if infos, err := p.passkeys.List(t.Context(), alice.ID); err != nil || len(infos) != 1 ||
		infos[0].Name.String() != "Work laptop" {
		t.Errorf("alice's passkeys: %v, %v; want Work laptop", infos, err)
	}
	// The add gave the session a new ID; and it has ended: the page that
	// adds one sends the browser back.
	sid, ok := setCookie(t, w, "__Host-sid")
	if !ok || !p.loads(sid.Value) || p.loads(full.Value) {
		t.Fatal("the add did not give the session a new ID")
	}
	if w := p.do(request{target: "/account/passkeys/new", cookies: []*http.Cookie{sid, flow}}); w.Code != http.StatusSeeOther ||
		w.Header().Get("Location") != "/account" {
		t.Errorf("the add's page once it has ended = %d to %q, want 303 to /account", w.Code, w.Header().Get("Location"))
	}
}

// TestPasskeyRenameAndRemove: the security page's forms rename a passkey,
// and refuse a name of more than 64 characters beside its field; remove
// one, and refuse the last way to sign in.
func TestPasskeyRenameAndRemove(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	alice := p.account("alice", account.RoleUser)
	p.password(alice, phrase)
	p.totp(alice)
	p.passkey(alice)
	p.passkey(alice)
	full := p.signIn(alice, auth.MethodPasswordTOTP, firefoxOnMac)
	infos, err := p.passkeys.List(t.Context(), alice.ID)
	if err != nil || len(infos) != 2 {
		t.Fatal(infos, err)
	}
	id := infos[0].ID.String()
	w := p.post("/account/passkeys/"+id+"/rename", url.Values{"name": {"Phone"}}, full)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/account" {
		t.Fatalf("a rename = %d to %q, want 303 to /account", w.Code, w.Header().Get("Location"))
	}
	w = p.post("/account/passkeys/"+id+"/rename", url.Values{"name": {strings.Repeat("n", 65)}}, full)
	doc := parse(t, w)
	field := one(t, byAttr(doc, "input", "id", "rename-"+id), "the rename field")
	if invalid, _ := attr(field, "aria-invalid"); w.Code != http.StatusOK || invalid != "true" {
		t.Errorf("a name of 65 characters = %d, its field invalid %q; want the page again, the field marked", w.Code,
			invalid)
	}
	if w := p.post("/account/passkeys/"+account.PublicID{}.String()+"x/rename", url.Values{"name": {"x"}}, full); w.Code != http.StatusNotFound {
		t.Errorf("a rename of no passkey = %d, want 404", w.Code)
	}
	w = p.post("/account/passkeys/"+id+"/remove", currentForm(phrase), full)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/account?changed" {
		t.Fatalf("a removal = %d to %q, want 303 to /account?changed", w.Code, w.Header().Get("Location"))
	}
	if infos, err := p.passkeys.List(t.Context(), alice.ID); err != nil || len(infos) != 1 {
		t.Errorf("alice holds %d passkeys after the removal, %v; want 1", len(infos), err)
	}
}

// TestCodePageOffersPasskey: the second step of an account that holds a
// passkey offers it beside the code, and of one that holds none does not.
func TestCodePageOffersPasskey(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	for name, passkey := range map[string]bool{"alice": true, "bob": false} {
		a := p.account(name, account.RoleUser)
		p.password(a, phrase)
		p.totp(a)
		if passkey {
			p.passkey(a)
		}
		w := p.post("/login", fields(name, phrase, ""))
		flow, _ := setCookie(t, w, "__Host-flow")
		_, doc := p.page("/login/code", http.StatusOK, flow)
		forms := byAttr(doc, "form", "data-passkey", "get")
		if got := len(forms) == 1; got != passkey {
			t.Errorf("%s's second step offers a passkey: %t, want %t", name, got, passkey)
			continue
		}
		if passkey {
			if action, _ := attr(forms[0], "action"); action != "/login/code/passkey" {
				t.Errorf("the second step's passkey posts to %q", action)
			}
			_, _ = p.options("/login/code/passkey/options", flow)
		}
	}
}

// TestPasskeyStepUpPage: the confirm page of an account with a passkey
// and no app offers the passkey alone, which steps the session up, and
// comes back to the page next names.
func TestPasskeyStepUpPage(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	otto := p.enrolPasskey("otto")
	stale := p.signIn(otto, auth.MethodPasskey, firefoxOnMac)
	_, doc := p.page("/account/confirm?next=%2Faccount%2Finvites", http.StatusOK, stale)
	form := one(t, byAttr(doc, "form", "data-passkey", "get"), "the confirm page's passkey")
	if action, _ := attr(form, "action"); action != "/account/confirm/passkey" {
		t.Errorf("the confirm page's passkey posts to %q", action)
	}
	if len(byAttr(doc, "input", "name", "password")) != 0 {
		t.Error("the confirm page asks a passkey-only account for a password")
	}
	opts, flow := p.options("/account/confirm/passkey/options", stale)
	resp, err := p.authn.Get(opts, nil, passkeytest.Answer{})
	if err != nil {
		t.Fatal(err)
	}
	w := p.ceremony("/account/confirm/passkey", resp, url.Values{"next": {"/account/invites"}}, stale, flow)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/account/invites" {
		t.Fatalf("the step-up = %d to %q, want 303 to /account/invites", w.Code, w.Header().Get("Location"))
	}
	sid, ok := setCookie(t, w, "__Host-sid")
	if !ok || !p.loads(sid.Value) {
		t.Error("the step-up gave the session no new ID")
	}
}

// TestPasskeyRecovered: after a sign-in with a recovery code, a passkey
// made on the enrolment page waits on a new set of recovery codes, which
// the codes page shows; saved, the session is the account's again, and
// its page offers to sign out everywhere else.
func TestPasskeyRecovered(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	alice := p.account("alice", account.RoleUser)
	p.password(alice, phrase)
	p.totp(alice)
	p.recoveryCodes(alice)
	recovered := p.signIn(alice, auth.MethodPasswordRecovery, firefoxOnMac)
	_, doc := p.page("/enrol", http.StatusOK, recovered)
	one(t, byAttr(doc, "form", "data-passkey", "create"), "the recovered session's passkey")
	opts, flow := p.options("/enrol/passkey/options", recovered)
	resp, err := p.authn.Create(opts, passkeytest.Answer{})
	if err != nil {
		t.Fatal(err)
	}
	w := p.ceremony("/enrol/passkey", resp, nil, recovered, flow)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/enrol/recovery-codes" {
		t.Fatalf("the recovered session's passkey = %d to %q, want 303 to /enrol/recovery-codes", w.Code,
			w.Header().Get("Location"))
	}
	_, doc = p.page("/enrol/recovery-codes", http.StatusOK, recovered, flow)
	if codes := all(one(t, byAttr(doc, "ul", "class", "recovery-codes"), "the codes"), "li"); len(codes) != 10 {
		t.Errorf("the codes page lists %d codes, want 10", len(codes))
	}
	w = p.post("/enrol/recovery-codes", url.Values{"saved": {"yes"}}, recovered, flow)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/account?changed" {
		t.Fatalf("the codes saved = %d to %q, want 303 to /account?changed; body:\n%s", w.Code,
			w.Header().Get("Location"), w.Body.String())
	}
	if infos, err := p.passkeys.List(t.Context(), alice.ID); err != nil || len(infos) != 1 {
		t.Errorf("alice's passkeys after the recovery: %v, %v; want one", infos, err)
	}
}

// TestEnrolPageProvesPasskey: a session that may only enrol, whose
// account holds every factor it needs and a passkey, is offered to prove
// it with that passkey, which then makes it the account's full session.
func TestEnrolPageProvesPasskey(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	alice := p.account("alice", account.RoleUser)
	p.password(alice, phrase)
	p.totp(alice)
	full := p.signIn(alice, auth.MethodPasswordTOTP, firefoxOnMac)
	w := p.post("/account/passkeys", currentForm(phrase), full)
	flow, _ := setCookie(t, w, "__Host-flow")
	opts, flow := p.options("/enrol/passkey/options", full, flow)
	resp, err := p.authn.Create(opts, passkeytest.Answer{})
	if err != nil {
		t.Fatal(err)
	}
	if w := p.ceremony("/enrol/passkey", resp, nil, full, flow); w.Code != http.StatusSeeOther {
		t.Fatalf("alice's passkey = %d", w.Code)
	}
	proving := p.signIn(alice, auth.MethodPassword, firefoxOnMac)
	_, doc := p.page("/enrol", http.StatusOK, proving)
	form := one(t, byAttr(doc, "form", "data-passkey", "get"), "the proof's passkey")
	if action, _ := attr(form, "action"); action != "/account/confirm/passkey" {
		t.Errorf("the proof's passkey posts to %q, want /account/confirm/passkey", action)
	}
	if h1 := text(one(t, all(doc, "h1"), "the heading")); h1 != msg.ProveTitle(msg.English) {
		t.Errorf("the page's heading is %q, want %q", h1, msg.ProveTitle(msg.English))
	}
	opts, flow = p.options("/account/confirm/passkey/options", proving)
	resp, err = p.authn.Get(opts, nil, passkeytest.Answer{})
	if err != nil {
		t.Fatal(err)
	}
	w = p.ceremony("/account/confirm/passkey", resp, nil, proving, flow)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/account" {
		t.Fatalf("the proof = %d to %q, want 303 to /account", w.Code, w.Header().Get("Location"))
	}
}

// TestPasskeySignInsCounted: the counter of sign-in attempts counts each
// passkey's answer by how it ended: a sign-in, a passkey refused, and a
// ceremony that had ended.
func TestPasskeySignInsCounted(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	p.enrolPasskey("otto")
	p.signInByPasskey(passkeytest.Answer{}, nil)
	p.signInByPasskey(passkeytest.Answer{Unverified: true}, nil)
	opts, _ := p.options("/login/passkey/options")
	resp, err := p.authn.Get(opts, nil, passkeytest.Answer{})
	if err != nil {
		t.Fatal(err)
	}
	p.ceremony("/login/passkey", resp, nil)
	if got := signInCounts(t, p); got["signed_in"] != 1 || got["wrong"] != 1 || got["start_over"] != 1 {
		t.Errorf("the counts are %v, want one sign-in, one wrong and one start over", got)
	}
}

// TestPasskeySetsUpApp: the security page of an account with neither a
// password nor an app offers the set-up of an app, proved by one of its
// passkeys through the step-up ceremony; the passkey begins the set-up,
// and the browser goes on to set the app up. A form sent with no passkey
// gets the page again, the passkey's failure beside the form, and begins
// nothing.
func TestPasskeySetsUpApp(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	otto := p.enrolPasskey("otto")
	full := p.signIn(otto, auth.MethodPasskey, firefoxOnMac)
	_, doc := p.page("/account", http.StatusOK, full)
	var setUp *html.Node
	for _, f := range byAttr(doc, "form", "data-passkey", "get") {
		if action, _ := attr(f, "action"); action == "/account/totp" {
			setUp = f
		}
	}
	if setUp == nil {
		t.Fatal("the security page of a passkey-only account offers no set-up of an app")
	}
	if options, _ := attr(setUp, "data-options"); options != "/account/confirm/passkey/options" {
		t.Errorf("the set-up's ceremony asks for its options at %q", options)
	}

	w := p.ceremony("/account/totp", nil, nil, full)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), html.EscapeString(msg.PasskeyFailed(msg.English))) {
		t.Errorf("a set-up with no passkey = %d; want the page again, saying the passkey failed; body:\n%s", w.Code,
			w.Body.String())
	}
	if _, set := setCookie(t, w, "__Host-flow"); set {
		t.Error("a set-up with no passkey set a flow cookie")
	}

	opts, flow := p.options("/account/confirm/passkey/options", full)
	resp, err := p.authn.Get(opts, nil, passkeytest.Answer{})
	if err != nil {
		t.Fatal(err)
	}
	w = p.ceremony("/account/totp", resp, nil, full, flow)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/enrol/totp" {
		t.Fatalf("a set-up proved by a passkey = %d to %q, want 303 to /enrol/totp; body:\n%s", w.Code,
			w.Header().Get("Location"), w.Body.String())
	}
	setupFlow, _ := setCookie(t, w, "__Host-flow")
	_, doc = p.page("/enrol/totp", http.StatusOK, full, setupFlow)
	if f := byAttr(doc, "input", "name", string(app.FieldCurrentPassword)); len(f) != 0 {
		t.Error("the set-up asks for a password, which otto has none of")
	}
}

// TestPasskeyNameFieldsBounded: the field that names a new passkey and
// the one that renames a passkey take at most account.MaxPasskeyNameChars
// characters, as a passkey's name may hold.
func TestPasskeyNameFieldsBounded(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	alice := p.account("alice", account.RoleUser)
	p.password(alice, phrase)
	p.totp(alice)
	p.passkey(alice)
	full := p.signIn(alice, auth.MethodPasswordTOTP, firefoxOnMac)
	want := strconv.Itoa(account.MaxPasskeyNameChars)
	p.passkey(alice)
	_, doc := p.page("/account", http.StatusOK, full)
	// One rename field for each of alice's two passkeys, so that the check
	// below has fields to check.
	fields := byAttr(doc, "input", "name", "name")
	if len(fields) != 2 {
		t.Fatalf("the security page has %d rename fields, want one for each of the 2 passkeys", len(fields))
	}
	for _, f := range fields {
		if got, _ := attr(f, "maxlength"); got != want {
			t.Errorf("a rename field's maxlength is %q, want %s", got, want)
		}
	}
	w := p.post("/account/passkeys", currentForm(phrase), full)
	flow, _ := setCookie(t, w, "__Host-flow")
	_, doc = p.page("/account/passkeys/new", http.StatusOK, full, flow)
	name := one(t, byAttr(doc, "input", "name", "name"), "the add page's name field")
	if got, _ := attr(name, "maxlength"); got != want {
		t.Errorf("the new passkey's name field's maxlength is %q, want %s", got, want)
	}
}

// TestAutofillSpendsNoSignIn: the sign-in page's autofill asks for its
// options at a path of its own, which the sign-in's limit does not judge,
// as every view of the page asks; the passkey button's options, which a
// person asks for, still spend from it.
func TestAutofillSpendsNoSignIn(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	_, doc := p.page("/login", http.StatusOK)
	forms := byAttr(doc, "form", "data-autofill", "/login/passkey/autofill-options")
	if len(forms) != 1 {
		t.Fatalf("the sign-in page has %d forms whose autofill asks /login/passkey/autofill-options, want 1", len(forms))
	}
	burst := httpx.SignInLimiterOptions().Burst
	for i := range burst + 5 {
		if w := p.do(request{method: http.MethodPost, target: "/login/passkey/autofill-options"}); w.Code != http.StatusOK {
			t.Fatalf("the autofill's options, asked %d times = %d, want 200 each time", i+1, w.Code)
		}
	}
	held := 0
	for range burst + 1 {
		if w := p.do(request{method: http.MethodPost, target: "/login/passkey/options"}); w.Code == http.StatusTooManyRequests {
			held++
		}
	}
	if held == 0 {
		t.Error("the button's options were never held back past the sign-in's limit")
	}
}

// TestPasskeyNameFieldsNameTheirPasskey: each passkey's name field is
// named by its label and by the passkey's line, so that a screen reader
// tells two of them apart.
func TestPasskeyNameFieldsNameTheirPasskey(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	alice := p.account("alice", account.RoleUser)
	p.passkey(alice)
	p.passkey(alice)
	_, doc := p.page("/account", http.StatusOK, p.signIn(alice, auth.MethodPasskey, firefoxOnMac))
	infos, err := p.passkeys.List(t.Context(), alice.ID)
	if err != nil || len(infos) != 2 {
		t.Fatalf("List = %v, %v; want two passkeys", infos, err)
	}
	for _, info := range infos {
		id := info.ID.String()
		field := one(t, byAttr(doc, "input", "id", "rename-"+id), "the name field")
		if by, _ := attr(field, "aria-labelledby"); by != "rename-"+id+"-label passkey-"+id {
			t.Errorf("the name field of %s is labelled by %q", id, by)
		}
		one(t, byAttr(doc, "label", "id", "rename-"+id+"-label"), "the field's label")
		one(t, byAttr(doc, "p", "id", "passkey-"+id), "the passkey's line")
	}
}
