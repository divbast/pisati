// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"fmt"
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
	sitecfg "github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/testtier"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// adminPost posts form to target from the panel's page from, with the
// cookie c, as a browser does.
func (p *pisati) adminPost(target, from string, form url.Values, c *http.Cookie) *httptest.ResponseRecorder {
	p.t.Helper()
	return p.do(request{
		method: http.MethodPost, target: target, body: form.Encode(), header: map[string]string{"Referer": origin + from},
		cookies: []*http.Cookie{c},
	})
}

// applicant makes name an application waiting, as the sign-up page and
// the set-up of its sign-in leave one.
func (p *pisati) applicant(name string) {
	p.t.Helper()
	u, err := account.ParseUsername(name)
	if err != nil {
		p.t.Fatal(err)
	}
	a, err := p.accounts.Create(p.t.Context(), app.ActorAccount, app.NewAccount{
		Username: u, Role: account.RoleUser, State: account.StatePending, Origin: app.OriginSignup,
	})
	if err != nil {
		p.t.Fatalf("Create(%s): %v", name, err)
	}
	p.exec(`UPDATE users SET enrolled_at = created_at, application_note = 'I write about rain.' WHERE id = ?`, a.ID)
}

// stateOf returns the role and state of the account name, and false when
// there is none.
func (p *pisati) stateOf(name string) (account.Role, account.State, bool) {
	p.t.Helper()
	u, err := account.ParseUsername(name)
	if err != nil {
		p.t.Fatal(err)
	}
	a, ok, err := p.accounts.Find(p.t.Context(), u)
	if err != nil {
		p.t.Fatalf("Get(%s): %v", name, err)
	}
	return a.Role, a.State, ok
}

// filled returns the path of pattern, a route's, without its method,
// each wildcard given a value a request could hold.
func filled(pattern string) (method, path string) {
	method, path, _ = strings.Cut(pattern, " ")
	return method, strings.NewReplacer("{username}", "bob", "{name}", "bob", "{id}", "aaaaaaaaaaaaaaaaaaaaaaaaaa", "{page}", "about").Replace(path)
}

// TestNotAdminAnswersAsMissing: every route of the panel, as the router
// holds them, answers a user, a trusted account, a session that may only
// set up its sign-in, and the old session of an admin since turned off,
// exactly as the same request to a path no route takes: its own method,
// the other one, and a form past the body limit.
func TestNotAdminAnswersAsMissing(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()

	p := newPisati(t, options{})
	p.account("bob", account.RoleUser)
	sessions := map[string]*http.Cookie{
		"a user":    p.signIn(p.account("uma", account.RoleUser), auth.MethodPasskey, firefoxOnMac),
		"a trusted": p.signIn(p.account("tia", account.RoleTrusted), auth.MethodPasskey, firefoxOnMac),
		"an enrolling admin": p.signIn(p.account("eve", account.RoleAdmin), auth.MethodEnrolment,
			firefoxOnMac),
	}
	off := p.account("ada", account.RoleAdmin)
	sessions["a turned-off admin"] = p.signIn(off, auth.MethodPasskey, firefoxOnMac)
	p.exec(`UPDATE users SET state = 'disabled' WHERE id = ?`, off.ID)

	var patterns []string
	for _, pat := range p.site.Patterns() {
		if _, path := filled(pat); path == "/admin" || strings.HasPrefix(path, "/admin/") {
			patterns = append(patterns, pat)
		}
	}
	if len(patterns) < 16 {
		t.Fatalf("%d routes under /admin, want every page and form of the panel: %q", len(patterns), patterns)
	}
	// And a path of the panel no route takes, which must look the same.
	patterns = append(patterns, "GET /admin/nothing-here")
	big := strings.Repeat("a", int(httpx.FormLimit)+1)
	for who, c := range sessions {
		for _, pat := range patterns {
			method, path := filled(pat)
			other := http.MethodGet
			if method == http.MethodGet {
				other = http.MethodPost
			}
			for _, req := range []request{
				{method: method, target: path},
				{method: other, target: path},
				{method: http.MethodPost, target: path, body: "username=" + big},
			} {
				req.cookies = []*http.Cookie{c}
				got := p.do(req)
				req.target = "/.missing"
				want := p.do(req)
				what := fmt.Sprintf("%s, %s %s (%d bytes)", who, req.method, path, len(req.body))
				if got.Code != http.StatusNotFound && got.Code != http.StatusMethodNotAllowed {
					t.Errorf("%s: %d, want a missing page's 404 or 405", what, got.Code)
				}
				sameAnswer(t, what, unNonced(got), unNonced(want))
			}
		}
	}
}

// refusedLines returns how many warnings of the operator's log say a
// non-admin asked for the panel, by the account a and the method method.
func (p *pisati) refusedLines(a account.Account, method string) int {
	p.t.Helper()
	n := 0
	for _, r := range p.records() {
		if r["level"] == "WARN" && r["msg"] == "a non-admin asked for the admin panel" &&
			r["actor"] == a.PublicID.String() && r["method"] == method {
			n++
		}
	}
	return n
}

// TestNotAdminAnswersAsMissingFast: a user's requests of the panel, to a
// page, to a form with a body past the limit, with a GET to a form, to a
// path no route takes and with HEAD, are answered exactly as the same
// requests to a path no route takes; each is logged once, by the account
// and the method alone, and a visitor with no session is logged not at
// all.
func TestNotAdminAnswersAsMissingFast(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.account("uma", account.RoleUser)
	c := p.signIn(uma, auth.MethodPasskey, firefoxOnMac)
	big := strings.Repeat("a", int(httpx.FormLimit)+1)
	reqs := []request{
		{method: http.MethodGet, target: "/admin/accounts/bob?role=admin"},
		{method: http.MethodPost, target: "/admin/accounts/bob/disable", body: "username=" + big},
		{method: http.MethodGet, target: "/admin/accounts/bob/disable"},
		{method: http.MethodGet, target: "/admin/secret-page"},
		{method: http.MethodHead, target: "/admin"},
	}
	for _, req := range reqs {
		req.cookies = []*http.Cookie{c}
		what := req.method + " " + req.target
		got := p.do(req)
		if i := strings.IndexByte(what, '?'); i >= 0 {
			req.target = "/.missing" + what[i:]
		} else {
			req.target = "/.missing"
		}
		sameAnswer(t, what, unNonced(got), unNonced(p.do(req)))
	}
	for method, want := range map[string]int{http.MethodGet: 3, http.MethodPost: 1, http.MethodHead: 1} {
		if n := p.refusedLines(uma, method); n != want {
			t.Errorf("%d refusals of %s logged, want %d:\n%s", n, method, want, p.logs.String())
		}
	}
	for _, leak := range []string{"bob", "secret-page", "role=admin", big[:64]} {
		if strings.Contains(p.logs.String(), leak) {
			t.Errorf("the log holds %q", leak)
		}
	}
	p.do(request{target: "/admin"})
	if strings.Count(p.logs.String(), "a non-admin asked for the admin panel") != 5 {
		t.Errorf("a visitor with no session was logged:\n%s", p.logs.String())
	}
}

// TestSignedOutGoesToSignIn: a visitor with no session is sent to sign in,
// and back to the panel's page.
func TestSignedOutGoesToSignIn(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	wantRedirect(t, p.do(request{target: "/admin"}), "/login?next=%2Fadmin", "the overview")
	wantRedirect(t, p.do(request{target: "/admin/accounts/bob"}), "/login?next=%2Fadmin%2Faccounts%2Fbob",
		"an account's page")
}

// TestStaleGetGoesToConfirm: an admin who has not confirmed it is them in
// the last 10 minutes is sent to confirm it, reading included, and back;
// a form sent then changes nothing.
func TestStaleGetGoesToConfirm(t *testing.T) {
	t.Parallel()

	clock := newTestClock(time.Now())
	p := newPisati(t, options{clock: clock.now})
	p.account("uma", account.RoleUser)
	ada := p.signIn(p.account("ada", account.RoleAdmin), auth.MethodPasskey, firefoxOnMac)
	clock.set(clock.now().Add(auth.StepUpWindow + time.Second))
	wantRedirect(t, p.do(request{target: "/admin", cookies: []*http.Cookie{ada}}), "/account/confirm?next=%2Fadmin",
		"a stale overview")
	w := p.adminPost("/admin/accounts/uma/disable", "/admin/accounts/uma", nil, ada)
	wantRedirect(t, w, "/account/confirm?next=%2Fadmin%2Faccounts%2Fuma", "a stale form")
	if _, st, _ := p.stateOf("uma"); st != account.StateActive {
		t.Errorf("a stale form turned uma %s", st)
	}
}

// TestOverviewPage: the overview counts what waits, what needs attention
// and the site, in the approved words, as a page no cache keeps and that
// is cross-origin isolated; a single-user site's panel has no page of
// accounts, sign-ups or invites.
func TestOverviewPage(t *testing.T) {
	t.Parallel()

	l := msg.English
	p := newPisati(t, options{})
	olive := p.account("olive", account.RoleOwner)
	c := p.signIn(olive, auth.MethodPasskey, firefoxOnMac)
	p.applicant("amy")
	w, doc := p.page("/admin", http.StatusOK, c)
	wantCache(t, w, noStore, "the overview")
	if got := w.Header().Get("Cross-Origin-Embedder-Policy"); got != "require-corp" {
		t.Errorf("Cross-Origin-Embedder-Policy %q, want require-corp", got)
	}
	o, err := p.panel.Overview(t.Context(), p.session(c))
	if err != nil {
		t.Fatal(err)
	}
	page := text(doc)
	for _, want := range []string{
		"Waiting for you", "1 sign-up to review", "Needs attention", "Nothing needs attention.", "This site",
		msg.AdminSiteCounts(l, o.Accounts, o.Blogs, o.Published, "0.9.0"), "Pisati v0.9.0",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the overview does not say %q:\n%s", want, page)
		}
	}
	for href, want := range map[string]string{
		"/admin/signups": "Sign-ups (1)", "/admin/accounts": "Accounts", "/admin/invites": "Invites",
		"/admin/ownership": msg.AdminOwnership(l),
	} {
		if links := byAttr(doc, "a", "href", href); len(links) == 0 || !strings.HasPrefix(text(links[0]), want) {
			t.Errorf("no link to %s reading %q", href, want)
		}
	}

	single := newPisati(t, options{mode: sitecfg.ModeSingle})
	sc := single.signIn(single.account("sol", account.RoleOwner), auth.MethodPasskey, firefoxOnMac)
	_, doc = single.page("/admin", http.StatusOK, sc)
	for _, href := range []string{"/admin/signups", "/admin/accounts", "/admin/invites"} {
		if len(byAttr(doc, "a", "href", href)) != 0 {
			t.Errorf("a single-user site's panel links to %s", href)
		}
		if w := single.do(request{target: href, cookies: []*http.Cookie{sc}}); w.Code != http.StatusNotFound {
			t.Errorf("a single-user site's %s = %d, want 404", href, w.Code)
		}
	}
}

// postedForms returns the action of each form of doc that posts.
func postedForms(doc *html.Node) []string {
	var out []string
	for _, f := range byAttr(doc, "form", "method", "post") {
		if a, _ := attr(f, "action"); strings.HasPrefix(a, "/admin/") {
			out = append(out, a)
		}
	}
	return out
}

// TestAccountPageShowsOnlyAllowedActions: an account's page offers the
// changes the admin may make to it, and no other; a change sent by hand
// that it does not offer is refused, logged, and changes nothing.
func TestAccountPageShowsOnlyAllowedActions(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	olive := p.signIn(p.account("olive", account.RoleOwner), auth.MethodPasskey, firefoxOnMac)
	adaAcct := p.account("ada", account.RoleAdmin)
	ada := p.signIn(adaAcct, auth.MethodPasskey, firefoxOnMac)
	p.account("abe", account.RoleAdmin)
	uma := p.account("uma", account.RoleUser)
	p.exec(`UPDATE users SET blogs_held = 1 WHERE id = ?`, uma.ID)

	acts := func(name string) []string {
		return []string{
			"/admin/accounts/" + name + "/allow-blogs", "/admin/accounts/" + name + "/role",
			"/admin/accounts/" + name + "/disable", "/admin/accounts/" + name + "/signout",
		}
	}
	for _, c := range []struct {
		who     string
		cookie  *http.Cookie
		of      string
		forms   []string
		roles   []string
		deletes bool
	}{
		{"the owner", olive, "ada", acts("ada")[1:], []string{"user", "trusted", "admin"}, true},
		{"the owner", olive, "uma", acts("uma"), []string{"user", "trusted", "admin"}, true},
		{"an admin", ada, "uma", acts("uma"), []string{"user", "trusted"}, true},
		{"an admin", ada, "abe", nil, nil, false},
		{"an admin", ada, "olive", nil, nil, false},
		{"an admin", ada, "ada", nil, nil, false},
		{"the owner", olive, "olive", nil, nil, false},
	} {
		what := c.who + " on " + c.of
		_, doc := p.page("/admin/accounts/"+c.of, http.StatusOK, c.cookie)
		if got := postedForms(doc); !slices.Equal(got, c.forms) {
			t.Errorf("%s: forms %q, want %q", what, got, c.forms)
		}
		var roles []string
		for _, o := range all(doc, "option") {
			v, _ := attr(o, "value")
			roles = append(roles, v)
		}
		if !slices.Equal(roles, c.roles) {
			t.Errorf("%s: roles offered %q, want %q", what, roles, c.roles)
		}
		deletes := len(byAttr(doc, "a", "href", "/admin/accounts/"+c.of+"/delete")) == 1
		if deletes != c.deletes {
			t.Errorf("%s: links to delete: %t, want %t", what, deletes, c.deletes)
		}
		if !strings.Contains(text(doc), msg.AdminNoReset(msg.English)) {
			t.Errorf("%s: the page does not say sign-ins can't be reset", what)
		}
	}

	wantRedirect(t, p.adminPost("/admin/accounts/uma/allow-blogs", "/admin/accounts/uma", nil, ada),
		"/admin/accounts/uma?done=blogs", "allowing new blogs")
	wantRedirect(t, p.adminPost("/admin/accounts/uma/role", "/admin/accounts/uma", url.Values{"role": {"trusted"}}, ada),
		"/admin/accounts/uma?done=role", "making uma trusted")
	if r, _, _ := p.stateOf("uma"); r != account.RoleTrusted {
		t.Errorf("uma is %s, want trusted", r)
	}
	_, doc := p.page("/admin/accounts/uma?done=role", http.StatusOK, ada)
	if got := text(one(t, byAttr(doc, "p", "role", "status"), "the result")); got != msg.AdminDoneRole(msg.English) {
		t.Errorf("the result reads %q", got)
	}

	for target, form := range map[string]url.Values{
		"/admin/accounts/abe/disable": nil, "/admin/accounts/uma/role": {"role": {"admin"}},
	} {
		if w := p.adminPost(target, "/admin/accounts/abe", form, ada); w.Code != http.StatusForbidden {
			t.Errorf("an admin's %s = %d, want 403", target, w.Code)
		}
	}
	if r, st, _ := p.stateOf("abe"); r != account.RoleAdmin || st != account.StateActive {
		t.Errorf("abe is %s and %s after refused changes", r, st)
	}
	if r, _, _ := p.stateOf("uma"); r != account.RoleTrusted {
		t.Errorf("uma is %s after a refused change", r)
	}
	refused := 0
	for _, r := range p.records() {
		if r["level"] == "WARN" && strings.HasPrefix(fmt.Sprint(r["msg"]), "an admin panel request was refused") &&
			r["actor"] == adaAcct.PublicID.String() && strings.HasPrefix(fmt.Sprint(r["route"]), "POST /admin/accounts/") {
			refused++
		}
	}
	if refused != 2 {
		t.Errorf("%d refusals logged, want 2:\n%s", refused, p.logs.String())
	}
}

// TestDeleteNeedsTypedName: an account is deleted from the panel only once
// its username is typed; the page is refused to an admin who may not
// delete the account.
func TestDeleteNeedsTypedName(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	ada := p.signIn(p.account("ada", account.RoleAdmin), auth.MethodPasskey, firefoxOnMac)
	p.account("abe", account.RoleAdmin)
	p.account("uma", account.RoleUser)
	_, doc := p.page("/admin/accounts/uma/delete", http.StatusOK, ada)
	if !strings.Contains(text(doc), msg.AdminDeleteIntro(msg.English)) {
		t.Errorf("the delete page does not say what it does:\n%s", text(doc))
	}
	if w := p.do(request{target: "/admin/accounts/abe/delete", cookies: []*http.Cookie{ada}}); w.Code != http.StatusForbidden {
		t.Errorf("an admin's delete page of an admin = %d, want 403", w.Code)
	}
	from := "/admin/accounts/uma/delete"
	for _, typed := range []string{"", "um", "abe"} {
		if w := p.adminPost(from, from, url.Values{"username": {typed}}, ada); w.Code != http.StatusBadRequest {
			t.Errorf("typed %q = %d, want 400", typed, w.Code)
		}
	}
	if _, _, ok := p.stateOf("uma"); !ok {
		t.Fatal("uma was deleted without its name typed")
	}
	wantRedirect(t, p.adminPost(from, from, url.Values{"username": {" UMA "}}, ada), "/admin/accounts?done=deleted",
		"typed UMA")
	if _, _, ok := p.stateOf("uma"); ok {
		t.Error("uma is still there")
	}
}

// TestOwnershipOwnerOnly: only the owner moves the site's ownership, and
// becomes an admin; an admin is refused the page and the form.
func TestOwnershipOwnerOnly(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	olive := p.signIn(p.account("olive", account.RoleOwner), auth.MethodPasskey, firefoxOnMac)
	ada := p.signIn(p.account("ada", account.RoleAdmin), auth.MethodPasskey, firefoxOnMac)
	p.maker("abe", account.RoleAdmin)
	if w := p.do(request{target: "/admin/ownership", cookies: []*http.Cookie{ada}}); w.Code != http.StatusForbidden {
		t.Errorf("an admin's ownership page = %d, want 403", w.Code)
	}
	if w := p.adminPost("/admin/ownership", "/admin/ownership", url.Values{"username": {"abe"}}, ada); w.Code != http.StatusForbidden {
		t.Errorf("an admin's move of the ownership = %d, want 403", w.Code)
	}
	if r, _, _ := p.stateOf("olive"); r != account.RoleOwner {
		t.Fatalf("olive is %s after a refused move", r)
	}
	_, doc := p.page("/admin/ownership", http.StatusOK, olive)
	if !strings.Contains(text(doc), "Type the username of the new owner. You'll become an admin.") {
		t.Errorf("the ownership page does not say what it does:\n%s", text(doc))
	}
	wantRedirect(t, p.adminPost("/admin/ownership", "/admin/ownership", url.Values{"username": {"abe"}}, olive),
		"/admin?done=ownership", "the owner's move")
	if r, _, _ := p.stateOf("abe"); r != account.RoleOwner {
		t.Errorf("abe is %s, want the owner", r)
	}
	if r, _, _ := p.stateOf("olive"); r != account.RoleAdmin {
		t.Errorf("olive is %s, want an admin", r)
	}
}

// TestSignupApproveDecline: the sign-ups page lists the applications
// waiting, the oldest first; approving one makes the account active, and
// declining one deletes it.
func TestSignupApproveDecline(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	ada := p.signIn(p.account("ada", account.RoleAdmin), auth.MethodPasskey, firefoxOnMac)
	p.applicant("amy")
	p.applicant("ann")
	_, doc := p.page("/admin/signups", http.StatusOK, ada)
	if got := postedForms(doc); !slices.Equal(got, []string{
		"/admin/signups/amy/approve", "/admin/signups/amy/decline", "/admin/signups/ann/approve", "/admin/signups/ann/decline",
	}) {
		t.Errorf("forms %q", got)
	}
	wantRedirect(t, p.adminPost("/admin/signups/amy/approve", "/admin/signups", nil, ada), "/admin/signups?done=approved",
		"approving amy")
	wantRedirect(t, p.adminPost("/admin/signups/ann/decline", "/admin/signups", nil, ada), "/admin/signups?done=declined",
		"declining ann")
	if _, st, _ := p.stateOf("amy"); st != account.StateActive {
		t.Errorf("amy is %s, want active", st)
	}
	if _, _, ok := p.stateOf("ann"); ok {
		t.Error("ann is still there")
	}
	_, doc = p.page("/admin/signups?done=declined", http.StatusOK, ada)
	if page := text(doc); !strings.Contains(page, msg.AdminNoSignups(msg.English)) ||
		!strings.Contains(page, msg.AdminDoneDeclined(msg.English)) {
		t.Errorf("the sign-ups page after both:\n%s", page)
	}
}

// TestWithdrawAnyInvite: an admin sees and withdraws an invite another
// account made.
func TestWithdrawAnyInvite(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	ada := p.signIn(p.account("ada", account.RoleAdmin), auth.MethodPasskey, firefoxOnMac)
	_, abe := p.maker("abe", account.RoleAdmin)
	inv, _, err := p.invites.Make(t.Context(), &app.MakerSession{Session: p.session(abe)}, app.InviteSpec{Uses: 1})
	if err != nil {
		t.Fatal(err)
	}
	withdraw := "/admin/invites/" + inv.ID.String() + "/withdraw"
	_, doc := p.page("/admin/invites", http.StatusOK, ada)
	if !strings.Contains(text(doc), "Made by abe") || len(byAttr(doc, "form", "action", withdraw)) != 1 {
		t.Fatalf("the invites page:\n%s", text(doc))
	}
	wantRedirect(t, p.adminPost(withdraw, "/admin/invites", nil, ada), "/admin/invites?done=withdrawn", "withdrawing")
	var ended bool
	if err := p.invites.List(t.Context(), &app.MakerOperator{}, func(i app.Invite) error {
		ended = i.ID == inv.ID && i.Ended
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !ended {
		t.Error("the invite still works")
	}
	if w := p.adminPost("/admin/invites/aaaaaaaaaaaaaaaaaaaaaaaaaa/withdraw", "/admin/invites", nil, ada); w.Code != http.StatusNotFound {
		t.Errorf("withdrawing no invite = %d, want 404", w.Code)
	}
}

// TestAdminLinkOnAccountPage: the account page links to the panel for the
// owner and the admins alone.
func TestAdminLinkOnAccountPage(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	for _, r := range account.Roles() {
		c := p.signIn(p.account("x"+r.String(), r), auth.MethodPasskey, firefoxOnMac)
		_, doc := p.page("/account", http.StatusOK, c)
		links := byAttr(doc, "a", "href", "/admin")
		if got := len(links) == 1 && text(links[0]) == "Admin"; got != r.Privileged() {
			t.Errorf("a %s's account page links to the panel: %t", r, got)
		}
	}
}
