// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"crypto/rand"
	"errors"
	"regexp"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/passkeytest"
)

// mailResetWorld is an address world with the reset's use case, which queues
// through the same outbox as the security log's notices.
type mailResetWorld struct {
	*addrWorld
	resets *app.Resets
}

// newMailResetWorld returns a reset world on a new store, mail on.
func newMailResetWorld(t *testing.T) *mailResetWorld {
	t.Helper()
	w := &mailResetWorld{addrWorld: newAddrWorld(t)}
	w.resets = newResets(t, w.signInWorld, w.passkeys, w.mailKeys)
	return w
}

// newResets returns the reset's use case of w, with passkeys and keys,
// mail on, queueing through w's outbox.
func newResets(t *testing.T, w *signInWorld, passkeys *app.Passkeys, keys app.MailKeys) *app.Resets {
	t.Helper()
	r, err := app.NewResets(app.ResetsDeps{
		MailOn: true, Store: w.s, Sessions: w.sessions, Credentials: w.creds, SignIn: w.signIn, Passkeys: passkeys,
		Log: w.log, Hasher: w.verifier, Keys: keys, Mail: w.mail.queue, Clock: w.now,
	})
	if err != nil {
		t.Fatalf("NewResets: %v", err)
	}
	return r
}

// resetForm returns the form that resets the link token's account's
// password to raw, with code as its second factor.
func resetForm(token, raw, code string) app.ResetForm {
	f := app.ResetForm{Token: token, Code: code}
	f.Password = raw
	return f
}

// link gives user a reset link, live from now for app.ResetLinkLife, as
// the dispatcher does when it sends the reset message, and returns its
// token.
func (w *mailResetWorld) link(t *testing.T, user auth.UserID) string {
	t.Helper()
	s, d := newLinkToken(t)
	exec(t, w.s, `INSERT INTO reset_tokens (user_id, token, made_at, expires_at) VALUES (?, ?, ?, ?)
		ON CONFLICT (user_id) DO UPDATE SET token = excluded.token, expires_at = excluded.expires_at`,
		user, d, ms(w.now()), ms(w.now().Add(app.ResetLinkLife)))
	return s
}

// finish ends the reset of token with code, failing the test on no
// error but a refusal.
func (w *mailResetWorld) finish(t *testing.T, token, code string) (app.ResetAnswer, error) {
	t.Helper()
	return w.resets.Finish(t.Context(), resetForm(token, newPhrase, code))
}

// mustReset ends the reset of token with code, failing the test unless
// the password is set.
func (w *mailResetWorld) mustReset(t *testing.T, what, token, code string) {
	t.Helper()
	ans, err := w.finish(t, token, code)
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
	if _, ok := ans.(*app.ResetDone); !ok {
		t.Fatalf("%s: %T, want *app.ResetDone", what, ans)
	}
}

// request asks for a reset of typed, failing the test on an error.
func (w *mailResetWorld) request(t *testing.T, typed string) {
	t.Helper()
	if err := w.resets.Request(t.Context(), typed); err != nil {
		t.Fatalf("Request(%q): %v", typed, err)
	}
}

// TestResetRequestDoesAlikeWork: a name no account has, an account with
// no address, one whose address waits unconfirmed, a passkey-only one, a
// disabled one and one that may reset each get nil, and each writes one
// mail window, at now; only the last queues the link's message.
func TestResetRequestDoesAlikeWork(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, typed string
		sends       bool
	}{
		{"unknown name", "nobody", false},
		{"unknown address", "nobody@example.org", false},
		{"no address", "nora", false},
		{"unconfirmed address", "una@example.org", false},
		{"passkey only", "cora@example.org", false},
		{"disabled", "dora", false},
		{"may reset, by name", "alice", true},
		{"may reset, by address", "Alice@Example.org", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newMailResetWorld(t)
			alice, _, _ := w.alice(t)
			w.giveAddress(t, alice.ID, "alice@example.org")
			nora := w.passwordAlone(t, "nora")
			w.totp(t, nora.ID)
			una := w.passwordAlone(t, "una")
			unaKey := w.totp(t, una.ID)
			w.mustChange(t, w.fresh(t, una), "una@example.org", typed(codeAt(t, unaKey, w.now()).Reveal()))
			cora := w.passkeyOnly(t, "cora")
			w.giveAddress(t, cora.ID, "cora@example.org")
			dora := w.account(t, "dora", account.RoleUser, account.StateDisabled)
			w.password(t, dora.ID, alicePhrase)
			w.totp(t, dora.ID)
			w.giveAddress(t, dora.ID, "dora@example.org")
			w.clearOutbox(t)
			exec(t, w.s, `DELETE FROM mail_windows`)

			w.request(t, tc.typed)
			var want []string
			if tc.sends {
				want = []string{"reset:" + itoa(int64(alice.ID)) + ":0"}
			}
			if got := w.outboxRows(t); !slices.Equal(got, want) {
				t.Errorf("outbox %q, want %q", got, want)
			}
			count := "0"
			if tc.sends {
				count = "1"
			}
			if got := w.windowRows(t); !slices.Equal(got, []string{"reset:" + count + ":" + itoa(ms(w.now()))}) {
				t.Errorf("windows %q, want one reset window, written now", got)
			}
			if got := w.verifier.calls.Load() + w.verifier.hashes.Load(); got != 0 {
				t.Errorf("a request hashed %d passwords, want none", got)
			}
		})
	}
}

// TestResetOncePer15Minutes: an account gets one reset message in 15
// minutes, whether asked by its name or its address; later requests are
// answered alike and send nothing, until the span has passed.
func TestResetOncePer15Minutes(t *testing.T) {
	t.Parallel()
	w := newMailResetWorld(t)
	alice, _, _ := w.alice(t)
	w.giveAddress(t, alice.ID, "alice@example.org")
	w.request(t, "alice")
	w.clock.set(w.now().Add(15*time.Minute - time.Millisecond))
	w.request(t, "alice@example.org")
	w.request(t, "alice")
	if got := w.kinds(t); !slices.Equal(got, []string{"reset"}) {
		t.Errorf("three requests within 15 minutes queued %q, want one reset", got)
	}
	w.clock.set(w.now().Add(time.Millisecond))
	w.request(t, "alice@example.org")
	if got := w.kinds(t); !slices.Equal(got, []string{"reset", "reset"}) {
		t.Errorf("a request 15 minutes after the first queued %q, want a second reset", got)
	}
}

// TestResetNeedsSecondFactor: the new password alone is refused, and
// counts a failure on the throttle, as a wrong code does; a code of the
// app sets it; so does a recovery code, which is spent, and records no
// recovery-code-used; a password the rules refuse takes no code. An
// account with a password, passkeys and no app signs with its own
// passkey; another account's passkey is refused.
func TestResetNeedsSecondFactor(t *testing.T) {
	t.Parallel()
	w := newMailResetWorld(t)
	alice, key, codes := w.alice(t)
	w.giveAddress(t, alice.ID, "alice@example.org")
	tok := w.link(t, alice.ID)
	if v, ok, err := w.resets.Check(t.Context(), tok); err != nil || !ok || v != (app.ResetView{
		Username: "alice", Ask: app.FactorCode,
	}) {
		t.Fatalf("Check = %+v, %t, %v; want alice, asked for a code", v, ok, err)
	}
	_, err := w.finish(t, tok, "")
	wantInvalid(t, err, app.FieldCurrentCode, app.Wrong)
	_, err = w.finish(t, tok, codeAt(t, key, w.now().Add(time.Hour)).Reveal())
	wantInvalid(t, err, app.FieldCurrentCode, app.Wrong)
	if n := w.failures(t, "alice"); n != 2 {
		t.Errorf("the throttle counts %d failures, want 2", n)
	}
	_, err = w.resets.Finish(t.Context(), resetForm(tok, "short", codeAt(t, key, w.now()).Reveal()))
	wantInvalid(t, err, app.FieldPassword, app.TooShort)
	w.mustReset(t, "the app's code", tok, codeAt(t, key, w.now()).Reveal())

	w.clock.set(w.now().Add(time.Minute))
	w.mustReset(t, "a recovery code", w.link(t, alice.ID), codes[0].Reveal())
	_, err = w.finish(t, w.link(t, alice.ID), codes[0].Reveal())
	wantInvalid(t, err, app.FieldCurrentCode, app.Wrong)
	if got := w.eventsOf(t, alice.ID); slices.Contains(got, "recovery-code-used") {
		t.Errorf("a recovery code spent at a reset recorded %q", got)
	}

	cora := w.passwordAlone(t, "cora")
	w.give(t, cora.ID)
	w.giveAddress(t, cora.ID, "cora@example.org")
	ctok := w.link(t, cora.ID)
	if v, ok, err := w.resets.Check(t.Context(), ctok); err != nil || !ok || v.Ask != app.FactorPasskey {
		t.Fatalf("Check of cora's link = %+v, %t, %v; want a passkey asked for", v, ok, err)
	}
	ceremony := func(authn *passkeytest.Authenticator, id []byte) app.ResetForm {
		t.Helper()
		opts, c, err := w.resets.PasskeyOptions(t.Context(), ctok, auth.Token{}, firefoxOnMac)
		resp, err := authn.Get(options(t, opts, err), id, passkeytest.Answer{})
		if err != nil {
			t.Fatal(err)
		}
		f := resetForm(ctok, newPhrase, "")
		f.Flow, f.Assertion = token(t, c.Value), string(resp)
		return f
	}
	stranger := passkeytest.New(httpsBase, rand.Reader)
	otto := w.account(t, "otto", account.RoleUser, account.StateActive)
	if _, err := w.passkeys.GivePasskey(t.Context(), otto.ID, stranger, "Laptop"); err != nil {
		t.Fatal(err)
	}
	_, err = w.resets.Finish(t.Context(), ceremony(stranger, stranger.Passkeys()[0].ID))
	wantInvalid(t, err, app.FieldPasskey, app.Wrong)
	ans, err := w.resets.Finish(t.Context(), ceremony(w.authn, nil))
	if _, done := ans.(*app.ResetDone); err != nil || !done {
		t.Errorf("cora's own passkey: %T, %v; want *app.ResetDone", ans, err)
	}
	if _, _, err := w.resets.PasskeyOptions(t.Context(), w.link(t, alice.ID), auth.Token{}, firefoxOnMac); !errors.As(err,
		new(*app.NotFoundError)) {
		t.Errorf("passkey options for an account asked for a code: %v, want *app.NotFoundError", err)
	}
}

// TestResetEndsEverything: a reset ends every session of the account,
// forgets every browser it signed in from, spends its link, and records
// password-reset, which raises method-changed and mails it.
func TestResetEndsEverything(t *testing.T) {
	t.Parallel()
	w := newMailResetWorld(t)
	alice, key, _ := w.alice(t)
	w.giveAddress(t, alice.ID, "alice@example.org")
	w.signedIn(t, alice)
	w.signedIn(t, alice)
	exec(t, w.s, `INSERT INTO device_cookies (token_hash, user_id, created_at, expires_at) VALUES (?, ?, 1, ?)`,
		make([]byte, 32), alice.ID, ms(w.now().Add(time.Hour)))
	tok := w.link(t, alice.ID)
	w.clearOutbox(t)
	w.mustReset(t, "the reset", tok, codeAt(t, key, w.now()).Reveal())
	for what, query := range map[string]string{
		"sessions": `SELECT count(*) FROM sessions WHERE user_id = ?`,
		"browsers": `SELECT count(*) FROM device_cookies WHERE user_id = ?`,
		"links":    `SELECT count(*) FROM reset_tokens WHERE user_id = ?`,
	} {
		if n := w.count(t, query, alice.ID); n != 0 {
			t.Errorf("%d %s of alice's left, want none", n, what)
		}
	}
	if got := w.eventsOf(t, alice.ID); !slices.Contains(got, "password-reset") {
		t.Errorf("events %q, want password-reset", got)
	}
	if n := w.count(t, `SELECT count(*) FROM notices WHERE user_id = ? AND kind = 'method-changed'`, alice.ID); n != 1 {
		t.Errorf("%d method-changed notices, want 1", n)
	}
	w.wantMail(t, "after the reset", alice.ID, "method-changed for method-changed")
	if _, ok, err := w.resets.Check(t.Context(), tok); err != nil || ok {
		t.Errorf("the spent link: %t, %v; want it gone", ok, err)
	}
	r := w.attempt(t, attemptOf("alice", newPhrase, firefoxOnMac))
	if _, ok := r.(*app.NeedSecondFactor); !ok {
		t.Errorf("the new password at sign-in: %T, want its second step", r)
	}
}

// resetLink is a reset link as the dispatcher writes it in its message.
var resetLink = regexp.MustCompile(`https://[^/\s]+/login/reset/([A-Za-z0-9_-]{43})`)

// TestResetTokenSingleUseAndExpiry: the link the dispatcher mails works
// once; a newer link replaces it; a link 30 minutes old works no more.
// Its page, read twice, changes nothing.
func TestResetTokenSingleUseAndExpiry(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	synctest.Test(t, func(t *testing.T) {
		w := newSignInWorldOn(t, s, time.Now, newCheapVerifier(t))
		passkeys, err := app.NewPasskeys(app.PasskeyDeps{
			Store: w.s, Credentials: w.creds, Flows: w.flows, Sessions: w.sessions, Log: w.log, Throttle: w.throttle,
			SignIn: w.signIn, Base: baseURL(t, httpsBase), Clock: w.now, Rand: rand.Reader, Ways: w.ways,
		})
		if err != nil {
			t.Fatal(err)
		}
		keys, err := app.LoadMailKeys(t.Context(), w.s, w.keys, rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		resets := newResets(t, w, passkeys, keys)
		alice, key, _ := w.alice(t)
		w.mail.address(t, alice.ID, "alice@example.org")
		f := &fakeRelay{}
		wk := w.mail.worker(t, f, "relay.example", 465)
		mailed := func(what string) string {
			t.Helper()
			if err := resets.Request(t.Context(), "alice"); err != nil {
				t.Fatalf("%s: Request: %v", what, err)
			}
			if err := dispatch(t, wk); err != nil {
				t.Fatalf("%s: Work: %v", what, err)
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			if len(f.sent) == 0 {
				t.Fatalf("%s: nothing was sent", what)
			}
			m := resetLink.FindStringSubmatch(f.sent[len(f.sent)-1].Flowed)
			if m == nil {
				t.Fatalf("%s: no reset link in %q", what, f.sent[len(f.sent)-1].Flowed)
			}
			return m[1]
		}
		works := func(what, tok string, want bool) {
			t.Helper()
			if _, ok, err := resets.Check(t.Context(), tok); err != nil || ok != want {
				t.Errorf("%s: Check = %t, %v; want %t", what, ok, err, want)
			}
		}
		finish := func(tok string) app.ResetAnswer {
			t.Helper()
			ans, err := resets.Finish(t.Context(), resetForm(tok, newPhrase, codeAt(t, key, time.Now()).Reveal()))
			if err != nil {
				t.Fatalf("Finish: %v", err)
			}
			return ans
		}

		first := mailed("the first request")
		works("the first link", first, true)
		works("the first link, again", first, true)
		time.Sleep(15 * time.Minute)
		second := mailed("a request 15 minutes on")
		works("the first link, replaced", first, false)
		if _, gone := finish(first).(*app.ResetGone); !gone {
			t.Error("the replaced link set the password")
		}
		works("the newer link", second, true)
		if _, done := finish(second).(*app.ResetDone); !done {
			t.Fatal("the newer link did not set the password")
		}
		works("the spent link", second, false)
		time.Sleep(time.Minute)
		if _, gone := finish(second).(*app.ResetGone); !gone {
			t.Error("the spent link set the password again")
		}

		time.Sleep(15 * time.Minute)
		late := mailed("a request 31 minutes on")
		time.Sleep(app.ResetLinkLife - time.Millisecond)
		works("a link a millisecond short of 30 minutes", late, true)
		time.Sleep(time.Minute)
		works("a link 31 minutes old", late, false)
		if _, gone := finish(late).(*app.ResetGone); !gone {
			t.Error("a link 31 minutes old set the password")
		}
	})
}

// TestResetsMailOff: with mail off a request is *app.NotFoundError, and no
// link works.
func TestResetsMailOff(t *testing.T) {
	t.Parallel()
	w := newMailResetWorld(t)
	off, err := app.NewResets(app.ResetsDeps{Store: w.s})
	if err != nil {
		t.Fatalf("NewResets with mail off: %v", err)
	}
	alice, key, _ := w.alice(t)
	tok := w.link(t, alice.ID)
	if err := off.Request(t.Context(), "alice"); !errors.As(err, new(*app.NotFoundError)) {
		t.Errorf("Request with mail off: %v, want *app.NotFoundError", err)
	}
	if _, ok, err := off.Check(t.Context(), tok); err != nil || ok {
		t.Errorf("Check with mail off: %t, %v", ok, err)
	}
	ans, err := off.Finish(t.Context(), resetForm(tok, newPhrase, codeAt(t, key, w.now()).Reveal()))
	if _, gone := ans.(*app.ResetGone); err != nil || !gone {
		t.Errorf("Finish with mail off: %T, %v; want *app.ResetGone", ans, err)
	}
}
