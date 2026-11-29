// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"bytes"
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/auth"
)

// TestErasedNotesLeaveNoBytes: an application's note is gone from the
// database file, and from a backup made afterwards, once its account is
// deleted or its application declined: the database overwrites what it
// deletes, so nothing of it is left in a free page, which a backup
// copies too.
func TestErasedNotesLeaveNoBytes(t *testing.T) {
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

	if err := w.signups.Decline(t.Context(), app.ActorOperatorCLI, quinn.Username); err != nil {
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
