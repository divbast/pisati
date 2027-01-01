// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package store_test

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/store"
)

// The words of the document TestDeletedPostLeavesNoIndexBytes erases, each
// found nowhere else in the database: a Latin one, written with a capital
// in the title, a Persian one and one of three Han characters.
const (
	erasedLatin   = "Zyqjoxvukwaj"
	erasedPersian = "ژرفانشیب"
	erasedHan     = "鑻龘靐"
)

// erasedNeedles are the byte strings none of which may be left once the
// document is deleted: each word as written, the Latin word in lower case,
// which both indexes hold, and every run of three bytes of that, as the
// trigram index holds it and the words index may keep only part of a term
// after the term before it; and each Han character and pair of them, which
// the words index holds by themselves.
func erasedNeedles() [][]byte {
	lower := strings.ToLower(erasedLatin)
	needles := [][]byte{
		[]byte(erasedLatin), []byte(lower), []byte(erasedPersian), []byte(erasedHan),
		[]byte("鑻"), []byte("龘"), []byte("靐"), []byte("鑻龘"), []byte("龘靐"),
	}
	for i := range len(lower) - 2 {
		needles = append(needles, []byte(lower[i:i+3]))
	}
	return needles
}

// diskBytes returns the database file at path and its write-ahead log, if
// there is one, as one run of bytes.
func diskBytes(t *testing.T, path string) []byte {
	t.Helper()
	all := readFile(t, path)
	wal, err := fs.ReadFile(os.DirFS(filepath.Dir(path)), filepath.Base(path)+"-wal")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return append(all, wal...)
}

// backupBytes returns a backup of s, made now.
func backupBytes(t *testing.T, s *store.Store) []byte {
	t.Helper()
	dest := filepath.Join(t.TempDir(), "backup.db")
	if err := s.Backup(t.Context(), dest); err != nil {
		t.Fatalf("Backup: %v", err)
	}
	return readFile(t, dest)
}

// TestDeletedPostLeavesNoIndexBytes: once a post is deleted, no byte of its
// search document's words is left in the database file, its write-ahead
// log or a backup made afterwards: not in search_docs, and not in either
// full-text index, which remove a deleted document's entries at once.
func TestDeletedPostLeavesNoIndexBytes(t *testing.T) {
	t.Parallel()
	path := dbPath(t)
	s := migratedStore(t, path)
	needles := erasedNeedles()
	exec(t, s, `PRAGMA wal_checkpoint(TRUNCATE)`)
	before := diskBytes(t, path)
	for _, n := range needles {
		if bytes.Contains(before, n) {
			t.Fatalf("the database holds %q before the document is written, so the test proves nothing", n)
		}
	}

	addAuthor(t, s, 1, 1, "public")
	mustInsert(t, s, "posts", postRow(1, 1, "erased"))
	addDoc(t, s, 1, 1, "public", erasedLatin, erasedPersian, erasedHan)
	for _, q := range []struct{ table, match string }{
		{"search_words", `"` + erasedLatin + `"`},
		{"search_words", `"` + erasedPersian + `"`},
		{"search_words", `"` + erasedHan + `"`},
		{"search_trigram", `"` + strings.ToLower(erasedLatin)[2:7] + `"`},
		{"search_trigram", `"` + erasedHan + `"`},
	} {
		if n := countRows(t, s, `SELECT count(*) FROM `+q.table+` WHERE `+q.table+` MATCH ?`, q.match); n != 1 {
			t.Fatalf("%s MATCH %s: %d rows, want the document", q.table, q.match, n)
		}
	}
	exec(t, s, `PRAGMA wal_checkpoint(TRUNCATE)`)
	if disk := diskBytes(t, path); !bytes.Contains(disk, []byte(strings.ToLower(erasedLatin))) {
		t.Fatal("the index's words are not in the database file before the post is deleted, so the test proves nothing")
	}

	exec(t, s, `DELETE FROM posts WHERE id = 1`)
	exec(t, s, `PRAGMA wal_checkpoint(TRUNCATE)`)
	if n := countRows(t, s, `SELECT count(*) FROM search_docs`); n != 0 {
		t.Fatalf("%d documents are left, want none", n)
	}
	for where, b := range map[string][]byte{"the database file": diskBytes(t, path), "a backup": backupBytes(t, s)} {
		for _, n := range needles {
			if bytes.Contains(b, n) {
				t.Errorf("%s holds %q once the post is deleted", where, n)
			}
		}
	}
}

// outboxMarker is the text of the post TestDeletedPostLeavesNoOutboxBytes
// puts in an activity's body, found nowhere else in the database.
const outboxMarker = "Qwvzkjhxmpfa tells of a thing nobody else wrote"

// TestDeletedPostLeavesNoOutboxBytes: once a post is deleted, the body of
// the activity that was to send it is in no byte of the database file, its
// write-ahead log or a backup made afterwards; the activity that tells of
// the deletion stays, and holds no text of the post.
func TestDeletedPostLeavesNoOutboxBytes(t *testing.T) {
	t.Parallel()
	path := dbPath(t)
	s := migratedStore(t, path)
	needle := []byte(outboxMarker)
	exec(t, s, `PRAGMA wal_checkpoint(TRUNCATE)`)
	if bytes.Contains(diskBytes(t, path), needle) {
		t.Fatal("the database holds the text before the activity is written, so the test proves nothing")
	}

	addAuthor(t, s, 1, 1, "public")
	mustInsert(t, s, "posts", postRow(1, 1, "erased"))
	mustInsert(t, s, "local_actors", row{"id": 1, "public_id": "blog-blog1", "blog_id": 1, "made_at": 1})
	mustInsert(t, s, "outbox", row{"id": 1, "actor_id": 1, "kind": "create", "post_id": 1, "number": 1, "created_at": 1, "body": []byte(outboxMarker)})
	exec(t, s, `PRAGMA wal_checkpoint(TRUNCATE)`)
	if !bytes.Contains(diskBytes(t, path), needle) {
		t.Fatal("the body is not in the database file before the post is deleted, so the test proves nothing")
	}
	mustInsert(t, s, "outbox", row{
		"id": 2, "actor_id": 1, "kind": "delete", "object_iri": "https://site.example/users/blog-blog1/posts/erased/1", "created_at": 2,
	})

	exec(t, s, `DELETE FROM posts WHERE id = 1`)
	exec(t, s, `PRAGMA wal_checkpoint(TRUNCATE)`)
	if n := countRows(t, s, `SELECT count(*) FROM outbox WHERE kind = 'create'`); n != 0 {
		t.Fatalf("%d activities of the post are left, want none", n)
	}
	if n := countRows(t, s, `SELECT count(*) FROM outbox WHERE kind = 'delete' AND body IS NULL`); n != 1 {
		t.Fatalf("%d activities of the deletion, with no body, are left, want 1", n)
	}
	for where, b := range map[string][]byte{"the database file": diskBytes(t, path), "a backup": backupBytes(t, s)} {
		if bytes.Contains(b, needle) {
			t.Errorf("%s holds the post's text once the post is deleted", where)
		}
	}
}

// subscriberMarker stands for a subscriber's sealed address in
// TestDeletedSubscriberLeavesNoBytes, found nowhere else in the database.
const subscriberMarker = "Vbqzxkwjhyp sealed address of one subscriber"

// TestDeletedSubscriberLeavesNoBytes: once a subscriber is deleted, as
// unsubscribing deletes one, neither its sealed address nor its keyed
// hash is in any byte of the database file, its write-ahead log or a
// backup made afterwards.
func TestDeletedSubscriberLeavesNoBytes(t *testing.T) {
	t.Parallel()
	path := dbPath(t)
	s := migratedStore(t, path)
	address := []byte(subscriberMarker)
	lookup := bytes.Repeat([]byte("Lk"), 16)
	exec(t, s, `PRAGMA wal_checkpoint(TRUNCATE)`)
	before := diskBytes(t, path)
	for _, n := range [][]byte{address, lookup} {
		if bytes.Contains(before, n) {
			t.Fatalf("the database holds %q before the subscriber is written, so the test proves nothing", n)
		}
	}

	addAuthor(t, s, 1, 1, "public")
	mustInsert(t, s, "subscribers", row{
		"id": 1, "public_id": "s1", "blog_id": 1, "address": address, "lookup": lookup, "created_at": 1,
		"confirmed_at": 2, "nonce": bytes.Repeat([]byte{7}, 16),
	})
	exec(t, s, `PRAGMA wal_checkpoint(TRUNCATE)`)
	if disk := diskBytes(t, path); !bytes.Contains(disk, address) || !bytes.Contains(disk, lookup) {
		t.Fatal("the subscriber is not in the database file before it is deleted, so the test proves nothing")
	}

	exec(t, s, `DELETE FROM subscribers WHERE id = 1`)
	exec(t, s, `PRAGMA wal_checkpoint(TRUNCATE)`)
	for where, b := range map[string][]byte{"the database file": diskBytes(t, path), "a backup": backupBytes(t, s)} {
		if bytes.Contains(b, address) {
			t.Errorf("%s holds the subscriber's address once it is deleted", where)
		}
		if bytes.Contains(b, lookup) {
			t.Errorf("%s holds the subscriber's keyed hash once it is deleted", where)
		}
	}
}

// addressMarkers stand for the sealed addresses mail keeps of one account,
// each found nowhere else in the database, with the keyed hashes it looks
// them up by.
var addressMarkers = map[string][]byte{
	"the account's address":       []byte("Wqzxhjvkdpa sealed address of the account"),
	"the address it changed to":   []byte("Ksnwbqzmvyt sealed new address of a change"),
	"the address it changed from": []byte("Pzjfhgxkqwe sealed old address of a change"),
	"a subscriber's address":      []byte("Mvhbzqkxwjd sealed address of a subscriber"),
	"a reply-to address":          []byte("Jxkqzwvhbpm sealed reply-to address of a blog"),
	"the account's lookup":        bytes.Repeat([]byte("Aq"), 16),
	"the change's lookup":         bytes.Repeat([]byte("Bq"), 16),
	"the subscriber's lookup":     bytes.Repeat([]byte("Cq"), 16),
}

// TestErasureLeavesNoAddressBytes: once an account is deleted, none of the
// addresses mail sealed for it or its blogs, and no keyed hash it looks
// them up by, is in any byte of the database file, its write-ahead log or
// a backup made afterwards: the account's address, both addresses of a
// change of it, the address of a subscriber of its blog, the blog's
// reply-to address.
func TestErasureLeavesNoAddressBytes(t *testing.T) {
	t.Parallel()
	path := dbPath(t)
	s := migratedStore(t, path)
	exec(t, s, `PRAGMA wal_checkpoint(TRUNCATE)`)
	before := diskBytes(t, path)
	for what, marker := range addressMarkers {
		if bytes.Contains(before, marker) {
			t.Fatalf("the database holds %s before it is written, so the test proves nothing", what)
		}
	}

	addAuthor(t, s, 1, 1, "public")
	mustInsert(t, s, "account_addresses", row{
		"user_id": 1, "address": addressMarkers["the account's address"], "lookup": addressMarkers["the account's lookup"],
		"confirmed_at": 1,
	})
	mustInsert(t, s, "address_changes", row{
		"public_id": "c1", "user_id": 1, "kind": "change", "new_address": addressMarkers["the address it changed to"],
		"new_lookup": addressMarkers["the change's lookup"], "old_address": addressMarkers["the address it changed from"],
		"created_at": 1, "confirm_by": 2, "report_by": 3, "confirmed_at": 2,
	})
	mustInsert(t, s, "subscribers", row{
		"id": 1, "public_id": "s1", "blog_id": 1, "address": addressMarkers["a subscriber's address"],
		"lookup": addressMarkers["the subscriber's lookup"], "created_at": 1, "confirmed_at": 2,
		"nonce": bytes.Repeat([]byte{7}, 16),
	})
	mustInsert(t, s, "blog_reply_to", row{"blog_id": 1, "address": addressMarkers["a reply-to address"], "confirmed_at": 1})
	exec(t, s, `PRAGMA wal_checkpoint(TRUNCATE)`)
	disk := diskBytes(t, path)
	for what, marker := range addressMarkers {
		if !bytes.Contains(disk, marker) {
			t.Fatalf("%s is not in the database file before the account is deleted, so the test proves nothing", what)
		}
	}

	exec(t, s, `DELETE FROM users WHERE id = 1`)
	exec(t, s, `PRAGMA wal_checkpoint(TRUNCATE)`)
	for _, table := range []string{"account_addresses", "address_changes", "subscribers", "blog_reply_to"} {
		if n := countRows(t, s, `SELECT count(*) FROM `+table); n != 0 {
			t.Errorf("%s holds %d rows once the account is deleted, want none", table, n)
		}
	}
	for where, b := range map[string][]byte{"the database file": diskBytes(t, path), "a backup": backupBytes(t, s)} {
		for what, marker := range addressMarkers {
			if bytes.Contains(b, marker) {
				t.Errorf("%s holds %s once the account is deleted", where, what)
			}
		}
	}
}
