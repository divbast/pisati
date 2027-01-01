// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package store

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ncruces/go-sqlite3"

	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/explain"
)

// ErrCorrupt is a database that PRAGMA integrity_check finds fault with.
var ErrCorrupt = errors.New("SQLite's integrity check finds it damaged")

// restoreSuffix names the copy Restore builds beside the database it is
// to replace.
const restoreSuffix = ".restore"

// Restore replaces the database in the state directory that lock locks,
// DatabasePath of it, with a copy of the database at src. It first checks
// the copy, and refuses it, changing nothing in the state directory,
// unless PRAGMA integrity_check finds nothing wrong with it (ErrCorrupt)
// and its schema is one this Pisati knows: at least version 1, and no
// newer than Pisati's newest migration, with job tables no newer than
// the newest of River's migrations Pisati is built with (ErrSchemaNewer).
// A copy whose job tables are older, or absent, is restored: the next
// Migrate brings them up to date.
//
// lock must hold its lock, as proof that no Pisati serves from the state
// directory; otherwise Restore returns ErrLockNotHeld. Migrate and Restore
// run one at a time under one Lock: waiting for another, Restore returns
// ctx's error if ctx ends first, and Release waits for a Restore that
// runs. No Store may have the database open meanwhile.
//
// Restore refuses, before it changes anything, a src that is one of the
// files it removes or replaces in the state directory, named by its path
// or reached through a link: the database, its write-ahead log, the log's
// index, its rollback journal, the copy Restore builds and their like. It
// would delete such a source before it had copied it.
//
// The copy is built beside the database, flushed to stable storage and
// renamed over it, so that the state directory holds the old database or
// the whole of the new one, never part of either. The old database's
// write-ahead log, its index and any rollback journal are removed first,
// and their removal flushed to stable storage before the rename: SQLite
// would read them as the new database's own, after a power cut too. The restored file has
// mode 0600. src must be absolute. Restore stops, failing, when ctx ends
// before it has removed the old database's log, and leaves the old
// database as it was; from then on it runs to its end whatever ctx says,
// so that it leaves the whole of the new one, and returns nil once it has.
func Restore(ctx context.Context, src string, lock Lock) (err error) {
	defer func() {
		if err != nil {
			err = explain.Wrap(err, "Pisati cannot restore the database from %s", src)
		}
	}()
	if err := absolute(src, "store.Restore"); err != nil {
		return err
	}
	dir, unhold, err := lock.hold(ctx)
	if err != nil {
		return err
	}
	defer unhold()
	if err := ctx.Err(); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir.String())
	if err != nil {
		return explain.New(err, "Pisati cannot open the state directory %s: %s", dir, pathless(err))
	}
	defer func() {
		err = errors.Join(err, root.Close())
	}()

	name := databaseFile
	tmp := name + restoreSuffix
	copied := append(sidecars(tmp), tmp)
	if err := refuseOwnFile(root, dir.String(), src, slices.Concat([]string{name}, sidecars(name), copied)); err != nil {
		return err
	}
	// What a restore cut short may have left. The lock keeps any other
	// Restore from building a copy here meanwhile: one in another process
	// cannot take it, and one under a copy of the same Lock waits in hold
	// until this one returns.
	if err := removeFiles(ctx, root, copied...); err != nil {
		return err
	}
	if err := createFile(ctx, root, tmp); err != nil {
		return explain.New(err, "Pisati cannot create the file %s: %s", filepath.Join(dir.String(), tmp), pathless(err))
	}
	defer func() {
		if err != nil {
			// Whatever stopped the restore, the copy goes.
			err = errors.Join(err, removeFiles(context.WithoutCancel(ctx), root, copied...))
		}
	}()
	tmpPath := filepath.Join(dir.String(), tmp)
	if err := fillRestoreCopy(ctx, root, tmp, tmpPath, src); err != nil {
		return err
	}
	return replaceDatabase(ctx, root, dir, tmp, tmpPath)
}

// fillRestoreCopy copies the database at src into the file tmp in root,
// whose path is tmpPath, checks it, and writes it to disk.
func fillRestoreCopy(ctx context.Context, root *os.Root, tmp, tmpPath, src string) error {
	if err := copyFrom(ctx, tmpPath, src); err != nil {
		if stop := stoppedBy(ctx, err, "Pisati stopped before it had copied it into %s", tmpPath); stop != nil {
			return stop
		}
		if errors.Is(err, sqlite3.NOTADB) {
			return explain.New(err, "SQLite cannot copy it into %s: %s. It is not a SQLite database: restore from a "+
				"copy that pisati backup made", tmpPath, err)
		}
		return explain.Wrap(err, "SQLite cannot copy it into %s", tmpPath)
	}
	if err := check(ctx, tmpPath); err != nil {
		return err
	}
	// Closing the copy folded its write-ahead log into the file and
	// removed the log. Were one left, the rename would leave it behind,
	// and what it holds with it.
	switch _, err := root.Stat(tmp + "-wal"); {
	case err == nil:
		return fmt.Errorf("SQLite left a write-ahead log, %s-wal, beside the copy, which it should have folded into "+
			"the copy", tmpPath)
	case !errors.Is(err, fs.ErrNotExist):
		return explain.New(err, "Pisati cannot tell whether SQLite left a write-ahead log, %s-wal, beside the "+
			"copy: %s", tmpPath, pathless(err))
	}
	if err := syncFile(ctx, root, tmp); err != nil {
		return explain.New(err, "Pisati cannot make sure that the copy %s is written to disk: %s", tmpPath, pathless(err))
	}
	return nil
}

// replaceDatabase removes the old database's log, and renames the copy
// tmp, whose path is tmpPath, over the database, in root, the state
// directory dir, writing each step to disk.
func replaceDatabase(ctx context.Context, root *os.Root, dir config.StateDir, tmp, tmpPath string) error {
	name := databaseFile
	// The point of no return: once the old database's log is gone, the old
	// database is no longer whole, so a stop from here on would leave
	// neither database. What follows runs to its end whatever ctx says.
	if err := removeFiles(ctx, root, sidecars(name)...); err != nil {
		return err
	}
	committed := context.WithoutCancel(ctx)
	// The rename could otherwise reach the disk first: after a power cut,
	// the new database would find the old one's log beside it.
	if err := syncDir(committed, root); err != nil {
		return explain.New(err, "Pisati cannot make sure that the directory %s is written to disk: %s", dir, pathless(err))
	}
	if err := root.Rename(tmp, name); err != nil {
		return explain.New(err, "Pisati cannot rename the copy %s to %s: %s", tmpPath, filepath.Join(dir.String(), name),
			pathless(err))
	}
	if err := syncDir(committed, root); err != nil {
		return explain.New(err, "Pisati cannot make sure that the directory %s is written to disk: %s", dir, pathless(err))
	}
	return nil
}

// refuseOwnFile returns an error when src is one of the files names in
// root, whose path is dir: when its path, cleaned, is one of theirs, or
// when it is the same file as one of them, as through a symbolic link.
// Restore removes or replaces each of them, and would lose src with it.
func refuseOwnFile(root *os.Root, dir, src string, names []string) error {
	clean := filepath.Clean(src)
	// A src that cannot be read is reported when Restore copies it.
	srcInfo, statErr := os.Stat(src)
	for _, name := range names {
		own := filepath.Join(dir, name)
		if clean == own {
			return fmt.Errorf("it is the file %s, which a restore removes or replaces. Restore from a copy kept in "+
				"another place", own)
		}
		// Lstat, as removing a link to src would leave src itself alone.
		if info, err := root.Lstat(name); statErr == nil && err == nil && os.SameFile(srcInfo, info) {
			return fmt.Errorf("it is the same file as %s, which a restore removes or replaces. Restore from a copy "+
				"kept in another place", own)
		}
	}
	return nil
}

// copyFrom copies the database at src into the empty database file at
// dst, through SQLite's backup API. SQLite reads src as it reads any
// database, with the write-ahead log beside it if there is one, so the
// copy holds every transaction committed to src.
func copyFrom(ctx context.Context, dst, src string) (err error) {
	c, err := openConn(ctx, dst)
	if err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, c.Close())
	}()
	if err := c.BusyTimeout(busyTimeoutMillis * time.Millisecond); err != nil {
		return err
	}
	// The driver stops a call that is running through SQLite's interrupt,
	// which follows the context set here.
	old := c.SetInterrupt(ctx)
	defer c.SetInterrupt(old)
	return c.Restore("main", src)
}

// check opens the database at path, and returns an error unless PRAGMA
// integrity_check finds nothing wrong with it and its schema is one this
// Pisati knows.
func check(ctx context.Context, path string) (err error) {
	s, err := Open(ctx, path)
	if err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, s.Close())
	}()
	if err := s.checkIntegrity(ctx); err != nil {
		if stop := stoppedBy(ctx, err, "Pisati stopped before it had checked the copy %s", path); stop != nil {
			return stop
		}
		return err
	}
	p, err := newProvider(s.db, s.migrations)
	if err != nil {
		return err
	}
	var newest SchemaVersion
	for _, src := range p.ListSources() {
		newest = max(newest, SchemaVersion(src.Version))
	}
	jobs, err := newMigrator(s.db)
	if err != nil {
		return err
	}
	newestJobs := newestOf(jobs)
	found, err := readVersions(ctx, s.db)
	if stop := stoppedBy(ctx, err, "Pisati stopped before it had read the schema version of the copy %s", path); stop != nil {
		return stop
	}
	switch {
	case err != nil:
		return explain.Wrap(err, "Pisati cannot read the schema version of the copy")
	case found.schema < 1:
		return errors.New("it holds none of Pisati's tables, so it is not a copy of a database that Pisati made. " +
			"Restore from a copy that pisati backup made")
	case found.schema > newest:
		return explain.New(ErrSchemaNewer, "it has schema version %d, the version of the layout of its tables, but "+
			"this Pisati knows versions up to %d only: a newer Pisati made it. Restore it with a version of Pisati "+
			"that knows schema version %d", found.schema, newest, found.schema)
	case found.jobs > newestJobs:
		return explain.New(ErrSchemaNewer, "its job tables are at version %d, but this Pisati knows versions up to %d "+
			"only: a newer Pisati made them. Restore it with a version of Pisati that knows version %d of the job "+
			"tables", found.jobs, newestJobs, found.jobs)
	}
	return nil
}

// checkIntegrity returns an error wrapping ErrCorrupt, which names the
// first ten problems, unless PRAGMA integrity_check reports none. The
// query is written by hand: sqlc cannot parse a PRAGMA.
func (s *Store) checkIntegrity(ctx context.Context) (err error) {
	rows, err := s.db.QueryContext(ctx, "PRAGMA integrity_check(10)")
	if err != nil {
		return err
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()
	var problems []string
	for rows.Next() {
		var problem string
		if err := rows.Scan(&problem); err != nil {
			return err
		}
		problems = append(problems, problem)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(problems) == 1 && problems[0] == "ok" {
		return nil
	}
	return fmt.Errorf("%w: %s. Restore another copy", ErrCorrupt, strings.Join(problems, "; "))
}
