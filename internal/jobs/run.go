// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package jobs

import (
	"context"
	"errors"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/pisati-platform/pisati/internal/explain"
)

// Run runs the jobs in the Client's job tables until ctx ends, then stops
// within Options.Drain. River polls for the jobs due every Options.Poll,
// runs up to Options.Workers at once, each under its worker and the
// Options.JobTimeout of a try, and records each outcome: completed; tried
// again after the backoff, until Options.MaxAttempts have failed and River
// discards it; or, for a worker that panicked, cancelled at once. Its
// services run beside the tries, once River has elected itself to lead,
// as one Pisati alone runs on a database: every 30 s, the rescuer gives
// back each try that began more than Options.RescueAfter ago, as one a
// stopped process left running, its try counted, and the cleaner deletes
// the jobs past Options.KeepDone or Options.KeepDead.
//
// The tries run under context.WithoutCancel(ctx), so that ctx's end does
// not cut them short. Once ctx has ended, River takes no new job, and the
// tries still running go on for Drain less Options.Reserve, after which
// River ends their contexts with context.Canceled. A try that then returns
// an error, of whatever kind, is given back as a free retry: ready at
// once, its attempt not counted, as being cut off says nothing of the job.
// One that returns nil all the same is completed, and one that panics,
// cancelled.
//
// Run returns once River has stopped, and every goroutine River started
// has returned, or once Drain has passed since ctx ended, whichever comes
// first. A try still running then, its worker ignoring its context, is
// logged, and left to River's goroutines, which end with Pisati's process
// just after: the job stays running, and River's rescuer gives it back at
// a later start, once RescueAfter has passed since it began.
//
// Run returns nil once it has stopped because ctx ended, even at the
// deadline. It returns an error at once, running nothing, for a Client
// that New did not make, or one Run has been called on before: a Client
// runs once. It returns an error too when River cannot start.
func (c *Client) Run(ctx context.Context) error {
	if c == nil || c.river == nil {
		return errors.New("jobs.Client.Run was called on a Client that jobs.New did not make, which is a bug in Pisati")
	}
	if !c.ran.CompareAndSwap(false, true) {
		return errors.New("jobs.Client.Run was called on a Client that has run already, which is a bug in Pisati: a " +
			"Client runs once")
	}
	if err := c.river.Start(context.WithoutCancel(ctx)); err != nil {
		return explain.Wrap(err, "Pisati cannot start running its jobs")
	}
	<-ctx.Done()
	c.stopping.Store(true)
	// River's soft stop, Options.Drain less Options.Reserve, runs from
	// Stop's call; its hard stop, and the outcomes it records, within the
	// rest of the one deadline.
	deadline, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.opts.Drain)
	defer cancel()
	if err := c.river.Stop(deadline); err != nil {
		c.log.WarnContext(ctx, "jobs still running at the stop deadline were left unfinished: each runs again after "+
			"Pisati next starts, once its try is older than the rescue time", "waited", c.opts.Drain.String(),
			"rescue_after", c.opts.RescueAfter.String())
	}
	return nil
}

// workerMiddleware is River's worker middleware. It gives back a try the
// stop cut off: one whose context River ended with context.Canceled while
// Run stops. River would give one back itself only if its worker returned
// that error, and not one of the worker's own, such as SQLite's for a
// query the context interrupted. A JobSnooze of 0 makes the job ready at
// once, and River takes back the attempt the try counted.
//
// It logs a job its worker cancelled with river.JobCancel, River's way to
// say that no try can succeed, as one that will not be tried again: River
// logs it below what Pisati takes from River, and calls no error handler
// for it. A try that panics never returns here.
type workerMiddleware struct {
	river.MiddlewareDefaults
	client *Client
}

func (m *workerMiddleware) Work(ctx context.Context, job *rivertype.JobRow, doInner func(context.Context) error) error {
	err := doInner(ctx)
	// A try's time limit ends only the context River gives the worker,
	// inside doInner, so a try that ran out of time ends with its error,
	// and counts.
	if err != nil && m.client.stopping.Load() && errors.Is(ctx.Err(), context.Canceled) {
		return river.JobSnooze(0)
	}
	if cancelled, ok := errors.AsType[*rivertype.JobCancelError](err); ok {
		var why string
		if inner := cancelled.Unwrap(); inner != nil {
			why = inner.Error()
		}
		logFailed(ctx, m.client.log, job, why)
	}
	return err
}
