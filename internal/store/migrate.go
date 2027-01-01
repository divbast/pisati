// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package store

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"

	"github.com/pressly/goose/v3"
	"github.com/riverqueue/river/rivermigrate"

	"github.com/pisati-platform/pisati/internal/explain"
)

// SchemaVersion is the version of a database's schema: the number that
// the file name of the newest migration applied to it starts with. A
// database never migrated is at 0.
type SchemaVersion int64

// ErrSchemaNewer is a database whose schema, or whose job tables, a newer
// Pisati migrated. This Pisati cannot know what that schema means, so it
// changes nothing in it.
var ErrSchemaNewer = errors.New("a newer version of Pisati has updated its schema, the layout of its tables")

// migrations are the goose migrations Pisati is built with.
//
//go:embed migrations/*.sql
var migrations embed.FS

// pisatiMigrations returns the migrations Pisati is built with, at the root
// of the FS, where goose looks for them.
func pisatiMigrations() (fs.FS, error) {
	sub, err := fs.Sub(migrations, "migrations")
	if err != nil {
		return nil, fmt.Errorf("store.Open cannot read the schema updates (the changes to the database's layout) "+
			"built into Pisati, which is a bug in Pisati: %w", err)
	}
	return sub, nil
}

// Migrate applies, in version order, each migration the database has not
// had, each in a transaction of its own, and returns the schema version it
// found, from, and the one it left, to. Then it brings the job tables up
// to date with River's migrations, each in a transaction of its own too:
// from and to are the versions of Pisati's own schema alone, which the job
// tables follow.
//
// lock must hold the lock on the state directory whose database the Store
// has open, DatabasePath of it, so that no other Pisati migrates the same
// file meanwhile; otherwise Migrate returns ErrLockNotHeld and writes
// nothing. Migrate and Restore run one at a time under one Lock: waiting
// for another, Migrate returns ctx's error if ctx ends first, and Release
// waits for a Migrate that runs.
//
// A step that fails is rolled back, and Migrate returns its error, with to
// the version of the last step that succeeded; a step of the job tables'
// that fails leaves to as the schema's steps left it. A database whose
// schema is at a version newer than any migration the Store has (Pisati's
// own, or those WithMigrations gave), or whose job tables are at a version
// newer than any of River's migrations Pisati is built with, is refused
// with an error wrapping ErrSchemaNewer before anything is written to it,
// and from and to are both its schema's version.
func (s *Store) Migrate(ctx context.Context, lock Lock) (from, to SchemaVersion, err error) {
	if err := s.open(); err != nil {
		return 0, 0, err
	}
	dir, unhold, err := lock.hold(ctx)
	if err != nil {
		return 0, 0, explain.Wrap(err, "Pisati cannot update the schema of the database %s, the layout of its tables",
			s.path)
	}
	defer unhold()
	if db := DatabasePath(dir); filepath.Clean(s.path) != db {
		return 0, 0, explain.New(ErrLockNotHeld, "Pisati cannot update the schema of the database %s, because the lock "+
			"it was given is on the state directory %s, whose database is %s. This is a bug in Pisati", s.path, dir, db)
	}
	p, err := newProvider(s.db, s.migrations)
	if err != nil {
		return 0, 0, explain.Wrap(err, "Pisati cannot update the schema of the database %s, the layout of its tables",
			s.path)
	}
	jobs, err := newMigrator(s.db)
	if err != nil {
		return 0, 0, err
	}
	// Read without writing, so that a database a newer Pisati updated is
	// refused as it is: goose's own reading of the version would create its
	// table of versions where there is none.
	current, err := readVersions(ctx, s.db)
	if stop := stoppedBy(ctx, err, "Pisati stopped before it had read the schema version of the database %s",
		s.path); stop != nil {
		return 0, 0, stop
	}
	if err != nil {
		return 0, 0, explain.Wrap(err, "Pisati cannot read the schema version of the database %s, the version of "+
			"the layout of its tables", s.path)
	}
	from = current.schema
	if err := s.refuseNewer(current, p, jobs); err != nil {
		return from, from, err
	}

	// goose applies the steps in order, and stops at the first that fails,
	// having applied those before it.
	applied, err := p.Up(ctx)
	if partial, ok := errors.AsType[*goose.PartialError](err); ok {
		applied = partial.Applied
	}
	to = from
	if len(applied) > 0 {
		to = SchemaVersion(applied[len(applied)-1].Source.Version)
	}
	if stop := stoppedBy(ctx, err, "Pisati stopped before it had updated the schema of the database %s past "+
		"version %d", s.path, to); stop != nil {
		return from, to, stop
	}
	if err != nil {
		return from, to, explain.Wrap(err, "Pisati cannot update the schema of the database %s, the layout of its "+
			"tables, past version %d", s.path, to)
	}

	// River applies its steps in order too, each with its record of the
	// version, and stops at the first that fails.
	_, err = jobs.Migrate(ctx, rivermigrate.DirectionUp, nil)
	if stop := stoppedBy(ctx, err, "Pisati stopped before it had updated the job tables of the database %s",
		s.path); stop != nil {
		return from, to, stop
	}
	if err != nil {
		return from, to, explain.Wrap(err, "Pisati cannot update the job tables of the database %s, the tables that "+
			"hold its queue of jobs", s.path)
	}
	return from, to, nil
}

// refuseNewer returns an error wrapping ErrSchemaNewer, for each of the
// schema and the job tables, when current says a newer Pisati has updated
// it than the migrations of p and jobs go to.
func (s *Store) refuseNewer(current versions, p *goose.Provider, jobs *rivermigrate.Migrator[*sql.Tx]) error {
	var newest SchemaVersion
	for _, src := range p.ListSources() {
		newest = max(newest, SchemaVersion(src.Version))
	}
	newestJobs := newestOf(jobs)
	from := current.schema
	var newer []error
	if from > newest {
		newer = append(newer, explain.New(ErrSchemaNewer, "the database %s has schema version %d, the version of the "+
			"layout of its tables, but this Pisati knows versions up to %d only: a newer Pisati has updated it. Pisati "+
			"changes nothing in it. Run a version of Pisati that knows schema version %d", s.path, from, newest, from))
	}
	if current.jobs > newestJobs {
		newer = append(newer, explain.New(ErrSchemaNewer, "the job tables in the database %s are at version %d, but "+
			"this Pisati knows versions up to %d only: a newer Pisati has updated them. Pisati changes nothing in the "+
			"database. Run a version of Pisati that knows version %d", s.path, current.jobs, newestJobs, current.jobs))
	}
	return errors.Join(newer...)
}

// newProvider returns a goose Provider that migrates db with the
// migrations in fsys and nothing else.
func newProvider(db *sql.DB, fsys fs.FS) (*goose.Provider, error) {
	return goose.NewProvider(goose.DialectSQLite3, db, fsys,
		// goose's global registry holds migrations written in Go that any
		// package may add to: Pisati has none, and takes none from there.
		goose.WithDisableGlobalRegistry(true),
		// goose would print each step to stdout through the log package;
		// Migrate's caller reports what it returns instead.
		goose.WithLogger(goose.NopLogger()),
	)
}
