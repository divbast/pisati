// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package store_test

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// newestVersion is the version of Pisati's newest migration.
const newestVersion store.SchemaVersion = 12

// newestJobsVersion is the version of the newest of River's migrations,
// which make the job tables: River v0.51.2's.
const newestJobsVersion = 8

// migration is a goose migration that runs up.
func migration(up string) *fstest.MapFile {
	return &fstest.MapFile{Data: []byte("-- +goose Up\n" + up)}
}

// newerMigrations is what a newer Pisati would be built with: every one
// of this Pisati's migrations, and one more.
func newerMigrations(t *testing.T) fstest.MapFS {
	t.Helper()
	ours := os.DirFS("migrations")
	names, err := fs.Glob(ours, "*.sql")
	if err != nil || len(names) == 0 {
		t.Fatalf("Pisati's migrations: %v, %v", names, err)
	}
	fsys := fstest.MapFS{}
	for _, name := range names {
		data, err := fs.ReadFile(ours, name)
		if err != nil {
			t.Fatal(err)
		}
		fsys[name] = &fstest.MapFile{Data: data}
	}
	fsys["99999_newer.sql"] = migration("CREATE TABLE newer (id INTEGER PRIMARY KEY) STRICT;\n")
	return fsys
}

// tables returns the name of each table and index s holds, with whether
// each table is STRICT, leaving out SQLite's own, goose's, and River's job
// tables with their indexes, which River's migrations make.
func tables(t *testing.T, s *store.Store) map[string]string {
	t.Helper()
	rows, err := s.DB().QueryContext(t.Context(), `
		SELECT s.type, s.name, coalesce(l.strict, 0)
		FROM sqlite_schema AS s
		LEFT JOIN pragma_table_list AS l ON l.schema = 'main' AND l.name = s.name
		WHERE s.name NOT LIKE 'sqlite_%' AND s.name <> 'goose_db_version'
			AND s.tbl_name NOT LIKE 'river\_%' ESCAPE '\'`)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for rows.Next() {
		var kind, name string
		var strict bool
		if err := rows.Scan(&kind, &name, &strict); err != nil {
			t.Fatal(err)
		}
		if kind == "table" && strict {
			kind = "strict table"
		}
		got[name] = kind
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		t.Fatal(err)
	}
	return got
}

// schemaSize counts every table and index in s, goose's own included.
func schemaSize(t *testing.T, s *store.Store) int {
	t.Helper()
	var n int
	if err := s.DB().QueryRowContext(t.Context(), "SELECT count(*) FROM sqlite_schema").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// jobsVersion returns the version River's migrations have brought the job
// tables of s to: the newest of the main line in river_migration.
func jobsVersion(t *testing.T, s *store.Store) int {
	t.Helper()
	return countRows(t, s, `SELECT coalesce(max(version), 0) FROM river_migration WHERE line = 'main'`)
}

// setJobsVersion records in river_migration that River's migrations have
// brought the job tables of s to version, as a newer Pisati's would.
func setJobsVersion(t *testing.T, s *store.Store, version int) {
	t.Helper()
	exec(t, s, `INSERT INTO river_migration (line, version) VALUES ('main', ?)`, version)
}

// schemaOf returns every entry of the schema of s, each as its type, name
// and SQL, and every row of river_migration, so that two calls show
// whether anything in either changed.
func schemaOf(t *testing.T, s *store.Store) []string {
	t.Helper()
	var all []string
	for _, query := range []string{
		`SELECT type || ' ' || name || ' ' || coalesce(sql, '') FROM sqlite_schema ORDER BY type, name`,
		`SELECT line || ' ' || version || ' ' || created_at FROM river_migration ORDER BY line, version`,
	} {
		rows, err := s.DB().QueryContext(t.Context(), query)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var entry string
			if err := rows.Scan(&entry); err != nil {
				t.Fatal(errors.Join(err, rows.Close()))
			}
			all = append(all, entry)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			t.Fatal(err)
		}
	}
	return all
}

func TestMigrateFreshThenNoop(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	path := dbPath(t)
	s := openStore(t, path)
	lock := lockOn(t, filepath.Dir(path))
	ctx := t.Context()

	from, to, err := s.Migrate(ctx, lock)
	if err != nil || from != 0 || to != newestVersion {
		t.Fatalf("first Migrate = %d, %d, %v; want 0, %d, nil", from, to, err, newestVersion)
	}
	want := map[string]string{
		"sessions":                     "strict table",
		"sessions_by_expiry":           "index",
		"sessions_by_user":             "index",
		"keyset":                       "strict table",
		"users":                        "strict table",
		"users_one_owner":              "index",
		"users_by_invite":              "index",
		"users_applications":           "index",
		"users_by_role":                "index",
		"users_unenrolled":             "index",
		"username_tombstones":          "strict table",
		"site_settings":                "strict table",
		"recovery_codes":               "strict table",
		"passkeys":                     "strict table",
		"passkeys_by_user":             "index",
		"oidc_identities":              "strict table",
		"invites":                      "strict table",
		"invites_by_end":               "index",
		"invites_by_maker":             "index",
		"one_time_links":               "strict table",
		"one_time_links_by_user":       "index",
		"one_time_links_by_expiry":     "index",
		"flows":                        "strict table",
		"flows_by_prev":                "index",
		"flows_by_session":             "index",
		"flows_by_user":                "index",
		"flows_by_expiry":              "index",
		"name_failures":                "strict table",
		"name_failures_by_time":        "index",
		"name_failure_count":           "strict table",
		"name_failures_counted":        "trigger",
		"name_failures_uncounted":      "trigger",
		"throttle_key":                 "strict table",
		"password_pepper":              "strict table",
		"security_log_key":             "strict table",
		"device_cookies":               "strict table",
		"device_cookies_by_user":       "index",
		"device_cookies_by_expiry":     "index",
		"security_events":              "strict table",
		"security_events_by_user":      "index",
		"security_events_by_time":      "index",
		"notices":                      "strict table",
		"notices_by_user":              "index",
		"notices_by_withdrawer":        "index",
		"notices_by_expiry":            "index",
		"notice_dismissals":            "strict table",
		"notice_dismissals_by_session": "index",
		"ended_sessions":               "strict table",
		"ended_sessions_by_end":        "index",
		"sessions_ended":               "trigger",
		"sessions_given_new_ids":       "trigger",
		"blogs":                        "strict table",
		"blogs_by_user":                "index",
		"blogs_by_renderer":            "index",
		"blogs_by_fingerprint":         "index",
		"blog_tombstones":              "strict table",
		"blog_tombstones_by_user":      "index",
		"blog_css":                     "strict table",
		"blog_css_by_hash":             "index",
		"posts":                        "strict table",
		"posts_by_blog":                "index",
		"posts_by_blog_id":             "index",
		"posts_by_schedule":            "index",
		"revisions":                    "strict table",
		"revisions_one_public":         "index",
		"revisions_one_scheduled":      "index",
		"revisions_by_renderer":        "index",
		"revisions_by_fingerprint":     "index",
		"revisions_by_post":            "index",
		"working_renders":              "strict table",
		"post_slugs":                   "strict table",
		"post_slugs_one_current":       "index",
		"post_slugs_by_post":           "index",
		"post_tags":                    "strict table",
		"post_tags_by_blog":            "index",
		"share_links":                  "strict table",
		"share_links_by_expiry":        "index",
		"embed_hosts":                  "strict table",
		"blogs_by_visibility":          "index",
		"blogs_for_gopher":             "index",
		"blog_unlocks":                 "strict table",
		"blog_unlocks_by_blog":         "index",
		"blog_unlocks_by_expiry":       "index",
		"search_docs":                  "strict table",
		"search_docs_by_blog":          "index",
		"search_docs_ai":               "trigger",
		"search_docs_ad":               "trigger",
		"search_docs_au":               "trigger",
		"search_words":                 "table",
		"search_words_data":            "table",
		"search_words_idx":             "table",
		"search_words_docsize":         "table",
		"search_words_config":          "table",
		"search_trigram":               "table",
		"search_trigram_data":          "table",
		"search_trigram_idx":           "table",
		"search_trigram_docsize":       "table",
		"search_trigram_config":        "table",
		"search_state":                 "strict table",
		"post_tags_by_key":             "index",
		"posts_by_first_public":        "index",
		"posts_by_blog_first_public":   "index",
		"posts_by_blog_order":          "index",
		"federation_domains":           "strict table",
		"federation_domains_by_list":   "index",
		"local_actors":                 "strict table",
		"local_actors_departed_keyed":  "index",
		"remote_actors":                "strict table",
		"remote_actors_by_host":        "index",
		"remote_actors_by_host_key":    "index",
		"remote_actors_by_used":        "index",
		"remote_hosts":                 "strict table",
		"remote_hosts_by_failing":      "index",
		"remote_hosts_by_failing_days": "index",
		"followers":                    "strict table",
		"followers_by_blog":            "index",
		"followers_by_actor":           "index",
		"blog_blocks":                  "strict table",
		"reactions":                    "strict table",
		"reactions_by_activity":        "index",
		"reactions_by_actor":           "index",
		"post_mentions":                "strict table",
		"post_mentions_by_actor":       "index",
		"post_mentions_by_blog":        "index",
		"outbox":                       "strict table",
		"outbox_by_actor":              "index",
		"outbox_by_post":               "index",
		"outbox_by_created":            "index",
		"outbox_inboxes":               "strict table",
		"outbox_inboxes_by_outbox":     "index",
		"outbox_inboxes_by_host":       "index",
		// Stage 5's: mail.
		"mail_key":                          "strict table",
		"account_addresses":                 "strict table",
		"address_changes":                   "strict table",
		"address_changes_one_pending":       "index",
		"address_changes_by_user":           "index",
		"address_changes_by_report":         "index",
		"reset_tokens":                      "strict table",
		"reset_tokens_by_expiry":            "index",
		"subscribers":                       "strict table",
		"subscribers_by_blog":               "index",
		"subscribers_by_expiry":             "index",
		"subscribers_one_member":            "index",
		"subscribers_by_user":               "index",
		"blog_reply_to":                     "strict table",
		"blog_reply_to_by_expiry":           "index",
		"mail_windows":                      "strict table",
		"mail_windows_by_last":              "index",
		"admin_messages":                    "strict table",
		"mailings":                          "strict table",
		"mailings_by_blog":                  "index",
		"mailings_by_message":               "index",
		"mailings_open":                     "index",
		"mailing_recipients":                "strict table",
		"mailing_recipients_one_subscriber": "index",
		"mailing_recipients_one_account":    "index",
		"mailing_recipients_by_chunk":       "index",
		"mailing_recipients_by_subscriber":  "index",
		"mailing_recipients_by_user":        "index",
		"mail_outbox":                       "strict table",
		"mail_outbox_by_next":               "index",
		"mail_outbox_by_cutoff":             "index",
		"mail_outbox_by_user":               "index",
		"mail_outbox_by_change":             "index",
		"mail_outbox_by_subscriber":         "index",
		"mail_outbox_by_blog":               "index",
		"mail_outbox_by_post":               "index",
		"mail_outbox_by_notice":             "index",
		// Stage 7a's: the admin panel.
		"fed_reports":                  "strict table",
		"fed_reports_by_state":         "index",
		"fed_reports_by_host":          "index",
		"fed_reports_by_closed":        "index",
		"fed_reports_by_blog":          "index",
		"fed_reports_by_closer":        "index",
		"fed_report_posts":             "strict table",
		"fed_report_posts_by_post":     "index",
		"admin_history":                "strict table",
		"admin_history_by_time":        "index",
		"admin_history_by_actor":       "index",
		"admin_history_by_target_user": "index",
		"admin_history_by_target_blog": "index",
		"admin_history_user_gone":      "trigger",
		"admin_history_blog_gone":      "trigger",
		"site_pages":                   "strict table",
		"site_pages_by_editor":         "index",
		// Stage 7b's: the API's tokens.
		"app_codes":               "strict table",
		"app_codes_by_user":       "index",
		"app_codes_by_blog":       "index",
		"app_codes_by_time":       "index",
		"app_codes_by_token":      "index",
		"api_tokens":              "strict table",
		"api_tokens_by_user":      "index",
		"api_tokens_by_expiry":    "index",
		"api_tokens_by_end":       "index",
		"api_token_blogs":         "strict table",
		"api_token_blogs_by_blog": "index",
	}
	if got := tables(t, s); !maps.Equal(got, want) {
		t.Errorf("schema = %v, want %v", got, want)
	}
	// River's own tables, which its migrations make and Pisati only
	// counts.
	if v := jobsVersion(t, s); v != newestJobsVersion {
		t.Errorf("the job tables are at version %d, want %d", v, newestJobsVersion)
	}
	if n := countRows(t, s, `SELECT count(*) FROM sqlite_schema WHERE type = 'table' AND name = 'river_job'`); n != 1 {
		t.Errorf("%d tables named river_job, want 1", n)
	}
	before := schemaOf(t, s)

	from, to, err = s.Migrate(ctx, lock)
	if err != nil || from != newestVersion || to != newestVersion {
		t.Fatalf("second Migrate = %d, %d, %v; want %d, %d, nil", from, to, err, newestVersion, newestVersion)
	}
	if after := schemaOf(t, s); !slices.Equal(after, before) {
		t.Errorf("the second Migrate changed the schema:\n%v\nwas\n%v", after, before)
	}
}

func TestMigrateRefusesNewerRiverSchema(t *testing.T) {
	t.Parallel()
	path := dbPath(t)
	lock := lockOn(t, filepath.Dir(path))
	ctx := t.Context()

	// The job tables a newer Pisati's River brought past this one's, on a
	// database whose own schema is older, so that a step of it would
	// show.
	old, err := store.Open(ctx, path, store.WithMigrations(stageZeroMigrations(t)))
	if err != nil {
		t.Fatal(err)
	}
	_, oldVersion, err := old.Migrate(ctx, lock)
	if err == nil {
		setJobsVersion(t, old, newestJobsVersion+1)
	}
	if err := errors.Join(err, old.Close()); err != nil {
		t.Fatal(err)
	}
	before := checksum(t, path)

	s, err := store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	from, to, err := s.Migrate(ctx, lock)
	if cerr := s.Close(); cerr != nil {
		t.Fatal(cerr)
	}
	if !errors.Is(err, store.ErrSchemaNewer) {
		t.Fatalf("Migrate: %v, want ErrSchemaNewer", err)
	}
	for _, want := range []string{path, "job tables", strconv.Itoa(newestJobsVersion + 1)} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Migrate: %v; want the error to name %s", err, want)
		}
	}
	if from != oldVersion || to != oldVersion {
		t.Errorf("Migrate = %d, %d; want %d, %d: the schema version found, left as it was", from, to, oldVersion, oldVersion)
	}
	if checksum(t, path) != before {
		t.Error("Migrate changed the database it refused")
	}
}

func TestMigrateRefusesNewerSchema(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	path := dbPath(t)
	lock := lockOn(t, filepath.Dir(path))
	ctx := t.Context()

	newer, err := store.Open(ctx, path, store.WithMigrations(newerMigrations(t)))
	if err != nil {
		t.Fatal(err)
	}
	_, newerVersion, err := newer.Migrate(ctx, lock)
	if err := errors.Join(err, newer.Close()); err != nil {
		t.Fatal(err)
	}
	before := checksum(t, path)

	s, err := store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	from, to, err := s.Migrate(ctx, lock)
	if cerr := s.Close(); cerr != nil {
		t.Fatal(cerr)
	}
	if !errors.Is(err, store.ErrSchemaNewer) {
		t.Fatalf("Migrate: %v, want ErrSchemaNewer", err)
	}
	if !strings.Contains(err.Error(), path) {
		t.Errorf("Migrate: %v; want the error to name %s", err, path)
	}
	if from != newerVersion || to != newerVersion {
		t.Errorf("Migrate = %d, %d; want %d, %d: the version found, left as it was", from, to, newerVersion, newerVersion)
	}
	if checksum(t, path) != before {
		t.Error("Migrate changed the database it refused")
	}
}

func TestMigrateRollsBackAFailedStep(t *testing.T) {
	t.Parallel()
	path := dbPath(t)
	lock := lockOn(t, filepath.Dir(path))
	s := openStore(t, path, store.WithMigrations(fstest.MapFS{
		"00001_first.sql": migration("CREATE TABLE first (id INTEGER PRIMARY KEY) STRICT;\n"),
		// The table is created, then the INSERT fails: a STRICT table
		// refuses text in an INTEGER column.
		"00002_second.sql": migration("CREATE TABLE second (id INTEGER PRIMARY KEY) STRICT;\n" +
			"INSERT INTO second (id) VALUES ('not a number');\n"),
	}))
	ctx := t.Context()

	for _, wantFrom := range []store.SchemaVersion{0, 1} {
		from, to, err := s.Migrate(ctx, lock)
		if err == nil {
			t.Fatal("Migrate succeeded over a failing step")
		}
		if from != wantFrom || to != 1 {
			t.Errorf("Migrate = %d, %d, %v; want %d, 1: the steps before the failure applied", from, to, err, wantFrom)
		}
		got := slices.Sorted(maps.Keys(tables(t, s)))
		if !slices.Equal(got, []string{"first"}) {
			t.Errorf("tables after the failure = %v, want only [first]: the failed step rolled back", got)
		}
	}
}

func TestMigrateRefusesWithoutTheLock(t *testing.T) {
	t.Parallel()
	state := t.TempDir()
	path := store.DatabasePath(stateDir(t, state))
	s := openStore(t, path)
	ctx := t.Context()

	released, err := store.AcquireLock(ctx, stateDir(t, state))
	if err != nil {
		t.Fatal(err)
	}
	if err := released.Release(); err != nil {
		t.Fatal(err)
	}
	for name, lock := range map[string]store.Lock{
		"the zero Lock":                 {},
		"a released lock":               released,
		"the lock on another directory": lockOn(t, t.TempDir()),
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := s.Migrate(t.Context(), lock); !errors.Is(err, store.ErrLockNotHeld) {
				t.Errorf("Migrate: %v, want ErrLockNotHeld", err)
			}
			if n := schemaSize(t, s); n != 0 {
				t.Errorf("Migrate without the lock wrote %d schema entries", n)
			}
		})
	}

	// The lock covers the state directory's database, not another file
	// that happens to be in the directory.
	other := openStore(t, filepath.Join(state, "other.db"))
	held := lockOn(t, state)
	if _, _, err := other.Migrate(ctx, held); !errors.Is(err, store.ErrLockNotHeld) {
		t.Errorf("Migrate of %s under the lock on %s: %v, want ErrLockNotHeld", "other.db", state, err)
	}
	if n := schemaSize(t, other); n != 0 {
		t.Errorf("Migrate under another file's lock wrote %d schema entries", n)
	}
}

func TestDatabasePath(t *testing.T) {
	t.Parallel()
	if got, want := store.DatabasePath(stateDir(t, "/var/lib/pisati")), "/var/lib/pisati/pisati.db"; got != want {
		t.Errorf("DatabasePath = %s, want %s", got, want)
	}
}

// row is one row of a table, its values by column.
type row map[string]any

// with returns a copy of r with each of over's columns set to its value;
// a nil value leaves the column out, so that it takes its default.
func (r row) with(over row) row {
	out := maps.Clone(r)
	for col, v := range over {
		if v == nil {
			delete(out, col)
			continue
		}
		out[col] = v
	}
	return out
}

// insertRow stores r in table.
func insertRow(t *testing.T, s *store.Store, table string, r row) error {
	t.Helper()
	cols := slices.Sorted(maps.Keys(r))
	args := make([]any, len(cols))
	for i, col := range cols {
		args[i] = r[col]
	}
	query := "INSERT INTO " + table + " (" + strings.Join(cols, ", ") + ") VALUES (" +
		strings.TrimSuffix(strings.Repeat("?, ", len(cols)), ", ") + ")"
	_, err := s.DB().ExecContext(t.Context(), query, args...)
	return err
}

// mustInsert stores r in table, failing the test if it cannot.
func mustInsert(t *testing.T, s *store.Store, table string, r row) {
	t.Helper()
	if err := insertRow(t, s, table, r); err != nil {
		t.Fatalf("a row of %s: %v", table, err)
	}
}

// blogRow is a blog of the account user, named name, unlisted, with
// every other column at its default.
func blogRow(id, user int64, name string) row {
	return row{
		"id": id, "public_id": "blog-" + name, "user_id": user, "name": name, "title": name,
		"visibility": "unlisted", "renderer_version": 1, "renderer_fingerprint": "", "rendered_role": "user", "render_stamp": "", "created_at": 1,
	}
}

// postRow is a draft post of the blog blog, whose slug is its public ID.
func postRow(id, blog int64, publicID string) row {
	return row{
		"id": id, "public_id": publicID, "blog_id": blog, "kind": "post", "state": "draft", "slug": publicID,
		"lang": "en", "dir": "auto", "created_at": 1, "updated_at": 1,
	}
}

// renderColumns are the columns of a render, as revisions and
// working_renders both hold them.
func renderColumns() row {
	return row{
		"html": "<p>x</p>", "summary": "x", "display_title": "x", "tags": `["Go"]`, "needs_maths": 0,
		"needs_code": 0, "needs_styles": 0, "signature_hidden": 0, "maths_failed": 0, "renderer_version": 1,
		"rendered_role": "user",
	}
}

// revisionRow is the revision numbered number of the post post, of the
// role role.
func revisionRow(post, number int64, role string) row {
	return renderColumns().with(row{
		"post_id": post, "number": number, "role": role, "title": "", "body": "x", "font": "serif", "lang": "en",
		"dir": "auto", "saved_at": 1, "render_stamp": "1:user:off:none", "renderer_fingerprint": "",
	})
}

// workingRenderRow is the render of the post post's working copy.
func workingRenderRow(post int64) row {
	return renderColumns().with(row{"post_id": post, "version": 1, "stamp": "1:user:off:none"})
}

// tokenHash is a test's stand-in for the SHA-256 of a share token.
func tokenHash(name string) []byte {
	sum := sha256.Sum256([]byte("share " + name))
	return sum[:]
}

// cssRow is the CSS of the blog blog, with no custom CSS.
func cssRow(blog int64) row {
	return row{
		"blog_id": blog, "source": "", "rewritten": "", "hash": strings.Repeat("a", 64), "remote_fonts": 0,
		"rewritten_role": "user", "updated_at": 1,
	}
}

func TestMigrateToBlogs(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	path := dbPath(t)
	s := openStore(t, path)
	if from, to, err := migrate(t, s, path); err != nil || from != 0 || to != newestVersion {
		t.Fatalf("Migrate = %d, %d, %v; want 0, %d, nil", from, to, err, newestVersion)
	}

	t.Run("the site's blog settings start as the defaults", func(t *testing.T) {
		ctx := t.Context()
		var perAccount int
		var visibility string
		if err := s.DB().QueryRowContext(ctx, `SELECT blogs_per_account, default_visibility FROM site_settings WHERE id = 1`).
			Scan(&perAccount, &visibility); err != nil {
			t.Fatal(err)
		}
		if perAccount != 1 || visibility != "unlisted" {
			t.Errorf("settings = %d, %s; want 1, unlisted", perAccount, visibility)
		}
		for _, bad := range []string{
			`UPDATE site_settings SET blogs_per_account = 0`,
			`UPDATE site_settings SET blogs_per_account = 11`,
			`UPDATE site_settings SET default_visibility = 'secret'`,
			`UPDATE site_settings SET default_visibility = 'password'`,
		} {
			if _, err := s.DB().ExecContext(ctx, bad); err == nil {
				t.Errorf("%s: stored", bad)
			}
		}
		for _, good := range []string{
			`UPDATE site_settings SET blogs_per_account = 10, default_visibility = 'private'`,
			`UPDATE site_settings SET blogs_per_account = 1, default_visibility = 'unlisted'`,
		} {
			exec(t, s, good)
		}
	})

	t.Run("the embed hosts start as the starter list", func(t *testing.T) {
		ctx := t.Context()
		rows, err := s.DB().QueryContext(ctx, `SELECT host FROM embed_hosts ORDER BY host`)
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
		var want []string
		for _, h := range render.StarterEmbedHosts() {
			want = append(want, h.String())
		}
		slices.Sort(want)
		if len(want) != 4 || !slices.Equal(got, want) {
			t.Errorf("embed_hosts = %q, want the four starters %q", got, want)
		}
		if _, err := s.DB().ExecContext(ctx, `INSERT INTO embed_hosts (host) VALUES ('Player.Example')`); err == nil {
			t.Error("a host not in lower case was stored")
		}
	})

	if err := insertUser(t, s, 1, "alice", "user"); err != nil {
		t.Fatal(err)
	}
	mustInsert(t, s, "blogs", blogRow(1, 1, "alice"))
	mustInsert(t, s, "posts", postRow(1, 1, "post-one"))
	mustInsert(t, s, "revisions", revisionRow(1, 1, "public"))
	mustInsert(t, s, "revisions", revisionRow(1, 2, "scheduled"))
	mustInsert(t, s, "post_slugs", row{"blog_id": 1, "slug": "post-one", "post_id": 1, "current": 1, "made_at": 1})
	mustInsert(t, s, "share_links", row{"post_id": 1, "token_hash": tokenHash("one"), "created_at": 1, "expires_at": 2})

	// Each case is a row that differs from one stored without error in
	// the columns over alone: good is stored, bad refused, so a refusal
	// is the CHECK's and nothing else's.
	n := int64(100)
	next := func() int64 { n++; return n }
	for _, c := range []struct {
		name, table string
		base        func() row
		good, bad   row
	}{
		{
			"a password blog with no hash", "blogs",
			func() row { i := next(); return blogRow(i, 1, fmt.Sprintf("b%d", i)) },
			row{"visibility": "password", "password_hash": "$argon2id$x"},
			row{"visibility": "password"},
		},
		{
			"a hash on a blog with no password", "blogs",
			func() row { i := next(); return blogRow(i, 1, fmt.Sprintf("b%d", i)) },
			row{"visibility": "private"},
			row{"visibility": "private", "password_hash": "$argon2id$x"},
		},
		{
			"a visibility outside the set", "blogs",
			func() row { i := next(); return blogRow(i, 1, fmt.Sprintf("b%d", i)) },
			row{"visibility": "public"},
			row{"visibility": "secret"},
		},
		{
			"a format outside the set", "blogs",
			func() row { i := next(); return blogRow(i, 1, fmt.Sprintf("b%d", i)) },
			row{"format": "notebook"},
			row{"format": "zine"},
		},
		{
			"a direction outside the set", "blogs",
			func() row { i := next(); return blogRow(i, 1, fmt.Sprintf("b%d", i)) },
			row{"dir": "rtl"},
			row{"dir": "up"},
		},
		{
			"a hue past 359", "blogs",
			func() row { i := next(); return blogRow(i, 1, fmt.Sprintf("b%d", i)) },
			row{"accent_hue": 359},
			row{"accent_hue": 360},
		},
		{
			"a maths switch but 0 or 1", "blogs",
			func() row { i := next(); return blogRow(i, 1, fmt.Sprintf("b%d", i)) },
			row{"maths": 1},
			row{"maths": 2},
		},
		{
			"a width outside the set", "blogs",
			func() row { i := next(); return blogRow(i, 1, fmt.Sprintf("b%d", i)) },
			row{"width": "wide"},
			row{"width": "huge"},
		},
		{
			"a scheme outside the set", "blogs",
			func() row { i := next(); return blogRow(i, 1, fmt.Sprintf("b%d", i)) },
			row{"scheme": "dark"},
			row{"scheme": "sepia"},
		},
		{
			"a rendering role outside the set", "blogs",
			func() row { i := next(); return blogRow(i, 1, fmt.Sprintf("b%d", i)) },
			row{"rendered_role": "owner"},
			row{"rendered_role": "root"},
		},
		{
			"a second blog of one name", "blogs",
			func() row { i := next(); return blogRow(i, 1, fmt.Sprintf("b%d", i)) },
			row{},
			row{"name": "alice"},
		},
		{
			"a scheduled post with no time", "posts",
			func() row { i := next(); return postRow(i, 1, fmt.Sprintf("p%d", i)) },
			row{"state": "scheduled", "scheduled_at": 5},
			row{"state": "scheduled"},
		},
		{
			"a time on a post not scheduled", "posts",
			func() row { i := next(); return postRow(i, 1, fmt.Sprintf("p%d", i)) },
			row{"state": "draft"},
			row{"state": "draft", "scheduled_at": 5},
		},
		{
			"a published post never public", "posts",
			func() row { i := next(); return postRow(i, 1, fmt.Sprintf("p%d", i)) },
			row{"state": "published", "first_public_at": 5},
			row{"state": "published"},
		},
		{
			"a page with no place", "posts",
			func() row { i := next(); return postRow(i, 1, fmt.Sprintf("p%d", i)) },
			row{"kind": "page", "menu_place": 1},
			row{"kind": "page"},
		},
		{
			"a post with a place", "posts",
			func() row { i := next(); return postRow(i, 1, fmt.Sprintf("p%d", i)) },
			row{"kind": "post"},
			row{"kind": "post", "menu_place": 1},
		},
		{
			"a place past 50", "posts",
			func() row { i := next(); return postRow(i, 1, fmt.Sprintf("p%d", i)) },
			row{"kind": "page", "menu_place": 50},
			row{"kind": "page", "menu_place": 51},
		},
		{
			"a state outside the set", "posts",
			func() row { i := next(); return postRow(i, 1, fmt.Sprintf("p%d", i)) },
			row{"state": "draft"},
			row{"state": "archived"},
		},
		{
			"a font outside the set", "posts",
			func() row { i := next(); return postRow(i, 1, fmt.Sprintf("p%d", i)) },
			row{"font": "code"},
			row{"font": "comic"},
		},
		{
			"version 0", "posts",
			func() row { i := next(); return postRow(i, 1, fmt.Sprintf("p%d", i)) },
			row{"version": 1},
			row{"version": 0},
		},
		{
			"a new post's key of 15 bytes", "posts",
			func() row { i := next(); return postRow(i, 1, fmt.Sprintf("p%d", i)) },
			row{"create_key": bytes.Repeat([]byte{1}, 16)},
			row{"create_key": bytes.Repeat([]byte{2}, 15)},
		},
		{
			"a second new post of one key in one blog", "posts",
			func() row { i := next(); return postRow(i, 1, fmt.Sprintf("p%d", i)) },
			row{"create_key": bytes.Repeat([]byte{3}, 16)},
			row{"create_key": bytes.Repeat([]byte{1}, 16)},
		},
		{
			"a second public revision", "revisions",
			func() row { return revisionRow(1, next(), "saved") },
			row{"role": "saved"},
			row{"role": "public"},
		},
		{
			"a second scheduled revision", "revisions",
			func() row { return revisionRow(1, next(), "saved") },
			row{"role": "saved"},
			row{"role": "scheduled"},
		},
		{
			"a role outside the set", "revisions",
			func() row { return revisionRow(1, next(), "saved") },
			row{"role": "saved"},
			row{"role": "draft"},
		},
		{
			"a second revision of one number", "revisions",
			func() row { return revisionRow(1, next(), "saved") },
			row{},
			row{"number": 1},
		},
		{
			"tags that are not a JSON array", "revisions",
			func() row { return revisionRow(1, next(), "saved") },
			row{"tags": `[]`},
			row{"tags": `{"Go": 1}`},
		},
		{
			"a second current slug of one post", "post_slugs",
			func() row {
				i := next()
				return row{"blog_id": 1, "slug": fmt.Sprintf("s%d", i), "post_id": 1, "current": 0, "made_at": 1}
			},
			row{"current": 0},
			row{"current": 1},
		},
		{
			"a slug taken in its blog", "post_slugs",
			func() row {
				i := next()
				return row{"blog_id": 1, "slug": fmt.Sprintf("s%d", i), "post_id": 1, "current": 0, "made_at": 1}
			},
			row{},
			row{"slug": "post-one"},
		},
		{
			"a 31-byte token hash", "share_links",
			func() row {
				i := next()
				mustInsert(t, s, "posts", postRow(i, 1, fmt.Sprintf("p%d", i)))
				return row{"post_id": i, "token_hash": tokenHash(strconv.FormatInt(i, 10)), "created_at": 1, "expires_at": 2}
			},
			row{},
			row{"token_hash": tokenHash("x")[:31]},
		},
		{
			"a second link of one token", "share_links",
			func() row {
				i := next()
				mustInsert(t, s, "posts", postRow(i, 1, fmt.Sprintf("p%d", i)))
				return row{"post_id": i, "token_hash": tokenHash(strconv.FormatInt(i, 10)), "created_at": 1, "expires_at": 2}
			},
			row{},
			row{"token_hash": tokenHash("one")},
		},
		{
			"remote fonts but 0 or 1", "blog_css",
			func() row {
				i := next()
				mustInsert(t, s, "blogs", blogRow(i, 1, fmt.Sprintf("b%d", i)))
				return cssRow(i)
			},
			row{"remote_fonts": 1},
			row{"remote_fonts": 2},
		},
		{
			"a hash that is not 64 hex digits", "blog_css",
			func() row {
				i := next()
				mustInsert(t, s, "blogs", blogRow(i, 1, fmt.Sprintf("b%d", i)))
				return cssRow(i)
			},
			row{"hash": strings.Repeat("0", 64)},
			row{"hash": strings.Repeat("a", 63)},
		},
		{
			"a hash with a digit that is not hex", "blog_css",
			func() row {
				i := next()
				mustInsert(t, s, "blogs", blogRow(i, 1, fmt.Sprintf("b%d", i)))
				return cssRow(i)
			},
			row{"hash": strings.Repeat("f", 64)},
			row{"hash": strings.Repeat("f", 63) + "g"},
		},
		{
			"a kind outside the set", "posts",
			func() row { i := next(); return postRow(i, 1, fmt.Sprintf("p%d", i)) },
			row{"kind": "post"},
			row{"kind": "note"},
		},
		{
			"a blog's language of 36 characters", "blogs",
			func() row { i := next(); return blogRow(i, 1, fmt.Sprintf("b%d", i)) },
			row{"lang": strings.Repeat("a", 35)},
			row{"lang": strings.Repeat("a", 36)},
		},
		{
			"a blog's language that is empty", "blogs",
			func() row { i := next(); return blogRow(i, 1, fmt.Sprintf("b%d", i)) },
			row{"lang": "a"},
			row{"lang": ""},
		},
		{
			"a post's language of 36 characters", "posts",
			func() row { i := next(); return postRow(i, 1, fmt.Sprintf("p%d", i)) },
			row{"lang": strings.Repeat("a", 35)},
			row{"lang": strings.Repeat("a", 36)},
		},
		{
			"a revision's language that is empty", "revisions",
			func() row { return revisionRow(1, next(), "saved") },
			row{"lang": "a"},
			row{"lang": ""},
		},
		{
			"an embed host of 254 characters", "embed_hosts",
			func() row { return row{"host": fmt.Sprintf("h%d.example", next())} },
			row{"host": strings.Repeat("a", 253)},
			row{"host": strings.Repeat("b", 254)},
		},
		{
			"an embed host not in lower case", "embed_hosts",
			func() row { return row{"host": fmt.Sprintf("h%d.example", next())} },
			row{},
			row{"host": "Video.example"},
		},
		{
			"a working render of version 0", "working_renders",
			func() row {
				i := next()
				mustInsert(t, s, "posts", postRow(i, 1, fmt.Sprintf("p%d", i)))
				return workingRenderRow(i)
			},
			row{"version": 1},
			row{"version": 0},
		},
		{
			"a working render's maths count below 0", "working_renders",
			func() row {
				i := next()
				mustInsert(t, s, "posts", postRow(i, 1, fmt.Sprintf("p%d", i)))
				return workingRenderRow(i)
			},
			row{"maths_failed": 0},
			row{"maths_failed": -1},
		},
		{
			"a working render's flag but 0 or 1", "working_renders",
			func() row {
				i := next()
				mustInsert(t, s, "posts", postRow(i, 1, fmt.Sprintf("p%d", i)))
				return workingRenderRow(i)
			},
			row{"needs_maths": 1},
			row{"needs_maths": 2},
		},
		{
			"a working render's tags that are not a JSON array", "working_renders",
			func() row {
				i := next()
				mustInsert(t, s, "posts", postRow(i, 1, fmt.Sprintf("p%d", i)))
				return workingRenderRow(i)
			},
			row{"tags": `["Go"]`},
			row{"tags": `"Go"`},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			if err := insertRow(t, s, c.table, c.base().with(c.good)); err != nil {
				t.Fatalf("the row it differs from: %v", err)
			}
			if err := insertRow(t, s, c.table, c.base().with(c.bad)); err == nil {
				t.Errorf("%s: stored", c.name)
			}
		})
	}

	t.Run("each child's foreign key leads an index", func(t *testing.T) {
		// The foreign keys this schema adds that are not their table's
		// primary key, which leads its own.
		for _, c := range []struct{ table, column string }{
			{"flows", "session_id"},
			{"security_events", "user_id"},
			{"blogs", "user_id"},
			{"posts", "blog_id"},
			{"revisions", "post_id"},
			{"post_slugs", "blog_id"},
			{"post_slugs", "post_id"},
			{"post_tags", "post_id"},
			{"post_tags", "blog_id"},
		} {
			if !leadingIndex(t, s, c.table, c.column) {
				t.Errorf("no index of %s starts with %s", c.table, c.column)
			}
		}
	})
}

func TestMigrateKeepsTheSecurityLog(t *testing.T) {
	t.Parallel()
	path := dbPath(t)
	lock := lockOn(t, filepath.Dir(path))
	ctx := t.Context()

	stageOne := stageZeroMigrations(t)
	data, err := fs.ReadFile(os.DirFS("migrations"), "00002_accounts.sql")
	if err != nil {
		t.Fatal(err)
	}
	stageOne["00002_accounts.sql"] = &fstest.MapFile{Data: data}
	old, err := store.Open(ctx, path, store.WithMigrations(stageOne))
	if err != nil {
		t.Fatal(err)
	}
	if _, to, err := old.Migrate(ctx, lock); err != nil || to != 2 {
		t.Fatalf("Migrate to stage 1's schema = %d, %v; want 2", to, err)
	}

	// An account whose log holds three events, chained under key as
	// Pisati chains them: each over the account, its number, the MAC
	// before it and every other column, and the head over the last.
	var raw [32]byte
	copy(raw[:], "a key the security log is chained")
	key, err := auth.NewLogKey(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := insertUser(t, old, 1, "alice", "user"); err != nil {
		t.Fatal(err)
	}
	var prev auth.LogMAC
	for seq, kind := range []string{"account-created", "signed-in", "exported"} {
		at := int64(1000 + seq)
		entry := auth.LogEntry{User: 1, Seq: auth.LogSeq(seq + 1), Prev: prev, At: at, Fields: []auth.LogField{
			auth.LogText(kind), {}, {}, {}, auth.LogText("account"), {}, {},
		}}
		mac, err := key.Sign(entry)
		if err != nil {
			t.Fatal(err)
		}
		exec(t, old, `INSERT INTO security_events (user_id, seq, prev_mac, mac, kind, actor, at) VALUES (1, ?, ?, ?, ?, 'account', ?)`,
			seq+1, prev.Bytes(), mac.Bytes(), kind, at)
		prev = mac
	}
	headMAC, err := key.Sign(auth.LogHead{User: 1, Seq: 3, Last: prev})
	if err != nil {
		t.Fatal(err)
	}
	exec(t, old, `UPDATE users SET log_seq = 3, log_mac = ?, log_head_mac = ? WHERE id = 1`, prev.Bytes(), headMAC.Bytes())
	indexes := func(s *store.Store) []string {
		return schemaRows(t, s, `SELECT name || ' ' || sql FROM sqlite_schema WHERE type = 'index' AND tbl_name = 'security_events'
			AND sql IS NOT NULL ORDER BY name`)
	}
	events := func(s *store.Store) []string {
		return schemaRows(t, s, `SELECT quote(id) || quote(user_id) || quote(seq) || quote(prev_mac) || quote(mac) || quote(kind)
			|| quote(method) || quote(factor) || quote(detail) || quote(actor) || quote(agent_browser) || quote(agent_system)
			|| quote(at) FROM security_events ORDER BY id`)
	}
	wantIndexes, wantEvents := indexes(old), events(old)
	if len(wantIndexes) != 2 || len(wantEvents) != 3 {
		t.Fatalf("stage 1's log: indexes %q, events %q", wantIndexes, wantEvents)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	s := openStore(t, path)
	if from, to, err := s.Migrate(ctx, lock); err != nil || from != 2 || to != newestVersion {
		t.Fatalf("Migrate = %d, %d, %v; want 2, %d, nil", from, to, err, newestVersion)
	}
	if got := events(s); !slices.Equal(got, wantEvents) {
		t.Errorf("the events after the migration:\n%q\nwant\n%q", got, wantEvents)
	}
	if got := indexes(s); !slices.Equal(got, wantIndexes) {
		t.Errorf("the log's indexes after the migration:\n%q\nwant\n%q", got, wantIndexes)
	}
	var warnings bytes.Buffer
	log, err := app.NewSecurityLog(app.SecurityLogDeps{
		Store: s, Key: key, Clock: func() time.Time { return time.UnixMilli(5000) }, Rand: rand.Reader,
		Logger: slog.New(slog.NewJSONHandler(&warnings, &slog.HandlerOptions{Level: slog.LevelWarn})),
	})
	if err != nil {
		t.Fatal(err)
	}
	if n, err := log.CheckChains(ctx); err != nil || n != 0 || warnings.Len() != 0 {
		t.Errorf("CheckChains = %d, %v, logging %q; want no chain broken", n, err, warnings.String())
	}
	for _, kind := range []string{"share-made", "share-withdrawn", "log-acknowledged", "provider-replaced"} {
		exec(t, s, `INSERT INTO security_events (user_id, seq, prev_mac, mac, kind, actor, at)
			VALUES (1, (SELECT max(seq) + 1 FROM security_events), zeroblob(32), zeroblob(32), ?, 'account', 9)`, kind)
	}
	if _, err := s.DB().ExecContext(ctx, `INSERT INTO security_events (user_id, seq, prev_mac, mac, kind, actor, at)
		VALUES (1, 99, zeroblob(32), zeroblob(32), 'shared', 'account', 9)`); err == nil {
		t.Error("an event of a kind outside the set was stored")
	}
}

// schemaRows returns the one text column query returns from s, row by
// row.
func schemaRows(t *testing.T, s *store.Store, query string) []string {
	t.Helper()
	rows, err := s.DB().QueryContext(t.Context(), query)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for rows.Next() {
		var v string
		if err := rows.Scan(&v); err != nil {
			t.Fatal(errors.Join(err, rows.Close()))
		}
		out = append(out, v)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestDeletingAUserCascades(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, dbPath(t))
	// Alice (1) and Bob (2) each have a blog with its CSS, and a post with
	// a revision, a working render, a slug, a tag and a share link.
	for _, id := range []int64{1, 2} {
		name := []string{"", "alice", "bob"}[id]
		if err := insertUser(t, s, id, name, "user"); err != nil {
			t.Fatal(err)
		}
		mustInsert(t, s, "blogs", blogRow(id, id, name))
		mustInsert(t, s, "blog_css", cssRow(id))
		mustInsert(t, s, "posts", postRow(id, id, "post-"+name))
		mustInsert(t, s, "revisions", revisionRow(id, 1, "saved"))
		mustInsert(t, s, "working_renders", workingRenderRow(id))
		mustInsert(t, s, "post_slugs", row{"blog_id": id, "slug": "post-" + name, "post_id": id, "current": 1, "made_at": 1})
		mustInsert(t, s, "post_tags", row{"post_id": id, "blog_id": id, "tag_key": "go", "written": "Go"})
		mustInsert(t, s, "share_links", row{"post_id": id, "token_hash": tokenHash(name), "created_at": 1, "expires_at": 2})
		exec(t, s, `INSERT INTO username_tombstones (username) VALUES (?)`, "old-"+name)
		mustInsert(t, s, "blog_tombstones", row{"user_id": id, "name": "old-" + name})
	}

	exec(t, s, `DELETE FROM users WHERE id = 1`)
	for _, c := range []struct{ table, column string }{
		{"blogs", "id"},
		{"blog_css", "blog_id"},
		{"posts", "id"},
		{"revisions", "post_id"},
		{"working_renders", "post_id"},
		{"post_slugs", "post_id"},
		{"post_tags", "post_id"},
		{"share_links", "post_id"},
		{"blog_tombstones", "user_id"},
	} {
		if n := countRows(t, s, `SELECT count(*) FROM `+c.table+` WHERE `+c.column+` = 1`); n != 0 {
			t.Errorf("%s holds %d rows of the deleted account, want 0", c.table, n)
		}
		if n := countRows(t, s, `SELECT count(*) FROM `+c.table+` WHERE `+c.column+` = 2`); n != 1 {
			t.Errorf("%s holds %d rows of another account, want 1", c.table, n)
		}
	}
}

func TestBlogQueriesDecide(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, dbPath(t))
	q := s.Queries()
	for id, name := range map[int64]string{1: "alice", 2: "bob"} {
		if err := insertUser(t, s, id, name, "user"); err != nil {
			t.Fatal(err)
		}
	}
	mustInsert(t, s, "blogs", blogRow(1, 1, "notes"))
	mustInsert(t, s, "posts", postRow(1, 1, "post-one"))
	exec(t, s, `INSERT INTO username_tombstones (username) VALUES ('gone')`)

	t.Run("a name is taken by a username, a blog or a tombstone, but not its own account's", func(t *testing.T) {
		ctx := t.Context()
		for _, c := range []struct {
			name  string
			user  int64
			taken int64
		}{
			{"alice", 1, 0}, {"alice", 2, 1}, {"alice", 0, 1}, {"notes", 1, 1}, {"gone", 1, 1}, {"free", 0, 0},
		} {
			got, err := q.NameTaken(ctx, storedb.NameTakenParams{Name: c.name, UserID: c.user})
			if err != nil || got != c.taken {
				t.Errorf("NameTaken(%s, %d) = %d, %v; want %d", c.name, c.user, got, err, c.taken)
			}
		}
	})

	t.Run("a blog's tombstone is its deleting account's alone", func(t *testing.T) {
		ctx := t.Context()
		if err := q.InsertBlogTombstone(ctx, storedb.InsertBlogTombstoneParams{UserID: 1, Name: "gone"}); err != nil {
			t.Fatalf("InsertBlogTombstone: %v", err)
		}
		for _, c := range []struct {
			name string
			user int64
			gone int64
		}{
			{"gone", 1, 1}, {"gone", 2, 0}, {"notes", 1, 0}, {"free", 1, 0},
		} {
			got, err := q.OwnBlogTombstoned(ctx, storedb.OwnBlogTombstonedParams{UserID: c.user, Name: c.name})
			if err != nil || got != c.gone {
				t.Errorf("OwnBlogTombstoned(%d, %s) = %d, %v; want %d", c.user, c.name, got, err, c.gone)
			}
		}
		if err := q.InsertBlogTombstone(ctx, storedb.InsertBlogTombstoneParams{UserID: 2, Name: "never-kept"}); err == nil {
			t.Error("InsertBlogTombstone of a name no tombstone keeps succeeded, want the foreign key to refuse it")
		}
	})

	t.Run("revisions are numbered from 1 within their post", func(t *testing.T) {
		ctx := t.Context()
		for want := int64(1); want <= 3; want++ {
			r, err := q.InsertRevision(ctx, storedb.InsertRevisionParams{
				PostID: 1, Role: "saved", Font: "serif", Lang: "en", Dir: "auto", HTML: "<p>x</p>", Tags: "[]",
				RendererVersion: 1, RenderedRole: "user", RenderStamp: "s",
			})
			if err != nil || r.Number != want {
				t.Fatalf("InsertRevision = %d, %v; want %d", r.Number, err, want)
			}
		}
	})

	t.Run("a working copy saved from an old version changes nothing", func(t *testing.T) {
		ctx := t.Context()
		p := storedb.SaveWorkingCopyParams{ID: 1, Version: 1, Body: "new", Font: "serif", Lang: "en", Dir: "auto"}
		if n, err := q.SaveWorkingCopy(ctx, p); err != nil || n != 1 {
			t.Fatalf("SaveWorkingCopy at version 1 = %d, %v; want 1", n, err)
		}
		p.Body = "stale"
		if n, err := q.SaveWorkingCopy(ctx, p); err != nil || n != 0 {
			t.Errorf("SaveWorkingCopy at version 1 again = %d, %v; want 0", n, err)
		}
		if n := countRows(t, s, `SELECT version FROM posts WHERE id = 1 AND body = 'new'`); n != 2 {
			t.Errorf("the post is at version %d, want 2 with the first save's text", n)
		}
	})

	t.Run("a slug is taken by another post alone", func(t *testing.T) {
		ctx := t.Context()
		mustInsert(t, s, "post_slugs", row{"blog_id": 1, "slug": "post-one", "post_id": 1, "current": 1, "made_at": 1})
		for _, c := range []struct {
			post, taken int64
		}{{1, 0}, {2, 1}, {0, 1}} {
			got, err := q.SlugTaken(ctx, storedb.SlugTakenParams{BlogID: 1, Slug: "post-one", PostID: c.post})
			if err != nil || got != c.taken {
				t.Errorf("SlugTaken for post %d = %d, %v; want %d", c.post, got, err, c.taken)
			}
		}
	})
}

// TestMigrateTo4: stage 3's migration gives the site and each blog their
// reading settings, at their defaults and checked against their sets;
// keeps the unlocks of password blogs and the search documents with their
// blogs and posts; starts the search state at no version; and adds the
// indexes the reading pages walk.
func TestMigrateTo4(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	path := dbPath(t)
	s := openStore(t, path)
	if from, to, err := migrate(t, s, path); err != nil || from != 0 || to != newestVersion {
		t.Fatalf("Migrate = %d, %d, %v; want 0, %d, nil", from, to, err, newestVersion)
	}
	refused := func(t *testing.T, statements ...string) {
		t.Helper()
		for _, bad := range statements {
			if _, err := s.DB().ExecContext(t.Context(), bad); err == nil {
				t.Errorf("%s: stored", bad)
			}
		}
	}

	t.Run("the site's reading settings start as the defaults", func(t *testing.T) {
		ctx := t.Context()
		var name, description string
		var reader, chorus, membersOnly, changed int
		if err := s.DB().QueryRowContext(ctx, `SELECT site_name, site_description, reader, chorus, members_only, changed_at
			FROM site_settings WHERE id = 1`).Scan(&name, &description, &reader, &chorus, &membersOnly, &changed); err != nil {
			t.Fatal(err)
		}
		if name != "Pisati" || description != "" || reader != 0 || chorus != 0 || membersOnly != 0 || changed != 0 {
			t.Errorf("settings = %q, %q, %d, %d, %d, %d; want Pisati, none, 0, 0, 0, 0", name, description, reader, chorus,
				membersOnly, changed)
		}
		refused(t, `UPDATE site_settings SET reader = 2`, `UPDATE site_settings SET chorus = -1`,
			`UPDATE site_settings SET members_only = 2`, `UPDATE site_settings SET site_name = NULL`)
		exec(t, s, `UPDATE site_settings SET reader = 1, chorus = 1, members_only = 1, changed_at = 5`)
	})

	if err := insertUser(t, s, 1, "alice", "user"); err != nil {
		t.Fatal(err)
	}
	mustInsert(t, s, "blogs", blogRow(1, 1, "notes"))
	mustInsert(t, s, "posts", postRow(1, 1, "first"))

	t.Run("a blog's feed carries whole posts, until told otherwise", func(t *testing.T) {
		ctx := t.Context()
		var content string
		var changed int
		if err := s.DB().QueryRowContext(ctx, `SELECT feed_content, changed_at FROM blogs WHERE id = 1`).
			Scan(&content, &changed); err != nil {
			t.Fatal(err)
		}
		if content != "full" || changed != 0 {
			t.Errorf("feed_content, changed_at = %s, %d; want full, 0", content, changed)
		}
		refused(t, `UPDATE blogs SET feed_content = 'summary' WHERE id = 1`)
		exec(t, s, `UPDATE blogs SET feed_content = 'excerpt' WHERE id = 1`)
	})

	t.Run("an unlock is a hash of 32 bytes, for one blog", func(t *testing.T) {
		refused(t,
			`INSERT INTO blog_unlocks (token_hash, blog_id, created_at, expires_at) VALUES (x'00', 1, 1, 2)`,
			`INSERT INTO blog_unlocks (token_hash, blog_id, created_at, expires_at) VALUES (zeroblob(32), 99, 1, 2)`)
		exec(t, s, `INSERT INTO blog_unlocks (token_hash, blog_id, created_at, expires_at) VALUES (zeroblob(32), 1, 1, 2)`)
		refused(t, `INSERT INTO blog_unlocks (token_hash, blog_id, created_at, expires_at) VALUES (zeroblob(32), 1, 3, 4)`)
	})

	t.Run("a post has one document for each audience", func(t *testing.T) {
		refused(t,
			`INSERT INTO search_docs (post_id, blog_id, audience, title, tags, body) VALUES (1, 1, 'reader', '', '', '')`,
			`INSERT INTO search_docs (post_id, blog_id, audience, title, tags, body) VALUES (99, 1, 'public', '', '', '')`,
			`INSERT INTO search_docs (post_id, blog_id, audience, title, tags, body) VALUES (1, 1, 'public', NULL, '', '')`)
		exec(t, s, `INSERT INTO search_docs (post_id, blog_id, audience, title, tags, body) VALUES (1, 1, 'public', '', '', '')`)
		exec(t, s, `INSERT INTO search_docs (post_id, blog_id, audience, title, tags, body) VALUES (1, 1, 'writer', '', '', '')`)
		refused(t, `INSERT INTO search_docs (post_id, blog_id, audience, title, tags, body) VALUES (1, 1, 'public', '', '', '')`)
	})

	t.Run("the search state is one row, at no version", func(t *testing.T) {
		ctx := t.Context()
		var tokenizer, text int
		if err := s.DB().QueryRowContext(ctx, `SELECT tokenizer_version, text_version FROM search_state WHERE id = 1`).
			Scan(&tokenizer, &text); err != nil {
			t.Fatal(err)
		}
		if tokenizer != 0 || text != 0 {
			t.Errorf("search_state = %d, %d; want 0, 0", tokenizer, text)
		}
		refused(t, `INSERT INTO search_state (id, tokenizer_version, text_version) VALUES (2, 0, 0)`)
	})

	t.Run("the reading pages' walks lead an index", func(t *testing.T) {
		for _, c := range []struct{ table, column string }{
			{"blogs", "visibility"},
			{"blog_unlocks", "blog_id"},
			{"blog_unlocks", "expires_at"},
			{"search_docs", "blog_id"},
			{"post_tags", "tag_key"},
			{"posts", "first_public_at"},
		} {
			if !leadingIndex(t, s, c.table, c.column) {
				t.Errorf("no index of %s starts with %s", c.table, c.column)
			}
		}
	})

	t.Run("a post sits in its blog's order by the writer's date, else its first public time", func(t *testing.T) {
		exec(t, s, `UPDATE posts SET state = 'published', first_public_at = 7 WHERE id = 1`)
		if n := countRows(t, s, `SELECT ordered_at FROM posts WHERE id = 1`); n != 7 {
			t.Errorf("ordered_at with no writer's date = %d, want 7", n)
		}
		exec(t, s, `UPDATE posts SET writer_date = 3 WHERE id = 1`)
		if n := countRows(t, s, `SELECT ordered_at FROM posts WHERE id = 1`); n != 3 {
			t.Errorf("ordered_at with a writer's date = %d, want 3", n)
		}
		refused(t, `UPDATE posts SET ordered_at = 9 WHERE id = 1`)
		var cols string
		if err := s.DB().QueryRowContext(t.Context(), `SELECT group_concat(name, ' ') FROM
			(SELECT name FROM pragma_index_info('posts_by_blog_order') ORDER BY seqno)`).Scan(&cols); err != nil {
			t.Fatal(err)
		}
		if cols != "blog_id kind state ordered_at id" {
			t.Errorf("the index that walks a blog's order holds %q, want blog_id kind state ordered_at id", cols)
		}
	})

	t.Run("a revision's render was drawn at its save until drawn again", func(t *testing.T) {
		mustInsert(t, s, "revisions", revisionRow(1, 1, "public"))
		if n := countRows(t, s, `SELECT rendered_at FROM revisions WHERE post_id = 1`); n != 0 {
			t.Errorf("rendered_at = %d, want 0", n)
		}
	})

	t.Run("deleting the blog deletes its unlocks and documents", func(t *testing.T) {
		exec(t, s, `DELETE FROM blogs WHERE id = 1`)
		for _, table := range []string{"blog_unlocks", "search_docs"} {
			if n := countRows(t, s, `SELECT count(*) FROM `+table); n != 0 {
				t.Errorf("%s holds %d rows of the deleted blog, want 0", table, n)
			}
		}
	})
}
