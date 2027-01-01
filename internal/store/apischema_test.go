// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package store_test

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// TestAPISchema: the API's migration keeps every row of the two tables it
// makes again, with their indexes, and their checks take the spellings it
// adds; the site's API switch starts on; a token's checks hold; and a
// token goes with its account, a limited token's blogs with the token and
// with the blog, and each child's foreign key leads an index.
func TestAPISchema(t *testing.T) {
	t.Parallel()
	path := dbPath(t)
	lock := lockOn(t, filepath.Dir(path))
	old := openStore(t, path, store.WithMigrations(migrationsBefore(t, "00009")))
	if _, to, err := old.Migrate(t.Context(), lock); err != nil || to != 8 {
		t.Fatalf("Migrate to stage 7a's schema = %d, %v; want 8", to, err)
	}
	if err := insertUser(t, old, 1, "alice", "user"); err != nil {
		t.Fatal(err)
	}
	mustInsert(t, old, "blogs", blogRow(1, 1, "notes"))
	for seq, kind := range []string{"account-created", "new-blogs-allowed"} {
		exec(t, old, `INSERT INTO security_events (user_id, seq, prev_mac, mac, kind, actor, detail, at)
			VALUES (1, ?, zeroblob(32), randomblob(32), ?, 'admin', 'x', ?)`, seq+1, kind, 10+seq)
	}
	exec(t, old, `INSERT INTO mail_outbox (kind, user_id, created_at, cutoff_at, next_at) VALUES ('admin-digest', 1, 1, 9, 2)`)
	tables := []string{"security_events", "mail_outbox"}
	want := map[string][]string{}
	for _, table := range tables {
		want[table] = slices.Concat(tableRows(t, old, table), tableIndexes(t, old, table))
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}

	s := openStore(t, path)
	if from, to, err := s.Migrate(t.Context(), lock); err != nil || from != 8 || to != newestVersion {
		t.Fatalf("Migrate = %d, %d, %v; want 8, %d, nil", from, to, err, newestVersion)
	}
	for _, table := range tables {
		if got := slices.Concat(tableRows(t, s, table), tableIndexes(t, s, table)); !slices.Equal(got, want[table]) {
			t.Errorf("%s after the migration:\n%q\nwant\n%q", table, got, want[table])
		}
	}

	t.Run("the log and the mail take the new kinds, and no other", func(t *testing.T) {
		for i, kind := range []string{"token-made", "token-revoked", "tokens-ended", "token-refused"} {
			exec(t, s, `INSERT INTO security_events (user_id, seq, prev_mac, mac, kind, actor, at)
				VALUES (1, ?, zeroblob(32), zeroblob(32), ?, 'account', 20)`, 3+i, kind)
		}
		exec(t, s, `INSERT INTO mail_outbox (kind, user_id, created_at, cutoff_at, next_at) VALUES ('token-made', 1, 1, 9, 2)`)
		refusedBy(t, s,
			`INSERT INTO security_events (user_id, seq, prev_mac, mac, kind, actor, at)
				VALUES (1, 9, zeroblob(32), zeroblob(32), 'token-used', 'account', 20)`,
			`INSERT INTO mail_outbox (kind, user_id, created_at, cutoff_at, next_at) VALUES ('token-used', 1, 1, 9, 2)`)
	})

	t.Run("the site's API switch starts on, and is 0 or 1", func(t *testing.T) {
		if got := schemaRows(t, s, `SELECT api FROM site_settings WHERE id = 1`); !slices.Equal(got, []string{"1"}) {
			t.Errorf("the API switch = %q, want 1", got)
		}
		exec(t, s, `UPDATE site_settings SET api = 0`)
		refusedBy(t, s, `UPDATE site_settings SET api = 2`)
	})

	token := func(id int64, over row) row {
		r := row{
			"id": id, "public_id": "tok-" + strconv.FormatInt(id, 10), "user_id": 1, "name": "n", "digest": tokenHash("t" + strconv.FormatInt(id, 10)),
			"may_read": 1, "may_create": 0, "may_update": 0, "may_delete": 0, "all_blogs": 1, "created_at": 10, "expires_at": 20,
		}
		maps.Copy(r, over)
		return r
	}
	t.Run("a token's checks hold", func(t *testing.T) {
		mustInsert(t, s, "api_tokens", token(1, nil))
		for name, bad := range map[string]row{
			"a digest that is not 32 bytes":  {"digest": []byte("short")},
			"a digest twice":                 {"digest": tokenHash("t1")},
			"a public ID twice":              {"public_id": "tok-1"},
			"no scope":                       {"may_read": 0},
			"a scope other than 0 or 1":      {"may_create": 2},
			"an all_blogs other than 0 or 1": {"all_blogs": 2},
			"an expiry not after its making": {"expires_at": 10},
			"an end with no reason":          {"ended_at": 15},
			"a reason with no end":           {"ended_why": "revoked"},
			"a reason outside the set":       {"ended_at": 15, "ended_why": "expired"},
			"an account that does not exist": {"user_id": 99},
		} {
			if err := insertRow(t, s, "api_tokens", token(2, bad)); err == nil {
				t.Errorf("%s: stored", name)
			}
		}
		for _, why := range []string{"revoked", "reset"} {
			mustInsert(t, s, "api_tokens", token(int64(len(why)), row{"ended_at": 15, "ended_why": why}))
		}
	})

	t.Run("a token goes with its account, and its blogs with the token and the blog", func(t *testing.T) {
		if err := insertUser(t, s, 2, "bob", "user"); err != nil {
			t.Fatal(err)
		}
		mustInsert(t, s, "blogs", blogRow(2, 2, "bobs"))
		mustInsert(t, s, "blogs", blogRow(3, 2, "more"))
		mustInsert(t, s, "api_tokens", token(20, row{"user_id": 2, "all_blogs": 0}))
		mustInsert(t, s, "api_tokens", token(21, row{"user_id": 2, "all_blogs": 0}))
		for _, c := range [][2]int64{{20, 2}, {20, 3}, {21, 2}} {
			mustInsert(t, s, "api_token_blogs", row{"token_id": c[0], "blog_id": c[1]})
		}
		if err := insertRow(t, s, "api_token_blogs", row{"token_id": 20, "blog_id": 2}); err == nil {
			t.Error("a blog was listed twice for a token")
		}
		if err := insertRow(t, s, "api_token_blogs", row{"token_id": 20, "blog_id": 99}); err == nil {
			t.Error("a blog that does not exist was listed for a token")
		}
		count := func(where string) int {
			return countRows(t, s, `SELECT count(*) FROM api_token_blogs WHERE `+where)
		}
		exec(t, s, `DELETE FROM blogs WHERE id = 3`)
		if n := count(`blog_id = 3`); n != 0 {
			t.Errorf("a deleted blog is on %d tokens, want 0", n)
		}
		exec(t, s, `DELETE FROM api_tokens WHERE id = 21`)
		if n := count(`token_id = 21`); n != 0 {
			t.Errorf("a deleted token has %d blogs, want 0", n)
		}
		if n := count(`token_id = 20`); n != 1 {
			t.Errorf("another token has %d blogs, want 1", n)
		}
		exec(t, s, `DELETE FROM users WHERE id = 2`)
		if n := countRows(t, s, `SELECT count(*) FROM api_tokens WHERE user_id = 2`) + count(`1`); n != 0 {
			t.Errorf("a deleted account has %d tokens and listed blogs, want 0", n)
		}
		if n := countRows(t, s, `SELECT count(*) FROM api_tokens WHERE user_id = 1`); n != 3 {
			t.Errorf("another account has %d tokens, want 3", n)
		}
	})

	t.Run("each child's foreign key leads an index", func(t *testing.T) {
		for _, c := range []struct{ table, column string }{
			{"api_tokens", "user_id"},
			{"api_token_blogs", "token_id"},
			{"api_token_blogs", "blog_id"},
		} {
			if !leadingIndex(t, s, c.table, c.column) {
				t.Errorf("no index of %s starts with %s", c.table, c.column)
			}
		}
	})
}

// TestTokenQueries: a token is found by its digest alone, with its
// account's role and state and the site's switch; the use and the refusal
// of a token are written once in a bound; a token is revoked only by its
// account, the tokens of an account end together, the live ones are
// counted, and the sweep deletes what ended or expired before its
// cut-off.
func TestTokenQueries(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, dbPath(t))
	for id, name := range map[int64]string{1: "alice", 2: "bob"} {
		if err := insertUser(t, s, id, name, "user"); err != nil {
			t.Fatal(err)
		}
		mustInsert(t, s, "blogs", blogRow(id, id, name))
	}
	k := tokenQueries{s: s, q: s.Queries()}
	k.first, k.second, k.other = k.mint(t, 1, "first", 100, 1000), k.mint(t, 1, "second", 200, 2000), k.mint(t, 2, "other", 300, 3000)
	if err := k.q.InsertTokenBlog(t.Context(), storedb.InsertTokenBlogParams{TokenID: k.first, BlogID: 1}); err != nil {
		t.Fatal(err)
	}
	t.Run("a token is read by its digest, with its account and the site's switch", k.byDigest)
	t.Run("a use and a refusal are written once in a bound", k.usedAndRefused)
	t.Run("a token ends once, by its own account, and the live ones are counted", k.ending)
	t.Run("the sweep deletes what ended or expired before its cut-off", k.sweep)
}

// tokenQueries is the store of TestTokenQueries and the IDs of its three
// tokens: two of alice's, and one of bob's.
type tokenQueries struct {
	s                    *store.Store
	q                    *storedb.Queries
	first, second, other int64
}

func digestOf(name string) []byte {
	d := sha256.Sum256([]byte(name))
	return d[:]
}

// mint makes a token of user, named name, that may read and delete, of
// no blog but those given later, and returns its ID.
func (k *tokenQueries) mint(t *testing.T, user int64, name string, created, expires int64) int64 {
	t.Helper()
	id, err := k.q.InsertToken(t.Context(), storedb.InsertTokenParams{
		PublicID: "pub-" + name, UserID: user, Name: name, Digest: digestOf(name), MayRead: 1, MayDelete: 1,
		AllBlogs: 0, CreatedAt: created, ExpiresAt: expires,
	})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (k *tokenQueries) byDigest(t *testing.T) {
	got, err := k.q.TokenByDigest(t.Context(), digestOf("first"))
	if err != nil || got.ID != k.first || got.UserID != 1 || got.UserRole != "user" || got.UserState != "active" ||
		got.SiteAPI != 1 || got.MayRead != 1 || got.MayCreate != 0 || got.EndedAt.Valid {
		t.Errorf("TokenByDigest = %+v, %v; want the first token of an active account, the switch on", got, err)
	}
	exec(t, k.s, `UPDATE site_settings SET api = 0`)
	if got, err := k.q.TokenByDigest(t.Context(), digestOf("first")); err != nil || got.SiteAPI != 0 {
		t.Errorf("TokenByDigest with the switch off = %+v, %v; want the switch 0", got, err)
	}
	if _, err := k.q.TokenByDigest(t.Context(), digestOf("none")); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("TokenByDigest of an unknown digest: %v, want no row", err)
	}
	if blogs, err := k.q.TokenBlogs(t.Context(), k.first); err != nil || len(blogs) != 1 || blogs[0].ID != 1 {
		t.Errorf("TokenBlogs = %v, %v; want the blog 1", blogs, err)
	}
}

func (k *tokenQueries) usedAndRefused(t *testing.T) {
	last := func() string {
		return schemaRows(t, k.s, `SELECT quote(last_used_at) || quote(refused_logged_at) FROM api_tokens WHERE id = 1`)[0]
	}
	touch := func(now, bound int64) {
		if err := k.q.TouchToken(t.Context(), storedb.TouchTokenParams{Now: now, ID: k.first, Bound: bound}); err != nil {
			t.Fatal(err)
		}
	}
	refuse := func(now, bound int64) int64 {
		n, err := k.q.MarkTokenRefused(t.Context(), storedb.MarkTokenRefusedParams{Now: now, ID: k.first, Bound: bound})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	touch(500, 400)
	touch(600, 400)
	if got := last(); got != "500NULL" {
		t.Errorf("a use inside the bound moved the last use: %s, want 500NULL", got)
	}
	touch(700, 550)
	if got := last(); got != "700NULL" {
		t.Errorf("a use past the bound did not move the last use: %s, want 700NULL", got)
	}
	if n := refuse(800, 700); n != 1 {
		t.Errorf("the first refusal changed %d tokens, want 1", n)
	}
	if n := refuse(900, 700); n != 0 {
		t.Errorf("a refusal inside the bound changed %d tokens, want 0", n)
	}
	if n := refuse(1000, 850); n != 1 {
		t.Errorf("a refusal past the bound changed %d tokens, want 1", n)
	}
}

func (k *tokenQueries) ending(t *testing.T) {
	live := func(user, now int64) int64 {
		n, err := k.q.CountLiveTokens(t.Context(), storedb.CountLiveTokensParams{UserID: user, Now: now})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := live(1, 150); n != 2 {
		t.Errorf("live tokens at 150 = %d, want 2", n)
	}
	if n := live(1, 1000); n != 1 {
		t.Errorf("live tokens at 1000 (the first expires then) = %d, want 1", n)
	}
	revoke := func(public string, user int64) int64 {
		n, err := k.q.RevokeToken(t.Context(), storedb.RevokeTokenParams{Now: 1100, PublicID: public, UserID: user})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := revoke("pub-second", 2); n != 0 {
		t.Errorf("another account revoked %d tokens, want 0", n)
	}
	if n := revoke("pub-second", 1); n != 1 {
		t.Errorf("revoking a token ended %d, want 1", n)
	}
	if n := revoke("pub-second", 1); n != 0 {
		t.Errorf("revoking an ended token ended %d, want 0", n)
	}
	if got := schemaRows(t, k.s, `SELECT ended_at || ended_why FROM api_tokens WHERE id = 2`); !slices.Equal(got, []string{"1100revoked"}) {
		t.Errorf("the revoked token = %q, want 1100revoked", got)
	}
	if n := live(1, 150); n != 1 {
		t.Errorf("live tokens after a revocation = %d, want 1", n)
	}
	ended, err := k.q.EndTokensOfUser(t.Context(), storedb.EndTokensOfUserParams{Now: 900, Why: "reset", UserID: 1})
	if err != nil || ended != 1 {
		t.Errorf("EndTokensOfUser = %d, %v; want 1, the one not yet ended", ended, err)
	}
	if got := schemaRows(t, k.s, `SELECT ended_at || ended_why FROM api_tokens WHERE id = 1`); !slices.Equal(got, []string{"900reset"}) {
		t.Errorf("the reset token = %q, want 900reset", got)
	}
	if n := live(2, 150); n != 1 {
		t.Errorf("another account's live tokens = %d, want 1", n)
	}
	list, err := k.q.TokensOfUser(t.Context(), 1)
	if err != nil || len(list) != 2 || list[0].ID != k.second || list[1].ID != k.first {
		t.Errorf("TokensOfUser = %+v, %v; want the second token, then the first", list, err)
	}
}

func (k *tokenQueries) sweep(t *testing.T) {
	// first ended at 900 (it expires at 1000), second ended at 1100 (it expires at 2000),
	// other expires at 3000.
	for _, c := range []struct{ cutoff, deleted int64 }{{899, 0}, {901, 1}, {1100, 0}, {1150, 1}, {2999, 0}, {3001, 1}} {
		if n, err := k.q.SweepTokens(t.Context(), c.cutoff); err != nil || n != c.deleted {
			t.Errorf("SweepTokens(%d) = %d, %v; want %d", c.cutoff, n, err, c.deleted)
		}
	}
	if n := countRows(t, k.s, `SELECT count(*) FROM api_tokens`); n != 0 {
		t.Errorf("%d tokens remain, want 0", n)
	}
}
