// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"encoding/base32"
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
)

// newPhrase is the password the enrolment tests set.
const newPhrase = "a long and new passphrase"

// browser is one browser at the site: the session, flow and device
// cookies it holds, as the site's answers set them.
type browser struct {
	t       *testing.T
	p       *pisati
	cookies map[string]*http.Cookie
}

// newBrowser returns a browser holding the session cookie session, if
// any.
func (p *pisati) newBrowser(t *testing.T, session *http.Cookie) *browser {
	b := &browser{t: t, p: p, cookies: map[string]*http.Cookie{}}
	if session != nil {
		b.cookies[session.Name] = session
	}
	return b
}

// sent returns the cookies the browser sends.
func (b *browser) sent() []*http.Cookie {
	var out []*http.Cookie
	for _, c := range b.cookies {
		out = append(out, c)
	}
	return out
}

// keep keeps the cookies w sets, as a browser does: each set replaces
// the one of its name, and one that expires is gone.
func (b *browser) keep(w *httptest.ResponseRecorder) *httptest.ResponseRecorder {
	b.t.Helper()
	for _, v := range w.Header().Values("Set-Cookie") {
		c, err := http.ParseSetCookie(v)
		if err != nil {
			b.t.Fatalf("Set-Cookie %q: %v", v, err)
		}
		if c.MaxAge < 0 || c.Value == "" {
			delete(b.cookies, c.Name)
			continue
		}
		b.cookies[c.Name] = requestCookie(c.Name, c.Value)
	}
	return w
}

// get sends a GET for target.
func (b *browser) get(target string) *httptest.ResponseRecorder {
	b.t.Helper()
	return b.keep(b.p.do(request{target: target, cookies: b.sent()}))
}

// page sends a GET for target, failing the test unless it is answered
// with status and a page, which it returns parsed.
func (b *browser) page(target string, status int) *html.Node {
	b.t.Helper()
	w := b.get(target)
	if w.Code != status {
		b.t.Fatalf("GET %s = %d, want %d; body:\n%s", target, w.Code, status, w.Body.String())
	}
	return parse(b.t, w)
}

// post posts form to target.
func (b *browser) post(target string, form url.Values) *httptest.ResponseRecorder {
	b.t.Helper()
	return b.keep(b.p.post(target, form, b.sent()...))
}

// send sends body, as it is, to target with method.
func (b *browser) send(method, target, body string) *httptest.ResponseRecorder {
	b.t.Helper()
	return b.keep(b.p.do(request{method: method, target: target, body: body, cookies: b.sent()}))
}

// alert returns the text of the page's alert, "" for none.
func alert(n *html.Node) string {
	for _, p := range byAttr(n, "p", "role", "alert") {
		return text(p)
	}
	return ""
}

// passwordForm returns the new password's form, typed twice.
func passwordForm(first, second string) url.Values {
	return url.Values{"password": {first}, "password-again": {second}}
}

// shownKey returns the key the TOTP page shows as text.
func shownKey(t *testing.T, n *html.Node) auth.TOTPKey {
	t.Helper()
	dl := one(t, byAttr(n, "dl", "class", "totp-key"), "the key's list")
	raw, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(text(one(t, all(dl, "code"), "the key")))
	if err != nil {
		t.Fatalf("the key shown is not base32: %v", err)
	}
	k, err := auth.ParseTOTPKey(raw)
	if err != nil {
		t.Fatalf("the key shown is no TOTP key: %v", err)
	}
	return k
}

// shownCodes returns the recovery codes the codes page shows.
func shownCodes(t *testing.T, n *html.Node) []string {
	t.Helper()
	list := one(t, byAttr(n, "ul", "class", "recovery-codes"), "the list of codes")
	var out []string
	for _, c := range all(list, "code") {
		out = append(out, text(c))
	}
	return out
}

// codeAt returns key's code at when, as a person types it.
func codeAt(t *testing.T, key auth.TOTPKey, when time.Time) string {
	t.Helper()
	step := auth.StepOf(when)
	if step < 0 {
		t.Fatal("before 1970, which has no TOTP step")
		return ""
	}
	return auth.HOTP(key, uint64(step)).Reveal()
}

// eventKinds returns the kinds of the events of the account id but its
// account-created, oldest first, each with its factor or method.
func (p *pisati) eventKinds(id auth.UserID) []string {
	p.t.Helper()
	rows, err := p.store.DB().QueryContext(p.t.Context(), `SELECT kind, coalesce(factor, method, '') FROM security_events
		WHERE user_id = ? AND kind <> 'account-created' ORDER BY id`, id)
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
		var kind, detail string
		if err := rows.Scan(&kind, &detail); err != nil {
			p.t.Fatal(err)
		}
		out = append(out, strings.TrimSpace(kind+" "+detail))
	}
	if err := rows.Err(); err != nil {
		p.t.Fatal(err)
	}
	return out
}

// count returns what query counts.
func (p *pisati) count(query string, args ...any) int {
	p.t.Helper()
	var n int
	if err := p.store.DB().QueryRowContext(p.t.Context(), query, args...).Scan(&n); err != nil {
		p.t.Fatal(err)
	}
	return n
}

// enrolTOTP sets up an app for b's session, from its page, confirmed with
// the code of the step before now's, and returns the key and the codes
// page's codes, failing the test at any step.
func enrolTOTP(t *testing.T, b *browser) (auth.TOTPKey, []string) {
	t.Helper()
	return enrolTOTPWith(t, b, "")
}

// enrolTOTPWith is enrolTOTP, confirming current as the current password
// of an account set up before.
func enrolTOTPWith(t *testing.T, b *browser, current string) (auth.TOTPKey, []string) {
	t.Helper()
	key := shownKey(t, b.page("/enrol/totp", http.StatusOK))
	b.p.atOneInstant(func(now time.Time) {
		wantRedirect(t, b.post("/enrol/totp", appForm(codeAt(t, key, now.Add(-30*time.Second)), current)),
			"/enrol/recovery-codes", "the right code")
	})
	return key, shownCodes(t, b.page("/enrol/recovery-codes", http.StatusOK))
}

// appForm returns the app's form as a browser sends it: the code, and,
// when current is not "", the current password typed.
func appForm(code, current string) url.Values {
	form := url.Values{"code": {code}}
	if current != "" {
		form.Set(string(app.FieldCurrentPassword), current)
	}
	return form
}

// TestEnrolPasswordAndTOTP: an account the operator made, with nothing to
// sign in with and a session that may only set it up, sets a password,
// typed twice, then an authenticator app, from its QR code or its key,
// confirmed by its code, then saves its ten recovery codes: only then is
// it set up, its session given a new ID that proves both, with full
// scope, and its codes never shown again.
func TestEnrolPasswordAndTOTP(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	nina := p.account("nina", account.RoleUser)
	b := p.newBrowser(t, p.signIn(nina, auth.MethodEnrolment, firefoxOnMac))

	enrol := b.page("/enrol", http.StatusOK)
	if h := text(one(t, all(enrol, "h1"), "h1")); h != "Set up how you sign in" {
		t.Errorf("the enrolment page's heading is %q", h)
	}
	if h := text(one(t, all(enrol, "h2"), "h2")); h != "Use a password and an authenticator app" {
		t.Errorf("the password's heading is %q", h)
	}
	for _, id := range []string{"new-password", "new-password-again"} {
		f := one(t, byAttr(enrol, "input", "id", id), id)
		if v, _ := attr(f, "autocomplete"); v != "new-password" {
			t.Errorf("%s has autocomplete %q, want new-password", id, v)
		}
	}

	w := b.post("/enrol/password", passwordForm(newPhrase, newPhrase+"!"))
	if w.Code != http.StatusOK || alert(parse(t, w)) != "The two passwords are different." {
		t.Fatalf("passwords typed differently = %d, alert %q", w.Code, alert(parse(t, w)))
	}
	for _, id := range []string{"new-password", "new-password-again"} {
		if v, filled := attr(one(t, byAttr(parse(t, w), "input", "id", id), id), "value"); filled {
			t.Errorf("after a mismatch, %s holds %q, want it empty", id, v)
		}
	}
	wantRedirect(t, b.post("/enrol/password", passwordForm(newPhrase, newPhrase)), "/enrol/totp",
		"the password set")

	totp := b.page("/enrol/totp", http.StatusOK)
	svg := one(t, byAttr(totp, "svg", "class", "qr-code"), "the QR code")
	if role, _ := attr(svg, "role"); role != "img" {
		t.Errorf("the QR code has the role %q, want img", role)
	}
	if label, _ := attr(svg, "aria-label"); label != "QR code for your authenticator app" {
		t.Errorf("the QR code is named %q", label)
	}
	key := shownKey(t, totp)
	if len(key.Base32()) != 32 {
		t.Errorf("the key is shown as %d characters, want 32", len(key.Base32()))
	}
	if _, ok := b.cookies["__Host-flow"]; !ok {
		t.Fatal("the TOTP page set no flow cookie")
	}
	// The page shown again shows the same key.
	if again := shownKey(t, b.page("/enrol/totp", http.StatusOK)); again.Base32() != key.Base32() {
		t.Error("the TOTP page shown again shows another key")
	}
	wantRedirect(t, b.post("/enrol/totp", url.Values{"code": {codeAt(t, key, p.clock())}}), "/enrol/recovery-codes",
		"the right code")
	codes := shownCodes(t, b.page("/enrol/recovery-codes", http.StatusOK))
	if len(codes) != auth.RecoveryCodesPerSet {
		t.Fatalf("%d codes shown, want %d", len(codes), auth.RecoveryCodesPerSet)
	}

	old := b.cookies["__Host-sid"]
	w = b.post("/enrol/recovery-codes", url.Values{"saved": {"yes"}})
	wantRedirect(t, w, "/account", "the codes saved")
	if b.cookies["__Host-sid"] == nil || b.cookies["__Host-sid"].Value == old.Value {
		t.Fatal("the session kept its ID")
	}
	if _, ok := b.cookies["__Host-device"]; !ok {
		t.Error("the browser got no device cookie")
	}
	if _, ok := b.cookies["__Host-flow"]; ok {
		t.Error("the flow cookie was kept")
	}
	if p.loads(old.Value) {
		t.Error("the session's old ID still names it")
	}
	b.page("/account", http.StatusOK)
	wantRedirect(t, b.get("/enrol/recovery-codes"), "/account", "the codes page once they are saved")

	sess, ok, err := p.sessions.Load(t.Context(), mustToken(t, b.cookies["__Host-sid"].Value))
	if err != nil || !ok || sess.Method() != auth.MethodPasswordTOTP || sess.Scope() != account.ScopeFull {
		t.Errorf("the session is %s, scope %d (%t, %v); want password+totp, full", sess.Method(), sess.Scope(), ok, err)
	}
	a := sess.Account()
	if !a.Methods.Password || !a.Methods.TOTP {
		t.Errorf("the account holds %+v, want a password and TOTP", a.Methods)
	}
	if n := p.count(`SELECT count(*) FROM recovery_codes WHERE user_id = ?`, nina.ID); n != auth.RecoveryCodesPerSet {
		t.Errorf("%d recovery codes stored, want %d", n, auth.RecoveryCodesPerSet)
	}
	if got, want := p.eventKinds(nina.ID), []string{"method-added password", "method-added totp", "recovery-codes-made"}; !slices.Equal(got, want) {
		t.Errorf("events %q, want %q", got, want)
	}
	if n := p.count(`SELECT count(*) FROM notices WHERE user_id = ?`, nina.ID); n != 0 {
		t.Errorf("%d notices of a first enrolment, want none", n)
	}
}

// mustToken returns the token a cookie's value spells.
func mustToken(t *testing.T, value string) auth.Token {
	t.Helper()
	tok, ok := auth.ParseToken(value)
	if !ok {
		t.Fatal("the cookie's value is no token")
	}
	return tok
}

// TestTOTPNotActiveUntilSaved: until the box is ticked, the app is not
// the account's, and its password signs in asking for no code.
func TestTOTPNotActiveUntilSaved(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	nina := p.account("nina", account.RoleUser)
	b := p.newBrowser(t, p.signIn(nina, auth.MethodEnrolment, firefoxOnMac))
	wantRedirect(t, b.post("/enrol/password", passwordForm(newPhrase, newPhrase)), "/enrol/totp", "the password")
	enrolTOTP(t, b)
	if n := p.count(`SELECT count(*) FROM users WHERE id = ? AND totp_secret IS NOT NULL`, nina.ID); n != 0 {
		t.Error("users.totp_secret is set before the codes are saved")
	}
	other := p.newBrowser(t, nil)
	wantRedirect(t, other.post("/login", fields("nina", newPhrase, "")), "/account", "the password alone")
	wantRedirect(t, other.get("/account"), "/enrol", "the password's session at the account's page")
}

// TestRecoveryCodesStableUntilSaved: the codes page shows the same codes
// however often it is shown; a finish with the box left unticked says so
// and shows them again; once they are saved, they are never shown.
func TestRecoveryCodesStableUntilSaved(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	nina := p.account("nina", account.RoleUser)
	b := p.newBrowser(t, p.signIn(nina, auth.MethodEnrolment, firefoxOnMac))
	wantRedirect(t, b.post("/enrol/password", passwordForm(newPhrase, newPhrase)), "/enrol/totp", "the password")
	_, codes := enrolTOTP(t, b)
	if again := shownCodes(t, b.page("/enrol/recovery-codes", http.StatusOK)); !slices.Equal(again, codes) {
		t.Error("the codes page shown again shows other codes")
	}
	w := b.post("/enrol/recovery-codes", url.Values{})
	page := parse(t, w)
	if w.Code != http.StatusOK || alert(page) != "Tick the box to say you've saved the codes." {
		t.Fatalf("a finish with the box unticked = %d, alert %q", w.Code, alert(page))
	}
	if again := shownCodes(t, page); !slices.Equal(again, codes) {
		t.Error("the codes shown again after an unticked finish are others")
	}
	wantRedirect(t, b.post("/enrol/recovery-codes", url.Values{"saved": {"yes"}}), "/account", "the codes saved")
	if w := b.get("/enrol/recovery-codes"); w.Code == http.StatusOK || strings.Contains(w.Body.String(), codes[0]) {
		t.Errorf("the codes page once they are saved = %d, holding the codes %t", w.Code,
			strings.Contains(w.Body.String(), codes[0]))
	}
}

// TestEnrolPendingEndsWaiting: an applicant whose account waits for an
// admin sets it up, and is then told it is waiting, its session ended.
func TestEnrolPendingEndsWaiting(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	pat := p.account("pat", account.RoleUser)
	p.exec(`UPDATE users SET state = 'pending' WHERE id = ?`, pat.ID)
	b := p.newBrowser(t, p.signIn(pat, auth.MethodEnrolment, firefoxOnMac))
	wantRedirect(t, b.post("/enrol/password", passwordForm(newPhrase, newPhrase)), "/enrol/totp", "the password")
	enrolTOTP(t, b)
	w := b.post("/enrol/recovery-codes", url.Values{"saved": {"yes"}})
	page := parse(t, w)
	if w.Code != http.StatusOK || text(one(t, all(page, "h1"), "h1")) != "Your application is waiting" {
		t.Fatalf("the applicant's finish = %d, heading %q", w.Code, text(one(t, all(page, "h1"), "h1")))
	}
	if _, kept := b.cookies["__Host-sid"]; kept {
		t.Error("the applicant's session cookie was kept")
	}
	if forms := byAttr(page, "form", "action", "/logout"); len(forms) != 0 {
		t.Error("the waiting page offers to sign out a session that has ended")
	}
	if _, ok := b.cookies["__Host-device"]; !ok {
		t.Error("the applicant's browser got no device cookie")
	}
	if n := p.count(`SELECT count(*) FROM sessions WHERE user_id = ?`, pat.ID); n != 0 {
		t.Errorf("the applicant has %d sessions, want none", n)
	}
	if n := p.count(`SELECT count(*) FROM users WHERE id = ? AND enrolled_at IS NOT NULL`, pat.ID); n != 1 {
		t.Error("the applicant's account is not set up")
	}
}

// TestEnrolWrongCodeNotCounted: a wrong code at the TOTP page says so,
// with the same key, and counts no failure anywhere.
func TestEnrolWrongCodeNotCounted(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	nina := p.account("nina", account.RoleUser)
	b := p.newBrowser(t, p.signIn(nina, auth.MethodEnrolment, firefoxOnMac))
	wantRedirect(t, b.post("/enrol/password", passwordForm(newPhrase, newPhrase)), "/enrol/totp", "the password")
	key := shownKey(t, b.page("/enrol/totp", http.StatusOK))
	for range 10 {
		w := b.post("/enrol/totp", url.Values{"code": {codeAt(t, key, p.clock().Add(time.Hour))}})
		page := parse(t, w)
		if w.Code != http.StatusOK || alert(page) !=
			"That code is wrong. Check that your phone's clock is right, and try the newest code." {
			t.Fatalf("a wrong code = %d, alert %q", w.Code, alert(page))
		}
		if shown := shownKey(t, page); shown.Base32() != key.Base32() {
			t.Fatal("a wrong code showed another key")
		}
	}
	w := b.post("/enrol/totp", url.Values{"code": {"12345"}})
	if alert(parse(t, w)) != "Something you entered isn't in the right form." {
		t.Errorf("a code of 5 digits: alert %q", alert(parse(t, w)))
	}
	if n := p.count(`SELECT count(*) FROM name_failures`); n != 0 {
		t.Errorf("%d names' counters hold failures, want none", n)
	}
	wantRedirect(t, b.post("/enrol/totp", url.Values{"code": {codeAt(t, key, p.clock())}}), "/enrol/recovery-codes",
		"the right code after the wrong ones")
}

// TestPromotedAdminEnrols: an account set up with a password alone,
// before every account needed a second factor, made an admin by the
// operator, keeps its session, which may reach only the enrolment until it
// sets up an app, confirming its current password on the app's form, and
// is then full.
func TestPromotedAdminEnrols(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	sam := p.account("sam", account.RoleUser)
	p.password(sam, newPhrase)
	p.exec(`UPDATE users SET enrolled_at = 1 WHERE id = ?`, sam.ID)
	b := p.newBrowser(t, nil)
	wantRedirect(t, b.post("/login", fields("sam", newPhrase, "")), "/account", "the password")
	if err := p.accounts.SetRole(t.Context(), app.ByOperator{}, sam.Username, account.RoleAdmin); err != nil {
		t.Fatalf("SetRole: %v", err)
	}
	before := b.cookies["__Host-sid"].Value
	wantRedirect(t, b.get("/account"), "/enrol", "the promoted admin at the account's page")
	if b.cookies["__Host-sid"].Value == before {
		t.Error("the role change did not give the session a new ID")
	}
	enrol := b.page("/enrol", http.StatusOK)
	if links := byAttr(enrol, "a", "href", "/enrol/totp"); len(links) != 1 || text(links[0]) != "Set up an authenticator app" {
		t.Error("the enrolment page offers no app")
	}
	if forms := byAttr(enrol, "form", "action", "/enrol/password"); len(forms) != 0 {
		t.Error("the enrolment page offers an account with a password another one")
	}
	totp := b.page("/enrol/totp", http.StatusOK)
	current := one(t, byAttr(totp, "input", "id", "current-password"), "the current password")
	if v, _ := attr(current, "autocomplete"); v != "current-password" {
		t.Errorf("the current password has autocomplete %q", v)
	}
	if l := one(t, byAttr(totp, "label", "for", "current-password"), "its label"); text(l) != "Password" {
		t.Errorf("the current password's label is %q", text(l))
	}
	key := shownKey(t, totp)
	w := b.post("/enrol/totp", appForm(codeAt(t, key, p.clock()), "not "+newPhrase))
	if page := parse(t, w); w.Code != http.StatusOK || alert(page) != "That password or code is wrong." {
		t.Errorf("a wrong current password = %d, alert %q", w.Code, alert(page))
	}
	enrolTOTPWith(t, b, newPhrase)
	wantRedirect(t, b.post("/enrol/recovery-codes", url.Values{"saved": {"yes"}}), "/account", "the codes saved")
	b.page("/account", http.StatusOK)
	if n := p.count(`SELECT count(*) FROM notices WHERE user_id = ? AND kind = 'method-changed'`, sam.ID); n != 1 {
		t.Errorf("%d method-changed notices, want 1: the account was set up before", n)
	}
}

// TestEnrolHeldBackCurrentPassword: wrong current passwords on the app's
// form count as a sign-in's do, and once they pass the free ones, even the
// right one gets the app's page with 429, saying how long to wait.
func TestEnrolHeldBackCurrentPassword(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	sam := p.account("sam", account.RoleUser)
	p.password(sam, newPhrase)
	p.exec(`UPDATE users SET enrolled_at = 1 WHERE id = ?`, sam.ID)
	b := p.newBrowser(t, p.signIn(sam, auth.MethodPassword, firefoxOnMac))
	key := shownKey(t, b.page("/enrol/totp", http.StatusOK))
	for range 6 {
		w := b.post("/enrol/totp", appForm(codeAt(t, key, p.clock()), wrongPhrase))
		if page := parse(t, w); w.Code != http.StatusOK || alert(page) != "That password or code is wrong." {
			t.Fatalf("a free wrong current password = %d, alert %q", w.Code, alert(page))
		}
	}
	w := b.post("/enrol/totp", appForm(codeAt(t, key, p.clock()), newPhrase))
	wantHeldBack(t, w, "Set up an authenticator app", "2", "Too many tries. Try again in 2 seconds.")
	if n := p.count(`SELECT count(*) FROM users WHERE id = ? AND totp_secret IS NOT NULL`, sam.ID); n != 0 {
		t.Error("a held-back form set up the app")
	}
}

// TestSecondBrowserCannotReplaceTheApp: once one browser has set up the
// account's app, another whose session may only enrol, and that began its
// own set-up, is sent to start again, and its key is never the
// account's.
func TestSecondBrowserCannotReplaceTheApp(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	nina := p.account("nina", account.RoleUser)
	a := p.newBrowser(t, p.signIn(nina, auth.MethodEnrolment, firefoxOnMac))
	wantRedirect(t, a.post("/enrol/password", passwordForm(newPhrase, newPhrase)), "/enrol/totp", "the password")
	b := p.newBrowser(t, nil)
	wantRedirect(t, b.post("/login", fields("nina", newPhrase, "")), "/account", "the password alone")
	bKey := shownKey(t, b.page("/enrol/totp", http.StatusOK))

	enrolTOTP(t, a)
	wantRedirect(t, a.post("/enrol/recovery-codes", url.Values{"saved": {"yes"}}), "/account", "the codes saved")

	w := b.post("/enrol/totp", appForm(codeAt(t, bKey, p.clock()), newPhrase))
	if page := parse(t, w); w.Code != http.StatusOK || text(one(t, all(page, "h1"), "h1")) != "Start again" {
		t.Errorf("the second browser's code = %d, heading %q", w.Code, text(one(t, all(page, "h1"), "h1")))
	}
	if _, ok := b.cookies["__Host-flow"]; ok {
		t.Error("the second browser kept its flow cookie")
	}
	wantRedirect(t, b.get("/enrol/totp"), "/enrol", "the second browser at the app's page")
	wantRedirect(t, b.get("/enrol/recovery-codes"), "/enrol", "the second browser at the codes page")
	if n := p.count(`SELECT count(*) FROM users WHERE id = ? AND totp_secret IS NOT NULL`, nina.ID); n != 1 {
		t.Error("the account lost its app")
	}
}

// TestResetReenrolsWithoutPasswordAgain: an account set up before, every
// method of which was reset, sets a new password and then an app, whose
// form asks for no password: the session has just set it.
func TestResetReenrolsWithoutPasswordAgain(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	rae := p.account("rae", account.RoleUser)
	p.exec(`UPDATE users SET enrolled_at = 1 WHERE id = ?`, rae.ID)
	b := p.newBrowser(t, p.signIn(rae, auth.MethodEnrolment, firefoxOnMac))
	wantRedirect(t, b.post("/enrol/password", passwordForm(newPhrase, newPhrase)), "/enrol/totp", "the password")
	if fields := byAttr(b.page("/enrol/totp", http.StatusOK), "input", "id", "current-password"); len(fields) != 0 {
		t.Error("the app's form asks the session that set the password for it again")
	}
	enrolTOTP(t, b)
	wantRedirect(t, b.post("/enrol/recovery-codes", url.Values{"saved": {"yes"}}), "/account", "the codes saved")
}

// TestProveAfterReset: a reset that keeps the app leaves the account a
// session that sets a password alone, then proves its app's code; a
// wrong one says so.
func TestProveAfterReset(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	rae := p.account("rae", account.RoleUser)
	key := p.totp(rae)
	p.exec(`UPDATE users SET enrolled_at = 1 WHERE id = ?`, rae.ID)
	b := p.newBrowser(t, p.signIn(rae, auth.MethodEnrolment, firefoxOnMac))
	enrol := b.page("/enrol", http.StatusOK)
	if len(all(enrol, "h2")) != 0 || len(byAttr(enrol, "form", "action", "/enrol/password")) != 1 ||
		len(byAttr(enrol, "a", "href", "/enrol/totp")) != 0 {
		t.Error("the enrolment page after a reset does not offer the password form alone")
	}
	wantRedirect(t, b.post("/enrol/password", passwordForm(newPhrase, newPhrase)), "/enrol", "the password")
	prove := b.page("/enrol", http.StatusOK)
	if h := text(one(t, all(prove, "h1"), "h1")); h != "Confirm it's you" {
		t.Errorf("the page after the password is headed %q", h)
	}
	w := b.post("/enrol/prove", url.Values{"code": {codeAt(t, key, p.clock().Add(time.Hour))}})
	if w.Code != http.StatusOK || alert(parse(t, w)) != "That isn't right. Check it and try again." {
		t.Errorf("a wrong code = %d, alert %q", w.Code, alert(parse(t, w)))
	}
	wantRedirect(t, b.post("/enrol/prove", url.Values{"code": {codeAt(t, key, p.clock())}}), "/account", "the right code")
	b.page("/account", http.StatusOK)
}

// TestEnrolPasswordRefused: a new password the rules refuse gets the
// enrolment page again, saying why, and sets nothing.
func TestEnrolPasswordRefused(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	nina := p.account("nina", account.RoleUser)
	b := p.newBrowser(t, p.signIn(nina, auth.MethodEnrolment, firefoxOnMac))
	for _, tt := range []struct{ typed, says string }{
		{typed: "fourteen chars", says: "Use at least 15 characters."},
		{typed: strings.Repeat("a long passphrase ", 57), says: "That password is too long."},
		{typed: "nina's long passphrase", says: "Don't use your username or the site's name in your password."},
		{typed: "a long passphrase \xff", says: "Something you entered isn't in the right form."},
	} {
		w := b.post("/enrol/password", passwordForm(tt.typed, tt.typed))
		if page := parse(t, w); w.Code != http.StatusOK || alert(page) != tt.says {
			t.Errorf("the password %q = %d, alert %q; want %q", tt.typed, w.Code, alert(page), tt.says)
		}
	}
	if n := p.count(`SELECT count(*) FROM users WHERE id = ? AND password_hash IS NOT NULL`, nina.ID); n != 0 {
		t.Error("a refused password was set")
	}
}

// TestEnrolFormsMalformed: a form body no form parser reads is refused
// with 400, at each enrolment step, and changes nothing.
func TestEnrolFormsMalformed(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	nina := p.account("nina", account.RoleUser)
	b := p.newBrowser(t, p.signIn(nina, auth.MethodEnrolment, firefoxOnMac))
	events := func() int { return p.count(`SELECT count(*) FROM security_events WHERE user_id = ?`, nina.ID) }
	before := events()
	for _, target := range []string{"/enrol/password", "/enrol/totp", "/enrol/recovery-codes", "/enrol/prove"} {
		w := b.send(http.MethodPost, target, "code=%zz")
		if w.Code != http.StatusBadRequest {
			t.Errorf("POST %s of a malformed form = %d, want 400", target, w.Code)
		}
	}
	if n := events() - before; n != 0 {
		t.Errorf("the malformed forms logged %d events, want none", n)
	}
}

// TestProveCodeMalformedAndHeldBack: a proof of no code's form gets the
// enrolment page again, saying so, and counts no failure; wrong codes
// count as a sign-in's do, and once they pass the free ones, even the
// right code gets the page with 429, saying how long to wait.
func TestProveCodeMalformedAndHeldBack(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	rae := p.account("rae", account.RoleUser)
	key := p.totp(rae)
	p.exec(`UPDATE users SET enrolled_at = 1 WHERE id = ?`, rae.ID)
	b := p.newBrowser(t, p.signIn(rae, auth.MethodEnrolment, firefoxOnMac))
	wantRedirect(t, b.post("/enrol/password", passwordForm(newPhrase, newPhrase)), "/enrol", "the password")
	w := b.post("/enrol/prove", url.Values{"code": {"12345"}})
	if page := parse(t, w); w.Code != http.StatusOK || alert(page) != "Something you entered isn't in the right form." {
		t.Errorf("a code of 5 digits = %d, alert %q", w.Code, alert(page))
	}
	if n := p.count(`SELECT count(*) FROM name_failures`); n != 0 {
		t.Errorf("%d names' counters hold failures after a malformed code, want none", n)
	}
	for range 6 {
		w := b.post("/enrol/prove", url.Values{"code": {codeAt(t, key, p.clock().Add(time.Hour))}})
		if page := parse(t, w); w.Code != http.StatusOK || alert(page) != "That isn't right. Check it and try again." {
			t.Fatalf("a free wrong code = %d, alert %q", w.Code, alert(page))
		}
	}
	w = b.post("/enrol/prove", url.Values{"code": {codeAt(t, key, p.clock())}})
	wantHeldBack(t, w, "Confirm it's you", "2", "Too many tries. Try again in 2 seconds.")
}

// TestEnrolProviderAccountWeb: an account that signs in with a provider
// sets up an app, which asks for no password and gives no recovery codes:
// the right code finishes the set-up at once.
func TestEnrolProviderAccountWeb(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{linked: idExample(t)})
	pia := p.account("pia", account.RoleUser)
	p.exec(`INSERT INTO oidc_identities (user_id, issuer, subject, created_at) VALUES (?, 'https://id.example', 'pia', 1)`,
		pia.ID)
	b := p.newBrowser(t, p.signIn(pia, auth.MethodProvider, firefoxOnMac))
	totp := b.page("/enrol/totp", http.StatusOK)
	if fields := byAttr(totp, "input", "id", "current-password"); len(fields) != 0 {
		t.Error("the app's page of an account with no password asks for one")
	}
	key := shownKey(t, totp)
	wantRedirect(t, b.post("/enrol/totp", url.Values{"code": {codeAt(t, key, p.clock())}}), "/account", "the right code")
	b.page("/account", http.StatusOK)
	if n := p.count(`SELECT count(*) FROM recovery_codes WHERE user_id = ?`, pia.ID); n != 0 {
		t.Errorf("%d recovery codes stored, want none", n)
	}
}

// TestEnrolRecoveredWeb: a session signed in with a recovery code is
// offered a new second step, and sets up a new app, confirming its
// current password on the app's form, with new codes: then it is full.
func TestEnrolRecoveredWeb(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	alice := p.account("alice", account.RoleUser)
	p.password(alice, newPhrase)
	p.totp(alice)
	p.exec(`UPDATE users SET enrolled_at = 1 WHERE id = ?`, alice.ID)
	b := p.newBrowser(t, p.signIn(alice, auth.MethodPasswordRecovery, firefoxOnMac))
	enrol := b.page("/enrol", http.StatusOK)
	if h := text(one(t, all(enrol, "h1"), "h1")); h != "Set up a new second step" {
		t.Errorf("the recovered session's enrolment page is headed %q", h)
	}
	enrolTOTPWith(t, b, newPhrase)
	wantRedirect(t, b.post("/enrol/recovery-codes", url.Values{"saved": {"yes"}}), "/account?changed", "the codes saved")
	b.page("/account", http.StatusOK)
}

// TestEnrolFinishSentAgain: a finish of a set-up that is finished already,
// as from a browser that still sends the set-up's flow cookie, sends the
// browser to its account's page, expiring the cookie, and changes
// nothing.
func TestEnrolFinishSentAgain(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	nina := p.account("nina", account.RoleUser)
	b := p.newBrowser(t, p.signIn(nina, auth.MethodEnrolment, firefoxOnMac))
	wantRedirect(t, b.post("/enrol/password", passwordForm(newPhrase, newPhrase)), "/enrol/totp", "the password")
	enrolTOTP(t, b)
	flow := b.cookies["__Host-flow"]
	wantRedirect(t, b.post("/enrol/recovery-codes", url.Values{"saved": {"yes"}}), "/account", "the codes saved")
	codes := p.count(`SELECT count(*) FROM recovery_codes WHERE user_id = ?`, nina.ID)
	b.cookies["__Host-flow"] = flow
	wantRedirect(t, b.post("/enrol/recovery-codes", url.Values{"saved": {"yes"}}), "/account", "the finish sent again")
	if _, kept := b.cookies["__Host-flow"]; kept {
		t.Error("the finish sent again kept the flow cookie")
	}
	if n := p.count(`SELECT count(*) FROM recovery_codes WHERE user_id = ?`, nina.ID); n != codes {
		t.Errorf("the finish sent again left %d recovery codes, want %d", n, codes)
	}
}

// enrolRoutes are the enrolment's routes.
var enrolRoutes = []struct{ method, target string }{
	{http.MethodGet, "/enrol"},
	{http.MethodPost, "/enrol/password"},
	{http.MethodGet, "/enrol/totp"},
	{http.MethodPost, "/enrol/totp"},
	{http.MethodGet, "/enrol/recovery-codes"},
	{http.MethodPost, "/enrol/recovery-codes"},
	{http.MethodPost, "/enrol/prove"},
}

// TestEnrolPagesNeedSession: with no session, every enrolment route sends
// the browser to sign in, and does nothing.
func TestEnrolPagesNeedSession(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	for _, rt := range enrolRoutes {
		body := ""
		if rt.method == http.MethodPost {
			body = "code=123456"
		}
		w := p.do(request{method: rt.method, target: rt.target, body: body})
		if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), "/login?next=") {
			t.Errorf("%s %s with no session = %d to %q, want 303 to sign in", rt.method, rt.target, w.Code,
				w.Header().Get("Location"))
		}
	}
	if n := p.count(`SELECT count(*) FROM flows`); n != 0 {
		t.Errorf("%d flows started with no session", n)
	}
}

// TestEnrolWorksWithoutJS: each enrolment page is a plain form, answered
// cross-origin isolated and stored by no cache, with no inline script;
// the password's strength line is hidden until the script shows it.
func TestEnrolWorksWithoutJS(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	nina := p.account("nina", account.RoleUser)
	b := p.newBrowser(t, p.signIn(nina, auth.MethodEnrolment, firefoxOnMac))
	check := func(target string, w *httptest.ResponseRecorder, forms ...string) *html.Node {
		t.Helper()
		if w.Code != http.StatusOK {
			t.Fatalf("GET %s = %d", target, w.Code)
		}
		for name, want := range map[string]string{
			"Cross-Origin-Embedder-Policy": "require-corp", "Cache-Control": noStore, "X-Robots-Tag": "noindex, nofollow",
		} {
			if got := w.Header().Get(name); got != want {
				t.Errorf("GET %s: %s %q, want %q", target, name, got, want)
			}
		}
		page := parse(t, w)
		for _, s := range all(page, "script") {
			if src, ok := attr(s, "src"); !ok || src == "" {
				t.Errorf("GET %s holds an inline script", target)
			}
		}
		for _, action := range forms {
			f := one(t, byAttr(page, "form", "action", action), "the form to "+action)
			if m, _ := attr(f, "method"); m != "post" {
				t.Errorf("GET %s: the form to %s posts by %q", target, action, m)
			}
		}
		return page
	}
	enrol := check("/enrol", b.get("/enrol"), "/enrol/password", "/logout")
	line := one(t, byAttr(enrol, "p", "id", "new-password-strength"), "the strength line")
	if _, hidden := attr(line, "hidden"); !hidden || text(line) != "" {
		t.Error("the strength line shows without the script")
	}
	if v, _ := attr(line, "aria-live"); v != "polite" {
		t.Errorf("the strength line is a live region %q, want polite", v)
	}
	for i, want := range []string{"very weak", "weak", "fair", "strong", "very strong"} {
		if v, _ := attr(line, "data-strength-"+string(rune('0'+i))); v != "Strength: "+want {
			t.Errorf("data-strength-%d = %q, want Strength: %s", i, v, want)
		}
	}
	if len(byAttr(enrol, "script", "src", "/static/"+passwordScript)) != 1 {
		t.Error("the page that sets a password does not load the password script")
	}
	wantRedirect(t, b.post("/enrol/password", passwordForm(newPhrase, newPhrase)), "/enrol/totp", "the password")
	totp := check("/enrol/totp", b.get("/enrol/totp"), "/enrol/totp", "/logout")
	if len(byAttr(totp, "script", "src", "/static/"+passwordScript)) != 0 {
		t.Error("a page that sets no password loads the password script")
	}
	key := shownKey(t, totp)
	wantRedirect(t, b.post("/enrol/totp", url.Values{"code": {codeAt(t, key, p.clock())}}), "/enrol/recovery-codes",
		"the code")
	check("/enrol/recovery-codes", b.get("/enrol/recovery-codes"), "/enrol/recovery-codes", "/logout")
}

// TestEnrolFullSessionSentToAccount: a full session has nothing to set up
// on the enrolment pages, which send it to its account's page, and starts
// no set-up of its own.
func TestEnrolFullSessionSentToAccount(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	ada := p.account("ada", account.RoleUser)
	p.password(ada, newPhrase)
	p.totp(ada)
	b := p.newBrowser(t, p.signIn(ada, auth.MethodPasswordTOTP, firefoxOnMac))
	wantRedirect(t, b.get("/enrol"), "/account", "a full session at the enrolment page")
	wantRedirect(t, b.get("/enrol/totp"), "/enrol", "a full session at the TOTP page")
	wantRedirect(t, b.get("/enrol/recovery-codes"), "/account", "a full session at the codes page")
	if n := p.count(`SELECT count(*) FROM flows`); n != 0 {
		t.Errorf("a full session started %d flows", n)
	}
}

// TestSignOutOnEverySignedInPage: every page a session sees has the form
// that signs it out, once, in the header; a page with no session has
// none.
func TestSignOutOnEverySignedInPage(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	nina := p.account("nina", account.RoleUser)
	enrolling := p.newBrowser(t, p.signIn(nina, auth.MethodEnrolment, firefoxOnMac))
	ada := p.account("ada", account.RoleUser)
	full := p.newBrowser(t, p.signIn(ada, auth.MethodPasskey, firefoxOnMac))
	signOutForms := func(n *html.Node) int {
		header := one(t, all(n, "header"), "the header")
		return len(byAttr(header, "form", "action", "/logout"))
	}
	for _, c := range []struct {
		name   string
		b      *browser
		target string
		want   int
	}{
		{"the enrolment page", enrolling, "/enrol", 1},
		{"the home page, with a session", enrolling, "/", 1},
		{"the account's page", full, "/account", 1},
		{"the home page, with no session", p.newBrowser(t, nil), "/", 0},
	} {
		page := c.b.page(c.target, http.StatusOK)
		if n := signOutForms(page); n != c.want {
			t.Errorf("%s has %d sign-out forms in its header, want %d", c.name, n, c.want)
		}
		if n := len(byAttr(page, "form", "action", "/logout")); n != c.want {
			t.Errorf("%s has %d sign-out forms, want %d", c.name, n, c.want)
		}
	}
}

// TestEnrolTOTPAfterAPasskeyCeremony: the page that sets up an app opens
// for a link of the site's own page while a passkey's ceremony is under
// way, with a set-up of its own; a link on another site changes nothing.
func TestEnrolTOTPAfterAPasskeyCeremony(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	nora := p.account("nora", account.RoleUser)
	p.password(nora, phrase)
	p.exec(`UPDATE users SET enrolled_at = NULL WHERE id = ?`, nora.ID)
	enrolling := p.signIn(nora, auth.MethodEnrolment, firefoxOnMac)
	_, flow := p.options("/enrol/passkey/options", enrolling)
	for _, tc := range []struct {
		from   string
		status int
	}{{"cross-site", http.StatusSeeOther}, {"same-origin", http.StatusOK}} {
		w := p.do(request{
			target: "/enrol/totp", header: map[string]string{"Sec-Fetch-Site": tc.from},
			cookies: []*http.Cookie{enrolling, flow},
		})
		c, set := setCookie(t, w, "__Host-flow")
		if w.Code != tc.status || set != (tc.status == http.StatusOK) || set && c.Value == flow.Value {
			t.Errorf("from %s, GET /enrol/totp = %d, a new flow cookie %t; want %d", tc.from, w.Code, set, tc.status)
		}
	}
}
