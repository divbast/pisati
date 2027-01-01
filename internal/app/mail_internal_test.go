// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"

	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// QueueMail queues msg through m in a write transaction of s, as a use
// case does in the transaction of its change, writing the transaction's
// operator records once it commits.
func QueueMail(ctx context.Context, s *store.Store, m MailQueue, msg OutboxMessage) error {
	return inTx(ctx, s, func(q *storedb.Queries, ops *opLog) error {
		return m.queue(ctx, q, ops, msg)
	})
}
