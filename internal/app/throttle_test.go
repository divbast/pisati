// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/jobs"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/testtier"
	"github.com/pisati-platform/pisati/internal/throttle"
)

// wrongPhrase is a password of the right form that no test account has.
const wrongPhrase = "wrong horse battery staple"

// aYear is the device cookie's Max-Age: 365 days, in seconds.
const aYear = 365 * 24 * 60 * 60

// wantDevice fails the test unless c is a device cookie, set as every one
// is, one of whose tokens names a live row of user's by its SHA-256 alone,
// and returns what it holds.
func (w *signInWorld) wantDevice(t *testing.T, c http.Cookie, user auth.UserID) app.DeviceCookie {
	t.Helper()
	if c.Name != "__Host-device" || c.MaxAge != aYear || !c.HttpOnly || !c.Secure ||
		c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.Domain != "" {
		t.Errorf("the device cookie is %s, Max-Age %d, HttpOnly %t, Secure %t, SameSite %v, Path %q, Domain %q; want "+
			"__Host-device for a year, HttpOnly, Secure, Lax, at / and on no domain", c.Name, c.MaxAge, c.HttpOnly,
			c.Secure, c.SameSite, c.Path, c.Domain)
	}
	d, ok := app.ParseDeviceCookie(c.Value)
	if !ok {
		t.Fatal("the device cookie's value is not one ParseDeviceCookie takes")
	}
	if n := w.liveRowsOf(t, user, d); n != 1 {
		t.Errorf("%d live rows of the account %d hold one of the device cookie's SHA-256s, want 1", n, user)
	}
	return d
}

// rowsOf returns how many rows the browser whose device cookie is device
// has at the account user, live or not.
func (w *signInWorld) rowsOf(t *testing.T, user auth.UserID, device app.DeviceCookie) int {
	t.Helper()
	n := 0
	for _, d := range device.Digests() {
		n += count(t, w.s, `SELECT count(*) FROM device_cookies WHERE token_hash = ? AND user_id = ?`, d[:], user)
	}
	return n
}

// liveRowsOf returns how many rows the browser whose device cookie is
// device has at the account user that live now.
func (w *signInWorld) liveRowsOf(t *testing.T, user auth.UserID, device app.DeviceCookie) int {
	t.Helper()
	n := 0
	for _, d := range device.Digests() {
		n += count(t, w.s, `SELECT count(*) FROM device_cookies WHERE token_hash = ? AND user_id = ? AND expires_at > ?`,
			d[:], user, ms(w.now()))
	}
	return n
}

// passwordAlone makes the active user name, with a password and no second
// factor, whom a password alone signs in to a session that may only enrol
// one, and returns the account.
func (w *signInWorld) passwordAlone(t *testing.T, name string) account.Account {
	t.Helper()
	a := w.account(t, name, account.RoleUser, account.StateActive)
	w.password(t, a.ID, alicePhrase)
	return a
}

// from returns the password step of name, typed, from the browser whose
// device cookie holds device, the zero Token for none.
func from(name, typed string, device app.DeviceCookie) app.PasswordAttempt {
	a := attemptOf(name, typed, firefoxOnMac)
	a.Device = device
	return a
}

// signedIn runs the password step a, failing the test unless it signs in
// user, and returns the device cookie the browser then holds.
func (w *signInWorld) signedIn(t *testing.T, a app.PasswordAttempt, user auth.UserID) app.DeviceCookie {
	t.Helper()
	in, ok := w.attempt(t, a).(*app.SignedIn)
	if !ok {
		t.Fatalf("%s did not sign in", a.Username)
	}
	return w.wantDevice(t, in.Device, user)
}

// browser signs name in with alicePhrase from a browser with no device
// cookie, failing the test unless it signs in, and returns the device
// cookie the browser then holds.
func (w *signInWorld) browser(t *testing.T, name string, user auth.UserID) app.DeviceCookie {
	t.Helper()
	return w.signedIn(t, from(name, alicePhrase, app.DeviceCookie{}), user)
}

// setFailures sets name's counter to n failures, the last now, as a
// stranger guessing at it leaves it, failing the test on an error.
func (w *signInWorld) setFailures(t *testing.T, name string, n int) {
	t.Helper()
	w.setFailuresAt(t, name, n, w.now())
}

// setFailuresAt sets name's counter to n failures, the last at last.
func (w *signInWorld) setFailuresAt(t *testing.T, name string, n int, last time.Time) {
	t.Helper()
	if err := w.throttle.SetNameFailures(t.Context(), name, throttle.Failures{Count: n, Last: last}); err != nil {
		t.Fatalf("SetNameFailures(%s): %v", name, err)
	}
}

// failuresOf returns the failures name's counter holds.
func (w *signInWorld) failuresOf(t *testing.T, name string) throttle.Failures {
	t.Helper()
	f, err := w.throttle.NameFailures(t.Context(), name)
	if err != nil {
		t.Fatalf("NameFailures(%s): %v", name, err)
	}
	return f
}

// deviceFailuresOf returns the failures the counter of the browser whose
// device cookie is device keeps at the account user.
func (w *signInWorld) deviceFailuresOf(t *testing.T, user auth.UserID, device app.DeviceCookie) int {
	t.Helper()
	n := 0
	for _, d := range device.Digests() {
		n += count(t, w.s, `SELECT coalesce(sum(failures), 0) FROM device_cookies WHERE token_hash = ? AND user_id = ?`,
			d[:], user)
	}
	return n
}

// judged reports whether an attempt for w from the browser that holds
// device would be judged now, failing the test on an error.
func (w *signInWorld) judged(t *testing.T, who app.Who, device app.DeviceCookie) bool {
	t.Helper()
	_, admitted, err := w.throttle.Check(t.Context(), who, device)
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	return admitted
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
	t.Parallel()
	o := app.DefaultThrottleOptions()
	if o.Name != throttle.SubjectPolicy() || o.Device != throttle.DevicePolicy() || o.Names != 1<<20 {
		t.Errorf("DefaultThrottleOptions() = %+v, want the subject's and the device's policies, and 1,048,576 names", o)
	}
	if app.DeviceLifetime != 365*24*time.Hour || app.DevicesPerAccount != 50 || app.NamesKept != 1_048_576 {
		t.Errorf("a device cookie lives %v, an account keeps %d, and the throttle %d names; want 365 days, 50 and "+
			"1,048,576", app.DeviceLifetime, app.DevicesPerAccount, app.NamesKept)
	}
}

// TestAccountThrottleAfterFive: the first five failures are free, so the
// sixth wrong password is judged too; after it, the seventh attempt waits
// 2 s, and costs no hash, even with the right password.
func TestAccountThrottleAfterFive(t *testing.T) {
	t.Parallel()
	w := newSignInWorld(t)
	w.alice(t)
	for i := range 6 {
		wantResult(t, "wrong password number "+strconv.Itoa(i+1), w.attempt(t, from("alice", wrongPhrase, app.DeviceCookie{})),
			&app.WrongCredentials{})
	}
	calls := w.verifier.calls.Load()
	wantResult(t, "the seventh attempt", w.attempt(t, from("alice", alicePhrase, app.DeviceCookie{})),
		&app.Throttled{RetryAfter: 2 * time.Second})
	if n := w.verifier.calls.Load() - calls; n != 0 {
		t.Errorf("the throttled attempt verified %d passwords, want none", n)
	}
	if f := w.failuresOf(t, "alice"); f.Count != 6 {
		t.Errorf("alice's counter holds %d failures, want 6: a throttled attempt counts none", f.Count)
	}
}

// throttledWaits fails name's sign-in six times, then, n times over, asks
// again and records the wait it is given, waits it out with sleep, and
// fails once more.
func (w *signInWorld) throttledWaits(t *testing.T, name string, n int, sleep func(time.Duration)) []time.Duration {
	t.Helper()
	for range 6 {
		wantResult(t, name+"'s free failure", w.attempt(t, from(name, wrongPhrase, app.DeviceCookie{})), &app.WrongCredentials{})
	}
	var waits []time.Duration
	for range n {
		r, ok := w.attempt(t, from(name, wrongPhrase, app.DeviceCookie{})).(*app.Throttled)
		if !ok {
			t.Fatalf("%s was not throttled after %d waits", name, len(waits))
		}
		waits = append(waits, r.RetryAfter)
		sleep(r.RetryAfter)
		wantResult(t, name+"'s attempt once its wait passed", w.attempt(t, from(name, wrongPhrase, app.DeviceCookie{})),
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
	t.Parallel()
	inBubble(t, func(t *testing.T, s *store.Store) {
		w := newSignInWorldOn(t, s, time.Now, newCheapVerifier(t))
		w.alice(t)
		if got := w.throttledWaits(t, "alice", len(growingWaits), time.Sleep); !slices.Equal(got, growingWaits) {
			t.Errorf("the waits = %v, want %v", got, growingWaits)
		}
	})
}

// TestUnknownNameSameWaits: a name no account has waits as an account's
// does, and each spelling sign-in reads as the name shares its counter.
func TestUnknownNameSameWaits(t *testing.T) {
	t.Parallel()
	w := newSignInWorld(t)
	w.alice(t)
	sleep := func(d time.Duration) { w.clock.set(w.now().Add(d)) }
	known := w.throttledWaits(t, "alice", len(growingWaits), sleep)
	unknown := w.throttledWaits(t, "zoe", len(growingWaits), sleep)
	if !slices.Equal(known, growingWaits) || !slices.Equal(unknown, known) {
		t.Errorf("the unknown name's waits = %v, and the account's %v; want both %v", unknown, known, growingWaits)
	}
	if w.judged(t, app.UnknownName(" ZOE\t"), app.DeviceCookie{}) {
		t.Error(`" ZOE\t" was let through: it is zoe, whose wait is not over`)
	}
}

// newStoreToClose returns a store at Pisati's schema in a new state
// directory, and that directory, as newStore does, but for the test to
// close.
func newStoreToClose(t *testing.T) (*store.Store, config.StateDir) {
	t.Helper()
	state, err := config.ParseStateDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	lock, err := store.AcquireLock(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(t.Context(), store.DatabasePath(state))
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = s.Migrate(t.Context(), lock)
	if rerr := lock.Release(); rerr != nil {
		t.Fatal(rerr)
	}
	if err != nil {
		t.Fatal(err)
	}
	return s, state
}

// TestNamesAlikeAcrossARestart: a name with an account and one with none,
// each failed 7 times at the same moments, still wait alike once the
// store is closed and opened again, with a new keyring and throttle, as
// a new process has.
func TestNamesAlikeAcrossARestart(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	s, state := newStoreToClose(t)
	clock := newFakeClock(at)
	k, main := newKeyring(t, s)
	th, err := app.NewThrottle(s, k, baseURL(t, httpsBase), clock.now, rand.Reader, app.DefaultThrottleOptions())
	if err != nil {
		t.Fatal(err)
	}
	addUsers(t, s, 1)
	names := []app.Who{app.AccountName(account.Account{ID: 1, Username: username(t, "user-1")}), app.UnknownName("zoe")}
	for i := range 7 {
		for _, who := range names {
			if _, admitted, err := th.Record(t.Context(), who, app.DeviceCookie{}, throttle.Failed); err != nil || !admitted {
				t.Fatalf("failure number %d = %t, %v", i+1, admitted, err)
			}
		}
		clock.set(clock.now().Add(2 * time.Second))
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	again, err := store.Open(t.Context(), store.DatabasePath(state))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := again.Close(); err != nil {
			t.Error(err)
		}
	})
	k, err = crypto.OpenKeyring(t.Context(), again, main, app.SealedFields()...)
	if err != nil {
		t.Fatal(err)
	}
	th, err = app.NewThrottle(again, k, baseURL(t, httpsBase), clock.now, rand.Reader, app.DefaultThrottleOptions())
	if err != nil {
		t.Fatal(err)
	}
	// Seven failures wait 4 s after the last, 2 s ago.
	for _, who := range names {
		if wait, admitted, err := th.Check(t.Context(), who, app.DeviceCookie{}); err != nil || admitted || wait != 2*time.Second {
			t.Errorf("after the restart, Check = %v, %t, %v; want 2s left of the wait", wait, admitted, err)
		}
	}
}

// TestNamesAlikeAcrossAFlood: with room for 8 names, the names whose last
// failure is the oldest are dropped first and the newest kept, whether an
// account has them or not.
func TestNamesAlikeAcrossAFlood(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	clock := newFakeClock(at)
	k, _ := newKeyring(t, s)
	o := app.DefaultThrottleOptions()
	o.Names = 8
	th, err := app.NewThrottle(s, k, baseURL(t, httpsBase), clock.now, rand.Reader, o)
	if err != nil {
		t.Fatal(err)
	}
	addUsers(t, s, 1, 2)
	oldReal := app.AccountName(account.Account{ID: 1, Username: username(t, "user-1")})
	newReal := app.AccountName(account.Account{ID: 2, Username: username(t, "user-2")})
	fail := func(who app.Who) {
		t.Helper()
		if _, admitted, err := th.Record(t.Context(), who, app.DeviceCookie{}, throttle.Failed); err != nil || !admitted {
			t.Fatalf("Record = %t, %v", admitted, err)
		}
		clock.set(clock.now().Add(time.Millisecond))
		if n := count(t, s, `SELECT count(*) FROM name_failures`); n > 8 {
			t.Fatalf("the table holds %d names, more than 8", n)
		}
	}
	fail(oldReal)
	fail(app.UnknownName("old-unknown"))
	for i := range 6 {
		fail(app.UnknownName("flood-" + strconv.Itoa(i)))
	}
	// The 9th name is one no account has, and the 10th one an account
	// has: each drops one, the oldest.
	fail(app.UnknownName("new-unknown"))
	fail(newReal)
	if n := count(t, s, `SELECT count(*) FROM name_failures`); n != 8 {
		t.Errorf("the table holds %d names, want 8", n)
	}
	if n := count(t, s, `SELECT names FROM name_failure_count`); n != 8 {
		t.Errorf("the count says %d names, want 8", n)
	}
	for name, kept := range map[string]bool{"user-1": false, "old-unknown": false, "user-2": true, "new-unknown": true} {
		f, err := th.NameFailures(t.Context(), name)
		if err != nil || (f.Count == 1) != kept {
			t.Errorf("%s has %d failures (%v); kept %t wanted", name, f.Count, err, kept)
		}
	}
}

// TestNoNameInClear: no column keeps a name as it was typed, nor its
// plain SHA-256: each is kept as its HMAC alone.
func TestNoNameInClear(t *testing.T) {
	t.Parallel()
	s, dir := newStore(t)
	k, _ := newKeyring(t, s)
	th, err := app.NewThrottle(s, k, baseURL(t, httpsBase), time.Now, rand.Reader, app.DefaultThrottleOptions())
	if err != nil {
		t.Fatal(err)
	}
	const typed = "Someone-Nobody-Has"
	if _, _, err := th.Record(t.Context(), app.UnknownName(" "+typed), app.DeviceCookie{}, throttle.Failed); err != nil {
		t.Fatal(err)
	}
	files := fileBytes(t, dir)
	plain := sha256.Sum256([]byte(strings.ToLower(typed)))
	for _, b := range [][]byte{[]byte(typed), []byte(strings.ToLower(typed)), plain[:]} {
		if bytes.Contains(files, b) {
			t.Errorf("the database's files hold %q", b)
		}
	}
	mac, ok, err := th.NameHash(t.Context(), typed)
	if err != nil || !ok || len(mac) != sha256.Size {
		t.Fatalf("NameHash = %d bytes, %t, %v", len(mac), ok, err)
	}
	if n := count(t, s, `SELECT count(*) FROM name_failures WHERE name_hash = ?`, mac); n != 1 {
		t.Errorf("%d rows kept by the name's HMAC, want 1", n)
	}
}

// TestThrottleKeySealed: the key is made at the first failure, once, kept
// sealed, never in the clear, and a rotation of the data keys seals it
// again with the new one, under which it still opens to the same key.
func TestThrottleKeySealed(t *testing.T) {
	t.Parallel()
	s, dir := newStore(t)
	k, _ := newKeyring(t, s)
	th, err := app.NewThrottle(s, k, baseURL(t, httpsBase), time.Now, rand.Reader, app.DefaultThrottleOptions())
	if err != nil {
		t.Fatal(err)
	}
	if _, admitted, err := th.Check(t.Context(), app.UnknownName("someone"), app.DeviceCookie{}); err != nil || !admitted {
		t.Fatalf("Check before any failure = %t, %v", admitted, err)
	}
	if n := count(t, s, `SELECT count(*) FROM throttle_key`); n != 0 {
		t.Errorf("a check made %d keys, want none: it writes nothing", n)
	}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			if _, _, err := th.Record(t.Context(), app.UnknownName("someone "+strconv.Itoa(i)), app.DeviceCookie{},
				throttle.Failed); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if n := count(t, s, `SELECT count(*) FROM throttle_key`); n != 1 {
		t.Fatalf("%d keys after the first failures at once, want 1", n)
	}
	raw, ok, err := th.Key(t.Context())
	if err != nil || !ok || len(raw) != 32 {
		t.Fatalf("Key = %d bytes, %t, %v", len(raw), ok, err)
	}
	if bytes.Contains(fileBytes(t, dir), raw) {
		t.Error("the database's files hold the throttle's key in the clear")
	}
	before := sealedKey(t, s)
	rotate(t, s, k)
	after := sealedKey(t, s)
	if keyIDOf(t, after) == keyIDOf(t, before) {
		t.Errorf("after a rotation, the key is sealed with the same data key, %x", keyIDOf(t, after))
	}
	fresh, err := app.NewThrottle(s, k, baseURL(t, httpsBase), time.Now, rand.Reader, app.DefaultThrottleOptions())
	if err != nil {
		t.Fatal(err)
	}
	again, ok, err := fresh.Key(t.Context())
	if err != nil || !ok || !bytes.Equal(again, raw) {
		t.Errorf("after the rotation, the key opens to another (%t, %v)", ok, err)
	}
	if f, err := fresh.NameFailures(t.Context(), "someone 3"); err != nil || f.Count != 1 {
		t.Errorf("after the rotation, a name's counter = %+v, %v; want its failure", f, err)
	}
}

// TestKeyMadeInARolledBackTransaction: a key made inside a transaction
// that rolls back is not kept, in the database or in memory, so the next
// record makes the key that stays, and a new process finds each counter
// it kept.
func TestKeyMadeInARolledBackTransaction(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	k, _ := newKeyring(t, s)
	th, err := app.NewThrottle(s, k, baseURL(t, httpsBase), time.Now, rand.Reader, app.DefaultThrottleOptions())
	if err != nil {
		t.Fatal(err)
	}
	if err := th.RecordRolledBack(t.Context(), "zoe"); err != nil {
		t.Fatal(err)
	}
	if n := count(t, s, `SELECT (SELECT count(*) FROM throttle_key) + (SELECT count(*) FROM name_failures)`); n != 0 {
		t.Fatalf("%d rows after the rolled-back record, want none", n)
	}
	if _, admitted, err := th.Record(t.Context(), app.UnknownName("zoe"), app.DeviceCookie{}, throttle.Failed); err != nil || !admitted {
		t.Fatalf("Record = %t, %v", admitted, err)
	}
	fresh, err := app.NewThrottle(s, k, baseURL(t, httpsBase), time.Now, rand.Reader, app.DefaultThrottleOptions())
	if err != nil {
		t.Fatal(err)
	}
	if f, err := fresh.NameFailures(t.Context(), "zoe"); err != nil || f.Count != 1 {
		t.Errorf("a new process finds zoe's counter at %+v, %v; want her failure", f, err)
	}
}

// TestKeyReadInARolledBackTransaction: a key made, then read again, in
// one transaction that rolls back is not kept in memory either: only a
// key known to be committed is.
func TestKeyReadInARolledBackTransaction(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	k, _ := newKeyring(t, s)
	th, err := app.NewThrottle(s, k, baseURL(t, httpsBase), time.Now, rand.Reader, app.DefaultThrottleOptions())
	if err != nil {
		t.Fatal(err)
	}
	if err := th.RecordTwiceRolledBack(t.Context(), "zoe", "yan"); err != nil {
		t.Fatal(err)
	}
	if _, admitted, err := th.Record(t.Context(), app.UnknownName("zoe"), app.DeviceCookie{}, throttle.Failed); err != nil || !admitted {
		t.Fatalf("Record = %t, %v", admitted, err)
	}
	fresh, err := app.NewThrottle(s, k, baseURL(t, httpsBase), time.Now, rand.Reader, app.DefaultThrottleOptions())
	if err != nil {
		t.Fatal(err)
	}
	if f, err := fresh.NameFailures(t.Context(), "zoe"); err != nil || f.Count != 1 {
		t.Errorf("a new process finds zoe's counter at %+v, %v; want her failure", f, err)
	}
}

// TestDeviceDistrustedAtTheAccount: a browser whose row reaches 100
// failures is judged by the name's counter, as a browser with no device
// cookie is; its next right password, which the name's counter admits,
// gives it a new token, trusted again, its row's failures none.
func TestDeviceDistrustedAtTheAccount(t *testing.T) {
	t.Parallel()
	w := newSignInWorld(t)
	alice := w.passwordAlone(t, "alice")
	mine := w.browser(t, "alice", alice.ID)
	setDevice := func(n int) {
		t.Helper()
		for _, d := range mine.Digests() {
			exec(t, w.s, `UPDATE device_cookies SET failures = ?, last_failed_at = ? WHERE token_hash = ?`, n, ms(w.now()),
				d[:])
		}
	}
	// The name has no failures: whatever holds the browser back is its
	// own counter.
	setDevice(99)
	wantResult(t, "the browser at 99 failures", w.attempt(t, from("alice", alicePhrase, mine)),
		&app.Throttled{RetryAfter: 5 * time.Minute})
	setDevice(100)
	fresh := w.signedIn(t, from("alice", alicePhrase, mine), alice.ID)
	if d := w.deviceFailuresOf(t, alice.ID, fresh); d != 0 {
		t.Errorf("the browser's new token holds %d failures, want none", d)
	}
	w.setFailures(t, "alice", 50)
	if !w.judged(t, app.AccountName(alice), fresh) {
		t.Error("the browser's new token is not trusted")
	}
	if w.judged(t, app.AccountName(alice), mine) {
		t.Error("the browser's old token is still trusted")
	}
}

// TestRightPasswordOfADeletedAccount: an account deleted after its right
// password was checked gets exactly the answer a wrong password gets,
// with a failure counted on its name, and no error: whether a second step
// would have come next, its passkey, or a session to enrol a second
// factor. Nothing starts.
func TestRightPasswordOfADeletedAccount(t *testing.T) {
	t.Parallel()
	wantRightPasswordRefused(t, `DELETE FROM users WHERE username = 'alice'`)
}

// TestRightPasswordOfAClearedPassword: an account whose password is
// cleared after its right password was checked, as a reset clears it,
// gets the answer a wrong password gets, as a deleted one does: the
// password it was checked against is no longer the account's.
func TestRightPasswordOfAClearedPassword(t *testing.T) {
	t.Parallel()
	wantRightPasswordRefused(t, `UPDATE users SET password_hash = NULL WHERE username = 'alice'`)
}

// wantRightPasswordRefused runs alice's right password, with change made
// to the database while it is checked, for an account that a second
// step, its passkey and a session to enrol would each follow, and fails
// the test unless each is answered as a wrong password is, with a failure
// counted, and starts nothing.
func wantRightPasswordRefused(t *testing.T, change string) {
	t.Helper()
	for _, tc := range []struct {
		name string
		make func(t *testing.T, w *signInWorld)
	}{
		{"before its second step", func(t *testing.T, w *signInWorld) { w.alice(t) }},
		{"before its passkey", func(t *testing.T, w *signInWorld) { w.passkey(t, w.passwordAlone(t, "alice").ID) }},
		{"before a session to enrol a second factor", func(t *testing.T, w *signInWorld) { w.passwordAlone(t, "alice") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newStore(t)
			var w *signInWorld
			w = newSignInWorldOn(t, s, newFakeClock(at).now, deletingVerifier{inner: newCheapVerifier(t), then: func() {
				exec(t, w.s, change)
			}})
			tc.make(t, w)
			r, err := w.signIn.Password(t.Context(), from("alice", alicePhrase, app.DeviceCookie{}))
			if err != nil || !sameResult(r, &app.WrongCredentials{}) {
				t.Errorf("Password = %#v, %v; want *app.WrongCredentials and no error", r, err)
			}
			if f := w.failuresOf(t, "alice"); f.Count != 1 {
				t.Errorf("the name holds %d failures, want 1, as a wrong password counts", f.Count)
			}
			if n := count(t, w.s, `SELECT count(*) FROM flows`) + countSessions(t, w.s); n != 0 {
				t.Errorf("%d flows and sessions started, want none", n)
			}
		})
	}
}

// sealedKey returns the throttle's key, sealed, as its row holds it.
func sealedKey(t *testing.T, s *store.Store) []byte {
	t.Helper()
	var b []byte
	if err := s.DB().QueryRowContext(t.Context(), `SELECT sealed FROM throttle_key WHERE id = 1`).Scan(&b); err != nil {
		t.Fatal(err)
	}
	return b
}

// rotate makes a new data key the keyring seals with, and runs the jobs
// that seal every sealed field again with it.
func rotate(t *testing.T, s *store.Store, k *crypto.Keyring) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		re, err := crypto.NewReencrypter(k, app.SealedFields()...)
		if err != nil {
			t.Fatal(err)
		}
		if err := crypto.Rotate(t.Context(), s, k, jobsWith(t, s, re, slog.New(slog.DiscardHandler))); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		runner := jobsWith(t, s, re, slog.New(slog.DiscardHandler))
		go func() { done <- runner.Run(ctx) }()
		time.Sleep(jobs.DefaultOptions().Poll)
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run: %v", err)
		}
	})
}

// TestNoResetOnSuccess: a sign-in never resets the name's counter, which
// fades a day after its last failure; the browser it came from gets a
// device cookie, whose own counter judges that browser from then on.
func TestNoResetOnSuccess(t *testing.T) {
	t.Parallel()
	t.Run("with the password", func(t *testing.T) {
		w := newSignInWorld(t)
		alice := w.passwordAlone(t, "alice")
		// Six failures, the last 3 s ago: one attempt may be judged.
		last := w.now().Add(-3 * time.Second)
		w.setFailuresAt(t, "alice", 6, last)
		mine := w.browser(t, "alice", alice.ID)
		if f := w.failuresOf(t, "alice"); f.Count != 6 || !f.Last.Equal(last) {
			t.Errorf("after alice signed in, her name's counter = %+v, want 6 failures, the last at %v", f, last)
		}
		w.attempt(t, from("alice", wrongPhrase, app.DeviceCookie{}))
		if w.judged(t, app.AccountName(alice), app.DeviceCookie{}) {
			t.Error("a stranger was let through after 7 failures: the sign-in reset the name's counter")
		}
		w.signedIn(t, from("alice", alicePhrase, mine), alice.ID)
	})
	t.Run("with no password", func(t *testing.T) {
		// A sign-in the throttle never judged, as a passkey's, stands in
		// with Succeed alone.
		w := newSignInWorld(t)
		alice := w.passwordAlone(t, "alice")
		w.setFailures(t, "alice", 50)
		c, err := w.throttle.Succeed(t.Context(), alice.ID, app.DeviceCookie{})
		if err != nil {
			t.Fatal(err)
		}
		mine := w.wantDevice(t, c, alice.ID)
		if f := w.failuresOf(t, "alice"); f.Count != 50 {
			t.Errorf("after the sign-in, alice's name holds %d failures, want 50", f.Count)
		}
		wantResult(t, "a stranger's browser", w.attempt(t, from("alice", alicePhrase, app.DeviceCookie{})),
			&app.Throttled{RetryAfter: 5 * time.Minute})
		w.signedIn(t, from("alice", alicePhrase, mine), alice.ID)
	})
}

// heldVerifier verifies with inner, then holds each call until its kind
// may go on: a right password until right is closed, any other until
// wrong is. It signals entered as each call comes in.
type heldVerifier struct {
	inner        hasher
	entered      chan struct{}
	wrong, right chan struct{}
	wrongOnce    sync.Once
	rightOnce    sync.Once
}

func newHeldVerifier(t testing.TB, n int) *heldVerifier {
	return &heldVerifier{
		inner: newCheapVerifier(t), entered: make(chan struct{}, n), wrong: make(chan struct{}), right: make(chan struct{}),
	}
}

func (v *heldVerifier) Verify(ctx context.Context, p auth.Password, h auth.Hash) (auth.Verdict, error) {
	verdict, err := v.inner.Verify(ctx, p, h)
	v.entered <- struct{}{}
	gate := v.wrong
	if _, match := verdict.(auth.Match); match {
		gate = v.right
	}
	select {
	case <-gate:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return verdict, err
}

func (v *heldVerifier) Hash(ctx context.Context, p auth.Password) (auth.Hash, error) {
	return v.inner.Hash(ctx, p)
}

func (v *heldVerifier) letWrongGo() { v.wrongOnce.Do(func() { close(v.wrong) }) }
func (v *heldVerifier) letRightGo() { v.rightOnce.Do(func() { close(v.right) }) }

// tally counts the results of attempts sent together, by kind.
type tally struct {
	mu                       sync.Mutex
	wrong, signedIn, refused int
	other                    []string
}

func (y *tally) add(r app.Result) {
	y.mu.Lock()
	defer y.mu.Unlock()
	switch r := r.(type) {
	case *app.WrongCredentials:
		y.wrong++
	case *app.SignedIn:
		y.signedIn++
	case *app.Throttled:
		if r.RetryAfter == 4*time.Second {
			y.refused++
			return
		}
		y.other = append(y.other, fmt.Sprintf("Throttled %v", r.RetryAfter))
	case *app.NeedSecondFactor:
		y.signedIn++
	case *app.NeedPasskey, *app.WrongCode, *app.StartOver, *app.AlreadyDone, *app.Continue, *app.Waiting,
		*app.SignInNext, *app.GoToProvider, *app.ProviderUnreachable, *app.ProviderFailed, *app.ProviderInUse,
		*app.ChooseUsername, *app.SignupRefused, *app.Linked, *app.SetUpInRecovery:
		y.other = append(y.other, fmt.Sprintf("%T", r))
	default:
		y.other = append(y.other, fmt.Sprintf("%T, of no variant", r))
	}
}

// TestSimultaneousAttemptsWithinTheBound: attempts that all pass the
// first check before any outcome is recorded are judged again as each is
// recorded, so at a name whose counter admits one more, one wrong
// password is judged and every other is held back, a right one among
// them included, which then makes no session.
func TestSimultaneousAttemptsWithinTheBound(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	const n = 8
	for _, c := range []struct {
		name string
		// rightLast holds the right password back until every wrong one
		// is answered; with no right password, all are wrong. A second
		// step makes alice's right password lead to one; unknown tries a
		// name no account has.
		withRight, rightLast, secondStep, unknown bool
	}{
		{"all wrong", false, false, false, false},
		{"a right one among them", true, false, false, false},
		{"a right one recorded last", true, true, false, false},
		{"a right one before a second step, recorded last", true, true, true, false},
		{"a name no account has", false, false, false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, _ := newStore(t)
			clock := newFakeClock(at)
			held := newHeldVerifier(t, n)
			w := newSignInWorldOn(t, s, clock.now, held)
			w.clock = clock
			var alice account.Account
			if c.secondStep {
				alice, _, _ = w.alice(t)
			} else {
				alice = w.passwordAlone(t, "alice")
			}
			name := "alice"
			if c.unknown {
				name = "zoe"
			}
			w.setFailuresAt(t, name, 6, w.now().Add(-3*time.Second))
			var y tally
			var wrongs, all sync.WaitGroup
			for i := range n {
				typed := wrongPhrase
				if c.withRight && i == 0 {
					typed = alicePhrase
				}
				group := &wrongs
				if typed == alicePhrase {
					group = &all
				}
				group.Go(func() {
					r, err := w.signIn.Password(t.Context(), from(name, typed, app.DeviceCookie{}))
					if err != nil {
						t.Error(err)
						return
					}
					y.add(r)
				})
			}
			for range n {
				<-held.entered
			}
			held.letWrongGo()
			if !c.rightLast {
				held.letRightGo()
			}
			wrongs.Wait()
			held.letRightGo()
			all.Wait()
			if y.wrong != 1 || y.signedIn > 1 || y.wrong+y.signedIn+y.refused != n || len(y.other) != 0 {
				t.Errorf("of %d at once: %d wrong, %d signed in, %d held back, others %v; want 1 wrong, at most 1 "+
					"signed in, the rest held back 4 s", n, y.wrong, y.signedIn, y.refused, y.other)
			}
			if c.rightLast && (y.signedIn != 0 || y.refused != n-1) {
				t.Error("the right password recorded after the wrong ones was let through")
			}
			if got := w.sessionsOf(t, alice.ID); got != y.signedIn {
				t.Errorf("%d sessions, want %d", got, y.signedIn)
			}
			if n := count(t, w.s, `SELECT count(*) FROM flows`); n != 0 {
				t.Errorf("%d second steps started, want none", n)
			}
			if f := w.failuresOf(t, name); f.Count != 7 {
				t.Errorf("%s's name holds %d failures, want 7", name, f.Count)
			}
		})
	}
}

// TestDeviceCookieExempts: a browser that has signed in to an account
// before is not slowed by a stranger's failures at its name, and is
// judged by its own counter: 10 failures free, so after 11 the next
// attempt waits.
func TestDeviceCookieExempts(t *testing.T) {
	t.Parallel()
	w := newSignInWorld(t)
	alice := w.passwordAlone(t, "alice")
	mine := w.browser(t, "alice", alice.ID)

	w.setFailures(t, "alice", 50)
	wantResult(t, "a stranger's browser", w.attempt(t, from("alice", alicePhrase, app.DeviceCookie{})),
		&app.Throttled{RetryAfter: 5 * time.Minute})
	mine = w.signedIn(t, from("alice", alicePhrase, mine), alice.ID)

	for i := range 11 {
		wantResult(t, "alice's own wrong password number "+strconv.Itoa(i+1), w.attempt(t, from("alice", wrongPhrase, mine)),
			&app.WrongCredentials{})
	}
	wantResult(t, "alice's own twelfth attempt", w.attempt(t, from("alice", alicePhrase, mine)),
		&app.Throttled{RetryAfter: 2 * time.Second})
	if a, d := w.failuresOf(t, "alice").Count, w.deviceFailuresOf(t, alice.ID, mine); a != 50 || d != 11 {
		t.Errorf("alice's name holds %d failures, and her browser's %d; want 50 and 11", a, d)
	}
}

// tokensIn returns how many tokens d holds.
func tokensIn(d app.DeviceCookie) int { return len(d.Digests()) }

func TestDeviceCookieIssued(t *testing.T) {
	t.Parallel()
	w := newSignInWorld(t)
	alice := w.passwordAlone(t, "alice")
	in, ok := w.attempt(t, from("alice", alicePhrase, app.DeviceCookie{})).(*app.SignedIn)
	if !ok {
		t.Fatal("alice did not sign in")
	}
	first := w.wantDevice(t, in.Device, alice.ID)
	if len(in.Device.Value) != 43 || tokensIn(first) != 1 {
		t.Errorf("the device cookie holds %d characters, %d tokens; want one token's 43", len(in.Device.Value), tokensIn(first))
	}
	d := first.Digests()[0]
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

	// A sign-in a day later from the same browser gives it a new token for
	// alice, her row replaced with it, renewed a year from then.
	w.clock.set(w.now().Add(24 * time.Hour))
	again, ok := w.attempt(t, from("alice", alicePhrase, first)).(*app.SignedIn)
	if !ok {
		t.Fatal("the browser's next sign-in did not sign in")
	}
	second := w.wantDevice(t, again.Device, alice.ID)
	if again.Device.Value == in.Device.Value || tokensIn(second) != 1 {
		t.Errorf("the browser's next sign-in kept its token, or holds %d; want one new one", tokensIn(second))
	}
	if n := w.rowsOf(t, alice.ID, first); n != 0 {
		t.Errorf("%d rows left under the old token, want none", n)
	}
	d = second.Digests()[0]
	if n := count(t, w.s, `SELECT count(*) FROM device_cookies WHERE token_hash = ? AND created_at = ? AND expires_at = ?`,
		d[:], created, ms(w.now().Add(app.DeviceLifetime))); n != 1 {
		t.Errorf("%d rows of alice's browser replaced, made when it first signed in and renewed a year from now, want 1", n)
	}

	// Over plain http on localhost, the cookie has no prefix and is not
	// Secure.
	local, err := app.NewThrottle(w.s, w.keys, baseURL(t, localBase), w.now, rand.Reader, app.DefaultThrottleOptions())
	if err != nil {
		t.Fatal(err)
	}
	c, err := local.Succeed(t.Context(), alice.ID, app.DeviceCookie{})
	if err != nil || c.Name != "pisati-device" || c.Secure || !c.HttpOnly || c.MaxAge != aYear {
		t.Errorf("over http, Succeed = %s, Secure %t, HttpOnly %t, Max-Age %d, %v; want pisati-device, not Secure",
			c.Name, c.Secure, c.HttpOnly, c.MaxAge, err)
	}
	if local.CookieName() != "pisati-device" || w.throttle.CookieName() != "__Host-device" {
		t.Errorf("CookieName = %q over http and %q over https", local.CookieName(), w.throttle.CookieName())
	}
}

// TestDeviceTokenPerAccount: one browser signed in to two accounts holds
// a token for each, and each keeps the browser's exemption at its own
// account; a sign-in to one gives that account a new token, and leaves
// the other's as it was.
func TestDeviceTokenPerAccount(t *testing.T) {
	t.Parallel()
	w := newSignInWorld(t)
	alice := w.passwordAlone(t, "alice")
	bob := w.account(t, "bob", account.RoleUser, account.StateActive)
	w.password(t, bob.ID, alicePhrase)
	aliceOnly := w.browser(t, "alice", alice.ID)
	both := w.signedIn(t, from("bob", alicePhrase, aliceOnly), bob.ID)
	if tokensIn(both) != 2 || both.Digests()[0] != aliceOnly.Digests()[0] {
		t.Fatalf("after bob's sign-in, the cookie holds %d tokens, alice's first and unchanged %t; want 2", tokensIn(both),
			tokensIn(both) == 2 && both.Digests()[0] == aliceOnly.Digests()[0])
	}
	w.setFailures(t, "alice", 50)
	w.setFailures(t, "bob", 50)
	for _, who := range []app.Who{app.AccountName(alice), app.AccountName(bob)} {
		if !w.judged(t, who, both) {
			t.Error("the browser signed in to two accounts is slowed at one of them")
		}
	}

	w.clock.set(w.now().Add(time.Minute))
	again := w.signedIn(t, from("alice", alicePhrase, both), alice.ID)
	if tokensIn(again) != 2 || again.Digests()[0] != both.Digests()[1] || again.Digests()[1] == both.Digests()[0] {
		t.Error("alice's sign-in did not keep bob's token first, as it was, and give alice a new one after it")
	}
	if n := w.rowsOf(t, alice.ID, aliceOnly); n != 0 {
		t.Errorf("alice's old token still has %d rows", n)
	}
	for _, who := range []app.Who{app.AccountName(alice), app.AccountName(bob)} {
		if !w.judged(t, who, again) {
			t.Error("after alice's sign-in, the browser is slowed at one of its accounts")
		}
	}
}

// TestCopiedDeviceCookie: a copy of a browser's device cookie gains
// nothing when its holder signs in to an account of their own, and is
// trusted at the owner's account no longer once the owner's browser signs
// in there again, whether the account was signed out everywhere
// meanwhile or not.
func TestCopiedDeviceCookie(t *testing.T) {
	t.Parallel()
	t.Run("the copy's holder signs in first", func(t *testing.T) {
		w := newSignInWorld(t)
		alice := w.passwordAlone(t, "alice")
		mallory := w.account(t, "mallory", account.RoleUser, account.StateActive)
		w.password(t, mallory.ID, alicePhrase)
		owners := w.browser(t, "alice", alice.ID)
		copied := owners
		theirs := w.signedIn(t, from("mallory", alicePhrase, copied), mallory.ID)
		w.setFailures(t, "alice", 50)
		if !w.judged(t, app.AccountName(alice), owners) {
			t.Error("the owner's browser lost its exemption when the copy's holder signed in to their own account")
		}
		if n := w.liveRowsOf(t, alice.ID, owners); n != 1 {
			t.Errorf("the owner's token has %d live rows at alice, want 1: nothing of hers moved", n)
		}

		w.clock.set(w.now().Add(time.Minute))
		w.signedIn(t, from("alice", alicePhrase, owners), alice.ID)
		for name, d := range map[string]app.DeviceCookie{"the copy": copied, "the holder's own cookie": theirs} {
			if w.judged(t, app.AccountName(alice), d) {
				t.Errorf("%s is still trusted at alice after her browser signed in again", name)
			}
		}
		if !w.judged(t, app.AccountName(mallory), theirs) {
			t.Error("the holder's own token at their own account was touched by alice's sign-in")
		}
	})
	t.Run("signed out everywhere first", func(t *testing.T) {
		w := newSignInWorld(t)
		alice := w.passwordAlone(t, "alice")
		copied := w.browser(t, "alice", alice.ID)
		if _, err := w.accounts.SignOutUser(t.Context(), app.ByOperator{}, username(t, "alice")); err != nil {
			t.Fatal(err)
		}
		fresh := w.signedIn(t, from("alice", alicePhrase, copied), alice.ID)
		if tokensIn(fresh) != 1 {
			t.Errorf("the browser's cookie holds %d tokens, want only the new one: the revoked one is dropped", tokensIn(fresh))
		}
		w.setFailures(t, "alice", 50)
		if w.judged(t, app.AccountName(alice), copied) {
			t.Error("the copy is still trusted after the browser signed in again")
		}
	})
}

// TestDeviceCookieKeepsTwenty: a browser signed in to 21 accounts holds
// the tokens of the 20 it signed in to last: the oldest is dropped, and
// its row with it.
func TestDeviceCookieKeepsTwenty(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newSignInWorld(t)
	var cookie app.DeviceCookie
	var first app.DeviceCookie
	var accounts []account.Account
	for i := range app.DeviceTokensKept + 1 {
		a := w.account(t, "user"+strconv.Itoa(i), account.RoleUser, account.StateActive)
		w.password(t, a.ID, alicePhrase)
		accounts = append(accounts, a)
		cookie = w.signedIn(t, from(a.Username.String(), alicePhrase, cookie), a.ID)
		if i == 0 {
			first = cookie
		}
		w.clock.set(w.now().Add(time.Second))
	}
	if n := tokensIn(cookie); n != app.DeviceTokensKept {
		t.Errorf("the cookie holds %d tokens, want %d", n, app.DeviceTokensKept)
	}
	if n := w.rowsOf(t, accounts[0].ID, first); n != 0 {
		t.Errorf("the first account's dropped token has %d rows, want none", n)
	}
	for _, a := range accounts[1:] {
		if n := w.liveRowsOf(t, a.ID, cookie); n != 1 {
			t.Errorf("%s has %d live rows under the cookie's tokens, want 1", a.Username, n)
		}
	}
	if app.DeviceTokensKept != 20 {
		t.Errorf("DeviceTokensKept = %d, want 20", app.DeviceTokensKept)
	}
}

// TestParseDeviceCookie: a device cookie's value is 1 to 20 tokens joined
// by dots, none twice, and nothing else; its printed forms hide it.
func TestParseDeviceCookie(t *testing.T) {
	t.Parallel()
	tok := func() string {
		t.Helper()
		var b [32]byte
		if _, err := rand.Read(b[:]); err != nil {
			t.Fatal(err)
		}
		k, err := auth.NewToken(b)
		if err != nil {
			t.Fatal(err)
		}
		return k.Reveal()
	}
	one, two := tok(), tok()
	twenty := make([]string, 20)
	for i := range twenty {
		twenty[i] = tok()
	}
	for _, c := range []struct {
		value string
		ok    bool
	}{
		{one, true},
		{one + "." + two, true},
		{strings.Join(twenty, "."), true},
		{strings.Join(twenty, ".") + "." + one, false},
		{"", false},
		{one + ".", false},
		{"." + one, false},
		{one + "." + one, false},
		{one + "," + two, false},
		{"not a token", false},
	} {
		d, ok := app.ParseDeviceCookie(c.value)
		if ok != c.ok || ok != (tokensIn(d) > 0) {
			t.Errorf("ParseDeviceCookie(%d characters) = %d tokens, %t; want %t", len(c.value), tokensIn(d), ok, c.ok)
		}
	}
	d, _ := app.ParseDeviceCookie(one + "." + two)
	b, err := json.Marshal(struct {
		D app.DeviceCookie `json:"d"`
	}{d})
	for _, shown := range []string{fmt.Sprint(d), fmt.Sprintf("%#v %+v %q %s", d, d, d, d), string(b)} {
		if strings.Contains(shown, one) || strings.Contains(shown, two) || err != nil {
			t.Errorf("a printed DeviceCookie shows a token: %s (%v)", shown, err)
		}
	}
}

// TestDeviceSuccessResetsItsCounter: every sign-in gives the browser a new
// token for the account, its row fresh, as OWASP's device cookie protocol
// issues a new cookie after each success, judged or not; the name's
// counter stays as it was.
func TestDeviceSuccessResetsItsCounter(t *testing.T) {
	t.Parallel()
	w := newSignInWorld(t)
	alice := w.passwordAlone(t, "alice")
	mine := w.browser(t, "alice", alice.ID)
	w.setFailures(t, "alice", 40)
	for range 3 {
		w.attempt(t, from("alice", wrongPhrase, mine))
	}
	if d := w.deviceFailuresOf(t, alice.ID, mine); d != 3 {
		t.Fatalf("alice's browser holds %d failures, want 3", d)
	}
	mine = w.signedIn(t, from("alice", alicePhrase, mine), alice.ID)
	if a, d := w.failuresOf(t, "alice").Count, w.deviceFailuresOf(t, alice.ID, mine); a != 40 || d != 0 {
		t.Errorf("after her browser signed in, alice's name holds %d and her browser %d; want 40 and none", a, d)
	}

	// A sign-in the throttle never judged, as a passkey's will be, stands
	// in with Succeed: the name's counter stays, and the browser's new
	// token starts with none.
	for range 3 {
		w.attempt(t, from("alice", wrongPhrase, mine))
	}
	c, err := w.throttle.Succeed(t.Context(), alice.ID, mine)
	if err != nil {
		t.Fatal(err)
	}
	fresh := w.wantDevice(t, c, alice.ID)
	if a, d, old := w.failuresOf(t, "alice").Count, w.deviceFailuresOf(t, alice.ID, fresh), w.rowsOf(t, alice.ID, mine); a != 40 ||
		d != 0 || old != 0 {
		t.Errorf("after a sign-in the throttle never judged, alice's name holds %d, her browser's new token %d, its old "+
			"one %d rows; want 40, none and none", a, d, old)
	}
}

// TestSecondStepFailuresCount: each wrong code counts on the counter that
// judges the browser, together with the step's own try, and the second
// step is held back as the first is, its try kept for after the wait.
func TestSecondStepFailuresCount(t *testing.T) {
	t.Parallel()
	w := newSignInWorld(t)
	alice, key, _ := w.alice(t)
	tok := w.toSecondStep(t, "alice", auth.Token{})
	for range app.SecondStepTries {
		w.second(t, tok, w.wrongCode(t), firefoxOnMac)
	}
	if f := w.failuresOf(t, "alice"); f.Count != app.SecondStepTries {
		t.Errorf("alice's name holds %d failures after %d wrong codes", f.Count, app.SecondStepTries)
	}
	tok = w.toSecondStep(t, "alice", tok)
	wantResult(t, "the sixth wrong code", w.second(t, tok, w.wrongCode(t), firefoxOnMac),
		&app.WrongCode{Left: app.SecondStepTries - 1})
	if f, n := w.flowOf(t, tok), w.failuresOf(t, "alice").Count; f.Attempts != 1 || n != 6 {
		t.Errorf("the step holds %d tries and alice's name %d failures, want 1 and 6", f.Attempts, n)
	}

	wantResult(t, "the right code after 6 failures", w.second(t, tok, w.totpCode(t, key), firefoxOnMac),
		&app.Throttled{RetryAfter: 2 * time.Second})
	wantResult(t, "the password after 6 failures", w.attempt(t, from("alice", alicePhrase, app.DeviceCookie{})),
		&app.Throttled{RetryAfter: 2 * time.Second})
	if f, n := w.flowOf(t, tok), w.failuresOf(t, "alice").Count; f.Spent || f.Attempts != 1 || n != 6 {
		t.Errorf("after the held-back code, the step is spent %t with %d tries, and alice's name holds %d; want "+
			"neither touched", f.Spent, f.Attempts, n)
	}
	w.clock.set(w.now().Add(2 * time.Second))
	in := w.wantSignedIn(t, w.second(t, tok, w.totpCode(t, key), firefoxOnMac), alice.ID, auth.MethodPasswordTOTP,
		account.ScopeFull)
	if n := w.failuresOf(t, "alice").Count; n != 6 {
		t.Errorf("after the sign-in, alice's name holds %d failures, want 6: a sign-in resets none", n)
	}

	// From her own browser, wrong codes count on its counter.
	mine, _ := app.ParseDeviceCookie(in.Device.Value)
	w.clock.set(w.now().Add(time.Minute))
	need, ok := w.attempt(t, from("alice", alicePhrase, mine)).(*app.NeedSecondFactor)
	if !ok {
		t.Fatal("alice's password did not lead to a second step")
	}
	w.secondWith(t, app.CodeAttempt{Flow: token(t, need.Flow.Value), Code: w.wrongCode(t), Agent: firefoxOnMac, Device: mine})
	if a, d := w.failuresOf(t, "alice").Count, w.deviceFailuresOf(t, alice.ID, mine); a != 6 || d != 1 {
		t.Errorf("a wrong code from alice's browser: her name holds %d, the browser's %d; want 6 and 1", a, d)
	}
}

// TestThrottleNeverSleeps: a throttled answer comes at once: the bubble's
// clock has not moved.
func TestThrottleNeverSleeps(t *testing.T) {
	t.Parallel()
	inBubble(t, func(t *testing.T, s *store.Store) {
		w := newSignInWorldOn(t, s, time.Now, newCheapVerifier(t))
		w.alice(t)
		tok := w.toSecondStep(t, "alice", auth.Token{})
		w.setFailures(t, "alice", 1000)
		before := time.Now()
		wantResult(t, "the password step", w.attempt(t, from("alice", alicePhrase, app.DeviceCookie{})),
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
	t.Parallel()
	for _, c := range []struct {
		name   string
		revoke func(w *signInWorld, t *testing.T)
	}{
		{"turned off", func(w *signInWorld, t *testing.T) {
			if err := w.accounts.Disable(t.Context(), app.ByOperator{}, username(t, "alice")); err != nil {
				t.Fatal(err)
			}
			if err := w.accounts.Enable(t.Context(), app.ByOperator{}, username(t, "alice")); err != nil {
				t.Fatal(err)
			}
		}},
		{"signed out", func(w *signInWorld, t *testing.T) {
			if _, err := w.accounts.SignOutUser(t.Context(), app.ByOperator{}, username(t, "alice")); err != nil {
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
			w.setFailures(t, "alice", 50)
			if !w.judged(t, app.AccountName(alice), mine) {
				t.Fatal("before, alice's browser was not let through")
			}
			c.revoke(w, t)
			if w.judged(t, app.AccountName(alice), mine) {
				t.Error("after, alice's browser was let through, judged by no counter of her name's")
			}
			if n := count(t, w.s, `SELECT count(*) FROM device_cookies WHERE user_id = ?`, alice.ID); n != 0 {
				t.Errorf("%d rows of alice's browsers are left", n)
			}
		})
	}
}

// TestRevokeKeepsOneBrowser: revoking an account's browsers but one keeps
// the row of the token the kept cookie holds for that account, even
// expired, and none of the others; the zero DeviceCookie keeps none.
func TestRevokeKeepsOneBrowser(t *testing.T) {
	t.Parallel()
	w := newSignInWorld(t)
	alice := w.passwordAlone(t, "alice")
	bob := w.account(t, "bob", account.RoleUser, account.StateActive)
	w.password(t, bob.ID, alicePhrase)
	other := w.browser(t, "alice", alice.ID)
	// This browser holds bob's token first, then alice's.
	this := w.signedIn(t, from("alice", alicePhrase, w.browser(t, "bob", bob.ID)), alice.ID)
	w.clock.set(w.now().Add(app.DeviceLifetime))
	if err := w.throttle.RevokeDevices(t.Context(), alice.ID, this); err != nil {
		t.Fatal(err)
	}
	if kept, gone := w.rowsOf(t, alice.ID, this), w.rowsOf(t, alice.ID, other); kept != 1 || gone != 0 {
		t.Errorf("after revoking all but this browser, it has %d rows at alice and the other %d; want 1 and none", kept, gone)
	}
	if n := w.rowsOf(t, bob.ID, this); n != 1 {
		t.Errorf("bob's row went with alice's revocation: %d left", n)
	}
	if err := w.throttle.RevokeDevices(t.Context(), alice.ID, app.DeviceCookie{}); err != nil {
		t.Fatal(err)
	}
	if n := count(t, w.s, `SELECT count(*) FROM device_cookies WHERE user_id = ?`, alice.ID); n != 0 {
		t.Errorf("%d rows of alice's after revoking them all, want none", n)
	}
}

// TestDeviceRowsCapped: an account keeps the rows of the 50 browsers whose
// last sign-in is the newest: a 51st new browser drops the oldest.
func TestDeviceRowsCapped(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newSignInWorld(t)
	alice := w.passwordAlone(t, "alice")
	var browsers []app.DeviceCookie
	for range app.DevicesPerAccount {
		browsers = append(browsers, w.browser(t, "alice", alice.ID))
		w.clock.set(w.now().Add(time.Second))
	}
	// The second browser signs in again, with a new token, so the third is
	// now the one whose last sign-in is the second oldest.
	browsers[1] = w.signedIn(t, from("alice", alicePhrase, browsers[1]), alice.ID)
	w.clock.set(w.now().Add(time.Second))
	for i := range 2 {
		w.browser(t, "alice", alice.ID)
		w.clock.set(w.now().Add(time.Second))
		if n := count(t, w.s, `SELECT count(*) FROM device_cookies WHERE user_id = ?`, alice.ID); n != app.DevicesPerAccount {
			t.Errorf("after new browser number %d, alice has %d rows, want %d", app.DevicesPerAccount+i+1, n,
				app.DevicesPerAccount)
		}
	}
	for i, want := range map[int]int{0: 0, 1: 1, 2: 0, 3: 1} {
		if n := w.rowsOf(t, alice.ID, browsers[i]); n != want {
			t.Errorf("browser number %d has %d rows, want %d", i+1, n, want)
		}
	}
}

// TestExpiredDeviceIsNone: a browser whose row has expired is judged by
// the name's counter, as one that never signed in; its next sign-in makes
// its row again, as new.
func TestExpiredDeviceIsNone(t *testing.T) {
	t.Parallel()
	w := newSignInWorld(t)
	alice := w.passwordAlone(t, "alice")
	mine := w.browser(t, "alice", alice.ID)
	w.clock.set(w.now().Add(app.DeviceLifetime))
	w.setFailures(t, "alice", 50)
	wantResult(t, "the browser whose row has expired", w.attempt(t, from("alice", alicePhrase, mine)),
		&app.Throttled{RetryAfter: 5 * time.Minute})
	w.clock.set(w.now().Add(5 * time.Minute))
	fresh := w.signedIn(t, from("alice", alicePhrase, mine), alice.ID)
	d := fresh.Digests()[0]
	if n := count(t, w.s, `SELECT count(*) FROM device_cookies WHERE token_hash = ? AND user_id = ? AND created_at = ?`,
		d[:], alice.ID, ms(w.now())); n != 1 {
		t.Errorf("%d rows of the browser made again now, want 1", n)
	}
}

// TestNoDeviceWithoutASession: an account whose state admits it to no
// session gets no device cookie either.
func TestNoDeviceWithoutASession(t *testing.T) {
	t.Parallel()
	for _, st := range []account.State{account.StatePending, account.StateDisabled} {
		t.Run(st.String(), func(t *testing.T) {
			w := newSignInWorld(t)
			a := w.account(t, "alice", account.RoleUser, st)
			w.password(t, a.ID, alicePhrase)
			w.setFailures(t, "alice", 3)
			if _, in := w.attempt(t, from("alice", alicePhrase, app.DeviceCookie{})).(*app.SignedIn); in {
				t.Fatalf("a %s account signed in", st)
			}
			if n := count(t, w.s, `SELECT count(*) FROM device_cookies`); n != 0 {
				t.Errorf("%d rows of browsers after a %s account's password, want none", n, st)
			}
			if n := w.failuresOf(t, "alice").Count; n != 4 {
				t.Errorf("a %s account's name holds %d failures after its right password, want 4: one more, as a "+
					"wrong password counts", st, n)
			}
		})
	}
}

// deletingVerifier verifies with inner, after it has run then, as an
// account deleted while its password is checked.
type deletingVerifier struct {
	inner hasher
	then  func()
}

func (v deletingVerifier) Verify(ctx context.Context, p auth.Password, h auth.Hash) (auth.Verdict, error) {
	v.then()
	return v.inner.Verify(ctx, p, h)
}

func (v deletingVerifier) Hash(ctx context.Context, p auth.Password) (auth.Hash, error) {
	return v.inner.Hash(ctx, p)
}

// TestDeletedMidAttempt: an account deleted while its password is checked
// is a wrong attempt at its name, as at any name, and no error.
func TestDeletedMidAttempt(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	var w *signInWorld
	w = newSignInWorldOn(t, s, newFakeClock(at).now, deletingVerifier{inner: newCheapVerifier(t), then: func() {
		exec(t, w.s, `DELETE FROM users WHERE username = 'alice'`)
	}})
	w.passwordAlone(t, "alice")
	r, err := w.signIn.Password(t.Context(), from("alice", wrongPhrase, app.DeviceCookie{}))
	if err != nil || !sameResult(r, &app.WrongCredentials{}) {
		t.Errorf("Password = %#v, %v; want *app.WrongCredentials and no error", r, err)
	}
	if f := w.failuresOf(t, "alice"); f.Count != 1 {
		t.Errorf("the name holds %d failures, want 1, as any name's", f.Count)
	}
}

// TestThrottleSweeps: the sweeps delete a name's failures once the
// throttle has forgotten them, 500 in each transaction, and a browser's
// row once it has expired; nothing before, and nothing at all is written
// when nothing is due.
func TestThrottleSweeps(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	s, dir := newStore(t)
	c := newFakeClock(at)
	w := newSignInWorldOn(t, s, c.now, newCheapVerifier(t))
	w.clock = c
	alice := w.passwordAlone(t, "alice")
	w.browser(t, "alice", alice.ID)
	w.setFailures(t, "alice", 3)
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
			t.Errorf("%v after: the sweeps deleted %d names' failures (%v) and %d rows (%v); want %d and %d",
				step.at, f, ferr, d, derr, step.failures, step.devices)
		}
	}
	if n := count(t, s, `SELECT names FROM name_failure_count`); n != 0 {
		t.Errorf("after the sweep, the count says %d names, want 0", n)
	}

	// 1,203 forgotten names, the 501st of which the database refuses to
	// delete: the first batch of 500 is kept deleted.
	const many, refused = 1203, 500
	for i := range many {
		w.setFailuresAt(t, "forgotten "+strconv.Itoa(i), 1, start.Add(time.Duration(i)*time.Millisecond))
	}
	exec(t, s, fmt.Sprintf(`CREATE TRIGGER refuse_one BEFORE DELETE ON name_failures WHEN old.last_failed_at = %d
		BEGIN SELECT RAISE(ABORT, 'refused'); END`, ms(start)+refused))
	c.set(start.Add(48 * time.Hour))
	n, err := w.throttle.SweepFailures(t.Context())
	if err == nil || n != refused {
		t.Errorf("SweepFailures = %d, %v; want %d and the refusal", n, err, refused)
	}
	if left := count(t, s, `SELECT count(*) FROM name_failures`); left != many-refused {
		t.Errorf("%d names left, want %d", left, many-refused)
	}
	exec(t, s, `DROP TRIGGER refuse_one`)
	if n, err := w.throttle.SweepFailures(t.Context()); err != nil || n != many-refused {
		t.Errorf("SweepFailures after = %d, %v; want %d", n, err, many-refused)
	}
}

func TestNewThrottleRefuses(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	k, _ := newKeyring(t, s)
	base := baseURL(t, httpsBase)
	good := app.DefaultThrottleOptions()
	bad := good
	bad.Device.First, bad.Names = 0, 0
	for _, c := range []struct {
		name  string
		make  func() (*app.Throttle, error)
		words []string
	}{
		{"no store", func() (*app.Throttle, error) {
			return app.NewThrottle(&store.Store{}, k, base, time.Now, rand.Reader, good)
		}, []string{"store"}},
		{
			"no keyring", func() (*app.Throttle, error) { return app.NewThrottle(s, nil, base, time.Now, rand.Reader, good) },
			[]string{"keyring"},
		},
		{"no base", func() (*app.Throttle, error) {
			return app.NewThrottle(s, k, config.BaseURL{}, time.Now, rand.Reader, good)
		}, []string{"base URL"}},
		{
			"no clock", func() (*app.Throttle, error) { return app.NewThrottle(s, k, base, nil, rand.Reader, good) },
			[]string{"clock"},
		},
		{
			"no random source", func() (*app.Throttle, error) { return app.NewThrottle(s, k, base, time.Now, nil, good) },
			[]string{"random source"},
		},
		{
			"options refused", func() (*app.Throttle, error) { return app.NewThrottle(s, k, base, time.Now, rand.Reader, bad) },
			[]string{"Device.First", "Names is 0"},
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
	if _, _, err := zero.Check(t.Context(), app.UnknownName("x"), app.DeviceCookie{}); err == nil {
		t.Error("the zero Throttle's Check = nil error, want one")
	}
	if _, _, err := zero.Record(t.Context(), app.UnknownName("x"), app.DeviceCookie{}, throttle.Failed); err == nil {
		t.Error("the zero Throttle's Record = nil error, want one")
	}
	if _, err := zero.Succeed(t.Context(), 1, app.DeviceCookie{}); err == nil {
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

// TestThrottleRefusesNoAccount: an account's Who of no account, or a
// sign-in of a user ID that is not above 0, is a bug, never judged; and a
// random source that fails gives no cookie and no key.
func TestThrottleRefusesNoAccount(t *testing.T) {
	t.Parallel()
	w := newSignInWorld(t)
	none := app.AccountName(account.Account{})
	if _, admitted, err := w.throttle.Check(t.Context(), none, app.DeviceCookie{}); err == nil || admitted {
		t.Errorf("Check(AccountName of no account) = %t, %v; want an error", admitted, err)
	}
	if _, admitted, err := w.throttle.Record(t.Context(), none, app.DeviceCookie{}, throttle.Failed); err == nil || admitted {
		t.Errorf("Record(AccountName of no account) = %t, %v; want an error", admitted, err)
	}
	if _, err := w.throttle.Succeed(t.Context(), 0, app.DeviceCookie{}); err == nil {
		t.Error("Succeed(0) = nil error, want one")
	}
	broken, err := app.NewThrottle(w.s, w.keys, baseURL(t, httpsBase), w.now, failingRand{}, app.DefaultThrottleOptions())
	if err != nil {
		t.Fatal(err)
	}
	alice := w.passwordAlone(t, "alice")
	if _, err := broken.Succeed(t.Context(), alice.ID, app.DeviceCookie{}); err == nil {
		t.Error("Succeed with a random source that fails = nil error, want one")
	}
	if _, _, err := broken.Record(t.Context(), app.UnknownName("x"), app.DeviceCookie{}, throttle.Failed); err == nil {
		t.Error("Record with a random source that fails, and no key yet, = nil error, want one")
	}
	if n := count(t, w.s, `SELECT (SELECT count(*) FROM device_cookies) + (SELECT count(*) FROM throttle_key)`); n != 0 {
		t.Errorf("%d rows after a sign-in and a failure whose random bytes could not be drawn, want none", n)
	}
}
