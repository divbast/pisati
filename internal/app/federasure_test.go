// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
)

// diskOf returns the bytes of the database file of w's store and of its
// write-ahead log, after a checkpoint, and of a backup made now.
func (w *delivWorld) diskOf(t *testing.T) (disk, backup []byte) {
	t.Helper()
	exec(t, w.s, `PRAGMA wal_checkpoint(TRUNCATE)`)
	var path string
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT file FROM pragma_database_list WHERE name = 'main'`).Scan(&path); err != nil {
		t.Fatal(err)
	}
	disk = readUnder(t, path)
	if _, err := os.Stat(path + "-wal"); err == nil {
		disk = append(disk, readUnder(t, path+"-wal")...)
	} else if !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "backup.db")
	if err := w.s.Backup(t.Context(), dest); err != nil {
		t.Fatalf("Backup: %v", err)
	}
	return disk, readUnder(t, dest)
}

// readUnder returns the file at path, which must be there, read through
// its directory.
func readUnder(t *testing.T, path string) []byte {
	t.Helper()
	dir, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := dir.Close(); err != nil {
			t.Error(err)
		}
	}()
	b, err := dir.ReadFile(filepath.Base(path))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestAccountDeletionLeavesNoFederationBytes: once an account is deleted
// and its actor's Delete is delivered, the database file, its
// write-ahead log and a backup made then hold none of what federation
// stored of its blog: the IRIs and handles of its followers, of the
// accounts that liked or boosted its post and of those it blocked, the
// addresses of their activities, the inboxes the Delete was to reach, nor
// either half of the actor's key. The actor's public ID and when it left
// stay, which its address needs to answer as gone.
func TestAccountDeletionLeavesNoFederationBytes(t *testing.T) {
	t.Parallel()
	w := newDelivWorld(t)
	w.rig(t, nil, "remote.example", "other.example")
	bob := w.verse.Account("remote.example", "bob")
	bobRow := w.remote(t, bob, ownInbox)
	w.follow(t, bobRow)
	carol := w.verse.Account("other.example", "carol")
	react(t, w.s, w.postID, w.remote(t, carol, ownInbox))
	const mallory = "https://remote.example/users/mallory"
	exec(t, w.s, `INSERT INTO blog_blocks (public_id, blog_id, actor_iri, handle, created_at) VALUES (?, ?, ?, '@mallory@remote.example', 1)`,
		newPublicID(t).String(), int64(w.ann.blog.ID), mallory)
	// A follower the blog blocked and one it removed earlier: cached, and
	// named by no row.
	blocked := w.verse.Account("remote.example", "blocked")
	w.remote(t, blocked, ownInbox)
	former := w.verse.Account("other.example", "former")
	w.remote(t, former, ownInbox)
	// An account another writer's blog still has as a follower.
	zed := w.blogOf(t, "zed", "blog")
	kept := w.verse.Account("other.example", "kept")
	exec(t, w.s, `INSERT INTO followers (public_id, blog_id, actor_id, follow_iri, created_at) VALUES (?, ?, ?, ?, 1)`,
		newPublicID(t).String(), int64(zed.blog.ID), w.remote(t, kept, ownInbox), "https://other.example/follows/kept")
	w.knownKey(t, w.ann.blog.ID)

	var followIRI, reactionIRI, publicKey string
	var sealed []byte
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT follow_iri FROM followers`).Scan(&followIRI); err != nil {
		t.Fatal(err)
	}
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT activity_iri FROM reactions WHERE kind = 'like'`).Scan(&reactionIRI); err != nil {
		t.Fatal(err)
	}
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT public_key, private_key FROM local_actors WHERE blog_id = ?`,
		int64(w.ann.blog.ID)).Scan(&publicKey, &sealed); err != nil {
		t.Fatal(err)
	}
	needles := map[string][]byte{
		"a follower's address": []byte(bob.ID()), "a follower's handle": []byte(bob.Handle()),
		"a follower's inbox": []byte(bob.Inbox()),
		"a liker's address":  []byte(carol.ID()), "a liker's handle": []byte(carol.Handle()),
		"a blocked follower's address": []byte(blocked.ID()), "a blocked follower's handle": []byte(blocked.Handle()),
		"a removed follower's address": []byte(former.ID()), "a removed follower's handle": []byte(former.Handle()),
		"a follow's address": []byte(followIRI), "a like's address": []byte(reactionIRI),
		"a blocked account's address": []byte(mallory), "a blocked account's handle": []byte("@mallory@remote.example"),
		"the public key": []byte(publicKey[len("-----BEGIN PUBLIC KEY-----\n"):][:60]), "the sealed private key": sealed,
	}
	before, _ := w.diskOf(t)
	for what, n := range needles {
		if !bytes.Contains(before, n) {
			t.Fatalf("the database does not hold %s before the deletion, so the test proves nothing", what)
		}
	}

	if err := w.accounts.Delete(t.Context(), &app.DeleteByOperator{Username: w.ann.acct.Username}); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	rows := w.outbox(t)
	if len(rows) != 1 || rows[0].kind != "actor-delete" || rows[0].recipients != 1 {
		t.Fatalf("the outbox holds %+v, want the actor's Delete to its one follower", rows)
	}
	for _, d := range w.fanOut(t, rows[0].id) {
		if err := w.try(t, d, 1, 16); err != nil {
			t.Fatalf("deliver: %v", err)
		}
	}
	if got := w.posts(bob.Inbox()); len(got) != 1 {
		t.Fatalf("the follower got %d deliveries, want the actor's Delete", len(got))
	}
	for table, n := range map[string]int{
		"outbox": w.count(t, `SELECT count(*) FROM outbox`), "outbox_inboxes": w.count(t, `SELECT count(*) FROM outbox_inboxes`),
		"followers": w.count(t, `SELECT count(*) FROM followers WHERE blog_id = ?`, int64(w.ann.blog.ID)), "blog_blocks": w.count(t, `SELECT count(*) FROM blog_blocks`),
		"reactions": w.count(t, `SELECT count(*) FROM reactions`),
	} {
		if n != 0 {
			t.Errorf("%s holds %d rows once the Delete is delivered, want none", table, n)
		}
	}

	if n := w.count(t, `SELECT count(*) FROM remote_actors WHERE iri = ?`, kept.ID()); n != 1 {
		t.Errorf("the account another blog still has as a follower has %d rows, want it kept", n)
	}
	if n := w.count(t, `SELECT count(*) FROM remote_actors`); n != 1 {
		t.Errorf("remote_actors holds %d rows once the account is deleted, want the kept one alone", n)
	}
	disk, backup := w.diskOf(t)
	for where, b := range map[string][]byte{"the database file": disk, "a backup": backup} {
		for what, n := range needles {
			if bytes.Contains(b, n) {
				t.Errorf("%s holds %s once the account is deleted and its Delete delivered", where, what)
			}
		}
		if !bytes.Contains(b, []byte(w.ann.blog.PublicID.String())) {
			t.Errorf("%s no longer holds the departed actor's public ID, which its address needs", where)
		}
	}
	row, ok := w.actorRowOf(t, w.ann.blog.PublicID)
	if !ok || row.blog.Valid || !row.departed.Valid || row.pub.Valid || row.priv != nil {
		t.Errorf("the actor is %+v (%v), want its public ID and when it left alone", row, ok)
	}
}

// TestBlogDeletionKeepsAccountsOtherRowsName: deleting a blog deletes the
// accounts of other servers that only it named, and keeps those that
// another follow, like or boost still names.
func TestBlogDeletionKeepsAccountsOtherRowsName(t *testing.T) {
	t.Parallel()
	w := newDelivWorld(t)
	w.rig(t, nil, "remote.example", "other.example")
	other := w.secondBlog(t, w.ann, "anntwo", "UTC")
	both := w.verse.Account("remote.example", "both")
	bothRow := w.remote(t, both, ownInbox)
	w.follow(t, bothRow)
	alone := w.verse.Account("other.example", "alone")
	aloneRow := w.remote(t, alone, ownInbox)
	liker := w.verse.Account("other.example", "liker")
	likerRow := w.remote(t, liker, ownInbox)
	react(t, w.s, w.postID, likerRow)
	for _, actor := range []int64{bothRow, aloneRow} {
		exec(t, w.s, `INSERT INTO followers (public_id, blog_id, actor_id, follow_iri, created_at) VALUES (?, ?, ?, ?, 1)`,
			newPublicID(t).String(), int64(other.ID), actor, "https://remote.example/follows/"+newPublicID(t).String())
	}
	if err := w.blogs.Delete(t.Context(), w.sess(t, w.ann), other.PublicID, "anntwo"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	for who, c := range map[string]struct {
		iri  string
		want int
	}{
		"a follower of both blogs": {both.ID(), 1}, "a follower of the deleted blog alone": {alone.ID(), 0},
		"a liker of the other blog's post": {liker.ID(), 1},
	} {
		if n := w.count(t, `SELECT count(*) FROM remote_actors WHERE iri = ?`, c.iri); n != c.want {
			t.Errorf("%s: %d rows of remote_actors, want %d", who, n, c.want)
		}
	}
}
