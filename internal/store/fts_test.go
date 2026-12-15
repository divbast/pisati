// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package store_test

import (
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"

	"github.com/divbast/pisati/internal/store"
	"github.com/divbast/pisati/internal/store/storedb"
)

// addAuthor stores an active account with the ID user and a blog of it
// with the ID blog and the visibility visibility.
func addAuthor(t *testing.T, s *store.Store, user, blog int64, visibility string) {
	t.Helper()
	if err := insertUser(t, s, user, fmt.Sprintf("user%d", user), "user"); err != nil {
		t.Fatal(err)
	}
	over := row{"visibility": visibility}
	if visibility == "password" {
		over["password_hash"] = "hash"
	}
	mustInsert(t, s, "blogs", blogRow(blog, user, fmt.Sprintf("blog%d", blog)).with(over))
}

// addDoc stores the search document of the post post, in the blog blog,
// for audience, and returns its ID.
func addDoc(t *testing.T, s *store.Store, post, blog int64, audience, title, tags, body string) int64 {
	t.Helper()
	var id int64
	if err := s.DB().QueryRowContext(t.Context(), `INSERT INTO search_docs (post_id, blog_id, audience, title, tags, body)
		VALUES (?, ?, ?, ?, ?, ?) RETURNING id`, post, blog, audience, title, tags, body).Scan(&id); err != nil {
		t.Fatalf("a search document: %v", err)
	}
	return id
}

// matchCount returns how many documents of the index table match match.
func matchCount(t *testing.T, s *store.Store, table, match string) int {
	t.Helper()
	return countRows(t, s, `SELECT count(*) FROM `+table+` WHERE `+table+` MATCH ?`, match)
}

// searchIndexes are the two full-text indexes over search_docs.
var searchIndexes = []string{"search_words", "search_trigram"}

// wantIntegrity fails the test unless FTS5's integrity check finds each
// index in step with search_docs: rank 1 has it compare the index with
// the content table too.
func wantIntegrity(t *testing.T, s *store.Store, when string) {
	t.Helper()
	for _, table := range searchIndexes {
		if _, err := s.DB().ExecContext(t.Context(), `INSERT INTO `+table+` (`+table+`, rank) VALUES ('integrity-check', 1)`); err != nil {
			t.Errorf("%s: the integrity check of %s: %v", when, table, err)
		}
	}
}

// TestFTS5OnEveryConnection: every connection of the pool can search,
// as many as it opens at once, and so can a backup's copy and a database
// restored from it, each opened as Pisati opens its own.
func TestFTS5OnEveryConnection(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, dbPath(t))
	addAuthor(t, s, 1, 1, "public")
	mustInsert(t, s, "posts", postRow(1, 1, "p1"))
	addDoc(t, s, 1, 1, "public", "Every connection", "", "searches")

	n := s.DB().Stats().MaxOpenConnections
	if n < 2 {
		t.Fatalf("the pool opens at most %d connections, want a bound above 1", n)
	}
	ctx := t.Context()
	var held, done sync.WaitGroup
	held.Add(n)
	errs := make([]error, n)
	for i := range n {
		done.Go(func() {
			conn, err := s.DB().Conn(ctx)
			held.Done()
			if err != nil {
				errs[i] = err
				return
			}
			// Every connection is held at once, so no two goroutines
			// search on one.
			held.Wait()
			for _, table := range searchIndexes {
				var got int
				switch err := conn.QueryRowContext(ctx, `SELECT count(*) FROM `+table+` WHERE `+table+` MATCH '"searches"'`).
					Scan(&got); {
				case err != nil:
					errs[i] = errors.Join(errs[i], fmt.Errorf("%s: %w", table, err))
				case got != 1:
					errs[i] = errors.Join(errs[i], fmt.Errorf("%s: %d documents match, want 1", table, got))
				}
			}
			errs[i] = errors.Join(errs[i], conn.Close())
		})
	}
	done.Wait()
	if err := errors.Join(errs...); err != nil {
		t.Errorf("a MATCH on each of %d connections: %v", n, err)
	}

	backup := filepath.Join(t.TempDir(), "backup.db")
	if err := s.Backup(ctx, backup); err != nil {
		t.Fatalf("Backup: %v", err)
	}
	copied := openStore(t, backup)
	for _, table := range searchIndexes {
		if got := matchCount(t, copied, table, `"searches"`); got != 1 {
			t.Errorf("the backup's %s: %d documents match, want 1", table, got)
		}
	}

	state := t.TempDir()
	if err := store.Restore(ctx, backup, lockOn(t, state)); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	restored := openStore(t, store.DatabasePath(stateDir(t, state)))
	for _, table := range searchIndexes {
		if got := matchCount(t, restored, table, `"searches"`); got != 1 {
			t.Errorf("the restored %s: %d documents match, want 1", table, got)
		}
	}
}

// TestTriggersKeepBothIndexesInStep: a document written, rewritten and
// deleted through the queries is found, found by its new words alone, and
// found no more, in both indexes, which stay in step with search_docs.
func TestTriggersKeepBothIndexesInStep(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, dbPath(t))
	addAuthor(t, s, 1, 1, "public")
	mustInsert(t, s, "posts", postRow(1, 1, "p1"))
	q := s.Queries()
	ctx := t.Context()
	doc := storedb.UpsertSearchDocParams{
		PostID: 1, BlogID: 1, Audience: "public", Title: "Harbour lights", Tags: "evening", Body: "lanterns",
	}
	wantFound := func(when string, words map[string]int) {
		t.Helper()
		for word, want := range words {
			for _, table := range searchIndexes {
				if got := matchCount(t, s, table, `"`+word+`"`); got != want {
					t.Errorf("%s: %s finds %s in %d documents, want %d", when, table, word, got, want)
				}
			}
		}
		wantIntegrity(t, s, when)
	}

	if err := q.UpsertSearchDoc(ctx, doc); err != nil {
		t.Fatalf("UpsertSearchDoc: %v", err)
	}
	wantFound("written", map[string]int{"harbour": 1, "evening": 1, "lanterns": 1, "meadow": 0})

	doc.Title, doc.Body = "Meadow lights", "fireflies"
	if err := q.UpsertSearchDoc(ctx, doc); err != nil {
		t.Fatalf("UpsertSearchDoc: %v", err)
	}
	if n := countRows(t, s, `SELECT count(*) FROM search_docs`); n != 1 {
		t.Errorf("rewritten: %d documents, want the one", n)
	}
	wantFound("rewritten", map[string]int{"harbour": 0, "lanterns": 0, "meadow": 1, "fireflies": 1, "evening": 1})

	if err := q.DeleteSearchDoc(ctx, storedb.DeleteSearchDocParams{PostID: 1, Audience: "public"}); err != nil {
		t.Fatalf("DeleteSearchDoc: %v", err)
	}
	wantFound("deleted", map[string]int{"meadow": 0, "fireflies": 0, "evening": 0})
}

// TestAccountDeleteEmptiesTheIndexes: deleting an account, in one
// statement, deletes its documents through the cascade, and the triggers
// remove them from both indexes; another account's stay.
func TestAccountDeleteEmptiesTheIndexes(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, dbPath(t))
	addAuthor(t, s, 1, 1, "public")
	addAuthor(t, s, 2, 2, "private")
	mustInsert(t, s, "posts", postRow(1, 1, "p1"))
	mustInsert(t, s, "posts", postRow(2, 2, "p2"))
	addDoc(t, s, 1, 1, "public", "Quarry", "stone", "granite")
	addDoc(t, s, 1, 1, "writer", "Quarry draft", "stone", "granite")
	addDoc(t, s, 2, 2, "writer", "Orchard", "", "granite")

	exec(t, s, `DELETE FROM users WHERE id = 1`)
	if n := countRows(t, s, `SELECT count(*) FROM search_docs WHERE post_id = 1`); n != 0 {
		t.Errorf("%d documents of the deleted account are left, want none", n)
	}
	for _, table := range searchIndexes {
		for word, want := range map[string]int{"quarry": 0, "stone": 0, "granite": 1, "orchard": 1} {
			if got := matchCount(t, s, table, `"`+word+`"`); got != want {
				t.Errorf("%s finds %s in %d documents, want %d", table, word, got, want)
			}
		}
	}
	wantIntegrity(t, s, "once the account is deleted")
}

// TestSecureDeleteIsOn: both indexes remove a deleted document's entries
// at once, as their secure-delete setting says.
func TestSecureDeleteIsOn(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, dbPath(t))
	for _, table := range searchIndexes {
		if n := countRows(t, s, `SELECT count(*) FROM `+table+`_config WHERE k = 'secure-delete' AND v = 1`); n != 1 {
			t.Errorf("%s has secure-delete set to 1 in %d rows, want 1", table, n)
		}
	}
}
