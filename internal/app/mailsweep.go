// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// windowKept is how long after its last request a mail window is kept:
// longer than any window's span, so that none is forgotten while it
// counts.
const windowKept = 24 * time.Hour

// MailSweeps are mail's sweeps: what has run out is deleted, and, with
// mail on, the job that sends account mail is queued when a message is
// due, so that a message whose job was not queued after its change
// committed waits at most until the next sweep. Make them with
// NewMailSweeps.
type MailSweeps struct {
	on    bool
	store *store.Store
	jobs  Jobs
	clock func() time.Time
	log   *slog.Logger
}

// MailSweepsDeps is what NewMailSweeps builds MailSweeps from: On,
// whether mail is on; the store; Jobs, which queues the job that sends
// account mail, needed with mail on; Clock; and Log, the operator's
// log.
type MailSweepsDeps struct {
	On    bool
	Store *store.Store
	Jobs  Jobs
	Clock func() time.Time
	Log   *slog.Logger
}

// NewMailSweeps returns the sweeps d describes, or an error naming each
// of d's fields that is missing.
func NewMailSweeps(d MailSweepsDeps) (*MailSweeps, error) {
	var errs []error
	if d.Store.DB() == nil {
		errs = append(errs, errors.New("app.NewMailSweeps was given a store that store.Open did not return, "+bug))
	}
	if d.On && d.Jobs == nil {
		errs = append(errs, errors.New("app.NewMailSweeps was given no Jobs, though mail is on, "+bug))
	}
	if d.Clock == nil {
		errs = append(errs, errors.New("app.NewMailSweeps was given no clock, "+bug))
	}
	if d.Log == nil {
		errs = append(errs, errors.New("app.NewMailSweeps was given no logger, "+bug))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &MailSweeps{on: d.On, store: d.Store, jobs: d.Jobs, clock: d.Clock, log: d.Log}, nil
}

// Sweeps returns each of mail's sweeps, named for the log: the reset
// links that ended, the subscriptions and the blogs' reply-to addresses
// never confirmed in time, the address changes past their report links,
// the mail windows a day past their last request, and the mailings
// left unfinished past their cut-off, as when River gave up their jobs;
// then, with mail
// on, the queueing of the job that sends account mail when a message is
// due, or, with mail off, the deletion of the messages past their
// cut-off, which no job will send.
func (m *MailSweeps) Sweeps() []Sweep {
	sweeps := []Sweep{
		{What: "expired reset links", Run: m.batches("the reset links that ended",
			func(ctx context.Context, q *storedb.Queries, now int64) (int64, error) {
				return q.SweepResetTokens(ctx, storedb.SweepResetTokensParams{Now: now, Batch: rowBatch})
			})},
		{What: "subscriptions never confirmed in time", Run: m.batches("the subscriptions never confirmed",
			func(ctx context.Context, q *storedb.Queries, now int64) (int64, error) {
				return q.SweepSubscribers(ctx, storedb.SweepSubscribersParams{Now: sql.NullInt64{Int64: now, Valid: true}, Batch: rowBatch})
			})},
		{What: "email changes past their report links", Run: m.batches("the email changes past their report links",
			func(ctx context.Context, q *storedb.Queries, now int64) (int64, error) {
				return q.SweepAddressChanges(ctx, storedb.SweepAddressChangesParams{Now: now, Batch: rowBatch})
			})},
		{What: "reply-to addresses never confirmed in time", Run: m.batches("the reply-to addresses never confirmed",
			func(ctx context.Context, q *storedb.Queries, now int64) (int64, error) {
				return q.SweepBlogReplyTo(ctx, storedb.SweepBlogReplyToParams{Now: sql.NullInt64{Int64: now, Valid: true}, Batch: rowBatch})
			})},
		{What: "mail limits a day past their last use", Run: m.batches("the mail limits past their last use",
			func(ctx context.Context, q *storedb.Queries, now int64) (int64, error) {
				before := now - windowKept.Milliseconds()
				return q.SweepMailWindows(ctx, storedb.SweepMailWindowsParams{Before: before, Batch: rowBatch})
			})},
		{What: "mailings past their cut-off", Run: m.endPastCutoff},
	}
	if m.on {
		return append(sweeps, Sweep{What: "account mail that is due", Run: m.queueDispatchIfDue})
	}
	return append(sweeps, Sweep{What: "account mail past its time, while mail is off", Run: m.batches(
		"the messages past their cut-off", func(ctx context.Context, q *storedb.Queries, now int64) (int64, error) {
			return q.SweepMailOutbox(ctx, storedb.SweepMailOutboxParams{Now: now, Batch: rowBatch})
		})})
}

// batches returns a sweep that runs batch, as of now, in one write
// transaction after another, until one deletes fewer than rowBatch rows;
// what names what it deletes in its error.
func (m *MailSweeps) batches(what string, batch func(context.Context, *storedb.Queries, int64) (int64, error),
) func(context.Context) (int, error) {
	return func(ctx context.Context) (int, error) {
		now := m.clock().UnixMilli()
		n, err := sweepInBatches(ctx, m.store, func(ctx context.Context, q *storedb.Queries, _ *opLog) (int64, error) {
			return batch(ctx, q, now)
		})
		if err != nil {
			return n, fmt.Errorf("%s cannot be deleted from the database: %w", what, err)
		}
		return n, nil
	}
}

// queueDispatchIfDue queues the job that sends account mail when a
// message is due now. It deletes nothing, and returns 0.
func (m *MailSweeps) queueDispatchIfDue(ctx context.Context) (int, error) {
	due, err := m.store.Queries().MailOutboxDue(ctx, m.clock().UnixMilli())
	if err != nil {
		return 0, fmt.Errorf("whether a message is due cannot be read from the database's outbox: %w", err)
	}
	if !due {
		return 0, nil
	}
	return 0, queueDispatch(ctx, m.store, m.jobs)
}

// endPastCutoff ends each mailing, a newsletter or an admin message, not
// yet ended that is cutoffGrace past its cut-off, in a transaction of its
// own, as its chunk does at its cut-off: its recipients left are deleted,
// counted dropped for mailSwitch.cut, and it ends in its final state,
// logged when not everyone got a newsletter; one that never started ends
// dropped for mailSwitch.cut. It returns how many recipients it deleted.
func (m *MailSweeps) endPastCutoff(ctx context.Context) (int, error) {
	now := m.clock()
	deleted := 0
	for {
		by := now.Add(-cutoffGrace)
		ids, err := m.store.Queries().MailingsPastCutoff(ctx, storedb.MailingsPastCutoffParams{
			By: by.UnixMilli(), DueBy: by.Add(-NewsletterLife).UnixMilli(), Batch: rowBatch,
		})
		if err != nil {
			return deleted, fmt.Errorf("the mailings past their cut-off cannot be read from the database: %w", err)
		}
		for _, id := range ids {
			var end mailingEnd
			err := m.store.InTx(ctx, func(q *storedb.Queries) error {
				var n int64
				var err error
				end, n, err = dropPastCutoff(ctx, q, id, mailSwitch(m.on).cut(), now)
				deleted += int(n)
				return err
			})
			if err != nil {
				return deleted, err
			}
			logEnd(ctx, m.log, end)
		}
		if len(ids) < rowBatch {
			return deleted, nil
		}
	}
}
