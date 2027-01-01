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

	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// announceBatch is how many blogs' actor Updates an announcement queues
// in one transaction.
const announceBatch = fanOutBatch

// AnnounceArgs are the arguments of the job that tells the followers of
// every blog on the fediverse that its actor changed, as a change of the
// site's mode changes every actor's addresses. It is queued once while
// one waits.
type AnnounceArgs struct{}

// Kind returns announce-actors, the kind River runs AnnounceWorker for.
func (AnnounceArgs) Kind() string { return "announce-actors" }

// WaitingOnce marks an announcement as queued once while one waits.
func (AnnounceArgs) WaitingOnce() {}

// QueueAnnounce queues, through j, the announcement of every actor, when
// federation is on and the mode the actors were last announced under,
// as the database records it, is not m, the site's mode now: none yet
// counts as another. It reports whether it queued it. serve calls it as
// it starts, since the mode changes only with a restart.
func QueueAnnounce(ctx context.Context, s *store.Store, j Jobs, m site.Mode) (bool, error) {
	if m.String() == "" {
		return false, fmt.Errorf("app.QueueAnnounce was given a site mode that is none of the modes, %s", bug)
	}
	var queued bool
	err := s.InSQLTx(ctx, func(tx *sql.Tx, q *storedb.Queries) error {
		due, err := announceDue(ctx, q, m)
		if err != nil || !due {
			return err
		}
		queued, err = j.InsertTx(ctx, tx, AnnounceArgs{})
		return err
	})
	if err != nil {
		return false, err
	}
	return queued, nil
}

// announceDue reports, through q, whether federation is on and the mode
// the actors were last announced under is not m.
func announceDue(ctx context.Context, q *storedb.Queries, m site.Mode) (bool, error) {
	row, err := q.FederationSettings(ctx)
	if err != nil {
		return false, fmt.Errorf("the site's federation settings cannot be read from the database: %w", err)
	}
	return row.Federation == 1 && row.FederatedMode != m.String(), nil
}

// AnnounceDeps is what NewAnnounceWorker builds an AnnounceWorker from,
// each required: the store; Jobs, which queues the fan-outs (jobs.Running
// in Pisati); Mode, the site's mode now; Clock, when each Update is made;
// and Log, the operator's log.
type AnnounceDeps struct {
	Store *store.Store
	Jobs  Jobs
	Mode  site.Mode
	Clock func() time.Time
	Log   *slog.Logger
}

// AnnounceWorker runs announcements. Each, while federation is on and
// the mode the actors were last announced under is not the site's,
// queues the actor Update of every blog that is on the fediverse and has
// a follower, announceBatch blogs to a transaction, made at the time it
// runs, so that no receiver takes it for an Update it had; then it
// records the site's mode. One cut off between batches runs again in
// full, which sends the first batches' Updates twice, each harmless.
type AnnounceWorker struct {
	river.WorkerDefaults[AnnounceArgs]

	store *store.Store
	jobs  Jobs
	mode  site.Mode
	clock func() time.Time
	log   *slog.Logger
}

// NewAnnounceWorker returns the worker d describes, or an error naming
// each of its fields that is missing.
func NewAnnounceWorker(d AnnounceDeps) (*AnnounceWorker, error) {
	var errs []error
	if d.Store.DB() == nil {
		errs = append(errs, errors.New("app.NewAnnounceWorker was given a store that store.Open did not return, "+bug))
	}
	if d.Jobs == nil {
		errs = append(errs, errors.New("app.NewAnnounceWorker was given no Jobs, "+bug))
	}
	if d.Mode.String() == "" {
		errs = append(errs, errors.New("app.NewAnnounceWorker was given a site mode that is none of the modes, "+bug))
	}
	if d.Clock == nil {
		errs = append(errs, errors.New("app.NewAnnounceWorker was given no clock, "+bug))
	}
	if d.Log == nil {
		errs = append(errs, errors.New("app.NewAnnounceWorker was given no logger, "+bug))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &AnnounceWorker{store: d.Store, jobs: d.Jobs, mode: d.Mode, clock: d.Clock, log: d.Log}, nil
}

// Work runs an announcement.
func (w *AnnounceWorker) Work(ctx context.Context, _ *river.Job[AnnounceArgs]) error {
	now := w.clock()
	var after int64
	sent := 0
	for {
		var ids []int64
		done := false
		err := w.store.InSQLTx(ctx, func(tx *sql.Tx, q *storedb.Queries) error {
			due, err := announceDue(ctx, q, w.mode)
			if err != nil || !due {
				done = true
				return err
			}
			if ids, err = q.AnnouncedBlogs(ctx, storedb.AnnouncedBlogsParams{After: after, Max: announceBatch}); err != nil {
				return fmt.Errorf("the blogs to announce cannot be read from the database: %w", err)
			}
			for _, id := range ids {
				if err := queueActorUpdate(ctx, tx, q, w.jobs, blog.ID(id), now); err != nil {
					return err
				}
			}
			if len(ids) < announceBatch {
				done = true
				if _, err := q.SetFederatedMode(ctx, w.mode.String()); err != nil {
					return fmt.Errorf("the mode the actors were announced under cannot be saved in the database: %w", err)
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		sent += len(ids)
		if done {
			break
		}
		after = ids[len(ids)-1]
	}
	if sent > 0 {
		w.log.InfoContext(ctx, "the blogs' actors were announced under the site's mode", "mode", w.mode.String(),
			"blogs", sent)
	}
	return nil
}
