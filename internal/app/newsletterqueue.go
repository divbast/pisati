// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// queueNewsletter queues, through q, in tx, the newsletter of the post id,
// which the change at now of its state has just made public, when it is a
// post (not a page) made public for the first time, firstPublicBefore
// saying whether it had been before, on a blog that offers subscriptions
// (mail.QueueAt): its mailing row, which is cut off newsletterCutoff after
// it is due, and the job that takes its snapshot when the blog's hold
// ends. A post with a mailing already is queued none. It queues nothing
// when the site sends mail no more than when it did. Every transaction
// that can make a post public calls it, after federatePost.
func (s sender) queueNewsletter(ctx context.Context, tx *sql.Tx, q *storedb.Queries, id post.ID, firstPublicBefore bool,
	now time.Time,
) error {
	if !s.mailOn {
		return nil
	}
	f, ok, err := readNewsletterFacts(ctx, q, int64(id))
	if err != nil || !ok {
		return err
	}
	set, err := siteSettingsIn(ctx, q)
	if err != nil {
		return err
	}
	facts := f.postFacts()
	facts.FirstPublic = !firstPublicBefore
	due, ok := mail.QueueAt(f.gate(set, true), facts, now)
	if !ok {
		return nil
	}
	public, err := drawMailingID(s.rnd)
	if err != nil {
		return err
	}
	mailing, err := q.InsertNewsletterMailing(ctx, storedb.InsertNewsletterMailingParams{
		PublicID: public.String(), PostID: sql.NullInt64{Int64: f.post.ID, Valid: true},
		BlogID: sql.NullInt64{Int64: f.post.BlogID, Valid: true}, DueAt: due.UnixMilli(),
		CutoffAt: newsletterCutoff(due.UnixMilli()),
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("a post's newsletter cannot be stored in the database: %w", err)
	}
	if _, err := s.jobs.InsertTxAt(ctx, tx, MailingArgs{Mailing: mailing}, due); err != nil {
		return fmt.Errorf("the job of a post's newsletter cannot be queued: %w", err)
	}
	return nil
}

// drawMailingID returns a new mailing's public ID, drawn from rnd.
func drawMailingID(rnd io.Reader) (account.PublicID, error) {
	var b [16]byte
	if _, err := io.ReadFull(rnd, b[:]); err != nil {
		return account.PublicID{}, fmt.Errorf("the %d random bytes of a new mailing's public ID cannot be read: %w", len(b), err)
	}
	public, err := account.NewPublicID(b)
	if err != nil {
		return account.PublicID{}, fmt.Errorf("a new mailing's public ID cannot be made: %w", err)
	}
	return public, nil
}
