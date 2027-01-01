// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"crypto/rand"
	"errors"
	"io"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// at is when the credential tests run, by their clock.
var at = time.Date(2026, time.November, 26, 14, 5, 7, 0, time.UTC)

// wantInvalidOf fails the test unless err is an *app.InvalidError of field and
// reason that wraps cause.
func wantInvalidOf(t *testing.T, what string, err error, field app.Field, reason app.Reason, cause error) {
	t.Helper()
	wantInvalid(t, err, field, reason)
	if !errors.Is(err, cause) {
		t.Errorf("%s: %v, want it to wrap %v", what, err, cause)
	}
}

func TestCheckPasswordRules(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	s, _ := newStore(t)
	k, _ := newKeyring(t, s)
	c := newCredentials(t, s, k, time.Now)
	alice := username(t, "alice")

	for _, tc := range []struct {
		name, password string
		reason         app.Reason
		cause          error
	}{
		{"14 characters", "abcdefghijklmn", app.TooShort, auth.ErrPasswordTooShort},
		{"14 characters, one of them two bytes", "abcdefghijklmé", app.TooShort, auth.ErrPasswordTooShort},
		{"1,025 bytes", strings.Repeat("a", 1025), app.TooLong, auth.ErrPasswordTooLong},
		{"not UTF-8", "a perfectly long pass\xffword", app.Malformed, auth.ErrPasswordNotUTF8},
		{"the username", "alice-garden-key-2026", app.NotAllowed, auth.ErrContextWord},
		{"the username, in capitals", "ALICE-garden-key-2026", app.NotAllowed, auth.ErrContextWord},
		{"the base URL's host", "my blog.example.org secret", app.NotAllowed, auth.ErrContextWord},
		{"a label of the host", "an example of a long password", app.NotAllowed, auth.ErrContextWord},
		{"the label blog", "my weblog of long words here", app.NotAllowed, auth.ErrContextWord},
		{"pisati", "pisati is a lovely place", app.NotAllowed, auth.ErrContextWord},
		{"Pisati, in another case", "a long walk to PiSaTi town", app.NotAllowed, auth.ErrContextWord},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := c.CheckPassword(tc.password, alice)
			wantInvalidOf(t, "CheckPassword", err, app.FieldPassword, tc.reason, tc.cause)
			if err != nil && strings.Contains(err.Error(), tc.password) {
				t.Errorf("the error %q repeats the password", err)
			}
		})
	}

	for _, tc := range []struct{ name, password string }{
		{"15 characters", "abcdefghijklmno"},
		{"a label of fewer than 4 characters, org", "an organised long walk"},
		{"another user's name", "bob-garden-key-2026-x"},
		{"1,024 bytes", strings.Repeat("a", 1024)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := c.CheckPassword(tc.password, alice); err != nil {
				t.Errorf("CheckPassword: %v, want the password taken", err)
			}
		})
	}

	t.Run("spaces kept", func(t *testing.T) {
		// 14 characters and a space: 15 only while the space is kept.
		const spaced = " abcdefghijklm "
		p, err := c.CheckPassword(spaced, alice)
		if err != nil {
			t.Fatalf("CheckPassword(%d characters with spaces at each end): %v", len(spaced), err)
		}
		pepper := testPepper(t)
		h, err := hashWithParams(p, pepper, auth.DefaultParams())
		if err != nil {
			t.Fatal(err)
		}
		for typed, want := range map[string]bool{
			spaced: true, strings.TrimSpace(spaced) + "  ": false, "  " + strings.TrimSpace(spaced): false,
		} {
			typedP, err := auth.ParsePassword(typed)
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := auth.Verify(typedP, pepper, h).(auth.Match); ok != want {
				t.Errorf("the password taken matches %q: %t, want %t", typed, ok, want)
			}
		}
	})

	t.Run("a host of short labels", func(t *testing.T) {
		// Each label is under 4 characters, so the host alone counts.
		short, err := app.NewCredentials(s, k, baseURL(t, "https://ab.cd.io"), time.Now, rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		_, err = short.CheckPassword("my ab.cd.io long secret", alice)
		wantInvalidOf(t, "CheckPassword with the host", err, app.FieldPassword, app.NotAllowed, auth.ErrContextWord)
		if _, err := short.CheckPassword("my ab cd io long secret", alice); err != nil {
			t.Errorf("CheckPassword with the host's short labels apart: %v, want the password taken", err)
		}
	})

	t.Run("on localhost", func(t *testing.T) {
		local, err := app.NewCredentials(s, k, baseURL(t, "http://localhost:8080"), time.Now, rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		_, err = local.CheckPassword("my localhost password", alice)
		wantInvalidOf(t, "CheckPassword on localhost", err, app.FieldPassword, app.NotAllowed, auth.ErrContextWord)
	})
}

func TestSetPassword(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	s, _ := newStore(t)
	k, _ := newKeyring(t, s)
	c := newCredentials(t, s, k, time.Now)
	addUsers(t, s, 1)
	p, err := c.CheckPassword("a long and lovely password", username(t, "user-1"))
	if err != nil {
		t.Fatal(err)
	}
	// Hashed first, outside any transaction, as every caller must.
	pepper := loadPepper(t, s, k)
	hasher := newHasher(t, pepper)
	h, err := hasher.Hash(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.SetPasswordHash(t.Context(), 1, h); err != nil {
		t.Fatalf("SetPasswordHash: %v", err)
	}
	stored, err := auth.ParseHash(storedPassword(t, s, 1))
	if err != nil {
		t.Fatalf("the stored password: %v", err)
	}
	if _, ok := auth.Verify(p, pepper, stored).(auth.Match); !ok {
		t.Error("the stored hash does not match the password")
	}

	for name, call := range map[string]func() error{
		"the zero Hash":   func() error { return c.SetPasswordHash(t.Context(), 1, auth.Hash{}) },
		"no account":      func() error { return c.SetPasswordHash(t.Context(), 99, h) },
		"the zero UserID": func() error { return c.SetPasswordHash(t.Context(), 0, h) },
	} {
		before := storedPassword(t, s, 1)
		if err := call(); err == nil {
			t.Errorf("%s: no error", name)
		}
		if storedPassword(t, s, 1) != before {
			t.Errorf("%s: the stored password changed", name)
		}
	}
}

// storedPassword returns the password hash the account id holds, "" for
// none.
func storedPassword(t *testing.T, s *store.Store, id auth.UserID) string {
	t.Helper()
	var h *string
	if err := s.DB().QueryRowContext(t.Context(), `SELECT password_hash FROM users WHERE id = ?`, id).Scan(&h); err != nil {
		t.Fatal(err)
	}
	if h == nil {
		return ""
	}
	return *h
}

// totpRow returns the TOTP columns of the account id.
func totpRow(t *testing.T, s *store.Store, id auth.UserID) (sealed []byte, last *int64) {
	t.Helper()
	if err := s.DB().QueryRowContext(t.Context(), `SELECT totp_secret, totp_last_step FROM users WHERE id = ?`, id).
		Scan(&sealed, &last); err != nil {
		t.Fatal(err)
	}
	return sealed, last
}

// totpDrift returns the drift the account id has recorded for its TOTP
// key.
func totpDrift(t *testing.T, s *store.Store, id auth.UserID) int64 {
	t.Helper()
	var d int64
	if err := s.DB().QueryRowContext(t.Context(), `SELECT totp_drift FROM users WHERE id = ?`, id).Scan(&d); err != nil {
		t.Fatal(err)
	}
	return d
}

// TestTOTPDriftRecorded: each code taken records its drift, -1 for the
// previous step's code and 0 for the current step's, in the statement
// that takes its step; a code is taken for the current step and the one
// before, and never the next, whatever drift is recorded; and a new key
// starts with none.
func TestTOTPDriftRecorded(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	k, _ := newKeyring(t, s)
	clock := newFakeClock(at)
	c := newCredentials(t, s, k, clock.now)
	addUsers(t, s, 1)
	key := activate(t, c, 1, auth.StepOf(at)-2)
	check := func(code auth.Code) bool {
		t.Helper()
		ok, err := c.CheckTOTP(t.Context(), s.Queries(), 1, code)
		if err != nil {
			t.Fatalf("CheckTOTP: %v", err)
		}
		return ok
	}
	wantRow := func(when string, step auth.Step, drift int64) {
		t.Helper()
		if _, last := totpRow(t, s, 1); last == nil || *last != int64(step) {
			t.Errorf("%s: totp_last_step = %v, want %d", when, last, step)
		}
		if d := totpDrift(t, s, 1); d != drift {
			t.Errorf("%s: totp_drift = %d, want %d", when, d, drift)
		}
	}
	step := auth.StepOf(at)

	if check(codeAt(t, key, at.Add(30*time.Second))) {
		t.Error("the next step's code passed")
	}
	wantRow("after the next step's code", step-2, 0)
	if !check(codeAt(t, key, at.Add(-30*time.Second))) {
		t.Fatal("the previous step's code did not pass")
	}
	wantRow("after the previous step's code", step-1, -1)
	if check(codeAt(t, key, at.Add(-30*time.Second))) {
		t.Error("the previous step's code passed twice")
	}
	wantRow("after the previous step's code again", step-1, -1)

	// With -1 recorded, the window is as it always is: the next step's
	// code and the code of two steps back are refused, and the current
	// step's is taken, recording 0.
	if check(codeAt(t, key, at.Add(30*time.Second))) {
		t.Error("with -1 recorded, the next step's code passed")
	}
	if !check(codeAt(t, key, at)) {
		t.Fatal("with -1 recorded, the current step's code did not pass")
	}
	wantRow("after the current step's code", step, 0)

	// A later step: -1 recorded again, and then, whatever is recorded, only
	// the current and the previous step are taken.
	later := at.Add(5 * time.Minute)
	clock.set(later)
	if !check(codeAt(t, key, later.Add(-30*time.Second))) {
		t.Fatal("a later previous step's code did not pass")
	}
	wantRow("after a later previous step's code", auth.StepOf(later)-1, -1)
	exec(t, s, `UPDATE users SET totp_last_step = ? WHERE id = 1`, int64(auth.StepOf(later))-3)
	for _, d := range []int64{-1, 0} {
		exec(t, s, `UPDATE users SET totp_drift = ? WHERE id = 1`, d)
		if check(codeAt(t, key, later.Add(-time.Minute))) {
			t.Errorf("with %d recorded, the code of two steps back passed", d)
		}
		if check(codeAt(t, key, later.Add(30*time.Second))) {
			t.Errorf("with %d recorded, the next step's code passed", d)
		}
	}

	// A new key records the drift of the code that confirmed it, in place
	// of the old key's.
	exec(t, s, `UPDATE users SET totp_drift = -1 WHERE id = 1`)
	activate(t, c, 1, auth.StepOf(later)-1)
	if d := totpDrift(t, s, 1); d != 0 {
		t.Errorf("a new key confirmed by its step's code has the drift %d recorded, want 0", d)
	}
	newKey, err := c.NewTOTPKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.ActivateTOTP(t.Context(), 1, newKey, auth.StepOf(later)-1, auth.DriftBehind); err != nil {
		t.Fatalf("ActivateTOTP: %v", err)
	}
	if d := totpDrift(t, s, 1); d != -1 {
		t.Errorf("a new key confirmed by the step before's code has the drift %d recorded, want -1", d)
	}
	for _, d := range []int64{1, -2} {
		if _, err := s.DB().ExecContext(t.Context(), `UPDATE users SET totp_drift = ? WHERE id = 1`, d); err == nil ||
			!strings.Contains(err.Error(), "CHECK") {
			t.Errorf("the database took the drift %d, which no check records (%v)", d, err)
		}
	}
}

// activate gives the account id a new TOTP key, as confirmed by a code of
// the step used, the step it was checked in, and returns the key.
func activate(t *testing.T, c *app.Credentials, id auth.UserID, used auth.Step) auth.TOTPKey {
	t.Helper()
	key, err := c.NewTOTPKey()
	if err != nil {
		t.Fatalf("NewTOTPKey: %v", err)
	}
	if err := c.ActivateTOTP(t.Context(), id, key, used, auth.DriftNone); err != nil {
		t.Fatalf("ActivateTOTP: %v", err)
	}
	return key
}

// codeAt returns key's code for the step when is in.
func codeAt(t testing.TB, key auth.TOTPKey, when time.Time) auth.Code {
	t.Helper()
	step := auth.StepOf(when)
	if step < 0 {
		t.Fatalf("%s is before 1970, which has no TOTP step", when)
		return auth.Code{}
	}
	return auth.HOTP(key, uint64(step))
}

func TestTOTPSealedAtRest(t *testing.T) {
	t.Parallel()
	s, dir := newStore(t)
	k, _ := newKeyring(t, s)
	c := newCredentials(t, s, k, func() time.Time { return at })
	addUsers(t, s, 1, 2)
	used := auth.StepOf(at) - 1
	key := activate(t, c, 1, used)

	sealed, last := totpRow(t, s, 1)
	if last == nil || *last != int64(used) {
		t.Errorf("totp_last_step = %v, want the step of the code that confirmed the key, %d", last, used)
	}
	opened, err := k.Open(sealed, app.TOTPField().Assoc(1))
	if err != nil {
		t.Fatalf("Open with TOTPField().Assoc(1): %v", err)
	}
	if string(opened) != string(key.Raw()) {
		t.Error("the sealed key opens to other bytes than the key's")
	}
	for name, assoc := range map[string][]byte{
		"another account's row": app.TOTPField().Assoc(2),
		"a flow's field":        app.FlowField().Assoc(1),
		"no associated data":    nil,
	} {
		if _, err := k.Open(sealed, assoc); !errors.Is(err, crypto.ErrNotAuthentic) {
			t.Errorf("Open for %s: %v, want ErrNotAuthentic", name, err)
		}
	}
	wantNowhere(t, dir, "the TOTP key", key.Raw(), []byte(key.Base32()), []byte(strings.ToLower(key.Base32())))
}

func TestActivateTOTPRefuses(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	k, _ := newKeyring(t, s)
	c := newCredentials(t, s, k, func() time.Time { return at })
	addUsers(t, s, 1)
	key, err := c.NewTOTPKey()
	if err != nil {
		t.Fatal(err)
	}
	none := auth.DriftNone
	for name, call := range map[string]func() error{
		"the zero key":       func() error { return c.ActivateTOTP(t.Context(), 1, auth.TOTPKey{}, auth.StepOf(at), none) },
		"no step":            func() error { return c.ActivateTOTP(t.Context(), 1, key, 0, none) },
		"no account":         func() error { return c.ActivateTOTP(t.Context(), 99, key, auth.StepOf(at), none) },
		"the zero UserID":    func() error { return c.ActivateTOTP(t.Context(), 0, key, auth.StepOf(at), none) },
		"a negative step":    func() error { return c.ActivateTOTP(t.Context(), 1, key, -1, none) },
		"a negative account": func() error { return c.ActivateTOTP(t.Context(), -1, key, auth.StepOf(at), none) },
		"a drift ahead":      func() error { return c.ActivateTOTP(t.Context(), 1, key, auth.StepOf(at), 1) },
		"a drift of two":     func() error { return c.ActivateTOTP(t.Context(), 1, key, auth.StepOf(at), -2) },
	} {
		if err := call(); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	if sealed, last := totpRow(t, s, 1); sealed != nil || last != nil {
		t.Error("a refused ActivateTOTP stored a key")
	}
}

func TestNewTOTPKey(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	k, _ := newKeyring(t, s)
	c := newCredentials(t, s, k, time.Now)
	a, err := c.NewTOTPKey()
	if err != nil {
		t.Fatal(err)
	}
	b, err := c.NewTOTPKey()
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Raw()) != 20 || string(a.Raw()) == string(b.Raw()) {
		t.Error("NewTOTPKey does not give a new key of 20 bytes each time")
	}
	for name, rnd := range map[string]io.Reader{
		"a source that fails":    failingRand{},
		"a source that runs dry": &shortRand{n: 10},
	} {
		broken, err := app.NewCredentials(s, k, baseURL(t, httpsBase), time.Now, rnd)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := broken.NewTOTPKey(); err == nil {
			t.Errorf("NewTOTPKey from %s: no error", name)
		}
		if _, err := broken.NewRecoverySet(); err == nil {
			t.Errorf("NewRecoverySet from %s: no error", name)
		}
	}
	zeros, err := app.NewCredentials(s, k, baseURL(t, httpsBase), time.Now, zeroRand{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := zeros.NewTOTPKey(); !errors.Is(err, auth.ErrInvalid) {
		t.Errorf("NewTOTPKey from a source of zeros: %v, want auth.ErrInvalid", err)
	}
	if _, err := zeros.NewRecoverySet(); !errors.Is(err, auth.ErrInvalid) {
		t.Errorf("NewRecoverySet from a source of zeros: %v, want auth.ErrInvalid", err)
	}
}

func TestCheckTOTPOnce(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	k, _ := newKeyring(t, s)
	clock := newFakeClock(at)
	c := newCredentials(t, s, k, clock.now)
	addUsers(t, s, 1, 2)
	key := activate(t, c, 1, auth.StepOf(at)-1)

	check := func(user auth.UserID, code auth.Code) bool {
		t.Helper()
		ok, err := c.CheckTOTP(t.Context(), s.Queries(), user, code)
		if err != nil {
			t.Fatalf("CheckTOTP: %v", err)
		}
		return ok
	}
	if check(1, codeAt(t, key, at.Add(-30*time.Second))) {
		t.Error("the code that confirmed the key passed again")
	}
	if !check(1, codeAt(t, key, at)) {
		t.Fatal("the code of now did not pass")
	}
	if check(1, codeAt(t, key, at)) {
		t.Error("the code of now passed twice")
	}
	if _, last := totpRow(t, s, 1); last == nil || *last != int64(auth.StepOf(at)) {
		t.Errorf("totp_last_step = %v, want the step of the code accepted, %d", last, auth.StepOf(at))
	}
	// The next step's code is refused before its step, and passes in it,
	// once; then nothing before it passes.
	if check(1, codeAt(t, key, at.Add(30*time.Second))) {
		t.Error("the next step's code passed before its step")
	}
	clock.set(at.Add(30 * time.Second))
	if !check(1, codeAt(t, key, at.Add(30*time.Second))) {
		t.Error("the next step's code did not pass in its own step")
	}
	if check(1, codeAt(t, key, at.Add(30*time.Second))) {
		t.Error("the next step's code passed twice")
	}
	if check(1, codeAt(t, key, at)) {
		t.Error("an older code passed after a newer one")
	}

	if check(1, auth.Code{}) {
		t.Error("the zero Code passed")
	}
	other, err := c.NewTOTPKey()
	if err != nil {
		t.Fatal(err)
	}
	if check(1, codeAt(t, other, at.Add(time.Minute))) {
		t.Error("another key's code passed")
	}
	if check(2, codeAt(t, key, at.Add(time.Minute))) {
		t.Error("an account with no TOTP passed")
	}
	if check(99, codeAt(t, key, at.Add(time.Minute))) {
		t.Error("an account that does not exist passed")
	}
}

// TestCheckTOTPConcurrent: checks of one code that run outside any
// transaction, each reading the key before any takes the code, still pass
// it once: the update that takes a step is one statement, which only one
// of them wins.
func TestCheckTOTPConcurrent(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	k, _ := newKeyring(t, s)
	clock := newFakeClock(at)
	c := newCredentials(t, s, k, clock.now)
	addUsers(t, s, 1)
	key := activate(t, c, 1, auth.StepOf(at)-1)
	code := codeAt(t, key, at)

	const checks = 8
	// CheckTOTP reads the clock once it has read the key: there each check
	// waits until every one has read it, so that all of them find the code
	// new, and only the update can tell them apart.
	read := newGate(t, checks)
	hold := read.wait
	clock.onRead.Store(&hold)
	var passed atomic.Int64
	together(t, checks, func() {
		ok, err := c.CheckTOTP(t.Context(), s.Queries(), 1, code)
		if err != nil {
			t.Errorf("CheckTOTP: %v", err)
		}
		if ok {
			passed.Add(1)
		}
	})
	if n := passed.Load(); n != 1 {
		t.Errorf("%d of %d checks of one code at once passed, want exactly 1", n, checks)
	}
}

// TestCheckTOTPAcrossReseal: a key re-sealed in place between a check's
// read and its update, as the re-encryption job does, is read once more,
// so a right code still passes, and only once.
func TestCheckTOTPAcrossReseal(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	k, _ := newKeyring(t, s)
	clock := newFakeClock(at)
	c := newCredentials(t, s, k, clock.now)
	addUsers(t, s, 1)
	key := activate(t, c, 1, auth.StepOf(at)-1)
	before, _ := totpRow(t, s, 1)
	reseals := 0
	// CheckTOTP reads the clock once it has read the key: the key is
	// sealed again then, the same key under a new nonce.
	reseal := func() {
		if reseals > 0 {
			return
		}
		reseals++
		again, err := k.Seal(key.Raw(), app.TOTPField().Assoc(1))
		if err != nil {
			t.Fatal(err)
		}
		exec(t, s, `UPDATE users SET totp_secret = ? WHERE id = 1`, again)
	}
	clock.onRead.Store(&reseal)
	ok, err := c.CheckTOTP(t.Context(), s.Queries(), 1, codeAt(t, key, at))
	if err != nil {
		t.Fatalf("CheckTOTP: %v", err)
	}
	if after, _ := totpRow(t, s, 1); reseals != 1 || string(after) == string(before) {
		t.Fatal("the key was not sealed again between the read and the update")
	}
	if !ok {
		t.Error("a right code was refused because its key was sealed again meanwhile")
	}
	if _, last := totpRow(t, s, 1); last == nil || *last != int64(auth.StepOf(at)) {
		t.Errorf("totp_last_step = %v, want the code's step, %d", last, auth.StepOf(at))
	}
	clock.onRead.Store(nil)
	if ok, err := c.CheckTOTP(t.Context(), s.Queries(), 1, codeAt(t, key, at)); err != nil || ok {
		t.Errorf("the same code again = %t, %v; want it refused", ok, err)
	}
}

// TestCheckTOTPForTheKeyItRead: a code is accepted only while the account
// holds the key it was checked against, so that a key replaced in the
// meantime takes no code of the key before it.
func TestCheckTOTPForTheKeyItRead(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	k, _ := newKeyring(t, s)
	clock := newFakeClock(at)
	c := newCredentials(t, s, k, clock.now)
	addUsers(t, s, 1)
	old := activate(t, c, 1, auth.StepOf(at)-1)
	var replaced bool
	// CheckTOTP reads the clock once it has read the key: the key is
	// replaced then, with an earlier step, so that only the key decides.
	replace := func() {
		if replaced {
			return
		}
		replaced = true
		activate(t, c, 1, auth.StepOf(at)-2)
	}
	clock.onRead.Store(&replace)
	ok, err := c.CheckTOTP(t.Context(), s.Queries(), 1, codeAt(t, old, at))
	if err != nil {
		t.Fatalf("CheckTOTP: %v", err)
	}
	if !replaced {
		t.Fatal("the key was never replaced")
	}
	if ok {
		t.Error("the old key's code passed after the key was replaced")
	}
	if _, last := totpRow(t, s, 1); last == nil || *last != int64(auth.StepOf(at)-2) {
		t.Errorf("totp_last_step = %v, want the new key's, %d", last, auth.StepOf(at)-2)
	}
}

// recoverySet returns a new set of recovery codes from c, failing the test
// on an error.
func recoverySet(t *testing.T, c *app.Credentials) []auth.RecoveryCode {
	t.Helper()
	set, err := c.NewRecoverySet()
	if err != nil {
		t.Fatalf("NewRecoverySet: %v", err)
	}
	return set
}

// use spends user's recovery code, outside any transaction, failing the
// test on an error, and reports whether it was one of theirs.
func use(t *testing.T, s *store.Store, c *app.Credentials, user auth.UserID, code auth.RecoveryCode) bool {
	t.Helper()
	ok, err := c.UseRecoveryCode(t.Context(), s.Queries(), user, code)
	if err != nil {
		t.Fatalf("UseRecoveryCode: %v", err)
	}
	return ok
}

// left returns how many recovery codes user has left, failing the test on
// an error.
func left(t *testing.T, c *app.Credentials, user auth.UserID) int {
	t.Helper()
	n, err := c.RecoveryCodesLeft(t.Context(), user)
	if err != nil {
		t.Fatalf("RecoveryCodesLeft: %v", err)
	}
	return n
}

func TestNewRecoverySet(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	k, _ := newKeyring(t, s)
	c := newCredentials(t, s, k, time.Now)
	set := recoverySet(t, c)
	if len(set) != auth.RecoveryCodesPerSet {
		t.Fatalf("%d codes, want %d", len(set), auth.RecoveryCodesPerSet)
	}
	seen := map[string]bool{}
	for _, code := range set {
		shown := code.Reveal()
		if seen[shown] || len(shown) != 27 {
			t.Errorf("a code shown as %d characters, or twice", len(shown))
		}
		seen[shown] = true
	}
}

func TestRecoverySetReplacesOld(t *testing.T) {
	t.Parallel()
	s, dir := newStore(t)
	k, _ := newKeyring(t, s)
	c := newCredentials(t, s, k, time.Now)
	addUsers(t, s, 1, 2)
	first, second := recoverySet(t, c), recoverySet(t, c)
	if err := c.ReplaceRecoveryCodes(t.Context(), 1, first); err != nil {
		t.Fatalf("ReplaceRecoveryCodes: %v", err)
	}
	if err := c.ReplaceRecoveryCodes(t.Context(), 2, recoverySet(t, c)); err != nil {
		t.Fatal(err)
	}
	if err := c.ReplaceRecoveryCodes(t.Context(), 1, second); err != nil {
		t.Fatalf("ReplaceRecoveryCodes again: %v", err)
	}
	if n := left(t, c, 1); n != auth.RecoveryCodesPerSet {
		t.Errorf("%d codes left after the new set, want %d", n, auth.RecoveryCodesPerSet)
	}
	for i, code := range first {
		if use(t, s, c, 1, code) {
			t.Errorf("code %d of the set replaced still works", i+1)
		}
	}
	if !use(t, s, c, 1, second[0]) {
		t.Error("a code of the new set does not work")
	}
	if n := left(t, c, 2); n != auth.RecoveryCodesPerSet {
		t.Errorf("the other account has %d codes left, want its own %d", n, auth.RecoveryCodesPerSet)
	}
	var shown [][]byte
	for _, code := range second {
		shown = append(shown, []byte(code.Reveal()), []byte(strings.ReplaceAll(code.Reveal(), "-", "")))
	}
	wantNowhere(t, dir, "the recovery codes", shown...)

	t.Run("refuses", func(t *testing.T) {
		dup := append([]auth.RecoveryCode{}, second[:auth.RecoveryCodesPerSet-1]...)
		dup = append(dup, second[0])
		withZero := append([]auth.RecoveryCode{}, second[:auth.RecoveryCodesPerSet-1]...)
		withZero = append(withZero, auth.RecoveryCode{})
		for name, set := range map[string][]auth.RecoveryCode{
			"no codes":      nil,
			"9 codes":       second[:auth.RecoveryCodesPerSet-1],
			"11 codes":      append(append([]auth.RecoveryCode{}, second...), first[0]),
			"a code twice":  dup,
			"the zero code": withZero,
		} {
			before := left(t, c, 1)
			if err := c.ReplaceRecoveryCodes(t.Context(), 1, set); err == nil {
				t.Errorf("%s: no error", name)
			}
			if n := left(t, c, 1); n != before {
				t.Errorf("%s: %d codes left, want the %d before", name, n, before)
			}
		}
		if err := c.ReplaceRecoveryCodes(t.Context(), 99, first); err == nil {
			t.Error("no account: no error")
		}
		if err := c.ReplaceRecoveryCodes(t.Context(), 0, first); err == nil {
			t.Error("the zero UserID: no error")
		}
	})
}

func TestUseRecoveryCodeOnce(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	k, _ := newKeyring(t, s)
	c := newCredentials(t, s, k, time.Now)
	addUsers(t, s, 1, 2)
	set := recoverySet(t, c)
	if err := c.ReplaceRecoveryCodes(t.Context(), 1, set); err != nil {
		t.Fatal(err)
	}
	if use(t, s, c, 2, set[1]) {
		t.Error("another account's code worked")
	}
	if use(t, s, c, 1, auth.RecoveryCode{}) {
		t.Error("the zero code worked")
	}
	typed, err := auth.ParseRecoveryCode(strings.ToLower(strings.ReplaceAll(set[1].Reveal(), "-", " ")))
	if err != nil {
		t.Fatal(err)
	}
	if !use(t, s, c, 1, typed) {
		t.Fatal("the code, as typed, did not work")
	}
	if use(t, s, c, 1, set[1]) {
		t.Error("a code worked twice")
	}

	// Released together, outside any transaction: the delete that spends a
	// code is one statement, which only one of them wins.
	const uses = 8
	var worked atomic.Int64
	together(t, uses, func() {
		ok, err := c.UseRecoveryCode(t.Context(), s.Queries(), 1, set[2])
		if err != nil {
			t.Errorf("UseRecoveryCode: %v", err)
		}
		if ok {
			worked.Add(1)
		}
	})
	if n := worked.Load(); n != 1 {
		t.Errorf("%d of %d uses of one code at once worked, want exactly 1", n, uses)
	}
}

func TestRecoveryCodesLeft(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	k, _ := newKeyring(t, s)
	c := newCredentials(t, s, k, time.Now)
	addUsers(t, s, 1)
	if n := left(t, c, 1); n != 0 {
		t.Errorf("%d codes before any set, want 0", n)
	}
	if n := left(t, c, 99); n != 0 {
		t.Errorf("%d codes for no account, want 0", n)
	}
	set := recoverySet(t, c)
	if err := c.ReplaceRecoveryCodes(t.Context(), 1, set); err != nil {
		t.Fatal(err)
	}
	for i, code := range set {
		if n := left(t, c, 1); n != auth.RecoveryCodesPerSet-i {
			t.Errorf("%d codes left after %d used, want %d", n, i, auth.RecoveryCodesPerSet-i)
		}
		use(t, s, c, 1, code)
	}
	if n := left(t, c, 1); n != 0 {
		t.Errorf("%d codes left after every one was used, want 0", n)
	}
}

func TestNewCredentialsRefuses(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	k, _ := newKeyring(t, s)
	base := baseURL(t, httpsBase)
	for name, build := range map[string]func() (*app.Credentials, error){
		"no store": func() (*app.Credentials, error) {
			return app.NewCredentials(new(store.Store), k, base, time.Now, rand.Reader)
		},
		"no keyring": func() (*app.Credentials, error) { return app.NewCredentials(s, nil, base, time.Now, rand.Reader) },
		"no base URL": func() (*app.Credentials, error) {
			return app.NewCredentials(s, k, config.BaseURL{}, time.Now, rand.Reader)
		},
		"no clock": func() (*app.Credentials, error) { return app.NewCredentials(s, k, base, nil, rand.Reader) },
		"no randomness": func() (*app.Credentials, error) {
			return app.NewCredentials(s, k, base, time.Now, nil)
		},
	} {
		if c, err := build(); err == nil || c != nil {
			t.Errorf("NewCredentials with %s = %v, %v; want nil and an error", name, c, err)
		}
	}
	for name, c := range map[string]*app.Credentials{"the zero Credentials": new(app.Credentials), "nil": nil} {
		if err := c.Made(); err == nil {
			t.Errorf("Made of %s: nil", name)
		}
		if _, err := c.CheckTOTP(t.Context(), s.Queries(), 1, auth.Code{}); err == nil {
			t.Errorf("CheckTOTP of %s: no error", name)
		}
		if _, err := c.UseRecoveryCode(t.Context(), s.Queries(), 1, auth.RecoveryCode{}); err == nil {
			t.Errorf("UseRecoveryCode of %s: no error", name)
		}
		if _, err := c.RecoveryCodesLeft(t.Context(), 1); err == nil {
			t.Errorf("RecoveryCodesLeft of %s: no error", name)
		}
		if _, err := c.CheckPassword("a long and lovely password", username(t, "alice")); err == nil {
			t.Errorf("CheckPassword of %s: no error", name)
		}
	}
	made := newCredentials(t, s, k, time.Now)
	if err := made.Made(); err != nil {
		t.Errorf("Made of Credentials NewCredentials made: %v", err)
	}
	if _, err := made.CheckTOTP(t.Context(), nil, 1, auth.Code{}); err == nil {
		t.Error("CheckTOTP with no Queries: no error")
	}
	if _, err := made.UseRecoveryCode(t.Context(), nil, 1, auth.RecoveryCode{}); err == nil {
		t.Error("UseRecoveryCode with no Queries: no error")
	}
}
