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

	"github.com/riverqueue/river"

	"github.com/pisati-platform/pisati/internal/jobs"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// fanOutBatch is how many deliveries a fan-out queues in one transaction.
const fanOutBatch = 500

// FederateArgs are the arguments of a fan-out job: the activity's row in
// the outbox, and whether the fan-out is held, queued to run later, as a
// Create waits for its mentions. A fan-out is queued once while one of
// the same arguments waits: one queued at once is queued beside a held
// one, and runs before it.
type FederateArgs struct {
	Outbox int64 `json:"outbox"`
	Held   bool  `json:"held,omitempty"`
}

// Kind returns federate, the kind River runs the fan-out worker for.
func (FederateArgs) Kind() string { return "federate" }

// InsertOpts puts a fan-out on the deliveries queue.
func (FederateArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: jobs.QueueDeliveries}
}

// WaitingOnce marks a fan-out as queued once while one of it waits.
func (FederateArgs) WaitingOnce() {}

// FederateDeps is what NewFederateWorker builds a FederateWorker from,
// each required: the store the outbox is in; Docs, which builds the
// activity's body; Jobs, which queues the deliveries (jobs.Running in
// Pisati); Clock; and Log, the operator's log.
type FederateDeps struct {
	Store *store.Store
	Docs  *FedDocs
	Jobs  Jobs
	Clock func() time.Time
	Log   *slog.Logger
}

// FederateWorker runs fan-out jobs. Each builds its activity's body once,
// from what is public when it runs, and stores it in the outbox, marking
// the activity fanned out; then it queues a delivery for each inbox, in
// batches of fanOutBatch, each batch its own transaction. A create or an
// update whose post is no longer public, at the number it names, has
// nothing to send: the activity is deleted. A delete is always sent, to
// the inboxes stored with it. A fan-out cut off between batches runs
// again in full: a delivery is queued once by its arguments, so the ones
// queued already are not queued twice. An activity with no inbox to
// reach is deleted at once.
type FederateWorker struct {
	river.WorkerDefaults[FederateArgs]

	store *store.Store
	docs  *FedDocs
	jobs  Jobs
	clock func() time.Time
	log   *slog.Logger
}

// NewFederateWorker returns the worker d describes, or an error naming
// each of its fields that is missing.
func NewFederateWorker(d FederateDeps) (*FederateWorker, error) {
	var errs []error
	if d.Store.DB() == nil {
		errs = append(errs, errors.New("app.NewFederateWorker was given a store that store.Open did not return, "+bug))
	}
	if err := d.Docs.Made(); err != nil {
		errs = append(errs, fmt.Errorf("app.NewFederateWorker was given no FedDocs: %w", err))
	}
	if d.Jobs == nil {
		errs = append(errs, errors.New("app.NewFederateWorker was given no Jobs, "+bug))
	}
	if d.Clock == nil {
		errs = append(errs, errors.New("app.NewFederateWorker was given no clock, "+bug))
	}
	if d.Log == nil {
		errs = append(errs, errors.New("app.NewFederateWorker was given no log, "+bug))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &FederateWorker{store: d.Store, docs: d.Docs, jobs: d.Jobs, clock: d.Clock, log: d.Log}, nil
}

// Work runs the fan-out j.
func (w *FederateWorker) Work(ctx context.Context, j *river.Job[FederateArgs]) error {
	id := j.Args.Outbox
	if id <= 0 {
		return river.JobCancel(fmt.Errorf("a fan-out names the activity %d, which is none, %s", id, bug))
	}
	row, err := w.store.Queries().OutboxByID(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("an activity cannot be read from the outbox: %w", err)
	}
	if !row.FannedAt.Valid {
		done, err := w.build(ctx, row)
		if err != nil || done {
			return err
		}
	} else if j.Args.Held && j.Attempt <= 1 {
		// On its first run, a held fan-out that finds the activity fanned
		// out finds the work of the fan-out queued at once, whose own
		// retries finish it: it has nothing left to do. On a later run the
		// activity may have been fanned out by its own first run, cut
		// before its deliveries were all queued, so it queues them: one
		// queued already is not queued twice, and an inbox reached already
		// is no longer the activity's.
		return nil
	}
	return w.queue(ctx, row)
}

// build builds and stores the body of the activity row, and reports
// whether nothing is left to do: the activity has nothing to send, and is
// deleted, or it is gone.
func (w *FederateWorker) build(ctx context.Context, row storedb.Outbox) (bool, error) {
	body, err := w.docs.Body(ctx, row, time.UnixMilli(row.CreatedAt).UTC())
	if errors.Is(err, ErrNothingToSend) {
		switch OutboxKind(row.Kind) {
		case OutboxCreate, OutboxUpdate, OutboxActorUpdate:
		case OutboxDelete, OutboxAccept, OutboxReject, OutboxQuoteReject, OutboxActorDelete:
			return false, fmt.Errorf("an activity of kind %s has nothing to send, %s", row.Kind, bug)
		default:
			return false, fmt.Errorf("an activity's kind %s is none of the kinds, %s", row.Kind, bug)
		}
		return true, inTx(ctx, w.store, func(q *storedb.Queries, _ *opLog) error {
			if _, err := q.DeleteOutbox(ctx, row.ID); err != nil {
				return fmt.Errorf("an activity cannot be deleted from the outbox: %w", err)
			}
			return eraseDepartedKey(ctx, q, row.ActorID)
		})
	}
	if err != nil {
		return false, err
	}
	var n int64
	err = inTx(ctx, w.store, func(q *storedb.Queries, _ *opLog) (err error) {
		n, err = q.SetOutboxBody(ctx, storedb.SetOutboxBodyParams{
			Body: body, FannedAt: sql.NullInt64{Int64: w.clock().UnixMilli(), Valid: true}, ID: row.ID,
		})
		if err != nil {
			return fmt.Errorf("an activity's body cannot be saved in the outbox: %w", err)
		}
		return nil
	})
	return n == 0, err
}

// queue queues a delivery for each inbox the activity row has still to
// reach, a batch to a transaction, and deletes the activity when it has
// none. A delivery queued already, as when a cut fan-out runs again, is
// not queued twice; how many were is logged at debug.
func (w *FederateWorker) queue(ctx context.Context, row storedb.Outbox) error {
	var after int64
	skipped := 0
	defer func() {
		if skipped > 0 {
			w.log.DebugContext(ctx, "a fan-out found deliveries queued already", "deliveries", skipped)
		}
	}()
	for {
		var got int
		err := inSQLTx(ctx, w.store, func(tx *sql.Tx, q *storedb.Queries, _ *opLog) error {
			inboxes, err := q.OutboxInboxesOf(ctx, storedb.OutboxInboxesOfParams{OutboxID: row.ID, After: after, Max: fanOutBatch})
			if err != nil {
				return fmt.Errorf("an activity's inboxes cannot be read from the outbox: %w", err)
			}
			got = len(inboxes)
			if got == 0 && after == 0 {
				return finishOutbox(ctx, q, row.ID, row.ActorID)
			}
			for _, in := range inboxes {
				queued, err := w.jobs.InsertTx(ctx, tx, DeliverArgs{Outbox: row.ID, Inbox: in.ID})
				if err != nil {
					return err
				}
				if !queued {
					skipped++
				}
				after = in.ID
			}
			return nil
		})
		if err != nil {
			return err
		}
		if got < fanOutBatch {
			return nil
		}
	}
}

// finishOutbox deletes the activity id of the local actor actor through q
// when it is fanned out and has no inbox left to reach, and then erases
// the actor's key if it departed and has nothing more to send.
func finishOutbox(ctx context.Context, q *storedb.Queries, id, actor int64) error {
	n, err := q.DeleteOutboxIfDone(ctx, id)
	if err != nil {
		return fmt.Errorf("a finished activity cannot be deleted from the outbox: %w", err)
	}
	if n == 0 {
		return nil
	}
	return eraseDepartedKey(ctx, q, actor)
}

// eraseDepartedKey erases the key of the local actor actor through q when
// it departed and has no activity left to send.
func eraseDepartedKey(ctx context.Context, q *storedb.Queries, actor int64) error {
	if _, err := q.EraseDepartedActorKey(ctx, actor); err != nil {
		return fmt.Errorf("a departed actor's key cannot be erased: %w", err)
	}
	return nil
}
