// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package store

import (
	"context"
	"errors"

	"github.com/divbast/pisati/internal/explain"
)

// ErrSchemaOlder is a database whose schema is older than this Pisati's:
// it was never migrated, or an older Pisati migrated it last. Migrate
// brings it up to date.
var ErrSchemaOlder = errors.New("the database's schema, the layout of its tables, is older than this version of " +
	"Pisati's")

// gooseTable is the table goose keeps the applied versions in.
const gooseTable = "goose_db_version"

// CheckSchema returns nil when the database's schema version is that of
// the newest migration the Store has, and otherwise an error wrapping
// ErrSchemaOlder, for a database never migrated or migrated by an older
// Pisati, or ErrSchemaNewer, for one a newer Pisati migrated. It writes
// nothing: unlike Migrate, it leaves a database never migrated without
// goose's table of versions. It takes no lock, so a command can check
// the database that a running pisati serve holds. Each error names the
// database; one from SQLite wraps SQLite's.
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
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return cannotCheck(ctx, err, s.path)
	}
	defer func() {
		err = errors.Join(err, conn.Close())
	}()
	// goose's own reading of the version creates its table when there is
	// none, so the table is looked for first, and read only when it is
	// there.
	var tables int
	if err := conn.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_schema WHERE type = 'table' AND name = ?`,
		gooseTable).Scan(&tables); err != nil {
		return cannotCheck(ctx, err, s.path)
	}
	var current SchemaVersion
	if tables > 0 {
		if err := conn.QueryRowContext(ctx, `SELECT coalesce(max(version_id), 0) FROM `+gooseTable).
			Scan(&current); err != nil {
			return cannotCheck(ctx, err, s.path)
		}
	}
	switch {
	case current < newest:
		return explain.New(ErrSchemaOlder, "the database %s has schema version %d, the version of the layout of its "+
			"tables, but this Pisati uses version %d: run pisati migrate, or start pisati serve once", s.path, current,
			newest)
	case current > newest:
		return explain.New(ErrSchemaNewer, "the database %s has schema version %d, the version of the layout of its "+
			"tables, but this Pisati knows versions up to %d only: a newer Pisati has updated it. Run a version of "+
			"Pisati that knows schema version %d", s.path, current, newest, current)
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
