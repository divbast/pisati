// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"crypto/sha256"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// serveFirst is the refusal of a command that needs the secrets pisati
// serve makes at its first start.
const serveFirst = "pisati: nothing was changed. Start pisati serve once first: it makes the site's secrets."

// stateFiles returns each file in the state directory state, by its
// path there, with the SHA-256 of what it holds; SQLite's write-ahead
// log and its index are left out, as opening a database may make them.
func stateFiles(t *testing.T, state string) map[string][sha256.Size]byte {
	t.Helper()
	root, err := os.OpenRoot(state)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := root.Close(); err != nil {
			t.Error(err)
		}
	}()
	files := map[string][sha256.Size]byte{}
	err = fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasSuffix(path, "-wal") || strings.HasSuffix(path, "-shm") {
			return err
		}
		b, err := fs.ReadFile(root.FS(), path)
		files[path] = sha256.Sum256(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// wantUnchanged fails the test unless the state directory state holds
// the files before held, each as it was.
func wantUnchanged(t *testing.T, state string, before map[string][sha256.Size]byte) {
	t.Helper()
	after := stateFiles(t, state)
	for name, sum := range after {
		if was, ok := before[name]; !ok {
			t.Errorf("the refused command made %s", name)
		} else if was != sum {
			t.Errorf("the refused command changed %s", name)
		}
	}
	for name := range before {
		if _, ok := after[name]; !ok {
			t.Errorf("the refused command removed %s", name)
		}
	}
}

// TestCommandsNeedServeFirst: pisati user delete, role, disable, enable
// and transfer-owner, pisati federation rotate-key, and pisati settings
// add and remove of embed-hosts need the secrets pisati serve makes at
// its first start. On a database no serve has used, each is refused with
// one line that says to start serve once, and makes nothing: no main key,
// no pepper, no other change to the state directory. Once serve has
// started, each works.
func TestCommandsNeedServeFirst(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	s.env["PISATI_SERVER_BASE_URL"] = "https://blog.example"
	s.mustRun(t, "migrate")
	commands := [][]string{
		{"user", "delete", "alice"},
		{"federation", "rotate-key", "site"},
		{"user", "role", "alice", "trusted"},
		{"user", "disable", "alice"},
		{"user", "enable", "alice"},
		{"user", "transfer-owner", "bob"},
		{"settings", "add", "embed-hosts", "player.example.org"},
		{"settings", "remove", "embed-hosts", "player.example.org"},
	}

	before := stateFiles(t, s.state)
	for _, args := range commands {
		wantRefused(t, s.run(t, args...), serveFirst)
	}
	wantUnchanged(t, s.state, before)
	if _, err := os.Lstat(filepath.Join(s.state, "keys", "main.key")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a refused command made the main key (%v)", err)
	}
	if n := query(t, s.state, `SELECT count(*) FROM password_pepper`); n != 0 {
		t.Errorf("%d peppers after the first refusals, want none", n)
	}

	// An account command makes the main key and the security log's key,
	// but not the pepper: the commands are still refused.
	makeAccount(t, s, "olga", account.RoleOwner, account.StateActive)
	makeAccount(t, s, "alice", account.RoleUser, account.StateActive)
	makeAccount(t, s, "bob", account.RoleAdmin, account.StateActive)
	execIn(t, s.state, `UPDATE users SET enrolled_at = 1 WHERE username = 'bob'`)
	before = stateFiles(t, s.state)
	for _, args := range commands {
		wantRefused(t, s.run(t, args...), serveFirst)
	}
	wantUnchanged(t, s.state, before)
	if n := query(t, s.state, `SELECT count(*) FROM password_pepper`); n != 0 {
		t.Errorf("%d peppers after the refusals, want none", n)
	}
	if n := query(t, s.state, `SELECT count(*) FROM local_actors`); n != 0 {
		t.Errorf("%d actor rows after the refusals, want none", n)
	}

	if code := s.serve(t).stop(); code != 0 {
		t.Fatalf("serve exited %d", code)
	}
	if n := query(t, s.state, `SELECT count(*) FROM password_pepper`); n != 1 {
		t.Fatalf("%d peppers after serve's first start, want 1", n)
	}
	for _, args := range [][]string{
		{"user", "role", "alice", "trusted"},
		{"user", "disable", "alice"},
		{"user", "enable", "alice"},
		{"settings", "add", "embed-hosts", "player.example.org"},
		{"settings", "remove", "embed-hosts", "player.example.org"},
		{"user", "delete", "alice"},
		{"federation", "rotate-key", "site"},
		{"user", "transfer-owner", "bob"},
	} {
		s.mustRun(t, args...)
	}
	if n := query(t, s.state, `SELECT count(*) FROM users WHERE username = 'bob' AND role = 'owner'`); n != 1 {
		t.Error("bob does not own the site after pisati user transfer-owner")
	}
	if n := query(t, s.state, `SELECT count(*) FROM users WHERE username = 'alice'`); n != 0 {
		t.Error("alice is still there after pisati user delete")
	}
	if n := query(t, s.state, `SELECT count(*) FROM local_actors WHERE blog_id IS NULL`); n != 1 {
		t.Errorf("%d site actors after rotate-key site, want 1", n)
	}
}
