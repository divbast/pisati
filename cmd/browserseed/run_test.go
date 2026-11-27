// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/config"
	"github.com/divbast/pisati/internal/core/auth"
	"github.com/divbast/pisati/internal/crypto"
	"github.com/divbast/pisati/internal/store"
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
// the state directory, as pisati serve opens them; and the idle limit is
// Pisati's own.
func TestRunHashesUnderTheDatabasesPepper(t *testing.T) {
	dir := migrated(t)
	passwords := []string{"correct horse battery staple", "another long password, with spaces "}
	in, err := json.Marshal(passwords)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run(t.Context(), []string{dir.String()}, bytes.NewReader(in), &out); err != nil {
		t.Fatalf("run: %v", err)
	}
	var got seeded
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatalf("the output %q: %v", out.String(), err)
	}
	if got.SessionIdleMilliseconds != auth.IdleLimit.Milliseconds() || got.SessionIdleMilliseconds != time.Hour.Milliseconds() {
		t.Errorf("sessionIdleMilliseconds = %d, want the idle limit, an hour", got.SessionIdleMilliseconds)
	}
	if len(got.Hashes) != len(passwords) {
		t.Fatalf("%d hashes, want %d", len(got.Hashes), len(passwords))
	}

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
	pepper, err := app.LoadPepper(t.Context(), s, k, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	h, err := app.NewHasher(t.Context(), pepper, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	for i, typed := range passwords {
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

func TestRunRefuses(t *testing.T) {
	dir := migrated(t)
	for _, tc := range []struct {
		name string
		args []string
		in   string
	}{
		{"no state directory", nil, `["correct horse battery staple"]`},
		{"two arguments", []string{dir.String(), dir.String()}, `["correct horse battery staple"]`},
		{"a state directory that is not a full path", []string{"state"}, `["correct horse battery staple"]`},
		{"not JSON", []string{dir.String()}, `correct horse battery staple`},
		{"not an array of strings", []string{dir.String()}, `[1]`},
		{"more after the array", []string{dir.String()}, `["correct horse battery staple"] []`},
		{"a password Pisati refuses", []string{dir.String()}, `["short"]`},
		{"no database", []string{t.TempDir()}, `["correct horse battery staple"]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			if err := run(t.Context(), tc.args, strings.NewReader(tc.in), &out); err == nil || out.Len() != 0 {
				t.Errorf("run = %v, writing %q; want an error and nothing written", err, out.String())
			}
		})
	}
}
