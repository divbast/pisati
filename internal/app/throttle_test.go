// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"bytes"
	"crypto/rand"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/config"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/auth"
	"github.com/divbast/pisati/internal/store"
	"github.com/divbast/pisati/internal/throttle"
)

// wrongPhrase is a password of the right form that no test account has.
const wrongPhrase = "wrong horse battery staple"

// aYear is the device cookie's Max-Age: 365 days, in seconds.
const aYear = 365 * 24 * 60 * 60

// wantDevice fails the test unless c is a device cookie, set as every one
// is, whose token's SHA-256 alone names a live row of user's, and returns
// the token.
func (w *signInWorld) wantDevice(t *testing.T, c http.Cookie, user auth.UserID) auth.Token {
	t.Helper()
	if c.Name != "__Host-pisati-device" || c.MaxAge != aYear || !c.HttpOnly || !c.Secure ||
		c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.Domain != "" {
		t.Errorf("the device cookie is %s, Max-Age %d, HttpOnly %t, Secure %t, SameSite %v, Path %q, Domain %q; want "+
			"__Host-pisati-device for a year, HttpOnly, Secure, Lax, at / and on no domain", c.Name, c.MaxAge, c.HttpOnly,
			c.Secure, c.SameSite, c.Path, c.Domain)
	}
	tok := token(t, c.Value)
	d := tok.Digest()
	if n := count(t, w.s, `SELECT count(*) FROM device_cookies WHERE token_hash = ? AND user_id = ? AND expires_at > ?`,
		d[:], user, ms(w.now())); n != 1 {
		t.Errorf("%d live rows of the account %d hold the device cookie's SHA-256, want 1", n, user)
	}
	return tok
}

// passwordAlone makes the active user name, whom a password alone signs
// in, as the relaxed rule allows, and returns the account.
func (w *signInWorld) passwordAlone(t *testing.T, name string) account.Account {
	t.Helper()
	w.rule(t, account.MFARelaxed)
	a := w.account(t, name, account.RoleUser, account.StateActive)
	w.password(t, a.ID, alicePhrase)
	return a
}

// from returns the password step of name, typed, from the browser whose
// device cookie holds device, the zero Token for none.
func from(name, typed string, device auth.Token) app.PasswordAttempt {
	a := attemptOf(name, typed, firefoxOnMac)
	a.Device = device
	return a
}

// browser signs name in with alicePhrase from a browser with no device
// cookie, failing the test unless it signs in, and returns the device
// cookie's token the browser then holds.
func (w *signInWorld) browser(t *testing.T, name string, user auth.UserID) auth.Token {
	t.Helper()
	in, ok := w.attempt(t, from(name, alicePhrase, auth.Token{})).(*app.SignedIn)
	if !ok {
		t.Fatalf("%s did not sign in from a new browser", name)
	}
	return w.wantDevice(t, in.Device, user)
}

// strangerFails counts n failed sign-ins at the account user from
// browsers with no device cookie, as a stranger guessing at it causes,
// failing the test on an error.
func (w *signInWorld) strangerFails(t *testing.T, user auth.UserID, n int) {
	t.Helper()
	for range n {
		if err := w.throttle.Fail(t.Context(), app.KnownAccount(user), auth.Token{}); err != nil {
			t.Fatalf("Fail: %v", err)
		}
	}
}

// failuresOf returns the failures the account user's own counter holds.
func (w *signInWorld) failuresOf(t *testing.T, user auth.UserID) int {
	t.Helper()
	return count(t, w.s, `SELECT coalesce(sum(failures), 0) FROM account_failures WHERE user_id = ?`, user)
}

// deviceFailuresOf returns the failures the counter of the browser that
// holds device keeps at the account user.
func (w *signInWorld) deviceFailuresOf(t *testing.T, user auth.UserID, device auth.Token) int {
	t.Helper()
	d := device.Digest()
	return count(t, w.s, `SELECT coalesce(sum(failures), 0) FROM device_cookies WHERE token_hash = ? AND user_id = ?`,
		d[:], user)
}

// wantResult fails the test unless r is want, as sameResult compares
// them.
func wantResult(t *testing.T, what string, r, want app.Result) {
	t.Helper()
	if !sameResult(r, want) {
		t.Errorf("%s = %#v, want %#v", what, r, want)
	}
}

func TestDefaultThrottleOptions(t *testing.T) {
	o := app.DefaultThrottleOptions()
	if o.Account != throttle.SubjectPolicy() || o.Device != throttle.DevicePolicy() || o.UnknownNames != 65536 {
		t.Errorf("DefaultThrottleOptions() = %+v, want the subject's and the device's policies, and 65,536 names", o)
	}
	if app.DeviceLifetime != 365*24*time.Hour || app.DevicesPerAccount != 50 {
		t.Errorf("a device cookie lives %v, and an account keeps %d; want 365 days and 50", app.DeviceLifetime,
			app.DevicesPerAccount)
	}
}

// TestAccountThrottleAfterFive: the first five failures are free, so the
// sixth wrong password is judged too; after it, the seventh attempt waits
// 2 s, and costs no hash, even with the right password.
func TestAccountThrottleAfterFive(t *testing.T) {
	w := newSignInWorld(t)
	w.alice(t)
	for i := range 6 {
		wantResult(t, "wrong password number "+strconv.Itoa(i+1), w.attempt(t, from("alice", wrongPhrase, auth.Token{})),
			&app.WrongCredentials{})
	}
	calls := w.verifier.calls.Load()
	wantResult(t, "the seventh attempt", w.attempt(t, from("alice", alicePhrase, auth.Token{})),
		&app.Throttled{RetryAfter: 2 * time.Second})
	if n := w.verifier.calls.Load() - calls; n != 0 {
		t.Errorf("the throttled attempt verified %d passwords, want none", n)
	}
	if n := w.failuresOf(t, w.accountOf(t, "alice")); n != 6 {
		t.Errorf("alice's counter holds %d failures, want 6: a throttled attempt counts none", n)
	}
}

// accountOf returns the ID of the account name.
func (w *signInWorld) accountOf(t *testing.T, name string) auth.UserID {
	t.Helper()
	a, ok, err := w.accounts.Find(t.Context(), username(t, name))
	if err != nil || !ok {
		t.Fatalf("Find(%s) = %t, %v", name, ok, err)
	}
	return a.ID
}

// throttledWaits fails name's sign-in six times, then, n times over, asks
// again and records the wait it is given, waits it out on the world's
// clock, and fails once more.
func (w *signInWorld) throttledWaits(t *testing.T, name string, n int, sleep func(time.Duration)) []time.Duration {
	t.Helper()
	for range 6 {
		wantResult(t, name+"'s free failure", w.attempt(t, from(name, wrongPhrase, auth.Token{})), &app.WrongCredentials{})
	}
	var waits []time.Duration
	for range n {
		r, ok := w.attempt(t, from(name, wrongPhrase, auth.Token{})).(*app.Throttled)
		if !ok {
			t.Fatalf("%s was not throttled after %d waits", name, len(waits))
		}
		waits = append(waits, r.RetryAfter)
		sleep(r.RetryAfter)
		wantResult(t, name+"'s attempt once its wait passed", w.attempt(t, from(name, wrongPhrase, auth.Token{})),
			&app.WrongCredentials{})
	}
	return waits
}

// growingWaits are the waits after the free failures: 2 s, doubling with
// each further failure, up to 5 minutes.
var growingWaits = []time.Duration{
	2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 32 * time.Second, 64 * time.Second,
	128 * time.Second, 256 * time.Second, 5 * time.Minute, 5 * time.Minute,
}

func TestThrottleGrowsAndCaps(t *testing.T) {
	inBubble(t, func(t *testing.T, s *store.Store) {
		w := newSignInWorldOn(t, s, time.Now, newCheapVerifier(t))
		w.alice(t)
		if got := w.throttledWaits(t, "alice", len(growingWaits), time.Sleep); !slicesEqual(got, growingWaits) {
			t.Errorf("the waits = %v, want %v", got, growingWaits)
		}
	})
}

func slicesEqual(a, b []time.Duration) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestUnknownNameSameWaits: a name no account has waits as an account
// does, and the names kept in memory are bounded: of ten times as many as
// the table holds, the oldest are forgotten, while an account's counter,
// in the database, stays.
func TestUnknownNameSameWaits(t *testing.T) {
	w := newSignInWorld(t)
	w.alice(t)
	sleep := func(d time.Duration) { w.clock.set(w.now().Add(d)) }
	known := w.throttledWaits(t, "alice", len(growingWaits), sleep)
	unknown := w.throttledWaits(t, "zoe", len(growingWaits), sleep)
	if !slicesEqual(known, growingWaits) || !slicesEqual(unknown, known) {
		t.Errorf("the unknown name's waits = %v, and the account's %v; want both %v", unknown, known, growingWaits)
	}
	// Spellings that sign-in reads as one name share its counter.
	if _, admitted, err := w.throttle.Check(t.Context(), app.UnknownName(" ZOE\t"), auth.Token{}); err != nil || admitted {
		t.Errorf("Check(\" ZOE\\t\") = %t, %v; want zoe's wait", admitted, err)
	}

	alice := w.accountOf(t, "alice")
	for i := range 10 * throttle.DefaultTableSize {
		w.strangerFailsName(t, "someone "+strconv.Itoa(i))
	}
	if _, admitted, err := w.throttle.Check(t.Context(), app.UnknownName("zoe"), auth.Token{}); err != nil || !admitted {
		t.Errorf("after %d other names, zoe's counter = %t, %v; want it forgotten", 10*throttle.DefaultTableSize,
			admitted, err)
	}
	// Each of alice's 16 failures is still counted: her wait has passed
	// meanwhile, on the clock zoe's waits moved, but the database forgets
	// nothing for the names in memory.
	if n := w.failuresOf(t, alice); n != 6+len(growingWaits) {
		t.Errorf("after as many names, alice's counter holds %d failures, want %d", n, 6+len(growingWaits))
	}
}

// strangerFailsName counts one failed sign-in of name, which no account
// has, failing the test on an error.
func (w *signInWorld) strangerFailsName(t *testing.T, name string) {
	t.Helper()
	if err := w.throttle.Fail(t.Context(), app.UnknownName(name), auth.Token{}); err != nil {
		t.Fatalf("Fail(%s): %v", name, err)
	}
}

// TestDeviceCookieExempts: a browser that has signed in to an account
// before is not slowed by a stranger's failures there, and is judged by
// its own counter: 10 failures free, so after 11 the next attempt waits.
func TestDeviceCookieExempts(t *testing.T) {
	w := newSignInWorld(t)
	alice := w.passwordAlone(t, "alice")
	mine := w.browser(t, "alice", alice.ID)

	w.strangerFails(t, alice.ID, 50)
	wantResult(t, "a stranger's browser", w.attempt(t, from("alice", alicePhrase, auth.Token{})),
		&app.Throttled{RetryAfter: 5 * time.Minute})
	w.wantSignedIn(t, w.attempt(t, from("alice", alicePhrase, mine)), alice.ID, auth.MethodPassword, account.ScopeFull)

	for i := range 11 {
		wantResult(t, "alice's own wrong password number "+strconv.Itoa(i+1), w.attempt(t, from("alice", wrongPhrase, mine)),
			&app.WrongCredentials{})
	}
	wantResult(t, "alice's own twelfth attempt", w.attempt(t, from("alice", alicePhrase, mine)),
		&app.Throttled{RetryAfter: 2 * time.Second})
	if a, d := w.failuresOf(t, alice.ID), w.deviceFailuresOf(t, alice.ID, mine); a != 50 || d != 11 {
		t.Errorf("alice's counter holds %d failures, and her browser's %d; want 50 and 11", a, d)
	}
}

func TestDeviceCookieIssued(t *testing.T) {
	w := newSignInWorld(t)
	alice := w.passwordAlone(t, "alice")
	in, ok := w.attempt(t, from("alice", alicePhrase, auth.Token{})).(*app.SignedIn)
	if !ok {
		t.Fatal("alice did not sign in")
	}
	tok := w.wantDevice(t, in.Device, alice.ID)
	if len(in.Device.Value) != 43 {
		t.Errorf("the device cookie holds %d characters, want a token's 43", len(in.Device.Value))
	}
	d := tok.Digest()
	created := ms(w.now())
	if n := count(t, w.s, `SELECT count(*) FROM device_cookies WHERE token_hash = ? AND user_id = ? AND failures = 0
		AND last_failed_at IS NULL AND created_at = ? AND expires_at = ?`, d[:], alice.ID, created,
		ms(w.now().Add(app.DeviceLifetime))); n != 1 {
		t.Errorf("%d rows of alice's new browser, made now and living a year, want 1", n)
	}
	// The token itself is kept nowhere: only its SHA-256.
	if n := count(t, w.s, `SELECT count(*) FROM device_cookies WHERE token_hash = ? OR instr(token_hash, ?) > 0`,
		[]byte(in.Device.Value), []byte(in.Device.Value)); n != 0 {
		t.Errorf("%d rows hold the device cookie's value, want none", n)
	}

	// A sign-in later from the same browser keeps its token, and renews
	// its row for a year from then.
	w.clock.set(w.now().Add(24 * time.Hour))
	again, ok := w.attempt(t, from("alice", alicePhrase, tok)).(*app.SignedIn)
	if !ok || again.Device.Value != in.Device.Value {
		t.Fatalf("the browser's next sign-in set the device cookie %t, the same %t; want the same token",
			ok, again != nil && again.Device.Value == in.Device.Value)
	}
	if n := count(t, w.s, `SELECT count(*) FROM device_cookies WHERE user_id = ? AND created_at = ? AND expires_at = ?`,
		alice.ID, created, ms(w.now().Add(app.DeviceLifetime))); n != 1 {
		t.Errorf("%d rows of alice's browser renewed a year from its last sign-in, want 1 in all", n)
	}

	// Over plain http on localhost, the cookie has no prefix and is not
	// Secure.
	local, err := app.NewThrottle(w.s, baseURL(t, localBase), w.now, rand.Reader, app.DefaultThrottleOptions())
	if err != nil {
		t.Fatal(err)
	}
	c, err := local.Succeed(t.Context(), alice.ID, auth.Token{})
	if err != nil || c.Name != "pisati-device" || c.Secure || !c.HttpOnly || c.MaxAge != aYear {
		t.Errorf("over http, Succeed = %s, Secure %t, HttpOnly %t, Max-Age %d, %v; want pisati-device, not Secure",
			c.Name, c.Secure, c.HttpOnly, c.MaxAge, err)
	}
	if local.CookieName() != "pisati-device" || w.throttle.CookieName() != "__Host-pisati-device" {
		t.Errorf("CookieName = %q over http and %q over https", local.CookieName(), w.throttle.CookieName())
	}
}

// TestExpiredDeviceIsNone: a browser whose row has expired is judged by
// the account's counter, as one that never signed in; its next sign-in
// makes its row again, as new.
func TestExpiredDeviceIsNone(t *testing.T) {
	w := newSignInWorld(t)
	alice := w.passwordAlone(t, "alice")
	mine := w.browser(t, "alice", alice.ID)
	w.clock.set(w.now().Add(app.DeviceLifetime))
	w.strangerFails(t, alice.ID, 50)
	wantResult(t, "the browser whose row has expired", w.attempt(t, from("alice", alicePhrase, mine)),
		&app.Throttled{RetryAfter: 5 * time.Minute})
	w.clock.set(w.now().Add(5 * time.Minute))
	w.wantSignedIn(t, w.attempt(t, from("alice", alicePhrase, mine)), alice.ID, auth.MethodPassword, account.ScopeFull)
	d := mine.Digest()
	if n := count(t, w.s, `SELECT count(*) FROM device_cookies WHERE token_hash = ? AND user_id = ? AND created_at = ?`,
		d[:], alice.ID, ms(w.now())); n != 1 {
		t.Errorf("%d rows of the browser made again now, want 1", n)
	}
}

// TestNoDeviceWithoutASession: an account whose state admits it to no
// session gets no device cookie either, and its counter is not reset.
func TestNoDeviceWithoutASession(t *testing.T) {
	for _, st := range []account.State{account.StatePending, account.StateDisabled} {
		t.Run(st.String(), func(t *testing.T) {
			w := newSignInWorld(t)
			w.rule(t, account.MFARelaxed)
			a := w.account(t, "alice", account.RoleUser, st)
			w.password(t, a.ID, alicePhrase)
			w.strangerFails(t, a.ID, 3)
			r := w.attempt(t, from("alice", alicePhrase, auth.Token{}))
			if _, in := r.(*app.SignedIn); in {
				t.Fatalf("a %s account signed in", st)
			}
			if n := count(t, w.s, `SELECT count(*) FROM device_cookies`); n != 0 {
				t.Errorf("%d rows of browsers after a %s account's password, want none", n, st)
			}
			if n := w.failuresOf(t, a.ID); n != 3 {
				t.Errorf("a %s account's counter holds %d failures after its password, want 3", st, n)
			}
		})
	}
}

// TestConcurrentFailuresCount: failures at once at one account each
// count, as each counts in a write transaction of its own.
func TestConcurrentFailuresCount(t *testing.T) {
	w := newSignInWorld(t)
	alice := w.passwordAlone(t, "alice")
	const n = 16
	var wg sync.WaitGroup
	for range n {
		wg.Go(func() {
			if err := w.throttle.Fail(t.Context(), app.KnownAccount(alice.ID), auth.Token{}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if got := w.failuresOf(t, alice.ID); got != n {
		t.Errorf("after %d failures at once, alice's counter holds %d", n, got)
	}
}

// TestDeviceCookieOtherAccount: a browser's row at one account gives it
// nothing at another; once it signs in there too, its one token has a
// row at each, and it is not slowed at either.
func TestDeviceCookieOtherAccount(t *testing.T) {
	w := newSignInWorld(t)
	alice := w.passwordAlone(t, "alice")
	bob := w.account(t, "bob", account.RoleUser, account.StateActive)
	w.password(t, bob.ID, alicePhrase)
	bobs := w.browser(t, "bob", bob.ID)

	w.strangerFails(t, alice.ID, 50)
	wantResult(t, "bob's browser at alice", w.attempt(t, from("alice", alicePhrase, bobs)),
		&app.Throttled{RetryAfter: 5 * time.Minute})

	w.clock.set(w.now().Add(5 * time.Minute))
	in, ok := w.attempt(t, from("alice", alicePhrase, bobs)).(*app.SignedIn)
	if !ok {
		t.Fatal("bob's browser did not sign in to alice once the wait passed")
	}
	w.wantDevice(t, in.Device, alice.ID)
	if in.Device.Value != bobs.Reveal() {
		t.Error("the browser's device cookie changed at its second account")
	}
	w.wantDevice(t, in.Device, bob.ID)
	w.strangerFails(t, alice.ID, 50)
	w.strangerFails(t, bob.ID, 50)
	for _, name := range []string{"alice", "bob"} {
		wantResult(t, "the browser at "+name, w.attempt(t, from(name, wrongPhrase, bobs)), &app.WrongCredentials{})
	}
}

// TestSuccessResetsOnlyItsCounter: a sign-in resets the counter that
// judged it, and that one alone.
func TestSuccessResetsOnlyItsCounter(t *testing.T) {
	w := newSignInWorld(t)
	alice := w.passwordAlone(t, "alice")
	for range 3 {
		w.attempt(t, from("alice", wrongPhrase, auth.Token{}))
	}
	mine := w.browser(t, "alice", alice.ID)
	if n := w.failuresOf(t, alice.ID); n != 0 {
		t.Errorf("a sign-in judged by alice's counter left it %d failures, want none", n)
	}

	w.strangerFails(t, alice.ID, 40)
	for range 3 {
		w.attempt(t, from("alice", wrongPhrase, mine))
	}
	w.wantSignedIn(t, w.attempt(t, from("alice", alicePhrase, mine)), alice.ID, auth.MethodPassword, account.ScopeFull)
	if a, d := w.failuresOf(t, alice.ID), w.deviceFailuresOf(t, alice.ID, mine); a != 40 || d != 0 {
		t.Errorf("after her browser signed in, alice's counter holds %d and her browser's %d; want 40 and none", a, d)
	}
	wantResult(t, "a stranger's browser after alice's sign-in", w.attempt(t, from("alice", alicePhrase, auth.Token{})),
		&app.Throttled{RetryAfter: 5 * time.Minute})
}

// TestSecondStepFailuresCount: each wrong code counts on the counter that
// judges the browser, together with the step's own try, and the second
// step is held back as the first is, its try kept for after the wait.
func TestSecondStepFailuresCount(t *testing.T) {
	w := newSignInWorld(t)
	alice, key, _ := w.alice(t)
	tok := w.toSecondStep(t, "alice", auth.Token{})
	for range app.SecondStepTries {
		w.second(t, tok, w.wrongCode(t), firefoxOnMac)
	}
	if n := w.failuresOf(t, alice.ID); n != app.SecondStepTries {
		t.Errorf("alice's counter holds %d failures after %d wrong codes", n, app.SecondStepTries)
	}
	tok = w.toSecondStep(t, "alice", tok)
	wantResult(t, "the sixth wrong code", w.second(t, tok, w.wrongCode(t), firefoxOnMac),
		&app.WrongCode{Left: app.SecondStepTries - 1})
	if f, n := w.flowOf(t, tok), w.failuresOf(t, alice.ID); f.Attempts != 1 || n != 6 {
		t.Errorf("the step holds %d tries and alice's counter %d failures, want 1 and 6", f.Attempts, n)
	}

	wantResult(t, "the right code after 6 failures", w.second(t, tok, w.totpCode(t, key), firefoxOnMac),
		&app.Throttled{RetryAfter: 2 * time.Second})
	wantResult(t, "the password after 6 failures", w.attempt(t, from("alice", alicePhrase, auth.Token{})),
		&app.Throttled{RetryAfter: 2 * time.Second})
	if f, n := w.flowOf(t, tok), w.failuresOf(t, alice.ID); f.Spent || f.Attempts != 1 || n != 6 {
		t.Errorf("after the throttled code, the step is spent %t with %d tries, and alice's counter holds %d; want "+
			"neither touched", f.Spent, f.Attempts, n)
	}
	w.clock.set(w.now().Add(2 * time.Second))
	in := w.wantSignedIn(t, w.second(t, tok, w.totpCode(t, key), firefoxOnMac), alice.ID, auth.MethodPasswordTOTP,
		account.ScopeFull)
	if n := w.failuresOf(t, alice.ID); n != 0 {
		t.Errorf("after the sign-in, alice's counter holds %d failures, want none", n)
	}

	// From her own browser, wrong codes count on its counter.
	mine := token(t, in.Device.Value)
	w.clock.set(w.now().Add(time.Minute))
	need, ok := w.attempt(t, from("alice", alicePhrase, mine)).(*app.NeedSecondFactor)
	if !ok {
		t.Fatal("alice's password did not lead to a second step")
	}
	w.secondWith(t, app.CodeAttempt{Flow: token(t, need.Flow.Value), Code: w.wrongCode(t), Agent: firefoxOnMac, Device: mine})
	if a, d := w.failuresOf(t, alice.ID), w.deviceFailuresOf(t, alice.ID, mine); a != 0 || d != 1 {
		t.Errorf("a wrong code from alice's browser: her counter holds %d, the browser's %d; want none and 1", a, d)
	}
}

// TestThrottleNeverSleeps: a throttled answer comes at once: the bubble's
// clock has not moved.
func TestThrottleNeverSleeps(t *testing.T) {
	inBubble(t, func(t *testing.T, s *store.Store) {
		w := newSignInWorldOn(t, s, time.Now, newCheapVerifier(t))
		alice, _, _ := w.alice(t)
		tok := w.toSecondStep(t, "alice", auth.Token{})
		w.strangerFails(t, alice.ID, 1000)
		before := time.Now()
		wantResult(t, "the password step", w.attempt(t, from("alice", alicePhrase, auth.Token{})),
			&app.Throttled{RetryAfter: 5 * time.Minute})
		wantResult(t, "the second step", w.second(t, tok, w.wrongCode(t), firefoxOnMac),
			&app.Throttled{RetryAfter: 5 * time.Minute})
		if after := time.Now(); !after.Equal(before) {
			t.Errorf("the clock moved %v while the throttle answered", after.Sub(before))
		}
	})
}

// TestDevicesRevoked: turning an account off and signing it out
// everywhere forget every browser it signed in from, which a stranger's
// failures then slow, as any other.
func TestDevicesRevoked(t *testing.T) {
	for _, c := range []struct {
		name   string
		revoke func(w *signInWorld, t *testing.T)
	}{
		{"turned off", func(w *signInWorld, t *testing.T) {
			if err := w.accounts.Disable(t.Context(), app.ActorOperatorCLI, username(t, "alice")); err != nil {
				t.Fatal(err)
			}
			if err := w.accounts.Enable(t.Context(), app.ActorOperatorCLI, username(t, "alice")); err != nil {
				t.Fatal(err)
			}
		}},
		{"signed out", func(w *signInWorld, t *testing.T) {
			if _, err := w.accounts.SignOutUser(t.Context(), app.ActorOperatorCLI, username(t, "alice")); err != nil {
				t.Fatal(err)
			}
		}},
		{"every account signed out", func(w *signInWorld, t *testing.T) {
			if _, err := w.accounts.SignOutEveryone(t.Context(), app.ActorOperatorCLI); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newSignInWorld(t)
			alice := w.passwordAlone(t, "alice")
			mine := w.browser(t, "alice", alice.ID)
			w.strangerFails(t, alice.ID, 50)
			if _, admitted, err := w.throttle.Check(t.Context(), app.KnownAccount(alice.ID), mine); err != nil || !admitted {
				t.Fatalf("before, alice's browser = %t, %v; want it let through", admitted, err)
			}
			c.revoke(w, t)
			if _, admitted, err := w.throttle.Check(t.Context(), app.KnownAccount(alice.ID), mine); err != nil || admitted {
				t.Errorf("after, alice's browser = %t, %v; want it judged by her counter, and slowed", admitted, err)
			}
			if n := count(t, w.s, `SELECT count(*) FROM device_cookies WHERE user_id = ?`, alice.ID); n != 0 {
				t.Errorf("%d rows of alice's browsers are left", n)
			}
		})
	}
}

// TestDeviceRowsCapped: an account keeps the rows of the 50 browsers whose
// last sign-in is the newest: a 51st new browser drops the oldest.
func TestDeviceRowsCapped(t *testing.T) {
	w := newSignInWorld(t)
	alice := w.passwordAlone(t, "alice")
	var browsers []auth.Token
	for range app.DevicesPerAccount {
		browsers = append(browsers, w.browser(t, "alice", alice.ID))
		w.clock.set(w.now().Add(time.Second))
	}
	// The second browser signs in again, so the third is now the one
	// whose last sign-in is the second oldest.
	w.wantSignedIn(t, w.attempt(t, from("alice", alicePhrase, browsers[1])), alice.ID, auth.MethodPassword,
		account.ScopeFull)
	w.clock.set(w.now().Add(time.Second))
	for i := range 2 {
		newest := w.browser(t, "alice", alice.ID)
		w.clock.set(w.now().Add(time.Second))
		if n := count(t, w.s, `SELECT count(*) FROM device_cookies WHERE user_id = ?`, alice.ID); n != app.DevicesPerAccount {
			t.Errorf("after new browser number %d, alice has %d rows, want %d", app.DevicesPerAccount+i+1, n,
				app.DevicesPerAccount)
		}
		w.wantDevice(t, http.Cookie{
			Name: "__Host-pisati-device", Value: newest.Reveal(), MaxAge: aYear, HttpOnly: true, Secure: true,
			SameSite: http.SameSiteLaxMode, Path: "/",
		}, alice.ID)
	}
	for i, want := range map[int]int{0: 0, 1: 1, 2: 0, 3: 1} {
		if n := w.rowsOf(t, alice.ID, browsers[i]); n != want {
			t.Errorf("browser number %d has %d rows, want %d", i+1, n, want)
		}
	}
}

// rowsOf returns how many rows the browser that holds device has at the
// account user.
func (w *signInWorld) rowsOf(t *testing.T, user auth.UserID, device auth.Token) int {
	t.Helper()
	d := device.Digest()
	return count(t, w.s, `SELECT count(*) FROM device_cookies WHERE token_hash = ? AND user_id = ?`, d[:], user)
}

// TestThrottleSweeps: the sweeps delete an account's failures once the
// throttle has forgotten them, and a browser's row once it has expired,
// and nothing before.
func TestThrottleSweeps(t *testing.T) {
	s, dir := newStore(t)
	c := newFakeClock(at)
	w := newSignInWorldOn(t, s, c.now, newCheapVerifier(t))
	w.clock = c
	alice := w.passwordAlone(t, "alice")
	w.browser(t, "alice", alice.ID)
	w.strangerFails(t, alice.ID, 3)
	start := w.now()

	before := fileBytes(t, dir)
	for name, sweep := range map[string]func() (int, error){
		"SweepFailures": func() (int, error) { return w.throttle.SweepFailures(t.Context()) },
		"SweepDevices":  func() (int, error) { return w.throttle.SweepDevices(t.Context()) },
	} {
		if n, err := sweep(); n != 0 || err != nil {
			t.Errorf("%s with nothing due = %d, %v; want 0", name, n, err)
		}
	}
	if after := fileBytes(t, dir); !bytes.Equal(before, after) {
		t.Error("the sweeps with nothing due changed the database's files")
	}

	for _, step := range []struct {
		at                time.Duration
		failures, devices int
	}{
		{24*time.Hour - time.Millisecond, 0, 0},
		{24 * time.Hour, 1, 0},
		{app.DeviceLifetime - time.Millisecond, 0, 0},
		{app.DeviceLifetime, 0, 1},
	} {
		c.set(start.Add(step.at))
		f, ferr := w.throttle.SweepFailures(t.Context())
		d, derr := w.throttle.SweepDevices(t.Context())
		if f != step.failures || d != step.devices || ferr != nil || derr != nil {
			t.Errorf("%v after: the sweeps deleted %d accounts' failures (%v) and %d rows (%v); want %d and %d",
				step.at, f, ferr, d, derr, step.failures, step.devices)
		}
	}
}

func TestNewThrottleRefuses(t *testing.T) {
	s, _ := newStore(t)
	base := baseURL(t, httpsBase)
	good := app.DefaultThrottleOptions()
	bad := good
	bad.Device.First, bad.UnknownNames = 0, 0
	for _, c := range []struct {
		name  string
		make  func() (*app.Throttle, error)
		words []string
	}{
		{
			"no store", func() (*app.Throttle, error) {
				return app.NewThrottle(&store.Store{}, base, time.Now, rand.Reader, good)
			},
			[]string{"store"},
		},
		{"no base", func() (*app.Throttle, error) {
			return app.NewThrottle(s, config.BaseURL{}, time.Now, rand.Reader, good)
		}, []string{"base URL"}},
		{
			"no clock", func() (*app.Throttle, error) { return app.NewThrottle(s, base, nil, rand.Reader, good) },
			[]string{"clock"},
		},
		{
			"no random source", func() (*app.Throttle, error) { return app.NewThrottle(s, base, time.Now, nil, good) },
			[]string{"random source"},
		},
		{
			"options refused", func() (*app.Throttle, error) { return app.NewThrottle(s, base, time.Now, rand.Reader, bad) },
			[]string{"Device.First", "size 0"},
		},
	} {
		th, err := c.make()
		if th != nil || err == nil {
			t.Errorf("%s: NewThrottle = %v, %v; want nil and an error", c.name, th, err)
			continue
		}
		for _, word := range c.words {
			if !strings.Contains(err.Error(), word) {
				t.Errorf("%s: the error %q does not say %q", c.name, err, word)
			}
		}
	}

	var zero app.Throttle
	if _, _, err := zero.Check(t.Context(), app.UnknownName("x"), auth.Token{}); err == nil {
		t.Error("the zero Throttle's Check = nil error, want one")
	}
	if err := zero.Fail(t.Context(), app.UnknownName("x"), auth.Token{}); err == nil {
		t.Error("the zero Throttle's Fail = nil error, want one")
	}
	if _, err := zero.Succeed(t.Context(), 1, auth.Token{}); err == nil {
		t.Error("the zero Throttle's Succeed = nil error, want one")
	}
	if _, err := zero.SweepFailures(t.Context()); err == nil {
		t.Error("the zero Throttle's SweepFailures = nil error, want one")
	}
	if _, err := zero.SweepDevices(t.Context()); err == nil {
		t.Error("the zero Throttle's SweepDevices = nil error, want one")
	}
	if zero.Made() == nil || (*app.Throttle)(nil).CookieName() != "" {
		t.Error("the zero Throttle is made, or a nil one names a cookie")
	}
}

// TestThrottleRefusesNoAccount: an account's Who, or a sign-in, of a user
// ID that is not above 0 is a bug, never judged.
func TestThrottleRefusesNoAccount(t *testing.T) {
	w := newSignInWorld(t)
	if _, admitted, err := w.throttle.Check(t.Context(), app.KnownAccount(0), auth.Token{}); err == nil || admitted {
		t.Errorf("Check(KnownAccount(0)) = %t, %v; want an error", admitted, err)
	}
	if err := w.throttle.Fail(t.Context(), app.KnownAccount(-1), auth.Token{}); err == nil {
		t.Error("Fail(KnownAccount(-1)) = nil, want an error")
	}
	if _, err := w.throttle.Succeed(t.Context(), 0, auth.Token{}); err == nil {
		t.Error("Succeed(0) = nil error, want one")
	}
	broken, err := app.NewThrottle(w.s, baseURL(t, httpsBase), w.now, failingRand{}, app.DefaultThrottleOptions())
	if err != nil {
		t.Fatal(err)
	}
	alice := w.passwordAlone(t, "alice")
	if _, err := broken.Succeed(t.Context(), alice.ID, auth.Token{}); err == nil {
		t.Error("Succeed with a random source that fails = nil error, want one")
	}
	if n := count(t, w.s, `SELECT count(*) FROM device_cookies`); n != 0 {
		t.Errorf("%d rows after a sign-in whose token could not be drawn, want none", n)
	}
}
