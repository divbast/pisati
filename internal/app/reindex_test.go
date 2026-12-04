// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/riverqueue/river"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/render"
	"github.com/divbast/pisati/internal/jobs"
	"github.com/divbast/pisati/internal/store"
	"github.com/divbast/pisati/internal/testtier"
	"github.com/divbast/pisati/internal/tokenizer"
)

// setSearchState sets the versions the database says its indexes were
// made with.
func setSearchState(t *testing.T, s *store.Store, words, texts int) {
	t.Helper()
	exec(t, s, `UPDATE search_state SET tokenizer_version = ?, text_version = ? WHERE id = 1`, words, texts)
}

// searchState returns the versions the database says its indexes were
// made with.
func searchState(t *testing.T, s *store.Store) (int, int) {
	t.Helper()
	var words, texts int
	if err := s.DB().QueryRowContext(t.Context(), `SELECT tokenizer_version, text_version FROM search_state`).
		Scan(&words, &texts); err != nil {
		t.Fatal(err)
	}
	return words, texts
}

// newReindexJobs returns a jobs Client on s that runs reindex jobs with
// r, reading the clock with time.Now (a bubble's fake one inside one).
func newReindexJobs(t testing.TB, s *store.Store, r *app.Renderer) *jobs.Client {
	t.Helper()
	w, err := app.NewReindexWorker(r)
	if err != nil {
		t.Fatal(err)
	}
	workers := river.NewWorkers()
	if err := river.AddWorkerSafely(workers, w); err != nil {
		t.Fatal(err)
	}
	c, err := jobs.New(jobs.Deps{
		Store: s, Workers: workers, Clock: time.Now, Rand: rand.Reader, Log: slog.New(slog.DiscardHandler),
		Options: jobs.DefaultOptions(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// reindexJob is a reindex job as river_job holds it.
type reindexJob struct {
	state string
	args  app.ReindexArgs
}

// reindexJobs returns every reindex job in s, in the order they were
// queued.
func reindexJobs(t testing.TB, s *store.Store) []reindexJob {
	t.Helper()
	rows, err := s.DB().QueryContext(t.Context(), `SELECT state, json(args) FROM river_job WHERE kind = 'reindex'
		ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	var all []reindexJob
	for rows.Next() {
		var j reindexJob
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

// queuedReindex returns the reindex jobs j was given, in order.
func queuedReindex(j *queuedJobs) []app.ReindexArgs {
	j.mu.Lock()
	defer j.mu.Unlock()
	var out []app.ReindexArgs
	for _, a := range j.args {
		if a, ok := a.(app.ReindexArgs); ok {
			out = append(out, a)
		}
	}
	return out
}

// addPublished stores a published post in w's blog whose working copy
// and public revision are both body, and returns its ID.
func addPublished(t testing.TB, s *store.Store, w writer, body string) int64 {
	t.Helper()
	public := newPublicID(t)
	var id int64
	if err := s.DB().QueryRowContext(t.Context(), `INSERT INTO posts (public_id, blog_id, kind, state, slug, title,
		body, lang, dir, first_public_at, created_at, updated_at) VALUES (?, ?, 'post', 'published', ?, 'Title', ?, 'en',
		'auto', 1, 1, 1) RETURNING id`, public.String(), w.blog, public.String(), body).Scan(&id); err != nil {
		t.Fatalf("store a post: %v", err)
	}
	if _, err := s.DB().ExecContext(t.Context(), `INSERT INTO revisions (post_id, number, role, title, body, font, lang,
		dir, saved_at, html, summary, display_title, tags, needs_maths, needs_code, needs_styles, signature_hidden,
		maths_failed, renderer_version, renderer_fingerprint, rendered_role, render_stamp)
		VALUES (?, 1, 'public', 'Title', ?, 'serif', 'en', 'auto', 1, '', '', '', '["Kept"]', 0, 0, 0, 0, 0, 0, '', 'user',
		'old')`, id, body); err != nil {
		t.Fatalf("store a revision: %v", err)
	}
	return id
}

// TestReindexQueuesNothingWhenCurrent: QueueReindex queues nothing while
// the indexes were made with this Pisati's tokenizer and text; the words
// part when only the tokenizer differs; and the texts part, which covers
// both, whenever the text differs.
func TestReindexQueuesNothingWhenCurrent(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	r, _ := newRenderer(t, s)
	rows := []struct {
		words, texts int
		want         []app.ReindexArgs
	}{
		{tokenizer.Version, render.TextVersion, nil},
		{tokenizer.Version - 1, render.TextVersion, []app.ReindexArgs{{Part: app.ReindexWords}}},
		{tokenizer.Version, render.TextVersion - 1, []app.ReindexArgs{{Part: app.ReindexTexts}}},
		{0, 0, []app.ReindexArgs{{Part: app.ReindexTexts}}},
	}
	for _, row := range rows {
		setSearchState(t, s, row.words, row.texts)
		j := &queuedJobs{}
		if err := r.QueueReindex(t.Context(), j); err != nil {
			t.Fatalf("QueueReindex at (%d, %d): %v", row.words, row.texts, err)
		}
		if got := queuedReindex(j); len(got) != len(row.want) || (len(got) == 1 && got[0] != row.want[0]) {
			t.Errorf("at (%d, %d) queued %+v, want %+v", row.words, row.texts, got, row.want)
		}
	}
}

// TestReindexAfterATokenizerChange: an index made by another tokenizer
// has the words part queued, which rebuilds the words index from the
// documents and records the tokenizer's version.
func TestReindexAfterATokenizerChange(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	s, _ := newStore(t)
	kit := addWriter(t, s, "kit", account.RoleUser, render.MathsOff)
	pid := addPublished(t, s, kit, "Words of nu")
	exec(t, s, `INSERT INTO search_docs (post_id, blog_id, audience, title, tags, body) VALUES (?, ?, 'public', 'T', '',
		'Words of nu')`, pid, kit.blog)
	exec(t, s, `INSERT INTO search_words (search_words) VALUES ('delete-all')`)
	if got := foundInBlog(t, s, kit.blog, "nu"); len(got) != 0 {
		t.Fatalf("the emptied words index found %v", got)
	}
	setSearchState(t, s, 0, render.TextVersion)
	synctest.Test(t, func(t *testing.T) {
		r, _ := newRenderer(t, s)
		c := newReindexJobs(t, s, r)
		if err := r.QueueReindex(t.Context(), c); err != nil {
			t.Fatalf("QueueReindex: %v", err)
		}
		runJobs(t, c, 5*time.Second)
	})
	all := reindexJobs(t, s)
	if len(all) != 1 || all[0].state != "completed" || all[0].args != (app.ReindexArgs{Part: app.ReindexWords}) {
		t.Errorf("jobs %+v, want one completed words job", all)
	}
	if got := foundInBlog(t, s, kit.blog, "nu"); len(got) != 1 || got[0] != pid {
		t.Errorf("the rebuilt words index found %v, want the post %d", got, pid)
	}
	if words, texts := searchState(t, s); words != tokenizer.Version || texts != render.TextVersion {
		t.Errorf("the state is (%d, %d), want (%d, %d)", words, texts, tokenizer.Version, render.TextVersion)
	}
}

// TestReindexAfterATextChange: an index made from another version of the
// plain text has every post's documents written again, a batch of posts
// a transaction, each try queueing the next with its cursor, then the
// versions recorded: 125 published posts are 250 documents, in three
// tries.
func TestReindexAfterATextChange(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	s, _ := newStore(t)
	kit := addWriter(t, s, "kit", account.RoleUser, render.MathsOff)
	ids := make([]int64, 0, 125)
	for range 125 {
		ids = append(ids, addPublished(t, s, kit, "Some *xi* words"))
	}
	exec(t, s, `INSERT INTO search_docs (post_id, blog_id, audience, title, tags, body) VALUES (?, ?, 'writer', 'Old', '',
		'stale omicron')`, ids[0], kit.blog)
	setSearchState(t, s, tokenizer.Version, 0)
	synctest.Test(t, func(t *testing.T) {
		r, _ := newRenderer(t, s)
		c := newReindexJobs(t, s, r)
		if err := r.QueueReindex(t.Context(), c); err != nil {
			t.Fatalf("QueueReindex: %v", err)
		}
		runJobs(t, c, 10*time.Second)
	})
	want := []app.ReindexArgs{
		{Part: app.ReindexTexts},
		{Part: app.ReindexTexts, After: ids[app.ReindexBatch-1]},
		{Part: app.ReindexTexts, After: ids[2*app.ReindexBatch-1]},
	}
	all := reindexJobs(t, s)
	if len(all) != len(want) {
		t.Fatalf("%d tries, want %d: %+v", len(all), len(want), all)
	}
	for i, j := range all {
		if j.state != "completed" || j.args != want[i] {
			t.Errorf("try %d: %s %+v, want completed %+v", i, j.state, j.args, want[i])
		}
	}
	var n int
	if err := s.DB().QueryRowContext(t.Context(), `SELECT count(*) FROM search_docs`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 250 {
		t.Errorf("%d documents, want 250", n)
	}
	for _, id := range ids {
		for _, audience := range []string{"public", "writer"} {
			d, ok := docOf(t, s, id, audience)
			if !ok || d.title != "Title" || d.body != "Some xi words" {
				t.Fatalf("the post %d's %s document is %+v (%v)", id, audience, d, ok)
			}
		}
	}
	if d, _ := docOf(t, s, ids[0], "public"); d.tags != "Kept" {
		t.Errorf("the public document's tags are %q, want its revision's", d.tags)
	}
	if got := foundOwn(t, s, kit.user, "omicron"); len(got) != 0 {
		t.Errorf("the stale document's words are still found: %v", got)
	}
	if got := foundInBlog(t, s, kit.blog, "xi"); len(got) != 10 {
		t.Errorf("a search found %d posts, want its limit of 10", len(got))
	}
	if words, texts := searchState(t, s); words != tokenizer.Version || texts != render.TextVersion {
		t.Errorf("the state is (%d, %d), want (%d, %d)", words, texts, tokenizer.Version, render.TextVersion)
	}
}

// TestReindexWorkerRefusesBadArguments: a reindex job whose arguments no
// Pisati queues is cancelled; NewReindexWorker needs a Renderer.
func TestReindexWorkerRefusesBadArguments(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	r, _ := newRenderer(t, s)
	w, err := app.NewReindexWorker(r)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range []app.ReindexArgs{
		{},
		{Part: "other"},
		{Part: app.ReindexWords, After: 3},
		{Part: app.ReindexTexts, After: -1},
	} {
		err := w.Work(t.Context(), &river.Job[app.ReindexArgs]{Args: a})
		if _, ok := errors.AsType[*river.JobCancelError](err); !ok {
			t.Errorf("the arguments %+v: %v, want the job cancelled", a, err)
		}
	}
	if _, err := app.NewReindexWorker(nil); err == nil {
		t.Error("NewReindexWorker with no Renderer: no error")
	}
}
