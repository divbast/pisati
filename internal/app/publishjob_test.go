// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/riverqueue/river"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/jobs"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// The publish worker's records, as the operator's log holds them.
const (
	publishedMsg = "a scheduled post was published"
	heldMsg      = "a scheduled post was held"
)

// pubEnv is a post world inside a synctest bubble whose posts queue
// their publish jobs on a jobs Client, and whose jobs run, in the windows
// between start and stop, on a Client of their own with the real publish
// worker, reading the bubble's clock. A Client polls every pubPoll, which
// costs real time in the bubble, so each runs only around the times a
// row looks at. Times are given from t0, when the bubble began; due is
// the hour the rows schedule their posts for.
type pubEnv struct {
	w      *postWorld
	alice  blogWriter
	posts  *app.Posts
	logs   *logBuffer
	log    *slog.Logger
	t0     time.Time
	cancel context.CancelFunc
	done   chan error
}

const due = time.Hour

// pubPoll is how often the env's Clients poll.
const pubPoll = 10 * time.Second

// newPubEnv returns the env of w and alice, in the bubble the caller
// runs in, with no Client running.
func newPubEnv(t *testing.T, w *postWorld, alice blogWriter) *pubEnv {
	t.Helper()
	e := &pubEnv{w: w, alice: alice, logs: &logBuffer{}, t0: time.Now()}
	e.log = slog.New(slog.NewJSONHandler(e.logs, nil))
	shares, err := app.NewShares(app.SharesDeps{Store: w.s, Log: w.log, Clock: time.Now, Rand: rand.Reader})
	if err != nil {
		t.Fatalf("NewShares: %v", err)
	}
	posts, err := app.NewPosts(app.PostsDeps{
		Store: w.s, Renderer: w.renderer, Blogs: w.blogs, Shares: shares, Jobs: e.client(t), Clock: time.Now,
		Rand: rand.Reader, Base: baseURL(t, httpsBase),
	})
	if err != nil {
		t.Fatalf("NewPosts: %v", err)
	}
	e.posts = posts
	return e
}

// client returns a new jobs Client of the env's store with the real
// publish worker, the rerender worker, which a move queues for, and the
// index worker, which every write of a working copy queues for. It
// draws with the world's renderer, made outside the bubble: compiling
// Temml again for each row would only slow the test.
func (e *pubEnv) client(t *testing.T) *jobs.Client {
	t.Helper()
	rw, err := app.NewRerenderWorker(e.w.renderer)
	if err != nil {
		t.Fatal(err)
	}
	pw, err := app.NewPublishWorker(app.PublishDeps{
		Store: e.w.s, Renderer: e.w.renderer, Jobs: jobs.Running{}, Base: baseURL(t, httpsBase), Clock: time.Now,
		Log: e.log,
	})
	if err != nil {
		t.Fatalf("NewPublishWorker: %v", err)
	}
	iw, err := app.NewIndexWorker(e.w.renderer)
	if err != nil {
		t.Fatal(err)
	}
	workers := river.NewWorkers()
	if err := errors.Join(river.AddWorkerSafely(workers, rw), river.AddWorkerSafely(workers, pw),
		river.AddWorkerSafely(workers, iw)); err != nil {
		t.Fatal(err)
	}
	// Each window runs a Client for 40 s around a time, and the rows look
	// at what was published within a minute of it: a poll every 10 s,
	// rather than Pisati's every second, still runs each job inside its
	// window, with a tenth of the polls, each a query on every queue.
	opts := jobs.DefaultOptions()
	opts.Poll = pubPoll
	c, err := jobs.New(jobs.Deps{
		Store: e.w.s, Workers: workers, Clock: time.Now, Rand: rand.Reader, Log: e.log, Options: opts,
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// start runs a new Client until stop.
func (e *pubEnv) start(t *testing.T) {
	t.Helper()
	c := e.client(t)
	ctx, cancel := context.WithCancel(t.Context())
	e.cancel, e.done = cancel, make(chan error, 1)
	go func() { e.done <- c.Run(ctx) }()
}

// stop stops the running Client, if any, failing the test if Run
// failed.
func (e *pubEnv) stop(t *testing.T) {
	t.Helper()
	if e.cancel == nil {
		return
	}
	e.cancel()
	if err := <-e.done; err != nil {
		t.Errorf("Run: %v", err)
	}
	e.cancel = nil
}

// around runs a Client from 10 s before t0 + d to 30 s after it, and
// calls before 1 s before t0 + d, if it is not nil, and after once the
// window ends.
func (e *pubEnv) around(t *testing.T, d time.Duration, before, after func()) {
	t.Helper()
	e.until(d - 10*time.Second)
	e.start(t)
	e.until(d - time.Second)
	if before != nil {
		before()
	}
	e.until(d + 30*time.Second)
	e.stop(t)
	after()
}

// until sleeps until t0 + d.
func (e *pubEnv) until(d time.Duration) {
	time.Sleep(time.Until(e.t0.Add(d)))
}

// local returns t0 + d as a datetime-local field gives it, in the zone
// of the blog blog.
func (e *pubEnv) local(t *testing.T, blog account.PublicID, d time.Duration) string {
	t.Helper()
	var zone string
	if err := e.w.s.DB().QueryRowContext(t.Context(), `SELECT time_zone FROM blogs WHERE public_id = ?`,
		blog.String()).Scan(&zone); err != nil {
		t.Fatal(err)
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		t.Fatal(err)
	}
	return e.t0.Add(d).In(loc).Format("2006-01-02T15:04")
}

// schedule makes, in alice's blog blog, a post of body published for
// t0 + due, and returns its ID; it is then at version 1.
func (e *pubEnv) schedule(t *testing.T, blog account.PublicID, body string) account.PublicID {
	t.Helper()
	ed := text(body)
	ed.Date = formDate(e.local(t, blog, due))
	id, res, err := created(e.posts.Create(t.Context(), e.w.sess(t, e.alice), blog, newKey(t), ed, app.HowPublish))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	s := wantSaved(t, "Create", res, 1)
	if _, ok := s.State.(post.Scheduled); !ok {
		t.Fatalf("Create left the post %T, want scheduled", s.State)
	}
	return id
}

// save saves ed as h on base for alice, failing the test unless it is
// saved.
func (e *pubEnv) save(t *testing.T, id account.PublicID, base post.Version, ed app.Edit, h app.How) {
	t.Helper()
	res, err := e.posts.Save(t.Context(), e.w.sess(t, e.alice), id, base, ed, h)
	if err != nil {
		t.Fatalf("Save(%s on %d): %v", h, base, err)
	}
	wantSaved(t, "Save("+h.String()+")", res, base+1)
}

// reschedule publishes body for t0 + d, on base, in alice's first blog.
func (e *pubEnv) reschedule(t *testing.T, id account.PublicID, base post.Version, body string, d time.Duration) {
	t.Helper()
	ed := text(body)
	ed.Date = formDate(e.local(t, e.alice.blog.PublicID, d))
	e.save(t, id, base, ed, app.HowPublish)
}

// wantState fails the test unless the post id is in the state state.
func (e *pubEnv) wantState(t *testing.T, when string, id account.PublicID, state string) postRow {
	t.Helper()
	r := e.w.row(t, id)
	if r.state != state {
		t.Errorf("%s: the post is %s, want %s", when, r.state, state)
	}
	return r
}

// wantWaiting fails the test unless the post id is still scheduled, and
// the job that publishes it is due at t0 + d, to the millisecond, with
// no job of the post due before then. A Client polls every pubPoll, so a
// job due a few seconds early could run after the check that the post is
// still scheduled: the job's own time shows such a job, however early.
func (e *pubEnv) wantWaiting(t *testing.T, when string, id account.PublicID, d time.Duration) {
	t.Helper()
	e.wantState(t, when, id, "scheduled")
	rows, err := e.w.s.DB().QueryContext(t.Context(), `SELECT scheduled_at FROM river_job
		WHERE kind = 'publish-post' AND state IN ('available', 'scheduled', 'retryable')
		AND json_extract(args, '$.post') = (SELECT id FROM posts WHERE public_id = ?)`, id.String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			t.Error(err)
		}
	}()
	at, onTime := e.t0.Add(d), 0
	for rows.Next() {
		var due time.Time
		if err := rows.Scan(&due); err != nil {
			t.Fatal(err)
		}
		switch {
		case due.Before(at):
			t.Errorf("%s: a job of the post is due at %v, before its time, %v", when, due.UTC(), at.UTC())
		case due.Equal(at):
			onTime++
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if onTime != 1 {
		t.Errorf("%s: %d jobs of the post are due at %v, want one", when, onTime, at.UTC())
	}
}

// wantPublishedAt fails the test unless the post id is published, first
// public within the minute that begins at t0 + d, and returns its row.
func (e *pubEnv) wantPublishedAt(t *testing.T, when string, id account.PublicID, d time.Duration) postRow {
	t.Helper()
	r := e.wantState(t, when, id, "published")
	from := e.t0.Add(d)
	first := time.UnixMilli(r.firstPublic.Int64)
	if !r.firstPublic.Valid || first.Before(from) || !first.Before(from.Add(time.Minute)) {
		t.Errorf("%s: first public at %v (%v), want within a minute of %v", when, first, r.firstPublic.Valid, from)
	}
	return r
}

// wantOnePublic fails the test unless the post id has exactly one public
// revision, and none scheduled, of the text body.
func (e *pubEnv) wantOnePublic(t *testing.T, id account.PublicID, body string) {
	t.Helper()
	var public []revisionRow
	for _, r := range e.w.revisions(t, id) {
		switch r.role {
		case "public":
			public = append(public, r)
		case "scheduled":
			t.Errorf("the post still has a scheduled revision, %q", r.body)
		}
	}
	if len(public) != 1 || public[0].body != body {
		t.Errorf("the public revisions are %+v, want one of %q", public, body)
	}
}

// wantPublishes fails the test unless the worker logged n publications,
// each naming the post id by its public ID, and logged nothing failed.
func (e *pubEnv) wantPublishes(t *testing.T, id account.PublicID, n int) {
	t.Helper()
	recs := logRecords(t, e.logs, publishedMsg)
	if len(recs) != n {
		t.Errorf("logged %d publications, want %d:\n%s", len(recs), n, e.logs.String())
	}
	for _, rec := range recs {
		if rec["post"] != id.String() || rec["level"] != "INFO" {
			t.Errorf("a publication logged %v, want post %s at INFO", rec, id)
		}
	}
	for _, level := range []string{`"level":"WARN"`, `"level":"ERROR"`} {
		if strings.Contains(e.logs.String(), level) {
			t.Errorf("the jobs logged at %s:\n%s", level, e.logs.String())
		}
	}
}

// wantJobsDone fails the test unless there are n publish jobs, each
// completed: none tried again or given up on.
func (e *pubEnv) wantJobsDone(t *testing.T, n int) {
	t.Helper()
	rows, err := e.w.s.DB().QueryContext(t.Context(), `SELECT state, attempt FROM river_job WHERE kind = 'publish-post'
		ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	var got int
	for rows.Next() {
		var state string
		var attempt int
		if err := rows.Scan(&state, &attempt); err != nil {
			t.Fatal(errors.Join(err, rows.Close()))
		}
		if state != "completed" || attempt != 1 {
			t.Errorf("a publish job is %s after %d tries, want completed after 1", state, attempt)
		}
		got++
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		t.Fatal(err)
	}
	if got != n {
		t.Errorf("%d publish jobs, want %d", got, n)
	}
}

// publishJobHeldWhileDisabled: a post whose writer is disabled at its
// time is held, logged once, and waits, overdue, once its writer is
// enabled again.
func publishJobHeldWhileDisabled(t *testing.T, e *pubEnv, _ account.PublicID) {
	id := e.schedule(t, e.alice.blog.PublicID, "Held")
	e.until(due - time.Minute)
	if err := e.w.accounts.Disable(t.Context(), app.ByOperator{}, e.alice.acct.Username); err != nil {
		t.Fatalf("Disable: %v", err)
	}
	e.around(t, due, nil, func() { e.wantState(t, "at t", id, "scheduled") })
	if got := e.w.roles(t, id); len(got) != 1 || got[0] != "scheduled" {
		t.Errorf("a held post's revisions are %v, want one scheduled", got)
	}
	held := logRecords(t, e.logs, heldMsg)
	if len(held) != 1 || held[0]["post"] != id.String() || held[0]["reason"] != "writer-off" {
		t.Errorf("logged the hold %v, want once, naming the post and writer-off", held)
	}
	if err := e.w.accounts.Enable(t.Context(), app.ByOperator{}, e.alice.acct.Username); err != nil {
		t.Fatalf("Enable: %v", err)
	}
	// Enabled again, the post waits for its writer: the job is
	// not tried again.
	e.around(t, due+2*time.Minute, nil, func() {
		e.wantState(t, "after Enable", id, "scheduled")
	})
	e.alice.value = renewWith(t, e.w.sessions, e.alice.acct.ID, auth.MethodPasswordTOTP, firefoxOnMac).Value
	list, err := e.posts.ListBlog(t.Context(), e.w.sess(t, e.alice), e.alice.blog.PublicID, app.GroupPages{})
	if err != nil {
		t.Fatalf("ListBlog: %v", err)
	}
	if len(list.Scheduled.Posts) != 1 || list.Scheduled.Posts[0].PublicID != id || !list.Scheduled.Posts[0].Overdue {
		t.Errorf("the scheduled posts are %+v, want the held post, overdue", list.Scheduled.Posts)
	}
	view, err := e.posts.Get(t.Context(), e.w.sess(t, e.alice), id)
	if err != nil || !view.Overdue {
		t.Errorf("Get = overdue %v, %v; want overdue", view.Overdue, err)
	}
	e.wantPublishes(t, id, 0)
	e.wantJobsDone(t, 1)
}

// publishJobHeldWhileSuspended: a post whose blog is suspended at its
// time is held, logged once, and waits, overdue, once the suspension is
// lifted, as after its writer is enabled again.
func publishJobHeldWhileSuspended(t *testing.T, e *pubEnv, _ account.PublicID) {
	id := e.schedule(t, e.alice.blog.PublicID, "Held")
	e.until(due - time.Minute)
	exec(t, e.w.s, `UPDATE blogs SET standing = 'suspended' WHERE id = ?`, int64(e.alice.blog.ID))
	e.around(t, due, nil, func() { e.wantState(t, "at t", id, "scheduled") })
	if held := logRecords(t, e.logs, heldMsg); len(held) != 1 || held[0]["post"] != id.String() ||
		held[0]["reason"] != "suspended" {
		t.Errorf("logged the hold %v, want once, naming the post and suspended", held)
	}
	exec(t, e.w.s, `UPDATE blogs SET standing = 'normal' WHERE id = ?`, int64(e.alice.blog.ID))
	e.around(t, due+2*time.Minute, nil, func() { e.wantState(t, "after the lift", id, "scheduled") })
	e.wantPublishes(t, id, 0)
	e.wantJobsDone(t, 1)
}

// TestPublishJobDecides: a scheduled post publishes once, at the last
// time set, with the copy that was scheduled, never early, never while
// its writer's account is off or its blog suspended, and never once it
// is gone, whatever happens to it before its time.
func TestPublishJobDecides(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	rows := []struct {
		name string
		// before runs outside the bubble, to make what the row needs
		// that the bubble may not: a second blog.
		before func(t *testing.T, w *postWorld, alice blogWriter) account.PublicID
		run    func(t *testing.T, e *pubEnv, blog account.PublicID)
	}{
		{name: "scheduled for t publishes at t, once, with the scheduled copy", run: func(t *testing.T, e *pubEnv,
			_ account.PublicID,
		) {
			id := e.schedule(t, e.alice.blog.PublicID, "Scheduled text #first")
			e.save(t, id, 1, text("Typed after"), app.HowAutosave)
			e.save(t, id, 2, text("Saved after #later"), app.HowSave)
			e.around(t, due, func() { e.wantWaiting(t, "just before t", id, due) }, func() {
				r := e.wantPublishedAt(t, "at t", id, due)
				e.wantOnePublic(t, id, "Scheduled text #first")
				if r.body != "Saved after #later" {
					t.Errorf("the working copy is %q, want the one saved after", r.body)
				}
			})
			if got := e.w.tags(t, id); len(got) != 1 || got[0] != "first" {
				t.Errorf("the post records the tags %v, want the scheduled copy's, [first]", got)
			}
			if strings.Contains(e.logs.String(), "Scheduled text") || strings.Contains(e.logs.String(), "after") {
				t.Errorf("the log names the post's text:\n%s", e.logs.String())
			}
			e.wantPublishes(t, id, 1)
			e.wantJobsDone(t, 1)
		}},
		{name: "rescheduled from t to t+1h publishes at t+1h alone", run: func(t *testing.T, e *pubEnv,
			_ account.PublicID,
		) {
			id := e.schedule(t, e.alice.blog.PublicID, "Moved on")
			e.reschedule(t, id, 1, "Moved on", 2*due)
			e.around(t, due, nil, func() { e.wantState(t, "at t", id, "scheduled") })
			e.around(t, 2*due, func() { e.wantWaiting(t, "just before t+1h", id, 2*due) }, func() {
				e.wantPublishedAt(t, "at t+1h", id, 2*due)
			})
			e.wantOnePublic(t, id, "Moved on")
			e.wantPublishes(t, id, 1)
			// The second job was queued beside the first, which found the
			// post due later and did nothing.
			e.wantJobsDone(t, 2)
		}},
		{name: "an embargoed post saved with a later date publishes then, never at its old time", run: func(t *testing.T,
			e *pubEnv, _ account.PublicID,
		) {
			id := e.schedule(t, e.alice.blog.PublicID, "Embargoed")
			ed := text("Embargoed, typed since")
			ed.Date = formDate(e.local(t, e.alice.blog.PublicID, 2*due))
			e.save(t, id, 1, ed, app.HowSave)
			if r := e.w.row(t, id); !r.scheduled.Valid || r.scheduled.Int64 != e.t0.Add(2*due).Truncate(time.Minute).UnixMilli() {
				t.Errorf("the post is scheduled at %v, want t+1h", r.scheduled)
			}
			e.around(t, due, nil, func() { e.wantState(t, "at its old time", id, "scheduled") })
			e.around(t, 2*due, func() { e.wantWaiting(t, "just before t+1h", id, 2*due) }, func() {
				e.wantPublishedAt(t, "at t+1h", id, 2*due)
			})
			// What publishes is the text scheduled, not the one saved.
			e.wantOnePublic(t, id, "Embargoed")
			e.wantPublishes(t, id, 1)
			e.wantJobsDone(t, 2)
		}},
		{name: "a scheduled post saved with a past date keeps its time", run: func(t *testing.T, e *pubEnv,
			_ account.PublicID,
		) {
			id := e.schedule(t, e.alice.blog.PublicID, "Kept")
			ed := text("Kept")
			ed.Date = formDate(e.local(t, e.alice.blog.PublicID, -due))
			e.save(t, id, 1, ed, app.HowSave)
			e.around(t, due, func() { e.wantWaiting(t, "just before t", id, due) }, func() {
				e.wantPublishedAt(t, "at t", id, due)
			})
			e.wantOnePublic(t, id, "Kept")
			e.wantJobsDone(t, 1)
		}},
		{name: "rescheduled to t+1h, then back to t+30m, publishes at t+30m alone", run: func(t *testing.T,
			e *pubEnv, _ account.PublicID,
		) {
			id := e.schedule(t, e.alice.blog.PublicID, "Back again")
			e.reschedule(t, id, 1, "Back again", 2*due)
			e.reschedule(t, id, 2, "Back again", due+30*time.Minute)
			e.around(t, due, nil, func() { e.wantState(t, "at t", id, "scheduled") })
			var first sql.NullInt64
			e.around(t, due+30*time.Minute, func() { e.wantWaiting(t, "just before t+30m", id, due+30*time.Minute) }, func() {
				first = e.wantPublishedAt(t, "at t+30m", id, due+30*time.Minute).firstPublic
			})
			e.around(t, 2*due, nil, func() {
				if r := e.wantState(t, "at t+1h", id, "published"); r.firstPublic != first {
					t.Errorf("at t+1h the post was first public at %v, want %v still", r.firstPublic, first)
				}
			})
			e.wantOnePublic(t, id, "Back again")
			e.wantPublishes(t, id, 1)
			e.wantJobsDone(t, 3)
		}},
		{name: "scheduled twice for t publishes once", run: func(t *testing.T, e *pubEnv, _ account.PublicID) {
			id := e.schedule(t, e.alice.blog.PublicID, "Twice")
			e.reschedule(t, id, 1, "Twice", due)
			e.around(t, due, nil, func() { e.wantPublishedAt(t, "at t", id, due) })
			e.wantOnePublic(t, id, "Twice")
			e.wantPublishes(t, id, 1)
			e.wantJobsDone(t, 2)
		}},
		{name: "unscheduled publishes nothing", run: func(t *testing.T, e *pubEnv, _ account.PublicID) {
			id := e.schedule(t, e.alice.blog.PublicID, "Not now")
			e.save(t, id, 1, text("Not now"), app.HowUnpublish)
			e.around(t, due, nil, func() {
				if r := e.wantState(t, "at t", id, "draft"); r.firstPublic.Valid {
					t.Errorf("an unscheduled post was first public at %v", r.firstPublic)
				}
			})
			if got := e.w.roles(t, id); len(got) != 1 || got[0] != "saved" {
				t.Errorf("an unscheduled post's revisions are %v, want one saved", got)
			}
			e.wantPublishes(t, id, 0)
			e.wantJobsDone(t, 1)
		}},
		{name: "published by hand first publishes nothing more", run: func(t *testing.T, e *pubEnv,
			_ account.PublicID,
		) {
			id := e.schedule(t, e.alice.blog.PublicID, "Later")
			e.until(10 * time.Minute)
			e.save(t, id, 1, text("By hand"), app.HowPublish)
			first := e.wantPublishedAt(t, "by hand", id, 10*time.Minute).firstPublic
			e.around(t, due, nil, func() {
				if r := e.wantState(t, "at t", id, "published"); r.firstPublic != first {
					t.Errorf("at t the post was first public at %v, want %v still", r.firstPublic, first)
				}
			})
			e.wantOnePublic(t, id, "By hand")
			e.wantPublishes(t, id, 0)
			e.wantJobsDone(t, 1)
		}},
		{name: "public before, unpublished, then scheduled keeps its first public time", run: func(t *testing.T,
			e *pubEnv, _ account.PublicID,
		) {
			id, _, err := created(e.posts.Create(t.Context(), e.w.sess(t, e.alice), e.alice.blog.PublicID, newKey(t),
				text("Once"), app.HowPublish))
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			first := e.wantPublishedAt(t, "published", id, 0).firstPublic
			e.until(5 * time.Minute)
			e.save(t, id, 1, text("Once"), app.HowUnpublish)
			e.reschedule(t, id, 2, "Again", due)
			e.around(t, due, nil, func() {
				if r := e.wantState(t, "at t", id, "published"); r.firstPublic != first {
					t.Errorf("at t the post was first public at %v, want %v still", r.firstPublic, first)
				}
			})
			e.wantOnePublic(t, id, "Again")
			e.wantPublishes(t, id, 1)
			e.wantJobsDone(t, 1)
		}},
		{name: "a writer disabled at t holds it, overdue once enabled", run: publishJobHeldWhileDisabled},
		{name: "a blog suspended at t holds it, overdue once lifted", run: publishJobHeldWhileSuspended},
		{
			name: "a blog deleted before t has the job complete with nothing",
			before: func(t *testing.T, w *postWorld, alice blogWriter) account.PublicID {
				return w.secondBlog(t, alice, "notes", "UTC").PublicID
			},
			run: func(t *testing.T, e *pubEnv, notes account.PublicID) {
				id := e.schedule(t, notes, "Gone")
				if err := e.w.blogs.Delete(t.Context(), e.w.sess(t, e.alice), notes, "notes"); err != nil {
					t.Fatalf("Delete: %v", err)
				}
				e.around(t, due, nil, func() {
					if n := e.w.count(t, `SELECT count(*) FROM posts WHERE public_id = ?`, id.String()); n != 0 {
						t.Errorf("%d posts with the deleted blog's post's ID, want none", n)
					}
				})
				e.wantPublishes(t, id, 0)
				e.wantJobsDone(t, 1)
			},
		},
		{
			name: "moved to a blog in Pacific/Auckland publishes at the same instant",
			before: func(t *testing.T, w *postWorld, alice blogWriter) account.PublicID {
				return w.secondBlog(t, alice, "faraway", "Pacific/Auckland").PublicID
			},
			run: func(t *testing.T, e *pubEnv, faraway account.PublicID) {
				id := e.schedule(t, e.alice.blog.PublicID, "Travels")
				move := text("Travels")
				move.Date, move.Blog = formDate(e.local(t, e.alice.blog.PublicID, due)), faraway
				e.save(t, id, 1, move, app.HowSave)
				var blogID int64
				if err := e.w.s.DB().QueryRowContext(t.Context(), `SELECT id FROM blogs WHERE public_id = ?`,
					faraway.String()).Scan(&blogID); err != nil {
					t.Fatal(err)
				}
				r := e.wantState(t, "moved", id, "scheduled")
				if r.blog != blogID || !r.scheduled.Valid || !time.UnixMilli(r.scheduled.Int64).Equal(e.t0.Add(due)) {
					t.Errorf("the moved post is in blog %d, scheduled at %v; want %d, %v", r.blog,
						time.UnixMilli(r.scheduled.Int64), blogID, e.t0.Add(due))
				}
				e.around(t, due, func() { e.wantWaiting(t, "just before t", id, due) }, func() {
					e.wantPublishedAt(t, "at t", id, due)
				})
				e.wantOnePublic(t, id, "Travels")
				e.wantPublishes(t, id, 1)
				e.wantJobsDone(t, 1)
			},
		},
		{name: "a time passed while no worker ran publishes at once", run: func(t *testing.T, e *pubEnv,
			_ account.PublicID,
		) {
			id := e.schedule(t, e.alice.blog.PublicID, "Late")
			e.until(3 * due)
			e.wantState(t, "two hours after t, with no worker", id, "scheduled")
			e.start(t)
			e.until(3*due + 30*time.Second)
			e.stop(t)
			e.wantPublishedAt(t, "once a worker runs", id, 3*due)
			e.wantOnePublic(t, id, "Late")
			e.wantPublishes(t, id, 1)
			e.wantJobsDone(t, 1)
		}},
	}
	for _, row := range rows {
		t.Run(row.name, func(t *testing.T) {
			// Each row has a world, and a bubble, of its own.
			t.Parallel()
			w := newPostWorld(t)
			alice := w.writer(t, "alice", account.RoleUser)
			var blog account.PublicID
			if row.before != nil {
				blog = row.before(t, w, alice)
			}
			synctest.Test(t, func(t *testing.T) {
				e := newPubEnv(t, w, alice)
				defer e.stop(t)
				row.run(t, e, blog)
			})
		})
	}
}

// TestPublishWorkerNeedsItsParts: NewPublishWorker refuses a store that
// is not open, and a missing clock or logger, naming each.
func TestPublishWorkerNeedsItsParts(t *testing.T) {
	t.Parallel()
	_, err := app.NewPublishWorker(app.PublishDeps{})
	if err == nil {
		t.Fatal("NewPublishWorker with nothing made a worker")
	}
	for _, part := range []string{"store", "Renderer", "clock", "logger"} {
		if !strings.Contains(err.Error(), part) {
			t.Errorf("NewPublishWorker's error %q does not name the %s", err, part)
		}
	}
}

// TestPublishJobOfNoPostIsCancelled: a job whose arguments name no post,
// as no Pisati queues, is cancelled rather than tried again.
func TestPublishJobOfNoPostIsCancelled(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	r, _ := newRenderer(t, s)
	w, err := app.NewPublishWorker(app.PublishDeps{
		Store: s, Renderer: r, Jobs: jobs.Running{}, Base: baseURL(t, httpsBase), Clock: time.Now,
		Log: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	err = w.Work(t.Context(), &river.Job[app.PublishArgs]{Args: app.PublishArgs{Post: 0}})
	if _, ok := errors.AsType[*river.JobCancelError](err); !ok {
		t.Errorf("Work on post 0 = %v, want the job cancelled", err)
	}
	if err := w.Work(t.Context(), &river.Job[app.PublishArgs]{Args: app.PublishArgs{Post: 12345}}); err != nil {
		t.Errorf("Work on a post that is gone = %v, want nil", err)
	}
}

// TestPublishJobErrorNamesThePublicID: a publish job that cannot publish
// its post, here one whose scheduled revision is gone, fails with an
// error that names the post by its public ID, as River keeps its errors,
// never by its row's ID.
func TestPublishJobErrorNamesThePublicID(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	later := text("Soon.")
	later.Date = formDate(at.Add(24 * time.Hour).UTC().Format("2006-01-02T15:04"))
	id := w.create(t, alice, later, app.HowPublish)
	row := w.row(t, id)
	exec(t, w.s, `DELETE FROM revisions WHERE post_id = ? AND role = 'scheduled'`, row.id)
	worker, err := app.NewPublishWorker(app.PublishDeps{
		Store: w.s, Renderer: w.renderer, Jobs: jobs.Running{}, Base: baseURL(t, httpsBase),
		Clock: func() time.Time { return at.Add(48 * time.Hour) }, Log: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	err = worker.Work(t.Context(), &river.Job[app.PublishArgs]{Args: app.PublishArgs{Post: post.ID(row.id)}})
	if err == nil || !strings.Contains(err.Error(), id.String()) ||
		strings.Contains(err.Error(), "post "+strconv.FormatInt(row.id, 10)+" ") {
		t.Errorf("Work = %v, want an error naming the post %s, not its row %d", err, id, row.id)
	}
}
