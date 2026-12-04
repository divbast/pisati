// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package store_test

import (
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
	path := dbPath(t)
	s := openStore(t, path)
	if from, to, err := migrate(t, s, path); err != nil || from != 0 || to != newestVersion {
		t.Fatalf("Migrate = %d, %d, %v; want 0, %d, nil", from, to, err, newestVersion)
	}
	ctx := t.Context()

	t.Run("the site's settings start as the defaults, in one row", func(t *testing.T) {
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
			"site_description", "reader", "chorus", "members_only", "changed_at",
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
	})

	t.Run("a notice names a browser and system exactly when its kind does", func(t *testing.T) {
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
	})

	t.Run("one owner at most", func(t *testing.T) {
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
	})

	t.Run("deleting an account deletes every row of it, but its tombstone", func(t *testing.T) {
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
	})

	t.Run("an account has one link at most, of the three purposes", func(t *testing.T) {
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
	})

	t.Run("invites count their uses within their bounds", func(t *testing.T) {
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
	})

	t.Run("a deleted account's ID is never given again", func(t *testing.T) {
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
	})

	t.Run("each child's foreign key leads an index", func(t *testing.T) {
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
	})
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
		fsys["00005_next.sql"] = migration("CREATE TABLE next (id INTEGER PRIMARY KEY) STRICT;\n")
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
