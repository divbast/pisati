// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"crypto/rand"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/web"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// phrase is the password the sign-in tests' accounts have.
const phrase = "correct horse battery staple"

// The cookies a sign-in sets, as the site serves them over https.
const (
	sessionCookie = "__Host-sid"
	flowCookie    = "__Host-flow"
)

// en is the language every page is in.
const en = msg.English

// withCode makes the active user name, with phrase and a TOTP key, and
// returns it and the key.
func (p *pisati) withCode(name string) (account.Account, auth.TOTPKey) {
	p.t.Helper()
	a := p.account(name, account.RoleUser)
	p.password(a, phrase)
	return a, p.totp(a)
}

// otherCode returns the code now of a TOTP key no account has.
func (p *pisati) otherCode() string {
	p.t.Helper()
	var b [20]byte
	if _, err := rand.Read(b[:]); err != nil {
		p.t.Fatal(err)
	}
	key, err := auth.NewTOTPKey(b)
	if err != nil {
		p.t.Fatal(err)
	}
	return p.code(key)
}

// withNext returns path with next in its query, as the sign-in's
// redirects carry it, or path alone when next is empty.
func withNext(path, next string) string {
	if next == "" {
		return path
	}
	return path + "?" + url.Values{"next": {next}}.Encode()
}

// toCode posts name's password at the sign-in page, with next and
// cookies, and returns the second step's flow cookie, as the browser
// sends it back, failing the test unless the answer sends the browser to
// the second step.
func (p *pisati) toCode(name, next string, cookies ...*http.Cookie) *http.Cookie {
	p.t.Helper()
	w := p.post("/login", fields(name, phrase, next), cookies...)
	if want := withNext("/login/code", next); w.Code != http.StatusSeeOther || w.Header().Get("Location") != want {
		p.t.Fatalf("POST /login as %s = %d to %q, want 303 to %q; body:\n%s", name, w.Code, w.Header().Get("Location"),
			want, w.Body.String())
	}
	c, ok := setCookie(p.t, w, flowCookie)
	if !ok {
		p.t.Fatalf("POST /login as %s set no flow cookie", name)
	}
	return requestCookie(c.Name, c.Value)
}

// submitCode posts code, and next when it is not empty, at the second
// step, with cookies.
func (p *pisati) submitCode(code, next string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	p.t.Helper()
	v := url.Values{}
	v.Set("code", code)
	if next != "" {
		v.Set("next", next)
	}
	return p.post("/login/code", v, cookies...)
}

// wantIsolated fails the test unless w is cross-origin isolated, as every
// account page is.
func wantIsolated(t *testing.T, w *httptest.ResponseRecorder, when string) {
	t.Helper()
	if got := w.Header().Get("Cross-Origin-Embedder-Policy"); got != "require-corp" {
		t.Errorf("%s: Cross-Origin-Embedder-Policy %q, want require-corp", when, got)
	}
}

// wantSignedIn fails the test unless w sends the browser to location with
// 303, setting one new session cookie, which signs in a, and returns that
// cookie as the browser sends it back.
func (p *pisati) wantSignedIn(w *httptest.ResponseRecorder, a account.Account, location string) *http.Cookie {
	p.t.Helper()
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != location {
		p.t.Fatalf("the sign-in = %d to %q, want 303 to %q; body:\n%s", w.Code, w.Header().Get("Location"), location,
			w.Body.String())
	}
	c, ok := setCookie(p.t, w, sessionCookie)
	if !ok || c.MaxAge <= 0 {
		p.t.Fatalf("the sign-in set no live session cookie: %q", w.Header().Values("Set-Cookie"))
	}
	tok, ok := auth.ParseToken(c.Value)
	if !ok {
		p.t.Fatal("the session cookie holds no token")
	}
	sess, live, err := p.sessions.Load(p.t.Context(), tok)
	if err != nil || !live {
		p.t.Fatalf("the new session loads %t, %v; want it live", live, err)
	}
	if user, _ := sess.User(); user != a.ID {
		p.t.Errorf("the new session is of %d, want %s's, %d", user, a.Username, a.ID)
	}
	wantCache(p.t, w, noStore, "the sign-in")
	return requestCookie(c.Name, c.Value)
}

// wantNoSessionSet fails the test if w sets a session cookie.
func wantNoSessionSet(t *testing.T, w *httptest.ResponseRecorder, when string) {
	t.Helper()
	if c, ok := setCookie(t, w, sessionCookie); ok {
		t.Errorf("%s set a session cookie, %s", when, c.Name)
	}
}

// wantFlowCleared fails the test unless w expires the flow cookie.
func wantFlowCleared(t *testing.T, w *httptest.ResponseRecorder, when string) {
	t.Helper()
	if c, ok := setCookie(t, w, flowCookie); !ok || c.MaxAge >= 0 || c.Value != "" {
		t.Errorf("%s did not expire the flow cookie: %q", when, w.Header().Values("Set-Cookie"))
	}
}

// heading returns the text of doc's one h1.
func heading(t *testing.T, doc *html.Node) string {
	t.Helper()
	return text(one(t, all(doc, "h1"), "headings"))
}

// wantPage fails the test unless w is a 200 page, stored by no cache,
// headed title, that says body.
func wantPage(t *testing.T, w *httptest.ResponseRecorder, title, body, when string) *html.Node {
	t.Helper()
	if w.Code != http.StatusOK {
		t.Fatalf("%s = %d, want 200; body:\n%s", when, w.Code, w.Body.String())
	}
	doc := parse(t, w)
	if got := heading(t, doc); got != title {
		t.Errorf("%s: heading %q, want %q", when, got, title)
	}
	if body != "" && !strings.Contains(text(doc), body) {
		t.Errorf("%s: the page does not say %q", when, body)
	}
	wantCache(t, w, noStore, when)
	wantIsolated(t, w, when)
	return doc
}

func TestSignInPages(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	alice, key := p.withCode("alice")

	w, _ := p.page("/login", http.StatusOK)
	wantIsolated(t, w, "GET /login")
	wantCache(t, w, noStore, "GET /login")

	// A wrong password: the page again, saying so, with the username
	// kept as it was typed and the password field empty.
	w = p.post("/login", fields("alice ", phrase+"!", ""))
	doc := wantPage(t, w, msg.SignInTitle(en), msg.SignInWrong(en), "a wrong password")
	form := one(t, byAttr(doc, "form", "action", "/login"), "forms posting to /login")
	if v, _ := attr(one(t, byAttr(form, "input", "name", "username"), "username fields"), "value"); v != "alice " {
		t.Errorf("the username field holds %q, want what was typed, %q", v, "alice ")
	}
	if v, ok := attr(one(t, byAttr(form, "input", "name", "password"), "password fields"), "value"); ok {
		t.Errorf("the password field holds %q, want no value", v)
	}
	if strings.Contains(w.Body.String(), phrase) {
		t.Error("the answer repeats the password")
	}
	wantNoSessionSet(t, w, "a wrong password")

	// The right password: the second step, in a flow of its own, and no
	// session yet.
	w = p.post("/login", fields("alice", phrase, ""))
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/login/code" {
		t.Fatalf("the right password = %d to %q, want 303 to /login/code", w.Code, w.Header().Get("Location"))
	}
	wantCache(t, w, noStore, "the right password")
	wantNoSessionSet(t, w, "the right password")
	c, ok := setCookie(t, w, flowCookie)
	if !ok || c.MaxAge != 300 || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.Path != "/" {
		t.Fatalf("the flow cookie: %q, want __Host-flow for 300 s, HttpOnly, Secure, SameSite=Lax, Path=/",
			w.Header().Values("Set-Cookie"))
	}
	flow := requestCookie(c.Name, c.Value)

	// The flow cookie alone signs nothing in.
	if w := p.do(request{target: "/account", cookies: []*http.Cookie{flow}}); w.Code != http.StatusSeeOther ||
		w.Header().Get("Location") != "/login?next=%2Faccount" {
		t.Errorf("GET /account with the flow cookie alone = %d to %q, want 303 to /login?next=%%2Faccount", w.Code,
			w.Header().Get("Location"))
	}

	// The second step's page.
	w, doc = p.page("/login/code", http.StatusOK, flow)
	wantPage(t, w, msg.SecondStepTitle(en), msg.SecondStepIntro(en), "GET /login/code")
	form = one(t, byAttr(doc, "form", "action", "/login/code"), "forms posting to /login/code")
	if method, _ := attr(form, "method"); method != "post" {
		t.Errorf("the code form's method is %q, want post", method)
	}
	field := one(t, byAttr(form, "input", "name", "code"), "code fields")
	// A phone's keyboard neither capitalises nor corrects what is typed:
	// a recovery code holds letters.
	for k, want := range map[string]string{
		"type": "text", "autocomplete": "one-time-code", "autocapitalize": "none", "spellcheck": "false",
	} {
		if got, _ := attr(field, k); got != want {
			t.Errorf("the code field's %s is %q, want %q", k, got, want)
		}
	}
	// A recovery code holds letters, which a numeric keypad lacks.
	if v, ok := attr(field, "inputmode"); ok {
		t.Errorf("the code field has inputmode %q, want none", v)
	}
	if _, ok := attr(field, "required"); !ok {
		t.Error("the code field is not required")
	}
	id, _ := attr(field, "id")
	if got := text(one(t, byAttr(form, "label", "for", id), "labels of the code field")); got != msg.CodeLabel(en) {
		t.Errorf("the code field's label is %q, want %q", got, msg.CodeLabel(en))
	}

	// Without a live second step, its page sends the browser to sign in.
	for name, cookies := range map[string][]*http.Cookie{
		"no flow cookie":           nil,
		"a flow cookie of no flow": {requestCookie(flowCookie, unknownValue(t))},
		"a malformed flow cookie":  {requestCookie(flowCookie, "x")},
	} {
		w := p.do(request{target: "/login/code", cookies: cookies})
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/login" {
			t.Errorf("GET /login/code with %s = %d to %q, want 303 to /login", name, w.Code, w.Header().Get("Location"))
		}
		wantCache(t, w, noStore, "GET /login/code with "+name)
	}

	// A wrong code: the page again, with the tries left. One not of a
	// code's form counts none.
	other := p.otherCode()
	wantPage(t, p.submitCode(other, "", flow), msg.SecondStepTitle(en), msg.SecondStepWrong(en, 4), "a wrong code")
	wantPage(t, p.submitCode("12345", "", flow), msg.SecondStepTitle(en), msg.InvalidReason(en, app.Malformed),
		"a code of no code's form")
	w = p.submitCode(other, "", flow)
	wantPage(t, w, msg.SecondStepTitle(en), msg.SecondStepWrong(en, 3), "a second wrong code")
	wantNoSessionSet(t, w, "a wrong code")

	// The right code: a session, the flow cookie expired, and the
	// account's page.
	w = p.submitCode(p.code(key), "", flow)
	session := p.wantSignedIn(w, alice, "/account")
	wantFlowCleared(t, w, "the right code")
	if w := p.do(request{target: "/account", cookies: []*http.Cookie{session}}); w.Code != http.StatusOK {
		t.Errorf("GET /account signed in = %d, want 200", w.Code)
	}

	// The same code again, as a double submit sends it, finds the step
	// done, and goes to the account's page with nothing set.
	w = p.submitCode(p.code(key), "", flow)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/account" {
		t.Errorf("the same code again = %d to %q, want 303 to /account", w.Code, w.Header().Get("Location"))
	}
	wantNoSessionSet(t, w, "the same code again")
	wantFlowCleared(t, w, "the same code again")
	// The step done, its page sends the browser to sign in.
	if w := p.do(request{target: "/login/code", cookies: []*http.Cookie{flow}}); w.Code != http.StatusSeeOther ||
		w.Header().Get("Location") != "/login" {
		t.Errorf("GET /login/code of a step done = %d to %q, want 303 to /login", w.Code, w.Header().Get("Location"))
	}
}

// TestSignInReplacesFlow: a second password step in one browser replaces
// the first's second step, whose page then sends the browser to sign in,
// and whose code starts over.
func TestSignInReplacesFlow(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	_, key := p.withCode("alice")
	first := p.toCode("alice", "")
	second := p.toCode("alice", "", first)
	if w := p.do(request{target: "/login/code", cookies: []*http.Cookie{first}}); w.Code != http.StatusSeeOther ||
		w.Header().Get("Location") != "/login" {
		t.Errorf("GET /login/code of the replaced step = %d to %q, want 303 to /login", w.Code, w.Header().Get("Location"))
	}
	wantPage(t, p.submitCode(p.code(key), "", first), msg.StartOverTitle(en), msg.StartOverBody(en),
		"the right code on the replaced step")
	p.page("/login/code", http.StatusOK, second)
}

// TestSignInWithARecoveryCode: the code field takes a recovery code, as
// it was given or as a person may copy it, in place of the TOTP code.
func TestSignInWithARecoveryCode(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	alice, _ := p.withCode("alice")
	codes := p.recoveryCodes(alice)
	for name, typed := range map[string]string{
		"as it was given":                 codes[0].Reveal(),
		"in lower case, with no hyphens":  strings.ToLower(strings.ReplaceAll(codes[1].Reveal(), "-", "")),
		"with spaces in place of hyphens": strings.ReplaceAll(codes[2].Reveal(), "-", " "),
	} {
		flow := p.toCode("alice", "")
		p.wantSignedIn(p.submitCode(typed, "", flow), alice, "/account")
		if t.Failed() {
			t.Fatalf("a recovery code %s did not sign in", name)
		}
	}
}

// TestSignInFormsRefuseMalformed: a body that is no form is refused, at
// either step, and signs nothing in.
func TestSignInFormsRefuseMalformed(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	for _, req := range []request{
		{method: http.MethodPost, target: "/login", body: "username=alice&password=%zz"},
		{method: http.MethodPost, target: "/login", body: "username=%zz"},
		{method: http.MethodPost, target: "/login/code", body: "code=%zz"},
		{method: http.MethodPost, target: "/login/code?%zz", body: "code=123456"},
	} {
		w := p.do(req)
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s %q = %d, want 400", req.target, req.body, w.Code)
		}
		wantCache(t, w, noStore, "a malformed form")
		wantNoSessionSet(t, w, "a malformed form")
	}
}

// TestSignInCodeWithoutAFlow: with no live second step, whatever is
// posted as its code, of a code's form or not, the answer is to start
// again, and the flow cookie, when the browser has one, is expired.
func TestSignInCodeWithoutAFlow(t *testing.T) {
	t.Parallel()

	clock := newTestClock(time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC))
	p := newPisati(t, options{clock: clock.now})
	p.withCode("alice")
	expired := p.toCode("alice", "")
	clock.set(time.Date(2026, 11, 27, 9, 5, 0, 0, time.UTC))
	for name, cookies := range map[string][]*http.Cookie{
		"no flow cookie":           nil,
		"a flow cookie of no flow": {requestCookie(flowCookie, unknownValue(t))},
		"an expired step":          {expired},
	} {
		for _, code := range []string{"abc", "123456"} {
			when := name + ", the code " + code
			w := p.submitCode(code, "", cookies...)
			wantPage(t, w, msg.StartOverTitle(en), msg.StartOverBody(en), when)
			if len(cookies) > 0 {
				wantFlowCleared(t, w, when)
			} else if _, ok := setCookie(t, w, flowCookie); ok {
				t.Errorf("%s: a flow cookie was set, for a browser that had none", when)
			}
		}
	}
}

// TestSignInWrongAnswersAlike: every wrong password step gets the same
// page, byte for byte, but for the name the visitor typed, which it keeps,
// and the nonce every page has of its own: an unknown name, a name no
// account may have, an account with no password, and a wrong password.
func TestSignInWrongAnswersAlike(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	alice := p.account("alice", account.RoleUser)
	p.password(alice, phrase)
	p.passkey(p.account("pat", account.RoleUser))
	p.exec(`INSERT INTO username_tombstones (username) VALUES ('gone')`)
	// page returns w's page with what is the request's own made the same.
	page := func(w *httptest.ResponseRecorder, typed string) string {
		t.Helper()
		body := strings.ReplaceAll(w.Body.String(), nonceOf(t, w), "NONCE")
		return strings.ReplaceAll(body, `value="`+html.EscapeString(typed)+`"`, `value="NAME"`)
	}
	wrong := p.post("/login", fields("alice", phrase+"!", ""))
	want := page(wrong, "alice")
	for _, typed := range []string{"zoe", "admin", "Bad_Name!", "gone", "pat"} {
		w := p.post("/login", fields(typed, phrase, ""))
		if w.Code != wrong.Code || w.Header().Get("Cache-Control") != wrong.Header().Get("Cache-Control") ||
			len(w.Header().Values("Set-Cookie")) != 0 {
			t.Errorf("%q: %d, Cache-Control %q, Set-Cookie %q; want what a wrong password gets, %d, %q, none", typed,
				w.Code, w.Header().Get("Cache-Control"), w.Header().Values("Set-Cookie"), wrong.Code,
				wrong.Header().Get("Cache-Control"))
		}
		if got := page(w, typed); got != want {
			t.Errorf("%q: the page differs from a wrong password's:\n%s\nwant:\n%s", typed, got, want)
		}
	}
}

// TestSignInStartsOver: after five wrong codes, the second step sends the
// browser back to sign in, and takes no code, the right one included.
func TestSignInStartsOver(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	_, key := p.withCode("alice")
	flow := p.toCode("alice", "")
	other := p.otherCode()
	for range 4 {
		p.submitCode(other, "", flow)
	}
	// In this order: the fifth wrong code ends the step first.
	for _, tc := range []struct{ name, code string }{
		{"the fifth wrong code", other}, {"the right code after it", p.code(key)},
	} {
		name := tc.name
		w := p.submitCode(tc.code, "", flow)
		doc := wantPage(t, w, msg.StartOverTitle(en), msg.StartOverBody(en), name)
		link := one(t, byAttr(doc, "a", "href", "/login"), "links to the sign-in page")
		if got := text(link); got != msg.SignInLink(en) {
			t.Errorf("%s: the link says %q, want %q", name, got, msg.SignInLink(en))
		}
		wantFlowCleared(t, w, name)
		wantNoSessionSet(t, w, name)
	}
}

// nameFailures returns the failures every name's counter holds, together.
func nameFailures(t *testing.T, p *pisati) int {
	t.Helper()
	return countRows(t, p, `SELECT coalesce(sum(failures), 0) FROM name_failures`)
}

// asSeen returns w as a visitor sees it, its status, every header, its
// cookies among them, and its body, with its nonce, which every answer
// has of its own, made the same.
func asSeen(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	nonce := nonceOf(t, w)
	var b strings.Builder
	fmt.Fprintf(&b, "%d\n", w.Code)
	for _, name := range slices.Sorted(maps.Keys(w.Header())) {
		for _, v := range w.Header()[name] {
			fmt.Fprintf(&b, "%s: %s\n", name, strings.ReplaceAll(v, nonce, "NONCE"))
		}
	}
	b.WriteString(strings.ReplaceAll(w.Body.String(), nonce, "NONCE"))
	return b.String()
}

// TestSignInRefusedStateLooksWrong: an account waiting for approval, or
// turned off, is answered as a wrong attempt is, whatever its state. At
// the password, for an account with no second factor, it gets the page a
// wrong password gets, byte for byte but for the nonce and the name the
// visitor typed, which the page keeps. At the second step its right codes
// get exactly what a wrong code gets at the same try, every header and
// cookie included, down to the page that says to start again, with a
// failure counted for each; none is taken, so they sign in once the
// account is turned on. Until then nothing signs in.
func TestSignInRefusedStateLooksWrong(t *testing.T) {
	t.Parallel()

	for _, state := range []account.State{account.StatePending, account.StateDisabled} {
		// A site of its own for each state, as its sign-in steps would
		// otherwise pass the limit of one address.
		p := newPisati(t, options{})
		// The right codes, at the second step, beside an active account's
		// wrong ones.
		ada, _ := p.withCode("ada-" + state.String())
		a, key := p.withCode("code-" + state.String())
		codes := p.recoveryCodes(a)
		p.exec(`UPDATE users SET state = ? WHERE id = ?`, state.String(), a.ID)
		theirs, ours := p.toCode(ada.Username.String(), ""), p.toCode(a.Username.String(), "")
		given := []string{p.code(key), codes[0].Reveal(), p.code(key), codes[1].Reveal(), p.code(key)}
		for i, code := range given {
			what := fmt.Sprintf("the right code number %d of a %s account", i+1, state)
			wrong := p.submitCode(p.otherCode(), "", theirs)
			before := nameFailures(t, p)
			w := p.submitCode(code, "", ours)
			if got, want := asSeen(t, w), asSeen(t, wrong); got != want {
				t.Errorf("%s: the answer differs from a wrong code's:\n%s\nwant:\n%s", what, got, want)
			}
			if n := nameFailures(t, p); n != before+1 {
				t.Errorf("%s: %d failures counted, want %d: one more, as a wrong code counts", what, n, before+1)
			}
			if i == len(given)-1 {
				wantPage(t, w, msg.StartOverTitle(en), msg.StartOverBody(en), what)
			}
		}
		if n := countRows(t, p, `SELECT count(*) FROM sessions WHERE user_id = ?`, a.ID); n != 0 {
			t.Errorf("%d sessions of the %s account, want none", n, state)
		}
		// Turned on, it signs in with the codes it gave.
		p.exec(`UPDATE users SET state = 'active' WHERE id = ?`, a.ID)
		p.wantSignedIn(p.submitCode(codes[0].Reveal(), "", p.toCode(a.Username.String(), "")), a, "/account")
		p.wantSignedIn(p.submitCode(p.code(key), "", p.toCode(a.Username.String(), "")), a, "/account")

		// A password alone, of an account with no second factor, is the last
		// factor.
		b := p.account("alone-"+state.String(), account.RoleUser)
		p.password(b, phrase)
		p.exec(`UPDATE users SET state = ? WHERE id = ?`, state.String(), b.ID)
		name := b.Username.String()
		wrong := p.post("/login", fields(name, phrase+"!", ""))
		before := nameFailures(t, p)
		w := p.post("/login", fields(name, phrase, ""))
		what := "the password alone of a " + state.String() + " account"
		// page is an answer's body with what is the request's own made the
		// same.
		page := func(w *httptest.ResponseRecorder) string {
			body := strings.ReplaceAll(w.Body.String(), nonceOf(t, w), "NONCE")
			return strings.ReplaceAll(body, `value="`+html.EscapeString(name)+`"`, `value="NAME"`)
		}
		if w.Code != wrong.Code || w.Header().Get("Cache-Control") != wrong.Header().Get("Cache-Control") ||
			len(w.Header().Values("Set-Cookie")) != 0 {
			t.Errorf("%s: %d, Cache-Control %q, Set-Cookie %q; want what a wrong password gets, %d, %q, none", what,
				w.Code, w.Header().Get("Cache-Control"), w.Header().Values("Set-Cookie"), wrong.Code,
				wrong.Header().Get("Cache-Control"))
		}
		if got, want := page(w), page(wrong); got != want {
			t.Errorf("%s: the page differs from a wrong password's:\n%s\nwant:\n%s", what, got, want)
		}
		if n := nameFailures(t, p); n != before+1 {
			t.Errorf("%s: %d failures counted, want %d: one more, as a wrong password counts", what, n, before+1)
		}
		if n := countRows(t, p, `SELECT count(*) FROM sessions WHERE user_id = ?`, b.ID); n != 0 {
			t.Errorf("%d sessions of %s, want none", n, name)
		}
	}
}

// TestSignInAsksForThePasskey: the right password of an account with a
// passkey and no TOTP key asks for the passkey, and signs nothing in.
func TestSignInAsksForThePasskey(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	// The passkey of an account with a passkey and no TOTP key, which a
	// password alone never reaches.
	a := p.account("pat", account.RoleUser)
	p.password(a, phrase)
	p.passkey(a)
	w := p.post("/login", fields("pat", phrase, ""))
	doc := wantPage(t, w, msg.ProveTitle(en), "", "the password of a passkey account")
	b := one(t, byAttr(doc, "button", "data-passkey-button", ""), "the passkey's button")
	if got := text(b); got != msg.PasskeySignInButton(en) {
		t.Errorf("the button says %q, want %q", got, msg.PasskeySignInButton(en))
	}
	if _, ok := attr(b, "hidden"); !ok {
		t.Error("the passkey button is not hidden until the passkey script shows it")
	}
	if len(byAttr(doc, "input", "name", "code")) != 0 {
		t.Error("the page asks for a code, which an account with no TOTP key has none of")
	}
	wantNoSessionSet(t, w, "the password of a passkey account")
	if _, ok := setCookie(t, w, flowCookie); ok {
		t.Error("the password of a passkey account started a flow")
	}
}

func TestSignInWorksWithoutJS(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	alice, key := p.withCode("alice")

	// What a browser with no script posts: each form's own fields, to its
	// own action, by its own method, sent by its submit button.
	submit := func(doc *html.Node, action string, typed url.Values, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		form := one(t, byAttr(doc, "form", "action", action), "forms posting to "+action)
		one(t, byAttr(form, "button", "type", "submit"), "submit buttons of the form to "+action)
		method, _ := attr(form, "method")
		values := url.Values{}
		for _, input := range all(form, "input") {
			name, _ := attr(input, "name")
			v := typed.Get(name)
			if !typed.Has(name) {
				v, _ = attr(input, "value")
			}
			values.Set(name, v)
		}
		return p.do(request{method: strings.ToUpper(method), target: action, body: values.Encode(), cookies: cookies})
	}
	_, doc := p.page("/login?next=%2Faccount", http.StatusOK)
	w := submit(doc, "/login", fields("alice", phrase, ""))
	if w.Code != http.StatusSeeOther {
		t.Fatalf("posting the sign-in form = %d, want 303", w.Code)
	}
	c, ok := setCookie(t, w, flowCookie)
	if !ok {
		t.Fatal("posting the sign-in form set no flow cookie")
	}
	flow := requestCookie(c.Name, c.Value)
	_, doc = p.page(w.Header().Get("Location"), http.StatusOK, flow)
	session := p.wantSignedIn(submit(doc, "/login/code", url.Values{"code": {p.code(key)}}, flow), alice, "/account")
	if w := p.do(request{target: "/account", cookies: []*http.Cookie{session}}); w.Code != http.StatusOK {
		t.Errorf("GET /account signed in = %d, want 200", w.Code)
	}
}

func TestSignInHonoursNext(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	bob := p.account("bob", account.RoleUser)
	p.password(bob, phrase)
	alice, key := p.withCode("alice")
	const next = "/drafts?page=2"

	hidden := func(doc *html.Node, action string) (string, bool) {
		t.Helper()
		form := one(t, byAttr(doc, "form", "action", action), "forms posting to "+action)
		inputs := byAttr(form, "input", "name", "next")
		if len(inputs) == 0 {
			return "", false
		}
		v, _ := attr(one(t, inputs, "next fields"), "value")
		return v, true
	}
	_, doc := p.page(withNext("/login", next), http.StatusOK)
	if got, ok := hidden(doc, "/login"); !ok || got != next {
		t.Errorf("the sign-in form carries next %q (%t), want %q", got, ok, next)
	}
	p.wantSignedIn(p.post("/login", fields("bob", phrase, next)), bob, next)

	// Through the second step, the next comes along.
	flow := p.toCode("alice", next)
	_, doc = p.page(withNext("/login/code", next), http.StatusOK, flow)
	if got, ok := hidden(doc, "/login/code"); !ok || got != next {
		t.Errorf("the code form carries next %q (%t), want %q", got, ok, next)
	}
	wantPage(t, p.submitCode(p.otherCode(), next, flow), msg.SecondStepTitle(en), msg.SecondStepWrong(en, 4),
		"a wrong code with a next")
	p.wantSignedIn(p.submitCode(p.code(key), next, flow), alice, next)

	// With no step to go on with, the second step's page sends the
	// browser to sign in, with the next.
	if w := p.do(request{target: withNext("/login/code", next)}); w.Code != http.StatusSeeOther ||
		w.Header().Get("Location") != withNext("/login", next) {
		t.Errorf("GET /login/code with a next and no flow = %d to %q, want 303 to %q", w.Code, w.Header().Get("Location"),
			withNext("/login", next))
	}

	// A next that is no path of this site is carried nowhere: the sign-in
	// goes to the account's page.
	for _, bad := range []string{"//evil.example", "https://evil.example/", "/\\evil.example", "drafts", "/\t/evil"} {
		_, doc := p.page(withNext("/login", bad), http.StatusOK)
		if got, ok := hidden(doc, "/login"); ok {
			t.Errorf("next %q: the sign-in form carries next %q, want none", bad, got)
		}
		p.wantSignedIn(p.post("/login", fields("bob", phrase, bad)), bob, "/account")
	}
}

// TestSignInReplacesSession: a sign-in ends the session the request came
// with, whichever account it was of, and the browser gets the new one
// alone; a password step that asks for a code ends nothing yet.
func TestSignInReplacesSession(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	bob := p.account("bob", account.RoleUser)
	alice := p.account("alice", account.RoleUser)
	p.password(alice, phrase)
	carol, key := p.withCode("carol")

	old := p.signIn(bob, auth.MethodPasskey, firefoxOnMac)
	// The browser's own, which the new session records.
	firefox := map[string]string{"User-Agent": "Mozilla/5.0 (Macintosh; Intel Mac OS X 15.6; rv:146.0) Gecko/20100101 Firefox/146.0"}
	w := p.do(request{
		method: http.MethodPost, target: "/login", body: fields("alice", phrase, "").Encode(), header: firefox,
		cookies: []*http.Cookie{old},
	})
	p.wantSignedIn(w, alice, "/account")
	if p.loads(old.Value) {
		t.Error("bob's session is still live after alice signed in from its browser")
	}
	if n := countRows(t, p, `SELECT count(*) FROM sessions WHERE user_id = ? AND agent_browser = 'firefox' AND
		agent_system = 'macos'`, alice.ID); n != 1 {
		t.Errorf("alice has %d sessions from Firefox on macOS, the browser she signed in from, want 1", n)
	}
	if n := countRows(t, p, `SELECT count(*) FROM sessions WHERE user_id = ?`, bob.ID); n != 0 {
		t.Errorf("bob has %d sessions, want none", n)
	}

	old = p.signIn(bob, auth.MethodPasskey, firefoxOnMac)
	flow := p.toCode("carol", "", old)
	if !p.loads(old.Value) {
		t.Error("the password step ended bob's session before the sign-in was done")
	}
	p.wantSignedIn(p.submitCode(p.code(key), "", flow, old), carol, "/account")
	if p.loads(old.Value) {
		t.Error("bob's session is still live after carol signed in from its browser")
	}

	// A session cookie that names no session, which the session
	// middleware clears, is replaced by the new one alone.
	stale := requestCookie(sessionCookie, unknownValue(t))
	p.wantSignedIn(p.post("/login", fields("alice", phrase, ""), stale), alice, "/account")
}

// countRows returns the one integer query returns from the site's
// database.
func countRows(t *testing.T, p *pisati, query string, args ...any) int {
	t.Helper()
	var n int
	if err := p.store.DB().QueryRowContext(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

// FuzzSignInForm posts any username, password, next and code at the two
// steps. Every answer is a page or a redirect, stored by no cache; a
// redirect stays on the site; the page never fills the password field;
// and the code field reads as at most one kind of code.
func FuzzSignInForm(f *testing.F) {
	for _, seed := range [][4]string{
		{"alice", phrase, "", "123456"},
		{" Alice ", phrase, "/drafts?page=2", "ABCDEF-GHIJKL-MNOPQR-STUVWX"},
		{"tess", phrase, "//evil.example", "12 34 56"},
		{"", "", "https://evil.example/", ""},
		{"a\x00b", "\xff\xfe", "/\\evil", "abc"},
		{"admin", "short", "/\t/evil", "0O1I8B-222222-333333-444444"},
		{strings.Repeat("a", 31), strings.Repeat("p", 1025), strings.Repeat("/", 9<<10), strings.Repeat("7", 25)},
	} {
		f.Add(seed[0], seed[1], seed[2], seed[3])
	}
	// One store, with its keyring, for every input, holding an account a
	// password alone signs in to enrol a second factor, and one with a
	// second step; a site of its own for each input.
	s := newStore(f)
	keys := newKeyring(f, s)
	setup := newPisati(f, options{store: s, keys: keys})
	setup.password(setup.account("alice", account.RoleUser), phrase)
	setup.withCode("tess")
	f.Fuzz(func(t *testing.T, username, typed, next, code string) {
		p := newPisati(t, options{store: s, keys: keys})
		// Each input starts with no failures counted, as the store is
		// every input's, so no answer is held back.
		p.exec(`DELETE FROM name_failures`)
		w := p.post("/login", fields(username, typed, next))
		switch w.Code {
		case http.StatusOK:
			doc := parse(t, w)
			for _, input := range byAttr(doc, "input", "name", "password") {
				if _, ok := attr(input, "value"); ok {
					t.Fatalf("username %q: the password field has a value", username)
				}
			}
		case http.StatusSeeOther:
			wantOnSite(t, w.Header().Get("Location"), next)
		default:
			t.Fatalf("POST /login = %d, want 200 or 303; body:\n%s", w.Code, w.Body.String())
		}
		if got := w.Header().Get("Cache-Control"); got != noStore {
			t.Fatalf("POST /login: Cache-Control %q, want no-store", got)
		}

		// With no flow, any code is a page: of no code's form, or a step
		// to start again.
		w = p.submitCode(code, next)
		if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != noStore {
			t.Fatalf("POST /login/code with %q = %d, Cache-Control %q; want 200, no-store", code, w.Code,
				w.Header().Get("Cache-Control"))
		}

		got, ok := web.ParseSecondCode(code)
		_, notTOTP := auth.ParseCode(code)
		_, notRecovery := auth.ParseRecoveryCode(code)
		if notTOTP == nil && notRecovery == nil {
			t.Fatalf("%q reads as both a TOTP code and a recovery code", code)
		}
		switch c := got.(type) {
		case *app.TOTPCode:
			if !ok || notTOTP != nil || c.Code.Reveal() == "" {
				t.Fatalf("%q read as a TOTP code (%t), which ParseCode refuses: %v", code, ok, notTOTP)
			}
		case *app.RecoveryCode:
			if !ok || notRecovery != nil || notTOTP == nil || c.Code.Reveal() == "" {
				t.Fatalf("%q read as a recovery code (%t), which ParseRecoveryCode refuses (%v) or is a TOTP code", code,
					ok, notRecovery)
			}
		case nil:
			if ok || notTOTP == nil || notRecovery == nil {
				t.Fatalf("%q read as no code (%t), which ParseCode (%v) or ParseRecoveryCode (%v) takes", code, ok,
					notTOTP, notRecovery)
			}
		}
	})
}

// wantOnSite fails the test unless location, a redirect's, is a path that
// takes a browser to a page of this site, given next.
func wantOnSite(t *testing.T, location, next string) {
	t.Helper()
	if !strings.HasPrefix(location, "/") {
		t.Fatalf("next %q: Location %q is not a path", next, location)
	}
	got := resolve(t, location)
	if got.Scheme != "https" || got.Host != host || got.User != nil {
		t.Fatalf("next %q: Location %q takes a browser to %s, off the site", next, location, got)
	}
}
