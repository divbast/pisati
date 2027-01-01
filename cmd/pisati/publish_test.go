// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"log/slog"
	"testing"
	"time"

	"github.com/riverqueue/river"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/jobs"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// queueOnly stands in for the publish worker in the client that queues
// the test's job: it never runs.
type queueOnly struct {
	river.WorkerDefaults[app.PublishArgs]
}

func (queueOnly) Work(context.Context, *river.Job[app.PublishArgs]) error { return nil }

// TestServePublishesScheduledPost: serve runs the job that publishes a
// scheduled post, with the real worker: a post whose time has passed is
// published once serve runs, with its scheduled revision public.
func TestServePublishesScheduledPost(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	s.mustRun(t, "migrate")
	pat := makeAccount(t, s, "pat", account.RoleUser, account.StateActive)
	execIn(t, s.state, `INSERT INTO blogs (public_id, user_id, name, title, visibility, renderer_version, renderer_fingerprint,
		rendered_role, render_stamp, created_at) VALUES (?, ?, 'pat', 'pat', 'unlisted', ?, '', 'user', '', 1)`, publicID(t, 1), pat.ID,
		render.CurrentVersion)
	execIn(t, s.state, `INSERT INTO posts (public_id, blog_id, kind, state, slug, lang, dir, scheduled_at, writer_date,
		created_at, updated_at) VALUES (?, (SELECT id FROM blogs WHERE name = 'pat'), 'post', 'scheduled', 'p', 'en',
		'auto', 1000, 1000, 1, 1)`, publicID(t, 2))
	execIn(t, s.state, `INSERT INTO revisions (post_id, number, role, title, body, font, lang, dir, saved_at, html,
		summary, display_title, tags, needs_maths, needs_code, needs_styles, signature_hidden, maths_failed,
		renderer_version, renderer_fingerprint, rendered_role, render_stamp)
		VALUES ((SELECT id FROM posts), 1, 'scheduled', '', 'Some text', 'serif', 'en', 'auto', 1, '<p>Some text</p>',
		'', '', '[]', 0, 0, 0, 0, 0, ?, '', 'user', '')`, render.CurrentVersion)
	withStore(t, s.state, func(db *store.Store) {
		workers := river.NewWorkers()
		if err := river.AddWorkerSafely(workers, river.Worker[app.PublishArgs](queueOnly{})); err != nil {
			t.Fatal(err)
		}
		c, err := jobs.New(jobs.Deps{
			Store: db, Workers: workers, Clock: time.Now, Rand: rand.Reader, Log: slog.New(slog.DiscardHandler),
			Options: jobs.DefaultOptions(),
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := db.InSQLTx(t.Context(), func(tx *sql.Tx, _ *storedb.Queries) error {
			_, err := c.InsertTxAt(t.Context(), tx, app.PublishArgs{Post: post.ID(1)}, time.UnixMilli(1000))
			return err
		}); err != nil {
			t.Fatal(err)
		}
	})

	v := s.serve(t)
	within(t, "the scheduled post is published", func() bool {
		return query(t, s.state, `SELECT count(*) FROM posts WHERE state = 'published' AND first_public_at IS NOT NULL`) == 1
	})
	if code := v.stop(); code != 0 {
		t.Fatalf("serve exited %d", code)
	}
	if n := query(t, s.state, `SELECT count(*) FROM revisions WHERE role = 'public'`); n != 1 {
		t.Errorf("%d public revisions, want the scheduled one", n)
	}
	if n := query(t, s.state, `SELECT count(*) FROM river_job WHERE kind = 'publish-post' AND state = 'completed'`); n != 1 {
		t.Errorf("%d publish jobs completed, want 1", n)
	}
	if found := v.stdout.logged(t, "a scheduled post was published"); len(found) != 1 || found[0]["post"] != publicID(t, 2) {
		t.Errorf("serve logged %v, want one publication naming the post", found)
	}
}
