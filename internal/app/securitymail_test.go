// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/auth"
	"github.com/divbast/pisati/internal/core/mail"
	"github.com/divbast/pisati/internal/passkeytest"
	"github.com/divbast/pisati/internal/relay/relaytest"
)

// firefoxOnLinux is the browser the dispatched alert names.
var firefoxOnLinux = auth.Agent{Browser: auth.BrowserFirefox, System: auth.SystemLinux}

// address gives the account user address as its confirmed address.
func (w *mailWorld) address(t *testing.T, user auth.UserID, address string) {
	t.Helper()
	w.exec(t, `INSERT INTO account_addresses (user_id, address, lookup, confirmed_at) VALUES (?, ?, ?, 1)`, user,
		w.seal(t, address, app.AccountAddressField(), int64(user)), lookup(t))
}

// mailOf returns the messages waiting in the outbox for user, oldest
// first, each as its kind, then its detail, if any, then "for" and the
// kind of the notice it names, if any.
func (w *signInWorld) mailOf(t *testing.T, user auth.UserID) []string {
	t.Helper()
	rows, err := w.s.DB().QueryContext(t.Context(), `SELECT o.kind || coalesce(' ' || nullif(o.detail, ''), '') ||
		coalesce(' for ' || n.kind, '') FROM mail_outbox o LEFT JOIN notices n ON n.id = o.notice_id
		WHERE o.user_id = ? ORDER BY o.id`, user)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			t.Error(err)
		}
	}()
	var out []string
	for rows.Next() {
		var m string
		if err := rows.Scan(&m); err != nil {
			t.Fatal(err)
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// wantMail fails the test unless the outbox holds exactly want for user,
// in order, as mailOf spells them.
func (w *signInWorld) wantMail(t *testing.T, what string, user auth.UserID, want ...string) {
	t.Helper()
	if got := w.mailOf(t, user); !slices.Equal(got, want) {
		t.Errorf("%s: the outbox holds %q, want %q", what, got, want)
	}
}

// signInByTOTP signs name in with alicePhrase and key's code from agent,
// with device, a minute after the clock's time, failing the test unless
// it signs in.
func (w *signInWorld) signInByTOTP(t *testing.T, name string, key auth.TOTPKey, agent auth.Agent,
	device app.DeviceCookie,
) *app.SignedIn {
	t.Helper()
	w.clock.set(w.now().Add(time.Minute))
	tok := w.toSecondStep(t, name, auth.Token{})
	r := w.secondWith(t, app.CodeAttempt{Flow: tok, Code: w.totpCode(t, key), Agent: agent, Device: device})
	in, ok := r.(*app.SignedIn)
	if !ok {
		t.Fatalf("the sign-in of %s from %v = %T, want *app.SignedIn", name, agent, r)
	}
	return in
}

// record records e in user's security log, in a transaction of its own.
func (w *signInWorld) record(t *testing.T, user auth.UserID, e app.Event) {
	t.Helper()
	if err := w.log.Record(t.Context(), user, e); err != nil {
		t.Fatalf("Record(%s): %v", e.Kind, err)
	}
}

// TestEveryNoticeMails: each notice that mails queues one message of its
// kind, naming the notice, in the transaction that raises it, and due at
// once; the notice of a changed address queues none.
func TestEveryNoticeMails(t *testing.T) {
	t.Parallel()
	w := newSignInWorld(t)
	alice, key, _ := w.alice(t)
	w.mail.address(t, alice.ID, "alice@example.org")
	w.signInByTOTP(t, "alice", key, firefoxOnMac, app.DeviceCookie{})
	w.wantMail(t, "the first sign-in ever", alice.ID)

	w.signInByTOTP(t, "alice", key, safariOnIOS, app.DeviceCookie{})
	want := []string{"new-browser for new-browser"}
	w.wantMail(t, "a new browser", alice.ID, want...)

	w.record(t, alice.ID, app.Event{Kind: app.EventRecoveryCodeUsed, Actor: app.ActorAccount, Agent: safariOnIOS})
	want = append(want, "recovery-used for recovery")
	w.wantMail(t, "a recovery code used", alice.ID, want...)

	w.record(t, alice.ID, app.Event{Kind: app.EventPasswordChanged, Actor: app.ActorAccount, Agent: safariOnIOS})
	want = append(want, "method-changed for method-changed")
	w.wantMail(t, "a method changed", alice.ID, want...)

	w.record(t, alice.ID, app.Event{Kind: app.EventAddressAdded, Actor: app.ActorAccount, Agent: safariOnIOS})
	if got := w.noticesOf(t, alice.ID); !slices.Contains(got, "address-changed") {
		t.Fatalf("the address added raised %q, want an address-changed notice among them", got)
	}
	w.wantMail(t, "an address added", alice.ID, want...)

	tok := w.toSecondStep(t, "alice", auth.Token{})
	for range app.SecondStepTries {
		w.second(t, tok, w.wrongCode(t), safariOnIOS)
	}
	want = append(want, "second-step-failed for second-step-failed")
	w.wantMail(t, "a second step's tries used up", alice.ID, want...)
	if n := count(t, w.s, `SELECT count(*) FROM mail_outbox WHERE next_at <> created_at`); n != 0 {
		t.Errorf("%d messages wait to be sent later, want every one due at once", n)
	}
}

// TestNewBrowserAlert: a sign-in from a browser with no device cookie of
// the account mails one alert, by a password and a code, a passkey, or
// the provider; the account's first sign-in ever and a browser it knows
// mail none.
func TestNewBrowserAlert(t *testing.T) {
	t.Parallel()
	alert := []string{"new-browser for new-browser"}
	t.Run("password and code", func(t *testing.T) {
		t.Parallel()
		w := newSignInWorld(t)
		alice, key, _ := w.alice(t)
		w.mail.address(t, alice.ID, "alice@example.org")
		w.signInByTOTP(t, "alice", key, firefoxOnMac, app.DeviceCookie{})
		w.wantMail(t, "the first sign-in ever", alice.ID)
		in := w.signInByTOTP(t, "alice", key, safariOnIOS, app.DeviceCookie{})
		w.wantMail(t, "a new browser", alice.ID, alert...)
		w.signInByTOTP(t, "alice", key, safariOnIOS, w.wantDevice(t, in.Device, alice.ID))
		w.wantMail(t, "a browser the account knows", alice.ID, alert...)
	})
	t.Run("passkey", func(t *testing.T) {
		t.Parallel()
		w := newPasskeyWorld(t)
		otto := w.passkeyOnly(t, "otto")
		w.mail.address(t, otto.ID, "otto@example.org")
		w.signInByPasskey(t, passkeytest.Answer{})
		w.wantMail(t, "the first sign-in ever", otto.ID)
		w.clock.set(w.now().Add(time.Minute))
		w.signInByPasskey(t, passkeytest.Answer{})
		w.wantMail(t, "a new browser", otto.ID, alert...)
	})
	t.Run("provider", func(t *testing.T) {
		t.Parallel()
		w := newOIDCWorld(t, nil)
		w.mode(t, account.SignupOpen)
		sess, _ := w.signedIn(t, w.providerSignIn(t, map[string]any{"amr": []string{trustMFA}, "preferred_username": "wes"}))
		wes := sess.Account().ID
		w.mail.address(t, wes, "wes@example.org")
		w.wantMail(t, "the first sign-in ever", wes)
		w.signedIn(t, w.providerSignIn(t, map[string]any{"amr": []string{trustMFA}}))
		w.wantMail(t, "a new browser", wes, alert...)
	})
}

// TestAdminResetMails: the operator's reset at once mails the account,
// naming what it reset; a reset that waits for its link mails nothing
// when issued or used, and the set-up that follows mails its own change.
func TestAdminResetMails(t *testing.T) {
	t.Parallel()
	for _, k := range []app.ResetKind{app.ResetPassword, app.ResetMethods} {
		t.Run(k.String()+" at once", func(t *testing.T) {
			t.Parallel()
			w := newResetWorld(t)
			w.mail.address(t, w.rae.ID, "rae@example.org")
			w.resetAtOnce(t, "rae", k)
			w.wantMail(t, "a reset at once", w.rae.ID, "second-step-failed for second-step-failed", "admin-reset "+k.String())
		})
	}
	t.Run("when the link is used", func(t *testing.T) {
		t.Parallel()
		w := newResetWorld(t)
		w.mail.address(t, w.rae.ID, "rae@example.org")
		link := w.reset(t, "rae", app.ResetPassword)
		w.wantMail(t, "a reset issued", w.rae.ID)
		used := w.use(t, link)
		ended := "second-step-failed for second-step-failed"
		w.wantMail(t, "a reset's link used", w.rae.ID, ended)
		if _, err := w.enrol.SetPassword(t.Context(), w.session(t, used.Session.Value), newPhrase, newPhrase); err != nil {
			t.Fatalf("SetPassword: %v", err)
		}
		w.wantMail(t, "the new password set", w.rae.ID, ended, "method-changed for method-changed")
	})
}

// TestNoAddressNoMail: an account with no address raises its notices,
// and is reset at once, but nothing is queued for it.
func TestNoAddressNoMail(t *testing.T) {
	t.Parallel()
	w := newSignInWorld(t)
	alice, key, _ := w.alice(t)
	w.signInByTOTP(t, "alice", key, firefoxOnMac, app.DeviceCookie{})
	w.signInByTOTP(t, "alice", key, safariOnIOS, app.DeviceCookie{})
	w.record(t, alice.ID, app.Event{Kind: app.EventRecoveryCodeUsed, Actor: app.ActorAccount, Agent: safariOnIOS})
	w.toSecondStep(t, "alice", auth.Token{})
	if _, _, err := w.accounts.Reset(t.Context(), app.ActorOperatorCLI, username(t, "alice"), app.ResetPassword,
		app.ResetAtOnce); err != nil {
		t.Fatalf("Reset: %v", err)
	}
	if got := w.noticesOf(t, alice.ID); len(got) < 3 {
		t.Fatalf("alice's notices are %q, want a new browser's, a recovery code's and a second step's", got)
	}
	if n := w.mail.outbox(t); n != 0 {
		t.Errorf("%d messages wait for an account with no address, want none", n)
	}
}

// TestDisabledGetsSecurityOnly: an account turned off still gets its
// security mail, but no reset link.
func TestDisabledGetsSecurityOnly(t *testing.T) {
	t.Parallel()
	w := newSignInWorld(t)
	alice, _, _ := w.alice(t)
	w.mail.address(t, alice.ID, "alice@example.org")
	w.toSecondStep(t, "alice", auth.Token{})
	if err := w.accounts.Disable(t.Context(), app.ActorOperatorCLI, username(t, "alice")); err != nil {
		t.Fatalf("Disable: %v", err)
	}
	alert := "second-step-failed for second-step-failed"
	w.wantMail(t, "alice turned off, her second step ended", alice.ID, alert)
	w.mail.put(t, app.OutboxMessage{Kind: mail.KindReset, User: alice.ID})
	w.wantMail(t, "a reset link for alice, turned off", alice.ID, alert)
}

// TestDispatchedAlertNamesBrowser: the alert a sign-in from a new browser
// queues reaches the relay naming the browser and its system, with the
// links to the account's sign-in and security page.
func TestDispatchedAlertNamesBrowser(t *testing.T) {
	t.Parallel()
	w := newSignInWorld(t)
	alice, key, _ := w.alice(t)
	w.mail.address(t, alice.ID, "alice@example.org")
	w.signInByTOTP(t, "alice", key, firefoxOnMac, app.DeviceCookie{})
	w.signInByTOTP(t, "alice", key, firefoxOnLinux, app.DeviceCookie{})
	srv, r := startTestRelay(t, relaytest.Config{}, mailRelaySeed)
	if err := dispatch(t, w.mail.worker(t, r, srv.Host, srv.Port)); err != nil {
		t.Fatalf("Work: %v", err)
	}
	msgs := srv.Messages()
	if len(msgs) != 1 {
		t.Fatalf("the relay got %d messages, want the alert", len(msgs))
	}
	_, text := readable(t, msgs[0].Raw)
	text = strings.ReplaceAll(text, "\r\n", "\n")
	for _, want := range []string{
		"Firefox on Linux", "change your password:\n" + httpsBase + "/account\n",
		"Your security log:\n" + httpsBase + "/account\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the alert does not hold %q:\n%s", want, text)
		}
	}
}

// TestSecondStepFailedWaitsOutTheFlow: the message of a second step that a
// new flow replaced in its browser waits until that flow, or the one it
// passes the notice on to, has expired: a sign-in there withdraws the
// notice first, and nothing is sent; left alone, it is sent once after.
func TestSecondStepFailedWaitsOutTheFlow(t *testing.T) {
	t.Parallel()
	for _, signsIn := range []bool{true, false} {
		name := "left alone"
		if signsIn {
			name = "signed in after"
		}
		t.Run(name, func(t *testing.T) {
			s, _ := newStore(t)
			synctest.Test(t, func(t *testing.T) {
				w := newSignInWorldOn(t, s, time.Now, newCheapVerifier(t))
				alice, key, _ := w.alice(t)
				w.mail.address(t, alice.ID, "alice@example.org")
				bob := w.account(t, "bob", account.RoleUser, account.StateActive)
				w.password(t, bob.ID, alicePhrase)
				w.totp(t, bob.ID)
				f := &fakeRelay{}
				wk := w.mail.worker(t, f, "relay.example", 465)
				send := func(what string, want int) {
					t.Helper()
					if err := dispatch(t, wk); err != nil {
						t.Fatalf("%s: Work: %v", what, err)
					}
					if got := f.sentTo(); len(got) != want {
						t.Errorf("%s: the relay was given %q, want %d messages", what, got, want)
					}
				}

				step := w.toSecondStep(t, "alice", auth.Token{})
				time.Sleep(time.Second)
				bobs := w.toSecondStep(t, "bob", step)
				w.wantMail(t, "alice's step replaced by bob's", alice.ID, "second-step-failed for second-step-failed")
				send("at once", 0)
				if !signsIn {
					time.Sleep(app.SecondStepLifetime - time.Millisecond)
					send("just before bob's step expires", 0)
					time.Sleep(time.Millisecond)
					send("once bob's step has expired", 1)
					return
				}
				time.Sleep(4 * time.Minute)
				tok := w.toSecondStep(t, "alice", bobs)
				time.Sleep(2 * time.Minute)
				send("past bob's step's expiry, the notice passed on", 0)
				w.wantSignedIn(t, w.second(t, tok, w.totpCode(t, key), firefoxOnMac), alice.ID, auth.MethodPasswordTOTP,
					account.ScopeFull)
				w.wantMail(t, "alice signed in in that browser", alice.ID)
				time.Sleep(app.SecondStepLifetime)
				send("after every flow's expiry", 0)
			})
		})
	}
}
