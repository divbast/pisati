// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/riverqueue/river"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/jobs"
	"github.com/pisati-platform/pisati/internal/maths"
	"github.com/pisati-platform/pisati/internal/store"
)

// queuedJobs is a Jobs that queues nothing and records each job it is
// given, for the tests whose use cases queue jobs they never run, and
// the time each job given to InsertTxAt was queued for.
type queuedJobs struct {
	mu   sync.Mutex
	args []river.JobArgs
	at   []timedJob
}

// timedJob is a job queued for a time.
type timedJob struct {
	args river.JobArgs
	at   time.Time
}

func (j *queuedJobs) InsertTx(_ context.Context, _ *sql.Tx, args river.JobArgs) (bool, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.args = append(j.args, args)
	return true, nil
}

func (j *queuedJobs) InsertTxAt(ctx context.Context, tx *sql.Tx, args river.JobArgs, at time.Time) (bool, error) {
	j.mu.Lock()
	j.at = append(j.at, timedJob{args: args, at: at})
	j.mu.Unlock()
	return j.InsertTx(ctx, tx, args)
}

// testEngineOptions are the engine's defaults with the time bounds raised,
// so that no test that is not about time fails on a slow machine.
func testEngineOptions() maths.Options {
	o := maths.DefaultOptions(2)
	o.CallTimeout = 30 * time.Second
	o.Budget = time.Minute
	return o
}

// testFingerprint is the fingerprint of the libraries the tests'
// renderers are made with.
func testFingerprint() render.Fingerprint {
	return render.NewFingerprint([]string{"the tests' libraries"})
}

// otherFingerprint is the fingerprint of other builds of those libraries.
func otherFingerprint() render.Fingerprint {
	return render.NewFingerprint([]string{"other builds of the tests' libraries"})
}

// newRenderer returns a Renderer on s, logging to the buffer it returns.
func newRenderer(t testing.TB, s *store.Store) (*app.Renderer, *logBuffer) {
	t.Helper()
	return newRendererWith(t, s, testFingerprint())
}

// newRendererWith returns a Renderer on s, made with the libraries fp
// names, logging to the buffer it returns.
func newRendererWith(t testing.TB, s *store.Store, fp render.Fingerprint) (*app.Renderer, *logBuffer) {
	t.Helper()
	return newRendererOf(t, s, fp, testEngineOptions())
}

// noTimeEngineOptions are engine options whose budget for a call has
// passed as soon as the call starts: every span fails with
// maths.ErrBudget, as on a machine too loaded to draw any. They hold only
// outside a synctest bubble, where time passes on its own.
func noTimeEngineOptions() maths.Options {
	o := testEngineOptions()
	o.Budget = time.Nanosecond
	return o
}

// newRendererOf returns a Renderer on s, made with the libraries fp names,
// whose engine has the options o, logging to the buffer it returns.
func newRendererOf(t testing.TB, s *store.Store, fp render.Fingerprint, o maths.Options) (*app.Renderer, *logBuffer) {
	t.Helper()
	return newRendererIn(t, s, fp, o, site.ModeMulti)
}

// newRendererIn returns a Renderer as newRendererOf does, for a site in
// mode m.
func newRendererIn(t testing.TB, s *store.Store, fp render.Fingerprint, o maths.Options, m site.Mode) (*app.Renderer,
	*logBuffer,
) {
	t.Helper()
	engine, err := maths.NewEngine(o)
	if err != nil {
		t.Fatal(err)
	}
	core, err := render.New(render.Config{MathsParser: maths.NewParser(), Clock: time.Now, Fingerprint: fp})
	if err != nil {
		t.Fatal(err)
	}
	logs := &logBuffer{}
	r, err := app.NewRenderer(app.RendererDeps{
		Store: s, Core: core, Engine: engine, Log: slog.New(slog.NewJSONHandler(logs, nil)), Mode: m, Clock: time.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	return r, logs
}

// newCore returns the core's renderer, with the maths library's parser,
// as the shell builds it for an Accounts to find an export's tags with.
func newCore(t testing.TB) *render.Renderer {
	t.Helper()
	core, err := render.New(render.Config{MathsParser: maths.NewParser(), Clock: time.Now, Fingerprint: testFingerprint()})
	if err != nil {
		t.Fatal(err)
	}
	return core
}

// newRerenderJobs returns a jobs Client on s that runs rerender jobs with
// r, reading the clock with time.Now (a bubble's fake one inside one).
func newRerenderJobs(t testing.TB, s *store.Store, r *app.Renderer) *jobs.Client {
	t.Helper()
	return newRerenderJobsPolling(t, s, r, jobs.DefaultOptions().Poll)
}

// newRerenderJobsPolling returns a jobs Client as newRerenderJobs does,
// that polls every poll.
func newRerenderJobsPolling(t testing.TB, s *store.Store, r *app.Renderer, poll time.Duration) *jobs.Client {
	t.Helper()
	opts := jobs.DefaultOptions()
	opts.Poll = poll
	w, err := app.NewRerenderWorker(r)
	if err != nil {
		t.Fatal(err)
	}
	workers := river.NewWorkers()
	if err := river.AddWorkerSafely(workers, w); err != nil {
		t.Fatal(err)
	}
	c, err := jobs.New(jobs.Deps{
		Store: s, Workers: workers, Clock: time.Now, Rand: rand.Reader, Log: slog.New(slog.DiscardHandler),
		Options: opts,
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// runJobs runs c for d, then stops it, failing the test if Run fails.
func runJobs(t *testing.T, c *jobs.Client, d time.Duration) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	time.Sleep(d)
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run: %v", err)
	}
}

// runJobsUntilDone runs c until no job of kind in s is still to run,
// looking each time c, which polls every Pisati's own interval, would
// poll, then stops it. The test fails if Run fails, or if a job of kind
// is still to run once limit has passed.
func runJobsUntilDone(t *testing.T, c *jobs.Client, s *store.Store, kind string, limit time.Duration) {
	t.Helper()
	runJobsUntilDoneEvery(t, c, s, kind, jobs.DefaultOptions().Poll, limit)
}

// runJobsUntilDoneEvery runs c, which polls every poll, as
// runJobsUntilDone does.
func runJobsUntilDoneEvery(t *testing.T, c *jobs.Client, s *store.Store, kind string, poll, limit time.Duration) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	end := time.Now().Add(limit)
	left := 1
	for left > 0 && time.Now().Before(end) {
		time.Sleep(poll)
		left = count(t, s, `SELECT count(*) FROM river_job WHERE kind = ?
			AND state NOT IN ('completed', 'cancelled', 'discarded')`, kind)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run: %v", err)
	}
	if left > 0 {
		t.Fatalf("%d %s jobs were still to run after %v", left, kind, limit)
	}
}

// storedJob is a job as river_job holds it: its state, and its
// arguments, of type A.
type storedJob[A any] struct {
	state string
	args  A
}

// storedJobs returns every job of kind in s, in the order they were
// queued, each with its arguments decoded as A.
func storedJobs[A any](t testing.TB, s *store.Store, kind string) []storedJob[A] {
	t.Helper()
	rows, err := s.DB().QueryContext(t.Context(), `SELECT state, json(args) FROM river_job WHERE kind = ?
		ORDER BY id`, kind)
	if err != nil {
		t.Fatal(err)
	}
	var all []storedJob[A]
	for rows.Next() {
		var j storedJob[A]
		var args string
		if err := rows.Scan(&j.state, &args); err != nil {
			t.Fatal(errors.Join(err, rows.Close()))
		}
		dec := json.NewDecoder(strings.NewReader(args))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&j.args); err != nil {
			t.Fatalf("the job's arguments %s: %v", args, err)
		}
		all = append(all, j)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		t.Fatal(err)
	}
	return all
}

// writer is an account with a blog, whose posts the tests store
// revisions of.
type writer struct {
	user, blog int64
	blogPublic account.PublicID
}

// newPublicID returns a fresh public ID.
func newPublicID(t testing.TB) account.PublicID {
	t.Helper()
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	id, err := account.NewPublicID(b)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// addWriter stores an account named name with role role, and a blog of
// its own, named after it, with its maths switch m, its description and
// signature rendered by an older renderer for the role user.
func addWriter(t testing.TB, s *store.Store, name string, role account.Role, m render.MathsSwitch) writer {
	t.Helper()
	ctx := t.Context()
	var w writer
	handle := newPublicID(t)
	if err := s.DB().QueryRowContext(ctx, `INSERT INTO users (public_id, username, role, state, origin, webauthn_handle,
		created_at) VALUES (?, ?, ?, 'active', 'cli', ?, 1) RETURNING id`, newPublicID(t).String(), name, role.String(),
		[]byte(handle.String())).Scan(&w.user); err != nil {
		t.Fatalf("store the account %s: %v", name, err)
	}
	w.blogPublic = newPublicID(t)
	maths := 0
	if m == render.MathsOn {
		maths = 1
	}
	if err := s.DB().QueryRowContext(ctx, `INSERT INTO blogs (public_id, user_id, name, title, description, visibility,
		maths, signature, renderer_version, renderer_fingerprint, rendered_role, render_stamp, created_at)
		VALUES (?, ?, ?, ?, 'A *short* description', 'unlisted', ?, 'With <span style="color: red">love</span>', 0,
		'', 'user', 'old', 1) RETURNING id`, w.blogPublic.String(), w.user, name, name, maths).Scan(&w.blog); err != nil {
		t.Fatalf("store the blog %s: %v", name, err)
	}
	return w
}

// addPost stores a draft post in w's blog, and returns its ID.
func addPost(t testing.TB, s *store.Store, w writer) int64 {
	t.Helper()
	public := newPublicID(t)
	var id int64
	if err := s.DB().QueryRowContext(t.Context(), `INSERT INTO posts (public_id, blog_id, kind, state, slug, lang, dir,
		created_at, updated_at) VALUES (?, ?, 'post', 'draft', ?, 'en', 'auto', 1, 1) RETURNING id`, public.String(), w.blog,
		public.String()).Scan(&id); err != nil {
		t.Fatalf("store a post: %v", err)
	}
	return id
}

// staleHTML is the render the tests store before a job draws it again.
const staleHTML = "<p>drawn by an older renderer</p>"

// addRevisions stores n revisions of the post post, each with body as
// its text and the render staleHTML, made by the renderer of version
// version, with the tests' libraries, for a writer of role, and returns
// their IDs.
func addRevisions(t testing.TB, s *store.Store, post int64, n int, body string, version int, role account.Role) []int64 {
	t.Helper()
	ids := make([]int64, 0, n)
	for i := range n {
		var id int64
		if err := s.DB().QueryRowContext(t.Context(), `INSERT INTO revisions (post_id, number, role, title, body, font,
			lang, dir, saved_at, html, summary, display_title, tags, needs_maths, needs_code, needs_styles,
			signature_hidden, maths_failed, renderer_version, renderer_fingerprint, rendered_role, render_stamp)
			VALUES (?, (SELECT coalesce(max(number), 0) + 1 FROM revisions WHERE post_id = ?), 'saved', '', ?, 'serif',
			'en', 'auto', ?, ?, '', '', '[]', 0, 0, 0, 0, 0, ?, ?, ?, 'old') RETURNING id`, post, post, body, i, staleHTML,
			version, testFingerprint().String(), role.String()).Scan(&id); err != nil {
			t.Fatalf("store a revision: %v", err)
		}
		ids = append(ids, id)
	}
	return ids
}

// storedRevision is a revision's render, as the database holds it.
type storedRevision struct {
	html, role, stamp string
	version           int
}

// revisionRender returns the render of the revision id.
func revisionRender(t testing.TB, s *store.Store, id int64) storedRevision {
	t.Helper()
	var r storedRevision
	if err := s.DB().QueryRowContext(t.Context(), `SELECT html, rendered_role, render_stamp, renderer_version
		FROM revisions WHERE id = ?`, id).Scan(&r.html, &r.role, &r.stamp, &r.version); err != nil {
		t.Fatalf("read the revision %d: %v", id, err)
	}
	return r
}

// logRecords returns the records logs holds whose message is msg, each
// decoded.
func logRecords(t testing.TB, logs *logBuffer, msg string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for line := range strings.SplitSeq(strings.TrimSpace(logs.String()), "\n") {
		if line == "" {
			continue
		}
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("a log record %q: %v", line, err)
		}
		if rec["msg"] == msg {
			out = append(out, rec)
		}
	}
	return out
}

// richBody is a text whose render differs by trust: the rich set keeps
// its inline style, and the safe set drops it.
const richBody = `Some <span style="color: red">red</span> text`

// wantRich fails the test unless html is richBody's render for the rich
// set; wantSafe unless for the safe set.
func wantRich(t testing.TB, what, html string) {
	t.Helper()
	if !strings.Contains(html, `style="color: red"`) {
		t.Errorf("%s = %q, want the rich set's render, with its style", what, html)
	}
}

func wantSafe(t testing.TB, what, html string) {
	t.Helper()
	if strings.Contains(html, "style=") || !strings.Contains(html, "red") {
		t.Errorf("%s = %q, want the safe set's render, with no style", what, html)
	}
}

// describe returns a short name for the job args a, for messages.
func describe(a app.RerenderArgs) string {
	return fmt.Sprintf("%s %d after %d %q", a.Scope, a.ID, a.After, a.Part)
}
