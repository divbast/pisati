// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/riverqueue/river"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/post"
)

// mailPostWorld is a post world whose site sends mail, with alice's blog
// public and offering a newsletter, and whose posts queue newsletters.
type mailPostWorld struct {
	*postWorld
	mail  *mailWorld
	alice blogWriter
}

// newMailPostWorld returns a mailPostWorld whose posts queue through j.
func newMailPostWorld(t *testing.T, j app.Jobs) *mailPostWorld {
	t.Helper()
	w := &mailPostWorld{postWorld: newPostWorld(t)}
	w.mail = newMailWorld(t, w.s, w.keys, w.now)
	w.alice = w.writer(t, "alice", account.RoleUser)
	w.mail.address(t, w.alice.acct.ID, "alice@example.org")
	w.offer(t, newsletterOn)
	w.posts = w.postsWith(t, j, true)
	return w
}

// postsWith returns the world's post use cases, queueing through j, with
// mail on or off.
func (w *mailPostWorld) postsWith(t *testing.T, j app.Jobs, mailOn bool) *app.Posts {
	t.Helper()
	shares, err := app.NewShares(app.SharesDeps{Store: w.s, Log: w.log, Clock: w.now, Rand: rand.Reader})
	if err != nil {
		t.Fatalf("NewShares: %v", err)
	}
	p, err := app.NewPosts(app.PostsDeps{
		Store: w.s, Renderer: w.renderer, Blogs: w.blogs, Shares: shares, Jobs: j, Clock: w.now, Rand: rand.Reader,
		Base: baseURL(t, httpsBase), MailOn: mailOn,
	})
	if err != nil {
		t.Fatalf("NewPosts: %v", err)
	}
	return p
}

// newsletterSwitch is whether a test blog's newsletter is on.
type newsletterSwitch bool

const (
	newsletterOn  newsletterSwitch = true
	newsletterOff newsletterSwitch = false
)

// offer makes alice's blog public, and its newsletter on or off.
func (w *mailPostWorld) offer(t *testing.T, on newsletterSwitch) {
	t.Helper()
	n := 0
	if on == newsletterOn {
		n = 1
	}
	exec(t, w.s, `UPDATE blogs SET visibility = 'public', mail_on = ? WHERE id = ?`, n, int64(w.alice.blog.ID))
}

// hold sets the hold of alice's blog to minutes.
func (w *mailPostWorld) hold(t *testing.T, minutes int) {
	t.Helper()
	exec(t, w.s, `UPDATE blogs SET mail_hold_minutes = ? WHERE id = ?`, minutes, int64(w.alice.blog.ID))
}

// mailings returns how many newsletters are stored.
func (w *mailPostWorld) mailings(t *testing.T) int {
	t.Helper()
	return w.count(t, `SELECT count(*) FROM mailings`)
}

// mailingJobs returns the mailing jobs the world's jobs were given, each
// with its time.
func (w *mailPostWorld) mailingJobs() []timedJob {
	w.postJobs.mu.Lock()
	defer w.postJobs.mu.Unlock()
	var out []timedJob
	for _, j := range w.postJobs.at {
		if _, ok := j.args.(app.MailingArgs); ok {
			out = append(out, j)
		}
	}
	return out
}

// publish makes a post of alice's, published at once, and returns it.
func (w *mailPostWorld) publish(t *testing.T, body string) account.PublicID {
	t.Helper()
	return w.create(t, w.alice, titled("T "+body, body), app.HowPublish)
}

// TestNewsletterOncePerPost: a post first made public is queued one
// newsletter, due when its hold ends, and cut off a day after; however
// often it is unpublished, published again or edited, and whether it is
// published by hand or by the job at its time, it is queued once; a page
// is queued none; and a post first published while its blog did not offer
// subscriptions is queued none when the blog does, and it is published
// again.
func TestNewsletterOncePerPost(t *testing.T) {
	t.Parallel()
	w := newMailPostWorld(t, &queuedJobs{})
	w.posts = w.postsWith(t, w.postJobs, true)

	id := w.publish(t, "First")
	if n := w.mailings(t); n != 1 {
		t.Fatalf("%d newsletters after the first publish, want 1", n)
	}
	var due, cutoff int64
	var state string
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT due_at, cutoff_at, state FROM mailings`).Scan(&due, &cutoff, &state); err != nil {
		t.Fatal(err)
	}
	wantDue := w.now().Add(10 * time.Minute)
	if due != wantDue.UnixMilli() || cutoff != wantDue.Add(app.NewsletterLife).UnixMilli() || state != "waiting" {
		t.Errorf("the newsletter is due %d, cut off %d, %s; want %d, %d, waiting", due, cutoff, state, wantDue.UnixMilli(),
			wantDue.Add(app.NewsletterLife).UnixMilli())
	}
	jobsQueued := w.mailingJobs()
	if len(jobsQueued) != 1 || !jobsQueued[0].at.Equal(wantDue) {
		t.Fatalf("mailing jobs %+v, want one at %v", jobsQueued, wantDue)
	}
	var mailing int64
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT id FROM mailings`).Scan(&mailing); err != nil {
		t.Fatal(err)
	}
	if got := mailingArgsOf(t, jobsQueued[0].args).Mailing; got != mailing {
		t.Errorf("the job names the mailing %d, want %d", got, mailing)
	}

	e := titled("T First", "First")
	w.saved(t, w.alice, id, 1, e, app.HowUnpublish)
	e.Text = "First, again"
	w.saved(t, w.alice, id, 2, e, app.HowPublish)
	e.Text = "First, edited"
	w.saved(t, w.alice, id, 3, e, app.HowPublish)
	if n, j := w.mailings(t), len(w.mailingJobs()); n != 1 || j != 1 {
		t.Errorf("%d newsletters and %d jobs after unpublishing, publishing again and editing, want 1 and 1", n, j)
	}

	page := text("A page")
	page.Kind, page.Menu = post.KindPage, "1"
	w.create(t, w.alice, page, app.HowPublish)
	if n := w.mailings(t); n != 1 {
		t.Errorf("%d newsletters after a page was published, want still 1", n)
	}

	// A scheduled post, due.
	later := titled("Later", "Later")
	later.Date = formDate(at.Add(24 * time.Hour).UTC().Format("2006-01-02T15:04"))
	sched := w.create(t, w.alice, later, app.HowPublish)
	if n := w.mailings(t); n != 1 {
		t.Fatalf("%d newsletters after a post was scheduled, want 1: none until it is public", n)
	}
	worker, err := app.NewPublishWorker(app.PublishDeps{
		Store: w.s, Renderer: w.renderer, Jobs: w.postJobs, Base: baseURL(t, httpsBase),
		Clock: func() time.Time { return at.Add(48 * time.Hour) }, Log: slog.New(slog.DiscardHandler), MailOn: true,
		Rand: rand.Reader,
	})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := worker.Work(t.Context(), &river.Job[app.PublishArgs]{Args: app.PublishArgs{Post: post.ID(w.row(t, sched).id)}}); err != nil {
			t.Fatalf("Work: %v", err)
		}
	}
	if n := w.mailings(t); n != 2 {
		t.Errorf("%d newsletters after the scheduled post was published, twice, want 2", n)
	}

	// A post first published while the blog did not offer.
	w.offer(t, newsletterOff)
	quiet := w.publish(t, "Quiet")
	w.offer(t, newsletterOn)
	w.saved(t, w.alice, quiet, 1, titled("T Quiet", "Quiet"), app.HowUnpublish)
	w.saved(t, w.alice, quiet, 2, titled("T Quiet", "Quiet"), app.HowPublish)
	if n := w.mailings(t); n != 2 {
		t.Errorf("%d newsletters after a post first published while the blog did not offer was published again, want 2", n)
	}
}

// TestNewsletterNotQueuedWithMailOff: with the site's mail off, no post
// is queued a newsletter, and none is queued later when mail is on.
func TestNewsletterNotQueuedWithMailOff(t *testing.T) {
	t.Parallel()
	w := newMailPostWorld(t, &queuedJobs{})
	w.posts = w.postsWith(t, w.postJobs, false)
	id := w.publish(t, "First")
	if n := w.mailings(t); n != 0 {
		t.Errorf("%d newsletters with mail off, want 0", n)
	}
	w.posts = w.postsWith(t, w.postJobs, true)
	w.saved(t, w.alice, id, 1, titled("T First", "First"), app.HowUnpublish)
	w.saved(t, w.alice, id, 2, titled("T First", "First"), app.HowPublish)
	if n := w.mailings(t); n != 0 {
		t.Errorf("%d newsletters after mail came on and the post was published again, want 0", n)
	}
}

// failingMailing is Jobs that queue everything but a mailing's job.
type failingMailing struct{ *queuedJobs }

func (f failingMailing) InsertTxAt(ctx context.Context, tx *sql.Tx, args river.JobArgs, at time.Time) (bool, error) {
	if _, ok := args.(app.MailingArgs); ok {
		return false, errors.New("the jobs table is full")
	}
	return f.queuedJobs.InsertTxAt(ctx, tx, args, at)
}

// TestQueuedInThePublishTransaction: a publish whose newsletter's job
// cannot be queued fails, and leaves neither the newsletter's row nor the
// post public: the row is written in the transaction of the publish.
func TestQueuedInThePublishTransaction(t *testing.T) {
	t.Parallel()
	jobsQueued := &queuedJobs{}
	w := newMailPostWorld(t, failingMailing{jobsQueued})
	_, err := w.posts.Create(t.Context(), w.sess(t, w.alice), w.alice.blog.PublicID, newKey(t), titled("T", "Body"), app.HowPublish)
	if err == nil {
		t.Fatal("Create published, though the newsletter's job could not be queued")
	}
	if n := w.mailings(t); n != 0 {
		t.Errorf("%d newsletters after the failed publish, want 0", n)
	}
	if n := w.count(t, `SELECT count(*) FROM posts WHERE first_public_at IS NOT NULL`); n != 0 {
		t.Errorf("%d posts public after the failed publish, want 0", n)
	}
	for _, j := range jobsQueued.at {
		if _, ok := j.args.(app.MailingArgs); ok {
			t.Errorf("a mailing job %+v was queued", j)
		}
	}
}

// TestHoldZeroRunsAtOnce: a blog with no hold has its newsletter due, and
// its job queued, at the time of the publish.
func TestHoldZeroRunsAtOnce(t *testing.T) {
	t.Parallel()
	w := newMailPostWorld(t, &queuedJobs{})
	w.posts = w.postsWith(t, w.postJobs, true)
	w.hold(t, 0)
	w.publish(t, "Now")
	got := w.mailingJobs()
	if len(got) != 1 || !got[0].at.Equal(w.now()) {
		t.Fatalf("mailing jobs %+v, want one at %v", got, w.now())
	}
	if n := w.count(t, `SELECT count(*) FROM mailings WHERE due_at = ?`, w.now().UnixMilli()); n != 1 {
		t.Errorf("%d newsletters due at the time of the publish, want 1", n)
	}
}

// mailingArgsOf returns args as the mailing job's, or fails the test.
func mailingArgsOf(t *testing.T, args any) app.MailingArgs {
	t.Helper()
	a, ok := args.(app.MailingArgs)
	if !ok {
		t.Fatalf("the job's arguments are %T, want app.MailingArgs", args)
	}
	return a
}
