// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package store_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/divbast/pisati/internal/core/mail"
	"github.com/divbast/pisati/internal/store"
	"github.com/divbast/pisati/internal/testtier"
)

// exec runs query on s, failing the test on an error.
func exec(t *testing.T, s *store.Store, query string, args ...any) {
	t.Helper()
	if _, err := s.DB().ExecContext(t.Context(), query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

// countRows returns the one integer query returns from s.
func countRows(t *testing.T, s *store.Store, query string, args ...any) int {
	t.Helper()
	var n int
	if err := s.DB().QueryRowContext(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

// insertUser stores an account with the ID id, the username name and the
// role role, made with the CLI.
func insertUser(t *testing.T, s *store.Store, id int64, name, role string) error {
	t.Helper()
	handle := make([]byte, 32)
	copy(handle, strconv.FormatInt(id, 10))
	_, err := s.DB().ExecContext(t.Context(), `
		INSERT INTO users (id, public_id, username, role, state, origin, webauthn_handle, created_at)
		VALUES (?, ?, ?, ?, 'active', 'cli', ?, 1)`, id, "public-"+name, name, role, handle)
	return err
}

// leadingIndex reports whether table has an index whose first column is
// column.
func leadingIndex(t *testing.T, s *store.Store, table, column string) bool {
	t.Helper()
	return countRows(t, s, `
		SELECT count(*) FROM pragma_index_list(?) AS l
		WHERE (SELECT i.name FROM pragma_index_info(l.name) AS i WHERE i.seqno = 0) = ?`, table, column) > 0
}

// wantNamed fails the test unless err's message holds each of words.
func wantNamed(t *testing.T, err error, words ...string) {
	t.Helper()
	for _, w := range words {
		if !strings.Contains(err.Error(), w) {
			t.Errorf("%v; want the error to say %q", err, w)
		}
	}
}

// stageZeroMigrations is what Pisati's first release was built with: its
// first migration alone.
func stageZeroMigrations(t *testing.T) fstest.MapFS {
	t.Helper()
	data, err := fs.ReadFile(os.DirFS("migrations"), "00001_init.sql")
	if err != nil {
		t.Fatal(err)
	}
	return fstest.MapFS{"00001_init.sql": &fstest.MapFile{Data: data}}
}

func TestMigrateToAccounts(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	f := newMigrateToAccounts(t)
	t.Run("the site's settings start as the defaults, in one row", f.caseTheSiteSSettingsStartAs)
	t.Run("a notice names a browser and system exactly when its kind does", f.caseANoticeNamesABrowserAnd)
	t.Run("one owner at most", f.caseOneOwnerAtMost)
	t.Run("deleting an account deletes every row of it, but its tombstone", f.caseDeletingAnAccountDeletesEveryRow)
	t.Run("an account has one link at most, of the three purposes", f.caseAnAccountHasOneLinkAt)
	t.Run("invites count their uses within their bounds", f.caseInvitesCountTheirUsesWithinTheir)
	t.Run("a deleted account's ID is never given again", f.caseADeletedAccountSIdIs)
	t.Run("each child's foreign key leads an index", f.caseEachChildSForeignKeyLeads)
}

// migrateToAccounts is what the cases of TestMigrateToAccounts share.
type migrateToAccounts struct {
	path string
	s    *store.Store
}

// newMigrateToAccounts makes the fixture of TestMigrateToAccounts.
func newMigrateToAccounts(t *testing.T) *migrateToAccounts {
	t.Helper()

	path := dbPath(t)
	s := openStore(t, path)
	if from, to, err := migrate(t, s, path); err != nil || from != 0 || to != newestVersion {
		t.Fatalf("Migrate = %d, %d, %v; want 0, %d, nil", from, to, err, newestVersion)
	}
	return &migrateToAccounts{path: path, s: s}
}

// caseTheSiteSSettingsStartAs runs the case "the site's settings start as the defaults, in one row".
func (f *migrateToAccounts) caseTheSiteSSettingsStartAs(t *testing.T) {
	s := f.s
	ctx := t.Context()

	var signup, invites string
	if err := s.DB().QueryRowContext(ctx, `SELECT signup_mode, invite_makers FROM site_settings WHERE id = 1`).
		Scan(&signup, &invites); err != nil {
		t.Fatal(err)
	}
	if signup != "closed" || invites != "admins" {
		t.Errorf("settings = %s, %s; want closed, admins", signup, invites)
	}
	// Every account proves a second factor, so no setting says
	// otherwise.
	var columns []string
	rows, err := s.DB().QueryContext(ctx, `SELECT name FROM pragma_table_info('site_settings') ORDER BY cid`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		columns = append(columns, name)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		t.Fatal(err)
	}
	if want := []string{
		"id", "signup_mode", "invite_makers", "blogs_per_account", "default_visibility", "site_name",
		"site_description", "reader", "chorus", "members_only", "changed_at", "federation", "federation_mode",
		"nodeinfo_usage", "federated_mode", "subscriptions",
	}; !slices.Equal(columns, want) {
		t.Errorf("site_settings has the columns %q, want %q", columns, want)
	}
	if _, err := s.DB().ExecContext(ctx, `INSERT INTO site_settings (id) VALUES (2)`); err == nil {
		t.Error("a second settings row was stored")
	}
	if _, err := s.DB().ExecContext(ctx, `UPDATE site_settings SET signup_mode = 'none'`); err == nil {
		t.Error("a sign-up mode outside the set was stored")
	}
	if _, err := s.DB().ExecContext(ctx, `UPDATE site_settings SET invite_makers = 'none'`); err == nil {
		t.Error("an invites setting outside the set was stored")
	}
}

// caseANoticeNamesABrowserAnd runs the case "a notice names a browser and system exactly when its kind does".
func (f *migrateToAccounts) caseANoticeNamesABrowserAnd(t *testing.T) {
	s := f.s

	if err := insertUser(t, s, 9, "nora", "user"); err != nil {
		t.Fatal(err)
	}
	for i, tc := range []struct {
		kind, browser, system string
		stored                bool
	}{
		{"method-changed", "", "", true},
		{"recovery", "", "", true},
		{"second-step-failed", "safari", "ios", true},
		{"new-browser", "firefox", "macos", true},
		{"new-browser", "other", "other", true},
		{"second-step-failed", "", "", false},
		{"new-browser", "firefox", "", false},
		{"new-browser", "", "macos", false},
		{"method-changed", "firefox", "macos", false},
		{"recovery", "chrome", "", false},
		{"new-browser", "lynx", "macos", false},
		{"new-browser", "firefox", "plan9", false},
		{"signed-in", "", "", false},
	} {
		var browser, system any
		if tc.browser != "" {
			browser = tc.browser
		}
		if tc.system != "" {
			system = tc.system
		}
		_, err := s.DB().ExecContext(t.Context(), `INSERT INTO notices (public_id, user_id, kind, agent_browser, agent_system,
			created_at, expires_at) VALUES (?, 9, ?, ?, ?, 1, 2)`, fmt.Sprintf("agent-check-%d", i), tc.kind, browser, system)
		if stored := err == nil; stored != tc.stored {
			t.Errorf("a notice of %s naming %q on %q: stored %t (%v), want %t", tc.kind, tc.browser, tc.system, stored,
				err, tc.stored)
		}
	}
	for _, agent := range [][2]any{{nil, "linux"}, {"chrome", nil}, {"lynx", "linux"}, {"chrome", "plan9"}} {
		if _, err := s.DB().ExecContext(t.Context(), `INSERT INTO flows (id_hash, kind, payload, first_factor, agent_browser,
			agent_system, created_at, expires_at) VALUES (randomblob(32), 'second-step', x'00', 'password', ?, ?, 1, 2)`,
			agent[0], agent[1]); err == nil {
			t.Errorf("a flow started from %v on %v was stored", agent[0], agent[1])
		}
	}
	// A second step names its first factor, and no other kind does.
	for _, tc := range []struct {
		kind   string
		first  any
		stored bool
	}{
		{"second-step", "password", true},
		{"second-step", "provider", true},
		{"totp-setup", nil, true},
		{"second-step", nil, false},
		{"totp-setup", "password", false},
		{"second-step", "passkey", false},
	} {
		_, err := s.DB().ExecContext(t.Context(), `INSERT INTO flows (id_hash, kind, payload, first_factor, agent_browser,
			agent_system, created_at, expires_at) VALUES (randomblob(32), ?, x'00', ?, 'other', 'other', 1, 2)`, tc.kind, tc.first)
		if stored := err == nil; stored != tc.stored {
			t.Errorf("a flow of %s with the first factor %v: stored %t (%v), want %t", tc.kind, tc.first, stored, err,
				tc.stored)
		}
	}
	// The subtests after this one start from no account and no flow.
	exec(t, s, `DELETE FROM users WHERE id = 9`)
	exec(t, s, `DELETE FROM flows`)
}

// caseOneOwnerAtMost runs the case "one owner at most".
func (f *migrateToAccounts) caseOneOwnerAtMost(t *testing.T) {
	s := f.s

	if err := insertUser(t, s, 1, "alice", "owner"); err != nil {
		t.Fatal(err)
	}
	if err := insertUser(t, s, 2, "bob", "admin"); err != nil {
		t.Fatal(err)
	}
	if err := insertUser(t, s, 3, "carol", "admin"); err != nil {
		t.Fatalf("a second admin: %v", err)
	}
	err := insertUser(t, s, 4, "dave", "owner")
	if err == nil || !strings.Contains(err.Error(), "UNIQUE constraint failed: users.role") {
		t.Errorf("a second owner: %v, want the unique index on the owner's role to refuse it", err)
	}
	if err := insertUser(t, s, 5, "erin", "root"); err == nil {
		t.Error("a role outside the set was stored")
	}
}

// caseDeletingAnAccountDeletesEveryRow runs the case "deleting an account deletes every row of it, but its tombstone".
func (f *migrateToAccounts) caseDeletingAnAccountDeletesEveryRow(t *testing.T) {
	s := f.s

	// Alice (1) and Bob (2) each get a row in every table that holds
	// rows of an account. Carol (3) was made by an invite the
	// operator made.
	for _, id := range []int64{1, 2} {
		tag := fmt.Sprint(id)
		exec(t, s, `INSERT INTO recovery_codes (user_id, code_hash) VALUES (?, ?)`, id, []byte(tag))
		exec(t, s, `INSERT INTO passkeys (public_id, user_id, credential_id, credential, name, created_at)
			VALUES (?, ?, ?, x'00', 'Passkey', 1)`, "pk-"+tag, id, []byte(tag))
		exec(t, s, `INSERT INTO oidc_identities (user_id, issuer, subject, created_at) VALUES (?, 'https://id.example', ?, 1)`,
			id, "sub-"+tag)
		exec(t, s, `INSERT INTO invites (public_id, token_hash, maker_id, made_by, max_uses, expires_at, created_at)
			VALUES (?, ?, ?, 'user', 1, 2, 1)`, "inv-"+tag, []byte(tag), id)
		exec(t, s, `INSERT INTO one_time_links (token_hash, user_id, purpose, created_at, expires_at) VALUES (?, ?, 'enrol', 1, 2)`,
			[]byte(tag), id)
		exec(t, s, `INSERT INTO flows (id_hash, kind, user_id, payload, first_factor, agent_browser, agent_system, created_at, expires_at) VALUES (?, 'second-step', ?, x'00', 'password', 'other', 'other', 1, 2)`,
			[]byte(tag), id)
		exec(t, s, `INSERT INTO device_cookies (token_hash, user_id, created_at, expires_at) VALUES (x'aa', ?, 1, 2)`, id)
		exec(t, s, `INSERT INTO security_events (user_id, seq, prev_mac, mac, kind, actor, at)
			VALUES (?, 1, zeroblob(32), zeroblob(32), 'account-created', 'operator-cli', 1)`, id)
		exec(t, s, `INSERT INTO notices (public_id, user_id, kind, created_at, expires_at) VALUES (?, ?, 'recovery', 1, 2)`,
			"notice-"+tag, id)
	}
	exec(t, s, `INSERT INTO invites (id, public_id, token_hash, made_by, max_uses, uses, expires_at, created_at)
		VALUES (100, 'inv-op', x'ff', 'operator', 2, 1, 2, 1)`)
	exec(t, s, `UPDATE users SET invite_id = 100 WHERE id = 3`)
	exec(t, s, `INSERT INTO username_tombstones (username) VALUES ('alice')`)

	exec(t, s, `DELETE FROM users WHERE id = 1`)
	for _, table := range []string{
		"recovery_codes", "passkeys", "oidc_identities", "one_time_links", "flows", "device_cookies",
		"security_events", "notices",
	} {
		if n := countRows(t, s, `SELECT count(*) FROM `+table+` WHERE user_id = 1`); n != 0 {
			t.Errorf("%s holds %d rows of the deleted account, want 0", table, n)
		}
		if n := countRows(t, s, `SELECT count(*) FROM `+table+` WHERE user_id = 2`); n != 1 {
			t.Errorf("%s holds %d rows of another account, want 1", table, n)
		}
	}
	if n := countRows(t, s, `SELECT count(*) FROM invites WHERE maker_id = 1`); n != 0 {
		t.Errorf("invites holds %d invites the deleted account made, want 0", n)
	}
	if n := countRows(t, s, `SELECT count(*) FROM invites WHERE maker_id = 2`); n != 1 {
		t.Errorf("invites holds %d invites another account made, want 1", n)
	}
	if n := countRows(t, s, `SELECT count(*) FROM username_tombstones WHERE username = 'alice'`); n != 1 {
		t.Errorf("the tombstone of the deleted account's name: %d rows, want 1", n)
	}

	// An invite gone leaves the accounts it made, without it.
	exec(t, s, `DELETE FROM invites WHERE id = 100`)
	if n := countRows(t, s, `SELECT count(*) FROM users WHERE id = 3 AND invite_id IS NULL`); n != 1 {
		t.Error("deleting an invite did not leave the account it made, with no invite")
	}
}

// caseAnAccountHasOneLinkAt runs the case "an account has one link at most, of the three purposes".
func (f *migrateToAccounts) caseAnAccountHasOneLinkAt(t *testing.T) {
	s := f.s

	if err := insertUser(t, s, 21, "lina", "user"); err != nil {
		t.Fatal(err)
	}
	insert := `INSERT INTO one_time_links (token_hash, user_id, purpose, created_at, expires_at) VALUES (?, 21, ?, 1, 2)`
	for i, purpose := range []string{"enrol", "password", "methods"} {
		exec(t, s, `DELETE FROM one_time_links WHERE user_id = 21`)
		exec(t, s, insert, []byte{0x21, byte(i)}, purpose)
	}
	if _, err := s.DB().ExecContext(t.Context(), insert, []byte{0x21, 9}, "enrol"); err == nil {
		t.Error("a second link of one account was stored")
	}
	exec(t, s, `DELETE FROM one_time_links WHERE user_id = 21`)
	if _, err := s.DB().ExecContext(t.Context(), insert, []byte{0x21, 10}, "invite"); err == nil {
		t.Error("a link of a purpose outside the set was stored")
	}
}

// caseInvitesCountTheirUsesWithinTheir runs the case "invites count their uses within their bounds".
func (f *migrateToAccounts) caseInvitesCountTheirUsesWithinTheir(t *testing.T) {
	s := f.s
	ctx := t.Context()

	for name, insert := range map[string]string{
		"no maker for a user's invite": `INSERT INTO invites (public_id, token_hash, made_by, max_uses, expires_at, created_at)
			VALUES ('bad-1', x'01', 'user', 1, 2, 1)`,
		"a maker for the operator's invite": `INSERT INTO invites (public_id, token_hash, maker_id, made_by, max_uses, expires_at, created_at)
			VALUES ('bad-2', x'02', 2, 'operator', 1, 2, 1)`,
		"no uses at all": `INSERT INTO invites (public_id, token_hash, made_by, max_uses, expires_at, created_at)
			VALUES ('bad-3', x'03', 'operator', 0, 2, 1)`,
		"more than 100 uses": `INSERT INTO invites (public_id, token_hash, made_by, max_uses, expires_at, created_at)
			VALUES ('bad-4', x'04', 'operator', 101, 2, 1)`,
		"used more than it allows": `INSERT INTO invites (public_id, token_hash, made_by, max_uses, uses, expires_at, created_at)
			VALUES ('bad-5', x'05', 'operator', 1, 2, 2, 1)`,
	} {
		if _, err := s.DB().ExecContext(ctx, insert); err == nil {
			t.Errorf("%s: stored", name)
		}
	}
}

// caseADeletedAccountSIdIs runs the case "a deleted account's ID is never given again".
func (f *migrateToAccounts) caseADeletedAccountSIdIs(t *testing.T) {
	s := f.s
	ctx := t.Context()

	insert := func(name string) int64 {
		t.Helper()
		var id int64
		if err := s.DB().QueryRowContext(ctx, `
			INSERT INTO users (public_id, username, role, state, origin, webauthn_handle, created_at)
			VALUES (?, ?, 'user', 'active', 'cli', ?, 1) RETURNING id`, "public-"+name, name, []byte(name)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	newest := insert("fred")
	if _, err := s.DB().ExecContext(ctx, `DELETE FROM users WHERE id = ?`, newest); err != nil {
		t.Fatal(err)
	}
	if next := insert("gina"); next <= newest {
		t.Errorf("the account made after the newest was deleted has the ID %d, want one above %d", next, newest)
	}
}

// caseEachChildSForeignKeyLeads runs the case "each child's foreign key leads an index".
func (f *migrateToAccounts) caseEachChildSForeignKeyLeads(t *testing.T) {
	s := f.s

	for _, c := range []struct{ table, column string }{
		{"passkeys", "user_id"},
		{"one_time_links", "user_id"},
		{"flows", "user_id"},
		{"notices", "user_id"},
		{"invites", "maker_id"},
		{"users", "invite_id"},
		{"device_cookies", "user_id"},
		{"recovery_codes", "user_id"},
		{"oidc_identities", "user_id"},
		{"security_events", "user_id"},
		{"security_events", "at"},
		{"sessions", "user_id"},
		{"sessions", "expires_at"},
		{"flows", "expires_at"},
		{"notice_dismissals", "notice_id"},
		{"notice_dismissals", "session_id"},
	} {
		if !leadingIndex(t, s, c.table, c.column) {
			t.Errorf("no index of %s starts with %s", c.table, c.column)
		}
	}
}

// insertSessionRow stores a session of the account user, with the ID
// hash and public ID tag names, signed in with a password from Firefox on
// Linux, and returns its ID.
func insertSessionRow(t *testing.T, s *store.Store, user int64, tag string) (int64, error) {
	t.Helper()
	var id int64
	err := s.DB().QueryRowContext(t.Context(), `
		INSERT INTO sessions (public_id, id_hash, user_id, method, role_seen, agent_browser, agent_system,
			signed_in_at, created_at, last_seen_at, expires_at)
		VALUES (?, ?, ?, 'password', 'user', 'firefox', 'linux', 1, 1, 1, 2) RETURNING id`,
		"session-"+tag, []byte(tag), user).Scan(&id)
	return id, err
}

func TestSessionsForeignKey(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, dbPath(t))
	for id, name := range map[int64]string{1: "alice", 2: "bob"} {
		if err := insertUser(t, s, id, name, "user"); err != nil {
			t.Fatal(err)
		}
	}
	exec(t, s, `INSERT INTO notices (id, public_id, user_id, kind, created_at, expires_at) VALUES (1, 'n1', 1, 'recovery', 1, 2)`)
	exec(t, s, `INSERT INTO notices (id, public_id, user_id, kind, created_at, expires_at) VALUES (2, 'n2', 2, 'recovery', 1, 2)`)
	alices, err := insertSessionRow(t, s, 1, "alice")
	if err != nil {
		t.Fatalf("a session of an account: %v", err)
	}
	bobs, err := insertSessionRow(t, s, 2, "bob")
	if err != nil {
		t.Fatalf("a session of another account: %v", err)
	}
	exec(t, s, `INSERT INTO notice_dismissals (notice_id, session_id) VALUES (1, ?)`, alices)
	exec(t, s, `INSERT INTO notice_dismissals (notice_id, session_id) VALUES (2, ?)`, bobs)

	t.Run("a session of no account is refused", func(t *testing.T) {
		ctx := t.Context()
		if _, err := insertSessionRow(t, s, 99, "nobody"); err == nil ||
			!strings.Contains(err.Error(), "FOREIGN KEY constraint failed") {
			t.Errorf("a session of no account: %v, want the foreign key to refuse it", err)
		}
		if _, err := s.DB().ExecContext(ctx, `INSERT INTO notice_dismissals (notice_id, session_id) VALUES (1, 999)`); err == nil {
			t.Error("a dismissal by no session was stored")
		}
	})

	t.Run("each closed set is checked", func(t *testing.T) {
		ctx := t.Context()
		for column, value := range map[string]string{
			"method": "magic", "role_seen": "root", "agent_browser": "lynx", "agent_system": "plan9",
		} {
			if _, err := s.DB().ExecContext(ctx, `UPDATE sessions SET `+column+` = ? WHERE id = ?`, value, alices); err == nil {
				t.Errorf("%s %q, outside its set, was stored", column, value)
			}
		}
		for _, mark := range []int{-1, 2} {
			if _, err := s.DB().ExecContext(ctx, `UPDATE sessions SET from_link = ? WHERE id = ?`, mark, alices); err == nil {
				t.Errorf("from_link %d, neither 0 nor 1, was stored", mark)
			}
		}
	})

	t.Run("deleting an account deletes its sessions and their dismissals", func(t *testing.T) {
		exec(t, s, `DELETE FROM users WHERE id = 1`)
		if n := countRows(t, s, `SELECT count(*) FROM sessions WHERE user_id = 1`); n != 0 {
			t.Errorf("%d sessions of the deleted account are left, want 0", n)
		}
		if n := countRows(t, s, `SELECT count(*) FROM notice_dismissals WHERE session_id = ?`, alices); n != 0 {
			t.Errorf("%d dismissals by the deleted account's session are left, want 0", n)
		}
		if n := countRows(t, s, `SELECT count(*) FROM sessions WHERE user_id = 2`); n != 1 {
			t.Errorf("%d sessions of another account, want 1", n)
		}
		if n := countRows(t, s, `SELECT count(*) FROM notice_dismissals WHERE session_id = ?`, bobs); n != 1 {
			t.Errorf("%d dismissals by another account's session, want 1", n)
		}
	})

	t.Run("ending a session deletes its dismissals", func(t *testing.T) {
		exec(t, s, `DELETE FROM sessions WHERE id = ?`, bobs)
		if n := countRows(t, s, `SELECT count(*) FROM notice_dismissals`); n != 0 {
			t.Errorf("%d dismissals are left, want 0", n)
		}
		if n := countRows(t, s, `SELECT count(*) FROM notices`); n != 1 {
			t.Errorf("%d notices are left, want bob's 1: a dismissal's end leaves its notice", n)
		}
	})
}

func TestCheckSchema(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	t.Run("the schema this Pisati makes", func(t *testing.T) {
		s := migratedStore(t, dbPath(t))
		if err := s.CheckSchema(t.Context()); err != nil {
			t.Errorf("CheckSchema: %v, want nil", err)
		}
	})

	t.Run("older", func(t *testing.T) {
		path := dbPath(t)
		old := openStore(t, path, store.WithMigrations(stageZeroMigrations(t)))
		if _, _, err := migrate(t, old, path); err != nil {
			t.Fatal(err)
		}
		before := checksum(t, path)
		s := openStore(t, path)
		err := s.CheckSchema(t.Context())
		if !errors.Is(err, store.ErrSchemaOlder) || errors.Is(err, store.ErrSchemaNewer) {
			t.Errorf("CheckSchema: %v, want ErrSchemaOlder", err)
		}
		if checksum(t, path) != before {
			t.Error("CheckSchema changed the database")
		}
	})

	t.Run("never migrated", func(t *testing.T) {
		s := openStore(t, dbPath(t))
		if err := s.CheckSchema(t.Context()); !errors.Is(err, store.ErrSchemaOlder) {
			t.Errorf("CheckSchema: %v, want ErrSchemaOlder", err)
		}
		if n := schemaSize(t, s); n != 0 {
			t.Errorf("CheckSchema wrote %d schema entries, goose's table among them, want none", n)
		}
	})

	t.Run("newer by one version", func(t *testing.T) {
		path := dbPath(t)
		fsys := newerMigrations(t)
		delete(fsys, "99999_newer.sql")
		// The migration after this Pisati's newest.
		fsys[fmt.Sprintf("%05d_next.sql", newestVersion+1)] = migration("CREATE TABLE next (id INTEGER PRIMARY KEY) STRICT;\n")
		newer := openStore(t, path, store.WithMigrations(fsys))
		if _, _, err := migrate(t, newer, path); err != nil {
			t.Fatal(err)
		}
		if err := openStore(t, path).CheckSchema(t.Context()); !errors.Is(err, store.ErrSchemaNewer) {
			t.Errorf("CheckSchema: %v, want ErrSchemaNewer", err)
		}
	})

	t.Run("newer", func(t *testing.T) {
		path := dbPath(t)
		newer := openStore(t, path, store.WithMigrations(newerMigrations(t)))
		if _, _, err := migrate(t, newer, path); err != nil {
			t.Fatal(err)
		}
		s := openStore(t, path)
		err := s.CheckSchema(t.Context())
		if !errors.Is(err, store.ErrSchemaNewer) || errors.Is(err, store.ErrSchemaOlder) {
			t.Errorf("CheckSchema: %v, want ErrSchemaNewer", err)
		}
		if !strings.Contains(err.Error(), path) {
			t.Errorf("CheckSchema: %v; want the error to name %s", err, path)
		}
	})

	// The job tables, which River's migrations make, have a version of
	// their own, which CheckSchema reads as it reads goose's: from the
	// table River keeps it in, read only.
	t.Run("the job tables absent", func(t *testing.T) {
		path := dbPath(t)
		s := migratedStore(t, path)
		exec(t, s, `DROP TABLE river_migration`)
		size, before := schemaSize(t, s), checksum(t, path)
		err := s.CheckSchema(t.Context())
		if !errors.Is(err, store.ErrSchemaOlder) || errors.Is(err, store.ErrSchemaNewer) {
			t.Fatalf("CheckSchema: %v, want ErrSchemaOlder", err)
		}
		wantNamed(t, err, path, "job tables", "version 0", "run pisati migrate")
		if n := schemaSize(t, s); n != size || checksum(t, path) != before {
			t.Errorf("CheckSchema changed the database: %d schema entries, were %d", n, size)
		}
	})

	t.Run("the job tables part-way updated, before River kept a line", func(t *testing.T) {
		// What River's migrations leave when the process stops after the
		// fourth: its table of versions as it was before the fifth gave
		// it a line column.
		s := migratedStore(t, dbPath(t))
		exec(t, s, `DROP TABLE river_migration`)
		exec(t, s, `CREATE TABLE river_migration (id integer PRIMARY KEY, created_at timestamp NOT NULL DEFAULT
			CURRENT_TIMESTAMP, version integer NOT NULL)`)
		exec(t, s, `INSERT INTO river_migration (version) VALUES (1), (2), (3), (4)`)
		err := s.CheckSchema(t.Context())
		if !errors.Is(err, store.ErrSchemaOlder) {
			t.Fatalf("CheckSchema: %v, want ErrSchemaOlder", err)
		}
		wantNamed(t, err, "job tables", "version 4")
	})

	t.Run("the job tables newer", func(t *testing.T) {
		path := dbPath(t)
		s := migratedStore(t, path)
		setJobsVersion(t, s, newestJobsVersion+1)
		before := checksum(t, path)
		err := s.CheckSchema(t.Context())
		if !errors.Is(err, store.ErrSchemaNewer) || errors.Is(err, store.ErrSchemaOlder) {
			t.Fatalf("CheckSchema: %v, want ErrSchemaNewer", err)
		}
		wantNamed(t, err, path, "job tables", fmt.Sprintf("version %d", newestJobsVersion+1), "a newer Pisati")
		if checksum(t, path) != before {
			t.Error("CheckSchema changed the database")
		}
	})

	t.Run("a Store Open did not return", func(t *testing.T) {
		var s *store.Store
		if err := s.CheckSchema(t.Context()); err == nil {
			t.Error("CheckSchema of the nil Store returned no error")
		}
	})

	t.Run("an ended context", func(t *testing.T) {
		s := migratedStore(t, filepath.Join(t.TempDir(), "pisati.db"))
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if err := s.CheckSchema(ctx); err == nil {
			t.Error("CheckSchema with an ended context returned no error")
		}
	})
}

// TestOnlyTheIndexesAreNotStrict: every table of Pisati's is STRICT but
// the two full-text indexes, which FTS5 makes as virtual tables, and the
// tables FTS5 keeps each one in.
func TestOnlyTheIndexesAreNotStrict(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, dbPath(t))
	rows, err := s.DB().QueryContext(t.Context(), `
		SELECT name, type FROM pragma_table_list
		WHERE schema = 'main' AND strict = 0 AND name NOT LIKE 'sqlite\_%' ESCAPE '\'
			AND name <> 'goose_db_version' AND name NOT LIKE 'river\_%' ESCAPE '\'`)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for rows.Next() {
		var name, kind string
		if err := rows.Scan(&name, &kind); err != nil {
			t.Fatal(errors.Join(err, rows.Close()))
		}
		got[name] = kind
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{}
	for _, index := range []string{"search_words", "search_trigram"} {
		want[index] = "virtual"
		for _, shadow := range []string{"data", "idx", "docsize", "config"} {
			want[index+"_"+shadow] = "shadow"
		}
	}
	if !maps.Equal(got, want) {
		t.Errorf("the tables that are not STRICT are %v, want %v", got, want)
	}
}

// insertRemote stores a remote account of the server host, with the ID id.
func insertRemote(t *testing.T, s *store.Store, id int64, host string) {
	t.Helper()
	mustInsert(t, s, "remote_actors", remoteRow(id, host))
}

// remoteRow is a remote account of the server host, whose address, handle and
// key's address are made from its ID.
func remoteRow(id int64, host string) row {
	n := strconv.FormatInt(id, 10)
	return row{
		"id": id, "iri": "https://" + host + "/users/a" + n, "host": host, "host_key": hostKey(host), "handle": "a" + n + "@" + host,
		"inbox": "https://" + host + "/users/a" + n + "/inbox", "key_id": "https://" + host + "/users/a" + n + "#main-key",
		"public_key": "-----BEGIN PUBLIC KEY-----", "fetched_at": 1, "used_at": 1,
	}
}

// hostKey returns the labels of host in reverse order, each followed by a
// dot.
func hostKey(host string) string {
	labels := strings.Split(host, ".")
	slices.Reverse(labels)
	return strings.Join(labels, ".") + "."
}

// refusedBy fails the test for each statement s stores.
func refusedBy(t *testing.T, s *store.Store, statements ...string) {
	t.Helper()
	for _, bad := range statements {
		if _, err := s.DB().ExecContext(t.Context(), bad); err == nil {
			t.Errorf("%s: stored", bad)
		}
	}
}

// TestFederationSchema: the tables federation needs, each STRICT, with its
// columns' defaults and checks, its keys, and what goes with what it
// belongs to: a user's blogs' followers, blocks, reactions and mentions go
// with the user, and its blogs' actors lose their blog; a post's reactions,
// mentions and waiting activities go with the post, but the activity that
// tells of the post's deletion, which names its object and no post, stays.
func TestFederationSchema(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	f := newFederationSchema(t)
	t.Run("the site's federation settings start off", f.caseTheSiteSFederationSettingsStart)
	t.Run("every table is strict and no column holds an address of a visitor", f.caseEveryTableIsStrictAndNo)
	f.makeUsersBlogsAndPosts(t)
	t.Run("a post keeps the number of its object, and when it went public", f.caseAPostKeepsTheNumberOf)
	t.Run("a domain is on one list once", f.caseADomainIsOnOneList)
	t.Run("a local actor has a public ID, at most one blog, and a key pair or none", f.caseALocalActorHasAPublic)
	t.Run("a remote account is known by its address and its key's", f.caseARemoteAccountIsKnownBy)
	t.Run("a domain's range of host keys holds it and its subdomains, and no other", f.caseADomainSRangeOfHost)
	t.Run("a follower follows a blog once, and goes with the blog and with the account", f.caseAFollowerFollowsABlogOnce)
	t.Run("a blog blocks an account once", f.caseABlogBlocksAnAccountOnce)
	t.Run("a reaction is a like or a boost, once for each account and object", f.caseAReactionIsALikeOr)
	t.Run("a mention names an account or a blog, and is read by its text", f.caseAMentionNamesAnAccountOr)
	t.Run("an activity to send is of a kind, with what it is about and the inboxes to reach", f.caseAnActivityToSendIsOf)
	t.Run("deleting a post removes its reactions, mentions and waiting create and update, and keeps its delete", f.caseDeletingAPostRemovesItsReactions)
	t.Run("deleting a user removes its blogs' followers, blocks, reactions and mentions, and frees their actors", f.caseDeletingAUserRemovesItsBlogs)
	t.Run("deleting a local actor removes what it was to send", f.caseDeletingALocalActorRemovesWhat)
}

// federationSchema is what the cases of TestFederationSchema share.
type federationSchema struct {
	s *store.Store
}

// newFederationSchema makes the fixture of TestFederationSchema.
func newFederationSchema(t *testing.T) *federationSchema {
	t.Helper()

	s := migratedStore(t, dbPath(t))
	return &federationSchema{s: s}
}

// caseTheSiteSFederationSettingsStart runs the case "the site's federation settings start off".
func (f *federationSchema) caseTheSiteSFederationSettingsStart(t *testing.T) {
	s := f.s

	var federation, usage int
	var mode, federated string
	if err := s.DB().QueryRowContext(t.Context(), `SELECT federation, federation_mode, nodeinfo_usage, federated_mode
		FROM site_settings WHERE id = 1`).Scan(&federation, &mode, &usage, &federated); err != nil {
		t.Fatal(err)
	}
	if federation != 0 || mode != "open" || usage != 0 || federated != "" {
		t.Errorf("settings = %d, %q, %d, %q; want 0, open, 0, none", federation, mode, usage, federated)
	}
	refusedBy(t, s, `UPDATE site_settings SET federation = 2`, `UPDATE site_settings SET federation_mode = 'closed'`,
		`UPDATE site_settings SET nodeinfo_usage = -1`, `UPDATE site_settings SET federated_mode = 'both'`,
		`UPDATE site_settings SET federation_mode = NULL`)
	exec(t, s, `UPDATE site_settings SET federation = 1, federation_mode = 'allow-list', nodeinfo_usage = 1,
		federated_mode = 'single'`)
	exec(t, s, `UPDATE site_settings SET federated_mode = 'multi'`)
}

// caseEveryTableIsStrictAndNo runs the case "every table is strict and no column holds an address of a visitor".
func (f *federationSchema) caseEveryTableIsStrictAndNo(t *testing.T) {
	s := f.s

	for _, name := range []string{
		"federation_domains", "local_actors", "remote_actors", "remote_hosts", "followers",
		"blog_blocks", "reactions", "post_mentions", "outbox", "outbox_inboxes",
	} {
		if kind := tables(t, s)[name]; kind != "strict table" {
			t.Errorf("%s is a %q, want a strict table", name, kind)
		}
	}
	for _, name := range []string{"federation_domains", "remote_hosts", "reactions", "post_mentions"} {
		if n := countRows(t, s, `SELECT wr FROM pragma_table_list WHERE name = ?`, name); n != 1 {
			t.Errorf("%s is not WITHOUT ROWID", name)
		}
	}
	if n := countRows(t, s, `
		SELECT count(*) FROM sqlite_schema AS s, pragma_table_info(s.name) AS c
		WHERE s.type = 'table' AND s.name IN ('federation_domains', 'local_actors', 'remote_actors', 'remote_hosts',
			'followers', 'blog_blocks', 'reactions', 'post_mentions', 'outbox', 'outbox_inboxes')
			AND (c.name LIKE '%ip%' OR c.name LIKE '%addr%')`); n != 0 {
		t.Errorf("%d columns of the federation tables are named for an address", n)
	}
}

// makeUsersBlogsAndPosts makes two users, a blog of each, and a post in each blog.
func (f *federationSchema) makeUsersBlogsAndPosts(t *testing.T) {
	s := f.s

	if err := insertUser(t, s, 1, "alice", "user"); err != nil {
		t.Fatal(err)
	}
	if err := insertUser(t, s, 2, "bob", "user"); err != nil {
		t.Fatal(err)
	}
	mustInsert(t, s, "blogs", blogRow(1, 1, "notes"))
	mustInsert(t, s, "blogs", blogRow(2, 2, "other"))
	mustInsert(t, s, "posts", postRow(1, 1, "first"))
	mustInsert(t, s, "posts", postRow(2, 2, "second"))
}

// caseAPostKeepsTheNumberOf runs the case "a post keeps the number of its object, and when it went public".
func (f *federationSchema) caseAPostKeepsTheNumberOf(t *testing.T) {
	s := f.s

	var number, counts int
	var published any
	if err := s.DB().QueryRowContext(t.Context(), `SELECT object_number, object_published_at, counts_changed_at
		FROM posts WHERE id = 1`).Scan(&number, &published, &counts); err != nil {
		t.Fatal(err)
	}
	if number != 0 || published != nil || counts != 0 {
		t.Errorf("object_number, object_published_at, counts_changed_at = %d, %v, %d; want 0, nil, 0", number, published, counts)
	}
	refusedBy(t, s, `UPDATE posts SET object_number = -1 WHERE id = 1`, `UPDATE posts SET counts_changed_at = NULL WHERE id = 1`)
	exec(t, s, `UPDATE posts SET object_number = 2, object_published_at = 5, counts_changed_at = 6 WHERE id = 1`)
}

// caseADomainIsOnOneList runs the case "a domain is on one list once".
func (f *federationSchema) caseADomainIsOnOneList(t *testing.T) {
	s := f.s

	refusedBy(t, s, `INSERT INTO federation_domains (domain, list, added_at) VALUES ('a.example', 'deny', 1)`,
		`INSERT INTO federation_domains (domain, list, added_at) VALUES (NULL, 'block', 1)`)
	exec(t, s, `INSERT INTO federation_domains (domain, list, added_at) VALUES ('a.example', 'block', 1)`)
	exec(t, s, `INSERT INTO federation_domains (domain, list, added_at) VALUES ('a.example', 'allow', 1)`)
	refusedBy(t, s, `INSERT INTO federation_domains (domain, list, added_at) VALUES ('a.example', 'block', 2)`)
}

// caseALocalActorHasAPublic runs the case "a local actor has a public ID, at most one blog, and a key pair or none".
func (f *federationSchema) caseALocalActorHasAPublic(t *testing.T) {
	s := f.s

	mustInsert(t, s, "local_actors", row{"id": 1, "public_id": "site", "made_at": 1})
	mustInsert(t, s, "local_actors", row{"id": 2, "public_id": "blog-notes", "blog_id": 1, "made_at": 1})
	mustInsert(t, s, "local_actors", row{"id": 3, "public_id": "blog-other", "blog_id": 2, "made_at": 1})
	refusedBy(t, s,
		`INSERT INTO local_actors (public_id, made_at) VALUES ('site', 1)`,
		`INSERT INTO local_actors (public_id, blog_id, made_at) VALUES ('again', 1, 1)`,
		`INSERT INTO local_actors (public_id, blog_id, made_at) VALUES ('nobody', 99, 1)`,
		`UPDATE local_actors SET private_key = x'00' WHERE id = 1`,
		`UPDATE local_actors SET public_key = 'pem' WHERE id = 1`,
		`UPDATE local_actors SET departed_at = NULL, made_at = NULL WHERE id = 1`)
	exec(t, s, `UPDATE local_actors SET public_key = 'pem', private_key = x'00' WHERE id = 1`)
	exec(t, s, `UPDATE local_actors SET public_key = NULL, private_key = NULL, departed_at = 9 WHERE id = 1`)
	exec(t, s, `UPDATE local_actors SET public_key = 'pem', private_key = x'01', rotated_at = 3 WHERE id = 2`)
}

// caseARemoteAccountIsKnownBy runs the case "a remote account is known by its address and its key's".
func (f *federationSchema) caseARemoteAccountIsKnownBy(t *testing.T) {
	s := f.s

	insertRemote(t, s, 1, "far.example")
	insertRemote(t, s, 2, "far.example")
	insertRemote(t, s, 3, "other.example")
	refused := remoteRow(9, "far.example")
	for name, over := range map[string]row{
		"its address again": {"iri": remoteRow(1, "far.example")["iri"]},
		"its key again":     {"key_id": remoteRow(1, "far.example")["key_id"]},
		"no inbox":          {"inbox": nil},
		"a refetch of 2":    {"refetch": 2},
	} {
		r := refused.with(over)
		if err := insertRow(t, s, "remote_actors", r); err == nil {
			t.Errorf("a remote account with %s was stored", name)
		}
	}
	mustInsert(t, s, "remote_actors", remoteRow(4, "far.example").with(row{"shared_inbox": "https://far.example/inbox", "refetch": 1}))
	refusedBy(t, s, `INSERT INTO remote_hosts (host, failing_since, failing_days, last_failed_day) VALUES (NULL, 1, 1, 0)`)
	refusedBy(t, s, `INSERT INTO remote_hosts (host, failing_since) VALUES ('near.example', 1)`)
	refusedBy(t, s, `INSERT INTO remote_hosts (host, failing_days) VALUES ('near.example', 1)`)
	refusedBy(t, s, `INSERT INTO remote_hosts (host, last_failed_day) VALUES ('near.example', 1)`)
	refusedBy(t, s, `INSERT INTO remote_hosts (host, failing_since, failing_days, last_failed_day) VALUES ('near.example', 1, 0, 0)`)
	exec(t, s, `INSERT INTO remote_hosts (host, failing_since, failing_days, last_failed_day) VALUES ('far.example', 5, 1, 0)`)
	refusedBy(t, s, `INSERT INTO remote_hosts (host) VALUES ('far.example')`)
	for _, c := range []struct{ table, column string }{
		{"remote_actors", "host"},
		{"remote_actors", "used_at"},
		{"followers", "actor_id"},
		{"reactions", "activity_iri"},
		{"reactions", "actor_id"},
		{"outbox_inboxes", "host"},
		{"post_mentions", "actor_id"},
		{"post_mentions", "blog_id"},
		{"outbox", "post_id"},
		{"outbox", "actor_id"},
		{"federation_domains", "list"},
	} {
		if !leadingIndex(t, s, c.table, c.column) {
			t.Errorf("no index of %s starts with %s", c.table, c.column)
		}
	}
}

// caseADomainSRangeOfHost runs the case "a domain's range of host keys holds it and its subdomains, and no other".
func (f *federationSchema) caseADomainSRangeOfHost(t *testing.T) {
	s := f.s

	hosts := []string{"b.example", "a.b.example", "ab.example", "example", "xb.example", "b.example.org"}
	for i, h := range hosts {
		mustInsert(t, s, "remote_actors", remoteRow(int64(100+i), h))
	}
	rows, err := s.DB().QueryContext(t.Context(), `SELECT host FROM remote_actors
		WHERE host_key >= 'example.b.' AND host_key < 'example.b/' AND id >= 100 ORDER BY host`)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			t.Fatal(err)
		}
		got = append(got, h)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		t.Fatal(err)
	}
	if want := []string{"a.b.example", "b.example"}; !slices.Equal(got, want) {
		t.Errorf("the range holds %q, want %q", got, want)
	}
	refusedBy(t, s, `UPDATE remote_actors SET host_key = 'x' WHERE id = 100`)
	exec(t, s, `DELETE FROM remote_actors WHERE id >= 100`)
}

// caseAFollowerFollowsABlogOnce runs the case "a follower follows a blog once, and goes with the blog and with the account".
func (f *federationSchema) caseAFollowerFollowsABlogOnce(t *testing.T) {
	s := f.s

	mustInsert(t, s, "followers", row{"id": 1, "public_id": "f1", "blog_id": 1, "actor_id": 1, "follow_iri": "https://far.example/f1", "created_at": 1})
	mustInsert(t, s, "followers", row{"id": 2, "public_id": "f2", "blog_id": 1, "actor_id": 2, "follow_iri": "https://far.example/f2", "created_at": 1})
	mustInsert(t, s, "followers", row{"id": 3, "public_id": "f3", "blog_id": 2, "actor_id": 1, "follow_iri": "https://far.example/f3", "created_at": 1})
	refusedBy(t, s,
		`INSERT INTO followers (public_id, blog_id, actor_id, follow_iri, created_at) VALUES ('f9', 1, 1, 'x', 1)`,
		`INSERT INTO followers (public_id, blog_id, actor_id, follow_iri, created_at) VALUES ('f1', 1, 3, 'x', 1)`,
		`INSERT INTO followers (public_id, blog_id, actor_id, follow_iri, created_at) VALUES ('f8', 99, 3, 'x', 1)`,
		`INSERT INTO followers (public_id, blog_id, actor_id, follow_iri, created_at) VALUES ('f8', 1, 99, 'x', 1)`)
	exec(t, s, `DELETE FROM remote_actors WHERE id = 2`)
	if n := countRows(t, s, `SELECT count(*) FROM followers WHERE actor_id = 2`); n != 0 {
		t.Errorf("%d followers of a deleted account are left", n)
	}
	insertRemote(t, s, 2, "far.example")
}

// caseABlogBlocksAnAccountOnce runs the case "a blog blocks an account once".
func (f *federationSchema) caseABlogBlocksAnAccountOnce(t *testing.T) {
	s := f.s

	mustInsert(t, s, "blog_blocks", row{"id": 1, "public_id": "b1", "blog_id": 1, "actor_iri": "https://far.example/users/a1", "handle": "a1@far.example", "created_at": 1})
	mustInsert(t, s, "blog_blocks", row{"id": 2, "public_id": "b2", "blog_id": 2, "actor_iri": "https://far.example/users/a1", "handle": "a1@far.example", "created_at": 1})
	refusedBy(t, s,
		`INSERT INTO blog_blocks (public_id, blog_id, actor_iri, handle, created_at) VALUES ('b3', 1, 'https://far.example/users/a1', 'h', 1)`,
		`INSERT INTO blog_blocks (public_id, blog_id, actor_iri, handle, created_at) VALUES ('b1', 1, 'https://far.example/other', 'h', 1)`)
}

// caseAReactionIsALikeOr runs the case "a reaction is a like or a boost, once for each account and object".
func (f *federationSchema) caseAReactionIsALikeOr(t *testing.T) {
	s := f.s

	add := func(post, number int64, kind string, actor int64, iri string) row {
		return row{"post_id": post, "number": number, "kind": kind, "actor_id": actor, "activity_iri": iri, "created_at": 1}
	}
	mustInsert(t, s, "reactions", add(1, 2, "like", 1, "https://far.example/l1"))
	mustInsert(t, s, "reactions", add(1, 2, "boost", 1, "https://far.example/b1"))
	mustInsert(t, s, "reactions", add(1, 1, "like", 1, "https://far.example/l0"))
	mustInsert(t, s, "reactions", add(2, 0, "like", 3, "https://other.example/l2"))
	for name, r := range map[string]row{
		"a repeat":         add(1, 2, "like", 1, "https://far.example/l1b"),
		"another kind":     add(1, 2, "share", 2, "https://far.example/x"),
		"a missing post":   add(99, 0, "like", 2, "https://far.example/x"),
		"a missing author": add(1, 2, "like", 99, "https://far.example/x"),
		"a negative count": add(1, -1, "like", 2, "https://far.example/x"),
	} {
		if err := insertRow(t, s, "reactions", r); err == nil {
			t.Errorf("%s was stored", name)
		}
	}
}

// caseAMentionNamesAnAccountOr runs the case "a mention names an account or a blog, and is read by its text".
func (f *federationSchema) caseAMentionNamesAnAccountOr(t *testing.T) {
	s := f.s

	mustInsert(t, s, "post_mentions", row{"post_id": 1, "written": "@a1@far.example", "actor_id": 1, "link": "https://far.example/@a1", "resolved_at": 1})
	mustInsert(t, s, "post_mentions", row{"post_id": 1, "written": "@other", "blog_id": 2, "link": "/other", "resolved_at": 1})
	refusedBy(t, s,
		`INSERT INTO post_mentions (post_id, written, actor_id, link, resolved_at) VALUES (1, '@a1@far.example', 2, 'l', 1)`,
		`INSERT INTO post_mentions (post_id, written, actor_id, blog_id, link, resolved_at) VALUES (1, '@both', 2, 2, 'l', 1)`,
		`INSERT INTO post_mentions (post_id, written, actor_id, link, resolved_at) VALUES (99, '@x', 2, 'l', 1)`)
}

// caseAnActivityToSendIsOf runs the case "an activity to send is of a kind, with what it is about and the inboxes to reach".
func (f *federationSchema) caseAnActivityToSendIsOf(t *testing.T) {
	s := f.s

	out := func(id int64, kind string, over row) row {
		return row{"id": id, "actor_id": 2, "kind": kind, "created_at": 1}.with(over)
	}
	mustInsert(t, s, "outbox", out(1, "create", row{"post_id": 1, "number": 2, "body": []byte("the post's text")}))
	mustInsert(t, s, "outbox", out(2, "update", row{"post_id": 1, "number": 2}))
	mustInsert(t, s, "outbox", out(3, "delete", row{"object_iri": "https://site.example/users/blog-notes/posts/first/1"}))
	mustInsert(t, s, "outbox", out(4, "accept", row{"follow_iri": "https://far.example/f1", "follower_iri": "https://far.example/users/a1"}))
	mustInsert(t, s, "outbox", out(5, "reject", row{"follow_iri": "https://far.example/f1", "follower_iri": "https://far.example/users/a1"}))
	mustInsert(t, s, "outbox", out(6, "actor-update", nil))
	mustInsert(t, s, "outbox", out(7, "actor-delete", row{"fanned_at": 3}))
	mustInsert(t, s, "outbox", out(9, "quote-reject", row{
		"follow_iri": "https://far.example/q1", "follower_iri": "https://far.example/users/a1",
		"object_iri": "https://site.example/users/blog-notes/posts/first/1",
	}))
	// The quote's reject is not one of the rows the later steps count.
	exec(t, s, `DELETE FROM outbox WHERE id = 9`)
	quote := func(over row) row {
		return out(8, "quote-reject", row{
			"follow_iri": "https://far.example/q1", "follower_iri": "https://far.example/users/a1", "object_iri": "https://x.example/o",
		}.with(over))
	}
	for name, r := range map[string]row{
		"a quote's reject with no object":    quote(row{"object_iri": nil}),
		"a quote's reject that names a post": quote(row{"post_id": 1}),
		"a quote's reject with no request":   quote(row{"follow_iri": nil}),
	} {
		if err := insertRow(t, s, "outbox", r); err == nil {
			t.Errorf("%s was stored", name)
		}
	}
	for name, r := range map[string]row{
		"another kind":                         out(8, "move", nil),
		"a create with no post":                out(8, "create", row{"number": 1}),
		"a create with no object number":       out(8, "create", row{"post_id": 1}),
		"an update with no object number":      out(8, "update", row{"post_id": 1}),
		"an update with no post":               out(8, "update", nil),
		"a delete that names its post":         out(8, "delete", row{"post_id": 1, "object_iri": "https://x.example/o"}),
		"a delete that names no object":        out(8, "delete", nil),
		"an accept with no follow":             out(8, "accept", row{"follower_iri": "https://far.example/users/a1"}),
		"a reject with no follower":            out(8, "reject", row{"follow_iri": "https://far.example/f1"}),
		"an actor that is not there":           out(8, "actor-update", row{"actor_id": 99}),
		"a post that is not there":             out(8, "create", row{"post_id": 99}),
		"a negative object number":             out(8, "update", row{"post_id": 1, "number": -1}),
		"no time it was made":                  out(8, "actor-update", row{"created_at": nil}),
		"a body that is not bytes":             out(8, "actor-update", row{"body": 5}),
		"a time it was fanned that is no time": out(8, "actor-update", row{"fanned_at": "soon"}),
	} {
		if err := insertRow(t, s, "outbox", r); err == nil {
			t.Errorf("%s was stored", name)
		}
	}
	mustInsert(t, s, "outbox_inboxes", row{"id": 1, "outbox_id": 1, "inbox": "https://far.example/inbox", "host": "far.example"})
	mustInsert(t, s, "outbox_inboxes", row{"id": 2, "outbox_id": 1, "inbox": "https://other.example/inbox", "host": "other.example"})
	mustInsert(t, s, "outbox_inboxes", row{"id": 3, "outbox_id": 3, "inbox": "https://far.example/inbox", "host": "far.example"})
	refusedBy(t, s,
		`INSERT INTO outbox_inboxes (outbox_id, inbox, host) VALUES (1, 'https://far.example/inbox', 'far.example')`,
		`INSERT INTO outbox_inboxes (outbox_id, inbox, host) VALUES (99, 'https://far.example/x', 'far.example')`)
}

// caseDeletingAPostRemovesItsReactions runs the case "deleting a post removes its reactions, mentions and waiting create and update, and keeps its delete".
func (f *federationSchema) caseDeletingAPostRemovesItsReactions(t *testing.T) {
	s := f.s

	exec(t, s, `DELETE FROM posts WHERE id = 1`)
	for table, want := range map[string]int{
		"reactions WHERE post_id = 1": 0, "reactions": 1, "post_mentions": 0,
		"outbox WHERE kind IN ('create', 'update')": 0, "outbox WHERE kind = 'delete'": 1,
		"outbox_inboxes WHERE outbox_id IN (1, 2)": 0, "outbox_inboxes WHERE outbox_id = 3": 1,
	} {
		if n := countRows(t, s, `SELECT count(*) FROM `+table); n != want {
			t.Errorf("%s: %d rows, want %d", table, n, want)
		}
	}
	var postID any = 0
	if err := s.DB().QueryRowContext(t.Context(), `SELECT post_id FROM outbox WHERE kind = 'delete'`).Scan(&postID); err != nil || postID != nil {
		t.Errorf("the delete's post = %v, %v; want none", postID, err)
	}
}

// caseDeletingAUserRemovesItsBlogs runs the case "deleting a user removes its blogs' followers, blocks, reactions and mentions, and frees their actors".
func (f *federationSchema) caseDeletingAUserRemovesItsBlogs(t *testing.T) {
	s := f.s

	mustInsert(t, s, "posts", postRow(3, 1, "third"))
	mustInsert(t, s, "reactions", row{"post_id": 3, "number": 0, "kind": "like", "actor_id": 2, "activity_iri": "https://far.example/l3", "created_at": 1})
	mustInsert(t, s, "post_mentions", row{"post_id": 3, "written": "@a2@far.example", "actor_id": 2, "link": "l", "resolved_at": 1})
	mustInsert(t, s, "post_mentions", row{"post_id": 2, "written": "@notes", "blog_id": 1, "link": "/notes", "resolved_at": 1})
	exec(t, s, `DELETE FROM users WHERE id = 1`)
	for table, want := range map[string]int{
		"blogs WHERE id = 1": 0, "followers WHERE blog_id = 1": 0, "blog_blocks WHERE blog_id = 1": 0,
		"reactions WHERE post_id = 3": 0, "post_mentions WHERE post_id = 3": 0,
		"followers": 1, "blog_blocks": 1, "reactions": 1, "local_actors": 3, "remote_actors": 4,
		"local_actors WHERE blog_id IS NULL AND public_id = 'blog-notes'": 1,
		"post_mentions WHERE written = '@notes' AND blog_id IS NULL":      1,
		"outbox WHERE actor_id = 2":                                       5,
	} {
		if n := countRows(t, s, `SELECT count(*) FROM `+table); n != want {
			t.Errorf("%s: %d rows, want %d", table, n, want)
		}
	}
	exec(t, s, `DELETE FROM remote_actors WHERE id = 3`)
	if n := countRows(t, s, `SELECT count(*) FROM reactions`); n != 0 {
		t.Errorf("%d reactions of a deleted account are left", n)
	}
}

// caseDeletingALocalActorRemovesWhat runs the case "deleting a local actor removes what it was to send".
func (f *federationSchema) caseDeletingALocalActorRemovesWhat(t *testing.T) {
	s := f.s

	exec(t, s, `DELETE FROM local_actors WHERE id = 2`)
	if n := countRows(t, s, `SELECT count(*) FROM outbox`); n != 0 {
		t.Errorf("%d activities of a deleted actor are left", n)
	}
}

// beforeMail is what stage 4's Pisati was built with: every migration
// before mail's.
func beforeMail(t *testing.T) fstest.MapFS {
	t.Helper()
	ours := os.DirFS("migrations")
	names, err := fs.Glob(ours, "*.sql")
	if err != nil || len(names) == 0 {
		t.Fatalf("Pisati's migrations: %v, %v", names, err)
	}
	fsys := fstest.MapFS{}
	for _, name := range names {
		if name >= "00006" {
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

// TestMailSchema: the tables mail needs, each STRICT, with its columns'
// defaults and checks, its keys, and what goes with what it belongs to: a
// user's address, address changes, reset token, outbox rows, blogs'
// subscribers, mailings and their recipients go with the user; a post's
// mailing goes with the post; a subscriber's recipient rows go with the
// subscriber. The rebuilt notices keep every session's dismissals.
func TestMailSchema(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	f := newMailSchema(t)
	t.Run("a dismissal outlives the migration", f.caseADismissalOutlivesTheMigration)
	f.openMigratedStore(t)
	t.Run("the site offers subscriptions, and each blog starts with its newsletter off", f.caseTheSiteOffersSubscriptionsAndEach)
	f.makeUsersBlogsAndPosts(t)
	t.Run("a blog's newsletter settings and a post's skip start as the defaults", f.caseABlogSNewsletterSettingsAnd)
	t.Run("the log and the notices take the kinds mail adds", f.caseTheLogAndTheNoticesTake)
	t.Run("every table is strict, and the keyed ones have no rowid", f.caseEveryTableIsStrictAndThe)
	t.Run("the mail key is one row", f.caseTheMailKeyIsOneRow)
	f.makeKeyBuilders(t)
	t.Run("an account has one address, and an address one account", f.caseAnAccountHasOneAddressAnd)
	f.makeChangeRows(t)
	t.Run("an address change is an add, a change or a removal, one pending at a time", f.caseAnAddressChangeIsAnAdd)
	t.Run("an account has one reset token", f.caseAnAccountHasOneResetToken)
	f.makeSubscriberRows(t)
	t.Run("a subscriber is an address or a member, once a blog", f.caseASubscriberIsAnAddressOr)
	t.Run("a blog has one reply-to address, with a token only until confirmed", f.caseABlogHasOneReplyTo)
	t.Run("a window counts one value for one purpose", f.caseAWindowCountsOneValueFor)
	f.makeMailingRows(t)
	t.Run("a mailing is a post's newsletter or an admin message, with its counts", f.caseAMailingIsAPostS)
	t.Run("a recipient is a subscriber or an account, once a mailing", f.caseARecipientIsASubscriberOr)
	t.Run("an outbox row is account or blog mail, with what it is about", f.caseAnOutboxRowIsAccountOr)
	t.Run("deleting a subscriber removes its recipient rows and its outbox rows", f.caseDeletingASubscriberRemovesItsRecipient)
	t.Run("deleting a post removes its mailing, its recipients and its outbox rows", f.caseDeletingAPostRemovesItsMailing)
	t.Run("deleting a notice removes its outbox row", f.caseDeletingANoticeRemovesItsOutbox)
	t.Run("deleting an admin message removes its mailing", f.caseDeletingAnAdminMessageRemovesIts)
	t.Run("deleting a user removes all mail holds of it", f.caseDeletingAUserRemovesAllMail)
	t.Run("deleting a member removes their subscriptions to other blogs", f.caseDeletingAMemberRemovesTheirSubscriptions)
	t.Run("deleting a blog removes its reply-to address and its outbox rows", f.caseDeletingABlogRemovesItsReply)
}

// mailSchema is what the cases of TestMailSchema share.
type mailSchema struct {
	s         *store.Store
	lookup    func(b byte) []byte
	hash      func(b byte) []byte
	change    func(id int64, user int64, kind string, over row) row
	pending   func(id, blog int64, b byte) row
	confirmed func(id, blog int64, b byte) row
	member    func(id, blog, user int64) row
	mailing   func(id int64, kind string, over row) row
}

// newMailSchema makes the fixture of TestMailSchema.
func newMailSchema(t *testing.T) *mailSchema {
	t.Helper()

	return &mailSchema{}
}

// caseADismissalOutlivesTheMigration runs the case "a dismissal outlives the migration".
func (f *mailSchema) caseADismissalOutlivesTheMigration(t *testing.T) {
	path := dbPath(t)
	lock := lockOn(t, filepath.Dir(path))
	old, err := store.Open(t.Context(), path, store.WithMigrations(beforeMail(t)))
	if err != nil {
		t.Fatal(err)
	}
	if _, to, err := old.Migrate(t.Context(), lock); err != nil || to != 5 {
		t.Fatalf("Migrate to stage 4's schema = %d, %v; want 5", to, err)
	}
	if err := insertUser(t, old, 1, "alice", "user"); err != nil {
		t.Fatal(err)
	}
	session, err := insertSessionRow(t, old, 1, "a")
	if err != nil {
		t.Fatal(err)
	}
	exec(t, old, `INSERT INTO notices (id, public_id, user_id, kind, created_at, expires_at)
		VALUES (7, 'n7', 1, 'recovery', 1, 99)`)
	exec(t, old, `INSERT INTO notice_dismissals (notice_id, session_id) VALUES (7, ?)`, session)
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	s := openStore(t, path)
	if from, to, err := s.Migrate(t.Context(), lock); err != nil || from != 5 || to != newestVersion {
		t.Fatalf("Migrate = %d, %d, %v; want 5, %d", from, to, err, newestVersion)
	}
	if n := countRows(t, s, `SELECT count(*) FROM notice_dismissals WHERE notice_id = 7 AND session_id = ?`, session); n != 1 {
		t.Fatalf("%d dismissals after the migration, want the one made before", n)
	}
	if n := countRows(t, s, `SELECT count(*) FROM pragma_foreign_key_list('notice_dismissals') WHERE "table" = 'notices'`); n != 1 {
		t.Errorf("notice_dismissals refers to notices %d times, want once", n)
	}
	exec(t, s, `DELETE FROM notices WHERE id = 7`)
	if n := countRows(t, s, `SELECT count(*) FROM notice_dismissals`); n != 0 {
		t.Errorf("%d dismissals of a deleted notice are left", n)
	}
}

// openMigratedStore opens a migrated store.
func (f *mailSchema) openMigratedStore(t *testing.T) {
	f.s = migratedStore(t, dbPath(t))
}

// caseTheSiteOffersSubscriptionsAndEach runs the case "the site offers subscriptions, and each blog starts with its newsletter off".
func (f *mailSchema) caseTheSiteOffersSubscriptionsAndEach(t *testing.T) {
	s := f.s

	if n := countRows(t, s, `SELECT subscriptions FROM site_settings WHERE id = 1`); n != 1 {
		t.Errorf("subscriptions = %d, want 1", n)
	}
	refusedBy(t, s, `UPDATE site_settings SET subscriptions = 2`, `UPDATE site_settings SET subscriptions = NULL`)
	exec(t, s, `UPDATE site_settings SET subscriptions = 0`)
	exec(t, s, `UPDATE site_settings SET subscriptions = 1`)
}

// makeUsersBlogsAndPosts makes three users, two blogs and three posts.
func (f *mailSchema) makeUsersBlogsAndPosts(t *testing.T) {
	s := f.s

	for id, name := range map[int64]string{1: "alice", 2: "bob", 3: "carol"} {
		if err := insertUser(t, s, id, name, "user"); err != nil {
			t.Fatal(err)
		}
	}
	mustInsert(t, s, "blogs", blogRow(1, 1, "notes"))
	mustInsert(t, s, "blogs", blogRow(2, 2, "other"))
	mustInsert(t, s, "posts", postRow(1, 1, "first"))
	mustInsert(t, s, "posts", postRow(2, 1, "second"))
	mustInsert(t, s, "posts", postRow(3, 2, "third"))
}

// caseABlogSNewsletterSettingsAnd runs the case "a blog's newsletter settings and a post's skip start as the defaults".
func (f *mailSchema) caseABlogSNewsletterSettingsAnd(t *testing.T) {
	s := f.s

	var on, hold, skip int
	var format, length, postal string
	if err := s.DB().QueryRowContext(t.Context(), `SELECT mail_on, mail_format, mail_length, mail_hold_minutes, mail_postal
		FROM blogs WHERE id = 1`).Scan(&on, &format, &length, &hold, &postal); err != nil {
		t.Fatal(err)
	}
	if on != 0 || format != "html" || length != "full" || hold != 10 || postal != "" {
		t.Errorf("settings = %d, %q, %q, %d, %q; want 0, html, full, 10, none", on, format, length, hold, postal)
	}
	if err := s.DB().QueryRowContext(t.Context(), `SELECT mail_skip FROM posts WHERE id = 1`).Scan(&skip); err != nil || skip != 0 {
		t.Errorf("mail_skip = %d, %v; want 0", skip, err)
	}
	refusedBy(t, s,
		`UPDATE blogs SET mail_on = 2 WHERE id = 1`,
		`UPDATE blogs SET mail_format = 'rich' WHERE id = 1`,
		`UPDATE blogs SET mail_length = 'summary' WHERE id = 1`,
		`UPDATE blogs SET mail_hold_minutes = -1 WHERE id = 1`,
		`UPDATE blogs SET mail_hold_minutes = 1441 WHERE id = 1`,
		`UPDATE blogs SET mail_postal = NULL WHERE id = 1`,
		`UPDATE blogs SET mail_postal = '`+strings.Repeat("a", 301)+`' WHERE id = 1`,
		`UPDATE posts SET mail_skip = 2 WHERE id = 1`)
	exec(t, s, `UPDATE blogs SET mail_on = 1, mail_format = 'text', mail_length = 'excerpt', mail_hold_minutes = 1440,
		mail_postal = '`+strings.Repeat("a", 300)+`' WHERE id = 2`)
	exec(t, s, `UPDATE blogs SET mail_hold_minutes = 0 WHERE id = 2`)
	exec(t, s, `UPDATE posts SET mail_skip = 1 WHERE id = 3`)
}

// caseTheLogAndTheNoticesTake runs the case "the log and the notices take the kinds mail adds".
func (f *mailSchema) caseTheLogAndTheNoticesTake(t *testing.T) {
	s := f.s

	for seq, kind := range []string{"address-added", "address-changed", "address-removed", "address-reported", "password-reset"} {
		exec(t, s, `INSERT INTO security_events (user_id, seq, prev_mac, mac, kind, actor, at)
			VALUES (3, ?, zeroblob(32), zeroblob(32), ?, 'account', 1)`, seq+1, kind)
	}
	exec(t, s, `INSERT INTO notices (id, public_id, user_id, kind, created_at, expires_at)
		VALUES (1, 'n1', 1, 'address-changed', 1, 99)`)
	refusedBy(t, s,
		`INSERT INTO security_events (user_id, seq, prev_mac, mac, kind, actor, at)
			VALUES (3, 99, zeroblob(32), zeroblob(32), 'address-moved', 'account', 1)`,
		`INSERT INTO notices (public_id, user_id, kind, created_at, expires_at) VALUES ('n9', 1, 'address-moved', 1, 99)`,
		`INSERT INTO notices (public_id, user_id, kind, agent_browser, agent_system, created_at, expires_at)
			VALUES ('n9', 1, 'address-changed', 'firefox', 'linux', 1, 99)`)
}

// caseEveryTableIsStrictAndThe runs the case "every table is strict, and the keyed ones have no rowid".
func (f *mailSchema) caseEveryTableIsStrictAndThe(t *testing.T) {
	s := f.s

	all := []string{
		"mail_key", "account_addresses", "address_changes", "reset_tokens", "subscribers", "blog_reply_to",
		"mail_windows", "admin_messages", "mailings", "mailing_recipients", "mail_outbox",
	}
	for _, name := range all {
		if kind := tables(t, s)[name]; kind != "strict table" {
			t.Errorf("%s is a %q, want a strict table", name, kind)
		}
	}
	for _, name := range []string{"account_addresses", "reset_tokens", "blog_reply_to", "mail_windows"} {
		if n := countRows(t, s, `SELECT wr FROM pragma_table_list WHERE name = ?`, name); n != 1 {
			t.Errorf("%s is not WITHOUT ROWID", name)
		}
	}
	if n := countRows(t, s, `
		SELECT count(*) FROM sqlite_schema AS s, pragma_table_info(s.name) AS c
		WHERE s.type = 'table' AND s.name IN ('mail_key', 'account_addresses', 'address_changes', 'reset_tokens',
			'subscribers', 'blog_reply_to', 'mail_windows', 'admin_messages', 'mailings', 'mailing_recipients',
			'mail_outbox') AND c.name LIKE '%ip%'`); n != 0 {
		t.Errorf("%d columns of the mail tables are named for an IP address", n)
	}
}

// caseTheMailKeyIsOneRow runs the case "the mail key is one row".
func (f *mailSchema) caseTheMailKeyIsOneRow(t *testing.T) {
	s := f.s

	exec(t, s, `INSERT INTO mail_key (id, sealed) VALUES (1, x'01')`)
	refusedBy(t, s, `INSERT INTO mail_key (id, sealed) VALUES (2, x'01')`, `INSERT INTO mail_key (id, sealed) VALUES (1, x'02')`,
		`UPDATE mail_key SET sealed = NULL`)
}

// makeKeyBuilders makes the functions that build a lookup and a hash.
func (f *mailSchema) makeKeyBuilders(t *testing.T) {
	f.lookup = func(b byte) []byte { return bytes.Repeat([]byte{b}, 32) }
	f.hash = func(b byte) []byte { return bytes.Repeat([]byte{b}, 32) }
}

// caseAnAccountHasOneAddressAnd runs the case "an account has one address, and an address one account".
func (f *mailSchema) caseAnAccountHasOneAddressAnd(t *testing.T) {
	s, lookup := f.s, f.lookup

	mustInsert(t, s, "account_addresses", row{"user_id": 1, "address": []byte("sealed a"), "lookup": lookup(1), "confirmed_at": 1})
	mustInsert(t, s, "account_addresses", row{"user_id": 2, "address": []byte("sealed b"), "lookup": lookup(2), "confirmed_at": 1})
	for name, r := range map[string]row{
		"a second address":         {"user_id": 1, "address": []byte("x"), "lookup": lookup(9), "confirmed_at": 1},
		"another account's lookup": {"user_id": 3, "address": []byte("x"), "lookup": lookup(1), "confirmed_at": 1},
		"a short lookup":           {"user_id": 3, "address": []byte("x"), "lookup": []byte{1}, "confirmed_at": 1},
		"no address":               {"user_id": 3, "lookup": lookup(9), "confirmed_at": 1},
		"no confirmation time":     {"user_id": 3, "address": []byte("x"), "lookup": lookup(9)},
		"a missing account":        {"user_id": 99, "address": []byte("x"), "lookup": lookup(9), "confirmed_at": 1},
	} {
		if err := insertRow(t, s, "account_addresses", r); err == nil {
			t.Errorf("%s was stored", name)
		}
	}
}

// makeChangeRows makes the function that builds an address change's row.
func (f *mailSchema) makeChangeRows(t *testing.T) {
	lookup := f.lookup

	f.change = func(id int64, user int64, kind string, over row) row {
		r := row{
			"id": id, "public_id": "c" + strconv.FormatInt(id, 10), "user_id": user, "kind": kind,
			"created_at": 1, "confirm_by": 2, "report_by": 3,
		}
		switch kind {
		case "add":
			r = r.with(row{"new_address": []byte("new"), "new_lookup": lookup(7)})
		case "change":
			r = r.with(row{"new_address": []byte("new"), "new_lookup": lookup(7), "old_address": []byte("old")})
		case "remove":
			r = r.with(row{"old_address": []byte("old"), "confirmed_at": 1})
		}
		return r.with(over)
	}
}

// caseAnAddressChangeIsAnAdd runs the case "an address change is an add, a change or a removal, one pending at a time".
func (f *mailSchema) caseAnAddressChangeIsAnAdd(t *testing.T) {
	s, lookup, hash, change := f.s, f.lookup, f.hash, f.change

	mustInsert(t, s, "address_changes", change(1, 1, "change", row{"confirm_token": hash(1), "report_token": hash(2)}))
	mustInsert(t, s, "address_changes", change(2, 1, "remove", nil))
	mustInsert(t, s, "address_changes", change(3, 2, "add", nil))
	for name, r := range map[string]row{
		"a second pending change":         change(9, 1, "add", nil),
		"another kind":                    change(9, 3, "move", nil),
		"an add with an old address":      change(9, 3, "add", row{"old_address": []byte("old")}),
		"a change with no old address":    change(9, 3, "change", row{"old_address": nil}),
		"a removal with a new address":    change(9, 3, "remove", row{"new_address": []byte("n"), "new_lookup": lookup(9)}),
		"a new address with no lookup":    change(9, 3, "add", row{"new_lookup": nil}),
		"a confirm token used twice":      change(9, 3, "add", row{"confirm_token": hash(1)}),
		"a report token used twice":       change(9, 3, "add", row{"report_token": hash(2)}),
		"a short token":                   change(9, 3, "add", row{"confirm_token": []byte{1}}),
		"a confirmed change with a token": change(9, 3, "add", row{"confirmed_at": 5, "confirm_token": hash(9)}),
		"a public ID used twice":          change(9, 3, "add", row{"public_id": "c1"}),
		"no time to confirm by":           change(9, 3, "add", row{"confirm_by": nil}),
		"no time to report by":            change(9, 3, "add", row{"report_by": nil}),
		"a change of a missing account":   change(9, 99, "add", nil),
	} {
		if err := insertRow(t, s, "address_changes", r); err == nil {
			t.Errorf("%s was stored", name)
		}
	}
	exec(t, s, `UPDATE address_changes SET confirmed_at = 4, confirm_token = NULL WHERE id = 1`)
	mustInsert(t, s, "address_changes", change(4, 1, "change", nil))
}

// caseAnAccountHasOneResetToken runs the case "an account has one reset token".
func (f *mailSchema) caseAnAccountHasOneResetToken(t *testing.T) {
	s, hash := f.s, f.hash

	mustInsert(t, s, "reset_tokens", row{"user_id": 1, "token": hash(3), "made_at": 1, "expires_at": 2})
	mustInsert(t, s, "reset_tokens", row{"user_id": 2, "token": hash(4), "made_at": 1, "expires_at": 2})
	refusedBy(t, s,
		`INSERT INTO reset_tokens (user_id, token, made_at, expires_at) VALUES (1, zeroblob(32), 1, 2)`,
		`INSERT INTO reset_tokens (user_id, token, made_at, expires_at) VALUES (3, x'`+strings.Repeat("03", 32)+`', 1, 2)`,
		`INSERT INTO reset_tokens (user_id, token, made_at, expires_at) VALUES (3, x'00', 1, 2)`,
		`INSERT INTO reset_tokens (user_id, token, made_at) VALUES (3, zeroblob(32), 1)`,
		`INSERT INTO reset_tokens (user_id, token, made_at, expires_at) VALUES (99, zeroblob(32), 1, 2)`)
}

// makeSubscriberRows makes the functions that build the rows of a subscriber.
func (f *mailSchema) makeSubscriberRows(t *testing.T) {
	lookup := f.lookup

	f.pending = func(id, blog int64, b byte) row {
		return row{
			"id": id, "public_id": "s" + strconv.FormatInt(id, 10), "blog_id": blog, "address": []byte("sealed"),
			"lookup": lookup(b), "created_at": 1, "expires_at": 9,
		}
	}
	f.confirmed = func(id, blog int64, b byte) row {
		return f.pending(id, blog, b).with(row{"expires_at": nil, "confirmed_at": 2, "nonce": bytes.Repeat([]byte{b}, 16)})
	}
	f.member = func(id, blog, user int64) row {
		return row{
			"id": id, "public_id": "s" + strconv.FormatInt(id, 10), "blog_id": blog, "user_id": user,
			"created_at": 1, "confirmed_at": 1, "nonce": bytes.Repeat([]byte{7}, 16),
		}
	}
}

// caseASubscriberIsAnAddressOr runs the case "a subscriber is an address or a member, once a blog".
func (f *mailSchema) caseASubscriberIsAnAddressOr(t *testing.T) {
	s, hash, pending, confirmed, member := f.s, f.hash, f.pending, f.confirmed, f.member

	mustInsert(t, s, "subscribers", pending(1, 1, 1).with(row{"confirm_token": hash(5)}))
	mustInsert(t, s, "subscribers", confirmed(2, 1, 2))
	mustInsert(t, s, "subscribers", confirmed(3, 2, 1))
	mustInsert(t, s, "subscribers", member(4, 2, 3))
	mustInsert(t, s, "subscribers", member(5, 1, 3))
	mustInsert(t, s, "subscribers", confirmed(6, 2, 2))
	for name, r := range map[string]row{
		"an address twice on one blog":     pending(9, 1, 2),
		"a member twice on one blog":       member(9, 2, 3),
		"an address with no lookup":        pending(9, 1, 9).with(row{"lookup": nil}),
		"a lookup with no address":         pending(9, 1, 9).with(row{"address": nil}),
		"both an address and a member":     pending(9, 1, 9).with(row{"user_id": 2}),
		"neither an address nor a member":  member(9, 1, 2).with(row{"user_id": nil}),
		"a short lookup":                   pending(9, 1, 9).with(row{"lookup": []byte{9}}),
		"a short nonce":                    confirmed(9, 1, 9).with(row{"nonce": []byte{9}}),
		"a confirm token used twice":       pending(9, 1, 9).with(row{"confirm_token": hash(5)}),
		"a confirmed row with a token":     confirmed(9, 1, 9).with(row{"confirm_token": hash(9)}),
		"a confirmed row with no nonce":    confirmed(9, 1, 9).with(row{"nonce": nil}),
		"a confirmed row that expires":     confirmed(9, 1, 9).with(row{"expires_at": 9}),
		"a pending row that never expires": pending(9, 1, 9).with(row{"expires_at": nil}),
		"a pending row with a nonce":       pending(9, 1, 9).with(row{"nonce": bytes.Repeat([]byte{9}, 16)}),
		"a negative count of refusals":     confirmed(9, 1, 9).with(row{"refusal_days": -1}),
		"a missing blog":                   pending(9, 99, 9),
		"a missing member":                 member(9, 1, 99),
		"a public ID used twice":           pending(9, 1, 9).with(row{"public_id": "s1"}),
	} {
		if err := insertRow(t, s, "subscribers", r); err == nil {
			t.Errorf("%s was stored", name)
		}
	}
	if n := countRows(t, s, `SELECT refusal_days FROM subscribers WHERE id = 2`); n != 0 {
		t.Errorf("refusal_days = %d, want 0", n)
	}
	for _, c := range []struct{ table, column string }{
		{"subscribers", "blog_id"},
		{"subscribers", "expires_at"},
		{"subscribers", "user_id"},
		{"address_changes", "user_id"},
		{"address_changes", "report_by"},
		{"reset_tokens", "expires_at"},
		{"blog_reply_to", "expires_at"},
		{"mail_windows", "last_at"},
		{"mail_outbox", "next_at"},
		{"mail_outbox", "user_id"},
		{"mail_outbox", "change_id"},
		{"mail_outbox", "subscriber_id"},
		{"mail_outbox", "blog_id"},
		{"mail_outbox", "post_id"},
		{"mail_outbox", "notice_id"},
		{"mailings", "blog_id"},
		{"mailings", "message_id"},
		{"mailing_recipients", "mailing_id"},
		{"mailing_recipients", "subscriber_id"},
		{"mailing_recipients", "user_id"},
	} {
		if !leadingIndex(t, s, c.table, c.column) {
			t.Errorf("no index of %s starts with %s", c.table, c.column)
		}
	}
}

// caseABlogHasOneReplyTo runs the case "a blog has one reply-to address, with a token only until confirmed".
func (f *mailSchema) caseABlogHasOneReplyTo(t *testing.T) {
	s, hash := f.s, f.hash

	mustInsert(t, s, "blog_reply_to", row{"blog_id": 1, "address": []byte("sealed"), "token": hash(6), "expires_at": 9})
	mustInsert(t, s, "blog_reply_to", row{"blog_id": 2, "address": []byte("sealed"), "confirmed_at": 3})
	refusedBy(t, s,
		`INSERT INTO blog_reply_to (blog_id, address) VALUES (1, x'01')`,
		`INSERT INTO blog_reply_to (blog_id, address) VALUES (99, x'01')`,
		`UPDATE blog_reply_to SET confirmed_at = 4 WHERE blog_id = 1`,
		`UPDATE blog_reply_to SET token = x'00' WHERE blog_id = 1`,
		`UPDATE blog_reply_to SET expires_at = NULL WHERE blog_id = 1`,
		`UPDATE blog_reply_to SET address = NULL WHERE blog_id = 1`)
}

// caseAWindowCountsOneValueFor runs the case "a window counts one value for one purpose".
func (f *mailSchema) caseAWindowCountsOneValueFor(t *testing.T) {
	s, lookup := f.s, f.lookup

	// The column takes every window mail counts, and only those.
	windows := 0
	for w := mail.Window(1); w.String() != ""; w++ {
		exec(t, s, `INSERT INTO mail_windows (lookup, purpose, count, window_start, last_at) VALUES (?, ?, 1, 1, 1)`,
			lookup(1), w.String())
		windows++
	}
	if windows != 6 {
		t.Errorf("%d windows, want 6", windows)
	}
	refusedBy(t, s,
		`INSERT INTO mail_windows (lookup, purpose, count, window_start, last_at) VALUES (zeroblob(32), 'other', 1, 1, 1)`,
		`INSERT INTO mail_windows (lookup, purpose, count, window_start, last_at) VALUES (x'`+strings.Repeat("01", 32)+`', 'reset', 1, 1, 1)`,
		`INSERT INTO mail_windows (lookup, purpose, count, window_start, last_at) VALUES (x'01', 'reset', 1, 1, 1)`,
		`INSERT INTO mail_windows (lookup, purpose, count, window_start, last_at) VALUES (zeroblob(32), 'reset', -1, 1, 1)`)
}

// makeMailingRows makes the function that builds a mailing's row.
func (f *mailSchema) makeMailingRows(t *testing.T) {
	f.mailing = func(id int64, kind string, over row) row {
		r := row{"id": id, "public_id": "m" + strconv.FormatInt(id, 10), "kind": kind, "due_at": 1, "cutoff_at": 2}
		return r.with(over)
	}
}

// caseAMailingIsAPostS runs the case "a mailing is a post's newsletter or an admin message, with its counts".
func (f *mailSchema) caseAMailingIsAPostS(t *testing.T) {
	s, mailing := f.s, f.mailing

	mustInsert(t, s, "admin_messages", row{"id": 1, "subject": "Maintenance", "body": []byte("text"), "created_at": 1})
	refusedBy(t, s,
		`INSERT INTO admin_messages (subject, body, created_at) VALUES ('', x'01', 1)`,
		`INSERT INTO admin_messages (subject, body, created_at) VALUES ('`+strings.Repeat("a", 201)+`', x'01', 1)`,
		`INSERT INTO admin_messages (subject, body, created_at) VALUES ('s', zeroblob(65537), 1)`)
	exec(t, s, `INSERT INTO admin_messages (id, subject, body, created_at) VALUES (2, '`+strings.Repeat("a", 200)+`', zeroblob(65536), 1)`)
	exec(t, s, `UPDATE admin_messages SET body = NULL WHERE id = 2`)

	mustInsert(t, s, "mailings", mailing(1, "newsletter", row{"post_id": 1, "blog_id": 1}))
	mustInsert(t, s, "mailings", mailing(2, "newsletter", row{"post_id": 3, "blog_id": 2}))
	mustInsert(t, s, "mailings", mailing(3, "admin", row{"message_id": 1}))
	mustInsert(t, s, "mailings", mailing(4, "newsletter", row{
		"post_id": 2, "blog_id": 1, "state": "dropped", "reason": "no-smtputf8", "finished_at": 3,
	}))
	var state, reason string
	var total, sent, refused, dropped int
	if err := s.DB().QueryRowContext(t.Context(), `SELECT state, reason, total, sent, refused, dropped FROM mailings
		WHERE id = 1`).Scan(&state, &reason, &total, &sent, &refused, &dropped); err != nil {
		t.Fatal(err)
	}
	if state != "waiting" || reason != "" || total+sent+refused+dropped != 0 {
		t.Errorf("a new mailing = %q, %q, %d, %d, %d, %d; want waiting, no reason, no counts", state, reason, total, sent,
			refused, dropped)
	}
	for name, r := range map[string]row{
		"a second newsletter of a post":    mailing(9, "newsletter", row{"post_id": 1, "blog_id": 1}),
		"another kind":                     mailing(9, "digest", row{"post_id": 2, "blog_id": 1}),
		"a newsletter with no post":        mailing(9, "newsletter", row{"blog_id": 1}),
		"a newsletter with no blog":        mailing(9, "newsletter", row{"post_id": 2}),
		"a newsletter with a message":      mailing(9, "newsletter", row{"post_id": 2, "blog_id": 1, "message_id": 1}),
		"an admin message with no message": mailing(9, "admin", nil),
		"an admin message with a post":     mailing(9, "admin", row{"message_id": 1, "post_id": 2}),
		"another state":                    mailing(9, "admin", row{"message_id": 1, "state": "paused"}),
		"another reason":                   mailing(9, "admin", row{"message_id": 1, "reason": "late"}),
		"a finished mailing with no time":  mailing(9, "admin", row{"message_id": 1, "state": "sent"}),
		"a waiting mailing with an end":    mailing(9, "admin", row{"message_id": 1, "finished_at": 3}),
		"a negative count":                 mailing(9, "admin", row{"message_id": 1, "sent": -1}),
		"a missing post":                   mailing(9, "newsletter", row{"post_id": 99, "blog_id": 1}),
		"no due time":                      mailing(9, "admin", row{"message_id": 1, "due_at": nil}),
		"no cut-off":                       mailing(9, "admin", row{"message_id": 1, "cutoff_at": nil}),
	} {
		if err := insertRow(t, s, "mailings", r); err == nil {
			t.Errorf("%s was stored", name)
		}
	}
	exec(t, s, `UPDATE mailings SET state = 'sending', subject = 'Hello', html = x'01', text = x'02', total = 3 WHERE id = 1`)
}

// caseARecipientIsASubscriberOr runs the case "a recipient is a subscriber or an account, once a mailing".
func (f *mailSchema) caseARecipientIsASubscriberOr(t *testing.T) {
	s := f.s

	recipient := func(mailing, chunk int64, over row) row {
		return row{"mailing_id": mailing, "chunk": chunk}.with(over)
	}
	mustInsert(t, s, "mailing_recipients", recipient(1, 0, row{"subscriber_id": 2}))
	mustInsert(t, s, "mailing_recipients", recipient(1, 0, row{"subscriber_id": 5}))
	mustInsert(t, s, "mailing_recipients", recipient(2, 0, row{"subscriber_id": 3}))
	mustInsert(t, s, "mailing_recipients", recipient(2, 1, row{"subscriber_id": 6}))
	mustInsert(t, s, "mailing_recipients", recipient(3, 0, row{"user_id": 1}))
	mustInsert(t, s, "mailing_recipients", recipient(3, 0, row{"user_id": 2}))
	for name, r := range map[string]row{
		"a subscriber twice":   recipient(1, 1, row{"subscriber_id": 2}),
		"an account twice":     recipient(3, 1, row{"user_id": 1}),
		"both":                 recipient(1, 0, row{"subscriber_id": 1, "user_id": 3}),
		"neither":              recipient(1, 0, nil),
		"a negative chunk":     recipient(1, -1, row{"subscriber_id": 1}),
		"a missing mailing":    recipient(99, 0, row{"subscriber_id": 1}),
		"a missing subscriber": recipient(1, 0, row{"subscriber_id": 99}),
	} {
		if err := insertRow(t, s, "mailing_recipients", r); err == nil {
			t.Errorf("%s was stored", name)
		}
	}
}

// caseAnOutboxRowIsAccountOr runs the case "an outbox row is account or blog mail, with what it is about".
func (f *mailSchema) caseAnOutboxRowIsAccountOr(t *testing.T) {
	s := f.s

	out := func(id int64, kind string, over row) row {
		return row{"id": id, "kind": kind, "created_at": 1, "cutoff_at": 9, "next_at": 1}.with(over)
	}
	kinds := []string{
		"method-changed", "recovery-used", "second-step-failed", "new-browser", "admin-reset", "reset",
		"address-confirm", "address-changing", "address-removed", "address-taken", "address-reported",
		"subscribe-confirm", "reply-to-confirm", "test",
	}
	for i, kind := range kinds {
		mustInsert(t, s, "mail_outbox", out(int64(100+i), kind, row{"user_id": 3}))
	}
	exec(t, s, `DELETE FROM mail_outbox WHERE id >= 100`)
	mustInsert(t, s, "mail_outbox", out(1, "address-confirm", row{"user_id": 1, "change_id": 4}))
	mustInsert(t, s, "mail_outbox", out(2, "subscribe-confirm", row{"subscriber_id": 1, "blog_id": 1}))
	mustInsert(t, s, "mail_outbox", out(3, "test", row{"user_id": 1, "post_id": 2, "blog_id": 1}))
	mustInsert(t, s, "mail_outbox", out(4, "method-changed", row{"user_id": 1, "notice_id": 1}))
	mustInsert(t, s, "mail_outbox", out(5, "reply-to-confirm", row{"blog_id": 2}))
	mustInsert(t, s, "mail_outbox", out(6, "admin-reset", row{"user_id": 2, "detail": "password", "tries": 2, "next_at": 50}))
	refusedBy(t, s, `INSERT INTO mail_outbox (kind, user_id, detail, created_at, cutoff_at, next_at) VALUES ('reset', 1, NULL, 1, 9, 1)`)
	if n := countRows(t, s, `SELECT tries FROM mail_outbox WHERE id = 1`); n != 0 {
		t.Errorf("tries = %d, want 0", n)
	}
	for name, r := range map[string]row{
		"a newsletter":         out(9, "newsletter", row{"user_id": 1}),
		"an admin message":     out(9, "admin-message", row{"user_id": 1}),
		"another kind":         out(9, "hello", row{"user_id": 1}),
		"a negative count":     out(9, "reset", row{"user_id": 1, "tries": -1}),
		"no cut-off":           out(9, "reset", row{"user_id": 1, "cutoff_at": nil}),
		"no time to send":      out(9, "reset", row{"user_id": 1, "next_at": nil}),
		"a missing account":    out(9, "reset", row{"user_id": 99}),
		"a missing change":     out(9, "address-confirm", row{"user_id": 1, "change_id": 99}),
		"a missing subscriber": out(9, "subscribe-confirm", row{"subscriber_id": 99}),
		"a missing notice":     out(9, "method-changed", row{"user_id": 1, "notice_id": 99}),
	} {
		if err := insertRow(t, s, "mail_outbox", r); err == nil {
			t.Errorf("%s was stored", name)
		}
	}
}

// caseDeletingASubscriberRemovesItsRecipient runs the case "deleting a subscriber removes its recipient rows and its outbox rows".
func (f *mailSchema) caseDeletingASubscriberRemovesItsRecipient(t *testing.T) {
	s := f.s

	exec(t, s, `DELETE FROM subscribers WHERE id = 6`)
	for table, want := range map[string]int{
		"mailing_recipients WHERE subscriber_id = 6": 0, "mailing_recipients WHERE mailing_id = 2": 1,
	} {
		if n := countRows(t, s, `SELECT count(*) FROM `+table); n != want {
			t.Errorf("%s: %d rows, want %d", table, n, want)
		}
	}
	exec(t, s, `DELETE FROM subscribers WHERE id = 1`)
	if n := countRows(t, s, `SELECT count(*) FROM mail_outbox WHERE id = 2`); n != 0 {
		t.Errorf("%d outbox rows of a deleted subscriber are left", n)
	}
}

// caseDeletingAPostRemovesItsMailing runs the case "deleting a post removes its mailing, its recipients and its outbox rows".
func (f *mailSchema) caseDeletingAPostRemovesItsMailing(t *testing.T) {
	s := f.s

	exec(t, s, `DELETE FROM posts WHERE id = 3`)
	for table, want := range map[string]int{
		"mailings WHERE post_id = 3 OR id = 2": 0, "mailing_recipients WHERE mailing_id = 2": 0, "mailings": 3,
	} {
		if n := countRows(t, s, `SELECT count(*) FROM `+table); n != want {
			t.Errorf("%s: %d rows, want %d", table, n, want)
		}
	}
	exec(t, s, `DELETE FROM posts WHERE id = 2`)
	if n := countRows(t, s, `SELECT count(*) FROM mail_outbox WHERE id = 3`); n != 0 {
		t.Errorf("%d outbox rows of a deleted post are left", n)
	}
}

// caseDeletingANoticeRemovesItsOutbox runs the case "deleting a notice removes its outbox row".
func (f *mailSchema) caseDeletingANoticeRemovesItsOutbox(t *testing.T) {
	s := f.s

	exec(t, s, `DELETE FROM notices WHERE id = 1`)
	if n := countRows(t, s, `SELECT count(*) FROM mail_outbox WHERE id = 4`); n != 0 {
		t.Errorf("%d outbox rows of a deleted notice are left", n)
	}
}

// caseDeletingAnAdminMessageRemovesIts runs the case "deleting an admin message removes its mailing".
func (f *mailSchema) caseDeletingAnAdminMessageRemovesIts(t *testing.T) {
	s, mailing := f.s, f.mailing

	exec(t, s, `INSERT INTO admin_messages (id, subject, body, created_at) VALUES (3, 'Gone', x'01', 1)`)
	mustInsert(t, s, "mailings", mailing(5, "admin", row{"message_id": 3}))
	exec(t, s, `DELETE FROM admin_messages WHERE id = 3`)
	if n := countRows(t, s, `SELECT count(*) FROM mailings WHERE id = 5`); n != 0 {
		t.Errorf("%d mailings of a deleted message are left", n)
	}
}

// caseDeletingAUserRemovesAllMail runs the case "deleting a user removes all mail holds of it".
func (f *mailSchema) caseDeletingAUserRemovesAllMail(t *testing.T) {
	s := f.s

	exec(t, s, `DELETE FROM users WHERE id = 1`)
	for table, want := range map[string]int{
		"account_addresses WHERE user_id = 1": 0, "address_changes WHERE user_id = 1": 0,
		"reset_tokens WHERE user_id = 1": 0, "mail_outbox WHERE user_id = 1": 0,
		"mail_outbox WHERE id = 1": 0, "subscribers WHERE blog_id = 1": 0, "mailings WHERE blog_id = 1": 0,
		"mailing_recipients WHERE mailing_id = 1": 0, "mailing_recipients WHERE user_id = 1": 0,
		"blog_reply_to WHERE blog_id = 1": 0,
		"account_addresses":               1, "address_changes": 1, "reset_tokens": 1, "mail_outbox": 2,
		"subscribers": 2, "mailings": 1, "mailing_recipients": 1, "blog_reply_to": 1,
	} {
		if n := countRows(t, s, `SELECT count(*) FROM `+table); n != want {
			t.Errorf("%s: %d rows, want %d", table, n, want)
		}
	}
}

// caseDeletingAMemberRemovesTheirSubscriptions runs the case "deleting a member removes their subscriptions to other blogs".
func (f *mailSchema) caseDeletingAMemberRemovesTheirSubscriptions(t *testing.T) {
	s := f.s

	exec(t, s, `DELETE FROM users WHERE id = 3`)
	if n := countRows(t, s, `SELECT count(*) FROM subscribers WHERE user_id = 3`); n != 0 {
		t.Errorf("%d subscriptions of a deleted member are left", n)
	}
	if n := countRows(t, s, `SELECT count(*) FROM subscribers`); n != 1 {
		t.Errorf("%d subscribers left, want the one by address", n)
	}
}

// caseDeletingABlogRemovesItsReply runs the case "deleting a blog removes its reply-to address and its outbox rows".
func (f *mailSchema) caseDeletingABlogRemovesItsReply(t *testing.T) {
	s := f.s

	exec(t, s, `DELETE FROM blogs WHERE id = 2`)
	for _, table := range []string{"blog_reply_to", "mail_outbox WHERE id = 5", "subscribers"} {
		if n := countRows(t, s, `SELECT count(*) FROM `+table); n != 0 {
			t.Errorf("%s: %d rows of the deleted blog are left", table, n)
		}
	}
}

// TestGopherSchema: each blog starts with its Gopher switch on, which
// holds 0 or 1 alone, and Gopher's list of blogs walks an index of the
// public blogs with the switch on, by title ignoring case, then ID.
func TestGopherSchema(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, dbPath(t))
	if err := insertUser(t, s, 1, "alice", "user"); err != nil {
		t.Fatal(err)
	}
	mustInsert(t, s, "blogs", blogRow(1, 1, "notes"))
	if n := countRows(t, s, `SELECT gopher_on FROM blogs WHERE id = 1`); n != 1 {
		t.Errorf("a new blog's gopher_on = %d, want 1", n)
	}
	refusedBy(t, s, `UPDATE blogs SET gopher_on = 2 WHERE id = 1`, `UPDATE blogs SET gopher_on = NULL WHERE id = 1`)
	exec(t, s, `UPDATE blogs SET gopher_on = 0 WHERE id = 1`)

	var cols string
	if err := s.DB().QueryRowContext(t.Context(), `SELECT group_concat(name || ' ' || coll, ', ') FROM
		(SELECT name, coll FROM pragma_index_xinfo('blogs_for_gopher') WHERE key = 1 ORDER BY seqno)`).Scan(&cols); err != nil {
		t.Fatal(err)
	}
	if cols != "title NOCASE, id BINARY" {
		t.Errorf("blogs_for_gopher holds %q, want title NOCASE, id BINARY", cols)
	}
	var where string
	if err := s.DB().QueryRowContext(t.Context(), `SELECT substr(sql, instr(sql, 'WHERE')) FROM sqlite_schema
		WHERE type = 'index' AND name = 'blogs_for_gopher'`).Scan(&where); err != nil {
		t.Fatal(err)
	}
	if where != "WHERE visibility = 'public' AND gopher_on = 1" {
		t.Errorf("blogs_for_gopher holds the blogs %q, want the public ones with the switch on", where)
	}
}
