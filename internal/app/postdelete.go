// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/apitoken"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// Delete deletes the post id of the account of c, at once, in one write
// transaction: the post, and with it, by the database's cascades, its
// revisions, its working render, its slugs, its tags, its share link, its
// search documents and the likes and boosts of it; a published one
// changes its blog's pages, so it records that the blog changed. A post
// on the fediverse sends the Delete of its object, queued before the
// post goes, so that its inboxes, those of the accounts it mentions and
// of those that liked or boosted it among them, are copied while they
// are there; its Create and Update that wait go. The accounts of other
// servers that only the post named, by a like, a boost or a mention, go
// with it.
// It returns ownedPostAs's errors for apitoken.ActDelete.
func (p *Posts) Delete(ctx context.Context, c Caller, id account.PublicID) error {
	if err := p.Made(); err != nil {
		return err
	}
	return inSQLTx(ctx, p.store, func(tx *sql.Tx, q *storedb.Queries, _ *opLog) error {
		row, err := ownedPostAs(ctx, q, c, apitoken.ActDelete, id)
		if err != nil {
			return err
		}
		now := p.clock()
		if err := p.send.withdraw(ctx, tx, q, post.ID(row.ID), now); err != nil {
			return err
		}
		if err := eraseOnlyNamedBy(ctx, q, post.ID(row.ID)); err != nil {
			return err
		}
		switch n, err := q.DeletePost(ctx, row.ID); {
		case err != nil:
			return fmt.Errorf("the post cannot be deleted from the database: %w", err)
		case n != 1:
			return fmt.Errorf("deleting the post %s, which the transaction read, deleted %d rows, not 1, %s", id, n, bug)
		}
		if row.State != post.StateName(post.Published{}) {
			return nil
		}
		return blogsChanged(ctx, q, now, row.BlogID)
	})
}
