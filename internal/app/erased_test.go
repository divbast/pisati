// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"bytes"
	"crypto/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// TestErasedNotesLeaveNoBytes: an application's note is gone from the
// database file, and from a backup made afterwards, once its account is
// deleted or its application declined: the database overwrites what it
// deletes, so nothing of it is left in a free page, which a backup
// copies too.
func TestErasedNotesLeaveNoBytes(t *testing.T) {
	t.Parallel()
	w := newSignupWorld(t)
	w.mode(t, account.SignupApproval, account.InvitesByAdmins)
	declined := []byte("note of the declined applicant " + rand.Text())
	deleted := []byte("note of the deleted applicant " + rand.Text())
	quinn, value := w.signUp(t, form("quinn", string(declined), auth.Token{}))
	// An application waits once its account is set up.
	w.enrolFully(t, value)
	rae, _ := w.signUp(t, form("rae", string(deleted), auth.Token{}))
	// Both notes reach the file first, so that their bytes are there to
	// be overwritten.
	exec(t, w.s, `PRAGMA wal_checkpoint(TRUNCATE)`)
	dir := stateDirOf(t, w.s)
	if disk := fileBytes(t, dir); !bytes.Contains(disk, declined) || !bytes.Contains(disk, deleted) {
		t.Fatal("the notes are not in the database file before they are erased, so the test proves nothing")
	}

	if err := w.signups.Decline(t.Context(), app.ByOperator{}, quinn.Username); err != nil {
		t.Fatalf("Decline: %v", err)
	}
	if err := w.accounts.Delete(t.Context(), &app.DeleteByOperator{Username: rae.Username}); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	exec(t, w.s, `PRAGMA wal_checkpoint(TRUNCATE)`)
	wantNowhere(t, dir, "the notes once erased", declined, deleted)

	dir = t.TempDir()
	if err := w.s.Backup(t.Context(), filepath.Join(dir, "backup.db")); err != nil {
		t.Fatalf("Backup: %v", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := root.Close(); err != nil {
			t.Error(err)
		}
	}()
	b, err := root.ReadFile("backup.db")
	if err != nil {
		t.Fatal(err)
	}
	for _, note := range [][]byte{declined, deleted} {
		if bytes.Contains(b, note) {
			t.Errorf("the backup holds the note %q", note)
		}
	}
}

// postMarkers are the random markers of the posts a test erases, and of
// their blog: a working copy's text, a saved revision's, a working
// render's, a share link's digest, a tag's spelling, an old slug, and the
// blog's CSS.
type postMarkers struct {
	text, revision, render, share, tag, oldSlug, css []byte
}

// all returns every marker of m.
func (m postMarkers) all() [][]byte {
	return [][]byte{m.text, m.revision, m.render, m.share, m.tag, m.oldSlug, m.css}
}

// markedPost writes, in the blog id of bw, a draft whose saved revision,
// with a tag, working render and working copy each hold a marker of their
// own, with a share link; a published post whose old slug holds one; and
// gives the blog CSS that holds one. The working render is of an earlier
// working copy, kept as autosave leaves it. It returns the posts' public
// IDs and their markers.
func (w *shareWorld) markedPost(t *testing.T, bw blogWriter, id account.PublicID) ([]account.PublicID, postMarkers) {
	t.Helper()
	m := postMarkers{
		revision: []byte("revision-" + rand.Text()), render: []byte("render-" + rand.Text()),
		text: []byte("text-" + rand.Text()), css: []byte("css-" + rand.Text()), tag: []byte("Tag" + rand.Text()),
		oldSlug: []byte(strings.ToLower("slug" + rand.Text())),
	}
	if err := w.blogs.SaveCSS(t.Context(), w.sess(t, bw), id, `p::before { content: "`+string(m.css)+`" }`); err != nil {
		t.Fatalf("SaveCSS: %v", err)
	}
	p, res, err := created(w.posts.Create(t.Context(), w.sess(t, bw), id, newKey(t), text(string(m.revision)+" #"+string(m.tag)),
		app.HowSave))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	wantSaved(t, "Create", res, 1)
	w.saved(t, bw, p, 1, text(string(m.render)), app.HowAutosave)
	if _, err := w.posts.Preview(t.Context(), w.sess(t, bw), p); err != nil {
		t.Fatalf("Preview: %v", err)
	}
	w.saved(t, bw, p, 2, text(string(m.text)), app.HowAutosave)
	digest := w.share(t, bw, p).Token.Digest()
	m.share = digest[:]
	moved := text("A post that moved")
	moved.Slug = string(m.oldSlug)
	q, res, err := created(w.posts.Create(t.Context(), w.sess(t, bw), id, newKey(t), moved, app.HowPublish))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	wantSaved(t, "Create", res, 1)
	moved.Slug = "moved"
	w.saved(t, bw, q, 1, moved, app.HowPublish)
	return []account.PublicID{p, q}, m
}

// wantNotInBackup fails the test unless a backup of s, made now, holds
// none of secrets.
func wantNotInBackup(t *testing.T, w *shareWorld, what string, secrets ...[]byte) {
	t.Helper()
	dir := t.TempDir()
	if err := w.s.Backup(t.Context(), filepath.Join(dir, "backup.db")); err != nil {
		t.Fatalf("Backup: %v", err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := root.Close(); err != nil {
			t.Error(err)
		}
	}()
	b, err := root.ReadFile("backup.db")
	if err != nil {
		t.Fatal(err)
	}
	for i, secret := range secrets {
		if bytes.Contains(b, secret) {
			t.Errorf("%s: the backup holds secret number %d of %d", what, i+1, len(secrets))
		}
	}
}

// TestErasedPostsLeaveNoBytes: a post's text, its revision, its working
// render, its share link's digest, its tag, an old slug and its blog's
// CSS are gone from the
// database file, and from a backup made afterwards, once the post is
// deleted, once its blog is, and once its account is: the database
// overwrites what it deletes, the cascades' rows too.
func TestErasedPostsLeaveNoBytes(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newShareWorld(t)
	w.perAccount(t, "2")
	alice := w.writer(t, "alice", account.RoleUser)
	notes, err := w.blogs.Make(t.Context(), w.sess(t, alice), "notes")
	if err != nil {
		t.Fatalf("Make: %v", err)
	}
	bob := w.writer(t, "bob", account.RoleUser)
	marked, byPost := w.markedPost(t, alice, alice.blog.PublicID)
	// A post deletion leaves its blog's CSS: the blog deletion erases it.
	byPost.css = nil
	_, byBlog := w.markedPost(t, alice, notes.PublicID)
	_, byAccount := w.markedPost(t, bob, bob.blog.PublicID)
	exec(t, w.s, `PRAGMA wal_checkpoint(TRUNCATE)`)
	dir := stateDirOf(t, w.s)
	disk := fileBytes(t, dir)
	for _, m := range []postMarkers{byPost, byBlog, byAccount} {
		for i, marker := range m.all() {
			if marker != nil && !bytes.Contains(disk, marker) {
				t.Fatalf("marker number %d is not in the database file before it is erased, so the test proves nothing", i+1)
			}
		}
	}
	present := func(m postMarkers) [][]byte {
		return slices.DeleteFunc(m.all(), func(b []byte) bool { return b == nil })
	}

	for _, id := range marked {
		if err := w.posts.Delete(t.Context(), w.sess(t, alice), id); err != nil {
			t.Fatalf("Delete the post: %v", err)
		}
	}
	exec(t, w.s, `PRAGMA wal_checkpoint(TRUNCATE)`)
	wantNowhere(t, dir, "the post once deleted", present(byPost)...)
	wantNotInBackup(t, w, "the post once deleted", present(byPost)...)

	if err := w.blogs.Delete(t.Context(), w.sess(t, alice), notes.PublicID, "notes"); err != nil {
		t.Fatalf("Delete the blog: %v", err)
	}
	exec(t, w.s, `PRAGMA wal_checkpoint(TRUNCATE)`)
	wantNowhere(t, dir, "the blog once deleted", present(byBlog)...)
	wantNotInBackup(t, w, "the blog once deleted", present(byBlog)...)

	if err := w.accounts.Delete(t.Context(), &app.DeleteByOperator{Username: bob.acct.Username}); err != nil {
		t.Fatalf("Delete the account: %v", err)
	}
	exec(t, w.s, `PRAGMA wal_checkpoint(TRUNCATE)`)
	all := slices.Concat(present(byPost), present(byBlog), present(byAccount))
	wantNowhere(t, dir, "the account once deleted", all...)
	wantNotInBackup(t, w, "the account once deleted", all...)
}
