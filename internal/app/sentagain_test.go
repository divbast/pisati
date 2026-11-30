// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"testing"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/auth"
)

// codeAccount makes the active account name with an app and no
// password, so that its forms ask for the app's code, and returns it,
// the app's key, the device cookie of the browser it signed in from, and
// a fresh full session of that browser.
func (w *signInWorld) codeAccount(t *testing.T, name string) (account.Account, auth.TOTPKey, app.DeviceCookie, app.Session) {
	t.Helper()
	a := w.passwordAlone(t, name)
	device := w.browser(t, name, a.ID)
	key := w.totp(t, a.ID)
	exec(t, w.s, `UPDATE users SET password_hash = NULL WHERE id = ?`, a.ID)
	s := loaded(t, w.sessions, renewWith(t, w.sessions, a.ID, auth.MethodPasskey, firefoxOnMac).Value, name)
	if app.Asks(s.Account()) != app.AskCode {
		t.Fatalf("the account asks for %d, want its app's code", app.Asks(s.Account()))
	}
	return a, key, device, s
}

// sentAgain is a form that asks for the app's code, ready to be sent: the
// world it is sent in, its account, the device cookie it is sent with,
// and send, which sends it with code and returns what it came to, as a
// string the two submits are compared by.
type sentAgain struct {
	w      *signInWorld
	a      account.Account
	device app.DeviceCookie
	send   func(code string) (string, error)
}

// TestSecondSubmitCountsNoCode: a form that begins a change with the
// app's code, sent twice from one browser, the second once the first has
// finished, is answered the second time as the first was: the second
// finds the change begun before it checks the code, which the first
// took, so it counts no failure for the account or the browser, and adds
// nothing to the security log.
func TestSecondSubmitCountsNoCode(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name  string
		ready func(t *testing.T) (sentAgain, auth.TOTPKey)
	}{
		{"an app's set-up", func(t *testing.T) (sentAgain, auth.TOTPKey) {
			w := newManageWorld(t)
			a, key, device, s := w.codeAccount(t, "cleo")
			prev := randomToken(t)
			return sentAgain{w: w.signInWorld, a: a, device: device, send: func(code string) (string, error) {
				_, err := w.manage.SetUpTOTP(t.Context(), s, code, prev, device)
				return "", err
			}}, key
		}},
		{"a passkey's add", func(t *testing.T) (sentAgain, auth.TOTPKey) {
			w := newPasskeyWorld(t)
			a, key, device, s := w.codeAccount(t, "cleo")
			prev := randomToken(t)
			return sentAgain{w: w.signInWorld, a: a, device: device, send: func(code string) (string, error) {
				_, err := w.passkeys.BeginAdd(t.Context(), s, &app.TypedCurrent{Value: code}, prev, device)
				return "", err
			}}, key
		}},
		{"a provider's link", func(t *testing.T) (sentAgain, auth.TOTPKey) {
			w := newOIDCWorld(t, nil)
			a, key, device, s := w.codeAccount(t, "cleo")
			prev := randomToken(t)
			return sentAgain{w: w.signInWorld, a: a, device: device, send: func(code string) (string, error) {
				res, err := w.oidc.Start(t.Context(), app.ProviderRequest{
					Purpose: app.PurposeLink, Session: s, Agent: firefoxOnMac, Flow: prev,
					Current: &app.TypedCurrent{Value: code}, Device: device,
				})
				if gone, ok := res.(*app.GoToProvider); ok {
					return gone.URL, err
				}
				return "", err
			}}, key
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f, key := tc.ready(t)
			code := codeAt(t, key, f.w.now()).Reveal()
			events := func() int {
				return count(t, f.w.s, `SELECT count(*) FROM security_events WHERE user_id = ?`, f.a.ID)
			}
			before := events()
			first, err := f.send(code)
			if err != nil {
				t.Fatalf("the first submit: %v", err)
			}
			logged := events()
			again, err := f.send(code)
			if err != nil || again != first {
				t.Errorf("the second submit = %q, %v; want %q, nil, as the first", again, err, first)
			}
			if n := f.w.failuresOf(t, "cleo").Count; n != 0 {
				t.Errorf("the account's counter holds %d failures, want none", n)
			}
			if n := f.w.deviceFailuresOf(t, f.a.ID, f.device); n != 0 {
				t.Errorf("the browser's counter holds %d failures, want none", n)
			}
			if n := events(); n != logged {
				t.Errorf("the security log holds %d entries after the second submit, want %d, as after the first "+
					"(%d before it)", n, logged, before)
			}
		})
	}
}
