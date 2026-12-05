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

	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/blog"
	"github.com/divbast/pisati/internal/core/post"
	"github.com/divbast/pisati/internal/store"
	"github.com/divbast/pisati/internal/store/storedb"
)

// PublishWorker runs publish-post jobs. Each decides, in one write
// transaction, by post.Due on the post and its writer's account as they
// are then: a post due now has its scheduled revision become its public
// one, is published, first public now unless it has been before, has its
// share link ended, records the tags of that revision and has its public
// search document written from it. A post due later, held because its
// writer's account is not active, not scheduled, or gone, is left as it
// is, and the job is done: it is never tried again for these. A held post
// waits, overdue, for its writer to publish or schedule it again by hand.
// As the decision and the change are one transaction, which holds the
// database's write lock, two jobs due at once publish the post once.
//
// The operator's log gets a record, at info, for each post published and
// each one held, naming it by its public ID alone.
type PublishWorker struct {
	river.WorkerDefaults[PublishArgs]

	store *store.Store
	r     *Renderer
	clock func() time.Time
	log   *slog.Logger
}

// NewPublishWorker returns the worker of publish-post jobs, which reads
// and writes posts in s, takes the plain text of each post it publishes
// with r, for its search document, takes the time of each decision from
// clock and logs to log; or an error naming each of them that is missing. It takes
// no jobs Client, so that it can be registered before the Client that
// runs it is made.
func NewPublishWorker(s *store.Store, r *Renderer, clock func() time.Time, log *slog.Logger) (*PublishWorker, error) {
	var errs []error
	if s.DB() == nil {
		errs = append(errs, errors.New("app.NewPublishWorker was given a store that store.Open did not return, "+bug))
	}
	if r == nil {
		errs = append(errs, errors.New("app.NewPublishWorker was given no Renderer, "+bug))
	}
	if clock == nil {
		errs = append(errs, errors.New("app.NewPublishWorker was given no clock, "+bug))
	}
	if log == nil {
		errs = append(errs, errors.New("app.NewPublishWorker was given no logger, "+bug))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &PublishWorker{store: s, r: r, clock: clock, log: log}, nil
}

// Work runs the job j. Arguments that name no post, which no Pisati
// queues, cancel it, as no try would do better.
func (w *PublishWorker) Work(ctx context.Context, j *river.Job[PublishArgs]) error {
	id := j.Args.Post
	if id <= 0 {
		return river.JobCancel(fmt.Errorf("a publish job names the post %d, which is none, %s", id, bug))
	}
	var verdict post.DueVerdict
	var public account.PublicID
	err := w.store.InTx(ctx, func(q *storedb.Queries) error {
		row, err := q.DuePost(ctx, int64(id))
		if errors.Is(err, sql.ErrNoRows) {
			verdict = post.DueNothing
			return nil
		}
		if err != nil {
			return fmt.Errorf("a scheduled post cannot be read from the database: %w", err)
		}
		p, writer, err := duePostOf(row)
		if err != nil {
			return err
		}
		public = p.PublicID
		now := w.clock()
		verdict = post.Due(p, writer, now)
		if verdict != post.DueNow {
			return nil
		}
		return publishScheduled(ctx, q, w.r, p, now)
	})
	if err != nil {
		return err
	}
	switch verdict {
	case post.DueNow:
		w.log.InfoContext(ctx, "a scheduled post was published", "post", public.String())
	case post.DueHeld:
		w.log.InfoContext(ctx, "a scheduled post was held, as its writer's account is not active", "post",
			public.String())
	case post.DueLater, post.DueNothing:
	}
	return nil
}

// duePostOf returns row as the post it is and its writer's account's
// state.
func duePostOf(row storedb.DuePostRow) (post.Post, account.State, error) {
	p, errs := settingsOf(postColumns{
		publicID: row.PublicID, kind: row.Kind, state: row.State, slug: row.Slug, date: row.WriterDate,
		scheduled: row.ScheduledAt, first: row.FirstPublicAt, menu: row.MenuPlace,
	})
	p.ID, p.Blog = post.ID(row.ID), blog.ID(row.BlogID)
	var ok bool
	if p.Version, ok = versionOf(row.Version); !ok {
		errs = append(errs, errors.New("its version is not one"))
	}
	writer, err := account.ParseState(row.WriterState)
	if err != nil {
		errs = append(errs, err)
	}
	if err := errors.Join(errs...); err != nil {
		return post.Post{}, 0, fmt.Errorf("a scheduled post in the database cannot be read: %w", err)
	}
	return p, writer, nil
}

// publishScheduled publishes the scheduled post p at now, through q: its
// scheduled revision becomes its public one, any earlier public one a
// saved one; it is published, first public now unless it has been
// before; its share link is ended; storeState stores it, with the tags
// of its new public revision; and its public search document is written
// from that revision, its text taken with r.
func publishScheduled(ctx context.Context, q *storedb.Queries, r *Renderer, p post.Post, now time.Time) error {
	id := int64(p.ID)
	rev, err := q.RevisionOfRole(ctx, storedb.RevisionOfRoleParams{PostID: id, Role: post.RoleScheduled.String()})
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("the scheduled post %s has no scheduled revision, %s", p.PublicID, bug)
	}
	if err != nil {
		return fmt.Errorf("a post's scheduled revision cannot be read from the database: %w", err)
	}
	if _, err := q.RetireRevision(ctx, storedb.RetireRevisionParams{PostID: id, Role: post.RolePublic.String()}); err != nil {
		return fmt.Errorf("a post's public revision cannot be made a saved one in the database: %w", err)
	}
	switch n, err := q.SetRevisionRole(ctx, storedb.SetRevisionRoleParams{Role: post.RolePublic.String(), ID: rev.ID}); {
	case err != nil:
		return fmt.Errorf("a post's scheduled revision cannot be made its public one in the database: %w", err)
	case n != 1:
		return fmt.Errorf("making the scheduled revision of the post %s, which the transaction read, public changed "+
			"%d rows, not 1, %s", p.PublicID, n, bug)
	}
	if _, err := q.DeleteShare(ctx, id); err != nil {
		return fmt.Errorf("a post's share link cannot be deleted from the database: %w", err)
	}
	if err := storeState(ctx, q, id, int64(p.Blog), post.PublishDue(p, now), now); err != nil {
		return err
	}
	if err := blogsChanged(ctx, q, now, int64(p.Blog)); err != nil {
		return err
	}
	return indexPublic(ctx, q, r, id)
}
