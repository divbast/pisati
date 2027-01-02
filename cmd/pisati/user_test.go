// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// wantRefused fails the test unless r exited 1 with nothing on stdout and
// line, alone, on stderr.
func wantRefused(t *testing.T, r result, line string) {
	t.Helper()
	if r.code != 1 || r.stdout != "" || r.line(t) != line {
		t.Errorf("exit %d, stdout %q, stderr %q; want 1, nothing, and %q", r.code, r.stdout, r.stderr, line)
	}
}

// logged is what one record of the operator's log, as the commands write
// it to stderr, must hold: its level, its message, and each of fields'
// keys with its value.
type logged struct {
	level, msg string
	fields     map[string]string
}

// wantSaidLogging fails the test unless r exited 0 with out on stdout,
// and on stderr exactly the records want, in order, each one JSON record,
// but the history's "admin change" lines.
func wantSaidLogging(t *testing.T, r result, out string, want ...logged) {
	t.Helper()
	if r.code != 0 || r.stdout != out {
		t.Errorf("exit %d, stdout %q, stderr %q; want 0 and %q", r.code, r.stdout, r.stderr, out)
	}
	var got []map[string]any
	for line := range strings.Lines(r.stderr) {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Errorf("stderr holds %q, which is not one JSON record: %v", line, err)
			continue
		}
		// The history's line for a change is pinned by the app's tests.
		if rec["msg"] == "admin change" {
			continue
		}
		got = append(got, rec)
	}
	if len(got) != len(want) {
		t.Errorf("stderr holds %d records, want %d:\n%s", len(got), len(want), r.stderr)
		return
	}
	for i, w := range want {
		if got[i]["level"] != w.level || got[i]["msg"] != w.msg {
			t.Errorf("record %d is %v %q, want %s %q", i+1, got[i]["level"], got[i]["msg"], w.level, w.msg)
		}
		for k, v := range w.fields {
			if fmt.Sprint(got[i][k]) != v {
				t.Errorf("record %d: %s = %v, want %q", i+1, k, got[i][k], v)
			}
		}
	}
}

// endedRecords returns n records of sessions of the account whose public
// ID is acct ended for reason, as the commands log them.
func endedRecords(acct account.PublicID, reason string, n int) []logged {
	out := make([]logged, n)
	for i := range out {
		out[i] = logged{level: "INFO", msg: "session ended", fields: map[string]string{
			"account": acct.String(), "reason": reason,
		}}
	}
	return out
}

// wantSaid fails the test unless r exited 0 with out on stdout and
// nothing on stderr.
func wantSaid(t *testing.T, r result, out string) {
	t.Helper()
	if r.code != 0 || r.stdout != out || r.stderr != "" {
		t.Errorf("exit %d, stdout %q, stderr %q; want 0, %q and nothing on stderr", r.code, r.stdout, r.stderr, out)
	}
}

func TestUserListShow(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	s.migrate(t)
	wantSaid(t, s.run(t, "user", "list"), "There are no accounts yet.\n")

	alice := makeAccount(t, s, "alice", account.RoleOwner, account.StateActive)
	bob := makeAccount(t, s, "bob", account.RoleUser, account.StatePending)
	const hash = "$argon2id$v=19$m=65536,t=2,p=1$c2FsdA$aGFzaA"
	execIn(t, s.state, `UPDATE users SET password_hash = ? WHERE id = ?`, hash, bob.ID)
	execIn(t, s.state, `UPDATE users SET totp_secret = x'0102' WHERE id = ?`, alice.ID)
	for _, id := range []string{"p1", "p2"} {
		execIn(t, s.state, `INSERT INTO passkeys (public_id, user_id, credential_id, credential, name, created_at)
			VALUES (?, ?, ?, x'00', 'Passkey', 1)`, id, bob.ID, []byte(id))
	}
	execIn(t, s.state, `INSERT INTO oidc_identities (user_id, issuer, subject, created_at) VALUES (?, 'https://id.example', 's', 1)`, bob.ID)

	r := s.mustRun(t, "user", "list")
	var rows [][]string
	for line := range strings.Lines(r.stdout) {
		rows = append(rows, strings.Fields(line))
	}
	want := [][]string{
		{"Username", "Role", "State", "Created", "ID"},
		append([]string{"alice", "owner", "active"}, append(strings.Fields(when(alice.Created)), alice.PublicID.String())...),
		append([]string{"bob", "user", "pending"}, append(strings.Fields(when(bob.Created)), bob.PublicID.String())...),
	}
	if !slices.EqualFunc(rows, want, slices.Equal) || r.stderr != "" {
		t.Errorf("pisati user list = %q, %q; want the rows %q", r.stdout, r.stderr, want)
	}
	if !strings.HasSuffix(when(alice.Created), " UTC") || strings.Count(when(alice.Created), " ") != 4 {
		t.Errorf("a time is written %q, want as in 26 November 2026, 14:05 UTC", when(alice.Created))
	}

	// bob's link counts only while the site offers its provider.
	r = s.mustRun(t, "user", "show", "bob")
	wantSaid(t, r, "Username: bob\nRole: user\nState: pending\nCreated: "+when(bob.Created)+"\nPasskeys: 2\nPassword: yes\n"+
		"Authenticator app: no\nLinked provider accounts: 0\n")
	withProvider(s, "https://id.example", writeClientSecret(t, clientSecretSeed+"\n", 0o400))
	r = s.mustRun(t, "user", "show", "bob")
	wantSaid(t, r, "Username: bob\nRole: user\nState: pending\nCreated: "+when(bob.Created)+"\nPasskeys: 2\nPassword: yes\n"+
		"Authenticator app: no\nLinked provider accounts: 1\n")
	for _, secret := range []string{"argon2id", "c2FsdA", "aGFzaA", "0102"} {
		if strings.Contains(r.stdout, secret) {
			t.Errorf("pisati user show prints %q, part of a secret", secret)
		}
	}
	wantSaid(t, s.run(t, "user", "show", "Alice"), "Username: alice\nRole: owner\nState: active\nCreated: "+
		when(alice.Created)+"\nPasskeys: 0\nPassword: no\nAuthenticator app: yes\nLinked provider accounts: 0\n")

	for _, tc := range []struct{ name, line string }{
		{"nobody-here", "pisati: there is no account with the username nobody-here. Run pisati user list to see every account."},
		{"Bad_Name", `pisati: "Bad_Name" is not a username, so no account has it: a username holds only the letters a to z, ` +
			"digits and single hyphens, not at the start or end."},
		{"x", `pisati: "x" is not a username, so no account has it: a username has 2 to 30 characters.`},
		{"admin", "pisati: no account has the username admin: Pisati keeps that name for itself."},
	} {
		wantRefused(t, s.run(t, "user", "show", tc.name), tc.line)
	}
	if r := s.run(t, "user", "show"); r.code != 2 {
		t.Errorf("pisati user show with no username exited %d, want 2", r.code)
	}
}

func TestUserRoleDisableEnable(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	s.mustRun(t, "migrate")
	makeAccount(t, s, "alice", account.RoleOwner, account.StateActive)
	bob := makeAccount(t, s, "bob", account.RoleUser, account.StateActive)
	makeAccount(t, s, "carol", account.RoleUser, account.StatePending)
	s.servedOnce(t)

	wantSaidLogging(t, s.run(t, "user", "role", "bob", "admin"), "The account bob now has the role admin.\n")
	if n := query(t, s.state, `SELECT count(*) FROM users WHERE username = 'bob' AND role = 'admin'`); n != 1 {
		t.Error("bob is not an admin")
	}
	if n := query(t, s.state, `SELECT count(*) FROM security_events WHERE user_id = ? AND kind = 'role-changed'
		AND detail = 'admin' AND actor = 'operator-cli' AND agent_browser IS NULL`, bob.ID); n != 1 {
		t.Error("the role change is not in bob's security log, as the operator's")
	}
	wantRefused(t, s.run(t, "user", "role", "bob", "owner"), "pisati: the owner's role is not given with pisati user role. "+
		"To make bob the site's owner, run pisati user transfer-owner bob.")
	wantRefused(t, s.run(t, "user", "role", "alice", "admin"), "pisati: alice owns the site, so its role cannot be changed. "+
		"Make another account the owner first, with pisati user transfer-owner.")
	wantRefused(t, s.run(t, "user", "role", "bob", "root"), `pisati: "root" is not a role. Give admin, trusted or user.`)
	wantRefused(t, s.run(t, "user", "role", "nobody-here", "admin"),
		"pisati: there is no account with the username nobody-here. Run pisati user list to see every account.")

	// A session and a device cookie of bob's, which turning bob off ends.
	var b [16]byte
	b[0] = 1
	bobSession, err := account.NewPublicID(b)
	if err != nil {
		t.Fatal(err)
	}
	execIn(t, s.state, `INSERT INTO sessions (public_id, id_hash, user_id, method, role_seen, agent_browser, agent_system,
		signed_in_at, created_at, last_seen_at, expires_at) VALUES (?, x'01', ?, 'passkey', 'admin', 'firefox', 'linux',
		1, 1, 1, ?)`, bobSession.String(), bob.ID, time.Now().Add(time.Hour).UnixMilli())
	execIn(t, s.state, `INSERT INTO device_cookies (token_hash, user_id, created_at, expires_at) VALUES (x'02', ?, 1, 2)`, bob.ID)
	wantSaidLogging(t, s.run(t, "user", "disable", "bob"),
		"The account bob is now turned off. It cannot sign in, and its sessions have ended.\n",
		logged{level: "INFO", msg: "session ended", fields: map[string]string{
			"account": bob.PublicID.String(), "session": bobSession.String(), "reason": "account turned off",
		}})
	if n := query(t, s.state, `SELECT count(*) FROM users WHERE username = 'bob' AND state = 'disabled'`); n != 1 {
		t.Error("bob is not turned off")
	}
	if n := query(t, s.state, `SELECT (SELECT count(*) FROM sessions WHERE user_id = ?) + (SELECT count(*) FROM device_cookies WHERE user_id = ?)`,
		bob.ID, bob.ID); n != 0 {
		t.Errorf("%d sessions and device cookies of bob's are left, want none", n)
	}
	wantRefused(t, s.run(t, "user", "disable", "alice"), "pisati: alice owns the site, so it cannot be turned off. "+
		"Make another account the owner first, with pisati user transfer-owner, then turn alice off.")
	wantSaidLogging(t, s.run(t, "user", "enable", "bob"), "The account bob is now turned on. It can sign in again.\n")
	if n := query(t, s.state, `SELECT count(*) FROM users WHERE username = 'bob' AND state = 'active'`); n != 1 {
		t.Error("bob is not turned on")
	}
	for _, cmd := range []string{"disable", "enable"} {
		wantRefused(t, s.run(t, "user", cmd, "carol"), "pisati: the account carol is waiting for its application to be "+
			"approved. Approve or decline the application instead, with pisati signup approve carol or pisati signup "+
			"decline carol.")
	}
	if n := query(t, s.state, `SELECT count(*) FROM users WHERE username = 'carol' AND state = 'pending'`); n != 1 {
		t.Error("carol is no longer pending")
	}
	wantRefused(t, s.run(t, "user", "disable", "nobody-here"),
		"pisati: there is no account with the username nobody-here. Run pisati user list to see every account.")
	wantRefused(t, s.run(t, "user", "enable", "nobody-here"),
		"pisati: there is no account with the username nobody-here. Run pisati user list to see every account.")
	if n := query(t, s.state, `SELECT count(*) FROM security_events WHERE user_id = ? AND kind IN ('disabled', 'enabled')`, bob.ID); n != 2 {
		t.Errorf("%d of bob's events are disabled or enabled, want one of each", n)
	}
}

func TestUserTransferOwner(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	s.mustRun(t, "migrate")
	alice := makeAccount(t, s, "alice", account.RoleOwner, account.StateActive)
	bob := makeAccount(t, s, "bob", account.RoleAdmin, account.StateActive)
	makeAccount(t, s, "carol", account.RoleUser, account.StatePending)
	makeAccount(t, s, "dora", account.RoleUser, account.StateActive)
	execIn(t, s.state, `UPDATE users SET enrolled_at = 1 WHERE username IN ('bob', 'carol')`)
	s.servedOnce(t)

	wantSaidLogging(t, s.run(t, "user", "transfer-owner", "bob"),
		"The account bob now owns the site. The account alice, which owned it before, is now an admin.\n")
	if n := query(t, s.state, `SELECT count(*) FROM users WHERE (username = 'alice' AND role = 'admin') OR (username = 'bob' AND role = 'owner')`); n != 2 {
		t.Error("alice is not an admin, or bob not the owner")
	}
	if n := query(t, s.state, `SELECT count(*) FROM security_events WHERE (user_id = ? AND kind = 'gave-ownership')
		OR (user_id = ? AND kind = 'became-owner')`, alice.ID, bob.ID); n != 2 {
		t.Errorf("%d of the transfer's two events recorded", n)
	}
	wantSaidLogging(t, s.run(t, "user", "transfer-owner", "bob"), "The account bob already owns the site. Nothing changed.\n")
	if n := query(t, s.state, `SELECT count(*) FROM security_events WHERE user_id = ? AND kind = 'became-owner'`, bob.ID); n != 1 {
		t.Errorf("%d became-owner events of bob's, want the one: a transfer to the owner records nothing", n)
	}
	wantRefused(t, s.run(t, "user", "transfer-owner", "carol"), "pisati: the account carol is not active, so it cannot "+
		"own the site. Choose an active account.")
	wantRefused(t, s.run(t, "user", "transfer-owner", "dora"), "pisati: the account dora has not finished setting up "+
		"how it signs in, so it cannot own the site yet. Try again once it has.")
	wantRefused(t, s.run(t, "user", "transfer-owner", "nobody-here"),
		"pisati: there is no account with the username nobody-here. Run pisati user list to see every account.")
}

func TestUserCommandsBesideServe(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	v := s.serve(t)
	makeAccount(t, s, "alice", account.RoleUser, account.StateActive)
	r := s.run(t, "user", "list")
	if r.code != 0 || !strings.Contains(r.stdout, "alice") || r.stderr != "" {
		t.Errorf("pisati user list beside serve = %d, %q, %q; want 0 and alice", r.code, r.stdout, r.stderr)
	}
	wantSaidLogging(t, s.run(t, "user", "role", "alice", "trusted"), "The account alice now has the role trusted.\n")
	wantSaidLogging(t, s.run(t, "settings", "set", "signup-mode", "open"), "The setting signup-mode is now open.\n",
		settingSet("WARN", "signup-mode", "closed", "open"))
	if code := v.stop(); code != 0 {
		t.Errorf("serve exited %d:\n%s", code, v.stderr.String())
	}
	if n := query(t, s.state, `SELECT count(*) FROM site_settings WHERE signup_mode = 'open'`); n != 1 {
		t.Error("the setting changed beside serve was lost")
	}
}

// accountCommands are the account and settings commands, as the refusal
// tests run them.
func accountCommands() [][]string {
	return [][]string{
		{"user", "create", "alice"},
		{"user", "reset", "alice"},
		{"user", "reset", "alice", "--methods"},
		{"user", "list"},
		{"user", "show", "alice"},
		{"user", "role", "alice", "admin"},
		{"user", "disable", "alice"},
		{"user", "enable", "alice"},
		{"user", "transfer-owner", "alice"},
		{"user", "sign-out", "alice"},
		{"user", "sign-out", "--all"},
		{"user", "acknowledge-log", "alice"},
		{"user", "delete", "alice"},
		{"invite", "create"},
		{"invite", "list"},
		{"invite", "revoke", "aaaaaaaaaaaaaaaaaaaaaaaaaa"},
		{"signup", "list"},
		{"signup", "approve", "alice"},
		{"signup", "decline", "alice"},
		{"settings", "show"},
		{"settings", "set", "signup-mode", "approval"},
	}
}

// migrateWith migrates the database of the state directory state with
// fsys's migrations in place of Pisati's own.
func migrateWith(t *testing.T, state string, fsys fs.FS) {
	t.Helper()
	dir := stateDir(t, state)
	lock, err := store.AcquireLock(t.Context(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := lock.Release(); err != nil {
			t.Error(err)
		}
	}()
	db, err := store.Open(t.Context(), store.DatabasePath(dir), store.WithMigrations(fsys))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	if _, _, err := db.Migrate(t.Context(), lock); err != nil {
		t.Fatal(err)
	}
}

// migrationsUpTo returns Pisati's migrations up to the version, by
// name, last.
func migrationsUpTo(t *testing.T, last string) fstest.MapFS {
	t.Helper()
	ours := os.DirFS(filepath.Join("..", "..", "internal", "store", "migrations"))
	names, err := fs.Glob(ours, "*.sql")
	if err != nil || len(names) == 0 {
		t.Fatalf("Pisati's migrations: %v, %v", names, err)
	}
	fsys := fstest.MapFS{}
	for _, name := range names {
		if name > last {
			continue
		}
		data, err := fs.ReadFile(ours, name)
		if err != nil {
			t.Fatal(err)
		}
		fsys[name] = &fstest.MapFile{Data: data}
	}
	return fsys
}

func TestUserCommandsRefuseOldSchema(t *testing.T) {
	testtier.Slow(t)
	s := newEmptySite(t)
	migrateWith(t, s.state, migrationsUpTo(t, "00001_init.sql"))
	for _, args := range accountCommands() {
		wantRefused(t, s.run(t, args...), "pisati: the database's schema is older than this Pisati's. Run pisati migrate, "+
			"or start pisati serve once, then try again.")
	}
	if n := query(t, s.state, `SELECT max(version_id) FROM goose_db_version`); n != 1 {
		t.Errorf("the schema is at version %d after the refusals, want 1", n)
	}
	if n := query(t, s.state, `SELECT count(*) FROM sqlite_schema WHERE name = 'users'`); n != 0 {
		t.Error("a refused command made the table of users")
	}

	newer := newEmptySite(t)
	fsys := migrationsUpTo(t, "99999")
	fsys["99999_newer.sql"] = &fstest.MapFile{Data: []byte("-- +goose Up\nCREATE TABLE newer (id INTEGER PRIMARY KEY) STRICT;\n")}
	migrateWith(t, newer.state, fsys)
	for _, args := range accountCommands() {
		wantRefused(t, newer.run(t, args...), "pisati: the database's schema is newer than this Pisati's, because a newer "+
			"version of Pisati has updated it. Run this command with that newer version.")
	}
}

func TestUserCommandsRefuseEmptyState(t *testing.T) {
	s := newEmptySite(t)
	for _, args := range accountCommands() {
		wantRefused(t, s.run(t, args...), "pisati: there is no database at "+filepath.Join(s.state, "pisati.db")+
			". Check that storage.state_dir (PISATI_STORAGE_STATE_DIR) names Pisati's state directory. If it does, run "+
			"pisati migrate, or start pisati serve once, then try again.")
	}
	entries, err := os.ReadDir(s.state)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("the state directory holds %d entries after the refusals, want none: no database was to be made", len(entries))
	}
}

func TestUserCommandsRefuseEmptyDatabaseFile(t *testing.T) {
	t.Run("a file of 0 bytes", func(t *testing.T) {
		s := newEmptySite(t)
		path := filepath.Join(s.state, "pisati.db")
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		for _, args := range accountCommands() {
			wantRefused(t, s.run(t, args...), "pisati: the file "+path+" holds no database: it is shorter than the 100 "+
				"bytes that every SQLite database starts with. Check that storage.state_dir (PISATI_STORAGE_STATE_DIR) "+
				"names Pisati's state directory. If it does, restore your last backup with pisati restore.")
		}
		if info, err := os.Stat(path); err != nil || info.Size() != 0 {
			t.Errorf("the file is %v bytes (%v) after the refusals, want 0", info.Size(), err)
		}
		wantOnly(t, s.state, "pisati.db")
	})

	t.Run("a symbolic link to no file", func(t *testing.T) {
		s := newEmptySite(t)
		path := filepath.Join(s.state, "pisati.db")
		target := filepath.Join(t.TempDir(), "elsewhere.db")
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
		for _, args := range accountCommands() {
			wantRefused(t, s.run(t, args...), "pisati: there is no database at "+path+". Check that storage.state_dir "+
				"(PISATI_STORAGE_STATE_DIR) names Pisati's state directory. If it does, run pisati migrate, or start "+
				"pisati serve once, then try again.")
		}
		if _, err := os.Lstat(target); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("the link's target was made (%v): no database was to be made", err)
		}
		wantOnly(t, s.state, "pisati.db")
	})

	t.Run("a directory", func(t *testing.T) {
		s := newEmptySite(t)
		path := filepath.Join(s.state, "pisati.db")
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
		wantRefused(t, s.run(t, "user", "list"), "pisati: "+path+" is not a file, so it holds no database. Check that "+
			"storage.state_dir (PISATI_STORAGE_STATE_DIR) names Pisati's state directory.")
	})
}

// wantOnly fails the test unless the directory dir holds exactly names:
// no write-ahead log or shared-memory file beside them.
func wantOnly(t *testing.T, dir string, names ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	if !slices.Equal(got, names) {
		t.Errorf("%s holds %v, want %v", dir, got, names)
	}
}

// sessionOf stores a session of the account id in the database at state,
// live for an hour.
func sessionOf(t *testing.T, state string, id auth.UserID) {
	t.Helper()
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	public, err := account.NewPublicID(b)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	execIn(t, state, `INSERT INTO sessions (public_id, id_hash, user_id, method, role_seen, agent_browser, agent_system,
		signed_in_at, created_at, last_seen_at, expires_at) VALUES (?, ?, ?, 'passkey', 'user', 'firefox', 'linux', ?, ?, ?, ?)`,
		public.String(), b[:], id, now.UnixMilli(), now.UnixMilli(), now.UnixMilli(), now.Add(time.Hour).UnixMilli())
}

// signedOutEvents returns how many signed-out-everywhere events, by the
// operator with no browser, the account id's security log holds.
func signedOutEvents(t *testing.T, state string, id auth.UserID) int {
	t.Helper()
	return query(t, state, `SELECT count(*) FROM security_events WHERE user_id = ? AND kind = 'signed-out-everywhere'
		AND actor = 'operator-cli' AND agent_browser IS NULL AND agent_system IS NULL`, id)
}

func TestUserSignOut(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	s.mustRun(t, "migrate")
	alice := makeAccount(t, s, "alice", account.RoleUser, account.StateActive)
	bob := makeAccount(t, s, "bob", account.RoleUser, account.StateActive)
	sessionOf(t, s.state, alice.ID)
	sessionOf(t, s.state, alice.ID)
	sessionOf(t, s.state, bob.ID)
	execIn(t, s.state, `INSERT INTO device_cookies (token_hash, user_id, created_at, expires_at) VALUES (x'02', ?, 1, 2)`, alice.ID)
	execIn(t, s.state, `INSERT INTO device_cookies (token_hash, user_id, created_at, expires_at) VALUES (x'03', ?, 1, 2)`, bob.ID)

	wantSaidLogging(t, s.run(t, "user", "sign-out", "alice"), "The account alice is now signed out everywhere: 2 sessions ended.\n",
		endedRecords(alice.PublicID, "signed out everywhere", 2)...)
	if n := query(t, s.state, `SELECT (SELECT count(*) FROM sessions WHERE user_id = ?) + (SELECT count(*) FROM device_cookies WHERE user_id = ?)`,
		alice.ID, alice.ID); n != 0 {
		t.Errorf("%d sessions and device cookies of alice's are left, want none", n)
	}
	if n := query(t, s.state, `SELECT (SELECT count(*) FROM sessions WHERE user_id = ?) + (SELECT count(*) FROM device_cookies WHERE user_id = ?)`,
		bob.ID, bob.ID); n != 2 {
		t.Errorf("%d sessions and device cookies of bob's are left, want his 2", n)
	}
	if n := signedOutEvents(t, s.state, alice.ID); n != 1 {
		t.Errorf("%d signed-out-everywhere events of the operator's in alice's log, want 1", n)
	}
	if n := signedOutEvents(t, s.state, bob.ID); n != 0 {
		t.Errorf("%d signed-out-everywhere events in bob's log, want none", n)
	}

	sessionOf(t, s.state, bob.ID)
	wantSaidLogging(t, s.run(t, "user", "sign-out", "Bob"), "The account bob is now signed out everywhere: 2 sessions ended.\n",
		endedRecords(bob.PublicID, "signed out everywhere", 2)...)
	wantSaidLogging(t, s.run(t, "user", "sign-out", "bob"), "The account bob is now signed out everywhere: 0 sessions ended.\n")
	sessionOf(t, s.state, bob.ID)
	wantSaidLogging(t, s.run(t, "user", "sign-out", "bob"), "The account bob is now signed out everywhere: 1 session ended.\n",
		endedRecords(bob.PublicID, "signed out everywhere", 1)...)
	if n := signedOutEvents(t, s.state, bob.ID); n != 3 {
		t.Errorf("%d signed-out-everywhere events in bob's log, want 3, one each time", n)
	}

	wantRefused(t, s.run(t, "user", "sign-out", "nobody-here"),
		"pisati: there is no account with the username nobody-here. Run pisati user list to see every account.")
	wantRefused(t, s.run(t, "user", "sign-out", "admin"), "pisati: no account has the username admin: Pisati keeps that name for itself.")
}

func TestUserSignOutAll(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	s.migrate(t)
	wantSaidLogging(t, s.run(t, "user", "sign-out", "--all"), "Every account is now signed out everywhere: 0 sessions ended.\n")
	alice := makeAccount(t, s, "alice", account.RoleOwner, account.StateActive)
	bob := makeAccount(t, s, "bob", account.RoleAdmin, account.StateActive)
	carol := makeAccount(t, s, "carol", account.RoleUser, account.StatePending)
	for _, id := range []auth.UserID{alice.ID, alice.ID, bob.ID, carol.ID} {
		sessionOf(t, s.state, id)
	}
	execIn(t, s.state, `INSERT INTO device_cookies (token_hash, user_id, created_at, expires_at) VALUES (x'02', ?, 1, 2)`, bob.ID)

	ended := slices.Concat(endedRecords(alice.PublicID, "signed out everywhere", 2),
		endedRecords(bob.PublicID, "signed out everywhere", 1), endedRecords(carol.PublicID, "signed out everywhere", 1))
	wantSaidLogging(t, s.run(t, "user", "sign-out", "--all"), "Every account is now signed out everywhere: 4 sessions ended.\n",
		ended...)
	if n := query(t, s.state, `SELECT (SELECT count(*) FROM sessions) + (SELECT count(*) FROM device_cookies)`); n != 0 {
		t.Errorf("%d sessions and device cookies are left, want none", n)
	}
	for _, a := range []account.Account{alice, bob, carol} {
		if n := signedOutEvents(t, s.state, a.ID); n != 1 {
			t.Errorf("%d signed-out-everywhere events of the operator's in %s's log, want 1", n, a.Username)
		}
	}
	sessionOf(t, s.state, carol.ID)
	wantSaidLogging(t, s.run(t, "user", "sign-out", "--all"), "Every account is now signed out everywhere: 1 session ended.\n",
		endedRecords(carol.PublicID, "signed out everywhere", 1)...)
}

func TestUserSignOutNeedsOneTarget(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	s.mustRun(t, "migrate")
	makeAccount(t, s, "alice", account.RoleUser, account.StateActive)
	for _, tc := range []struct {
		args []string
		line string
	}{
		{[]string{"user", "sign-out"}, "pisati: user sign-out: give the username of the account to sign out, or --all to sign " +
			"every account out"},
		{[]string{"user", "sign-out", "alice", "--all"}, "pisati: user sign-out: give the username of one account, or --all, " +
			"but not both"},
	} {
		r := s.run(t, tc.args...)
		first, _, _ := strings.Cut(r.stderr, "\n")
		if r.code != 2 || r.stdout != "" || !strings.HasPrefix(first, tc.line) {
			t.Errorf("pisati %q = %d, %q, %q; want 2, nothing on stdout, and %q first on stderr", tc.args, r.code, r.stdout,
				r.stderr, tc.line)
		}
	}
	if n := query(t, s.state, `SELECT count(*) FROM security_events WHERE kind = 'signed-out-everywhere'`); n != 0 {
		t.Errorf("%d sign-outs recorded, want none", n)
	}
}

// TestUserAcknowledgeLog: the operator acknowledges a log changed outside
// Pisati, one account's or every one's, and is told of each; a log that
// holds is left as it is.
func TestUserAcknowledgeLog(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	s.migrate(t)
	makeAccount(t, s, "alice", account.RoleUser, account.StateActive)
	bob := makeAccount(t, s, "bob", account.RoleUser, account.StateActive)
	carol := makeAccount(t, s, "carol", account.RoleUser, account.StateActive)
	for _, a := range []account.Account{bob, carol} {
		execIn(t, s.state, `UPDATE security_events SET at = at + 1 WHERE user_id = ?`, a.ID)
	}
	done := func(a account.Account) (string, logged) {
		return "Acknowledged the changed security log of the account " + a.Username.String() + ". Its entries up to now stay, " +
				"marked as not proven. The log is proven again from the new entry on.\n",
			logged{"INFO", "security log acknowledged as changed outside Pisati", map[string]string{"account": a.PublicID.String()}}
	}

	wantSaid(t, s.run(t, "user", "acknowledge-log", "alice"),
		"The security log of the account alice is as Pisati wrote it. Nothing changed.\n")
	out, record := done(bob)
	wantSaidLogging(t, s.run(t, "user", "acknowledge-log", "Bob"), out, record)
	out, record = done(carol)
	wantSaidLogging(t, s.run(t, "user", "acknowledge-log", "--all"), out, record)
	wantSaid(t, s.run(t, "user", "acknowledge-log", "--all"), "Every security log is as Pisati wrote it. Nothing changed.\n")
	wantRefused(t, s.run(t, "user", "acknowledge-log", "nobody-here"),
		"pisati: there is no account with the username nobody-here. Run pisati user list to see every account.")

	for _, tc := range []struct {
		args []string
		line string
	}{
		{[]string{"user", "acknowledge-log"}, "pisati: user acknowledge-log: give the username of the account whose security " +
			"log to acknowledge, or --all for every account whose log was changed"},
		{[]string{"user", "acknowledge-log", "alice", "--all"}, "pisati: user acknowledge-log: give the username of one " +
			"account, or --all, but not both"},
	} {
		r := s.run(t, tc.args...)
		first, _, _ := strings.Cut(r.stderr, "\n")
		if r.code != 2 || r.stdout != "" || !strings.HasPrefix(first, tc.line) {
			t.Errorf("pisati %q = %d, %q, %q; want 2, nothing on stdout, and %q first on stderr", tc.args, r.code, r.stdout,
				r.stderr, tc.line)
		}
	}
}

// TestAccountCommandsMakeTheMainKey: the account commands record events in
// the security log, whose key the keyring seals, so they need the main
// key. After pisati migrate alone, the first of them makes it on the data
// volume, under the state directory's lock, and warns of it once; the
// next finds it, as pisati serve then does, and warns of nothing. Beside a
// pisati serve that holds the lock, the key is there already, and an
// account command works.
func TestAccountCommandsMakeTheMainKey(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	s.mustRun(t, "migrate")
	if _, err := os.Lstat(filepath.Join(s.state, "keys", "main.key")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("pisati migrate made the main key (%v)", err)
	}
	r := s.mustRun(t, "user", "list")
	if logged := s.recordsOf(t, r); len(logged) != 1 || logged[0]["msg"] != mainKeyGenerated {
		t.Errorf("the first account command after pisati migrate logged %v, want the one warning %q", logged, mainKeyGenerated)
	}
	if _, err := os.Lstat(filepath.Join(s.state, "keys", "main.key")); err != nil {
		t.Errorf("the first account command made no main key: %v", err)
	}
	if r := s.mustRun(t, "user", "list"); r.stderr != "" {
		t.Errorf("the second account command logged %q, want nothing", r.stderr)
	}
	v := s.serve(t)
	if logged := v.stderr.logged(t, mainKeyGenerated); len(logged) != 0 {
		t.Errorf("serve generated the main key again: %v", logged)
	}
	if r := s.mustRun(t, "user", "create", "ada"); !strings.HasPrefix(r.stdout, "Created the account ada (user).") {
		t.Errorf("pisati user create beside serve printed %q", r.stdout)
	}
	if code := v.stop(); code != 0 {
		t.Errorf("serve exited %d", code)
	}
}

// TestAccountCommandRefusedWhileServeMakesTheKey: with no main key on the
// data volume yet, an account command takes the state directory's lock to
// make one; while another Pisati holds the lock, as a pisati serve that is
// starting does, it is refused, and makes nothing.
func TestAccountCommandRefusedWhileServeMakesTheKey(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	s.mustRun(t, "migrate")
	lock, err := store.AcquireLock(t.Context(), stateDir(t, s.state))
	if err != nil {
		t.Fatal(err)
	}
	r := s.run(t, "user", "list")
	if err := lock.Release(); err != nil {
		t.Fatal(err)
	}
	if r.code != 1 || !strings.Contains(r.stderr, "another Pisati process is using the state directory") {
		t.Errorf("pisati user list beside the lock = %d, %q; want 1 and the lock's refusal", r.code, r.stderr)
	}
	if _, err := os.Lstat(filepath.Join(s.state, "keys", "main.key")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the refused command made the main key (%v)", err)
	}
}

// TestAccountCommandNeedsServesMainKey: serve takes its main key from a
// file the account commands are not given, as under systemd's
// LoadCredential, so the database already holds a keyset sealed under
// it. An account command left to generate a key refuses, naming the
// setting and the credential that give it serve's key, and writes no key
// of its own; given the same key file, it works.
func TestAccountCommandNeedsServesMainKey(t *testing.T) {
	s := newSite(t)
	keyFile := writeKeyFile(t, t.TempDir(), "main.key")
	s.env["PISATI_KEYS_MAIN_KEY_FILE"] = keyFile
	s.mustRun(t, "migrate")
	s.mustRun(t, "user", "list")
	delete(s.env, "PISATI_KEYS_MAIN_KEY_FILE")
	want := "pisati: the database holds data keys that a main key encrypts, but this command was given no main " +
		"key, and Pisati makes a main key only for a database that holds none. Give this command the same main key " +
		"that pisati serve has: set keys.main_key_file (PISATI_KEYS_MAIN_KEY_FILE) to the file that holds it, or give " +
		"it the credential pisati-main-key."
	for _, args := range [][]string{{"user", "list"}, {"user", "create", "ada"}} {
		wantRefused(t, s.run(t, args...), want)
	}
	if _, err := os.Lstat(filepath.Join(s.state, "keys", "main.key")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the refused commands wrote a main key on the data volume (%v)", err)
	}
	s.env["PISATI_KEYS_MAIN_KEY_FILE"] = keyFile
	if r := s.mustRun(t, "user", "create", "ada"); !strings.HasPrefix(r.stdout, "Created the account ada (user).") {
		t.Errorf("pisati user create with serve's key printed %q", r.stdout)
	}
}

// TestOpenThereMakesNoDatabase: the account commands open the database
// without ever creating it. Had it gone after databaseThere found it,
// the open says there is none, as databaseThere does, and leaves the
// state directory empty.
func TestOpenThereMakesNoDatabase(t *testing.T) {
	state := t.TempDir()
	path := filepath.Join(state, "pisati.db")
	db, err := openThere(t.Context(), path)
	if err == nil {
		t.Cleanup(func() {
			if err := db.Close(); err != nil {
				t.Error(err)
			}
		})
	}
	if want := databaseThere(path); err == nil || want == nil || err.Error() != want.Error() {
		t.Errorf("openThere(%s) with no database there: %v; want %v", path, err, want)
	}
	if entries, err := os.ReadDir(state); err != nil || len(entries) != 0 {
		t.Errorf("the state directory holds %v (%v) after the open, want nothing", entries, err)
	}
}
