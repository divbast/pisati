// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/html"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// webSetupSeed is the setup token every test site but those that say
// otherwise is given: text, so that a leak of it is easy to see, spelt
// in base64 at run time, so that no spelling of a token sits in the
// source.
const webSetupSeed = "web-setup-token-for-the-tests-32"

// setupTyped is the site's setup token as the visitor types it.
func setupTyped() string {
	return base64.StdEncoding.EncodeToString([]byte(webSetupSeed))
}

// setupFields is the setup page's form: the token typed, and name.
func setupFields(typed, name string) url.Values {
	return url.Values{"token": {typed}, "username": {name}}
}

// setUp posts the setup page's form, with the right token and name, and
// fails the test unless it makes the owner and sends the browser to set
// it up; it returns the owner's session cookie, as the browser sends it
// back.
func (p *pisati) setUp(t *testing.T, name string) *http.Cookie {
	t.Helper()
	w := p.post("/setup", setupFields(setupTyped(), name))
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/enrol" {
		t.Fatalf("POST /setup as %s = %d to %q, want 303 to /enrol; body:\n%s", name, w.Code, w.Header().Get("Location"),
			w.Body.String())
	}
	c, ok := setCookie(t, w, p.sessions.CookieName())
	if !ok {
		t.Fatal("POST /setup set no session cookie")
	}
	return requestCookie(c.Name, c.Value)
}

// setUpOwner makes the active owner name, as the operator does with the
// CLI, set up, so that the site is: failing the test on an error.
func (p *pisati) setUpOwner(name string) {
	p.t.Helper()
	a := p.account(name, account.RoleOwner)
	p.exec(`UPDATE users SET enrolled_at = created_at WHERE id = ?`, a.ID)
}

// owners returns the usernames of the site's owners.
func (p *pisati) owners(t *testing.T) []string {
	t.Helper()
	var names []string
	if err := p.accounts.List(t.Context(), func(a account.Account) error {
		if a.Role == account.RoleOwner {
			names = append(names, a.Username.String())
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return names
}

// wantSetupForm fails the test unless w is the setup page, with the
// username field holding name and the token field holding nothing, of a
// field no browser keeps as a password; and, when problem is not "", the
// page's one alert saying problem beside the field at, which is marked
// aria-invalid and described by it, the other field marked as neither.
// The username's hint describes its field too, unless its error is the
// hint itself, which is then shown once.
func wantSetupForm(t *testing.T, w *httptest.ResponseRecorder, name, problem string, at app.Field, what string) {
	t.Helper()
	l := msg.English
	doc := parse(t, w)
	if h := one(t, all(doc, "h1"), "h1"); text(h) != msg.SetupTitle(l) {
		t.Errorf("%s: the heading is %q, want %q", what, text(h), msg.SetupTitle(l))
	}
	form := one(t, byAttr(doc, "form", "action", "/setup"), "the setup form")
	if m, _ := attr(form, "method"); m != "post" {
		t.Errorf("%s: the form's method is %q, want post", what, m)
	}
	tok := one(t, byAttr(form, "input", "name", "token"), "the token's field")
	for key, want := range map[string]string{
		"type": "text", "autocomplete": "one-time-code", "autocapitalize": "none", "spellcheck": "false", "id": "setup-token",
	} {
		if got, _ := attr(tok, key); got != want {
			t.Errorf("%s: the token's field has %s %q, want %q", what, key, got, want)
		}
	}
	if v, filled := attr(tok, "value"); filled {
		t.Errorf("%s: the token's field is filled in with %q", what, v)
	}
	user := one(t, byAttr(form, "input", "name", "username"), "the username's field")
	if v, _ := attr(user, "value"); v != name {
		t.Errorf("%s: the username's field holds %q, want %q", what, v, name)
	}
	errorID := map[app.Field]string{app.FieldToken: "setup-token-error", app.FieldUsername: "username-error"}
	for field, input := range map[app.Field]*html.Node{app.FieldToken: tok, app.FieldUsername: user} {
		invalid, _ := attr(input, "aria-invalid")
		described, _ := attr(input, "aria-describedby")
		shown := byAttr(doc, "p", "id", errorID[field])
		if field != at || problem == "" {
			if invalid != "" || len(shown) != 0 || slices.Contains(strings.Fields(described), errorID[field]) {
				t.Errorf("%s: the %s field is marked at fault: aria-invalid %q, described by %q, %d errors shown", what,
					field, invalid, described, len(shown))
			}
			continue
		}
		e := one(t, shown, "the "+string(field)+" field's error")
		if role, _ := attr(e, "role"); text(e) != problem || role != "alert" {
			t.Errorf("%s: the %s field's error says %q, role %q; want %q, an alert", what, field, text(e), role, problem)
		}
		if invalid != "true" || !slices.Contains(strings.Fields(described), errorID[field]) {
			t.Errorf("%s: the %s field is aria-invalid %q, described by %q; want true, by its error", what, field, invalid,
				described)
		}
	}
	if alerts := byAttr(doc, "p", "role", "alert"); (problem == "") != (len(alerts) == 0) || len(alerts) > 1 {
		t.Errorf("%s: %d alerts, want one only for a problem", what, len(alerts))
	}
	hints := byAttr(doc, "p", "id", "username-hint")
	described, _ := attr(user, "aria-describedby")
	if at == app.FieldUsername && problem == msg.UsernameHint(l) {
		if len(hints) != 0 {
			t.Errorf("%s: the hint is shown beside the error that says the same", what)
		}
	} else if len(hints) != 1 || text(hints[0]) != msg.UsernameHint(l) ||
		!slices.Contains(strings.Fields(described), "username-hint") {
		t.Errorf("%s: the username's field is not described by its hint", what)
	}
}

// TestSetupFlow makes the site's owner from the setup page: a wrong token
// is the page again, saying so, keeping the name and not the token; the
// right one, with a name, makes the owner and sends its browser, with a
// new session in place of the one it had, to set up how the owner signs
// in.
func TestSetupFlow(t *testing.T) {
	t.Parallel()

	l := msg.English
	p := newPisati(t, options{})
	w, _ := p.page("/setup", http.StatusOK)
	wantSetupForm(t, w, "", "", "", "GET /setup")
	wantCache(t, w, noStore, "GET /setup")
	if got := w.Header().Get("X-Robots-Tag"); got != "noindex, nofollow" {
		t.Errorf("GET /setup: X-Robots-Tag %q, want noindex, nofollow", got)
	}
	if got := w.Header().Get("Cross-Origin-Embedder-Policy"); got != "require-corp" {
		t.Errorf("GET /setup: Cross-Origin-Embedder-Policy %q, want require-corp", got)
	}

	other := base64.StdEncoding.EncodeToString([]byte("not-the-token-the-site-was-given"))
	for _, typed := range []string{"", other, setupTyped()[:40]} {
		w = p.post("/setup", setupFields(typed, "owner-name"))
		if w.Code != http.StatusOK || len(w.Header().Values("Set-Cookie")) != 0 {
			t.Errorf("POST /setup with a wrong token = %d, setting %q; want 200, setting nothing", w.Code,
				w.Header().Values("Set-Cookie"))
		}
		wantSetupForm(t, w, "owner-name", msg.SetupWrongToken(l), app.FieldToken, "a wrong token")
		wantCache(t, w, noStore, "a wrong token")
	}
	if got := p.owners(t); len(got) != 0 {
		t.Errorf("owners %q after wrong tokens, want none", got)
	}

	// The browser's own session, of another account, ends. The token, as
	// pasted with space around it, which base64 never holds, is trimmed.
	before := p.signIn(p.account("uma", account.RoleUser), auth.MethodPasskey, firefoxOnMac)
	w = p.post("/setup", setupFields(" \t"+setupTyped()+"\r\n ", "  owner-name\t"), before)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/enrol" {
		t.Fatalf("POST /setup = %d to %q, want 303 to /enrol", w.Code, w.Header().Get("Location"))
	}
	wantCache(t, w, noStore, "the setup's redirect")
	c, ok := setCookie(t, w, p.sessions.CookieName())
	if !ok || c.Value == "" || c.MaxAge <= 0 {
		t.Fatalf("POST /setup set the session cookie %+v, want a new session's", c)
	}
	if p.loads(before.Value) {
		t.Error("the browser's session before the setup is still live")
	}
	if got := p.owners(t); !slices.Equal(got, []string{"owner-name"}) {
		t.Errorf("owners %q, want owner-name, its name trimmed", got)
	}
	session := requestCookie(c.Name, c.Value)
	if _, doc := p.page("/enrol", http.StatusOK, session); text(one(t, all(doc, "h1"), "h1")) != msg.EnrolTitle(l) {
		t.Errorf("the owner's session is not sent to set up how it signs in")
	}
	if w := p.do(request{target: "/account", cookies: []*http.Cookie{session}}); w.Code != http.StatusSeeOther ||
		w.Header().Get("Location") != "/enrol" {
		t.Errorf("the owner's session before it set up how it signs in: GET /account = %d to %q, want 303 to /enrol",
			w.Code, w.Header().Get("Location"))
	}

	// The owner, not yet set up, has the setup page still: a second is the
	// page that says the site is set up.
	p.page("/setup", http.StatusOK)
	w = p.post("/setup", setupFields(setupTyped(), "second"))
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), msg.SetupDone(l)) {
		t.Errorf("a second owner = %d, want 409 saying %q; body:\n%s", w.Code, msg.SetupDone(l), w.Body.String())
	}
	if got := p.owners(t); !slices.Equal(got, []string{"owner-name"}) {
		t.Errorf("owners %q after a second, want owner-name alone", got)
	}
}

// TestSetupRefusesNames gives the right token with a username that cannot
// be the owner's: each is the page again, with the name as it was typed,
// saying why beside the username's field, which is marked at fault, and
// the token's field not: for a name of the wrong form, the username's
// rules, as its hint words them.
func TestSetupRefusesNames(t *testing.T) {
	t.Parallel()

	l := msg.English
	p := newPisati(t, options{})
	p.account("taken", account.RoleUser)
	for _, c := range []struct{ name, problem string }{
		{"Bad_Name", msg.UsernameHint(l)},
		{"x", msg.UsernameHint(l)},
		{"   ", msg.UsernameHint(l)},
		{"admin", msg.UsernameReserved(l)},
		{"taken", msg.InvalidReason(l, app.Taken)},
	} {
		w := p.post("/setup", setupFields(setupTyped(), c.name))
		if w.Code != http.StatusOK {
			t.Errorf("the name %q = %d, want 200", c.name, w.Code)
		}
		wantSetupForm(t, w, c.name, c.problem, app.FieldUsername, "the name "+c.name)
	}
	if got := p.owners(t); len(got) != 0 {
		t.Errorf("owners %q, want none", got)
	}
	// A form that does not parse is refused as every form is: on a site
	// of its own, as the setup limiter takes five a client.
	w := newPisati(t, options{}).do(request{method: http.MethodPost, target: "/setup", body: "token=%zz&username=owen"})
	if w.Code != http.StatusBadRequest {
		t.Errorf("a malformed form = %d, want 400", w.Code)
	}
}

// TestSetupGoneOnceOwner asks for the setup page once the site is set up,
// and on a site given no setup token: it is the 404 page, for GET and
// POST, which makes nothing.
func TestSetupGoneOnceOwner(t *testing.T) {
	t.Parallel()

	l := msg.English
	for name, p := range map[string]*pisati{
		"set up":           func() *pisati { p := newPisati(t, options{}); p.setUpOwner("olga"); return p }(),
		"no setup token":   newPisati(t, options{notSetUp: true}),
		"neither, and set": func() *pisati { p := newPisati(t, options{notSetUp: true}); p.setUpOwner("olga"); return p }(),
	} {
		_, doc := p.page("/setup", http.StatusNotFound)
		if text(one(t, all(doc, "h1"), "h1")) != msg.NotFoundTitle(l) {
			t.Errorf("%s: GET /setup is not the 404 page", name)
		}
		w := p.post("/setup", setupFields(setupTyped(), "owen"))
		if w.Code != http.StatusNotFound || len(w.Header().Values("Set-Cookie")) != 0 {
			t.Errorf("%s: POST /setup = %d, setting %q; want 404, setting nothing", name, w.Code, w.Header().Values("Set-Cookie"))
		}
		if got := p.owners(t); slices.Contains(got, "owen") {
			t.Errorf("%s: POST /setup made an owner", name)
		}
	}
}

// gatedPage reports whether a GET of the route of pattern, a path as
// siteRoutes names it, is the not-set-up page while the site is not set
// up: every page's but the static files', the 404 page's, the setup
// page's, a one-time link's and the enrolment's.
func gatedPage(pattern string) bool {
	switch pattern {
	case "/static/", "/", "/setup", "/link/{token}", "/enrol", "/enrol/totp", "/enrol/recovery-codes":
		return false
	}
	return true
}

// TestNotSetUpPage serves a site with no setup token and no owner set up:
// every page answers 503 with the page that says the site is not set up
// yet, which no cache keeps, and HEAD as GET; but the static files, the
// 404 page, every form's POST, the setup page's own 404, and the pages an
// owner pisati user create made sets itself up by. Once it has, the site
// is set up, and its pages are served.
func TestNotSetUpPage(t *testing.T) {
	t.Parallel()

	l := msg.English
	p := newPisati(t, options{notSetUp: true})
	for _, rt := range siteRoutes {
		if rt.method != http.MethodGet {
			continue
		}
		w := p.do(request{target: rt.target})
		if rt.pattern == "/static/" && w.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200: the static files serve before the site is set up", rt.target, w.Code)
		}
		if gated := w.Code == http.StatusServiceUnavailable; gated != gatedPage(rt.pattern) {
			t.Errorf("GET %s = %d, want the not-set-up page %t", rt.target, w.Code, gatedPage(rt.pattern))
			continue
		}
		if !gatedPage(rt.pattern) {
			continue
		}
		wantCache(t, w, noStore, "GET "+rt.target)
		doc := parse(t, w)
		if text(one(t, all(doc, "h1"), "h1")) != msg.NotSetUpTitle(l) || !strings.Contains(text(doc), msg.NotSetUpBody(l)) {
			t.Errorf("GET %s is not the page that says the site is not set up:\n%s", rt.target, w.Body.String())
		}
		if head := p.do(request{method: http.MethodHead, target: rt.target}); head.Code != http.StatusServiceUnavailable {
			t.Errorf("HEAD %s = %d, want 503", rt.target, head.Code)
		}
	}
	// A signed-in visitor, of an account the CLI made, gets it too.
	signedIn := p.signIn(p.account("uma", account.RoleUser), auth.MethodPasskey, firefoxOnMac)
	if w := p.do(request{target: "/account", cookies: []*http.Cookie{signedIn}}); w.Code != http.StatusServiceUnavailable {
		t.Errorf("GET /account signed in = %d, want 503", w.Code)
	}
	// A form's POST is no page: the sign-in's answers as it does.
	if w := p.post("/login", fields("uma", "wrong", "")); w.Code != http.StatusOK || strings.Contains(w.Body.String(), msg.NotSetUpTitle(l)) {
		t.Errorf("POST /login = %d, want the sign-in's own answer", w.Code)
	}

	// The owner the CLI makes sets itself up by its link: its page, its
	// form, and the enrolment's pages are served meanwhile.
	_, link, err := p.accounts.CreateWithLink(t.Context(), app.ActorOperatorCLI, app.NewAccount{
		Username: usernameOf(t, "olga"), Role: account.RoleOwner, State: account.StateActive, Origin: app.OriginCLI,
	})
	if err != nil {
		t.Fatal(err)
	}
	path := "/link/" + link.Token.Reveal()
	p.page(path, http.StatusOK)
	w := p.post(path, url.Values{})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/enrol" {
		t.Fatalf("POST %s = %d to %q, want 303 to /enrol", "/link/{token}", w.Code, w.Header().Get("Location"))
	}
	c, _ := setCookie(t, w, p.sessions.CookieName())
	session := requestCookie(c.Name, c.Value)
	p.page("/enrol", http.StatusOK, session)
	if w := p.do(request{target: "/enrol/totp", cookies: []*http.Cookie{session}}); w.Code == http.StatusServiceUnavailable {
		t.Error("GET /enrol/totp is the not-set-up page")
	}
	if w := p.do(request{target: "/"}); w.Code != http.StatusServiceUnavailable {
		t.Errorf("GET / with the owner not yet set up = %d, want 503", w.Code)
	}

	// Set up, as its enrolment's finish marks it.
	p.exec(`UPDATE users SET enrolled_at = created_at WHERE role = 'owner'`)
	for _, target := range []string{"/", "/login"} {
		if w := p.do(request{target: target}); w.Code != http.StatusOK {
			t.Errorf("GET %s once the owner is set up = %d, want 200", target, w.Code)
		}
	}
}

// TestSetupRaceOneOwner posts the setup page's form twice at once, with
// the right token and different names: one makes the owner, 303, and the
// other is the page that says the site is set up, 409, never a failure of
// the server's.
func TestSetupRaceOneOwner(t *testing.T) {
	t.Parallel()

	for range 5 {
		p := newPisati(t, options{})
		answers := make([]*httptest.ResponseRecorder, 2)
		var start, wg sync.WaitGroup
		start.Add(1)
		for i, name := range []string{"first", "second"} {
			wg.Go(func() {
				start.Wait()
				answers[i] = p.post("/setup", setupFields(setupTyped(), name))
			})
		}
		start.Done()
		wg.Wait()
		codes := []int{answers[0].Code, answers[1].Code}
		for _, a := range answers {
			if a.Code == http.StatusConflict && !strings.Contains(a.Body.String(), msg.SetupDone(msg.English)) {
				t.Errorf("the second of two setups at once is 409 without saying %q:\n%s", msg.SetupDone(msg.English),
					a.Body.String())
			}
		}
		slices.Sort(codes)
		if !slices.Equal(codes, []int{http.StatusSeeOther, http.StatusConflict}) {
			t.Errorf("two setups at once = %v, want one 303 and one 409", codes)
		}
		if got := p.owners(t); len(got) != 1 {
			t.Errorf("owners %q after two setups at once, want one", got)
		}
	}
}

// TestAbandonedSetupFreesSlot leaves the owner the setup page made
// without setting it up: a second is refused until the sweep of accounts
// never set up takes it, 30 minutes after its making, and then the setup
// page makes the owner again.
func TestAbandonedSetupFreesSlot(t *testing.T) {
	t.Parallel()

	start := time.Date(2026, time.November, 28, 9, 0, 0, 0, time.UTC)
	clock := newTestClock(start)
	p := newPisati(t, options{clock: clock.now})
	abandoned := p.setUp(t, "owen")
	if w := p.post("/setup", setupFields(setupTyped(), "second")); w.Code != http.StatusConflict {
		t.Errorf("a second owner before the sweep = %d, want 409", w.Code)
	}

	clock.set(start.Add(app.UnenrolledLimit - time.Millisecond))
	if n, err := p.accounts.SweepUnenrolled(t.Context()); err != nil || n != 0 {
		t.Errorf("the sweep before 30 minutes = %d, %v; want 0", n, err)
	}
	clock.set(start.Add(app.UnenrolledLimit))
	if n, err := p.accounts.SweepUnenrolled(t.Context()); err != nil || n != 1 {
		t.Errorf("the sweep at 30 minutes = %d, %v; want 1", n, err)
	}
	if p.loads(abandoned.Value) {
		t.Error("the abandoned owner's session is still live")
	}
	p.page("/setup", http.StatusOK)
	p.setUp(t, "second")
	if got := p.owners(t); !slices.Equal(got, []string{"second"}) {
		t.Errorf("owners %q, want second alone", got)
	}
}

// TestSetupLimiter posts the setup page's form more often than the setup
// limiter lets one client: the sixth POST in 5 minutes is 429, and GET is
// not limited.
func TestSetupLimiter(t *testing.T) {
	t.Parallel()

	clock := newTestClock(time.Date(2026, time.November, 28, 9, 0, 0, 0, time.UTC))
	p := newPisati(t, options{clock: clock.now})
	for i := range 5 {
		if w := p.post("/setup", setupFields("wrong", "owen")); w.Code != http.StatusOK {
			t.Fatalf("POST %d of 5 = %d, want 200", i+1, w.Code)
		}
	}
	w := p.post("/setup", setupFields(setupTyped(), "owen"))
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
		t.Errorf("the sixth POST = %d, Retry-After %q; want 429 with one", w.Code, w.Header().Get("Retry-After"))
	}
	if got := p.owners(t); len(got) != 0 {
		t.Errorf("the refused POST made the owners %q", got)
	}
	p.page("/setup", http.StatusOK)
}

// TestSetupTokenNeverShown runs the setup with a known token, wrong
// attempts first, and the owner's first page after: the token shows in
// no page, no header and no log record, in any of its spellings, and the
// wrong attempts are each told to the operator once.
func TestSetupTokenNeverShown(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	seed := []byte(webSetupSeed)
	spellings := []string{
		webSetupSeed, base64.StdEncoding.EncodeToString(seed), base64.RawStdEncoding.EncodeToString(seed),
		base64.RawURLEncoding.EncodeToString(seed), url.QueryEscape(setupTyped()),
	}
	var answers []*httptest.ResponseRecorder
	answers = append(answers, p.do(request{target: "/setup"}))
	for _, name := range []string{"Bad_Name", "admin"} {
		answers = append(answers, p.post("/setup", setupFields(setupTyped(), name)))
	}
	answers = append(answers, p.post("/setup", setupFields(setupTyped()[:40]+"AAA=", "owen")))
	w := p.post("/setup", setupFields(setupTyped()+"\n", "owen"))
	answers = append(answers, w)
	c, _ := setCookie(t, w, p.sessions.CookieName())
	answers = append(answers, p.do(request{target: "/enrol", cookies: []*http.Cookie{requestCookie(c.Name, c.Value)}}),
		p.post("/setup", setupFields(setupTyped(), "second")))
	for _, a := range answers {
		var shown strings.Builder
		shown.WriteString(a.Body.String())
		for k, vs := range a.Header() {
			shown.WriteString(k + ": " + strings.Join(vs, ", ") + "\n")
		}
		for _, s := range spellings {
			if strings.Contains(shown.String(), s) {
				t.Errorf("an answer holds the setup token as %q:\n%s", s, shown.String())
			}
		}
	}
	logged := p.logs.String()
	for _, s := range spellings {
		if strings.Contains(logged, s) {
			t.Errorf("the log holds the setup token as %q:\n%s", s, logged)
		}
	}
	wrong := 0
	for _, rec := range p.records() {
		if rec["msg"] == "wrong setup token typed on the setup page" {
			wrong++
			if rec["level"] != "WARN" {
				t.Errorf("the record of a wrong token is at %v, want WARN", rec["level"])
			}
		}
	}
	if wrong != 1 {
		t.Errorf("%d records of a wrong token, want 1", wrong)
	}
}
