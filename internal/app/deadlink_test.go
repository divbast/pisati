// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"fmt"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
)

// oldIssuer is the issuer of a provider the test site once offered.
const oldIssuer = "https://old.example"

// linkAt links the account user to the provider at issuer, as a first
// sign-in with it does.
func (w *signInWorld) linkAt(t *testing.T, user auth.UserID, issuer string) {
	t.Helper()
	exec(t, w.s, `INSERT INTO oidc_identities (user_id, issuer, subject, created_at) VALUES (?, ?, ?, ?)`, user,
		issuer, fmt.Sprint("subject-", user), ms(w.now()))
}

// newPasskeyWorldOffering returns a passkey world whose site offers the
// OIDC provider at issuer, or none when issuer is "".
func newPasskeyWorldOffering(t *testing.T, issuer string) *passkeyWorld {
	t.Helper()
	provider, err := config.ParseOptionalIssuer(issuer)
	if err != nil {
		t.Fatal(err)
	}
	return newPasskeyWorldWays(t, app.SignInWays{Provider: provider})
}

// TestDeadLinkIsNoWayIn: a link to an OIDC provider is a way in only
// while the site offers that provider, at that issuer. With the issuer
// removed or changed, the password of an account that holds it, an app
// and the link is its last way in, and so is the last passkey of one that
// holds it, an app and the link: neither may go. While the site offers
// the link's issuer, both may. A session and Accounts.Get count the link
// alike.
func TestDeadLinkIsNoWayIn(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, offered string
		dead          bool
	}{
		{"issuer removed", "", true},
		{"issuer changed", "https://new.example", true},
		{"issuer offered", oldIssuer, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newPasskeyWorldOffering(t, tc.offered)
			alice, _, _ := w.alice(t)
			w.linkAt(t, alice.ID, oldIssuer)
			as := loaded(t, w.sessions, w.signedIn(t, alice), "alice's session")
			want := 1
			if tc.dead {
				want = 0
			}
			got, _, err := w.accounts.Get(t.Context(), alice.ID)
			if err != nil {
				t.Fatal(err)
			}
			if as.Account().Methods.Providers != want || got.Methods.Providers != want {
				t.Errorf("alice's links counted: %d by her session, %d by Accounts.Get; want %d", as.Account().Methods.Providers,
					got.Methods.Providers, want)
			}
			_, err = w.manage.RemovePassword(t.Context(), as, aliceTyped, app.DeviceCookie{})
			switch {
			case tc.dead:
				wantRefused(t, "the password beside an app and a dead link", err, account.ErrLastMethod)
			case err != nil:
				t.Errorf("the password beside an app and a live link: %v, want it removed", err)
			}

			otto := w.passkeyOnly(t, "otto")
			key := w.totp(t, otto.ID)
			w.linkAt(t, otto.ID, oldIssuer)
			os := loaded(t, w.sessions, renewWith(t, w.sessions, otto.ID, auth.MethodPasskey, firefoxOnMac).Value,
				"otto's session")
			infos, err := w.passkeys.List(t.Context(), otto.ID)
			if err != nil || len(infos) != 1 {
				t.Fatalf("List = %v, %v", infos, err)
			}
			_, err = w.passkeys.Remove(t.Context(), os, infos[0].ID, &app.TypedCurrent{Value: codeAt(t, key, w.now()).Reveal()},
				app.DeviceCookie{})
			switch {
			case tc.dead:
				wantRefused(t, "the last passkey beside an app and a dead link", err, account.ErrLastMethod)
			case err != nil:
				t.Errorf("the last passkey beside an app and a live link: %v, want it removed", err)
			}
		})
	}
}
