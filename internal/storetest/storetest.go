// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package storetest gives tests a store at Pisati's schema without each
// test migrating an empty database. Migrating takes most of the time a
// small test spends: goose's steps and River's, run in SQLite compiled to
// WebAssembly, under the race detector too. A Template runs them once,
// the first time a test asks for a store, keeps the migrated database's
// bytes, and writes a copy of them for each store after.
//
// The tests of Migrate itself still migrate: they use store.Open and
// Store.Migrate, never a Template.
package storetest

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/divbast/pisati/internal/config"
	"github.com/divbast/pisati/internal/store"
)

// Template is a database at Pisati's schema that a test package copies
// for each of its tests. Its zero value is ready to use, and migrates
// nothing until a test first asks for a store; a test package keeps one,
// in a variable of its own, for all its tests. Its methods are safe for
// concurrent use. A Template must not be copied once used.
type Template struct {
	once sync.Once
	// image is the migrated database's file: one file, in rollback
	// journal mode, so that nothing beside it is part of it.
	image []byte
	err   error
}

// Store returns a store at Pisati's schema, a copy of the template's, in
// a new state directory of its own, and that directory. The store is
// closed when the test ends.
func (tp *Template) Store(t testing.TB) (*store.Store, string) {
	t.Helper()
	dir := t.TempDir()
	return tp.Open(t, filepath.Join(dir, "pisati.db")), dir
}

// Open writes a copy of the template's database at path, which must not
// exist yet, in a state directory that does, and opens it, as store.Open
// does, except that its pool keeps idle every connection it opens. The
// copy is written under the lock on that directory, as Migrate is run,
// and has mode 0600. The store is closed when the test ends.
func (tp *Template) Open(t testing.TB, path string) *store.Store {
	t.Helper()
	image, err := tp.migrated(t.Context())
	if err != nil {
		t.Fatalf("migrating the template database: %v", err)
	}
	state, err := config.ParseStateDir(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	lock, err := store.AcquireLock(t.Context(), state)
	if err != nil {
		t.Fatalf("AcquireLock(%s): %v", state, err)
	}
	err = writeNew(path, image)
	if err := errors.Join(err, lock.Release()); err != nil {
		t.Fatalf("copying the template database to %s: %v", path, err)
	}
	s, err := store.Open(t.Context(), path)
	if err != nil {
		t.Fatalf("Open(%s): %v", path, err)
	}
	// The pool keeps every connection it opens, up to the most it may
	// open, rather than database/sql's two idle ones. A jobs Client's
	// queues each poll at once, so that with two kept the pool closes a
	// connection after each poll and opens another for the next: SQLite
	// then reads the schema and its pages again for it. In a synctest
	// bubble, whose clock passes an hour of polls in moments, that was
	// most of what a test of the jobs did. What the tests prove does not
	// depend on how many connections stay open between queries.
	db := s.DB()
	db.SetMaxIdleConns(db.Stats().MaxOpenConnections)
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Errorf("Close(%s): %v", path, err)
		}
	})
	return s
}

// migrated returns the template's database, migrating it the first time
// it is called.
func (tp *Template) migrated(ctx context.Context) ([]byte, error) {
	tp.once.Do(func() {
		// The first test to ask builds it for every test after it, so
		// its end must not stop the build part-way.
		tp.image, tp.err = build(context.WithoutCancel(ctx))
	})
	return tp.image, tp.err
}

// build migrates a new database in a temporary state directory, backs it
// up as one file, and returns that file's bytes. It removes the directory
// before it returns.
func build(ctx context.Context) (_ []byte, err error) {
	dir, err := os.MkdirTemp("", "pisati-storetest-")
	if err != nil {
		return nil, err
	}
	defer func() {
		err = errors.Join(err, os.RemoveAll(dir))
	}()
	state, err := config.ParseStateDir(dir)
	if err != nil {
		return nil, err
	}
	lock, err := store.AcquireLock(ctx, state)
	if err != nil {
		return nil, err
	}
	defer func() {
		err = errors.Join(err, lock.Release())
	}()
	s, err := store.Open(ctx, store.DatabasePath(state))
	if err != nil {
		return nil, err
	}
	defer func() {
		err = errors.Join(err, s.Close())
	}()
	if _, _, err := s.Migrate(ctx, lock); err != nil {
		return nil, err
	}
	// The backup API copies one read transaction of the database, with
	// whatever of it is still in the write-ahead log, into one file.
	copied := filepath.Join(dir, "template.db")
	if err := s.Backup(ctx, copied); err != nil {
		return nil, err
	}
	image, err := os.ReadFile(copied) //nolint:gosec // G304: the path is the backup just written in a new temporary directory
	if err != nil {
		return nil, err
	}
	return image, nil
}

// bulkCacheKiB is the page cache Bulk gives its connection while its
// statement runs, 64 MiB: room for the pages a fill of a hundred
// thousand rows, and their indexes, dirties.
const bulkCacheKiB = 64 << 10

// Bulk runs query, a statement that writes many rows at once, such as a
// test's fill of a table up to a cap, on s, failing the test on an error.
// It runs on a connection of its own whose page cache is bulkCacheKiB
// while it does, and is put back as it was before the connection goes
// back to the pool. SQLite's default cache holds about 2 MiB of pages: a
// fill that dirties more spills them to the write-ahead log, and writes
// and reads them again, page by page, each time the cache fills.
func Bulk(t testing.TB, s *store.Store, query string, args ...any) {
	t.Helper()
	ctx := t.Context()
	conn, err := s.DB().Conn(ctx)
	if err != nil {
		t.Fatalf("a connection for %s: %v", query, err)
	}
	var was int64
	err = conn.QueryRowContext(ctx, "PRAGMA cache_size").Scan(&was)
	if err == nil {
		_, err = conn.ExecContext(ctx, fmt.Sprintf("PRAGMA cache_size = %d", -bulkCacheKiB))
	}
	if err == nil {
		if _, err := conn.ExecContext(ctx, query, args...); err != nil {
			t.Errorf("%s: %v", query, err)
		}
		_, err = conn.ExecContext(ctx, fmt.Sprintf("PRAGMA cache_size = %d", was))
	}
	if err := errors.Join(err, conn.Close()); err != nil {
		t.Fatalf("the page cache for %s: %v", query, err)
	}
	if t.Failed() {
		t.FailNow()
	}
}

// writeNew writes image to path, a file it creates with mode 0600,
// refusing one that exists, and syncs it.
func writeNew(path string, image []byte) (err error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // G304: the path is a test's
	if err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, f.Close())
	}()
	if _, err := f.Write(image); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}
