// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"crypto/rand"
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
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/jobs"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// TestForeignPostIsMissing: every Posts method given bob's post or blog
// from another account's session, a user's, an admin's or the owner's,
// and given an ID no post or blog has from bob's own, is *app.NotFoundError,
// each the same error; and bob's post is left as it was.
func TestForeignPostIsMissing(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	bob := w.writer(t, "bob", account.RoleUser)
	bobs := w.create(t, bob, titled("Bob's", "Bob's text"), app.HowPublish)
	sessions := []blogWriter{
		w.writer(t, "alice", account.RoleUser), w.writer(t, "ada", account.RoleAdmin),
		w.writer(t, "olga", account.RoleOwner),
	}
	type call struct {
		name string
		blog bool
		do   func(app.Session, account.PublicID) error
	}
	calls := []call{
		{name: "Save", do: func(s app.Session, id account.PublicID) error {
			_, err := w.posts.Save(t.Context(), s, id, 1, text("taken over"), app.HowSave)
			return err
		}},
		{name: "Autosave", do: func(s app.Session, id account.PublicID) error {
			_, err := w.posts.Save(t.Context(), s, id, 1, text("taken over"), app.HowAutosave)
			return err
		}},
		{name: "Get", do: func(s app.Session, id account.PublicID) error {
			_, err := w.posts.Get(t.Context(), s, id)
			return err
		}},
		{name: "Delete", do: func(s app.Session, id account.PublicID) error {
			return w.posts.Delete(t.Context(), s, id)
		}},
		{name: "Create", blog: true, do: func(s app.Session, id account.PublicID) error {
			_, err := w.posts.Create(t.Context(), s, id, newKey(t), text("planted"), app.HowSave)
			return err
		}},
		{name: "ListBlog", blog: true, do: func(s app.Session, id account.PublicID) error {
			_, err := w.posts.ListBlog(t.Context(), s, id, app.GroupPages{})
			return err
		}},
	}
	var first string
	for _, c := range calls {
		target := bobs
		if c.blog {
			target = bob.blog.PublicID
		}
		for _, other := range sessions {
			err := c.do(w.sess(t, other), target)
			if _, ok := errors.AsType[*app.NotFoundError](err); !ok {
				t.Errorf("%s of bob's by %s: %v, want *app.NotFoundError", c.name, other.acct.Username, err)
				continue
			}
			if first == "" {
				first = err.Error()
			} else if err.Error() != first {
				t.Errorf("%s by %s: %q, want the same error as every other, %q", c.name, other.acct.Username, err, first)
			}
		}
		err := c.do(w.sess(t, bob), newPublicID(t))
		if _, ok := errors.AsType[*app.NotFoundError](err); !ok || err.Error() != first {
			t.Errorf("%s of an ID nothing has: %v, want the same *app.NotFoundError", c.name, err)
		}
	}
	if r := w.row(t, bobs); r.body != "Bob's text" || r.version != 1 || r.state != "published" {
		t.Errorf("bob's post is %+v, want it as it was", r)
	}
	if n := w.count(t, `SELECT count(*) FROM posts`); n != 1 {
		t.Errorf("%d posts, want bob's alone", n)
	}
}

// TestPostsNeedAFullSession: no session is *app.UnauthenticatedError, and a
// session that may only enrol is *app.ForbiddenError, for every method.
func TestPostsNeedAFullSession(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, text("x"), app.HowSave)
	_, enrolling := w.newcomer(t, "nell", account.StateActive)
	for _, tc := range []struct {
		name string
		s    app.Session
		want func(error) bool
	}{
		{"no session", app.Session{}, func(err error) bool { _, ok := errors.AsType[*app.UnauthenticatedError](err); return ok }},
		{"an enrolling session", w.session(t, enrolling), func(err error) bool {
			_, ok := errors.AsType[*app.ForbiddenError](err)
			return ok
		}},
	} {
		errs := []error{
			second(w.posts.Save(t.Context(), tc.s, id, 1, text("y"), app.HowSave)),
			second(w.posts.Get(t.Context(), tc.s, id)),
			w.posts.Delete(t.Context(), tc.s, id),
			second(w.posts.ListBlog(t.Context(), tc.s, alice.blog.PublicID, app.GroupPages{})),
		}
		_, err := w.posts.Create(t.Context(), tc.s, alice.blog.PublicID, newKey(t), text("y"), app.HowSave)
		errs = append(errs, err)
		for i, err := range errs {
			if !tc.want(err) {
				t.Errorf("%s, call %d: %v", tc.name, i, err)
			}
		}
	}
	var zero app.Posts
	if err := zero.Made(); err == nil {
		t.Error("the zero Posts is made")
	}
	if _, err := zero.Get(t.Context(), w.sess(t, alice), id); err == nil || isAppError(err) {
		t.Errorf("Get on the zero Posts: %v, want an error, a bug", err)
	}
}

// TestNewPostsRefusesMissing: NewPosts names each dependency it is not
// given.
func TestNewPostsRefusesMissing(t *testing.T) {
	t.Parallel()
	_, err := app.NewPosts(app.PostsDeps{})
	if err == nil {
		t.Fatal("NewPosts took no dependencies")
	}
	for _, want := range []string{"store", "Renderer", "Blogs", "Shares", "Jobs", "clock", "random source"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("NewPosts' error %q does not name the %s", err, want)
		}
	}
}

// TestDeletePost: deleting a post deletes it, its revisions, its working
// render, its slugs, its tags and its share link, at once.
func TestDeletePost(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	keep := w.create(t, alice, titled("Kept", "#kept"), app.HowPublish)
	e := titled("Gone", "Soon #gone")
	id := w.create(t, alice, e, app.HowPublish)
	e.Slug = "renamed"
	w.saved(t, alice, id, 1, e, app.HowPublish)
	internal := w.row(t, id).id
	exec(t, w.s, `INSERT INTO share_links (post_id, token_hash, created_at, expires_at) VALUES (?, randomblob(32), 1, 2)`,
		internal)
	exec(t, w.s, `INSERT INTO working_renders (post_id, version, stamp, html, summary, display_title, tags, needs_maths,
		needs_code, needs_styles, signature_hidden, maths_failed, renderer_version, rendered_role)
		VALUES (?, 2, 's', '<p>Soon</p>', '', '', '[]', 0, 0, 0, 0, 0, 1, 'user')`, internal)
	if err := w.posts.Delete(t.Context(), w.sess(t, alice), id); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	for _, table := range []string{
		"posts WHERE id", "revisions WHERE post_id", "working_renders WHERE post_id",
		"post_slugs WHERE post_id", "post_tags WHERE post_id", "share_links WHERE post_id",
	} {
		if n := w.count(t, `SELECT count(*) FROM `+table+` = ?`, internal); n != 0 {
			t.Errorf("%d rows left in %s", n, table)
		}
	}
	if r := w.row(t, keep); r.state != "published" || len(w.revisions(t, keep)) != 1 {
		t.Errorf("the other post is %+v, want it kept", r)
	}
	if _, err := w.posts.Get(t.Context(), w.sess(t, alice), id); !isNotFound(err) {
		t.Errorf("Get of the deleted post: %v, want *app.NotFoundError", err)
	}
}

// TestLimits: a blog's 51st page and its 10,001st post are refused as
// *app.ConflictError, wrapping the core's reason, and nothing is made.
func TestLimits(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	blogID := w.count(t, `SELECT id FROM blogs WHERE public_id = ?`, alice.blog.PublicID.String())
	insert := func(kind string, n int) {
		t.Helper()
		menu := "NULL"
		if kind == "page" {
			menu = "1"
		}
		exec(t, w.s, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
			INSERT INTO posts (public_id, blog_id, kind, state, slug, menu_place, lang, dir, created_at, updated_at)
			SELECT ? || '-' || i, ?, ?, 'draft', ? || '-' || i, `+menu+`, 'en', 'auto', 1, 1 FROM n`,
			n, kind, blogID, kind, kind)
	}
	page := app.Edit{Date: post.NoDate{}, Text: "x", Lang: "en", Kind: post.KindPage, Menu: "2"}
	insert("page", post.MaxPages)
	_, err := w.posts.Create(t.Context(), w.sess(t, alice), alice.blog.PublicID, newKey(t), page, app.HowSave)
	if _, ok := errors.AsType[*app.ConflictError](err); !ok || !errors.Is(err, post.ErrPageLimit) {
		t.Errorf("the 51st page: %v, want *app.ConflictError wrapping post.ErrPageLimit", err)
	}
	// A post turned into a page counts as a page.
	id := w.create(t, alice, text("a post"), app.HowSave)
	_, err = w.posts.Save(t.Context(), w.sess(t, alice), id, 1, page, app.HowSave)
	if _, ok := errors.AsType[*app.ConflictError](err); !ok || !errors.Is(err, post.ErrPageLimit) {
		t.Errorf("a post made the 51st page: %v, want *app.ConflictError wrapping post.ErrPageLimit", err)
	}
	// The pages count once: with them, the blog holds 9,999, and takes
	// one more post.
	insert("post", post.MaxPosts-post.MaxPages-2)
	if _, err := w.posts.Create(t.Context(), w.sess(t, alice), alice.blog.PublicID, newKey(t), text("the last"),
		app.HowAutosave); err != nil {
		t.Errorf("the 10,000th post, beside %d pages: %v, want it made", post.MaxPages, err)
	}
	_, err = w.posts.Create(t.Context(), w.sess(t, alice), alice.blog.PublicID, newKey(t), text("one more"),
		app.HowAutosave)
	if _, ok := errors.AsType[*app.ConflictError](err); !ok || !errors.Is(err, post.ErrPostLimit) {
		t.Errorf("the 10,001st post: %v, want *app.ConflictError wrapping post.ErrPostLimit", err)
	}
	if n := w.count(t, `SELECT count(*) FROM posts`); n != post.MaxPosts {
		t.Errorf("%d posts, want %d", n, post.MaxPosts)
	}
}

// TestGetAndListBlog: Get shows the pad its working copy, its date in the
// blog's zone; ListBlog sorts the drafts, the scheduled posts, with the
// overdue marked, the published ones by date, the first public time for
// one with no date, and the pages by place, each with its title or none,
// and whether it has changes its readers do not see.
func TestGetAndListBlog(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	if err := w.blogs.SaveSettings(t.Context(), w.sess(t, alice), alice.blog.PublicID, validForm()); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	dated := titled("Dated", "x")
	dated.Date = formDate("2026-01-02T03:04")
	old := w.create(t, alice, dated, app.HowPublish)
	plain := w.create(t, alice, text("Its first sentence. And more."), app.HowPublish)
	w.saved(t, alice, plain, 1, text("Its first sentence. Changed."), app.HowAutosave)
	soon := titled("Soon", "x")
	soon.Date = formDate("2099-01-01T00:00")
	sched := w.create(t, alice, soon, app.HowPublish)
	soon.Date = formDate("2098-01-01T00:00")
	overdue := w.create(t, alice, soon, app.HowPublish)
	exec(t, w.s, `UPDATE posts SET scheduled_at = ? WHERE public_id = ?`, ms(at.Add(-time.Hour)), overdue.String())
	draft := w.create(t, alice, text(""), app.HowAutosave)
	pageB := w.create(t, alice, app.Edit{Date: post.NoDate{}, Title: "B", Text: "x", Lang: "en", Kind: post.KindPage, Menu: "2"},
		app.HowSave)
	pageA := w.create(t, alice, app.Edit{Date: post.NoDate{}, Title: "A", Text: "x", Lang: "en", Kind: post.KindPage, Menu: "1"},
		app.HowPublish)

	v, err := w.posts.Get(t.Context(), w.sess(t, alice), old)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if v.Copy.Date != post.NewAt(time.Date(2026, 1, 2, 2, 4, 0, 0, time.UTC)) || v.Copy.Zone.String() != "Europe/Zagreb" ||
		v.Copy.Title != "Dated" || v.Copy.Version != 1 ||
		v.Copy.Blog != alice.blog.PublicID || v.Zone.Name() != "Europe/Zagreb" || v.Changed || v.Overdue {
		t.Errorf("Get = %+v, want the working copy dated in Europe/Zagreb", v)
	}
	if v, err := w.posts.Get(t.Context(), w.sess(t, alice), plain); err != nil || !v.Changed {
		t.Errorf("Get of a post with changes = %+v, %v, want it changed", v, err)
	}
	if v, err := w.posts.Get(t.Context(), w.sess(t, alice), overdue); err != nil || !v.Overdue {
		t.Errorf("Get of an overdue post = %+v, %v, want it overdue", v, err)
	}

	list, err := w.posts.ListBlog(t.Context(), w.sess(t, alice), alice.blog.PublicID, app.GroupPages{})
	if err != nil {
		t.Fatalf("ListBlog: %v", err)
	}
	ids := func(items []app.PostItem) []account.PublicID {
		var out []account.PublicID
		for _, i := range items {
			out = append(out, i.PublicID)
		}
		return out
	}
	wantIDs := func(what string, got []app.PostItem, want ...account.PublicID) {
		t.Helper()
		if g := ids(got); len(g) != len(want) || !equalIDs(g, want) {
			t.Errorf("%s = %v, want %v", what, g, want)
		}
	}
	wantIDs("the drafts", list.Drafts.Posts, draft)
	wantIDs("the scheduled", list.Scheduled.Posts, overdue, sched)
	wantIDs("the published", list.Published.Posts, plain, old)
	wantIDs("the pages", list.Pages.Posts, pageA, pageB)
	if list.Drafts.Posts[0].Title != "" || list.Published.Posts[0].Title != "Its first sentence." ||
		!list.Published.Posts[0].Changed || list.Published.Posts[1].Changed || list.Published.Posts[1].Title != "Dated" {
		t.Errorf("the titles and changes are %+v, %+v", list.Drafts.Posts, list.Published.Posts)
	}
	if !list.Scheduled.Posts[0].Overdue || list.Scheduled.Posts[1].Overdue {
		t.Errorf("the scheduled are %+v, want the first alone overdue", list.Scheduled.Posts)
	}
	if !list.Published.Posts[0].Date.Equal(at) {
		t.Errorf("a post with no date is listed at %v, want when it first went public, %v", list.Published.Posts[0].Date, at)
	}
	if n, _ := list.Pages.Posts[1].Menu.Number(); n != 2 {
		t.Errorf("the second page is at %d, want 2", n)
	}
}

// equalIDs reports whether a and b hold the same IDs in order.
func equalIDs(a, b []account.PublicID) bool {
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return len(a) == len(b)
}

// newPostJobs returns a jobs Client on s that runs rerender and index
// jobs with r, and publish jobs with the publish worker.
func newPostJobs(t testing.TB, s *store.Store, r *app.Renderer) *jobs.Client {
	t.Helper()
	rw, err := app.NewRerenderWorker(r)
	if err != nil {
		t.Fatal(err)
	}
	pw, err := app.NewPublishWorker(app.PublishDeps{
		Store: s, Renderer: r, Jobs: jobs.Running{}, Base: baseURL(t, httpsBase), Clock: time.Now,
		Log: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	iw, err := app.NewIndexWorker(r)
	if err != nil {
		t.Fatal(err)
	}
	workers := river.NewWorkers()
	if err := errors.Join(river.AddWorkerSafely(workers, rw), river.AddWorkerSafely(workers, pw),
		river.AddWorkerSafely(workers, iw)); err != nil {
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

// TestRescheduleQueuesAgain: scheduling a post again, even for the same
// time, queues another publish job, each holding the post's ID alone,
// each held until its time.
func TestRescheduleQueuesAgain(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	posts := w.newPosts(t, newPostJobs(t, w.s, w.renderer))
	alice := w.writer(t, "alice", account.RoleUser)
	e := text("soon")
	e.Date = formDate("2099-01-01T00:00")
	id, _, err := created(posts.Create(t.Context(), w.sess(t, alice), alice.blog.PublicID, newKey(t), e, app.HowPublish))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := posts.Save(t.Context(), w.sess(t, alice), id, 1, e, app.HowPublish); err != nil {
		t.Fatalf("Save: %v", err)
	}
	e.Date = formDate("2099-02-03T04:05")
	if _, err := posts.Save(t.Context(), w.sess(t, alice), id, 2, e, app.HowPublish); err != nil {
		t.Fatalf("Save: %v", err)
	}
	wantAt := []time.Time{
		time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC),
		time.Date(2099, 2, 3, 4, 5, 0, 0, time.UTC),
	}
	rows, err := w.s.DB().QueryContext(t.Context(), `SELECT state, json(args), scheduled_at FROM river_job
		WHERE kind = 'publish-post' ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	var n int
	want := `{"post":` + strconv.FormatInt(w.row(t, id).id, 10) + `}`
	for rows.Next() {
		var state, args, when string
		if err := rows.Scan(&state, &args, &when); err != nil {
			t.Fatal(errors.Join(err, rows.Close()))
		}
		if state != "scheduled" || args != want {
			t.Errorf("a publish job %s %s, want scheduled %s", state, args, want)
		}
		got, err := time.Parse("2006-01-02 15:04:05.000", when)
		if err != nil || n >= len(wantAt) || !got.Equal(wantAt[n]) {
			t.Errorf("publish job %d runs at %q (%v), want %v", n, when, err, wantAt)
		}
		n++
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		t.Fatal(err)
	}
	if n != len(wantAt) {
		t.Errorf("%d publish jobs, want %d", n, len(wantAt))
	}
}

// TestSaveDuringRoleChangeConverges: a save that drew its revision for a
// trusted writer, whose transaction commits after the writer was made a
// user, queues the job that draws the writer's posts again; once it has
// run, the revision holds the safe set's render.
func TestSaveDuringRoleChangeConverges(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newPostWorld(t)
	tess := w.writer(t, "tess", account.RoleTrusted)
	id := w.create(t, tess, text("draft"), app.HowAutosave)
	synctest.Test(t, func(t *testing.T) {
		r, _ := newRenderer(t, w.s)
		c := newPostJobs(t, w.s, r)
		posts := w.newPosts(t, c)
		app.SetBeforeWrite(posts, func() {
			if err := w.accounts.SetRole(t.Context(), app.ByOperator{}, tess.acct.Username,
				account.RoleUser); err != nil {
				t.Errorf("SetRole: %v", err)
			}
		})
		if _, err := posts.Save(t.Context(), w.sess(t, tess), id, 1, text(richBody), app.HowSave); err != nil {
			t.Fatalf("Save: %v", err)
		}
		revs := w.revisions(t, id)
		if len(revs) != 1 || revs[0].renderedRole != "trusted" {
			t.Fatalf("the revision is %+v, want the trusted render the save drew", revs)
		}
		wantRich(t, "the revision before the job", revs[0].html)
		jobs := storedJobs[app.RerenderArgs](t, w.s, "rerender")
		want := app.RerenderArgs{Scope: app.RerenderUser, ID: int64(tess.acct.ID)}
		if len(jobs) != 1 || jobs[0].args != want {
			t.Fatalf("the save queued %+v, want %s", jobs, describe(want))
		}
		runJobs(t, c, 10*time.Second)
	})
	revs := w.revisions(t, id)
	if len(revs) != 1 || revs[0].renderedRole != "user" {
		t.Fatalf("after the job the revision is %+v, want it drawn for the user", revs)
	}
	wantSafe(t, "the revision after the job", revs[0].html)
}

// TestForgedBaseIsStale: a base above the post's version is *Stale, and
// so is one the post reaches between the save's read and its write,
// which drew nothing for it; neither writes anything.
func TestForgedBaseIsStale(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, text("one"), app.HowSave)
	if st := wantStale(t, "a save on 99", w.save(t, alice, id, 99, text("forged"), app.HowSave)); st.Theirs.Version != 1 {
		t.Errorf("it shows version %d, want 1", st.Theirs.Version)
	}
	posts := w.newPosts(t, w.postJobs)
	once := false
	app.SetBeforeWrite(posts, func() {
		if once {
			return
		}
		once = true
		w.saved(t, alice, id, 1, text("two"), app.HowAutosave)
		w.saved(t, alice, id, 2, text("three"), app.HowAutosave)
	})
	res, err := posts.Save(t.Context(), w.sess(t, alice), id, 3, text("forged"), app.HowPublish)
	if err != nil {
		t.Fatalf("a save on 3, reached meanwhile: %v, want *app.Stale", err)
	}
	if st := wantStale(t, "a save on 3, reached meanwhile", res); st.Theirs.Text != "three" || st.Theirs.Version != 3 {
		t.Errorf("it shows %q at %d, want three at 3", st.Theirs.Text, st.Theirs.Version)
	}
	if r := w.row(t, id); r.body != "three" || r.state != "draft" || len(w.revisions(t, id)) != 1 {
		t.Errorf("the forged save wrote: %+v", r)
	}
}

// TestMoveRedrawsEveryRevision: once a moved post's job has run, every
// revision of it, not only the newest, links its tags under its new blog.
func TestMoveRedrawsEveryRevision(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	second := w.secondBlog(t, alice, "second", "UTC")
	id := w.create(t, alice, text("First #moving"), app.HowSave)
	w.saved(t, alice, id, 1, text("Second #moving"), app.HowPublish)
	w.saved(t, alice, id, 2, text("Third #moving"), app.HowSave)
	synctest.Test(t, func(t *testing.T) {
		r, _ := newRenderer(t, w.s)
		c := newPostJobs(t, w.s, r)
		posts := w.newPosts(t, c)
		if _, err := posts.Save(t.Context(), w.sess(t, alice), id, 3, e2(text("Third #moving"), second.PublicID),
			app.HowSave); err != nil {
			t.Fatalf("Save: %v", err)
		}
		runJobs(t, c, 10*time.Second)
	})
	revs := w.revisions(t, id)
	if len(revs) != 3 {
		t.Fatalf("%d revisions, want 3", len(revs))
	}
	for _, r := range revs {
		if !strings.Contains(r.html, `href="/second/tag/moving"`) || strings.Contains(r.html, "/alice/") {
			t.Errorf("revision %d is %q, want its tag linked under /second/", r.number, r.html)
		}
	}
}

// TestGetShowsWhatWasDrawn: the pad's view of a post says how many maths
// expressions its render could not draw, and its display title, from the
// kept render of its working copy while that is of the copy's version,
// and otherwise from its newest revision; and it draws nothing itself.
// It says whether the post's date is after now, so that publishing it
// schedules it.
func TestGetShowsWhatWasDrawn(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	get := func(id account.PublicID) app.PostView {
		t.Helper()
		v, err := w.posts.Get(t.Context(), w.sess(t, alice), id)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		return v
	}

	id := w.create(t, alice, text("Its first sentence. And more."), app.HowSave)
	pid := w.row(t, id).id
	exec(t, w.s, `UPDATE revisions SET maths_failed = 3 WHERE post_id = ?`, pid)
	if v := get(id); v.MathsFailed != 3 || v.DisplayTitle != "Its first sentence." {
		t.Errorf("with a revision alone: %d failed, titled %q; want the revision's 3 and its first sentence",
			v.MathsFailed, v.DisplayTitle)
	}
	if n := w.count(t, `SELECT count(*) FROM working_renders WHERE post_id = ?`, pid); n != 0 {
		t.Errorf("Get kept %d renders of the working copy, want it to draw none", n)
	}

	w.preview(t, alice, id)
	exec(t, w.s, `UPDATE working_renders SET maths_failed = 5, display_title = 'Kept.' WHERE post_id = ?`, pid)
	if v := get(id); v.MathsFailed != 5 || v.DisplayTitle != "Kept." {
		t.Errorf("with a kept render of version 1: %d failed, titled %q; want the kept render's", v.MathsFailed,
			v.DisplayTitle)
	}

	w.saved(t, alice, id, 1, text("Another sentence. Not drawn."), app.HowAutosave)
	if v := get(id); v.MathsFailed != 3 || v.DisplayTitle != "Its first sentence." {
		t.Errorf("with a kept render of an older version: %d failed, titled %q; want the newest revision's",
			v.MathsFailed, v.DisplayTitle)
	}

	bare := w.create(t, alice, text("Never kept."), app.HowAutosave)
	if v := get(bare); v.MathsFailed != 0 || v.DisplayTitle != "" || v.Future {
		t.Errorf("a post with nothing kept: %d failed, titled %q, future %t; want none", v.MathsFailed,
			v.DisplayTitle, v.Future)
	}

	ahead := text("x")
	ahead.Date = formDate("2099-01-01T00:00")
	if v := get(w.create(t, alice, ahead, app.HowSave)); !v.Future {
		t.Error("a post dated 2099 is not in the future")
	}
	ahead.Date = formDate("2001-01-01T00:00")
	if v := get(w.create(t, alice, ahead, app.HowSave)); v.Future {
		t.Error("a post dated 2001 is in the future")
	}
}
