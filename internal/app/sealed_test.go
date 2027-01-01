// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/riverqueue/river"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/jobs"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/throttle"
)

// TestSealedFieldsListTheFederationKey: the key an actor signs with is a
// sealed field of local_actors, in the list a rotation and a first start
// read, and a row's key opens only for that row.
func TestSealedFieldsListTheFederationKey(t *testing.T) {
	t.Parallel()
	f := app.FederationKeyField()
	if want := (crypto.Field{Table: "local_actors", IDColumn: "id", Column: "private_key"}); f != want {
		t.Errorf("FederationKeyField = %v, want %v", f, want)
	}
	if !slices.Contains(app.SealedFields(), f) {
		t.Error("SealedFields leaves out the federation key, so a rotation would not seal it again")
	}
	if string(f.Assoc(1)) == string(f.Assoc(2)) {
		t.Error("two actors' keys share their associated data")
	}
}

func TestSealedFields(t *testing.T) {
	t.Parallel()
	want := []crypto.Field{
		{Table: "users", IDColumn: "id", Column: "totp_secret"},
		{Table: "flows", IDColumn: "id", Column: "payload"},
		{Table: "throttle_key", IDColumn: "id", Column: "sealed"},
		{Table: "password_pepper", IDColumn: "id", Column: "sealed"},
		{Table: "security_log_key", IDColumn: "id", Column: "sealed"},
		{Table: "local_actors", IDColumn: "id", Column: "private_key"},
		{Table: "mail_key", IDColumn: "id", Column: "sealed"},
		{Table: "account_addresses", IDColumn: "user_id", Column: "address"},
		{Table: "address_changes", IDColumn: "id", Column: "new_address"},
		{Table: "address_changes", IDColumn: "id", Column: "old_address"},
		{Table: "subscribers", IDColumn: "id", Column: "address"},
		{Table: "blog_reply_to", IDColumn: "blog_id", Column: "address"},
	}
	got := app.SealedFields()
	if !slices.Equal(got, want) {
		t.Fatalf("SealedFields = %v, want %v", got, want)
	}
	if app.TOTPField() != want[0] || app.FlowField() != want[1] || app.ThrottleKeyField() != want[2] ||
		app.PepperField() != want[3] || app.LogKeyField() != want[4] || app.FederationKeyField() != want[5] {
		t.Errorf("TOTPField, FlowField, ThrottleKeyField, PepperField = %v, %v, %v, %v; want %v", app.TOTPField(),
			app.FlowField(), app.ThrottleKeyField(), app.PepperField(), want)
	}
	got[0].Column = "changed"
	if app.SealedFields()[0] != want[0] {
		t.Error("a change to the list SealedFields returned changed the next one")
	}
	// Each opens only in its own row of its own column.
	seen := map[string]bool{}
	for _, f := range want {
		if a := string(f.Assoc(1)); seen[a] {
			t.Errorf("%v shares its associated data with another field", f)
		} else {
			seen[a] = true
		}
	}
}

// keyIDOf returns the ID of the data key a sealed value names, in bytes 1
// to 4.
func keyIDOf(t *testing.T, sealed []byte) string {
	t.Helper()
	if len(sealed) < 5 {
		t.Fatalf("a sealed value of %d bytes, shorter than its header", len(sealed))
	}
	return string(sealed[1:5])
}

func TestReencryptsSealedFields(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	k, _ := newKeyring(t, s)
	c := newCredentials(t, s, k, func() time.Time { return at })
	clock := newFakeClock(at)
	flows := newFlows(t, s, k, clock.now, httpsBase)
	const accounts = 3
	users := []auth.UserID{1, 2, 3}
	addUsers(t, s, users...)
	keys := map[auth.UserID]auth.TOTPKey{}
	for _, u := range users {
		keys[u] = activate(t, c, u, auth.StepOf(at)-1)
	}
	type started struct {
		tok   auth.Token
		kind  app.FlowKind
		state app.FlowState
	}
	var begun []started
	for _, st := range []app.FlowState{
		&app.SecondStepState{First: app.FirstPassword}, confirmedSetup(t), totpSetup(t),
	} {
		kind := app.FlowSecondStep
		if _, ok := st.(*app.TOTPSetupState); ok {
			kind = app.FlowTOTPSetup
		}
		ck, err := flows.Start(t.Context(), auth.Token{}, kind, app.ForUser(1), firefoxOnMac, st)
		if err != nil {
			t.Fatal(err)
		}
		begun = append(begun, started{token(t, ck.Value), kind, st})
	}
	before := sealedValues(t, s)
	if len(before) != accounts+len(begun) {
		t.Fatalf("%d sealed values, want %d", len(before), accounts+len(begun))
	}
	old := keyIDOf(t, before[0])

	synctest.Test(t, func(t *testing.T) {
		re, err := crypto.NewReencrypter(k, app.SealedFields()...)
		if err != nil {
			t.Fatalf("NewReencrypter: %v", err)
		}
		if err := crypto.Rotate(t.Context(), s, k, jobsWith(t, s, re, slog.New(slog.DiscardHandler))); err != nil {
			t.Fatalf("Rotate: %v", err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		logs := &logBuffer{}
		runner := jobsWith(t, s, re, slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
		go func() { done <- runner.Run(ctx) }()
		time.Sleep(jobs.DefaultOptions().Poll)
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run: %v", err)
		}
		for line := range strings.SplitSeq(strings.TrimSpace(logs.String()), "\n") {
			if strings.Contains(line, `"level":"WARN`) || strings.Contains(line, `"level":"ERROR`) {
				t.Errorf("the jobs logged at Warn or above: %s", line)
			}
		}
	})

	var state string
	if err := s.DB().QueryRowContext(t.Context(), `SELECT state FROM river_job WHERE kind = 'crypto.reencrypt'`).
		Scan(&state); err != nil || state != "completed" {
		t.Fatalf("the re-encryption job is %q (%v), want completed", state, err)
	}
	probe, err := k.Seal([]byte("probe"), []byte("probe"))
	if err != nil {
		t.Fatal(err)
	}
	newest := keyIDOf(t, probe)
	if newest == old {
		t.Fatal("the rotation made no new primary key")
	}
	for i, sealed := range sealedValues(t, s) {
		if id := keyIDOf(t, sealed); id != newest {
			t.Errorf("sealed value %d is under the key %x, want the new primary %x", i+1, id, newest)
		}
	}
	// Each still opens, through the use cases that read it.
	for _, u := range users {
		if ok, err := c.CheckTOTP(t.Context(), s.Queries(), u, codeAt(t, keys[u], at)); err != nil || !ok {
			t.Errorf("after the rotation, account %d's code: %t, %v; want it to pass", u, ok, err)
		}
	}
	for i, st := range begun {
		f, ok, err := flows.Load(t.Context(), st.tok, st.kind)
		if err != nil || !ok || !sameState(f.State, st.state) {
			t.Errorf("after the rotation, flow %d loads %+v, %t, %v; want its state whole", i+1, f, ok, err)
		}
	}
}

// sealedValues returns every value of the sealed fields: the TOTP keys in
// the order of their accounts, then the flows' payloads in theirs.
func sealedValues(t *testing.T, s *store.Store) [][]byte {
	t.Helper()
	var all [][]byte
	for _, q := range []string{
		`SELECT totp_secret FROM users WHERE totp_secret IS NOT NULL ORDER BY id`,
		`SELECT payload FROM flows ORDER BY id`,
	} {
		rows, err := s.DB().QueryContext(t.Context(), q)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var b []byte
			if err := rows.Scan(&b); err != nil {
				t.Fatal(errors.Join(err, rows.Close()))
			}
			all = append(all, b)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			t.Fatal(err)
		}
	}
	return all
}

// jobsWith returns a jobs Client of s with re registered for its jobs,
// logging to log.
func jobsWith(t testing.TB, s *store.Store, re *crypto.Reencrypter, log *slog.Logger) *jobs.Client {
	t.Helper()
	workers := river.NewWorkers()
	if err := river.AddWorkerSafely(workers, re); err != nil {
		t.Fatal(err)
	}
	c, err := jobs.New(jobs.Deps{
		Store: s, Workers: workers, Clock: time.Now, Rand: rand.Reader, Log: log,
		Options: jobs.DefaultOptions(),
	})
	if err != nil {
		t.Fatalf("jobs.New: %v", err)
	}
	return c
}

// TestOpenKeyringRefusesLostDataKeys: with Pisati's own fields, a database
// that has lost its data keys, but still holds what they sealed, is
// refused rather than given new keys that open none of it.
func TestOpenKeyringRefusesLostDataKeys(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		seal  func(t *testing.T, s *store.Store, k *crypto.Keyring)
		field string
	}{
		{"a sealed TOTP key", func(t *testing.T, s *store.Store, k *crypto.Keyring) {
			addUsers(t, s, 1)
			activate(t, newCredentials(t, s, k, time.Now), 1, auth.StepOf(at))
		}, "users.totp_secret"},
		{"a sealed flow", func(t *testing.T, s *store.Store, k *crypto.Keyring) {
			if _, err := newFlows(t, s, k, time.Now, httpsBase).Start(t.Context(), auth.Token{}, app.FlowSecondStep,
				app.ForNoUser(), firefoxOnMac, &app.SecondStepState{First: app.FirstProvider}); err != nil {
				t.Fatal(err)
			}
		}, "flows.payload"},
		{"the sealed throttle key", func(t *testing.T, s *store.Store, k *crypto.Keyring) {
			th, err := app.NewThrottle(s, k, baseURL(t, httpsBase), time.Now, rand.Reader, app.DefaultThrottleOptions())
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := th.Record(t.Context(), app.UnknownName("someone"), app.DeviceCookie{}, throttle.Failed); err != nil {
				t.Fatal(err)
			}
		}, "throttle_key.sealed"},
		{"the sealed pepper", func(t *testing.T, s *store.Store, k *crypto.Keyring) {
			loadPepper(t, s, k)
		}, "password_pepper.sealed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := newStore(t)
			k, _ := newKeyring(t, s)
			tc.seal(t, s, k)
			exec(t, s, `DELETE FROM keyset`)
			_, err := crypto.OpenKeyring(t.Context(), s, newMainKey(t), app.SealedFields()...)
			if !errors.Is(err, crypto.ErrKeysetDamaged) {
				t.Fatalf("OpenKeyring = %v, want ErrKeysetDamaged", err)
			}
			for _, want := range []string{tc.field, s.Path(), "Restore the database from a backup, with the main key"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("OpenKeyring's error %q does not name %q", err, want)
				}
			}
			if n := countRows(t, s, `SELECT count(*) FROM keyset`); n != 0 {
				t.Errorf("the refused OpenKeyring made %d keyset rows", n)
			}
		})
	}

	t.Run("both empty", func(t *testing.T) {
		s, _ := newStore(t)
		newKeyring(t, s)
		addUsers(t, s, 1)
		exec(t, s, `DELETE FROM keyset`)
		if _, err := crypto.OpenKeyring(t.Context(), s, newMainKey(t), app.SealedFields()...); err != nil {
			t.Fatalf("OpenKeyring with no sealed value: %v", err)
		}
		if n := countRows(t, s, `SELECT count(*) FROM keyset`); n != 1 {
			t.Errorf("%d keyset rows, want the new one", n)
		}
	})
}

// countRows returns the one integer query gives.
func countRows(t *testing.T, s *store.Store, query string) int {
	t.Helper()
	var n int
	if err := s.DB().QueryRowContext(t.Context(), query).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
