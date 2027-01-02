// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package store_test

import (
	"database/sql"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/admin"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// TestAdminSchema: the security log and the mail take the kinds the admin
// panel writes, and no other; each blog starts in normal standing and each
// account with new blogs allowed and the daily email on; a report's
// state and closing time agree, and it goes with its blog; the history
// takes exactly the kinds the panel records, and outlives what it names;
// and each child's foreign key leads an index.
func TestAdminSchema(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, dbPath(t))
	for id, name := range map[int64]string{1: "alice", 2: "bob", 3: "cat"} {
		if err := insertUser(t, s, id, name, "admin"); err != nil {
			t.Fatal(err)
		}
	}
	mustInsert(t, s, "blogs", blogRow(1, 1, "notes"))
	mustInsert(t, s, "posts", postRow(1, 1, "first"))
	mustInsert(t, s, "posts", postRow(2, 1, "second"))

	t.Run("the log and the mail take the panel's kinds, and no other", func(t *testing.T) {
		exec(t, s, `INSERT INTO security_events (user_id, seq, prev_mac, mac, kind, actor, at)
			VALUES (1, 1, zeroblob(32), zeroblob(32), 'new-blogs-allowed', 'admin', 20)`)
		for _, kind := range []string{"blog-standing", "admin-digest"} {
			exec(t, s, `INSERT INTO mail_outbox (kind, user_id, created_at, cutoff_at, next_at) VALUES (?, 1, 1, 9, 2)`, kind)
		}
		refusedBy(t, s,
			`INSERT INTO security_events (user_id, seq, prev_mac, mac, kind, actor, at)
				VALUES (1, 2, zeroblob(32), zeroblob(32), 'signed-in', 'robot', 20)`,
			`INSERT INTO mail_outbox (kind, user_id, created_at, cutoff_at, next_at) VALUES ('digest', 1, 1, 9, 2)`)
	})

	t.Run("a blog starts in normal standing, which is one of three", func(t *testing.T) {
		if got := schemaRows(t, s, `SELECT standing || '|' || standing_reason || '|' || quote(standing_at)
			FROM blogs WHERE id = 1`); !slices.Equal(got, []string{"normal||NULL"}) {
			t.Errorf("a blog's standing = %q, want normal, no reason, no time", got)
		}
		exec(t, s, `UPDATE blogs SET standing = 'hidden', standing_reason = 'r', standing_at = 5 WHERE id = 1`)
		exec(t, s, `UPDATE blogs SET standing = 'suspended' WHERE id = 1`)
		refusedBy(t, s, `UPDATE blogs SET standing = 'gone' WHERE id = 1`,
			`UPDATE blogs SET standing_reason = NULL WHERE id = 1`)
		exec(t, s, `UPDATE blogs SET standing = 'normal' WHERE id = 1`)
	})

	t.Run("an account starts with new blogs allowed and the daily email on", func(t *testing.T) {
		if got := schemaRows(t, s, `SELECT blogs_held || '|' || digest_on || '|' || quote(digest_at)
			FROM users WHERE id = 1`); !slices.Equal(got, []string{"0|1|NULL"}) {
			t.Errorf("an account's holds = %q, want 0, 1, no time", got)
		}
		refusedBy(t, s, `UPDATE users SET blogs_held = 2 WHERE id = 1`, `UPDATE users SET digest_on = 2 WHERE id = 1`)
	})

	t.Run("a report is open, or closed at a time, and goes with its blog", func(t *testing.T) {
		report := func(id int64, over row) row {
			return row{
				"id": id, "public_id": "r" + strconv.FormatInt(id, 10), "blog_id": 1, "host": "social.example",
				"comment": "spam", "made_at": 1,
			}.with(over)
		}
		mustInsert(t, s, "fed_reports", report(1, nil))
		mustInsert(t, s, "fed_reports", report(2, row{"state": "closed", "closed_at": 3, "closed_by": 3}))
		for name, r := range map[string]row{
			"open with a closing time": report(9, row{"closed_at": 3}),
			"closed with no time":      report(9, row{"state": "closed"}),
			"another state":            report(9, row{"state": "pending"}),
			"a taken public ID":        report(9, row{"public_id": "r1"}),
			"a missing blog":           report(9, row{"blog_id": 99}),
		} {
			if err := insertRow(t, s, "fed_reports", r); err == nil {
				t.Errorf("a report %s was stored", name)
			}
		}
		mustInsert(t, s, "fed_report_posts", row{"report_id": 1, "post_id": 1})
		mustInsert(t, s, "fed_report_posts", row{"report_id": 1, "post_id": 2})
		refusedBy(t, s, `INSERT INTO fed_report_posts (report_id, post_id) VALUES (1, 1)`)
		exec(t, s, `DELETE FROM posts WHERE id = 2`)
		if n := countRows(t, s, `SELECT count(*) FROM fed_report_posts`); n != 1 {
			t.Errorf("%d posts named after one was deleted, want 1", n)
		}
		exec(t, s, `DELETE FROM users WHERE id = 3`)
		if n := countRows(t, s, `SELECT count(*) FROM fed_reports WHERE id = 2 AND closed_by IS NULL`); n != 1 {
			t.Error("a report closed by a deleted account still names it")
		}
	})

	t.Run("the history takes exactly the kinds the panel records", func(t *testing.T) {
		// Kind's constants run from 1 with no gap; the cap stops the loop
		// should String ever spell every value.
		var want []string
		for k := admin.Kind(1); k < 100; k++ {
			spelt := k.String()
			if spelt == "" {
				break
			}
			if back, ok := admin.ParseKind(spelt); !ok || back != k {
				t.Fatalf("admin.Kind %d spells %q, which parses as %d, %t", k, spelt, back, ok)
			}
			want = append(want, spelt)
		}
		got := checkList(t, s, "admin_history", "kind")
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("admin_history's kinds:\n%q\nwant admin.Kind's\n%q", got, want)
		}
	})

	t.Run("a history entry outlives what it names", func(t *testing.T) {
		entry := func(over row) row {
			return row{
				"at": 1, "by_kind": "admin", "by_user": 2, "by_public": "public-bob", "kind": "blog-standing",
				"target_kind": "blog", "target_user": 1, "target_blog": 1, "target_public": "blog-notes",
				"target_name": "notes",
			}.with(over)
		}
		mustInsert(t, s, "admin_history", entry(nil))
		mustInsert(t, s, "admin_history", entry(row{"by_kind": "operator-cli", "by_user": nil, "target_kind": "setting"}))
		for name, r := range map[string]row{
			"by another":       entry(row{"by_kind": "robot"}),
			"of another kind":  entry(row{"kind": "blog-hidden"}),
			"on another thing": entry(row{"target_kind": "post"}),
		} {
			if err := insertRow(t, s, "admin_history", r); err == nil {
				t.Errorf("an entry %s was stored", name)
			}
		}
		exec(t, s, `DELETE FROM blogs WHERE id = 1`)
		exec(t, s, `DELETE FROM users WHERE id IN (1, 2)`)
		if got := schemaRows(t, s, `SELECT quote(by_user) || quote(target_user) || quote(target_blog) || target_public
			FROM admin_history ORDER BY id LIMIT 1`); !slices.Equal(got, []string{"NULLNULLNULLblog-notes"}) {
			t.Errorf("the entry after its account and blog went = %q, want their public ID alone", got)
		}
		if n := countRows(t, s, `SELECT count(*) FROM fed_reports`); n != 0 {
			t.Errorf("%d reports of a deleted blog are left", n)
		}
	})

	t.Run("the site's pages are About and Privacy", func(t *testing.T) {
		page := func(which string) row {
			return renderColumns().with(row{
				"which": which, "markdown": "x", "version": 1, "stamp": "1:owner:off:none", "updated_at": 1,
			})
		}
		mustInsert(t, s, "site_pages", page("about"))
		mustInsert(t, s, "site_pages", page("privacy"))
		if err := insertRow(t, s, "site_pages", page("contact")); err == nil {
			t.Error("a site page other than about and privacy was stored")
		}
	})

	t.Run("each child's foreign key leads an index", func(t *testing.T) {
		for _, c := range []struct{ table, column string }{
			{"fed_reports", "blog_id"},
			{"fed_reports", "closed_by"},
			{"fed_report_posts", "post_id"},
			{"admin_history", "by_user"},
			{"admin_history", "target_user"},
			{"admin_history", "target_blog"},
			{"site_pages", "updated_by"},
		} {
			if !leadingIndex(t, s, c.table, c.column) {
				t.Errorf("no index of %s starts with %s", c.table, c.column)
			}
		}
	})
}

// checkList returns the spellings the CHECK of table's column lists, as
// in column IN ('a', 'b'), read from the table's SQL.
func checkList(t *testing.T, s *store.Store, table, column string) []string {
	t.Helper()
	sqls := schemaRows(t, s, `SELECT sql FROM sqlite_schema WHERE type = 'table' AND name = '`+table+`'`)
	if len(sqls) != 1 {
		t.Fatalf("no table %s", table)
	}
	m := regexp.MustCompile(`CHECK \(` + column + ` IN \(([^)]*)\)\)`).FindStringSubmatch(sqls[0])
	if m == nil {
		t.Fatalf("%s's %s has no CHECK listing its spellings", table, column)
	}
	var out []string
	for v := range strings.SplitSeq(m[1], ",") {
		out = append(out, strings.Trim(strings.TrimSpace(v), "'"))
	}
	return out
}

// TestClaimDigestRechecksRole: the daily email is claimed only for an
// account that is still an active owner or admin, so that one demoted or
// turned off after the sweep found it due is sent none.
func TestClaimDigestRechecksRole(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, dbPath(t))
	for id, role := range map[int64]string{1: "owner", 2: "admin", 3: "user", 4: "admin"} {
		if err := insertUser(t, s, id, "u"+strconv.FormatInt(id, 10), role); err != nil {
			t.Fatal(err)
		}
	}
	exec(t, s, `UPDATE users SET state = 'disabled' WHERE id = 4`)
	q := storedb.New(s.DB())
	for id, want := range map[int64]int64{1: 1, 2: 1, 3: 0, 4: 0} {
		n, err := q.ClaimDigest(t.Context(), storedb.ClaimDigestParams{SentAt: sql.NullInt64{Int64: 5, Valid: true}, ID: id})
		if err != nil || n != want {
			t.Errorf("ClaimDigest(%d) = %d, %v; want %d", id, n, err, want)
		}
	}
}
