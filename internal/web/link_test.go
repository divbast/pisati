// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/web"
)

// created makes the active account name with a one-time link that sets
// it up, as pisati user create does, failing the test on an error, and
// returns them and the link's path.
func (p *pisati) created(t *testing.T, name string) (account.Account, app.IssuedLink, string) {
	t.Helper()
	a, link, err := p.accounts.CreateWithLink(t.Context(), app.ActorOperatorCLI, app.NewAccount{
		Username: usernameOf(t, name), Role: account.RoleUser, State: account.StateActive, Origin: app.OriginCLI,
	})
	if err != nil {
		t.Fatalf("CreateWithLink: %v", err)
	}
	return a, link, "/link/" + link.Token.Reveal()
}

// wantTokenPage fails the test unless w is sent as a page that holds a
// token is: no cache stores it, no search engine keeps it, and no request
// it leads to carries its URL.
func wantTokenPage(t *testing.T, w *httptest.ResponseRecorder, what string) {
	t.Helper()
	wantCache(t, w, noStore, what)
	if got := w.Header().Get("Referrer-Policy"); got != "no-referrer" {
		t.Errorf("%s: Referrer-Policy %q, want no-referrer", what, got)
	}
	if got := w.Header().Get("X-Robots-Tag"); got != "noindex, nofollow" {
		t.Errorf("%s: X-Robots-Tag %q, want noindex, nofollow", what, got)
	}
}

// wantDeadLink fails the test unless w is the page that says a link does
// not work, 404.
func wantDeadLink(t *testing.T, w *httptest.ResponseRecorder, what string) {
	t.Helper()
	if w.Code != http.StatusNotFound {
		t.Fatalf("%s: %d, want 404", what, w.Code)
	}
	doc := parse(t, w)
	if got := text(one(t, all(doc, "h1"), "headings")); got != "This link doesn't work" {
		t.Errorf("%s: heading %q, want the dead link's", what, got)
	}
	if !strings.Contains(text(doc), "This link doesn't work any more. It has expired or been used. Ask the site's admin "+
		"for a new one.") {
		t.Errorf("%s: the page does not say why, nor what to do", what)
	}
}

// TestLinkGetDoesNotSpend: the page of a new account's link names it,
// says the link works once, and holds one form, which posts to the page
// itself, so that the page writes no token of its own; showing it twice
// spends nothing. It is sent as every token page is, isolated, and its
// theme form comes back to the home page.
func TestLinkGetDoesNotSpend(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	_, link, path := p.created(t, "fenna")
	for range 2 {
		w, doc := p.page(path, http.StatusOK)
		wantTokenPage(t, w, "GET the link")
		if w.Header().Get("Cross-Origin-Embedder-Policy") != "require-corp" {
			t.Error("the link's page is not isolated")
		}
		if got := text(one(t, all(doc, "h1"), "headings")); got != "Set up sign-in for fenna" {
			t.Errorf("heading %q, want Set up sign-in for fenna", got)
		}
		if !strings.Contains(text(doc), "This link works once. Continue to set up how you sign in.") {
			t.Error("the page does not say the link works once")
		}
		forms := slices.DeleteFunc(all(doc, "form"), func(f *html.Node) bool {
			action, _ := attr(f, "action")
			return action == "/_/theme"
		})
		form := one(t, forms, "the link's forms")
		if _, ok := attr(form, "action"); ok {
			t.Error("the link's form names an action, want none: it posts to the page itself")
		}
		if method, _ := attr(form, "method"); method != "post" {
			t.Errorf("the link's form's method is %q, want post", method)
		}
		if got := text(one(t, all(form, "button"), "the form's buttons")); got != "Continue" {
			t.Errorf("the button says %q, want Continue", got)
		}
		if next := themeNext(t, doc); next != "/" {
			t.Errorf("the theme form comes back to %q, want /", next)
		}
		if strings.Contains(w.Body.String(), link.Token.Reveal()) {
			t.Error("the page holds the token")
		}
	}
	if _, err := p.links.Check(t.Context(), link.Token); err != nil {
		t.Errorf("the link after two GETs: %v, want it working", err)
	}
}

// TestLinkPageOfAReset: a password reset's page says so; a reset of every
// method sets up sign-in, as a new account's does.
func TestLinkPageOfAReset(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	a := p.account("gita", account.RoleUser)
	p.password(a, "the passphrase of gita")
	p.totp(a)
	headings := []string{"Reset your password", "Set up sign-in for gita"}
	for i, k := range []app.ResetKind{app.ResetPassword, app.ResetMethods} {
		want := headings[i]
		_, link, err := p.accounts.Reset(t.Context(), app.ActorOperatorCLI, a.Username, k, app.ResetWhenLinkUsed)
		if err != nil {
			t.Fatalf("Reset(%s): %v", k, err)
		}
		_, doc := p.page("/link/"+link.Token.Reveal(), http.StatusOK)
		if got := text(one(t, all(doc, "h1"), "headings")); got != want {
			t.Errorf("a reset of %s: heading %q, want %q", k, got, want)
		}
	}
}

// TestLinkPostSpends: the form spends the link, and sends the browser,
// with a session that may only enrol and a device cookie for the account,
// to set up how it signs in; a second post, and a GET after, find a link
// that does not work, with nothing set.
func TestLinkPostSpends(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	a, _, path := p.created(t, "hanne")
	b := p.newBrowser(t, nil)
	w := b.post(path, url.Values{})
	wantRedirect(t, w, "/enrol", "the link's form")
	wantTokenPage(t, w, "POST the link")
	sess := b.session()
	if got, _ := sess.User(); got != a.ID || sess.Method() != auth.MethodEnrolment || sess.Scope() != account.ScopeEnrol {
		t.Errorf("the session is of %d, %s, scope %d; want hanne's, enrolment, Enrol", got, sess.Method(), sess.Scope())
	}
	if _, ok := b.cookies[p.throttle.CookieName()]; !ok || p.count(`SELECT count(*) FROM device_cookies WHERE user_id = ?`, a.ID) != 1 {
		t.Error("the browser has no device cookie for the account")
	}
	if got := text(one(t, all(b.page("/enrol", http.StatusOK), "h1"), "headings")); got != "Set up how you sign in" {
		t.Errorf("the enrolment page's heading is %q", got)
	}

	other := p.newBrowser(t, nil)
	w = other.post(path, url.Values{})
	wantDeadLink(t, w, "a second POST")
	if len(w.Header().Values("Set-Cookie")) != 0 {
		t.Errorf("the second POST set %q", w.Header().Values("Set-Cookie"))
	}
	wantDeadLink(t, other.get(path), "a GET after")
}

// TestLinkDeadPages: a token of no form, one no link has, and a link
// past its 24 hours each get the page that says the link does not work,
// sent as a token page is.
func TestLinkDeadPages(t *testing.T) {
	t.Parallel()

	clock := newTestClock(time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC))
	p := newPisati(t, options{clock: clock.now})
	_, _, path := p.created(t, "ivar")
	for _, target := range []string{"/link/not-a-token", "/link/" + aToken} {
		w := p.do(request{target: target})
		wantDeadLink(t, w, "GET "+target)
		wantTokenPage(t, w, "GET "+target)
		wantDeadLink(t, p.do(request{method: http.MethodPost, target: target}), "POST "+target)
	}
	clock.set(time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC))
	wantDeadLink(t, p.do(request{target: path}), "a link 24 hours old")
	wantDeadLink(t, p.do(request{method: http.MethodPost, target: path}), "a POST of a link 24 hours old")
}

// TestLinkPostReplacesTheSession: a browser signed in to another account
// that spends a link has that session ended, and holds the link's alone.
func TestLinkPostReplacesTheSession(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	before := p.signIn(p.account("jens", account.RoleUser), auth.MethodPasskey, firefoxOnMac)
	_, _, path := p.created(t, "jule")
	b := p.newBrowser(t, before)
	w := b.post(path, url.Values{})
	wantRedirect(t, w, "/enrol", "the link's form")
	var sessions []string
	for _, v := range w.Header().Values("Set-Cookie") {
		if strings.HasPrefix(v, p.sessions.CookieName()+"=") {
			sessions = append(sessions, v)
		}
	}
	if len(sessions) != 1 || p.loads(before.Value) {
		t.Errorf("Set-Cookie %q, the old session live %t; want one session cookie, the old session ended", sessions,
			p.loads(before.Value))
	}
}

// TestLinkPostRefusedCrossOrigin: a post of the link's form from another
// site is refused, and the link still works.
func TestLinkPostRefusedCrossOrigin(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	_, link, path := p.created(t, "karl")
	w := p.do(request{method: http.MethodPost, target: path, header: map[string]string{
		"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example",
	}})
	if w.Code != http.StatusForbidden {
		t.Errorf("a cross-site POST = %d, want 403", w.Code)
	}
	if _, err := p.links.Check(t.Context(), link.Token); err != nil {
		t.Errorf("the link after a refused POST: %v, want it working", err)
	}
}

// TestTokenPathNeverLogged: through serve's chain, with the access log's
// and Recover's mask built from TokenPaths, every record of a request to
// a one-time link's path, or an invite's, names the pattern, never the
// token: the page, its form, a cross-origin refusal, the limiter's 429,
// the session middleware's 500, the mux's 405, the 404 page for a longer
// path, and a panic in a route of a token path.
func TestTokenPathNeverLogged(t *testing.T) {
	t.Parallel()

	for pattern, made := range map[string]func(t *testing.T, p *pisati) (string, string){
		"/link/{token}": func(t *testing.T, p *pisati) (string, string) {
			_, link, path := p.created(t, fmt.Sprintf("lars-%d", p.count(`SELECT count(*) FROM users`)))
			return link.Token.Reveal(), path
		},
		"/invite/{token}": func(_ *testing.T, p *pisati) (string, string) {
			_, tok := p.operatorInvite(1)
			return tok.Reveal(), "/invite/" + tok.Reveal()
		},
		"/share/{token}": func(_ *testing.T, p *pisati) (string, string) {
			n := p.count(`SELECT count(*) FROM users`)
			bw := p.writer(fmt.Sprintf("sara-%d", n), account.RoleUser)
			path := p.share(bw, p.newPost(bw, edit("Shared."), app.HowSave))
			return strings.TrimPrefix(path, "/share/"), path
		},
	} {
		t.Run(pattern, func(t *testing.T) {
			t.Parallel()
			// A share link has no form: a POST of it is the mux's 405.
			post := http.StatusSeeOther
			if pattern == "/share/{token}" {
				post = http.StatusMethodNotAllowed
			}
			tokenPathNeverLogged(t, pattern, made, post)
		})
	}
}

// tokenPathNeverLogged is TestTokenPathNeverLogged for the token path of
// pattern, whose tokens made makes, returning each with its path, and
// whose POST answers post.
func tokenPathNeverLogged(t *testing.T, pattern string, made func(*testing.T, *pisati) (string, string), post int) {
	p := newPisati(t, options{})
	mask, err := httpx.NewPathMask(web.TokenPaths()...)
	if err != nil {
		t.Fatal(err)
	}
	// serve's chain around site, with a page limiter of its own, whose
	// clock never moves, and whose burst is 30 requests.
	chain := func(site http.Handler) http.Handler {
		limits := httpx.PageLimiterOptions()
		limits.Burst = 30
		pages, err := httpx.NewLimiter(limits, func() time.Time { return time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC) })
		if err != nil {
			t.Fatal(err)
		}
		return httpx.Chain(site, httpx.RequestID(), httpx.Recover(p.log, mask), httpx.AccessLog(p.log, time.Now, mask),
			httpx.SecurityHeaders(baseURL(t, origin), config.HSTSHostOnly, config.Dev{}), httpx.CrossOrigin(baseURL(t, origin), p.site, web.ServerPost),
			pages.Middleware(httpx.NewClientIP(nil), p.site), web.SessionMiddleware(p.sessions, p.bad, p.log))
	}
	h := chain(p.site.Handler())
	secret, path := made(t, p)
	otherSecret, otherPath := made(t, p)
	// A form posted names an account, as an invite's asks for one; a
	// link's form takes none, and its body is not read.
	send := func(method, target string, header map[string]string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		var body io.Reader
		if method == http.MethodPost {
			body = strings.NewReader(fmt.Sprintf("username=tara-%d", p.count(`SELECT count(*) FROM users`)))
		}
		r := httptest.NewRequestWithContext(t.Context(), method, target, body)
		r.Host, r.RemoteAddr = host, "192.0.2.1:1234"
		if method != http.MethodGet {
			r.Header.Set("Sec-Fetch-Site", "same-origin")
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		for k, v := range header {
			r.Header.Set(k, v)
		}
		for _, c := range cookies {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	statuses := []int{
		send(http.MethodGet, path, nil).Code,
		send(http.MethodPost, path, nil).Code,
		send(http.MethodPost, otherPath, map[string]string{"Sec-Fetch-Site": "cross-site"}).Code,
		send(http.MethodPut, otherPath, nil).Code,
		send(http.MethodGet, otherPath+"/more", nil).Code,
	}
	if want := []int{200, post, 403, 405, 404}; !slices.Equal(statuses, want) {
		t.Errorf("the answers are %v, want %v", statuses, want)
	}
	// The session middleware's 500: a session cookie whose table is gone.
	cookie := p.signIn(p.account("lotte", account.RoleUser), auth.MethodPasskey, firefoxOnMac)
	p.exec(`ALTER TABLE sessions RENAME TO sessions_gone`)
	if w := send(http.MethodGet, otherPath, nil, cookie); w.Code != http.StatusInternalServerError {
		t.Errorf("GET with the sessions gone = %d, want 500", w.Code)
	}
	p.exec(`ALTER TABLE sessions_gone RENAME TO sessions`)
	// The limiter's 429, once the burst is spent.
	limited := 0
	for range 40 {
		if send(http.MethodGet, otherPath, nil).Code == http.StatusTooManyRequests {
			limited++
		}
	}
	if limited == 0 {
		t.Error("the limiter answered no request 429")
	}
	// A panic in a route of a token path.
	mux := http.NewServeMux()
	p.site.Route(mux, "GET "+pattern, &web.Public{}, httpx.Isolated, 0, http.HandlerFunc(
		func(http.ResponseWriter, *http.Request) { panic("a handler of a token path") }))
	h = chain(web.CachePolicy(mux))
	if w := send(http.MethodGet, path, nil); w.Code != http.StatusInternalServerError {
		t.Errorf("the panicking route = %d, want 500", w.Code)
	}

	answered := map[float64]bool{}
	panicked := 0
	for _, rec := range p.records() {
		switch rec["msg"] {
		case "request answered":
			if rec["path"] != pattern {
				t.Errorf("a record of a request to a token path has the path %v, want %s", rec["path"], pattern)
			}
			if status, ok := rec["status"].(float64); ok {
				answered[status] = true
			}
		case "request handler crashed with a panic":
			panicked++
			if rec["path"] != pattern {
				t.Errorf("the panic's record has the path %v, want %s", rec["path"], pattern)
			}
		}
	}
	for _, status := range []float64{200, float64(post), 403, 405, 404, 500, 429} {
		if !answered[status] {
			t.Errorf("no record of an answer %v to a path of %s", status, pattern)
		}
	}
	if panicked != 1 {
		t.Errorf("%d records of the panic, want 1", panicked)
	}
	for _, secret := range []string{secret, otherSecret} {
		if strings.Contains(p.logs.String(), secret) {
			t.Errorf("the log holds a token: %s", p.logs)
		}
	}
}

// TestLinkPostedAgainGoesOn: the link's form posted again by the browser
// its first post signed in, with the session cookie that post set, as
// back then send again does, goes on to the enrolment page, and not to
// the page that says the link does not work; posted from a browser with
// no session, it is that page, 404.
func TestLinkPostedAgainGoesOn(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	_, _, path := p.created(t, "alice")
	b := p.newBrowser(t, nil)
	if w := b.post(path, url.Values{}); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/enrol" {
		t.Fatalf("the link's first post = %d to %q, want 303 to /enrol", w.Code, w.Header().Get("Location"))
	}
	w := b.post(path, url.Values{})
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/enrol" {
		t.Errorf("the link posted again from its session = %d to %q, want 303 to /enrol", w.Code,
			w.Header().Get("Location"))
	}
	if got := p.post(path, url.Values{}); got.Code != http.StatusNotFound {
		t.Errorf("the link posted again from no session = %d, want 404", got.Code)
	}
}

// TestLinkURL: the link the operator passes on is the site's base, the
// link's path, and the token, as the link's page is served.
func TestLinkURL(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	_, link, path := p.created(t, "alice")
	if got, want := web.LinkURL(baseURL(t, origin), link.Token), origin+path; got != want {
		t.Errorf("LinkURL = %q, want %q", got, want)
	}
}

// TestLinkPostOfNoForm: a post to a link's path whose body is no form is
// the invalid page, 400, and spends nothing: the link still works.
func TestLinkPostOfNoForm(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	_, _, path := p.created(t, "alice")
	if w := p.do(request{method: http.MethodPost, target: path, body: "%zz"}); w.Code != http.StatusBadRequest {
		t.Errorf("a post of no form = %d, want 400", w.Code)
	}
	if w := p.post(path, url.Values{}); w.Code != http.StatusSeeOther {
		t.Errorf("the link posted after = %d, want 303: it was spent", w.Code)
	}
}
