// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
)

// linkBrowser spends link from a browser with no cookie, as Links.Use
// does for the link's form, and returns the browser, holding the session
// and the device cookie it gives.
func (p *pisati) linkBrowser(t *testing.T, link app.IssuedLink) *browser {
	t.Helper()
	used, err := p.links.Use(t.Context(), link.Token, app.Session{}, firefoxOnMac, app.DeviceCookie{})
	if err != nil {
		t.Fatalf("Use: %v", err)
	}
	b := p.newBrowser(t, requestCookie(used.Session.Name, used.Session.Value))
	b.cookies[used.Device.Name] = requestCookie(used.Device.Name, used.Device.Value)
	return b
}

// wantSentToSignIn fails the test unless w ends the browser's session and
// sends it to the sign-in page, as a link's enrolment ends.
func wantSentToSignIn(t *testing.T, w *httptest.ResponseRecorder, b *browser, sessionName, what string) {
	t.Helper()
	if got := w.Header().Get("Location"); got != "/login" {
		t.Errorf("%s: Location %q, want /login", what, got)
	}
	if _, ok := b.cookies[sessionName]; ok {
		t.Errorf("%s: the browser keeps its session cookie", what)
	}
}

// TestLinkEnrolmentEndsAtFinish: a new account's link session sets a
// password, an app and its codes; the finish ends the session, keeps the
// browser's device cookie, and sends it to sign in, where the password
// and a code then sign it in to a full session.
func TestLinkEnrolmentEndsAtFinish(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	_, link, err := p.accounts.CreateWithLink(t.Context(), app.ActorOperatorCLI, app.NewAccount{
		Username: usernameOf(t, "gwen"), Role: account.RoleUser, State: account.StateActive, Origin: app.OriginCLI,
	})
	if err != nil {
		t.Fatalf("CreateWithLink: %v", err)
	}
	b := p.linkBrowser(t, link)
	sid := p.sessions.CookieName()
	wantRedirect(t, b.post("/enrol/password", passwordForm(newPhrase, newPhrase)), "/enrol/totp", "the password")
	key, _ := enrolTOTP(t, b)
	w := b.post("/enrol/recovery-codes", url.Values{"saved": {"yes"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("the finish = %d, want 303", w.Code)
	}
	wantSentToSignIn(t, w, b, sid, "the finish")
	if c, ok := setCookie(t, w, p.throttle.CookieName()); !ok || c.MaxAge <= 0 {
		t.Error("the finish gives the browser no new device cookie")
	}
	if got := p.count(`SELECT count(*) FROM sessions`); got != 0 {
		t.Errorf("%d sessions are left, want none", got)
	}
	signInFully(t, p, b, "gwen", newPhrase, key)
}

// TestResetPasswordEndsAtPassword: a reset's link session sets the new
// password, beside the app the account keeps, and is sent to sign in at
// once; the old password is wrong after, the new one and a code sign in.
func TestResetPasswordEndsAtPassword(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	a := p.account("hugo", account.RoleUser)
	p.password(a, "the old passphrase of hugo")
	key := p.totp(a)
	p.exec(`UPDATE users SET enrolled_at = 1 WHERE id = ?`, a.ID)
	_, link, err := p.accounts.Reset(t.Context(), app.ActorOperatorCLI, a.Username, app.ResetPassword,
		app.ResetWhenLinkUsed)
	if err != nil {
		t.Fatalf("Reset: %v", err)
	}
	b := p.linkBrowser(t, link)
	w := b.post("/enrol/password", passwordForm(newPhrase, newPhrase))
	if w.Code != http.StatusSeeOther {
		t.Fatalf("the new password = %d, want 303", w.Code)
	}
	wantSentToSignIn(t, w, b, p.sessions.CookieName(), "the new password")
	signInFully(t, p, b, "hugo", newPhrase, key)
	if got := p.noticeKinds(a.ID); len(got) != 1 || got[0] != "method-changed" {
		t.Errorf("the notices are %q, want one method-changed", got)
	}
}

// usernameOf returns name as a Username, failing the test if it is not
// one.
func usernameOf(t *testing.T, name string) account.Username {
	t.Helper()
	u, err := account.ParseUsername(name)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// signInFully signs b in as name with typed and key's code, and fails the
// test unless that ends at the account's page with a full session.
func signInFully(t *testing.T, p *pisati, b *browser, name, typed string, key auth.TOTPKey) {
	t.Helper()
	wantRedirect(t, b.post("/login", fields(name, typed, "")), "/login/code", "the password")
	wantRedirect(t, b.post("/login/code", url.Values{"code": {codeAt(t, key, p.clock())}}), "/account", "the code")
	b.page("/account", http.StatusOK)
}
