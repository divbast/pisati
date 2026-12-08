// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"

	"github.com/divbast/pisati/internal/store"
	"github.com/divbast/pisati/internal/store/storedb"
)

// QueueOutbox queues e through j in a write transaction of s, as a change
// does in its own, then runs then, when it is not nil, in the same
// transaction, and returns the activity's ID.
func QueueOutbox(ctx context.Context, s *store.Store, j Jobs, e OutboxEntry, then func(*sql.Tx) error) (int64, error) {
	var id int64
	err := s.InSQLTx(ctx, func(tx *sql.Tx, q *storedb.Queries) error {
		var err error
		if id, err = queueOutbox(ctx, tx, q, j, e); err != nil {
			return err
		}
		if then != nil {
			return then(tx)
		}
		return nil
	})
	return id, err
}
