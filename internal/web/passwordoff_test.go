// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"net/http"
	"net/url"
	"testing"

	"github.com/divbast/pisati/internal/config"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/auth"
	"github.com/divbast/pisati/internal/web/msg"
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
			http.StatusForbidden {
			t.Errorf("POST /enrol/password = %d, want 403", w.Code)
		}
	})
}
