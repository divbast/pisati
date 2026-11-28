// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"slices"
	"testing"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/config"
	"github.com/divbast/pisati/internal/core/account"
)

// TestEnrolmentNeverADeadEnd: under every setting config takes, every
// enrolment page a session can reach offers a way on, and none, while
// password sign-in is off, offers a password, or a passkey in place of
// one to an account that has a way in. Config takes
// password sign-in on at any base URL, and off, or off with passkeys
// alone, only at a domain name, where passkeys are offered; a site at an
// IP address offers no passkey, and its page drops it.
func TestEnrolmentNeverADeadEnd(t *testing.T) {
	t.Parallel()

	sites := []struct {
		name     string
		pw       config.PasswordSignIn
		passkeys bool
	}{
		{"passwords on at a domain", config.PasswordSignInOn, true},
		{"passwords on at an IP address", config.PasswordSignInOn, false},
		{"passwords off", config.PasswordSignInOff, true},
		{"passkeys alone", config.PasswordSignInOffPasskeysOnly, true},
	}
	for _, site := range sites {
		for _, scope := range []account.Scope{account.ScopeEnrol, account.ScopeRecover} {
			for _, m := range everyMethods() {
				for _, how := range []app.SessionStart{app.StartSignIn, app.StartLink} {
					fromLink := how == app.StartLink
					a := account.Account{ID: 1, Methods: m}
					switch {
					// A one-time link starts a session that may only enrol.
					case fromLink && scope != account.ScopeEnrol:
						continue
					// The step that leaves a link's account with a password and
					// nothing missing ends its session: there is no page after.
					case fromLink && m.Password && a.Missing() == account.MissingNothing:
						continue
					// No passkey is made at an IP address, so no account there
					// holds one.
					case !site.passkeys && m.Passkeys > 0:
						continue
					// While password sign-in is off, a link of an account that
					// kept a passkey or a link to the provider, and lacks
					// nothing, starts no session: Links.Use sends its browser to
					// sign in that way, as TestResetLinkSignsInAWayKept holds.
					case fromLink && !site.pw.Allows() && !m.Password && m.Passkeys+m.Providers > 0 &&
						a.Missing() == account.MissingNothing:
						continue
					}
					got, err := app.OffersOf(scope, a, how, site.pw)
					if err != nil {
						t.Fatal(err)
					}
					if !site.passkeys {
						got = slices.DeleteFunc(got, func(c app.EnrolChoice) bool { return c == app.ChoosePasskey })
					}
					if len(got) == 0 {
						t.Errorf("%s, scope %v, %+v, from a link %t: the page offers nothing", site.name, scope, m,
							fromLink)
					}
					if !site.pw.Allows() && slices.ContainsFunc(got, func(c app.EnrolChoice) bool {
						return c == app.ChoosePassword || c == app.ChoosePasswordTOTP
					}) {
						t.Errorf("%s, scope %v, %+v: the page offers a password", site.name, scope, m)
					}
					if slices.Contains(got, app.ChooseCodeThenPasskey) && (m.Passkeys+m.Providers > 0 || !m.TOTP) {
						t.Errorf("%s, scope %v, %+v: the page offers the app's code then a passkey to an account "+
							"with a way in, or with no app", site.name, scope, m)
					}
				}
			}
		}
	}
}

// everyMethods returns every set of sign-in methods an account may hold:
// a passkey or none, a link to the provider or none, a password or none,
// and an authenticator app or none.
func everyMethods() []account.Methods {
	var all []account.Methods
	for _, passkeys := range []int{0, 1} {
		for _, providers := range []int{0, 1} {
			for _, pw := range []bool{false, true} {
				for _, totp := range []bool{false, true} {
					all = append(all, account.Methods{Passkeys: passkeys, Providers: providers, Password: pw, TOTP: totp})
				}
			}
		}
	}
	return all
}
