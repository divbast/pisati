// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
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
// and send, which sends it with code from a browser whose flow cookie
// holds prev, the zero Token for none, and returns what it came to, as a
// string the two submits are compared by, and the token of the flow
// cookie it set, the zero Token for none.
type sentAgain struct {
	w      *signInWorld
	a      account.Account
	device app.DeviceCookie
	send   func(code string, prev auth.Token) (string, auth.Token, error)
}

// cookieToken returns the token c holds, the zero Token for the zero
// cookie, which a use case gives when the browser keeps its own.
func cookieToken(t *testing.T, c http.Cookie) auth.Token {
	t.Helper()
	if c.Value == "" {
		return auth.Token{}
	}
	return token(t, c.Value)
}

// sentAgainForms are the three forms that begin a change with the app's
// code, each ready in a world of its own.
var sentAgainForms = []struct {
	name  string
	ready func(t *testing.T) (sentAgain, auth.TOTPKey)
}{
	{"an app's set-up", func(t *testing.T) (sentAgain, auth.TOTPKey) {
		w := newManageWorld(t)
		a, key, device, s := w.codeAccount(t, "cleo")
		return sentAgain{
			w: w.signInWorld, a: a, device: device,
			send: func(code string, prev auth.Token) (string, auth.Token, error) {
				c, err := w.manage.SetUpTOTP(t.Context(), s, code, prev, device)
				return "", cookieToken(t, c), err
			},
		}, key
	}},
	{"a passkey's add", func(t *testing.T) (sentAgain, auth.TOTPKey) {
		w := newPasskeyWorld(t)
		a, key, device, s := w.codeAccount(t, "cleo")
		return sentAgain{
			w: w.signInWorld, a: a, device: device,
			send: func(code string, prev auth.Token) (string, auth.Token, error) {
				c, err := w.passkeys.BeginAdd(t.Context(), s, &app.TypedCurrent{Value: code}, prev, device)
				return "", cookieToken(t, c), err
			},
		}, key
	}},
	{"a provider's link", func(t *testing.T) (sentAgain, auth.TOTPKey) {
		w := newOIDCWorld(t, nil)
		a, key, device, s := w.codeAccount(t, "cleo")
		return sentAgain{
			w: w.signInWorld, a: a, device: device,
			send: func(code string, prev auth.Token) (string, auth.Token, error) {
				res, err := w.oidc.Start(t.Context(), app.ProviderRequest{
					Purpose: app.PurposeLink, Session: s, Agent: firefoxOnMac, Flow: prev,
					Current: &app.TypedCurrent{Value: code}, Device: device,
				})
				if gone, ok := res.(*app.GoToProvider); ok {
					return gone.URL, cookieToken(t, gone.Flow), err
				}
				return "", auth.Token{}, err
			},
		}, key
	}},
}

// TestSecondSubmitCountsNoCode: a form that begins a change with the
// app's code, sent twice by one signed-in session, the second once the
// first has finished, is answered the second time as the first was,
// whether the browser sent the second with the flow cookie it had before
// the first, none, as a browser just signed in has, or with the first's
// own, as a browser that went back to the form does, however long after:
// the second finds the change the session began before it checks
// the code, which the first took, so it counts no failure for the
// account or the browser, and adds nothing to the security log. It sets
// no cookie, so the browser keeps the first's.
func TestSecondSubmitCountsNoCode(t *testing.T) {
	t.Parallel()

	for _, form := range sentAgainForms {
		for _, again := range []struct {
			name  string
			prev  func(first auth.Token) auth.Token
			after time.Duration
		}{
			{"with no flow cookie", func(auth.Token) auth.Token { return auth.Token{} }, 0},
			{"with the first's flow cookie", func(first auth.Token) auth.Token { return first }, 0},
			// Back to the form a while on: the browser's own flow is the
			// first's, whenever it comes back.
			{"with the first's flow cookie a while on", func(first auth.Token) auth.Token { return first }, time.Minute},
		} {
			t.Run(form.name+", "+again.name, func(t *testing.T) {
				t.Parallel()
				f, key := form.ready(t)
				code := codeAt(t, key, f.w.now()).Reveal()
				events := func() int {
					return count(t, f.w.s, `SELECT count(*) FROM security_events WHERE user_id = ?`, f.a.ID)
				}
				before := events()
				first, flow, err := f.send(code, auth.Token{})
				if err != nil || flow.Digest() == (auth.Digest{}) {
					t.Fatalf("the first submit: a flow %t, %v; want a flow", flow.Digest() != (auth.Digest{}), err)
				}
				logged := events()
				f.w.clock.set(f.w.now().Add(again.after))
				answer, set, err := f.send(code, again.prev(flow))
				if err != nil || answer != first {
					t.Errorf("the second submit = %q, %v; want %q, nil, as the first", answer, err, first)
				}
				if set.Digest() != (auth.Digest{}) {
					t.Error("the second submit set a flow cookie, want none, so the browser keeps the first's")
				}
				if n := f.w.failuresOf(t, "cleo").Count; n != 0 {
					t.Errorf("the account's counter holds %d failures, want none", n)
				}
				if n := f.w.deviceFailuresOf(t, f.a.ID, f.device); n != 0 {
					t.Errorf("the browser's counter holds %d failures, want none", n)
				}
				if n := events(); n != logged {
					t.Errorf("the security log holds %d entries after the second submit, want %d, as after the "+
						"first (%d before it)", n, logged, before)
				}
			})
		}
	}
}

// TestLaterSubmitBeginsAgain: the same form sent by the same session
// once the code the first submit took could no longer be the one it
// brings, past the TOTP step after the first's, is a new submit: its own
// code is checked, and a new change begun, so that a change left half
// done never stops the account beginning another.
func TestLaterSubmitBeginsAgain(t *testing.T) {
	t.Parallel()

	for _, form := range sentAgainForms {
		t.Run(form.name, func(t *testing.T) {
			t.Parallel()
			f, key := form.ready(t)
			code := codeAt(t, key, f.w.now()).Reveal()
			if _, _, err := f.send(code, auth.Token{}); err != nil {
				t.Fatalf("the first submit: %v", err)
			}
			// Two steps on: the step after the first's has passed too.
			f.w.clock.set(f.w.now().Add(time.Minute))
			if _, flow, err := f.send(code, auth.Token{}); !errors.As(err, new(*app.InvalidError)) ||
				flow.Digest() != (auth.Digest{}) {
				t.Errorf("a later submit with the code the first took = %v; want *app.InvalidError, and no flow", err)
			}
			if n := f.w.deviceFailuresOf(t, f.a.ID, f.device); n != 1 {
				t.Errorf("the browser's counter holds %d failures, want the later submit's", n)
			}
			if _, flow, err := f.send(codeAt(t, key, f.w.now()).Reveal(), auth.Token{}); err != nil ||
				flow.Digest() == (auth.Digest{}) {
				t.Errorf("a later submit with a right code = %v, a flow %t; want a new flow", err,
					flow.Digest() != (auth.Digest{}))
			}
		})
	}
}
