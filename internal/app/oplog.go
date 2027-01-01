// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"

	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// opLog is what one write transaction tells the operator's log: records
// held until the transaction has committed, and then written, in the
// order they were made, so that the log never tells of a change that a
// rollback undid. Each record is a function that writes it, with its own
// logger and its message fixed where it is made. The zero opLog holds
// none.
type opLog struct {
	records []func(context.Context)
}

// add holds record, to be written once the transaction commits.
func (o *opLog) add(record func(context.Context)) {
	o.records = append(o.records, record)
}

// write writes every record held, in order, and forgets them.
func (o *opLog) write(ctx context.Context) {
	for _, record := range o.records {
		record(ctx)
	}
	o.records = nil
}

// inTx runs fn in a write transaction of s, with that transaction's
// opLog, and writes the opLog once the transaction has committed: never
// when it rolls back, fn's error or the commit's returned.
func inTx(ctx context.Context, s *store.Store, fn func(q *storedb.Queries, ops *opLog) error) error {
	return inSQLTx(ctx, s, func(_ *sql.Tx, q *storedb.Queries, ops *opLog) error {
		return fn(q, ops)
	})
}

// inSQLTx runs fn as inTx does, giving it the transaction itself too, in
// which a use case queues the jobs its change causes (Jobs), so that they
// commit or roll back with it.
func inSQLTx(ctx context.Context, s *store.Store, fn func(tx *sql.Tx, q *storedb.Queries, ops *opLog) error) error {
	var ops opLog
	if err := s.InSQLTx(ctx, func(tx *sql.Tx, q *storedb.Queries) error {
		return fn(tx, q, &ops)
	}); err != nil {
		return err
	}
	ops.write(ctx)
	return nil
}
