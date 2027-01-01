// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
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

// manageAt is when the management tests' sessions sign in.
var manageAt = time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)

// confirmNext is where a step-up's redirect sends a browser from the
// account's page.
const confirmNext = "/account/confirm?next=%2Faccount"

// managed returns a site on a test clock at manageAt, with alice, who has
// phrase, an app and a set of recovery codes, and a browser signed in as
// her with both, stepped up now.
func managed(t *testing.T) (*pisati, *testClock, account.Account, auth.TOTPKey, []auth.RecoveryCode, *browser) {
	t.Helper()
	clock := newTestClock(manageAt)
	p := newPisati(t, options{clock: clock.now})
	a, key := p.withCode("alice")
	p.exec(`UPDATE users SET enrolled_at = 1 WHERE id = ?`, a.ID)
	codes := p.recoveryCodes(a)
	return p, clock, a, key, codes, p.newBrowser(t, p.signIn(a, auth.MethodPasswordTOTP, firefoxOnMac))
}

// postFrom posts form to target, as the page from, a path of the site,
// sends it: with from as its Referer.
func (b *browser) postFrom(from, target string, form url.Values) *httptest.ResponseRecorder {
	b.t.Helper()
	return b.keep(b.p.do(request{
		method: http.MethodPost, target: target, body: form.Encode(), cookies: b.sent(),
		header: map[string]string{"Referer": origin + from},
	}))
}

// current returns a form of the account's page with typed as its current
// password, and each pair of more, a field's name and its value.
func current(typed string, more ...string) url.Values {
	form := url.Values{}
	form.Set(string(app.FieldCurrentPassword), typed)
	for i := 0; i+1 < len(more); i += 2 {
		form.Set(more[i], more[i+1])
	}
	return form
}

// confirmForm returns the confirm page's form: the password typed, the
// code typed, and next when it is not empty.
func confirmForm(typed, code, next string) url.Values {
	form := url.Values{}
	form.Set("password", typed)
	form.Set("code", code)
	if next != "" {
		form.Set("next", next)
	}
	return form
}

// hashOf returns the password hash the account id holds.
func (p *pisati) hashOf(id auth.UserID) string {
	p.t.Helper()
	var h string
	if err := p.store.DB().QueryRowContext(p.t.Context(), `SELECT coalesce(password_hash, '') FROM users WHERE id = ?`,
		id).Scan(&h); err != nil {
		p.t.Fatal(err)
	}
	return h
}

// noticeKinds returns the kinds of the notices of the account id, oldest
// first.
func (p *pisati) noticeKinds(id auth.UserID) []string {
	p.t.Helper()
	rows, err := p.store.DB().QueryContext(p.t.Context(), `SELECT kind FROM notices WHERE user_id = ? ORDER BY id`, id)
	if err != nil {
		p.t.Fatal(err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			p.t.Error(err)
		}
	}()
	var out []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			p.t.Fatal(err)
		}
		out = append(out, k)
	}
	if err := rows.Err(); err != nil {
		p.t.Fatal(err)
	}
	return out
}

// session returns the session b's session cookie names, failing the test
// unless it names a live one.
func (b *browser) session() app.Session {
	b.t.Helper()
	c, ok := b.cookies[sessionCookie]
	if !ok {
		b.t.Fatal("the browser holds no session cookie")
	}
	sess, live, err := b.p.sessions.Load(b.t.Context(), mustToken(b.t, c.Value))
	if err != nil || !live {
		b.t.Fatalf("the browser's session loads %t, %v; want it live", live, err)
	}
	return sess
}

// TestStaleSessionNeedsStepUp: ten minutes after its sign-in, a session's
// change of its password is sent to confirm it is its user first, with
// the account's page to come back to; the password is unchanged.
func TestStaleSessionNeedsStepUp(t *testing.T) {
	t.Parallel()

	p, clock, a, _, _, b := managed(t)
	before := p.hashOf(a.ID)
	clock.set(manageAt.Add(10 * time.Minute))
	w := b.postFrom("/account", "/account/password", current(phrase, "password", newPhrase, "password-again", newPhrase))
	wantRedirect(t, w, confirmNext, "a stale session's password change")
	if p.hashOf(a.ID) != before {
		t.Error("a stale session changed the password")
	}
	for _, target := range []string{
		"/account/password/remove", "/account/totp", "/account/totp/remove", "/account/recovery-codes",
		"/account/sessions/revoke-others",
	} {
		wantRedirect(t, b.postFrom("/account", target, current(phrase)), confirmNext, "a stale session's POST "+target)
	}
	if p.hashOf(a.ID) != before || nameFailures(t, p) != 0 {
		t.Error("a stale session's forms changed something, or checked its password")
	}
}

// TestStepUpPasswordTOTP: the confirm page asks for the password and the
// app's code; with both right, the session gets a new ID, stepped up now,
// and the browser goes to the page next names, which it may change now.
func TestStepUpPasswordTOTP(t *testing.T) {
	t.Parallel()

	p, clock, a, key, _, b := managed(t)
	clock.set(manageAt.Add(time.Hour - time.Minute))
	b.get("/account")
	old := b.cookies[sessionCookie].Value
	doc := wantPage(t, b.get(confirmNext), "Confirm it's you", "For your safety, sign in again before you do this.",
		"the confirm page")
	form := one(t, byAttr(doc, "form", "action", "/account/confirm"), "the confirm form")
	if m, _ := attr(form, "method"); m != "post" {
		t.Errorf("the confirm form's method %q, want post", m)
	}
	if v, _ := attr(one(t, byAttr(form, "input", "name", "next"), "the next field"), "value"); v != "/account" {
		t.Errorf("the form carries next %q, want /account", v)
	}
	pw := one(t, byAttr(form, "input", "name", "password"), "the password field")
	if ac, _ := attr(pw, "autocomplete"); ac != "current-password" {
		t.Errorf("the password field's autocomplete %q, want current-password", ac)
	}
	code := one(t, byAttr(form, "input", "name", "code"), "the code field")
	if im, _ := attr(code, "inputmode"); im != "numeric" {
		t.Errorf("the code field's inputmode %q, want numeric", im)
	}
	for _, id := range []string{"confirm-password", "confirm-code"} {
		if l := byAttr(form, "label", "for", id); len(l) != 1 {
			t.Errorf("%d labels for %s, want 1", len(l), id)
		}
	}

	w := b.post("/account/confirm", confirmForm(phrase, p.code(key), "/account"))
	wantRedirect(t, w, "/account", "the step-up")
	c, ok := setCookie(t, w, sessionCookie)
	if !ok || c.Value == old || c.MaxAge <= 0 {
		t.Fatalf("the step-up set no new session cookie: %q", w.Header().Values("Set-Cookie"))
	}
	if p.loads(old) {
		t.Error("the session's old ID still names it")
	}
	if _, ok := setCookie(t, w, "__Host-device"); !ok {
		t.Error("the step-up set no device cookie")
	}
	sess := b.session()
	if !sess.Fresh(clock.now()) || sess.Method() != auth.MethodPasswordTOTP {
		t.Errorf("the session after the step-up: fresh %t, %s; want fresh, password+totp", sess.Fresh(clock.now()),
			sess.Method())
	}
	if n := p.count(`SELECT count(*) FROM sessions WHERE user_id = ? AND step_up_at = ?`, a.ID,
		clock.now().UnixMilli()); n != 1 {
		t.Errorf("%d sessions stepped up now, want 1", n)
	}
	w = b.postFrom("/account", "/account/password", current(phrase, "password", newPhrase, "password-again", newPhrase))
	wantRedirect(t, w, "/account?changed", "the change once stepped up")
}

// TestStepUpRefusesRecoveryCode: a recovery code in the code's field is
// a wrong code at a step-up: the page says the password or code is
// wrong, the code is kept, and a failure is counted.
func TestStepUpRefusesRecoveryCode(t *testing.T) {
	t.Parallel()

	p, clock, a, _, codes, b := managed(t)
	clock.set(manageAt.Add(10 * time.Minute))
	old := b.cookies[sessionCookie].Value
	w := b.post("/account/confirm", confirmForm(phrase, codes[0].Reveal(), "/account"))
	doc := wantPage(t, w, "Confirm it's you", "", "a recovery code at a step-up")
	if got := alert(doc); got != "That password or code is wrong." {
		t.Errorf("the alert %q, want That password or code is wrong.", got)
	}
	wantNoSessionSet(t, w, "a recovery code at a step-up")
	if !p.loads(old) || b.session().Fresh(clock.now()) {
		t.Error("a recovery code stepped the session up")
	}
	if n := p.count(`SELECT count(*) FROM recovery_codes WHERE user_id = ?`, a.ID); n != auth.RecoveryCodesPerSet {
		t.Errorf("%d recovery codes left, want all", n)
	}
	if got := nameFailures(t, p); got != 1 {
		t.Errorf("%d failures, want 1", got)
	}
}

// TestStepUpWrongAnswersAlike: a wrong password and a wrong code get the
// same page, byte for byte but the nonce.
func TestStepUpWrongAnswersAlike(t *testing.T) {
	t.Parallel()

	p, clock, _, key, _, b := managed(t)
	clock.set(manageAt.Add(10 * time.Minute))
	page := func(w *httptest.ResponseRecorder) string {
		t.Helper()
		if w.Code != http.StatusOK {
			t.Fatalf("a wrong step-up = %d, want 200", w.Code)
		}
		return strings.ReplaceAll(w.Body.String(), nonceOf(t, w), "NONCE")
	}
	wrongPassword := page(b.post("/account/confirm", confirmForm(phrase+"!", p.code(key), "/account")))
	wrongCode := page(b.post("/account/confirm", confirmForm(phrase, p.otherCode(), "/account")))
	if wrongPassword != wrongCode {
		t.Errorf("a wrong code's page differs from a wrong password's:\n%s\nwant:\n%s", wrongCode, wrongPassword)
	}
}

// TestStepUpThrottled: a step-up is held back as a sign-in is: past the
// free failures, the right password and code get 429, saying how long to
// wait, and the session stays stale.
func TestStepUpThrottled(t *testing.T) {
	t.Parallel()

	p, clock, _, key, _, b := managed(t)
	clock.set(manageAt.Add(10 * time.Minute))
	for range 6 {
		if w := b.post("/account/confirm", confirmForm(phrase+"!", "", "/account")); w.Code != http.StatusOK {
			t.Fatalf("a free wrong step-up = %d, want 200", w.Code)
		}
	}
	w := b.post("/account/confirm", confirmForm(phrase, p.code(key), "/account"))
	wantHeldBack(t, w, "Confirm it's you", "2", "Too many tries. Try again in 2 seconds.")
	if b.session().Fresh(clock.now()) {
		t.Error("a step-up held back stepped the session up")
	}
}

// TestStepUpLapsedPost: the new codes' page loaded while the session is
// fresh, and its form sent once it is not, sends the browser to confirm
// it is its user, with that page to come back to; once confirmed, the
// page shows the same codes again, and nothing was saved.
func TestStepUpLapsedPost(t *testing.T) {
	t.Parallel()

	p, clock, a, key, old, b := managed(t)
	clock.set(manageAt.Add(time.Minute))
	wantRedirect(t, b.postFrom("/account", "/account/recovery-codes", current(phrase)), "/account/recovery-codes",
		"new codes")
	shown := shownCodes(t, b.page("/account/recovery-codes", http.StatusOK))
	clock.set(manageAt.Add(11 * time.Minute))
	w := b.postFrom("/account/recovery-codes", "/account/recovery-codes/save", url.Values{"saved": {"yes"}})
	wantRedirect(t, w, "/account/confirm?next=%2Faccount%2Frecovery-codes", "the save once the session is stale")
	w = b.post("/account/confirm", confirmForm(phrase, p.code(key), "/account/recovery-codes"))
	wantRedirect(t, w, "/account/recovery-codes", "the step-up")
	if again := shownCodes(t, b.page("/account/recovery-codes", http.StatusOK)); !slices.Equal(again, shown) {
		t.Errorf("after the step-up the page shows %q, want the same codes %q", again, shown)
	}
	for _, c := range old {
		d := c.Digest()
		if p.count(`SELECT count(*) FROM recovery_codes WHERE user_id = ? AND code_hash = ?`, a.ID, d[:]) != 1 {
			t.Fatal("an old code was replaced")
		}
	}
	if got := p.eventKinds(a.ID); slices.Contains(got, "recovery-codes-made") {
		t.Errorf("events %q: the lapsed save made the codes", got)
	}
}

// TestRecoveredSessionReplacesFactor: a sign-in with a password and a
// recovery code may only set up a new second step: every page sends it to
// /enrol, which offers a new app and no password; once the app is set up
// and its codes saved, the account has ten new codes, the log tells of
// the recovery completed, beside the recovery's notice and the change's,
// and the session is recovered, full but not fresh: signing the others
// out asks it to confirm it is its user first.
func TestRecoveredSessionReplacesFactor(t *testing.T) {
	t.Parallel()

	p, _, a, _, codes, _ := managed(t)
	flow := p.toCode("alice", "")
	w := p.submitCode(codes[0].Reveal(), "", flow)
	in := p.wantSignedIn(w, a, "/account")
	b := p.newBrowser(t, in)
	wantRedirect(t, b.get("/account"), "/enrol", "the recovered session at its account's page")
	enrol := b.page("/enrol", http.StatusOK)
	if h := heading(t, enrol); h != "Set up a new second step" {
		t.Errorf("the recovered session's page is headed %q", h)
	}
	if fields := byAttr(enrol, "input", "name", "password"); len(fields) != 0 {
		t.Error("the recovered session is offered a password")
	}
	one(t, byAttr(enrol, "a", "href", "/enrol/totp"), "the app's link")
	_, newCodes := enrolTOTPWith(t, b, phrase)
	wantRedirect(t, b.post("/enrol/recovery-codes", url.Values{"saved": {"yes"}}), "/account?changed", "the codes saved")
	if len(newCodes) != auth.RecoveryCodesPerSet {
		t.Errorf("%d new codes, want %d", len(newCodes), auth.RecoveryCodesPerSet)
	}
	if n := p.count(`SELECT count(*) FROM recovery_codes WHERE user_id = ?`, a.ID); n != auth.RecoveryCodesPerSet {
		t.Errorf("%d codes stored, want a new set", n)
	}
	if got := p.eventKinds(a.ID); !slices.Contains(got, "recovery-completed") {
		t.Errorf("events %q, want recovery-completed among them", got)
	}
	if got := p.noticeKinds(a.ID); !slices.Equal(got, []string{"recovery", "method-changed"}) {
		t.Errorf("notices %q, want recovery, then method-changed", got)
	}
	sess := b.session()
	if sess.Method() != auth.MethodRecovered || sess.Scope() != account.ScopeFull || sess.Fresh(p.clock()) {
		t.Errorf("the session after the recovery: %s, scope %d, fresh %t; want recovered, full, not fresh",
			sess.Method(), sess.Scope(), sess.Fresh(p.clock()))
	}
	wantRedirect(t, b.postFrom("/account", "/account/sessions/revoke-others", url.Values{}), confirmNext,
		"the recovered session signing the others out")
}

// TestRecoveredCannotSignOthersOut: before it has set up a new second
// step, a recovered session is sent to do that, and signs no one out.
func TestRecoveredCannotSignOthersOut(t *testing.T) {
	t.Parallel()

	p, _, a, _, _, owner := managed(t)
	b := p.newBrowser(t, p.signIn(a, auth.MethodPasswordRecovery, firefoxOnMac))
	wantRedirect(t, b.postFrom("/account", "/account/sessions/revoke-others", url.Values{}), "/enrol",
		"a recovered session signing the others out")
	if !p.loads(owner.cookies[sessionCookie].Value) {
		t.Error("the recovered session signed the owner's session out")
	}
	wantRedirect(t, b.get("/account/confirm"), "/enrol", "the recovered session at the confirm page")
}

// TestRevokeSession: the account's page lists each other session with a
// form that signs it out; sent, that session ends, the others live on,
// and the log tells of it.
func TestRevokeSession(t *testing.T) {
	t.Parallel()

	p, _, a, _, _, b := managed(t)
	other := p.signIn(a, auth.MethodPasswordTOTP, auth.Agent{Browser: auth.BrowserChrome, System: auth.SystemWindows})
	third := p.signIn(a, auth.MethodPasswordTOTP, auth.Agent{Browser: auth.BrowserSafari, System: auth.SystemIOS})
	doc := b.page("/account", http.StatusOK)
	otherID := loadedID(t, p, other)
	form := one(t, byAttr(doc, "form", "action", "/account/sessions/"+otherID+"/revoke"), "the other session's form")
	button := one(t, all(form, "button"), "its button")
	if text(button) != "Sign out" {
		t.Errorf("the button %q, want Sign out", text(button))
	}
	if d, _ := attr(button, "aria-describedby"); d != "session-"+otherID {
		t.Errorf("the button is described by %q, want session-%s", d, otherID)
	}
	if got := text(one(t, byAttr(doc, "p", "id", "session-"+otherID), "the other session's line")); got != "Chrome on Windows" {
		t.Errorf("the other session's line reads %q", got)
	}
	thisID := b.session().PublicID().String()
	if f := byAttr(doc, "form", "action", "/account/sessions/"+thisID+"/revoke"); len(f) != 0 {
		t.Error("this session has a form that signs it out as another")
	}
	wantRedirect(t, b.postFrom("/account", "/account/sessions/"+otherID+"/revoke", url.Values{}), "/account",
		"the revoke")
	if p.loads(other.Value) {
		t.Error("the session signed out still loads")
	}
	if !p.loads(third.Value) || !p.loads(b.cookies[sessionCookie].Value) {
		t.Error("another session ended")
	}
	if got := p.eventKinds(a.ID); !slices.Equal(got, []string{"session-revoked"}) {
		t.Errorf("events %q, want session-revoked", got)
	}
	for _, id := range []string{otherID, thisID, "not-an-id"} {
		if w := b.postFrom("/account", "/account/sessions/"+id+"/revoke", url.Values{}); w.Code != http.StatusNotFound {
			t.Errorf("revoking %s = %d, want 404", id, w.Code)
		}
	}
}

// loadedID returns the public ID of the session c names.
func loadedID(t *testing.T, p *pisati, c *http.Cookie) string {
	t.Helper()
	sess, live, err := p.sessions.Load(t.Context(), mustToken(t, c.Value))
	if err != nil || !live {
		t.Fatalf("the session loads %t, %v", live, err)
	}
	return sess.PublicID().String()
}

// TestRevokeOthers: signing out everywhere else ends every other session
// of the account, and forgets the other browsers' device rows, but this
// browser's; the log tells of it once, with no notice; another account is
// untouched.
func TestRevokeOthers(t *testing.T) {
	t.Parallel()

	p, _, a, _, _, here := managed(t)
	bob := p.account("bob", account.RoleUser)
	bobs := p.signIn(bob, auth.MethodPasskey, firefoxOnMac)
	other := p.signIn(a, auth.MethodPasswordTOTP, auth.Agent{Browser: auth.BrowserChrome, System: auth.SystemWindows})
	device := func() *http.Cookie {
		t.Helper()
		c, err := p.throttle.Succeed(t.Context(), a.ID, app.DeviceCookie{})
		if err != nil {
			t.Fatalf("Succeed: %v", err)
		}
		return requestCookie(c.Name, c.Value)
	}
	mine := device()
	here.cookies[mine.Name] = mine
	device()
	if n := p.count(`SELECT count(*) FROM device_cookies WHERE user_id = ?`, a.ID); n != 2 {
		t.Fatalf("%d device rows, want 2", n)
	}
	doc := here.page("/account", http.StatusOK)
	button := one(t, all(one(t, byAttr(doc, "form", "action", "/account/sessions/revoke-others"), "the form"), "button"),
		"its button")
	if text(button) != "Sign out everywhere else" {
		t.Errorf("the button %q, want Sign out everywhere else", text(button))
	}
	wantRedirect(t, here.postFrom("/account", "/account/sessions/revoke-others", url.Values{}), "/account",
		"signing out everywhere else")
	if p.loads(other.Value) {
		t.Error("the other browser's session still loads")
	}
	if !p.loads(here.cookies[sessionCookie].Value) || !p.loads(bobs.Value) {
		t.Error("this session, or bob's, ended")
	}
	if n := p.count(`SELECT count(*) FROM device_cookies WHERE user_id = ?`, a.ID); n != 1 {
		t.Errorf("%d device rows, want this browser's alone", n)
	}
	if got := p.eventKinds(a.ID); !slices.Equal(got, []string{"other-sessions-revoked"}) {
		t.Errorf("events %q, want other-sessions-revoked alone", got)
	}
	if got := p.noticeKinds(a.ID); len(got) != 0 {
		t.Errorf("notices %q, want none", got)
	}
}

// TestPasswordChangeEndsPendingSecondSteps: a sign-in whose password
// passed in another browser before the password changed is sent to start
// again at its code, even with the right one.
func TestPasswordChangeEndsPendingSecondSteps(t *testing.T) {
	t.Parallel()

	p, _, _, key, _, b := managed(t)
	flow := p.toCode("alice", "")
	wantRedirect(t, b.postFrom("/account", "/account/password", current(phrase, "password", newPhrase, "password-again",
		newPhrase)), "/account?changed", "the change")
	w := p.submitCode(p.code(key), "", flow)
	wantPage(t, w, "Start again", "", "the code after the change")
	wantNoSessionSet(t, w, "the code after the change")
}

// TestChangePassword: the account's page changes the password with the
// current one and the new one typed twice, under the strength line;
// each refusal says why, a wrong current password counted; once changed,
// the log tells of it, one notice is raised, the session has a new ID,
// and the page offers to sign out everywhere else.
func TestChangePassword(t *testing.T) {
	t.Parallel()

	p, _, a, _, _, b := managed(t)
	doc := b.page("/account", http.StatusOK)
	form := one(t, byAttr(doc, "form", "action", "/account/password"), "the change form")
	for _, name := range []string{"current-password", "password", "password-again"} {
		one(t, byAttr(form, "input", "name", name), "the field "+name)
	}
	one(t, byAttr(form, "p", "data-password-strength", "new-password"), "the strength line")
	if text(one(t, all(form, "button"), "its button")) != "Change password" {
		t.Error("the change form's button is not Change password")
	}
	before := p.hashOf(a.ID)
	for _, tc := range []struct{ name, current, first, second, says string }{
		{"the second typing differs", phrase, newPhrase, newPhrase + "!", "The two passwords are different."},
		{
			"the username in it", phrase, "a passphrase that names alice", "a passphrase that names alice",
			"Don't use your username or the site's name in your password.",
		},
		{"too short", phrase, "short", "short", "Use at least 15 characters."},
		{"a wrong current password", phrase + "!", newPhrase, newPhrase, "That password or code is wrong."},
	} {
		w := b.postFrom("/account", "/account/password", current(tc.current, "password", tc.first, "password-again",
			tc.second))
		doc := wantPage(t, w, "Sign-in and security", "", tc.name)
		if got := alert(doc); got != tc.says {
			t.Errorf("%s: the alert %q, want %q", tc.name, got, tc.says)
		}
	}
	if p.hashOf(a.ID) != before {
		t.Fatal("a refused change changed the password")
	}
	if got := nameFailures(t, p); got != 1 {
		t.Errorf("%d failures, want the wrong current password's", got)
	}
	old := b.cookies[sessionCookie].Value
	w := b.postFrom("/account", "/account/password", current(phrase, "password", newPhrase, "password-again", newPhrase))
	wantRedirect(t, w, "/account?changed", "the change")
	if b.cookies[sessionCookie].Value == old || p.loads(old) {
		t.Error("the change kept the session's ID")
	}
	if p.hashOf(a.ID) == before {
		t.Error("the password is unchanged")
	}
	if got := p.eventKinds(a.ID); !slices.Equal(got, []string{"password-changed"}) {
		t.Errorf("events %q, want password-changed", got)
	}
	if got := p.noticeKinds(a.ID); !slices.Equal(got, []string{"method-changed"}) {
		t.Errorf("notices %q, want one method-changed", got)
	}
	doc = b.page("/account?changed", http.StatusOK)
	if !strings.Contains(text(doc), "Your sign-in methods changed. Sign out everywhere else too?") {
		t.Error("the page does not offer to sign out everywhere else")
	}
	if n := len(byAttr(doc, "form", "action", "/account/sessions/revoke-others")); n != 2 {
		t.Errorf("%d forms sign out everywhere else, want the offer's and the list's", n)
	}
	if strings.Contains(text(b.page("/account", http.StatusOK)), "Sign out everywhere else too?") {
		t.Error("the page offers to sign out everywhere else with no change")
	}
}

// TestRemovePasswordNeedsPasskey: a password with only an app beside it
// is the account's only way to sign in, which the page says it cannot
// remove; beside a passkey, it goes.
func TestRemovePasswordNeedsPasskey(t *testing.T) {
	t.Parallel()

	p, _, a, _, _, b := managed(t)
	doc := wantPage(t, b.postFrom("/account", "/account/password/remove", current(phrase)), "Sign-in and security", "",
		"removing the only way to sign in")
	if got := alert(doc); got != "This is your only way to sign in, so it can't be removed." {
		t.Errorf("the alert %q", got)
	}
	if p.hashOf(a.ID) == "" {
		t.Fatal("the password went")
	}
	p.passkey(a)
	wantRedirect(t, b.postFrom("/account", "/account/password/remove", current(phrase)), "/account?changed",
		"removing the password beside a passkey")
	if p.hashOf(a.ID) != "" {
		t.Error("the password is still there")
	}
	doc = b.page("/account", http.StatusOK)
	if !strings.Contains(text(doc), "You don't have a password.") {
		t.Error("the page does not say the account has no password")
	}
	if f := byAttr(doc, "form", "action", "/account/recovery-codes"); len(f) != 0 {
		t.Error("an account with no password is offered recovery codes")
	}
}

// TestRemoveTOTPRefusedUnderRequired: removing the app beside a password
// would leave the password alone, which every account's rules refuse: the
// page says so, and the app stays.
func TestRemoveTOTPRefusedUnderRequired(t *testing.T) {
	t.Parallel()

	p, _, a, _, _, b := managed(t)
	doc := wantPage(t, b.postFrom("/account", "/account/totp/remove", current(phrase)), "Sign-in and security", "",
		"removing a password's app")
	if got := alert(doc); got != "You can't remove this. Without it, your account wouldn't meet this site's sign-in rules." {
		t.Errorf("the alert %q", got)
	}
	if n := p.count(`SELECT count(*) FROM users WHERE id = ? AND totp_secret IS NOT NULL`, a.ID); n != 1 {
		t.Error("the app went")
	}
}

// TestNewCodesStableUntilSaved: the page's new codes show the same until
// they are saved, with the old ones working until then; once saved, only
// the new ones are the account's, and the page offers to sign out
// everywhere else.
func TestNewCodesStableUntilSaved(t *testing.T) {
	t.Parallel()

	p, _, a, _, old, b := managed(t)
	wantRedirect(t, b.postFrom("/account", "/account/recovery-codes", current(phrase)), "/account/recovery-codes",
		"new codes")
	page := b.page("/account/recovery-codes", http.StatusOK)
	if h := heading(t, page); h != "Save your recovery codes" {
		t.Errorf("the codes page is headed %q", h)
	}
	one(t, byAttr(page, "form", "action", "/account/recovery-codes/save"), "the save form")
	first := shownCodes(t, page)
	if again := shownCodes(t, b.page("/account/recovery-codes", http.StatusOK)); !slices.Equal(again, first) {
		t.Errorf("shown again %q, want %q", again, first)
	}
	usable := func(code string) bool {
		t.Helper()
		c, err := auth.ParseRecoveryCode(code)
		if err != nil {
			t.Fatal(err)
		}
		d := c.Digest()
		return p.count(`SELECT count(*) FROM recovery_codes WHERE user_id = ? AND code_hash = ?`, a.ID, d[:]) == 1
	}
	if !usable(old[0].Reveal()) || usable(first[0]) {
		t.Fatal("before the save, the old codes do not work, or the new do")
	}
	doc := wantPage(t, b.post("/account/recovery-codes/save", url.Values{}), "Save your recovery codes", "",
		"the box unticked")
	if got := alert(doc); got != "Tick the box to say you've saved the codes." {
		t.Errorf("the alert %q", got)
	}
	if !slices.Equal(shownCodes(t, doc), first) {
		t.Error("the unticked save shows other codes")
	}
	w := b.post("/account/recovery-codes/save", url.Values{"saved": {"yes"}})
	wantRedirect(t, w, "/account?changed", "the save")
	wantFlowCleared(t, w, "the save")
	for _, c := range first {
		if !usable(c) {
			t.Fatal("a new code does not work")
		}
	}
	if usable(old[0].Reveal()) {
		t.Error("an old code still works")
	}
	wantRedirect(t, b.get("/account/recovery-codes"), "/account", "the codes page once saved")
}

// TestSecurityPageShowsMethods: the page tells whether the account has a
// password and an app, how many recovery codes are left, and, with 3 or
// fewer, asks for a new set.
func TestSecurityPageShowsMethods(t *testing.T) {
	t.Parallel()

	p, _, a, _, codes, b := managed(t)
	doc := b.page("/account", http.StatusOK)
	for _, h := range []string{"Password", "Authenticator app", "Recovery codes", "Where you're signed in"} {
		found := false
		for _, n := range all(doc, "h2") {
			found = found || text(n) == h
		}
		if !found {
			t.Errorf("no heading %q", h)
		}
	}
	totp := one(t, byAttr(doc, "section", "aria-labelledby", "totp-heading"), "the app's section")
	if got := text(one(t, all(totp, "p"), "the app's line")); got != "On" {
		t.Errorf("the app's line reads %q, want On", got)
	}
	page := text(doc)
	for _, says := range []string{"10 codes left", "Making new codes cancels your old ones."} {
		if !strings.Contains(page, says) {
			t.Errorf("the page does not say %q", says)
		}
	}
	for action, button := range map[string]string{
		"/account/password/remove": "Remove password", "/account/totp": "Set up", "/account/totp/remove": "Remove",
		"/account/recovery-codes": "Make new codes",
	} {
		form := one(t, byAttr(doc, "form", "action", action), "the form of "+action)
		if got := text(one(t, all(form, "button"), "its button")); got != button {
			t.Errorf("%s's button %q, want %q", action, got, button)
		}
		one(t, byAttr(form, "input", "name", "current-password"), "the current password of "+action)
	}
	ids := map[string]bool{}
	for _, in := range all(doc, "input") {
		if id, ok := attr(in, "id"); ok {
			if ids[id] {
				t.Errorf("the id %q is on the page twice", id)
			}
			ids[id] = true
			if len(byAttr(doc, "label", "for", id)) != 1 {
				t.Errorf("the field %q has no label of its own", id)
			}
		}
	}
	low := "You're running low on recovery codes. Make a new set."
	if strings.Contains(page, low) {
		t.Error("with 10 codes, the page says they run low")
	}
	spend := func(n int) {
		t.Helper()
		for _, c := range codes[:n] {
			d := c.Digest()
			p.exec(`DELETE FROM recovery_codes WHERE user_id = ? AND code_hash = ?`, a.ID, d[:])
		}
		codes = codes[n:]
	}
	spend(6)
	if strings.Contains(text(b.page("/account", http.StatusOK)), low) {
		t.Error("with 4 codes, the page says they run low")
	}
	spend(1)
	if page := text(b.page("/account", http.StatusOK)); !strings.Contains(page, low) || !strings.Contains(page, "3 codes left") {
		t.Error("with 3 codes, the page does not say they run low")
	}
	spend(2)
	if page := text(b.page("/account", http.StatusOK)); !strings.Contains(page, "1 code left") {
		t.Error("with 1 code, the page does not say 1 code left")
	}
	wantNoInlineCode(t, doc, b.get("/account").Body.String())
}

// TestSetUpTOTPFromSecurityPage: the page's Set up, after the current
// password, begins a new app's set-up, which the app's page takes up
// without asking for the password again; once its codes are saved, the
// page offers to sign out everywhere else.
func TestSetUpTOTPFromSecurityPage(t *testing.T) {
	t.Parallel()

	p, _, a, _, _, b := managed(t)
	doc := wantPage(t, b.postFrom("/account", "/account/totp", current(phrase+"!")), "Sign-in and security", "",
		"a set-up with a wrong current password")
	if got := alert(doc); got != "That password or code is wrong." {
		t.Errorf("the alert %q", got)
	}
	w := b.postFrom("/account", "/account/totp", current(phrase))
	wantRedirect(t, w, "/enrol/totp", "the set-up begun")
	totp := b.page("/enrol/totp", http.StatusOK)
	if f := byAttr(totp, "input", "name", "current-password"); len(f) != 0 {
		t.Error("the app's page asks for the password again")
	}
	key := shownKey(t, totp)
	p.atOneInstant(func(now time.Time) {
		wantRedirect(t, b.post("/enrol/totp", appForm(codeAt(t, key, now.Add(-30*time.Second)), "")),
			"/enrol/recovery-codes", "the app's code")
	})
	shownCodes(t, b.page("/enrol/recovery-codes", http.StatusOK))
	wantRedirect(t, b.post("/enrol/recovery-codes", url.Values{"saved": {"yes"}}), "/account?changed", "the codes saved")
	if got := p.eventKinds(a.ID); !slices.Equal(got, []string{"method-added totp", "recovery-codes-made"}) {
		t.Errorf("events %q", got)
	}
}

// TestConfirmPageNeedsAFullSession: the confirm page sends a session that
// may only enrol to /enrol, and one with none to sign in.
func TestConfirmPageNeedsAFullSession(t *testing.T) {
	t.Parallel()

	p, _, a, _, _, _ := managed(t)
	enrolling := p.newBrowser(t, p.signIn(a, auth.MethodPassword, firefoxOnMac))
	wantRedirect(t, enrolling.get("/account/confirm"), "/enrol", "an enrolling session's GET")
	wantRedirect(t, enrolling.post("/account/confirm", confirmForm(phrase, "123456", "")), "/enrol",
		"an enrolling session's POST")
	none := p.newBrowser(t, nil)
	wantRedirect(t, none.get("/account/confirm"), "/login?next=%2Faccount%2Fconfirm", "no session")
}

// TestManageFormsMalformed: each form of the account's page answers a
// body that is no form with 400, and changes nothing.
func TestManageFormsMalformed(t *testing.T) {
	t.Parallel()

	p, _, a, _, _, b := managed(t)
	before := p.hashOf(a.ID)
	for _, target := range []string{
		"/account/confirm", "/account/password", "/account/password/remove", "/account/totp", "/account/totp/remove",
		"/account/recovery-codes", "/account/recovery-codes/save", "/account/sessions/revoke-others",
	} {
		if w := b.send(http.MethodPost, target, "current-password=%zz"); w.Code != http.StatusBadRequest {
			t.Errorf("POST %s of a malformed form = %d, want 400", target, w.Code)
		}
	}
	if p.hashOf(a.ID) != before || p.count(`SELECT count(*) FROM sessions WHERE user_id = ?`, a.ID) != 1 {
		t.Error("a malformed form changed something")
	}
}

// TestRemoveTOTPWithItsCode: an account with no password, a passkey and
// an app, confirms the app's removal with the app's own code, which the
// page asks for in place of a password: a wrong code says so, and changes
// nothing; the right one removes the app.
func TestRemoveTOTPWithItsCode(t *testing.T) {
	t.Parallel()

	clock := newTestClock(manageAt)
	p := newPisati(t, options{clock: clock.now})
	bob := p.account("bob", account.RoleUser)
	p.exec(`UPDATE users SET enrolled_at = 1 WHERE id = ?`, bob.ID)
	p.passkey(bob)
	key := p.totp(bob)
	b := p.newBrowser(t, p.signIn(bob, auth.MethodPasskey, firefoxOnMac))
	doc := b.page("/account", http.StatusOK)
	var form *html.Node
	for _, f := range byAttr(doc, "form", "action", "/account/totp/remove") {
		if _, ceremony := attr(f, "data-passkey"); !ceremony {
			form = f
		}
	}
	if form == nil {
		t.Fatal("the page has no plain form that removes the app")
	}
	field := one(t, byAttr(form, "input", "name", "current-code"), "the app's code field")
	if im, _ := attr(field, "inputmode"); im != "numeric" {
		t.Errorf("the code field's inputmode %q, want numeric", im)
	}
	if f := byAttr(doc, "input", "name", "current-password"); len(f) != 0 {
		t.Error("an account with no password is asked for one")
	}
	codeForm := func(code string) url.Values {
		v := url.Values{}
		v.Set(string(app.FieldCurrentCode), code)
		return v
	}
	doc = wantPage(t, b.postFrom("/account", "/account/totp/remove", codeForm(p.otherCode())), "Sign-in and security", "",
		"a wrong code")
	if got := alert(doc); got != "That password or code is wrong." {
		t.Errorf("the alert %q", got)
	}
	if nameFailures(t, p) != 1 {
		t.Errorf("%d failures, want 1", nameFailures(t, p))
	}
	wantRedirect(t, b.postFrom("/account", "/account/totp/remove", codeForm(p.code(key))), "/account?changed",
		"the app's removal")
	if n := p.count(`SELECT count(*) FROM users WHERE id = ? AND totp_secret IS NULL`, bob.ID); n != 1 {
		t.Error("the app is still there")
	}
}

// TestManageHeldBack: past the free failures, the right current password
// is held back as a sign-in is: the page again, with 429 and how long to
// wait, and nothing changed.
func TestManageHeldBack(t *testing.T) {
	t.Parallel()

	p, _, a, _, _, b := managed(t)
	before := p.hashOf(a.ID)
	for range 6 {
		w := b.postFrom("/account", "/account/password", current(phrase+"!", "password", newPhrase, "password-again",
			newPhrase))
		if w.Code != http.StatusOK {
			t.Fatalf("a free wrong current password = %d, want 200", w.Code)
		}
	}
	w := b.postFrom("/account", "/account/password", current(phrase, "password", newPhrase, "password-again", newPhrase))
	wantHeldBack(t, w, "Sign-in and security", "2", "Too many tries. Try again in 2 seconds.")
	if p.hashOf(a.ID) != before {
		t.Error("a held-back change changed the password")
	}
}

// TestStepUpAfterRecoverySaysFromWhen: a step-up with an app set up in a
// recovery less than a day ago gets the confirm page again, saying, in
// the catalogue's words, from when the app confirms it is the account's
// user, and the session is not stepped up.
func TestStepUpAfterRecoverySaysFromWhen(t *testing.T) {
	t.Parallel()
	p, clock, a, key, _, b := managed(t)
	p.exec(`UPDATE users SET totp_recovered_at = ? WHERE id = ?`, manageAt.UnixMilli(), a.ID)
	clock.set(manageAt.Add(auth.StepUpWindow + time.Minute))
	w := b.post(confirmPage, confirmForm(phrase, p.code(key), "/account"))
	if w.Code != http.StatusOK {
		t.Fatalf("the step-up = %d, want the confirm page again", w.Code)
	}
	en := msg.English
	want := msg.StepUpAfterRecovery(en, manageAt.Add(app.RecoveredFactorWait))
	if !strings.Contains(text(parse(t, w)), want) {
		t.Errorf("the confirm page does not say %q", want)
	}
	if !strings.HasPrefix(want, "This was set up during a recovery, so it can confirm it's you only from 28 November 2026") {
		t.Errorf("the text is %q, not the approved one", want)
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == "__Host-sid" {
			t.Error("the refused step-up gave the session a new cookie")
		}
	}
}
