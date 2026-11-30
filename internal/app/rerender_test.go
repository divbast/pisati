// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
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
	"github.com/divbast/pisati/internal/store/storedb"
)

// queue queues a rerender job with args through c, failing the test
// unless it is queued.
func queue(t *testing.T, s *store.Store, c *jobs.Client, args app.RerenderArgs) {
	t.Helper()
	ctx := t.Context()
	if err := s.InSQLTx(ctx, func(tx *sql.Tx, _ *storedb.Queries) error {
		queued, err := c.InsertTx(ctx, tx, args)
		if !queued && err == nil {
			t.Errorf("the job %s was not queued", describe(args))
		}
		return err
	}); err != nil {
		t.Fatalf("queue %s: %v", describe(args), err)
	}
}

// starterHosts returns the embed hosts a new site lists.
func starterHosts(t testing.TB) render.EmbedHosts {
	t.Helper()
	e, err := render.NewEmbedHosts(render.StarterEmbedHosts())
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestRerenderWorkerConverges(t *testing.T) {
	s, _ := newStore(t)
	wren := addWriter(t, s, "wren", account.RoleTrusted, render.MathsOff)
	post, _ := addPost(t, s, wren)
	revs := addRevisions(t, s, post, 250, richBody, int(render.CurrentVersion), account.RoleUser)
	synctest.Test(t, func(t *testing.T) {
		r, logs := newRenderer(t, s)
		c := newRerenderJobs(t, s, r)
		queue(t, s, c, app.RerenderArgs{Scope: app.RerenderUser, ID: wren.user})
		runJobs(t, c, 10*time.Second)

		all := rerenderJobs(t, s)
		want := []app.RerenderArgs{
			{Scope: app.RerenderUser, ID: wren.user},
			{Scope: app.RerenderUser, ID: wren.user, After: revs[99]},
			{Scope: app.RerenderUser, ID: wren.user, After: revs[199]},
		}
		if len(all) != len(want) {
			t.Fatalf("%d tries, want %d: %+v", len(all), len(want), all)
		}
		for i, j := range all {
			if j.state != "completed" || j.args != want[i] {
				t.Errorf("try %d: %s %s, want completed %s", i, j.state, describe(j.args), describe(want[i]))
			}
		}
		// 100, 100, then the last 50 revisions and the blog.
		tries := logRecords(t, logs, "posts were drawn again")
		wantDrawn := []float64{100, 100, 51}
		if len(tries) != len(wantDrawn) {
			t.Fatalf("logged %d tries, want %d: %v", len(tries), len(wantDrawn), tries)
		}
		for i, rec := range tries {
			if rec["scope"] != "user" || rec["rendered"] != wantDrawn[i] || rec["left"] != (i < 2) || rec["level"] != "INFO" {
				t.Errorf("try %d logged %v, want scope user, %v rendered, left %v", i, rec, wantDrawn[i], i < 2)
			}
		}
	})

	stamp := app.RenderStamp(render.TrustRich, render.MathsOff, starterHosts(t)).String()
	for _, id := range revs {
		got := revisionRender(t, s, id)
		if got.role != "trusted" || got.stamp != stamp || got.version != int(render.CurrentVersion) {
			t.Fatalf("revision %d: role %s, stamp %q, version %d; want trusted, %q, %d", id, got.role, got.stamp,
				got.version, stamp, render.CurrentVersion)
		}
		wantRich(t, "a revision drawn again", got.html)
	}
	var desc, sig, role string
	var version int
	if err := s.DB().QueryRowContext(t.Context(), `SELECT description_html, signature_html, rendered_role,
		renderer_version FROM blogs WHERE id = ?`, wren.blog).Scan(&desc, &sig, &role, &version); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(desc, "<em>short</em>") || role != "trusted" || version != int(render.CurrentVersion) {
		t.Errorf("the blog's description %q, role %s, version %d; want it drawn again for trusted", desc, role, version)
	}
	wantRichSig(t, sig)
}

// wantRichSig fails the test unless sig is the test blogs' signature
// rendered for the rich set.
func wantRichSig(t testing.TB, sig string) {
	t.Helper()
	if !strings.Contains(sig, `style="color: red"`) || !strings.Contains(sig, "love") {
		t.Errorf("the blog's signature %q, want the rich set's render", sig)
	}
}

func TestRerenderScopes(t *testing.T) {
	s, _ := newStore(t)
	// Ann writes with the safe set, with maths on; Bo with the rich set.
	ann := addWriter(t, s, "ann", account.RoleUser, render.MathsOn)
	bo := addWriter(t, s, "bo", account.RoleTrusted, render.MathsOff)
	annPost, _ := addPost(t, s, ann)
	boPost, _ := addPost(t, s, bo)
	annStale := addRevisions(t, s, annPost, 2, "Maths: $x$", 0, account.RoleUser)
	annFresh := addRevisions(t, s, annPost, 1, "Maths: $x$", int(render.CurrentVersion), account.RoleUser)
	boFresh := addRevisions(t, s, boPost, 1, richBody, int(render.CurrentVersion), account.RoleTrusted)

	run := func(t *testing.T, args app.RerenderArgs) {
		t.Helper()
		synctest.Test(t, func(t *testing.T) {
			r, _ := newRenderer(t, s)
			c := newRerenderJobs(t, s, r)
			queue(t, s, c, args)
			runJobs(t, c, 5*time.Second)
		})
	}

	t.Run("stale", func(t *testing.T) {
		run(t, app.RerenderArgs{Scope: app.RerenderStale})
		for _, id := range annStale {
			got := revisionRender(t, s, id)
			if got.version != int(render.CurrentVersion) || !strings.Contains(got.html, "<math") {
				t.Errorf("a stale revision: version %d, %q; want drawn again with its maths", got.version, got.html)
			}
		}
		for _, id := range append(annFresh, boFresh...) {
			if got := revisionRender(t, s, id); got.html != staleHTML {
				t.Errorf("a revision the renderer made drew again: %q", got.html)
			}
		}
		for _, b := range []int64{ann.blog, bo.blog} {
			if n := count(t, s, `SELECT count(*) FROM blogs WHERE id = ? AND renderer_version = ?`, b,
				render.CurrentVersion); n != 1 {
				t.Errorf("the blog %d's texts were not drawn again", b)
			}
		}
	})

	t.Run("embeds", func(t *testing.T) {
		run(t, app.RerenderArgs{Scope: app.RerenderEmbeds})
		if got := revisionRender(t, s, annFresh[0]); got.html == staleHTML {
			t.Error("the safe writer's revision was not drawn again")
		}
		if got := revisionRender(t, s, boFresh[0]); got.html != staleHTML {
			t.Errorf("the rich writer's revision drew again: %q", got.html)
		}
	})

	t.Run("post", func(t *testing.T) {
		run(t, app.RerenderArgs{Scope: app.RerenderPost, ID: boPost})
		got := revisionRender(t, s, boFresh[0])
		wantRich(t, "the post's revision", got.html)
	})

	t.Run("blog rewrites CSS of another trust", func(t *testing.T) {
		// Bo's CSS was rewritten while Bo had the safe set, so its remote
		// font was dropped.
		css := `@font-face { font-family: x; src: url(https://fonts.example/x.woff2) }`
		exec(t, s, `INSERT INTO blog_css (blog_id, source, rewritten, hash, remote_fonts, rewritten_role, updated_at)
			VALUES (?, ?, '', ?, 0, 'user', 7)`, bo.blog, css, strings.Repeat("a", 64))
		run(t, app.RerenderArgs{Scope: app.RerenderBlog, ID: bo.blog})
		var rewritten, hash, role string
		var remote, updated int
		if err := s.DB().QueryRowContext(t.Context(), `SELECT rewritten, hash, rewritten_role, remote_fonts, updated_at
			FROM blog_css WHERE blog_id = ?`, bo.blog).Scan(&rewritten, &hash, &role, &remote, &updated); err != nil {
			t.Fatal(err)
		}
		if role != "trusted" || remote != 1 || !strings.Contains(rewritten, "fonts.example") || updated != 7 {
			t.Errorf("Bo's CSS: %q for %s, remote %d, saved at %d; want it rewritten for trusted, keeping when it was "+
				"saved", rewritten, role, remote, updated)
		}
		if hash == strings.Repeat("a", 64) {
			t.Error("Bo's CSS file kept its old hash")
		}
	})
}

func TestRerenderRefusesBadArgs(t *testing.T) {
	s, _ := newStore(t)
	synctest.Test(t, func(t *testing.T) {
		r, _ := newRenderer(t, s)
		c := newRerenderJobs(t, s, r)
		bad := []app.RerenderArgs{
			{Scope: "nowhere"},
			{Scope: app.RerenderUser},
			{Scope: app.RerenderStale, ID: 3},
			{Scope: app.RerenderPost, ID: 1, Part: app.RerenderBlogs},
			{Scope: app.RerenderBlog, ID: 1, Part: "pages"},
			{Scope: app.RerenderBlog, ID: 1, After: -1},
		}
		for _, a := range bad {
			queue(t, s, c, a)
		}
		runJobs(t, c, 3*time.Second)
		all := rerenderJobs(t, s)
		if len(all) != len(bad) {
			t.Fatalf("%d jobs, want %d", len(all), len(bad))
		}
		for _, j := range all {
			if j.state != "cancelled" {
				t.Errorf("the job %s is %s, want cancelled", describe(j.args), j.state)
			}
		}
	})
}

func TestRoleChangeQueuesRerender(t *testing.T) {
	w := newWorldWith(t, func(s *store.Store) app.Jobs {
		r, _ := newRenderer(t, s)
		return newRerenderJobs(t, s, r)
	})
	ctx := t.Context()
	uma := w.create(t, "uma", account.RoleUser, app.OriginCLI)
	setRole := func(r account.Role) {
		t.Helper()
		if err := w.accounts.SetRole(ctx, app.ActorOperatorCLI, uma.Username, r); err != nil {
			t.Fatalf("SetRole(%s): %v", r, err)
		}
	}
	wantJobs := func(t *testing.T, when string, want ...app.RerenderArgs) {
		t.Helper()
		all := rerenderJobs(t, w.store)
		if len(all) != len(want) {
			t.Fatalf("%s: %d jobs %+v, want %d", when, len(all), all, len(want))
		}
		for i, j := range all {
			if j.args != want[i] {
				t.Errorf("%s: job %d is %s, want %s", when, i, describe(j.args), describe(want[i]))
			}
		}
	}
	user := app.RerenderArgs{Scope: app.RerenderUser, ID: int64(uma.ID)}

	setRole(account.RoleTrusted)
	wantJobs(t, "user to trusted", user)
	setRole(account.RoleAdmin)
	wantJobs(t, "trusted to admin, the same trust", user)

	t.Run("rolled back with its change", func(t *testing.T) {
		ctx := t.Context()
		vic := w.create(t, "vic", account.RoleUser, app.OriginCLI)
		// The change fails after the job is queued, as it records its event.
		exec(t, w.store, `CREATE TRIGGER refuse_vic BEFORE INSERT ON security_events
			WHEN new.kind = 'role-changed' AND new.user_id = `+strconv.FormatInt(int64(vic.ID), 10)+`
			BEGIN SELECT RAISE(ABORT, 'refused'); END`)
		if err := w.accounts.SetRole(ctx, app.ActorOperatorCLI, vic.Username, account.RoleTrusted); err == nil {
			t.Fatal("SetRole succeeded past the refusal")
		}
		if w.get(t, vic.ID).Role != account.RoleUser {
			t.Error("the role changed in a transaction that failed")
		}
		wantJobs(t, "a change that failed", user)
	})

	t.Run("transfer of ownership", func(t *testing.T) {
		ctx := t.Context()
		// The owner gives ownership to a user: the owner, made an admin,
		// keeps its trust; the user gains the rich set.
		olga := w.create(t, "olga", account.RoleOwner, app.OriginCLI)
		wes := w.create(t, "wes", account.RoleUser, app.OriginCLI)
		w.enrol(t, olga.ID)
		w.enrol(t, wes.ID)
		if _, _, err := w.accounts.TransferOwner(ctx, app.ActorOperatorCLI, wes.Username); err != nil {
			t.Fatalf("TransferOwner: %v", err)
		}
		wantJobs(t, "a transfer to a user", user, app.RerenderArgs{Scope: app.RerenderUser, ID: int64(wes.ID)})
		// Back to the admin who owned it: no trust moves.
		if _, _, err := w.accounts.TransferOwner(ctx, app.ActorOperatorCLI, olga.Username); err != nil {
			t.Fatalf("TransferOwner: %v", err)
		}
		wantJobs(t, "a transfer between rich writers", user, app.RerenderArgs{Scope: app.RerenderUser, ID: int64(wes.ID)})
	})

	t.Run("with nothing to queue jobs", func(t *testing.T) {
		ctx := t.Context()
		v := newWorldWith(t, func(*store.Store) app.Jobs { return nil })
		xia := v.create(t, "xia", account.RoleUser, app.OriginCLI)
		if err := v.accounts.SetRole(ctx, app.ActorOperatorCLI, xia.Username, account.RoleTrusted); err == nil {
			t.Error("SetRole with no Jobs queued nothing, and said nothing")
		}
		if v.get(t, xia.ID).Role != account.RoleUser {
			t.Error("the role changed though its job was not queued")
		}
		// A change that queues nothing needs no Jobs.
		if err := v.accounts.SetRole(ctx, app.ActorOperatorCLI, xia.Username, account.RoleUser); err != nil {
			t.Errorf("SetRole to the role it has: %v", err)
		}
	})
}

// failingJobs queues each job with inner, then fails.
type failingJobs struct{ inner app.Jobs }

var errQueue = errors.New("queueing failed")

func (f failingJobs) InsertTx(ctx context.Context, tx *sql.Tx, args river.JobArgs) (bool, error) {
	if _, err := f.inner.InsertTx(ctx, tx, args); err != nil {
		return false, err
	}
	return false, errQueue
}

func (f failingJobs) InsertTxAt(ctx context.Context, tx *sql.Tx, args river.JobArgs, at time.Time) (bool, error) {
	if _, err := f.inner.InsertTxAt(ctx, tx, args, at); err != nil {
		return false, err
	}
	return false, errQueue
}

func TestQueueFailureRollsBackRole(t *testing.T) {
	w := newWorldWith(t, func(s *store.Store) app.Jobs {
		r, _ := newRenderer(t, s)
		return failingJobs{inner: newRerenderJobs(t, s, r)}
	})
	yan := w.create(t, "yan", account.RoleUser, app.OriginCLI)
	if err := w.accounts.SetRole(t.Context(), app.ActorOperatorCLI, yan.Username, account.RoleTrusted); !errors.Is(err, errQueue) {
		t.Fatalf("SetRole: %v, want the queue's error", err)
	}
	if w.get(t, yan.ID).Role != account.RoleUser {
		t.Error("the role changed though its job was not queued")
	}
	if all := rerenderJobs(t, w.store); len(all) != 0 {
		t.Errorf("jobs %+v kept from a transaction that rolled back", all)
	}
}

func TestStaleQueuedOnce(t *testing.T) {
	s, _ := newStore(t)
	r, logs := newRenderer(t, s)
	c := newRerenderJobs(t, s, r)
	if err := r.QueueStale(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	if all := rerenderJobs(t, s); len(all) != 0 {
		t.Fatalf("with nothing stale, jobs %+v", all)
	}
	zed := addWriter(t, s, "zed", account.RoleUser, render.MathsOff)
	post, _ := addPost(t, s, zed)
	addRevisions(t, s, post, 2, "x", 0, account.RoleUser)
	for range 2 {
		if err := r.QueueStale(t.Context(), c); err != nil {
			t.Fatal(err)
		}
	}
	if all := rerenderJobs(t, s); len(all) != 1 || all[0].args != (app.RerenderArgs{Scope: app.RerenderStale}) {
		t.Errorf("jobs %+v, want one stale job", all)
	}
	// Logged once, as the second start found the job waiting: two
	// revisions and the blog.
	recs := logRecords(t, logs, "renders older than this Pisati's renderer were queued to be drawn again")
	if len(recs) != 1 || recs[0]["stale"] != float64(3) || recs[0]["renderer"] != float64(render.CurrentVersion) {
		t.Errorf("logged %v, want one record of 3 stale renders", recs)
	}
}

func TestRerenderDropsRendersWhoseInputsChanged(t *testing.T) {
	s, _ := newStore(t)
	// Cy is demoted while the job draws Cy's posts for the rich set; Di,
	// with the safe set, sees the embed-host list change meanwhile; Ed,
	// with the rich set, does not depend on the list.
	cy := addWriter(t, s, "cy", account.RoleTrusted, render.MathsOff)
	di := addWriter(t, s, "di", account.RoleUser, render.MathsOff)
	ed := addWriter(t, s, "ed", account.RoleTrusted, render.MathsOff)
	cyPost, _ := addPost(t, s, cy)
	diPost, _ := addPost(t, s, di)
	edPost, _ := addPost(t, s, ed)
	cyRevs := addRevisions(t, s, cyPost, 2, richBody, 0, account.RoleTrusted)
	diRevs := addRevisions(t, s, diPost, 2, richBody, 0, account.RoleUser)
	edRevs := addRevisions(t, s, edPost, 2, richBody, 0, account.RoleTrusted)
	synctest.Test(t, func(t *testing.T) {
		r, logs := newRenderer(t, s)
		app.SetAfterRender(r, func(ctx context.Context) {
			if _, err := s.DB().ExecContext(ctx, `UPDATE users SET role = 'user' WHERE id = ?`, cy.user); err != nil {
				t.Error(err)
			}
			if _, err := s.DB().ExecContext(ctx, `INSERT INTO embed_hosts (host) VALUES ('media.example.org')`); err != nil {
				t.Error(err)
			}
		})
		c := newRerenderJobs(t, s, r)
		queue(t, s, c, app.RerenderArgs{Scope: app.RerenderStale})
		runJobs(t, c, 3*time.Second)
		// Ed's two revisions and blog; nothing of Cy's or Di's.
		if tries := logRecords(t, logs, "posts were drawn again"); len(tries) == 0 || tries[0]["rendered"] != float64(3) {
			t.Errorf("logged %v, want the first try to store 3 renders", tries)
		}
	})
	for _, id := range append(cyRevs, diRevs...) {
		if got := revisionRender(t, s, id); got.html != staleHTML || got.version != 0 {
			t.Errorf("revision %d stored a render whose inputs changed after it was drawn: %q", id, got.html)
		}
	}
	for _, id := range edRevs {
		wantRich(t, "a revision whose inputs held", revisionRender(t, s, id).html)
	}
}
