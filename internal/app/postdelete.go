// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"fmt"

	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/post"
	"github.com/divbast/pisati/internal/store/storedb"
)

// Delete deletes the post id of the account of s, at once, in one write
// transaction: the post, and with it, by the database's cascades, its
// revisions, its working render, its slugs, its tags, its share link and
// its search documents; a published one changes its blog's pages, so it
// records that the blog changed.
// It returns ownedPost's errors.
func (p *Posts) Delete(ctx context.Context, s Session, id account.PublicID) error {
	if err := p.Made(); err != nil {
		return err
	}
	return inTx(ctx, p.store, func(q *storedb.Queries, _ *opLog) error {
		row, err := ownedPost(ctx, q, s, id)
		if err != nil {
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
		return blogsChanged(ctx, q, p.clock(), row.BlogID)
	})
}
