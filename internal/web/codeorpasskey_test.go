// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"net/http"
	"strings"
	"testing"

	"golang.org/x/net/html"

	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/passkeytest"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// TestCodeOrPasskeyOnSecurityPage: the security page of an account with
// an app and a passkey, and no password, offers beside each form that
// asks for the app's code a passkey's ceremony in its place, posting to
// the same form, its button offering to confirm with a passkey, and loads
// the passkey script for it. A passkey that proves nothing is said beside
// that ceremony, and changes nothing; one that proves the account removes
// the app.
func TestCodeOrPasskeyOnSecurityPage(t *testing.T) {
	t.Parallel()
	l := msg.English
	p := newPisati(t, options{})
	cora := p.enrolPasskey("cora")
	p.totp(cora)
	full := p.signIn(cora, auth.MethodPasskey, firefoxOnMac)
	_, doc := p.page("/account", http.StatusOK, full)
	if len(byAttr(doc, "script", "src", "/static/"+passkeyScript)) != 1 {
		t.Error("the page does not load the passkey script")
	}
	codes := byAttr(doc, "input", "name", "current-code")
	if len(codes) < 4 {
		t.Fatalf("the page has %d code fields, want one for each of the app's set-up and removal, the add and the "+
			"passkey's removal", len(codes))
	}
	for _, code := range codes {
		plain := formOf(code)
		action, _ := attr(plain, "action")
		var alternative *html.Node
		for _, f := range byAttr(doc, "form", "data-passkey", "get") {
			if a, _ := attr(f, "action"); a == action {
				alternative = f
			}
		}
		if alternative == nil {
			t.Errorf("the form posting to %s has no passkey beside its code", action)
			continue
		}
		if options, _ := attr(alternative, "data-options"); options != "/account/confirm/passkey/options" {
			t.Errorf("the passkey beside %s asks for its options at %q", action, options)
		}
		if button := text(one(t, all(alternative, "button"), "the passkey's button")); button != msg.ConfirmWithPasskey(l) {
			t.Errorf("the passkey beside %s offers %q, want %q", action, button, msg.ConfirmWithPasskey(l))
		}
	}

	opts, flow := p.options("/account/confirm/passkey/options", full)
	unverified, err := p.authn.Get(opts, nil, passkeytest.Answer{Unverified: true})
	if err != nil {
		t.Fatal(err)
	}
	w := p.ceremony("/account/totp/remove", unverified, nil, full, flow)
	status := byAttr(parse(t, w), "p", "id", "remove-totp-passkey-status")
	if w.Code != http.StatusOK || len(status) != 1 || text(status[0]) != msg.PasskeyFailed(l) {
		t.Errorf("a passkey that proves nothing = %d, the passkey's status %d; want the page again, saying the passkey "+
			"failed beside it", w.Code, len(status))
	}
	if n := p.count(`SELECT count(*) FROM users WHERE id = ? AND totp_secret IS NOT NULL`, cora.ID); n != 1 {
		t.Fatal("a passkey that proves nothing removed the app")
	}
	opts, flow = p.options("/account/confirm/passkey/options", full)
	right, err := p.authn.Get(opts, nil, passkeytest.Answer{})
	if err != nil {
		t.Fatal(err)
	}
	w = p.ceremony("/account/totp/remove", right, nil, full, flow)
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), "/account?changed") {
		t.Fatalf("the app's removal with a passkey = %d to %q, want 303 to /account?changed", w.Code,
			w.Header().Get("Location"))
	}
	if n := p.count(`SELECT count(*) FROM users WHERE id = ? AND totp_secret IS NULL`, cora.ID); n != 1 {
		t.Error("the app is still there after its removal with a passkey")
	}
}
