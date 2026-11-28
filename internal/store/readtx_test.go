// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package store_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/divbast/pisati/internal/store/storedb"
)

// accountsIn returns how many accounts q reads.
func accountsIn(t *testing.T, q *storedb.Queries) int {
	t.Helper()
	rows, err := q.ListAccounts(t.Context(), storedb.ListAccountsParams{After: "", Batch: 100})
	if err != nil {
		t.Fatalf("ListAccounts: %v", err)
	}
	return len(rows)
}

// TestInReadTxReadsOneSnapshot: every read InReadTx's Queries make sees
// the database as it was at the first, whatever another connection
// writes meanwhile, and they write nothing.
func TestInReadTxReadsOneSnapshot(t *testing.T) {
	s := migratedStore(t, filepath.Join(t.TempDir(), "pisati.db"))
	add := func(name string) {
		t.Helper()
		if _, err := s.DB().ExecContext(t.Context(), `INSERT INTO users (public_id, username, role, state, origin,
			webauthn_handle, created_at) VALUES (?, ?, 'user', 'active', 'cli', ?, 1)`, name+"-id", name, []byte(name)); err != nil {
			t.Fatal(err)
		}
	}
	add("first")
	var before, after int
	err := s.InReadTx(t.Context(), func(q *storedb.Queries) error {
		before = accountsIn(t, q)
		add("second")
		after = accountsIn(t, q)
		if _, err := q.SetSiteSettings(t.Context(), storedb.SetSiteSettingsParams{SignupMode: "open", InviteMakers: "admins"}); err == nil {
			t.Error("a read transaction wrote the site's settings")
		}
		return nil
	})
	if err != nil {
		t.Fatalf("InReadTx: %v", err)
	}
	if before != 1 || after != 1 {
		t.Errorf("the reads saw %d, then %d accounts; want 1 both times, as at the first", before, after)
	}
	if n := accountsIn(t, s.Queries()); n != 2 {
		t.Errorf("after the transaction, %d accounts; want 2", n)
	}
}

// namedQuery matches a query of a queries file: its name, and its text,
// up to the next query or the file's closing comment.
var namedQuery = regexp.MustCompile(`(?s)-- name: (\w+) :\w+\n(.*?)(?:\n-- name:|\n-- The licence closes)`)

// sqlcArg matches sqlc's macros for a query's parameters.
var sqlcArg = regexp.MustCompile(`sqlc\.n?arg\(\w+\)`)

// inviteQueries returns each query of queries/invites.sql, by its name,
// as SQLite runs it: its comments dropped, and each of sqlc's macros a ?.
func inviteQueries(t *testing.T) map[string]string {
	t.Helper()
	b, err := os.ReadFile("queries/invites.sql")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	text := string(b)
	for {
		m := namedQuery.FindStringSubmatchIndex(text)
		if m == nil {
			return out
		}
		var lines []string
		for line := range strings.Lines(text[m[4]:m[5]]) {
			if !strings.HasPrefix(strings.TrimSpace(line), "--") {
				lines = append(lines, line)
			}
		}
		out[text[m[2]:m[3]]] = sqlcArg.ReplaceAllString(strings.Join(lines, ""), "?")
		text = text[m[5]:]
	}
}

// TestInviteQueryPlans: each query that lists or counts an account's
// invites searches them by their maker's index, invites_by_maker, so that
// it reads the account's own rows alone however many invites there are;
// the one that finds an account's invite by its public ID, and the
// operator's, search by the public ID's unique index or by the key; and
// none scans the table.
func TestInviteQueryPlans(t *testing.T) {
	s := migratedStore(t, filepath.Join(t.TempDir(), "pisati.db"))
	queries := inviteQueries(t)
	for name, index := range map[string]string{
		"ListInvitesOf":  "SEARCH i USING INDEX invites_by_maker (maker_id=? AND rowid<?)",
		"ShownInvitesOf": "SEARCH i USING INDEX invites_by_maker (maker_id=?)",
		"LiveInvitesOf":  "SEARCH invites USING INDEX invites_by_maker (maker_id=?)",
		// One row by its unique public ID, the maker then checked on it.
		"InviteOf":       "SEARCH invites USING INDEX sqlite_autoindex_invites_1 (public_id=?)",
		"ListAllInvites": "SEARCH i USING INTEGER PRIMARY KEY (rowid<?)",
		"AnyInviteOf":    "SEARCH invites USING INDEX sqlite_autoindex_invites_1 (public_id=?)",
	} {
		query, ok := queries[name]
		if !ok {
			t.Errorf("invites.sql has no query %s", name)
			continue
		}
		// A NULL for each parameter: the plan is made before any is bound.
		args := make([]any, strings.Count(query, "?"))
		rows, err := s.DB().QueryContext(t.Context(), "EXPLAIN QUERY PLAN "+query, args...)
		if err != nil {
			t.Errorf("EXPLAIN QUERY PLAN of %s: %v", name, err)
			continue
		}
		var plan []string
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatal(err)
			}
			plan = append(plan, detail)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if err := rows.Close(); err != nil {
			t.Fatal(err)
		}
		joined := strings.Join(plan, "; ")
		if !strings.Contains(joined, index) {
			t.Errorf("%s's plan is %q, want it to search %s", name, joined, index)
		}
		for _, step := range plan {
			if strings.HasPrefix(step, "SCAN") {
				t.Errorf("%s's plan scans: %q", name, joined)
			}
		}
	}
}
