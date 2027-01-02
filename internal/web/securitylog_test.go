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
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// chainBroken is the message of the operator's record of a security log
// whose chain does not hold.
const chainBroken = "security log no longer matches what Pisati wrote, at or after the entry named here: this " +
	"happens when the database file is changed outside Pisati. If no one changed it by hand, compare the database " +
	"with a backup, and restore one with pisati restore if needed. If you know why it changed and want to keep the " +
	"database, run pisati user acknowledge-log: the warning then stops. pisati user list shows which account has the " +
	"ID named here"

// logLines returns each entry of the security log the page doc shows, in
// order, as the texts of its paragraphs joined by " | ".
func logLines(t *testing.T, doc *html.Node) []string {
	t.Helper()
	section := one(t, byAttr(doc, "section", "aria-labelledby", "log-heading"), "the log's section")
	if h := text(one(t, byAttr(section, "h2", "id", "log-heading"), "the log's heading")); h != "Security log" {
		t.Errorf("the log's heading is %q", h)
	}
	var out []string
	for _, li := range all(section, "li") {
		var parts []string
		for _, p := range all(li, "p") {
			parts = append(parts, text(p))
		}
		out = append(out, strings.Join(parts, " | "))
	}
	return out
}

// chainRecords returns the account and entry each record of a broken
// chain the site logged names, as "account entry".
func (p *pisati) chainRecords() []string {
	p.t.Helper()
	var out []string
	for _, r := range p.records() {
		if r["msg"] != chainBroken {
			continue
		}
		if r["level"] != "WARN" {
			p.t.Errorf("the record of a broken chain is at %v, want WARN", r["level"])
		}
		out = append(out, fmt.Sprintf("%v %v", r["account"], r["entry"]))
	}
	return out
}

// TestLogPage: the security page lists the account's security log, the
// newest first, each entry with its text, its time, the browser and
// system it was done from, by their proper names, and who did it: the
// account itself, or the site's operator with the command line, for whom
// there is no browser. It shows no IP address. A chain that holds writes
// no record; and once the entries are 90 days old, the sweep removes them,
// and the page lists none.
func TestLogPage(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	clock := newTestClock(at)
	p := newPisati(t, options{clock: clock.now})
	uma := p.account("uma", account.RoleUser)
	clock.set(at.Add(time.Minute))
	if err := p.accounts.SetRole(t.Context(), app.ByOperator{}, uma.Username, account.RoleTrusted); err != nil {
		t.Fatal(err)
	}
	clock.set(at.Add(2 * time.Minute))
	c := p.signIn(uma, auth.MethodPasskey, firefoxOnMac)
	const remote = "192.0.2.77:4321"
	w := p.do(request{
		method: http.MethodPost, target: "/account/sessions/revoke-others", cookies: []*http.Cookie{c}, remote: remote,
	})
	wantRedirect(t, w, "/account", "signing out everywhere else")

	w = p.do(request{target: "/account", cookies: []*http.Cookie{c}, remote: remote})
	if w.Code != http.StatusOK {
		t.Fatalf("GET /account = %d", w.Code)
	}
	want := []string{
		"Signed out everywhere else | 27 November 2026, 09:02 UTC | Firefox on macOS | by you",
		"Role changed to trusted | 27 November 2026, 09:01 UTC | by the site's operator, with the command line",
		"Account created | 27 November 2026, 09:00 UTC | by the site's operator, with the command line",
	}
	if got := logLines(t, parse(t, w)); !slices.Equal(got, want) {
		t.Errorf("the log:\n%q\nwant, the newest first:\n%q", got, want)
	}
	if strings.Contains(w.Body.String(), "192.0.2") {
		t.Error("the page shows an IP address")
	}
	if got := p.chainRecords(); len(got) != 0 {
		t.Errorf("a chain that holds was recorded as broken: %v", got)
	}

	clock.set(at.Add(app.SecurityLogRetention + 2*time.Minute))
	if n, err := p.deps.SecurityLog.Sweep(t.Context()); err != nil || n != 3 {
		t.Fatalf("Sweep = %d, %v; want the 3 entries", n, err)
	}
	var left int
	if err := p.store.DB().QueryRowContext(t.Context(), `SELECT count(*) FROM security_events WHERE user_id = ?`,
		uma.ID).Scan(&left); err != nil || left != 0 {
		t.Errorf("%d entries left after the sweep (%v), want none", left, err)
	}
	_, doc := p.page("/account", http.StatusOK, p.signIn(uma, auth.MethodPasskey, firefoxOnMac))
	if got := logLines(t, doc); len(got) != 0 {
		t.Errorf("the log after the sweep: %q, want none", got)
	}
	if got := p.chainRecords(); len(got) != 0 {
		t.Errorf("the chain the sweep shortened was recorded as broken: %v", got)
	}
}

// loggedEvent is one row of the security log, as a test stores it.
type loggedEvent struct {
	kind, method, factor, detail, actor, browser, system string
	// line is the entry as the page shows it, but for its time.
	line string
}

// storeEvents stores events in a's security log, the first at from and
// each a minute after the one before, numbered on from the account's
// making, with MACs no key made: a chain that does not hold, from entry
// 2 on.
func (p *pisati) storeEvents(a account.Account, from time.Time, events []loggedEvent) {
	p.t.Helper()
	null := func(s string) any {
		if s == "" {
			return nil
		}
		return s
	}
	for i, e := range events {
		p.exec(`INSERT INTO security_events (user_id, seq, prev_mac, mac, kind, method, factor, detail, actor,
			agent_browser, agent_system, at) VALUES (?, ?, zeroblob(32), zeroblob(32), ?, ?, ?, ?, ?, ?, ?, ?)`,
			a.ID, i+2, e.kind, null(e.method), null(e.factor), null(e.detail), e.actor, null(e.browser),
			null(e.system), from.Add(time.Duration(i)*time.Minute).UnixMilli())
	}
}

// TestLogPageReadsEveryKind: the security page reads each entry by its
// kind, with what that kind names: a sign-in's method, a factor, the
// provider's name each event of it holds, a role and a reset's kind. A
// chain that does not hold is recorded by the day's check, never as the
// page reads it, and the page lists every entry all the same, with no
// text of its own about it.
func TestLogPageReadsEveryKind(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	clock := newTestClock(at)
	p := newPisati(t, options{clock: clock.now})
	vic := p.account("vic", account.RoleUser)
	const by, cli = "account", "operator-cli"
	byYou, byOperator := "Firefox on macOS | by you", "by the site's operator, with the command line"
	you := func(kind, method, factor, detail, line string) loggedEvent {
		return loggedEvent{kind, method, factor, detail, by, "firefox", "macos", line + " | " + byYou}
	}
	operator := func(kind, detail, line string) loggedEvent {
		return loggedEvent{kind: kind, detail: detail, actor: cli, line: line + " | " + byOperator}
	}
	events := []loggedEvent{
		you("signed-in", "passkey", "", "", "Signed in with a passkey"),
		you("signed-in", "password+totp", "", "", "Signed in with a password and a code"),
		you("signed-in", "password", "", "", "Signed in with a password"),
		you("signed-in", "password+recovery", "", "", "Signed in with a password and a recovery code"),
		you("signed-in", "provider", "", "Example ID", "Signed in with Example ID"),
		you("signed-in", "provider+mfa", "", "Example ID", "Signed in with Example ID"),
		you("signed-in", "provider+totp", "", "Other ID", "Signed in with Other ID and a code"),
		you("method-added", "", "passkey", "", "Passkey added"),
		you("method-added", "", "password", "", "Password added"),
		you("method-added", "", "totp", "", "Authenticator app added"),
		you("method-removed", "", "passkey", "", "Passkey removed"),
		you("method-removed", "", "password", "", "Password removed"),
		you("method-removed", "", "totp", "", "Authenticator app removed"),
		you("password-changed", "", "", "", "Password changed"),
		you("recovery-codes-made", "", "", "", "New recovery codes made"),
		you("recovery-code-used", "", "", "", "Recovery code used"),
		you("recovery-completed", "", "", "", "New second step set up after a recovery"),
		you("provider-linked", "", "", "Example ID", "Example ID linked"),
		you("provider-unlinked", "", "", "Example ID", "Example ID unlinked"),
		you("session-revoked", "", "", "", "A session was signed out"),
		you("other-sessions-revoked", "", "", "", "Signed out everywhere else"),
		you("signed-out-everywhere", "", "", "", "Signed out everywhere"),
		you("exported", "", "", "", "Data exported"),
		{"exported", "", "", "", by, "other", "other", "Data exported | Unknown browser on an unknown system | by you"},
		operator("role-changed", "owner", "Role changed to owner"),
		operator("role-changed", "admin", "Role changed to admin"),
		operator("role-changed", "trusted", "Role changed to trusted"),
		operator("role-changed", "user", "Role changed to user"),
		operator("disabled", "", "Account turned off"),
		operator("enabled", "", "Account turned on"),
		operator("reset", "password", "Password reset"),
		operator("reset", "methods", "Every sign-in method removed"),
		operator("became-owner", "", "Became the site's owner"),
		operator("gave-ownership", "", "Gave the site's ownership away"),
		operator("approved", "", "Application approved"),
		you("share-made", "", "", "", "Share link made for a draft"),
		you("share-withdrawn", "", "", "", "Share link withdrawn"),
		you("address-added", "", "", "", "Email address added"),
		you("address-changed", "", "", "", "Email address changed"),
		you("address-removed", "", "", "", "Email address removed"),
		you("address-reported", "", "", "", "Email change reported as not yours, and undone"),
		you("password-reset", "", "", "", "Password reset with an emailed link"),
		operator("new-blogs-allowed", "", "New blogs allowed again"),
		you("token-made", "", "", "laptop script", `Made the token "laptop script"`),
		you("token-revoked", "", "", "laptop script", `Revoked the token "laptop script"`),
		you("tokens-ended", "", "", "", "Every token was ended, because the account was recovered or reset"),
		operator("tokens-ended", "", "Every token was ended, because the account was recovered or reset"),
		{"token-refused", "", "", "laptop script", by, "", "", `The token "laptop script" was used after it ended`},
		{"app-approved", "", "", "Pen", by, "", "", `Approved the app "Pen"`},
		you("app-signed-in", "", "", "Pen", `Let the app "Pen" know that you own a blog`),
		{"token-code-reused", "", "", "Pen", by, "", "", `The token of the app "Pen" was ended, because its sign-in code was used twice`},
		{kind: "provider-replaced", detail: "Example ID", actor: cli, line: "Link to the site's old sign-in provider removed, because the site now uses Example ID"},
		operator("log-acknowledged", "", "This log was changed outside Pisati. Entries before this one are not proven"),
	}
	from := at.Add(time.Minute)
	p.storeEvents(vic, from, events)
	clock.set(at.Add(time.Hour))
	_, doc := p.page("/account", http.StatusOK, p.signIn(vic, auth.MethodPasskey, firefoxOnMac))
	var want []string
	for i, event := range slices.Backward(events) {
		line, rest, named := strings.Cut(event.line, " | ")
		line += " | " + msg.DateTime(msg.English, from.Add(time.Duration(i)*time.Minute))
		if named {
			line += " | " + rest
		}
		want = append(want, line)
	}
	want = append(want, "Account created | 27 November 2026, 09:00 UTC | "+byOperator)
	got := logLines(t, doc)
	if !slices.Equal(got, want) {
		t.Errorf("the log:\n%q\nwant:\n%q", got, want)
	}
	kinds := map[string]bool{"account-created": true}
	for _, e := range events {
		kinds[e.kind] = true
	}
	for k := app.EventAccountCreated; k.String() != ""; k++ {
		if !kinds[k.String()] {
			t.Errorf("the test reads no entry of the kind %s", k)
		}
	}
	// The page warns the operator of nothing: the day's check does.
	if records := p.chainRecords(); len(records) != 0 {
		t.Errorf("the broken chain was recorded %v as the page read it, want nothing", records)
	}
	// The one it says it of is the log-acknowledged above.
	if strings.Count(strings.ToLower(text(doc)), "changed outside") != 1 {
		t.Error("the page tells the visitor of the broken chain, which it has no text for")
	}
}

// TestLogPageMarksUnprovenEntries: once the operator acknowledged a changed
// log, the page says of each entry from before that it is not proven.
func TestLogPageMarksUnprovenEntries(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	clock := newTestClock(at)
	p := newPisati(t, options{clock: clock.now})
	vic := p.account("vic", account.RoleUser)
	p.storeEvents(vic, at.Add(time.Minute), []loggedEvent{{kind: "exported", actor: "operator-cli"}})
	clock.set(at.Add(time.Hour))
	if did, err := p.accounts.AcknowledgeLog(t.Context(), app.ActorOperatorCLI, vic.Username); err != nil || !did {
		t.Fatalf("AcknowledgeLog = %v, %v", did, err)
	}
	_, doc := p.page("/account", http.StatusOK, p.signIn(vic, auth.MethodPasskey, firefoxOnMac))
	lines := logLines(t, doc)
	if len(lines) != 3 {
		t.Fatalf("the log has the lines %q, want 3", lines)
	}
	for i, line := range lines {
		if got := strings.HasSuffix(line, " | Not proven"); got != (i > 0) {
			t.Errorf("line %d is %q; only those before the acknowledgement are not proven", i, line)
		}
	}
}

// TestLogPageShowsTheNewest200: of 201 entries, the page lists the newest
// 200, the newest first.
func TestLogPageShowsTheNewest200(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	clock := newTestClock(at)
	p := newPisati(t, options{clock: clock.now})
	wes := p.account("wes", account.RoleUser)
	events := make([]loggedEvent, 200)
	for i := range events {
		events[i] = loggedEvent{kind: "exported", actor: "account", browser: "chrome", system: "linux"}
	}
	p.storeEvents(wes, at.Add(time.Minute), events)
	clock.set(at.Add(300 * time.Minute))
	_, doc := p.page("/account", http.StatusOK, p.signIn(wes, auth.MethodPasskey, firefoxOnMac))
	got := logLines(t, doc)
	if len(got) != 200 {
		t.Fatalf("the page lists %d entries of 201, want the newest 200", len(got))
	}
	if !strings.HasPrefix(got[0], "Data exported | 27 November 2026, 12:20 UTC") ||
		!strings.HasPrefix(got[199], "Data exported | 27 November 2026, 09:01 UTC") {
		t.Errorf("the page lists from %q to %q, want from the newest to the 200th", got[0], got[199])
	}
	for _, line := range got {
		if strings.HasPrefix(line, "Account created") {
			t.Error("the page lists the 201st entry, the account's making")
		}
	}
}

// noticeDismiss returns the action of the form that dismisses the one
// notice the page doc shows.
func noticeDismiss(t *testing.T, doc *html.Node) string {
	t.Helper()
	var forms []*html.Node
	for _, f := range all(doc, "form") {
		if action, _ := attr(f, "action"); strings.HasPrefix(action, "/account/notices/") {
			forms = append(forms, f)
		}
	}
	form := one(t, forms, "the dismiss forms")
	if m, _ := attr(form, "method"); m != "post" {
		t.Errorf("the dismiss form's method is %q, want post", m)
	}
	button := one(t, all(form, "button"), "the dismiss form's buttons")
	if text(button) != "Dismiss" {
		t.Errorf("the dismiss button says %q", text(button))
	}
	action, _ := attr(form, "action")
	id := strings.TrimSuffix(strings.TrimPrefix(action, "/account/notices/"), "/dismiss")
	if d, _ := attr(button, "aria-describedby"); d != "notice-"+id {
		t.Errorf("the dismiss button is described by %q, want the notice, notice-%s", d, id)
	}
	if len(byAttr(doc, "p", "id", "notice-"+id)) != 1 {
		t.Errorf("no notice-%s for the button to be described by", id)
	}
	return action
}

// methodChanged is the notice of alice's change at manageAt.
const methodChanged = "Your sign-in methods changed on 27 November 2026, 09:00 UTC. If this wasn't you, sign out " +
	"everywhere else, then contact the site's admin."

// changed has b change its account's password to newPhrase, from the
// account's page, which raises a notice.
func changed(t *testing.T, b *browser) {
	t.Helper()
	w := b.postFrom("/account", "/account/password", current(phrase, "password", newPhrase, "password-again", newPhrase))
	wantRedirect(t, w, "/account?changed", "the change of the password")
}

// TestNoticeInEverySession: a change in session A shows its notice in A,
// in B, and in C, which signed in 13 days after; a session that signs in
// 14 days after shows none.
func TestNoticeInEverySession(t *testing.T) {
	t.Parallel()

	p, clock, a, _, _, sessionA := managed(t)
	sessionB := p.newBrowser(t, p.signIn(a, auth.MethodPasswordTOTP, firefoxOnMac))
	changed(t, sessionA)
	for name, b := range map[string]*browser{"A": sessionA, "B": sessionB} {
		if got := noticesOn(t, b.page("/account", http.StatusOK)); !slices.Equal(got, []string{methodChanged}) {
			t.Errorf("session %s shows %q, want the notice", name, got)
		}
	}
	clock.set(manageAt.Add(13 * 24 * time.Hour))
	sessionC := p.newBrowser(t, p.signIn(a, auth.MethodPasswordTOTP, firefoxOnMac))
	if got := noticesOn(t, sessionC.page("/account", http.StatusOK)); !slices.Equal(got, []string{methodChanged}) {
		t.Errorf("a session 13 days on shows %q, want the notice", got)
	}
	clock.set(manageAt.Add(14 * 24 * time.Hour))
	sessionD := p.newBrowser(t, p.signIn(a, auth.MethodPasswordTOTP, firefoxOnMac))
	if got := noticesOn(t, sessionD.page("/account", http.StatusOK)); len(got) != 0 {
		t.Errorf("a session 14 days on shows %q, want none", got)
	}
}

// TestDismissIsPerSession: a notice session A dismisses goes from A's
// pages, back on the page A dismissed it from, and stays in B's.
func TestDismissIsPerSession(t *testing.T) {
	t.Parallel()

	p, _, a, _, _, sessionA := managed(t)
	sessionB := p.newBrowser(t, p.signIn(a, auth.MethodPasswordTOTP, firefoxOnMac))
	changed(t, sessionA)
	action := noticeDismiss(t, sessionA.page("/account", http.StatusOK))
	wantRedirect(t, sessionA.postFrom("/account", action, url.Values{}), "/account", "the dismissal")
	if got := noticesOn(t, sessionA.page("/account", http.StatusOK)); len(got) != 0 {
		t.Errorf("session A shows %q after its dismissal, want none", got)
	}
	if got := noticesOn(t, sessionB.page("/account", http.StatusOK)); !slices.Equal(got, []string{methodChanged}) {
		t.Errorf("session B shows %q, want the notice A dismissed", got)
	}
	// A dismissal from the confirm page comes back there.
	wantRedirect(t, sessionB.postFrom("/account/confirm", action, url.Values{}), "/account/confirm", "B's dismissal")
}

// TestDismissSurvivesRotation: a notice A dismissed stays dismissed after
// a step-up gives A a new ID.
func TestDismissSurvivesRotation(t *testing.T) {
	t.Parallel()

	p, clock, _, key, _, sessionA := managed(t)
	changed(t, sessionA)
	action := noticeDismiss(t, sessionA.page("/account", http.StatusOK))
	wantRedirect(t, sessionA.postFrom("/account", action, url.Values{}), "/account", "the dismissal")
	before := sessionA.cookies[sessionCookie].Value
	clock.set(manageAt.Add(11 * time.Minute))
	wantRedirect(t, sessionA.post("/account/confirm", confirmForm(newPhrase, p.code(key), "/account")), "/account",
		"the step-up")
	if sessionA.cookies[sessionCookie].Value == before {
		t.Fatal("the step-up gave the session no new ID")
	}
	if got := noticesOn(t, sessionA.page("/account", http.StatusOK)); len(got) != 0 {
		t.Errorf("after the step-up, session A shows %q, want none", got)
	}
}

// TestDismissNeedsPost: a GET of a dismissal's path is the site's 404
// page, and a cross-origin POST is refused with 403; neither dismisses
// the notice. A path that names no notice of the account is 404.
func TestDismissNeedsPost(t *testing.T) {
	t.Parallel()

	p, _, _, _, _, sessionA := managed(t)
	changed(t, sessionA)
	action := noticeDismiss(t, sessionA.page("/account", http.StatusOK))
	doc := sessionA.page(action, http.StatusNotFound)
	if got := text(one(t, all(doc, "h1"), "headings")); got != msg.NotFoundTitle(msg.English) {
		t.Errorf("GET %s is the page %q, want the site's 404 page", action, got)
	}
	w := p.do(request{method: http.MethodPost, target: action, cookies: sessionA.sent(), header: map[string]string{
		"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example",
	}})
	if w.Code != http.StatusForbidden {
		t.Errorf("a cross-site POST of the dismissal = %d, want 403", w.Code)
	}
	if got := noticesOn(t, sessionA.page("/account", http.StatusOK)); !slices.Equal(got, []string{methodChanged}) {
		t.Errorf("after the GET and the cross-site POST, session A shows %q, want the notice", got)
	}
	for _, path := range []string{"/account/notices/aaaaaaaaaaaaaaaaaaaaaaaaaa/dismiss", "/account/notices/x/dismiss"} {
		if w := sessionA.postFrom("/account", path, url.Values{}); w.Code != http.StatusNotFound {
			t.Errorf("POST %s = %d, want 404", path, w.Code)
		}
	}
	if w := p.post(action, url.Values{}); w.Code != http.StatusSeeOther || w.Header().Get("Location") == "" ||
		!strings.HasPrefix(w.Header().Get("Location"), "/login") {
		t.Errorf("a POST with no session = %d to %q, want 303 to sign in", w.Code, w.Header().Get("Location"))
	}
}

// TestNoticesOnEveryAccountPage: the account's pages show the notices at
// their top, each with its Dismiss form, the confirm page and a recovered
// session's set-up page among them; a page that is not the account's
// shows none.
func TestNoticesOnEveryAccountPage(t *testing.T) {
	t.Parallel()

	p, _, a, _, _, sessionA := managed(t)
	changed(t, sessionA)
	for _, path := range []string{"/account", "/account/confirm?next=%2Faccount"} {
		doc := sessionA.page(path, http.StatusOK)
		if got := noticesOn(t, doc); !slices.Equal(got, []string{methodChanged}) {
			t.Errorf("%s shows %q, want the notice", path, got)
		}
		noticeDismiss(t, doc)
	}
	recovered := p.newBrowser(t, p.signIn(a, auth.MethodPasswordRecovery, firefoxOnMac))
	if got := noticesOn(t, recovered.page("/enrol", http.StatusOK)); !slices.Equal(got, []string{methodChanged}) {
		t.Errorf("/enrol shows %q, want the notice", got)
	}
	if got := noticesOn(t, sessionA.page("/", http.StatusOK)); len(got) != 0 {
		t.Errorf("the home page shows %q, want none", got)
	}
}

// safariOnIOSUA is the User-Agent of Safari on an iPhone.
const safariOnIOSUA = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) " +
	"Version/18.1 Mobile/15E148 Safari/604.1"

// agentBrowser is a browser with its own User-Agent, which every request
// it sends carries, and the cookies the site's answers set.
type agentBrowser struct {
	*browser
	ua string
}

// postForm posts form to target, as b does.
func (b agentBrowser) postForm(target string, form url.Values) *httptest.ResponseRecorder {
	b.t.Helper()
	return b.keep(b.p.do(request{
		method: http.MethodPost, target: target, body: form.Encode(), cookies: b.sent(),
		header: map[string]string{"User-Agent": b.ua, "Referer": origin + "/account"},
	}))
}

// signIn signs b in to vic with the password phrase and then code, which
// the second step answers with a redirect to /account.
func (b agentBrowser) signIn(code string) {
	b.t.Helper()
	wantRedirect(b.t, b.postForm("/login", fields("vic", phrase, "")), "/login/code", "the password")
	wantRedirect(b.t, b.postForm("/login/code", url.Values{"code": {code}}), "/account", "the code")
}

// TestNoticeKinds: each kind of notice shows its approved text, made as
// it is made in use: a new browser's sign-in, a password given without
// its code until the tries run out, a sign-in with a recovery code, and a
// change of how the account signs in, the newest first. A sign-in from a
// browser the account knows shows none, nor does its first.
func TestNoticeKinds(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	clock := newTestClock(at)
	p := newPisati(t, options{clock: clock.now})
	vic, key := p.withCode("vic")
	p.exec(`UPDATE users SET enrolled_at = 1 WHERE id = ?`, vic.ID)
	recovery := p.recoveryCodes(vic)[0].Reveal()
	firefox := agentBrowser{p.newBrowser(t, nil), firefoxMacUA}

	firefox.signIn(p.code(key))
	if got := noticesOn(t, firefox.page("/account", http.StatusOK)); len(got) != 0 {
		t.Errorf("the account's first sign-in shows %q, want none", got)
	}
	clock.set(at.Add(time.Minute))
	firefox.signIn(p.code(key))
	if got := noticesOn(t, firefox.page("/account", http.StatusOK)); len(got) != 0 {
		t.Errorf("a sign-in from a browser the account knows shows %q, want none", got)
	}

	clock.set(at.Add(2 * time.Minute))
	agentBrowser{p.newBrowser(t, nil), chromeWindows}.signIn(p.code(key))

	clock.set(at.Add(3 * time.Minute))
	safari := agentBrowser{p.newBrowser(t, nil), safariOnIOSUA}
	wantRedirect(t, safari.postForm("/login", fields("vic", phrase, "")), "/login/code", "Safari's password")
	for range app.SecondStepTries {
		safari.postForm("/login/code", url.Values{"code": {p.otherCode()}})
	}

	clock.set(at.Add(4 * time.Minute))
	recovered := agentBrowser{p.newBrowser(t, nil), firefoxMacUA}
	recovered.cookies["__Host-device"] = firefox.cookies["__Host-device"]
	recovered.signIn(recovery)

	clock.set(at.Add(5 * time.Minute))
	wantRedirect(t, firefox.postForm("/account/password",
		current(phrase, "password", newPhrase, "password-again", newPhrase)), "/account?changed", "the change")

	want := []string{
		"Your sign-in methods changed on 27 November 2026, 09:05 UTC. If this wasn't you, sign out everywhere else, " +
			"then contact the site's admin.",
		"Someone signed in to your account with a recovery code on 27 November 2026, 09:04 UTC. If this wasn't you, " +
			"sign out everywhere else, then contact the site's admin.",
		"Someone gave your password on 27 November 2026, 09:03 UTC, using Safari on iOS, but not the code. If this " +
			"wasn't you, change your password.",
		"New sign-in on 27 November 2026, 09:02 UTC, using Chrome on Windows. If this wasn't you, sign out everywhere " +
			"and change your password.",
	}
	if got := noticesOn(t, firefox.page("/account", http.StatusOK)); !slices.Equal(got, want) {
		t.Errorf("the notices:\n%q\nwant, one of each kind, the newest first:\n%q", got, want)
	}
}

// TestLogPageLeavesOutAnEntryItCannotRead: an entry whose kind someone
// changed to one its other columns do not fit is left out of the page,
// which lists the rest, with no text of its own about it, and records
// nothing: the day's check does.
func TestLogPageLeavesOutAnEntryItCannotRead(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	clock := newTestClock(at)
	p := newPisati(t, options{clock: clock.now})
	uma := p.account("uma", account.RoleUser)
	c := p.signIn(uma, auth.MethodPasskey, firefoxOnMac)
	clock.set(at.Add(time.Minute))
	wantRedirect(t, p.do(request{
		method: http.MethodPost, target: "/account/sessions/revoke-others",
		cookies: []*http.Cookie{c},
	}), "/account", "signing out everywhere else")
	p.exec(`UPDATE security_events SET kind = 'role-changed' WHERE user_id = ? AND seq = 2`, uma.ID)

	_, doc := p.page("/account", http.StatusOK, c)
	want := []string{"Account created | 27 November 2026, 09:00 UTC | by the site's operator, with the command line"}
	if got := logLines(t, doc); !slices.Equal(got, want) {
		t.Errorf("the log:\n%q\nwant the one entry Pisati can read:\n%q", got, want)
	}
	if got := p.chainRecords(); len(got) != 0 {
		t.Errorf("the broken chain was recorded %v as the page read it, want nothing", got)
	}
}

// TestProviderEventKeepsItsName: an event of the provider names it as it
// was called when the event was written, so that the page still names it
// after the operator removes the provider, or renames it.
func TestProviderEventKeepsItsName(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{oidc: true})
	p.openSignup()
	p.fake.set(map[string]any{"sub": "rae-at-provider", "preferred_username": "rae", "amr": []string{"mfa"}})
	to, flow := p.startProvider("/oidc/start", url.Values{})
	sid, ok := setCookie(t, p.callback(to, flow), p.sessions.CookieName())
	if !ok {
		t.Fatal("the sign-in set no session")
	}
	rae, found, err := p.accounts.Find(t.Context(), mustUsername(t, "rae"))
	if err != nil || !found {
		t.Fatalf("Find(rae) = %t, %v", found, err)
	}
	p.password(rae, linkerPhrase)
	p.totp(rae)
	if w := p.post("/account/oidc/unlink", linkForm(), sid); w.Code != http.StatusSeeOther {
		t.Fatalf("the unlink = %d, want 303", w.Code)
	}
	for name, o := range map[string]options{
		"with no provider": {store: p.store, keys: p.keys},
		"with one renamed": {store: p.store, keys: p.keys, oidc: true, provider: "Other ID"},
	} {
		later := newPisati(t, o)
		_, doc := later.page("/account", http.StatusOK, later.signIn(rae, auth.MethodPasskey, firefoxOnMac))
		lines := strings.Join(logLines(t, doc), "\n")
		for _, want := range []string{"Signed in with Example ID |", "Example ID linked |", "Example ID unlinked |"} {
			if !strings.Contains(lines, want) {
				t.Errorf("%s, the log does not say %q:\n%s", name, want, lines)
			}
		}
		if strings.Contains(lines, "Other ID") {
			t.Errorf("%s, the log names the provider as it is called now:\n%s", name, lines)
		}
	}
}
