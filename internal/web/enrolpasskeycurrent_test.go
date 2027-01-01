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
	"github.com/pisati-platform/pisati/internal/passkeytest"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// TestRecoveredPasskeyAsksThePassword: after a recovery, the enrolment
// page's passkey form asks for the account's current password, as the
// app's set-up does: the passkey sent without the right one gets the page
// again, saying so beside the field, and adds nothing; with it, the
// browser goes on to the new recovery codes.
func TestRecoveredPasskeyAsksThePassword(t *testing.T) {
	t.Parallel()
	l := msg.English
	p := newPisati(t, options{})
	alice := p.account("alice", account.RoleUser)
	p.password(alice, phrase)
	p.totp(alice)
	p.exec(`UPDATE users SET enrolled_at = created_at WHERE id = ?`, alice.ID)
	recovered := p.signIn(alice, auth.MethodPasswordRecovery, firefoxOnMac)
	_, doc := p.page("/enrol", http.StatusOK, recovered)
	form := one(t, byAttr(doc, "form", "action", "/enrol/passkey"), "the passkey's form")
	field := one(t, byAttr(form, "input", "name", string(app.FieldCurrentPassword)), "the passkey's password field")
	if ac, _ := attr(field, "autocomplete"); ac != "current-password" {
		t.Errorf("the password field's autocomplete %q, want current-password", ac)
	}

	add := func(typed string) *httptest.ResponseRecorder {
		t.Helper()
		opts, flow := p.options("/enrol/passkey/options", recovered)
		resp, err := p.authn.Create(opts, passkeytest.Answer{})
		if err != nil {
			t.Fatal(err)
		}
		return p.ceremony("/enrol/passkey", resp, url.Values{string(app.FieldCurrentPassword): {typed}}, recovered, flow)
	}
	w := add("not alice's password")
	if w.Code != http.StatusOK {
		t.Fatalf("a wrong password = %d, want the page again", w.Code)
	}
	doc = parse(t, w)
	problem := byAttr(doc, "p", "id", "passkey-create-current-error")
	if len(problem) != 1 || text(problem[0]) != msg.ConfirmWrong(l) {
		t.Errorf("a wrong password says %d problems beside the field, want %q", len(problem), msg.ConfirmWrong(l))
	}
	if n := p.count(`SELECT count(*) FROM passkeys WHERE user_id = ?`, alice.ID); n != 0 {
		t.Fatalf("a wrong password added %d passkeys", n)
	}
	wantRedirect(t, add(phrase), "/enrol/recovery-codes", "the passkey with the password")
}
