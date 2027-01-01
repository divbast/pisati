// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/riverqueue/river"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/jobs"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
	"github.com/pisati-platform/pisati/internal/testtier"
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
	testtier.Slow(t)
	t.Parallel()
	s, _ := newStore(t)
	wren := addWriter(t, s, "wren", account.RoleTrusted, render.MathsOff)
	post := addPost(t, s, wren)
	revs := addRevisions(t, s, post, 250, richBody, int(render.CurrentVersion), account.RoleUser)
	synctest.Test(t, func(t *testing.T) {
		r, logs := newRenderer(t, s)
		c := newRerenderJobs(t, s, r)
		queue(t, s, c, app.RerenderArgs{Scope: app.RerenderUser, ID: wren.user})
		runJobs(t, c, 10*time.Second)

		all := storedJobs[app.RerenderArgs](t, s, "rerender")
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

	stamp := app.RenderStamp(testFingerprint(), render.TrustRich, render.MathsOff, starterHosts(t)).String()
	for _, id := range revs {
		got := revisionRender(t, s, id)
		if got.role != "trusted" || got.stamp != stamp || got.version != int(render.CurrentVersion) {
			t.Fatalf("revision %d: role %s, stamp %q, version %d; want trusted, %q, %d", id, got.role, got.stamp,
				got.version, stamp, render.CurrentVersion)
		}
		wantRich(t, "a revision drawn again", got.html)
	}
	var desc, sig, role, blogStamp string
	var version int
	if err := s.DB().QueryRowContext(t.Context(), `SELECT description_html, signature_html, rendered_role,
		renderer_version, render_stamp FROM blogs WHERE id = ?`, wren.blog).Scan(&desc, &sig, &role, &version,
		&blogStamp); err != nil {
		t.Fatal(err)
	}
	if want := app.BlogTextsStamp(testFingerprint(), render.TrustRich, starterHosts(t)).String(); blogStamp != want {
		t.Errorf("the blog's texts have the stamp %q, want %q", blogStamp, want)
	}
	if !strings.Contains(desc, "<em>short</em>") || role != "trusted" || version != int(render.CurrentVersion) {
		t.Errorf("the blog's description %q, role %s, version %d; want it drawn again for trusted", desc, role, version)
	}
	wantRichSig(t, sig)
	// The signature's style needs the page's style attributes; the
	// description holds none.
	if n := count(t, s, `SELECT count(*) FROM blogs WHERE id = ? AND signature_needs_styles = 1
		AND description_needs_styles = 0`, wren.blog); n != 1 {
		t.Error("the blog's texts drawn again do not say the signature needs style attributes")
	}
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
	testtier.Slow(t)
	t.Parallel()
	s, _ := newStore(t)
	// Ann writes with the safe set, with maths on; Bo with the rich set.
	ann := addWriter(t, s, "ann", account.RoleUser, render.MathsOn)
	bo := addWriter(t, s, "bo", account.RoleTrusted, render.MathsOff)
	annPost := addPost(t, s, ann)
	boPost := addPost(t, s, bo)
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
	testtier.Slow(t)
	t.Parallel()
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
		all := storedJobs[app.RerenderArgs](t, s, "rerender")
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
	t.Parallel()
	w := newWorldWith(t, func(s *store.Store) app.Jobs {
		r, _ := newRenderer(t, s)
		return newRerenderJobs(t, s, r)
	})
	ctx := t.Context()
	uma := w.create(t, "uma", account.RoleUser, app.OriginCLI)
	setRole := func(r account.Role) {
		t.Helper()
		if err := w.accounts.SetRole(ctx, app.ByOperator{}, uma.Username, r); err != nil {
			t.Fatalf("SetRole(%s): %v", r, err)
		}
	}
	wantJobs := func(t *testing.T, when string, want ...app.RerenderArgs) {
		t.Helper()
		all := storedJobs[app.RerenderArgs](t, w.store, "rerender")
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
		if err := w.accounts.SetRole(ctx, app.ByOperator{}, vic.Username, account.RoleTrusted); err == nil {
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
		if _, _, err := w.accounts.TransferOwner(ctx, app.ByOperator{}, wes.Username); err != nil {
			t.Fatalf("TransferOwner: %v", err)
		}
		wantJobs(t, "a transfer to a user", user, app.RerenderArgs{Scope: app.RerenderUser, ID: int64(wes.ID)})
		// Back to the admin who owned it: no trust moves.
		if _, _, err := w.accounts.TransferOwner(ctx, app.ByOperator{}, olga.Username); err != nil {
			t.Fatalf("TransferOwner: %v", err)
		}
		wantJobs(t, "a transfer between rich writers", user, app.RerenderArgs{Scope: app.RerenderUser, ID: int64(wes.ID)})
	})

	t.Run("with nothing to queue jobs", func(t *testing.T) {
		ctx := t.Context()
		v := newWorldWith(t, func(*store.Store) app.Jobs { return nil })
		xia := v.create(t, "xia", account.RoleUser, app.OriginCLI)
		if err := v.accounts.SetRole(ctx, app.ByOperator{}, xia.Username, account.RoleTrusted); err == nil {
			t.Error("SetRole with no Jobs queued nothing, and said nothing")
		}
		if v.get(t, xia.ID).Role != account.RoleUser {
			t.Error("the role changed though its job was not queued")
		}
		// A change that queues nothing needs no Jobs.
		if err := v.accounts.SetRole(ctx, app.ByOperator{}, xia.Username, account.RoleUser); err != nil {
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
	t.Parallel()
	w := newWorldWith(t, func(s *store.Store) app.Jobs {
		r, _ := newRenderer(t, s)
		return failingJobs{inner: newRerenderJobs(t, s, r)}
	})
	yan := w.create(t, "yan", account.RoleUser, app.OriginCLI)
	if err := w.accounts.SetRole(t.Context(), app.ByOperator{}, yan.Username, account.RoleTrusted); !errors.Is(err, errQueue) {
		t.Fatalf("SetRole: %v, want the queue's error", err)
	}
	if w.get(t, yan.ID).Role != account.RoleUser {
		t.Error("the role changed though its job was not queued")
	}
	if all := storedJobs[app.RerenderArgs](t, w.store, "rerender"); len(all) != 0 {
		t.Errorf("jobs %+v kept from a transaction that rolled back", all)
	}
}

func TestStaleQueuedOnce(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	r, logs := newRenderer(t, s)
	c := newRerenderJobs(t, s, r)
	if err := r.QueueStale(t.Context(), c); err != nil {
		t.Fatal(err)
	}
	if all := storedJobs[app.RerenderArgs](t, s, "rerender"); len(all) != 0 {
		t.Fatalf("with nothing stale, jobs %+v", all)
	}
	zed := addWriter(t, s, "zed", account.RoleUser, render.MathsOff)
	post := addPost(t, s, zed)
	addRevisions(t, s, post, 2, "x", 0, account.RoleUser)
	for range 2 {
		if err := r.QueueStale(t.Context(), c); err != nil {
			t.Fatal(err)
		}
	}
	if all := storedJobs[app.RerenderArgs](t, s, "rerender"); len(all) != 1 || all[0].args != (app.RerenderArgs{Scope: app.RerenderStale}) {
		t.Errorf("jobs %+v, want one stale job", all)
	}
	// Logged once, as the second start found the job waiting: two
	// revisions and the blog.
	recs := logRecords(t, logs, "renders older than this Pisati's renderer were queued to be drawn again")
	if len(recs) != 1 || recs[0]["stale"] != float64(3) || recs[0]["renderer"] != float64(render.CurrentVersion) {
		t.Errorf("logged %v, want one record of 3 stale renders", recs)
	}
}

func TestOtherLibrariesMakeRendersStale(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	s, _ := newStore(t)
	kit := addWriter(t, s, "kit", account.RoleUser, render.MathsOff)
	post := addPost(t, s, kit)
	revs := addRevisions(t, s, post, 2, "Some *text*", int(render.CurrentVersion), account.RoleUser)
	exec(t, s, `UPDATE blogs SET renderer_version = ?, renderer_fingerprint = ?, render_stamp = ? WHERE id = ?`,
		render.CurrentVersion, testFingerprint().String(),
		app.BlogTextsStamp(testFingerprint(), render.TrustSafe, starterHosts(t)).String(), kit.blog)

	// Made with the libraries this build has: nothing is stale.
	same, _ := newRenderer(t, s)
	if err := same.QueueStale(t.Context(), newRerenderJobs(t, s, same)); err != nil {
		t.Fatal(err)
	}
	if all := storedJobs[app.RerenderArgs](t, s, "rerender"); len(all) != 0 {
		t.Fatalf("with the same libraries, jobs %+v", all)
	}

	// A build with other libraries finds every render stale, and draws
	// each again.
	synctest.Test(t, func(t *testing.T) {
		other, _ := newRendererWith(t, s, otherFingerprint())
		c := newRerenderJobs(t, s, other)
		if err := other.QueueStale(t.Context(), c); err != nil {
			t.Fatal(err)
		}
		if all := storedJobs[app.RerenderArgs](t, s, "rerender"); len(all) != 1 || all[0].args != (app.RerenderArgs{Scope: app.RerenderStale}) {
			t.Fatalf("with other libraries, jobs %+v, want one stale job", all)
		}
		runJobs(t, c, 5*time.Second)
	})
	want := app.RenderStamp(otherFingerprint(), render.TrustSafe, render.MathsOff, starterHosts(t)).String()
	for _, id := range revs {
		if got := revisionRender(t, s, id); got.html == staleHTML || got.stamp != want {
			t.Errorf("a revision made with other libraries: %q, stamp %q; want drawn again, stamped %q", got.html,
				got.stamp, want)
		}
	}
	if n := count(t, s, `SELECT count(*) FROM revisions WHERE renderer_fingerprint = ?`,
		otherFingerprint().String()); n != len(revs) {
		t.Errorf("%d revisions carry the new libraries' fingerprint, want %d", n, len(revs))
	}
	if n := count(t, s, `SELECT count(*) FROM blogs WHERE id = ? AND renderer_fingerprint = ?`, kit.blog,
		otherFingerprint().String()); n != 1 {
		t.Error("the blog's texts were not drawn again with the new libraries")
	}
}

// onceAfterRow has r's rerender tries run change once, after the first
// row a try draws: a change made while a try runs.
func onceAfterRow(t *testing.T, r *app.Renderer, change func(ctx context.Context) error) {
	t.Helper()
	var once sync.Once
	app.SetAfterRow(r, func(ctx context.Context) {
		once.Do(func() {
			if err := change(ctx); err != nil {
				t.Error(err)
			}
		})
	})
}

// execCtx returns a change that runs q on s.
func execCtx(s *store.Store, q string, args ...any) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		_, err := s.DB().ExecContext(ctx, q, args...)
		return err
	}
}

// staleWriter stores a writer of role, with a post of n revisions of
// richBody, all drawn by an older renderer.
func staleWriter(t *testing.T, s *store.Store, name string, role account.Role, n int) (writer, []int64) {
	t.Helper()
	w := addWriter(t, s, name, role, render.MathsOff)
	post := addPost(t, s, w)
	return w, addRevisions(t, s, post, n, richBody, 0, account.RoleUser)
}

// runStale runs the stale job on s with r until it has converged.
func runStale(t *testing.T, s *store.Store, r *app.Renderer, d time.Duration) {
	t.Helper()
	c := newRerenderJobs(t, s, r)
	queue(t, s, c, app.RerenderArgs{Scope: app.RerenderStale})
	runJobs(t, c, d)
}

// runStaleUntilDone runs the stale job on s with r, on a Client that
// polls every poll, until no rerender job is still to run, failing the
// test if one still is after limit.
func runStaleUntilDone(t *testing.T, s *store.Store, r *app.Renderer, poll, limit time.Duration) {
	t.Helper()
	c := newRerenderJobsPolling(t, s, r, poll)
	queue(t, s, c, app.RerenderArgs{Scope: app.RerenderStale})
	runJobsUntilDoneEvery(t, c, s, "rerender", poll, limit)
}

// wantAllDrawn fails the test unless every revision of ids holds the
// render this renderer makes under stamp, which set checks: wantRich or
// wantSafe.
func wantAllDrawn(t *testing.T, s *store.Store, ids []int64, stamp app.Stamp, set func(testing.TB, string, string)) {
	t.Helper()
	for _, id := range ids {
		got := revisionRender(t, s, id)
		if got.version != int(render.CurrentVersion) || got.stamp != stamp.String() {
			t.Errorf("revision %d: version %d, stamp %q; want %d, %q", id, got.version, got.stamp, render.CurrentVersion,
				stamp)
			continue
		}
		set(t, "a revision", got.html)
	}
}

func TestRerenderThroughSameTrustChange(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	s, _ := newStore(t)
	// Fay is made an admin while the job draws Fay's posts for trusted:
	// the trust is the same, so no job is queued for it, and every render
	// must still be stored.
	fay, revs := staleWriter(t, s, "fay", account.RoleTrusted, 3)
	synctest.Test(t, func(t *testing.T) {
		r, logs := newRenderer(t, s)
		onceAfterRow(t, r, execCtx(s, `UPDATE users SET role = 'admin' WHERE id = ?`, fay.user))
		runStale(t, s, r, time.Minute)
		// What the render depends on held, so the one try stored it all.
		if tries := logRecords(t, logs, "posts were drawn again"); len(tries) != 1 || tries[0]["rendered"] != float64(4) {
			t.Errorf("logged %v, want one try storing the 3 revisions and the blog", tries)
		}
	})
	wantAllDrawn(t, s, revs, app.RenderStamp(testFingerprint(), render.TrustRich, render.MathsOff, starterHosts(t)), wantRich)
}

func TestRerenderThroughDemotion(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	s, _ := newStore(t)
	// Gus is made a user while the job draws Gus's posts for trusted. The
	// job the change queues is the one already running, which River does
	// not queue twice: the running try must draw them again itself.
	gus, revs := staleWriter(t, s, "gus", account.RoleTrusted, 3)
	synctest.Test(t, func(t *testing.T) {
		r, _ := newRenderer(t, s)
		onceAfterRow(t, r, execCtx(s, `UPDATE users SET role = 'user' WHERE id = ?`, gus.user))
		runStale(t, s, r, time.Minute)
	})
	wantAllDrawn(t, s, revs, app.RenderStamp(testFingerprint(), render.TrustSafe, render.MathsOff, starterHosts(t)), wantSafe)
}

func TestRerenderThroughEmbedChange(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	s, _ := newStore(t)
	// The embed-host list changes while the embeds job draws Hal's posts,
	// a safe writer's; Ida's, rich, do not depend on it.
	_, halRevs := staleWriter(t, s, "hal", account.RoleUser, 3)
	_, idaRevs := staleWriter(t, s, "ida", account.RoleTrusted, 2)
	added, err := render.ParseEmbedHost("media.example.org")
	if err != nil {
		t.Fatal(err)
	}
	after, err := render.NewEmbedHosts(append(render.StarterEmbedHosts(), added))
	if err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		r, _ := newRenderer(t, s)
		onceAfterRow(t, r, execCtx(s, `INSERT INTO embed_hosts (host) VALUES ('media.example.org')`))
		runStale(t, s, r, time.Minute)
	})
	wantAllDrawn(t, s, halRevs, app.RenderStamp(testFingerprint(), render.TrustSafe, render.MathsOff, after), wantSafe)
	wantAllDrawn(t, s, idaRevs, app.RenderStamp(testFingerprint(), render.TrustRich, render.MathsOff, after), wantRich)
}

func TestRerenderTryStopsAtItsDeadline(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	s, _ := newStore(t)
	// Each row takes a minute to draw: a batch of 8 would take longer
	// than a try may run.
	_, revs := staleWriter(t, s, "jo", account.RoleUser, 8)
	synctest.Test(t, func(t *testing.T) {
		r, logs := newRenderer(t, s)
		app.SetAfterRow(r, func(context.Context) { time.Sleep(time.Minute) })
		// The tries run for minutes, which a poll every 10 s, rather than
		// Pisati's every second, divides as finely as the test needs: each
		// poll is a query on every queue, which costs real time in the
		// bubble.
		runStaleUntilDone(t, s, r, 10*time.Second, time.Hour)
		tries := logRecords(t, logs, "posts were drawn again")
		if len(tries) < 2 {
			t.Errorf("logged %v, want the batch drawn over several tries", tries)
		}
		for _, j := range storedJobs[app.RerenderArgs](t, s, "rerender") {
			if j.state != "completed" {
				t.Errorf("the job %s is %s, want completed", describe(j.args), j.state)
			}
		}
	})
	wantAllDrawn(t, s, revs, app.RenderStamp(testFingerprint(), render.TrustSafe, render.MathsOff, starterHosts(t)), wantSafe)
}

func TestChangeWhileRunningGetsItsOwnJob(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	kit, _ := staleWriter(t, s, "kit", account.RoleUser, 2)
	args := app.RerenderArgs{Scope: app.RerenderUser, ID: kit.user}
	synctest.Test(t, func(t *testing.T) {
		r, _ := newRenderer(t, s)
		c := newRerenderJobs(t, s, r)
		// A change that commits while the job runs queues the job with
		// the same arguments: it must be queued, and run.
		onceAfterRow(t, r, func(ctx context.Context) error {
			return s.InSQLTx(ctx, func(tx *sql.Tx, _ *storedb.Queries) error {
				queued, err := c.InsertTx(ctx, tx, args)
				if !queued && err == nil {
					t.Error("the change's job was not queued while the job ran")
				}
				return err
			})
		})
		queue(t, s, c, args)
		runJobs(t, c, 5*time.Second)
	})
	all := storedJobs[app.RerenderArgs](t, s, "rerender")
	if len(all) != 2 {
		t.Fatalf("jobs %+v, want the first and the change's", all)
	}
	for _, j := range all {
		if j.state != "completed" || j.args != args {
			t.Errorf("the job %s is %s, want %s completed", describe(j.args), j.state, describe(args))
		}
	}
}

func TestDroppedButFreshCountsAsDone(t *testing.T) {
	t.Parallel()
	s, _ := newStore(t)
	lou := addWriter(t, s, "lou", account.RoleUser, render.MathsOff)
	fresh := app.BlogTextsStamp(testFingerprint(), render.TrustSafe, starterHosts(t)).String()
	synctest.Test(t, func(t *testing.T) {
		r, logs := newRenderer(t, s)
		// Lou saves the blog's settings while the job draws it: the save
		// stores its own render, fresh for the new text.
		onceAfterRow(t, r, execCtx(s, `UPDATE blogs SET description = 'New', description_html = '<p>new</p>',
			renderer_version = ?, render_stamp = ?, rendered_role = 'user' WHERE id = ?`, render.CurrentVersion, fresh,
			lou.blog))
		c := newRerenderJobs(t, s, r)
		queue(t, s, c, app.RerenderArgs{Scope: app.RerenderBlog, ID: lou.blog})
		runJobs(t, c, 5*time.Second)
		if tries := logRecords(t, logs, "posts were drawn again"); len(tries) != 1 || tries[0]["left"] != false {
			t.Errorf("logged %v, want one try, with nothing left", tries)
		}
	})
	if n := count(t, s, `SELECT count(*) FROM blogs WHERE id = ? AND description_html = '<p>new</p>'`, lou.blog); n != 1 {
		t.Error("the save's own render was overwritten")
	}
}

func TestWriterSavingEveryTryCannotHoldTheJob(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	s, _ := newStore(t)
	most := addWriter(t, s, "max", account.RoleUser, render.MathsOff)
	synctest.Test(t, func(t *testing.T) {
		r, logs := newRenderer(t, s)
		// Max saves the blog's settings during every try, and the save's
		// render is stale (it waits for its own job).
		saves := 0
		app.SetAfterRow(r, func(ctx context.Context) {
			saves++
			if _, err := s.DB().ExecContext(ctx, `UPDATE blogs SET description = ? WHERE id = ?`,
				"Save "+strconv.Itoa(saves), most.blog); err != nil {
				t.Error(err)
			}
		})
		c := newRerenderJobs(t, s, r)
		queue(t, s, c, app.RerenderArgs{Scope: app.RerenderStale})
		runJobsUntilDone(t, c, s, "rerender", time.Hour)
		tries := logRecords(t, logs, "posts were drawn again")
		if len(tries) != app.RerenderMaxRetries+1 {
			t.Fatalf("logged %d tries, want the first and %d retries", len(tries), app.RerenderMaxRetries)
		}
		// Each retry waits twice as long as the one before. River stores
		// a job's times to the millisecond, rounded, so a retry can run
		// up to half a millisecond before the logged time plus its wait:
		// both times are compared to the millisecond, and a gap a whole
		// millisecond short of its wait still fails.
		at := func(i int) time.Time {
			stamp, ok := tries[i]["time"].(string)
			if !ok {
				t.Fatalf("try %d logged no time: %v", i, tries[i])
			}
			v, err := time.Parse(time.RFC3339Nano, stamp)
			if err != nil {
				t.Fatal(err)
			}
			return v.Truncate(time.Millisecond)
		}
		for i := 1; i < len(tries); i++ {
			if wait, want := at(i).Sub(at(i-1)), app.RerenderRetryDelay<<(i-1); wait < want {
				t.Errorf("retry %d came %v after the try before, want at least %v", i, wait, want)
			}
		}
		all := storedJobs[app.RerenderArgs](t, s, "rerender")
		if len(all) != 1 || all[0].state != "completed" {
			t.Errorf("jobs %+v, want the one, completed", all)
		}
	})
}
