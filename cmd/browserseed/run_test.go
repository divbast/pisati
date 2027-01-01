// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// migrated returns a state directory holding a database that pisati
// migrate would have made, and nothing else.
func migrated(t *testing.T) config.StateDir {
	t.Helper()
	dir, err := config.ParseStateDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	lock, err := store.AcquireLock(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(t.Context(), store.DatabasePath(dir))
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = s.Migrate(t.Context(), lock)
	if err := errors.Join(err, s.Close(), lock.Release()); err != nil {
		t.Fatal(err)
	}
	return dir
}

// TestRunHashesUnderTheDatabasesPepper: each password's hash checks under
// the pepper the database holds, opened with the main key generated in
// the state directory, as pisati serve opens them; an account with no
// password gets no hash; and the idle limit is Pisati's own.
func TestRunHashesUnderTheDatabasesPepper(t *testing.T) {
	testtier.Slow(t)
	dir := migrated(t)
	passwords := []string{"correct horse battery staple", "", "another long password, with spaces "}
	people := make([]person, 0, len(passwords))
	for i, p := range passwords {
		people = append(people, person{Username: fmt.Sprintf("someone-%d", i), Password: p})
	}
	got := seed(t, dir, people)
	if got.SessionIdleMilliseconds != auth.IdleLimit.Milliseconds() || got.SessionIdleMilliseconds != time.Hour.Milliseconds() {
		t.Errorf("sessionIdleMilliseconds = %d, want the idle limit, an hour", got.SessionIdleMilliseconds)
	}
	if len(got.Hashes) != len(passwords) {
		t.Fatalf("%d hashes, want %d", len(got.Hashes), len(passwords))
	}
	s, k := opened(t, dir)
	pepper, err := app.LoadPepper(t.Context(), s, k, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	h, err := app.NewHasher(t.Context(), pepper, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	for i, typed := range passwords {
		if typed == "" {
			if got.Hashes[i] != "" {
				t.Errorf("hash %d = %q for an account with no password, want none", i+1, got.Hashes[i])
			}
			continue
		}
		stored, err := auth.ParseHash(got.Hashes[i])
		if err != nil {
			t.Fatalf("hash %d: %v", i+1, err)
		}
		p, err := auth.ParsePassword(typed)
		if err != nil {
			t.Fatal(err)
		}
		if v, err := h.Verify(t.Context(), p, stored); err != nil || v != (auth.Match{}) {
			t.Errorf("hash %d checks its password under the database's pepper as %#v, %v; want a Match", i+1, v, err)
		}
	}
}

// TestRunBeginsEachSecurityLog: each account it makes has a security log
// that Pisati began, under the key the database seals, so the chain
// check Pisati runs every day, as serve runs it, finds none broken and
// logs nothing.
func TestRunBeginsEachSecurityLog(t *testing.T) {
	testtier.Slow(t)
	dir := migrated(t)
	seed(t, dir, []person{{Username: "robin", Password: longEnough}, {Username: "nina"}})
	s, k := opened(t, dir)
	var created int
	if err := s.DB().QueryRowContext(t.Context(), `SELECT count(*) FROM security_events e JOIN users u ON u.id = e.user_id
		WHERE e.kind = 'account-created' AND e.seq = 1 AND u.username IN ('robin', 'nina')`).Scan(&created); err != nil {
		t.Fatal(err)
	}
	if created != 2 {
		t.Errorf("%d of the 2 accounts have a security log that begins with account-created", created)
	}
	key, err := app.LoadLogKey(t.Context(), s, k, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var logged bytes.Buffer
	l, err := app.NewSecurityLog(app.SecurityLogDeps{
		Store: s, Key: key, Clock: time.Now, Rand: rand.Reader, Logger: slog.New(slog.NewTextHandler(&logged, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	broken, err := l.CheckChains(t.Context())
	if err != nil || broken != 0 || logged.Len() != 0 {
		t.Errorf("CheckChains = %d, %v, logging %q; want no chain broken and nothing logged", broken, err, logged.String())
	}
}

// TestRunMakesNothingForARefusedAccount: every account is read before
// any is made, so one Pisati refuses, even the last, leaves no account in
// the database, nor any security log.
func TestRunMakesNothingForARefusedAccount(t *testing.T) {
	dir := migrated(t)
	in := accounts(t, person{Username: "robin", Password: longEnough}, person{Username: "nina", Password: tooShort})
	var out bytes.Buffer
	if err := run(t.Context(), []string{dir.String(), base}, strings.NewReader(in), &out, time.Now); err == nil {
		t.Fatal("run took a password Pisati refuses")
	}
	s, _ := opened(t, dir)
	var users, events int
	if err := s.DB().QueryRowContext(t.Context(), `SELECT (SELECT count(*) FROM users), (SELECT count(*) FROM security_events)`).
		Scan(&users, &events); err != nil {
		t.Fatal(err)
	}
	if users != 0 || events != 0 {
		t.Errorf("a refused account left %d accounts and %d security log entries, want none", users, events)
	}
}

// seed runs browserseed on dir for people, at a loopback base URL, and
// returns what it wrote.
func seed(t *testing.T, dir config.StateDir, people []person) seeded {
	t.Helper()
	var out bytes.Buffer
	if err := run(t.Context(), []string{dir.String(), base}, strings.NewReader(accounts(t, people...)), &out,
		time.Now); err != nil {
		t.Fatalf("run: %v", err)
	}
	var got seeded
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("the output %q: %v", out.String(), err)
	}
	return got
}

// opened returns the database in dir and its keyring, opened with the
// main key generated in the state directory, as pisati serve opens them.
func opened(t *testing.T, dir config.StateDir) (*store.Store, *crypto.Keyring) {
	t.Helper()
	root, err := os.OpenRoot(dir.String())
	if err != nil {
		t.Fatal(err)
	}
	key, err := crypto.LoadMainKey(t.Context(), config.Generated{}, nil, root, slog.New(slog.DiscardHandler))
	if err := errors.Join(err, root.Close()); err != nil {
		t.Fatalf("the main key it generated: %v", err)
	}
	s, err := store.Open(t.Context(), store.DatabasePath(dir))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	k, err := crypto.OpenKeyring(t.Context(), s, key, app.SealedFields()...)
	if err != nil {
		t.Fatal(err)
	}
	return s, k
}

// longEnough is a password Pisati takes, and tooShort one it refuses.
const (
	longEnough = "correct horse battery staple"
	tooShort   = "short"
)

// base is the base URL the tests give, as the browser suite's Pisati has
// one.
const base = "http://127.0.0.1:8080"

func TestRunRefuses(t *testing.T) {
	testtier.Slow(t)
	dir := migrated(t)
	robin := accounts(t, person{Username: "robin", Password: longEnough})
	for _, tc := range []struct {
		name string
		args []string
		in   string
	}{
		{"no state directory", nil, robin},
		{"no base URL", []string{dir.String()}, robin},
		{"three arguments", []string{dir.String(), base, base}, robin},
		{"a state directory that is not a full path", []string{"state", base}, robin},
		{"a base URL Pisati refuses", []string{dir.String(), "http://example.org"}, robin},
		{"not JSON", []string{dir.String(), base}, `correct horse battery staple`},
		{"not an array of accounts", []string{dir.String(), base}, `["correct horse battery staple"]`},
		{"an account with a field it does not know", []string{dir.String(), base}, `[{"username": "robin", "role": "admin"}]`},
		{"more after the array", []string{dir.String(), base}, robin + ` []`},
		{"a password Pisati refuses", []string{dir.String(), base}, accounts(t, person{Username: "robin", Password: tooShort})},
		{"a username Pisati refuses", []string{dir.String(), base}, `[{"username": "admin"}]`},
		{"a username twice", []string{dir.String(), base}, `[{"username": "robin"}, {"username": "robin"}]`},
		{"no database", []string{t.TempDir(), base}, robin},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			if err := run(t.Context(), tc.args, strings.NewReader(tc.in), &out, time.Now); err == nil || out.Len() != 0 {
				t.Errorf("run = %v, writing %q; want an error and nothing written", err, out.String())
			}
		})
	}
}

// accounts returns people as browserseed reads them from stdin: a JSON
// array of objects, each with a username and a password. Each is written
// from a map, not a struct, as a struct marshalled with a field named for
// a password is taken for a secret leaving the program.
func accounts(t *testing.T, people ...person) string {
	t.Helper()
	list := make([]map[string]string, 0, len(people))
	for _, p := range people {
		pw := p.Password
		list = append(list, map[string]string{"username": p.Username, "password": pw})
	}
	in, err := json.Marshal(list)
	if err != nil {
		t.Fatal(err)
	}
	return string(in)
}
