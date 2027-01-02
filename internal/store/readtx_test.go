// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package store_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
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
	t.Parallel()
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
		if _, err := q.SetSiteSettings(t.Context(), storedb.SetSiteSettingsParams{SignupMode: "open", InviteMakers: "admins", ChangedAt: 1}); err == nil {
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

// sqlcArg matches sqlc's macros for a query's parameters; a slice's
// stands for one value, as a slice of one is bound.
var sqlcArg = regexp.MustCompile(`sqlc\.(?:n?arg|slice)\(\w+\)`)

// sqlcEmbed matches sqlc's macro for every column of a table, by its
// alias, which SQLite reads as the alias's star.
var sqlcEmbed = regexp.MustCompile(`sqlc\.embed\((\w+)\)`)

// inviteQueries returns each query of queries/invites.sql, by its name,
// as SQLite runs it: its comments dropped, and each of sqlc's macros a ?.
func inviteQueries(t *testing.T) map[string]string {
	t.Helper()
	return queriesIn(t, "invites.sql")
}

// queriesIn returns each query the file path of the queries names, by
// its name, as inviteQueries does invites.sql's.
func queriesIn(t *testing.T, path string) map[string]string {
	t.Helper()
	b, err := fs.ReadFile(os.DirFS("queries"), path)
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
		query := sqlcEmbed.ReplaceAllString(strings.Join(lines, ""), "$1.*")
		out[text[m[2]:m[3]]] = sqlcArg.ReplaceAllString(query, "?")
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
	t.Parallel()
	s := migratedStore(t, filepath.Join(t.TempDir(), "pisati.db"))
	wantPlans(t, s, "invites.sql", inviteQueries(t), map[string]string{
		"ListInvitesOf":  "SEARCH i USING INDEX invites_by_maker (maker_id=? AND rowid<?)",
		"ShownInvitesOf": "SEARCH i USING INDEX invites_by_maker (maker_id=?)",
		"LiveInvitesOf":  "SEARCH invites USING INDEX invites_by_maker (maker_id=?)",
		// One row by its unique public ID, the maker then checked on it.
		"InviteOf":       "SEARCH invites USING INDEX sqlite_autoindex_invites_1 (public_id=?)",
		"ListAllInvites": "SEARCH i USING INTEGER PRIMARY KEY (rowid<?)",
		"AnyInviteOf":    "SEARCH invites USING INDEX sqlite_autoindex_invites_1 (public_id=?)",
	})
}

// TestPasskeyQueryPlans: each query that reads an account's passkeys
// searches them by their account's index, passkeys_by_user, so
// that it reads the account's own rows alone; the one that finds a
// credential's account searches the credential ID's unique index; those
// that change one passkey search its public ID's unique index or its key;
// and none scans the table.
func TestPasskeyQueryPlans(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, filepath.Join(t.TempDir(), "pisati.db"))
	wantPlans(t, s, "passkeys.sql", queriesIn(t, "passkeys.sql"), map[string]string{
		"UserPasskeys":  "INDEX passkeys_by_user (user_id=?)",
		"ListPasskeys":  "INDEX passkeys_by_user (user_id=?)",
		"PasskeyOwner":  "SEARCH passkeys USING INDEX sqlite_autoindex_passkeys_2 (credential_id=?)",
		"RenamePasskey": "SEARCH passkeys USING INDEX sqlite_autoindex_passkeys_1 (public_id=?)",
		"DeletePasskey": "SEARCH passkeys USING INDEX sqlite_autoindex_passkeys_1 (public_id=?)",
		"UsePasskey":    "SEARCH passkeys USING INTEGER PRIMARY KEY (rowid=?)",
		"UserHandle":    "SEARCH users USING INTEGER PRIMARY KEY (rowid=?)",
	})
}

// TestExportQueryPlans: the export reads an account's open invites by
// their maker's index, its link to the provider by the link's unique key
// of account and issuer, and its note by its row, and none scans a table.
func TestExportQueryPlans(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, filepath.Join(t.TempDir(), "pisati.db"))
	wantPlans(t, s, "export.sql", queriesIn(t, "export.sql"), map[string]string{
		"ApplicationNote":  "SEARCH users USING INTEGER PRIMARY KEY (rowid=?)",
		"OpenInvitesOf":    "SEARCH invites USING INDEX invites_by_maker (maker_id=?)",
		"ProviderLinkedAt": "(user_id=? AND issuer=?)",
		"SubscriptionsOf":  "USING INDEX subscribers_by_user (user_id=?)",
	})
}

// TestSecurityLogQueryPlans: the sweep finds the accounts with an event
// past the retention through the index of the events' times, and each
// one's oldest event through the index of its chain, so that neither
// reads every account nor every event; and the chain's queries read an
// account's events by that index.
func TestSecurityLogQueryPlans(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, filepath.Join(t.TempDir(), "pisati.db"))
	wantPlans(t, s, "security.sql", queriesIn(t, "security.sql"), map[string]string{
		"SweepableAccounts": "SEARCH old USING INDEX security_events_by_time (at<?); CORRELATED SCALAR SUBQUERY 1; " +
			"SEARCH first USING COVERING INDEX sqlite_autoindex_security_events_1 (user_id=?)",
		"SweepableSecurityEvents":   "SEARCH old USING INDEX sqlite_autoindex_security_events_1 (user_id=? AND seq<?)",
		"ChainSecurityEvents":       "SEARCH security_events USING INDEX sqlite_autoindex_security_events_1 (user_id=? AND seq>?)",
		"DeleteSweptSecurityEvents": "SEARCH security_events USING COVERING INDEX sqlite_autoindex_security_events_1 (user_id=? AND seq<?)",
		"SecurityLogHead":           "SEARCH users USING INTEGER PRIMARY KEY (rowid=?)",
	})
}

// wantPlans fails the test unless the plan of each query of queries, from
// file, that want names holds the step want gives it, and no plan scans a
// table.
// planOf returns the steps of the plan SQLite makes for query, named
// name.
func planOf(t *testing.T, s *store.Store, name, query string) []string {
	t.Helper()
	// A NULL for each parameter: the plan is made before any is bound.
	args := make([]any, strings.Count(query, "?"))
	rows, err := s.DB().QueryContext(t.Context(), "EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Errorf("EXPLAIN QUERY PLAN of %s: %v", name, err)
		return nil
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
	return plan
}

func wantPlans(t *testing.T, s *store.Store, file string, queries map[string]string, want map[string]string) {
	t.Helper()
	for name, index := range want {
		query, ok := queries[name]
		if !ok {
			t.Errorf("%s has no query %s", file, name)
			continue
		}
		plan := planOf(t, s, name, query)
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
