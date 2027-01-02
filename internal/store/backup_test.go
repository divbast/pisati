// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package store_test

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

func TestBackupRoundTrip(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, dbPath(t))
	ctx := t.Context()
	insertSession(t, s, "committed", 42)
	// Named as a state directory's database, so that it can be migrated
	// under that directory's lock.
	dest := store.DatabasePath(stateDir(t, t.TempDir()))

	// A transaction open while the backup runs: the backup neither waits
	// for it nor holds what it has not committed.
	inTx, backedUp := make(chan struct{}), make(chan struct{})
	txErr := make(chan error, 1)
	go func() {
		txErr <- s.InTx(ctx, func(q *storedb.Queries) error {
			if err := q.InsertSession(ctx, newSession("uncommitted", 1)); err != nil {
				close(inTx)
				return err
			}
			close(inTx)
			<-backedUp
			return nil
		})
	}()
	select {
	case <-inTx:
	case err := <-txErr:
		t.Fatalf("InTx ended before the backup: %v", err)
	}
	err := s.Backup(ctx, dest)
	close(backedUp)
	if err := errors.Join(err, <-txErr); err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(dest)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Errorf("backup mode = %v, want -rw-------", mode)
	}
	if got := listDir(t, filepath.Dir(dest)); !slices.Equal(got, []string{"pisati.db"}) {
		t.Errorf("backup directory = %v, want the one file", got)
	}
	b := openStore(t, dest)
	if from, to, err := migrate(t, b, dest); err != nil || from != newestVersion || to != newestVersion {
		t.Errorf("Migrate on the backup = %d, %d, %v; want the schema at %d", from, to, err, newestVersion)
	}
	got, err := b.Queries().GetSession(ctx, storedb.GetSessionParams{IDHash: sessionID("committed")})
	if err != nil {
		t.Fatalf("the backup lacks the committed session: %v", err)
	}
	if got.LastSeenAt != 42 {
		t.Errorf("backed-up session last_seen_at = %d, want 42", got.LastSeenAt)
	}
	if hasSession(t, b, "uncommitted") {
		t.Error("the backup holds a session committed after it began")
	}
}

func TestBackupRefusesExisting(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, dbPath(t))
	// A write-ahead log left without its database counts as well: SQLite
	// would read it as the new copy's own.
	for _, existing := range []string{"backup.db", "backup.db-wal"} {
		t.Run(existing, func(t *testing.T) {
			dir := t.TempDir()
			dest := filepath.Join(dir, "backup.db")
			keep := []byte("an earlier backup")
			if err := os.WriteFile(filepath.Join(dir, existing), keep, 0o600); err != nil {
				t.Fatal(err)
			}

			err := s.Backup(t.Context(), dest)
			if !errors.Is(err, fs.ErrExist) {
				t.Fatalf("Backup beside an existing %s: %v, want fs.ErrExist", existing, err)
			}
			if got := listDir(t, dir); !slices.Equal(got, []string{existing}) {
				t.Errorf("directory after the refused backup = %v, want only %s", got, existing)
			}
			got, err := fs.ReadFile(os.DirFS(dir), existing)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, keep) {
				t.Error("Backup changed the file it refused")
			}
		})
	}
}

// TestBackupRefusesUncheckableSidecar: a file beside the copy whose
// presence Pisati cannot check is refused, and said to be unknown, not to
// exist. A name of 250 bytes is one the system takes, while its rollback
// journal's, 258 bytes, is too long to look up.
func TestBackupRefusesUncheckableSidecar(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, dbPath(t))
	dir := t.TempDir()
	name := strings.Repeat("b", 250)
	err := s.Backup(t.Context(), filepath.Join(dir, name))
	if !errors.Is(err, syscall.ENAMETOOLONG) || errors.Is(err, fs.ErrExist) {
		t.Fatalf("Backup to a name whose journal's is too long: %v, want ENAMETOOLONG and not fs.ErrExist", err)
	}
	journal := filepath.Join(dir, name+"-journal")
	if want := "Pisati cannot tell whether the file " + journal + " is there"; !strings.Contains(err.Error(), want) {
		t.Errorf("error %q does not say %q", err, want)
	}
	if got := listDir(t, dir); len(got) != 0 {
		t.Errorf("directory after the refused backup = %v, want it empty", got)
	}
}

// backup writes a copy of s to name in a new directory, and returns its
// path.
func backup(t *testing.T, s *store.Store, name string) string {
	t.Helper()
	dest := filepath.Join(t.TempDir(), name)
	if err := s.Backup(t.Context(), dest); err != nil {
		t.Fatalf("Backup(%s): %v", dest, err)
	}
	return dest
}

func TestBackupTracked(t *testing.T) {
	t.Parallel()
	f := newBackupTracked(t)
	t.Run("made first, and the finished copy removed", f.madeFirst)
	t.Run("removed from the directory it was made in", f.removedFromOwnDirectory)
	t.Run("removed before it is made: nothing is made", f.removedBeforeMade)
	t.Run("refused: an earlier file at dest stays", f.refusedExistingFile)
	t.Run("stopped before it is made: nothing is made", f.stoppedBeforeMade)
	t.Run("failed once made: the copy goes", f.failedAfterMade)
}

// backupTracked is what the cases of TestBackupTracked share.
type backupTracked struct {
	s *store.Store
}

// newBackupTracked makes the fixture of TestBackupTracked.
func newBackupTracked(t *testing.T) *backupTracked {
	t.Helper()

	s := migratedStore(t, dbPath(t))
	return &backupTracked{s: s}
}

// madeFirst checks that BackupTracked calls made once, before the copy
// exists, and that the remover it gives removes the finished copy and its
// journal, and may be called twice.
func (f *backupTracked) madeFirst(t *testing.T) {
	s := f.s

	dir := t.TempDir()
	dest := filepath.Join(dir, "backup.db")
	var remove func() error
	calls := 0
	if err := s.BackupTracked(t.Context(), dest, func(r func() error) {
		calls++
		if _, err := os.Lstat(dest); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("made was called once the copy existed (%v), want it called before anything", err)
		}
		remove = r
	}); err != nil {
		t.Fatal(err)
	}
	if calls != 1 || remove == nil {
		t.Fatalf("made was called %d times, want once with a remover", calls)
	}
	// A journal SQLite left beside the copy is the copy's own too.
	if err := os.WriteFile(dest+"-journal", []byte("a journal"), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := remove(); err != nil {
			t.Errorf("remove: %v, want nil, the second time too", err)
		}
	}
	if got := listDir(t, dir); len(got) != 0 {
		t.Errorf("directory after remove = %v, want nothing", got)
	}
}

// removedFromOwnDirectory checks that the remover removes the copy from the
// directory it was made in, even once that directory has moved, and leaves
// alone a file now at the copy's path.
func (f *backupTracked) removedFromOwnDirectory(t *testing.T) {
	s := f.s

	parent := t.TempDir()
	dir := filepath.Join(parent, "backups")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "backup.db")
	var remove func() error
	if err := s.BackupTracked(t.Context(), dest, func(r func() error) { remove = r }); err != nil {
		t.Fatal(err)
	}
	// The directory moved, and another put in its place, holding a file
	// of the copy's name that is not the copy.
	moved := filepath.Join(parent, "moved")
	if err := os.Rename(dir, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dest, []byte("another file"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := remove(); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if got := listDir(t, moved); len(got) != 0 {
		t.Errorf("the copy's own directory after remove = %v, want nothing", got)
	}
	if got := string(readFile(t, dest)); got != "another file" {
		t.Errorf("remove changed the file now at the copy's path: it holds %q", got)
	}
}

// removedBeforeMade checks that BackupTracked fails, and makes nothing,
// when the copy is removed before it is made.
func (f *backupTracked) removedBeforeMade(t *testing.T) {
	s := f.s

	dir := t.TempDir()
	dest := filepath.Join(dir, "backup.db")
	var removed error
	err := s.BackupTracked(t.Context(), dest, func(r func() error) { removed = r() })
	if err == nil || removed != nil {
		t.Errorf("BackupTracked after remove = %v, and remove = %v; want an error, and remove nil", err, removed)
	}
	if got := listDir(t, dir); len(got) != 0 {
		t.Errorf("directory after a backup removed before it began = %v, want nothing", got)
	}
}

// refusedExistingFile checks that BackupTracked refuses a dest that already
// exists, and that the remover then leaves the earlier file as it was.
func (f *backupTracked) refusedExistingFile(t *testing.T) {
	s := f.s

	dir := t.TempDir()
	dest := filepath.Join(dir, "backup.db")
	if err := os.WriteFile(dest, []byte("an earlier backup"), 0o600); err != nil {
		t.Fatal(err)
	}
	var remove func() error
	err := s.BackupTracked(t.Context(), dest, func(r func() error) { remove = r })
	if !errors.Is(err, fs.ErrExist) {
		t.Errorf("BackupTracked over an existing file: %v, want fs.ErrExist", err)
	}
	if err := remove(); err != nil {
		t.Errorf("remove of a copy never made: %v, want nil", err)
	}
	if got := string(readFile(t, dest)); got != "an earlier backup" {
		t.Errorf("the earlier file at dest holds %q after remove, want it as it was", got)
	}
}

// stoppedBeforeMade checks that BackupTracked stops with context.Canceled,
// and makes nothing, when its context ends before the copy is made.
func (f *backupTracked) stoppedBeforeMade(t *testing.T) {
	s := f.s

	dir := t.TempDir()
	dest := filepath.Join(dir, "backup.db")
	ctx, cancel := context.WithCancel(t.Context())
	var remove func() error
	err := s.BackupTracked(ctx, dest, func(r func() error) {
		remove = r
		cancel()
	})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("BackupTracked with its context ended: %v, want context.Canceled", err)
	}
	if err := remove(); err != nil {
		t.Errorf("remove of a copy never made: %v, want nil", err)
	}
	if got := listDir(t, dir); len(got) != 0 {
		t.Errorf("directory after a stopped backup = %v, want nothing", got)
	}
}

// failedAfterMade checks that BackupTracked removes the copy itself when
// copying into it fails, and that the remover still succeeds after.
func (f *backupTracked) failedAfterMade(t *testing.T) {
	// A store closed meanwhile: the copy is made, and the copying
	// into it fails.
	closed := migratedStore(t, dbPath(t))
	if err := closed.Close(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	dest := filepath.Join(dir, "backup.db")
	var remove func() error
	if err := closed.BackupTracked(t.Context(), dest, func(r func() error) { remove = r }); err == nil {
		t.Fatal("BackupTracked from a closed store succeeded")
	}
	if got := listDir(t, dir); len(got) != 0 {
		t.Errorf("directory after a failed backup = %v, want nothing", got)
	}
	if err := remove(); err != nil {
		t.Errorf("remove once BackupTracked removed the copy itself: %v, want nil", err)
	}
}
