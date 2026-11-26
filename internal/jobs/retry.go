// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package jobs

import (
	"context"
	"encoding/binary"
	"io"
	"log/slog"
	"sync"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

// retryPolicy is River's retry policy under Options' backoff: a job whose
// attempt failed is tried again Options.backoff after the Client's clock
// says it failed, jittered with a number read from rnd. River's rescuer
// uses it too, for a try it gives back.
type retryPolicy struct {
	clock func() time.Time
	opts  Options
	log   *slog.Logger

	// mu guards rnd, as an io.Reader need not be safe for concurrent use,
	// and planned.
	mu  sync.Mutex
	rnd io.Reader
	// planned holds the wait the error handler logged for each failed
	// try, until NextRetry, which River calls next for that try, takes
	// it: so the wait logged is the wait scheduled.
	planned map[try]time.Duration
}

// try names one attempt of a job.
type try struct {
	job     int64
	attempt int
}

// newRetryPolicy returns the retry policy under opts, reading clock, its
// jitter from rnd, and logging to log.
func newRetryPolicy(clock func() time.Time, opts Options, rnd io.Reader, log *slog.Logger) *retryPolicy {
	return &retryPolicy{clock: clock, opts: opts, log: log, rnd: rnd, planned: map[try]time.Duration{}}
}

// plan returns how long job, whose attempt job.Attempt failed, waits to be
// tried again, and keeps it for NextRetry.
func (p *retryPolicy) plan(job *rivertype.JobRow) time.Duration {
	wait := p.opts.backoff(int64(job.Attempt), p.jitter())
	p.mu.Lock()
	defer p.mu.Unlock()
	p.planned[try{job: job.ID, attempt: job.Attempt}] = wait
	return wait
}

// NextRetry returns when job, whose attempt job.Attempt failed, is tried
// again: after the wait plan gave the error handler, or, for a try that
// River's rescuer gives back, which no handler saw, after a wait of its
// own.
func (p *retryPolicy) NextRetry(job *rivertype.JobRow) time.Time {
	key := try{job: job.ID, attempt: job.Attempt}
	p.mu.Lock()
	wait, ok := p.planned[key]
	delete(p.planned, key)
	p.mu.Unlock()
	if !ok {
		wait = p.opts.backoff(int64(job.Attempt), p.jitter())
	}
	return p.clock().Add(wait)
}

// jitter returns, for the backoff, a function giving a number in [0, 1)
// read from the random source, or nil, for no jitter, when the source
// cannot be read. River gives the policy no context to log the failure
// with.
func (p *retryPolicy) jitter() func() float64 {
	var b [8]byte
	p.mu.Lock()
	_, err := io.ReadFull(p.rnd, b[:])
	p.mu.Unlock()
	if err != nil {
		p.log.Warn("random source unreadable, so the wait before a job's next try is not varied at random", "error", err)
		return nil
	}
	// The top 53 bits over 2^53: exact as a float64, and below 1.
	u := float64(binary.BigEndian.Uint64(b[:])>>11) / (1 << 53)
	return func() float64 { return u }
}

// errorHandler is River's error handler. A worker that panicked has its
// job cancelled at once, kept as a discarded job is: a panic is a bug,
// which trying again would only repeat. The panic is logged with the job's
// kind, ID and attempt, the stack, and what describePanic says of its
// value, never the value itself; River keeps its value and stack with the
// job.
//
// A job whose worker returned an error is left to the retry policy, and
// logged: as a warning while another try follows, with the wait the policy
// plans for it, and as an error once its attempts are used up, when River
// discards it. River calls neither for a try that the stop cut off, nor
// for a job its worker cancelled, which the worker middleware logs.
type errorHandler struct {
	policy *retryPolicy
	log    *slog.Logger
}

func (h errorHandler) HandleError(ctx context.Context, job *rivertype.JobRow, err error) *river.ErrorHandlerResult {
	if job.Attempt < job.MaxAttempts {
		h.log.WarnContext(ctx, "job will be tried again", "kind", job.Kind, "job_id", job.ID, "attempt", job.Attempt,
			"retry_in", h.policy.plan(job).String(), "error", loggedError(err.Error()))
		return nil
	}
	logFailed(ctx, h.log, job, err.Error())
	return nil
}

func (h errorHandler) HandlePanic(ctx context.Context, job *rivertype.JobRow, panicVal any, trace string) *river.ErrorHandlerResult {
	h.log.ErrorContext(ctx, "job handler crashed with a panic", "kind", job.Kind, "job_id", job.ID,
		"attempt", job.Attempt, "panic", describePanic(panicVal), "stack", trace)
	return &river.ErrorHandlerResult{SetCancelled: true}
}

// logFailed logs that job, whose try failed with the error message why,
// will not be tried again.
func logFailed(ctx context.Context, log *slog.Logger, job *rivertype.JobRow, why string) {
	log.ErrorContext(ctx, "job marked as failed: it will not be tried again", "kind", job.Kind, "job_id", job.ID,
		"attempt", job.Attempt, "error", loggedError(why))
}
