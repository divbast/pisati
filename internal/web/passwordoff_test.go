// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/passkeytest"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

func TestPasswordSignInOff(t *testing.T) {
	t.Parallel()
	l := msg.English

	p := newPisati(t, options{oidc: true, passwords: config.PasswordSignInOff})
	a := p.account("mara", account.RoleUser)
	p.password(a, "a long enough password for mara")
	p.totp(a)
	p.passkey(a)

	_, doc := p.page("/login", http.StatusOK)
	if forms := byAttr(doc, "form", "action", "/login"); len(forms) != 0 {
		t.Error("the sign-in page has the password's form")
	}
	if fields := byAttr(doc, "input", "type", "password"); len(fields) != 0 {
		t.Error("the sign-in page has a password field")
	}
	if forms := providerButtons(doc, "/oidc/start", msg.ProviderSignInButton(l, "Example ID")); len(forms) != 1 {
		t.Error("the sign-in page offers no provider")
	}
	if w := p.post("/login", url.Values{"username": {"mara"}, "password": {"a long enough password for mara"}}); w.Code !=
		http.StatusNotFound {
		t.Errorf("POST /login = %d, want 404", w.Code)
	}

	sid := p.signIn(a, auth.MethodPasskey, auth.Agent{})
	_, doc = p.page("/account/confirm", http.StatusOK, sid)
	if forms := byAttr(doc, "form", "action", "/account/confirm"); len(forms) != 0 {
		t.Error("the confirm page has the password's form")
	}
	if w := p.post("/account/confirm", url.Values{"password": {"x"}, "code": {"123456"}}, sid); w.Code != http.StatusNotFound {
		t.Errorf("POST /account/confirm = %d, want 404", w.Code)
	}
	_, doc = p.page("/account", http.StatusOK, sid)
	if forms := byAttr(doc, "form", "action", "/account/password"); len(forms) != 0 {
		t.Error("the security page has the form that changes the password")
	}
	if forms := byAttr(doc, "form", "action", "/account/password/remove"); len(forms) != 1 {
		t.Error("the security page has no form that removes the password")
	}
	if w := p.post("/account/password", url.Values{}, sid); w.Code != http.StatusNotFound {
		t.Errorf("POST /account/password = %d, want 404", w.Code)
	}

	t.Run("an enrolment offers no password", func(t *testing.T) {
		t.Parallel()

		b := p.account("nell", account.RoleUser)
		p.exec(`UPDATE users SET enrolled_at = NULL WHERE id = ?`, b.ID)
		enrolling := p.signIn(b, auth.MethodEnrolment, auth.Agent{})
		_, doc := p.page("/enrol", http.StatusOK, enrolling)
		if forms := byAttr(doc, "form", "action", "/enrol/password"); len(forms) != 0 {
			t.Error("the enrolment page offers a password")
		}
		if w := p.post("/enrol/password", url.Values{"password": {"x"}, "password-again": {"x"}}, enrolling); w.Code !=
			http.StatusNotFound {
			t.Errorf("POST /enrol/password = %d, want 404, as every page that takes a password is", w.Code)
		}
	})

	t.Run("an account left with an app alone gives its code, then sets up a passkey", func(t *testing.T) {
		t.Parallel()

		c := p.account("ora", account.RoleUser)
		key := p.totp(c)
		p.exec(`UPDATE users SET enrolled_at = NULL WHERE id = ?`, c.ID)
		enrolling := p.signIn(c, auth.MethodEnrolment, firefoxOnMac)
		_, doc := p.page("/enrol", http.StatusOK, enrolling)
		if forms := byAttr(doc, "form", "action", "/enrol/prove"); len(forms) != 1 {
			t.Errorf("the enrolment page has %d forms that ask for the app's code, want 1", len(forms))
		}
		if forms := byAttr(doc, "form", "data-passkey", "create"); len(forms) != 0 {
			t.Error("the enrolment page offers a passkey before the app's code")
		}
		if forms := byAttr(doc, "form", "action", "/enrol/password"); len(forms) != 0 {
			t.Error("the enrolment page offers a password")
		}
		if w := p.post("/enrol/passkey/options", url.Values{}, enrolling); w.Code != http.StatusForbidden {
			t.Errorf("a passkey's options before the app's code = %d, want 403", w.Code)
		}

		w := p.post("/enrol/prove", url.Values{"code": {"000000"}}, enrolling)
		if w.Code != http.StatusOK || !strings.Contains(text(parse(t, w)), msg.InvalidReason(l, app.Wrong)) {
			t.Errorf("a wrong code = %d, want the page again saying %q", w.Code, msg.InvalidReason(l, app.Wrong))
		}
		w = p.post("/enrol/prove", url.Values{"code": {p.code(key)}}, enrolling)
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/enrol" {
			t.Fatalf("the app's code = %d to %q, want 303 to /enrol", w.Code, w.Header().Get("Location"))
		}
		flow, ok := setCookie(t, w, p.flows.CookieName())
		if !ok {
			t.Fatal("the app's code set no flow cookie")
		}
		_, doc = p.page("/enrol", http.StatusOK, enrolling, flow)
		form := one(t, byAttr(doc, "form", "data-passkey", "create"), "the enrolment's passkey forms")
		if action, _ := attr(form, "action"); action != "/enrol/passkey" {
			t.Errorf("the passkey's form posts to %q, want /enrol/passkey", action)
		}
		opts, flow := p.options("/enrol/passkey/options", enrolling, flow)
		resp, err := p.authn.Create(opts, passkeytest.Answer{})
		if err != nil {
			t.Fatal(err)
		}
		if w := p.ceremony("/enrol/passkey", resp, nil, enrolling, flow); w.Code != http.StatusSeeOther ||
			w.Header().Get("Location") != "/account" {
			t.Errorf("the passkey = %d to %q, want 303 to /account, signed in", w.Code, w.Header().Get("Location"))
		}
	})

	t.Run("a reset's link of an account that kept a passkey goes to sign in", func(t *testing.T) {
		t.Parallel()

		// The link is made while the account's app is its one way in
		// beside the password, which the reset may leave it; the passkey
		// it is given after is a way in, so the link then sets up nothing.
		d := p.account("dee", account.RoleUser)
		p.password(d, "a long enough password for dee")
		p.totp(d)
		_, link, err := p.accounts.Reset(t.Context(), app.ActorOperatorCLI, d.Username, app.ResetPassword,
			app.ResetWhenLinkUsed)
		if err != nil {
			t.Fatal(err)
		}
		p.passkey(d)
		w := p.post("/link/"+link.Token.Reveal(), url.Values{})
		if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/login" {
			t.Errorf("the link = %d to %q, want 303 to /login", w.Code, w.Header().Get("Location"))
		}
		if c, ok := setCookie(t, w, p.sessions.CookieName()); ok && c.MaxAge >= 0 {
			t.Error("the link set a session cookie, want none")
		}
	})
}
