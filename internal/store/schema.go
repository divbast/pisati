// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package store

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"

	"github.com/riverqueue/river/riverdriver/riversqlite"
	"github.com/riverqueue/river/rivermigrate"

	"github.com/pisati-platform/pisati/internal/explain"
)

// ErrSchemaOlder is a database whose schema is older than this Pisati's:
// it was never migrated, or an older Pisati migrated it last. Migrate
// brings it up to date.
var ErrSchemaOlder = errors.New("the database's schema, the layout of its tables, is older than this version of " +
	"Pisati's")

const (
	// gooseTable is the table goose keeps the applied versions in.
	gooseTable = "goose_db_version"
	// jobsTable is the table River keeps the versions of the job tables
	// in: the migrations of River's it has applied, by line, of which
	// Pisati uses one, main.
	jobsTable = "river_migration"
)

// jobsVersion is the version of a database's job tables, the tables
// River's migrations make for its queue of jobs: the newest of River's
// migrations applied to it. A database River never migrated is at 0.
type jobsVersion int

// versions are what a database says of its two schemas: the version of
// Pisati's own tables, which goose's migrations make, and that of the job
// tables.
type versions struct {
	schema SchemaVersion
	jobs   jobsVersion
}

// rowQuerier reads one row: the pool, or one connection from it.
type rowQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// readVersions reads the database's versions through q, and writes
// nothing: unlike goose's own reading, it creates no table of versions
// where there is none. A table of versions that is absent gives 0.
func readVersions(ctx context.Context, q rowQuerier) (versions, error) {
	var v versions
	switch has, err := hasTable(ctx, q, gooseTable); {
	case err != nil:
		return versions{}, err
	case has:
		if err := q.QueryRowContext(ctx, `SELECT coalesce(max(version_id), 0) FROM `+gooseTable).
			Scan(&v.schema); err != nil {
			return versions{}, err
		}
	}
	switch has, err := hasTable(ctx, q, jobsTable); {
	case err != nil:
		return versions{}, err
	case has:
		// River's table has had a line column since its fifth migration.
		// One that River's migrations left before it, stopped part of the
		// way, holds the main line's versions alone.
		var lines int
		if err := q.QueryRowContext(ctx, `SELECT count(*) FROM pragma_table_info(?) WHERE name = 'line'`, jobsTable).
			Scan(&lines); err != nil {
			return versions{}, err
		}
		query := `SELECT coalesce(max(version), 0) FROM ` + jobsTable
		if lines > 0 {
			query += ` WHERE line = 'main'`
		}
		if err := q.QueryRowContext(ctx, query).Scan(&v.jobs); err != nil {
			return versions{}, err
		}
	}
	return v, nil
}

// hasTable reports whether the database q reads holds the table name.
func hasTable(ctx context.Context, q rowQuerier, name string) (bool, error) {
	var n int
	if err := q.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_schema WHERE type = 'table' AND name = ?`, name).
		Scan(&n); err != nil {
		return false, err
	}
	return n > 0, nil
}

// newMigrator returns River's migrator of the job tables of db, which
// holds every migration of River's that this Pisati is built with.
func newMigrator(db *sql.DB) (*rivermigrate.Migrator[*sql.Tx], error) {
	m, err := rivermigrate.New(riversqlite.New(db), &rivermigrate.Config{
		// River's migrator would write each step to stdout. As for goose,
		// Migrate's caller reports what Migrate returns instead, and the
		// store has no log: every record the migrator writes is at Info,
		// below what Pisati takes from River.
		Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		return nil, explain.Wrap(err, "Pisati cannot read the updates to the job tables that it is built with, which is a "+
			"bug in Pisati")
	}
	return m, nil
}

// newestOf returns the version of the newest migration m holds.
func newestOf(m *rivermigrate.Migrator[*sql.Tx]) jobsVersion {
	var newest jobsVersion
	for _, migration := range m.AllVersions() {
		newest = max(newest, jobsVersion(migration.Version))
	}
	return newest
}

// CheckSchema returns nil when the database's schema version is that of
// the newest migration the Store has, and its job tables' version that of
// the newest of River's migrations Pisati is built with. Otherwise it
// returns an error wrapping ErrSchemaOlder, for a database never migrated
// or migrated by an older Pisati, or ErrSchemaNewer, for one a newer
// Pisati migrated. The schema is checked first, and the job tables only
// once it is current: one pisati migrate, or a newer Pisati, brings both up
// to date. It writes nothing: unlike Migrate, it leaves a database never
// migrated without goose's table of versions, or River's. It takes no
// lock, so a command can check the database that a running pisati serve
// holds. Each error names the database; one from SQLite wraps SQLite's.
func (s *Store) CheckSchema(ctx context.Context) (err error) {
	if err := s.open(); err != nil {
		return err
	}
	p, err := newProvider(s.db, s.migrations)
	if err != nil {
		return explain.Wrap(err, "Pisati cannot read the schema updates it is built with, to check the database %s",
			s.path)
	}
	var newest SchemaVersion
	for _, src := range p.ListSources() {
		newest = max(newest, SchemaVersion(src.Version))
	}
	m, err := newMigrator(s.db)
	if err != nil {
		return err
	}
	newestJobs := newestOf(m)
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return cannotCheck(ctx, err, s.path)
	}
	defer func() {
		err = errors.Join(err, conn.Close())
	}()
	current, err := readVersions(ctx, conn)
	if err != nil {
		return cannotCheck(ctx, err, s.path)
	}
	switch {
	case current.schema < newest:
		return explain.New(ErrSchemaOlder, "the database %s has schema version %d, the version of the layout of its "+
			"tables, but this Pisati uses version %d: run pisati migrate, or start pisati serve once", s.path,
			current.schema, newest)
	case current.schema > newest:
		return explain.New(ErrSchemaNewer, "the database %s has schema version %d, the version of the layout of its "+
			"tables, but this Pisati knows versions up to %d only: a newer Pisati has updated it. Run a version of "+
			"Pisati that knows schema version %d", s.path, current.schema, newest, current.schema)
	case current.jobs < newestJobs:
		return explain.New(ErrSchemaOlder, "the job tables in the database %s are at version %d, but this Pisati uses "+
			"version %d: run pisati migrate, or start pisati serve once", s.path, current.jobs, newestJobs)
	case current.jobs > newestJobs:
		return explain.New(ErrSchemaNewer, "the job tables in the database %s are at version %d, but this Pisati knows "+
			"versions up to %d only: a newer Pisati has updated them. Run a version of Pisati that knows version %d",
			s.path, current.jobs, newestJobs, current.jobs)
	}
	return nil
}

// cannotCheck is the error for the database at path, whose schema
// version err says Pisati cannot read, or, once ctx has ended, that
// Pisati stopped (stoppedBy).
func cannotCheck(ctx context.Context, err error, path string) error {
	if stop := stoppedBy(ctx, err, "Pisati stopped before it had read the schema version of the database %s",
		path); stop != nil {
		return stop
	}
	return explain.Wrap(err, "Pisati cannot read the schema version of the database %s, the version of the layout of "+
		"its tables", path)
}
