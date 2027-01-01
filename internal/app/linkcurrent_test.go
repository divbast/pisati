// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
)

// isLinked reports whether r is a *Linked.
func isLinked(r app.Result) bool {
	_, ok := r.(*app.Linked)
	return ok
}

// TestLinkAndUnlinkAskForTheCurrent: a link to the provider, and an
// unlink, ask first for the account's current credential, as every
// change of how it signs in does. A wrong one starts no link and unlinks
// nothing, and counts as a failure; the right one goes on. A link's flow
// that began without it is refused at the callback, and links nothing.
func TestLinkAndUnlinkAskForTheCurrent(t *testing.T) {
	t.Parallel()
	w := newOIDCWorld(t, nil)
	a := w.account(t, "lena", account.RoleUser, account.StateActive)
	const phrase = "a long enough password for lena"
	w.password(t, a.ID, phrase)
	w.totp(t, a.ID)

	_, err := w.oidc.Start(t.Context(), app.ProviderRequest{
		Purpose: app.PurposeLink, Session: w.fresh(t, a), Agent: firefoxOnMac,
		Current: &app.TypedCurrent{Value: "not lena's password"},
	})
	wantRefusedAs(t, "a link with a wrong password", err, app.FieldCurrentPassword, app.Wrong)
	if f, err := w.throttle.NameFailures(t.Context(), "lena"); err != nil || f.Count != 1 {
		t.Errorf("the wrong password counted %d failures, %v; want 1", f.Count, err)
	}

	// A link's flow begun without the current credential, as no Start
	// begins one.
	w.fake.set(map[string]any{"sub": "lena-at-provider"})
	sess := w.fresh(t, a)
	res, err := w.oidc.StartUncheckedLink(t.Context(), app.ProviderRequest{
		Purpose: app.PurposeLink, Session: sess, Agent: firefoxOnMac,
	})
	gone, ok := res.(*app.GoToProvider)
	if err != nil || !ok {
		t.Fatalf("StartUncheckedLink = %T, %v; want *GoToProvider", res, err)
	}
	if r := w.callback(t, token(t, gone.Flow.Value), w.fake.follow(t, gone.URL), sess).Result; !isFailed(r) {
		t.Errorf("the callback of a link begun without the current credential came to %T, want *ProviderFailed", r)
	}
	if on, err := w.oidc.Linked(t.Context(), a.ID); err != nil || on {
		t.Errorf("Linked after the unchecked link = %t, %v; want false", on, err)
	}

	if r := w.linkTo(t, w.fresh(t, a), phrase, map[string]any{"sub": "lena-at-provider"}); !isLinked(r) {
		t.Fatalf("the link with the right password came to %T, want *Linked", r)
	}

	_, err = w.oidc.Unlink(t.Context(), w.fresh(t, a), &app.TypedCurrent{Value: "not lena's password"}, app.DeviceCookie{})
	wantRefusedAs(t, "an unlink with a wrong password", err, app.FieldCurrentPassword, app.Wrong)
	if on, err := w.oidc.Linked(t.Context(), a.ID); err != nil || !on {
		t.Errorf("Linked after the refused unlink = %t, %v; want true", on, err)
	}
	if _, err := w.oidc.Unlink(t.Context(), w.fresh(t, a), &app.TypedCurrent{Value: phrase}, app.DeviceCookie{}); err != nil {
		t.Fatalf("Unlink with the right password: %v", err)
	}
	if on, err := w.oidc.Linked(t.Context(), a.ID); err != nil || on {
		t.Errorf("Linked after the unlink = %t, %v; want false", on, err)
	}
}
