// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// postWorld is a blog world with the post use cases, whose jobs go to
// postJobs.
type postWorld struct {
	*blogWorld
	posts    *app.Posts
	postJobs *queuedJobs
	renderer *app.Renderer
}

func newPostWorld(t *testing.T) *postWorld {
	t.Helper()
	return newPostWorldIn(t, site.ModeMulti)
}

// newPostWorldIn returns a post world on a site in mode m.
func newPostWorldIn(t *testing.T, m site.Mode) *postWorld {
	t.Helper()
	w := &postWorld{blogWorld: newBlogWorldIn(t, m), postJobs: &queuedJobs{}}
	w.renderer = w.blogRenderer
	w.posts = w.newPosts(t, w.postJobs)
	return w
}

// newPosts returns the world's post use cases, queueing jobs through j.
func (w *postWorld) newPosts(t *testing.T, j app.Jobs) *app.Posts {
	t.Helper()
	shares, err := app.NewShares(app.SharesDeps{Store: w.s, Log: w.log, Clock: w.now, Rand: rand.Reader})
	if err != nil {
		t.Fatalf("NewShares: %v", err)
	}
	p, err := app.NewPosts(app.PostsDeps{
		Store: w.s, Renderer: w.renderer, Blogs: w.blogs, Shares: shares, Jobs: j, Clock: w.now, Rand: rand.Reader, Base: baseURL(t, httpsBase),
	})
	if err != nil {
		t.Fatalf("NewPosts: %v", err)
	}
	return p
}

// text returns an Edit of a post in English with the text s, and no
// title.
func text(s string) app.Edit {
	return app.Edit{Date: post.NoDate{}, Text: s, Lang: "en"}
}

// titled returns an Edit of a post in English titled title, with the
// text s.
func titled(title, s string) app.Edit {
	return app.Edit{Date: post.NoDate{}, Title: title, Text: s, Lang: "en"}
}

// formDate returns the date app.FormDate reads from s, and panics on one
// it refuses: a test's own date is always one it reads.
func formDate(s string) post.DateGiven {
	d, err := app.FormDate(s)
	if err != nil {
		panic(err)
	}
	return d
}

// newKey returns a fresh create key.
func newKey(t testing.TB) app.CreateKey {
	t.Helper()
	var k app.CreateKey
	if _, err := rand.Read(k[:]); err != nil {
		t.Fatal(err)
	}
	return k
}

// created returns what c holds, as Create's tests read it: the post's
// ID and its result, with err.
func created(c app.Created, err error) (account.PublicID, app.SaveResult, error) {
	return c.ID, c.Result, err
}

// create makes a post in bw's first blog from e, saved as h, and returns
// its public ID, failing the test unless it is saved at version 1.
func (w *postWorld) create(t *testing.T, bw blogWriter, e app.Edit, h app.How) account.PublicID {
	t.Helper()
	id, res, err := created(w.posts.Create(t.Context(), w.sess(t, bw), bw.blog.PublicID, newKey(t), e, h))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	wantSaved(t, "Create", res, 1)
	return id
}

// save saves e on base as h for bw, failing the test on an error.
func (w *postWorld) save(t *testing.T, bw blogWriter, id account.PublicID, base post.Version, e app.Edit,
	h app.How,
) app.SaveResult {
	t.Helper()
	res, err := w.posts.Save(t.Context(), w.sess(t, bw), id, base, e, h)
	if err != nil {
		t.Fatalf("Save(%s on %d): %v", h, base, err)
	}
	return res
}

// saved saves e on base as h for bw, failing the test unless it is
// saved at base + 1.
func (w *postWorld) saved(t *testing.T, bw blogWriter, id account.PublicID, base post.Version, e app.Edit,
	h app.How,
) *app.Saved {
	t.Helper()
	return wantSaved(t, "Save("+h.String()+")", w.save(t, bw, id, base, e, h), base+1)
}

// wantSaved fails the test unless r is *app.Saved at version v.
func wantSaved(t *testing.T, what string, r app.SaveResult, v post.Version) *app.Saved {
	t.Helper()
	s, ok := r.(*app.Saved)
	if !ok {
		t.Fatalf("%s = %#v, want *app.Saved at %d", what, r, v)
	}
	if s.Version != v {
		t.Fatalf("%s saved at version %d, want %d", what, s.Version, v)
	}
	return s
}

// wantStale fails the test unless r is *app.Stale, and returns it.
func wantStale(t *testing.T, what string, r app.SaveResult) *app.Stale {
	t.Helper()
	s, ok := r.(*app.Stale)
	if !ok {
		t.Fatalf("%s = %#v, want *app.Stale", what, r)
	}
	return s
}

// postRow is what the posts table holds of a post.
type postRow struct {
	id, blog, version              int64
	kind, state, slug, title, body string
	date, scheduled, firstPublic   sql.NullInt64
	menu                           sql.NullInt64
	font, lang, dir                string
}

// row returns what the posts table holds of the post id.
func (w *postWorld) row(t *testing.T, id account.PublicID) postRow {
	t.Helper()
	var r postRow
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT id, blog_id, version, kind, state, slug, title, body,
		writer_date, scheduled_at, first_public_at, menu_place, font, lang, dir FROM posts WHERE public_id = ?`,
		id.String()).Scan(&r.id, &r.blog, &r.version, &r.kind, &r.state, &r.slug, &r.title, &r.body, &r.date,
		&r.scheduled, &r.firstPublic, &r.menu, &r.font, &r.lang, &r.dir); err != nil {
		t.Fatalf("read the post %s: %v", id, err)
	}
	return r
}

// revisionRow is what the revisions table holds of a revision.
type revisionRow struct {
	id                      int64
	number                  int
	role, title, body, tags string
	html, renderedRole      string
}

// revisions returns the revisions of the post id, in order.
func (w *postWorld) revisions(t *testing.T, id account.PublicID) []revisionRow {
	t.Helper()
	rows, err := w.s.DB().QueryContext(t.Context(), `SELECT r.id, r.number, r.role, r.title, r.body, r.tags, r.html,
		r.rendered_role FROM revisions AS r JOIN posts AS p ON p.id = r.post_id WHERE p.public_id = ? ORDER BY r.number`,
		id.String())
	if err != nil {
		t.Fatal(err)
	}
	var out []revisionRow
	for rows.Next() {
		var r revisionRow
		if err := rows.Scan(&r.id, &r.number, &r.role, &r.title, &r.body, &r.tags, &r.html, &r.renderedRole); err != nil {
			t.Fatal(errors.Join(err, rows.Close()))
		}
		out = append(out, r)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		t.Fatal(err)
	}
	return out
}

// roles returns the role of each revision of the post id, in order.
func (w *postWorld) roles(t *testing.T, id account.PublicID) []string {
	t.Helper()
	var out []string
	for _, r := range w.revisions(t, id) {
		out = append(out, r.role)
	}
	return out
}

// count returns what the query, a count, gives with args.
func (w *postWorld) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := w.s.DB().QueryRowContext(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

// publishJobs returns the publish jobs the world's posts queued, each
// with its time.
func (w *postWorld) publishJobs() []timedJob {
	w.postJobs.mu.Lock()
	defer w.postJobs.mu.Unlock()
	var out []timedJob
	for _, j := range w.postJobs.at {
		if _, ok := j.args.(app.PublishArgs); ok {
			out = append(out, j)
		}
	}
	return out
}

// TestCreateIsIdempotent: two Creates with one key make one post, and
// both answer with its ID; the second, the same submit, changes nothing,
// and one with another text under the key is stale. Another key makes
// another post.
func TestCreateIsIdempotent(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	key := newKey(t)
	e := titled("First", "Some text")
	first, res, err := created(w.posts.Create(t.Context(), w.sess(t, alice), alice.blog.PublicID, key, e, app.HowSave))
	if err != nil {
		t.Fatalf("the first Create: %v", err)
	}
	wantSaved(t, "the first Create", res, 1)
	again, res, err := created(w.posts.Create(t.Context(), w.sess(t, alice), alice.blog.PublicID, key, e, app.HowSave))
	if err != nil {
		t.Fatalf("the second Create: %v", err)
	}
	wantSaved(t, "the second Create", res, 1)
	if again != first {
		t.Errorf("the second Create made %s, want the first post, %s", again, first)
	}
	if n := w.count(t, `SELECT count(*) FROM posts`); n != 1 {
		t.Errorf("%d posts, want 1", n)
	}
	if got := w.roles(t, first); !slices.Equal(got, []string{"saved"}) {
		t.Errorf("the revisions are %v, want one saved", got)
	}
	other, res, err := created(w.posts.Create(t.Context(), w.sess(t, alice), alice.blog.PublicID, key,
		titled("First", "Other text"), app.HowSave))
	if err != nil {
		t.Fatalf("a Create with other text under the key: %v", err)
	}
	if st := wantStale(t, "a Create with other text under the key", res); st.Theirs.Text != "Some text" ||
		st.Theirs.Version != 1 || other != first {
		t.Errorf("it is stale with %q at %d for %s, want the first's text at 1 for %s", st.Theirs.Text,
			st.Theirs.Version, other, first)
	}
	if w.row(t, first).body != "Some text" {
		t.Error("the stale Create wrote its text")
	}
	if second := w.create(t, alice, e, app.HowSave); second == first {
		t.Error("another key made no other post")
	}
}

// TestAutosaveTouchesOnlyTheWorkingCopy: an autosave of a published post
// writes its working copy, one version on, and keeps no revision; its
// slug, tags, date, kind and public revision stay as they were.
func TestAutosaveTouchesOnlyTheWorkingCopy(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, titled("Hello", "Text with #one"), app.HowPublish)
	before := w.row(t, id)
	revs := w.revisions(t, id)
	e := app.Edit{
		Title: "Changed", Text: "New text with #two", Slug: "elsewhere", Date: formDate("2020-01-02T03:04"), Lang: "fa",
		Font: render.FontMono, Dir: render.DirRTL, Kind: post.KindPage, Menu: "3",
	}
	w.saved(t, alice, id, 1, e, app.HowAutosave)
	after := w.row(t, id)
	if after.version != 2 || after.title != "Changed" || after.body != "New text with #two" || after.lang != "fa" ||
		after.font != "mono" || after.dir != "rtl" {
		t.Errorf("the working copy is %+v, want the autosave's at version 2", after)
	}
	if after.slug != before.slug || after.date != before.date || after.kind != "post" || after.menu.Valid ||
		after.state != "published" || after.firstPublic != before.firstPublic {
		t.Errorf("the post's settings changed: %+v, before %+v", after, before)
	}
	if got := w.revisions(t, id); !slices.Equal(got, revs) {
		t.Errorf("the revisions are %+v, want them as they were, %+v", got, revs)
	}
	if n := w.count(t, `SELECT count(*) FROM post_slugs WHERE post_id = ?`, after.id); n != 1 {
		t.Errorf("%d slugs, want the one", n)
	}
	if got := w.tags(t, id); !slices.Equal(got, []string{"one"}) {
		t.Errorf("the tags are %v, want the public revision's", got)
	}
}

// TestStaleSaveReturnsBothCopies: tabs A and B load version 4; A
// autosaves (5); B's save on 4 is stale, holding A's copy at 5, and
// writes nothing of B's; B saves again on 5, and it is saved at 6.
func TestStaleSaveReturnsBothCopies(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, text("one"), app.HowSave)
	w.saved(t, alice, id, 1, text("two"), app.HowAutosave)
	w.saved(t, alice, id, 2, text("three"), app.HowAutosave)
	w.saved(t, alice, id, 3, text("four"), app.HowAutosave)
	saved := w.saved(t, alice, id, 4, titled("A's", "A's text"), app.HowAutosave)
	revs := w.revisions(t, id)

	st := wantStale(t, "B's save on 4", w.save(t, alice, id, 4, titled("B's", "B's text"), app.HowSave))
	if st.Theirs.Text != "A's text" || st.Theirs.Title != "A's" || st.Theirs.Version != 5 ||
		!st.Theirs.Saved.Equal(saved.At) || st.Theirs.Lang != "en" || st.Theirs.Slug != w.row(t, id).slug {
		t.Errorf("B is shown %+v, want A's copy at 5", st.Theirs)
	}
	if r := w.row(t, id); r.body != "A's text" || r.version != 5 {
		t.Errorf("the post holds %q at %d, want A's at 5", r.body, r.version)
	}
	if got := w.revisions(t, id); !slices.Equal(got, revs) {
		t.Errorf("the stale save kept a revision: %+v", got)
	}
	w.saved(t, alice, id, 5, titled("B's", "B's text"), app.HowSave)
	if r := w.row(t, id); r.body != "B's text" {
		t.Errorf("the post holds %q, want B's", r.body)
	}
}

// TestPublishSentTwiceKeepsOneRevision: the same publish on version 7
// sent twice answers *app.Saved at 8 both times, and keeps one public
// revision and one first-public time; another text on 7 after it is
// stale.
func TestPublishSentTwiceKeepsOneRevision(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, text("draft"), app.HowAutosave)
	for v := post.Version(1); v < 7; v++ {
		w.saved(t, alice, id, v, text("draft "+strings.Repeat("x", int(v))), app.HowAutosave)
	}
	e := titled("Out", "The text")
	first := w.saved(t, alice, id, 7, e, app.HowPublish)
	public := w.row(t, id).firstPublic
	w.clock.set(at.Add(time.Minute))
	second := wantSaved(t, "the publish sent again", w.save(t, alice, id, 7, e, app.HowPublish), 8)
	if _, ok := second.State.(post.Published); !ok || !second.At.Equal(first.At) {
		t.Errorf("the second answers %+v, want the first's, %+v", second, first)
	}
	if got := w.roles(t, id); !slices.Equal(got, []string{"public"}) {
		t.Errorf("the revisions are %v, want one public", got)
	}
	if r := w.row(t, id); r.firstPublic != public || !public.Valid || r.version != 8 {
		t.Errorf("first public %v at version %d, want %v kept at 8", r.firstPublic, r.version, public)
	}
	wantStale(t, "another text on 7", w.save(t, alice, id, 7, titled("Out", "Other"), app.HowPublish))
	wantStale(t, "the same text on 7, but an unpublish", w.save(t, alice, id, 7, titled("Out", "The text"),
		app.HowUnpublish))
}

// TestSaveKeepsARevision: a save of a changed copy keeps a saved
// revision; a save of the copy the newest revision holds keeps none.
func TestSaveKeepsARevision(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, text("one"), app.HowAutosave)
	if n := len(w.revisions(t, id)); n != 0 {
		t.Fatalf("an autosaved post has %d revisions, want none", n)
	}
	w.saved(t, alice, id, 1, text("two"), app.HowSave)
	revs := w.revisions(t, id)
	if len(revs) != 1 || revs[0].role != "saved" || revs[0].body != "two" || revs[0].number != 1 ||
		!strings.Contains(revs[0].html, "two") || revs[0].renderedRole != "user" {
		t.Fatalf("the revisions are %+v, want one saved, rendered", revs)
	}
	w.saved(t, alice, id, 2, text("two"), app.HowSave)
	if n := len(w.revisions(t, id)); n != 1 {
		t.Errorf("a save of the same copy kept a revision: %d", n)
	}
	w.saved(t, alice, id, 3, app.Edit{Date: post.NoDate{}, Text: "two", Lang: "en", Font: render.FontSans}, app.HowSave)
	if got := w.revisions(t, id); len(got) != 2 || got[1].number != 2 {
		t.Errorf("a save of another font kept %+v, want a second revision", got)
	}
}

// TestPublishScheduleUpdateUnpublish walks one post through the core's
// decisions: each step's revision roles, state, first public time, share
// link and publish job.
func TestPublishScheduleUpdateUnpublish(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, text("v1"), app.HowSave)
	internal := w.row(t, id).id
	tomorrow := at.Add(24 * time.Hour).Truncate(time.Minute)
	later := tomorrow.Add(24 * time.Hour)
	share := func() {
		exec(t, w.s, `INSERT INTO share_links (post_id, token_hash, created_at, expires_at) VALUES (?, randomblob(32), 1, ?)
			ON CONFLICT (post_id) DO NOTHING`, internal, ms(at.Add(time.Hour)))
	}
	dated := func(s string, d time.Time) app.Edit {
		e := text(s)
		if !d.IsZero() {
			e.Date = formDate(d.UTC().Format("2006-01-02T15:04"))
		}
		return e
	}
	type step struct {
		name       string
		how        app.How
		edit       app.Edit
		roles      []string
		state      string
		first      bool
		shareGone  bool
		jobs       []time.Time
		scheduleAt time.Time
		date       time.Time
	}
	steps := []step{
		{
			name: "schedule", how: app.HowPublish, edit: dated("v2", tomorrow), roles: []string{"saved", "scheduled"},
			state: "scheduled", shareGone: true, jobs: []time.Time{tomorrow}, scheduleAt: tomorrow,
		},
		{
			name: "schedule again, later", how: app.HowPublish, edit: dated("v3", later),
			roles: []string{"saved", "saved", "scheduled"}, state: "scheduled", shareGone: true,
			jobs: []time.Time{tomorrow, later}, scheduleAt: later,
		},
		{
			// A Save with another future date moves when it publishes, and
			// queues the job for then; the scheduled text stays.
			name: "save while scheduled, with an earlier date", how: app.HowSave, edit: dated("v4", tomorrow),
			roles: []string{"saved", "saved", "scheduled", "saved"}, state: "scheduled",
			jobs: []time.Time{tomorrow, later, tomorrow}, scheduleAt: tomorrow, date: tomorrow,
		},
		{
			name: "publish now", how: app.HowPublish, edit: text("v5"),
			roles: []string{"saved", "saved", "saved", "saved", "public"}, state: "published", first: true,
			shareGone: true, jobs: []time.Time{tomorrow, later, tomorrow},
		},
		{
			name: "update", how: app.HowPublish, edit: text("v6"),
			roles: []string{"saved", "saved", "saved", "saved", "saved", "public"}, state: "published", first: true,
			shareGone: true, jobs: []time.Time{tomorrow, later, tomorrow},
		},
		{
			name: "unpublish", how: app.HowUnpublish, edit: text("v7"),
			roles: []string{"saved", "saved", "saved", "saved", "saved", "saved"}, state: "draft", first: true,
			jobs: []time.Time{tomorrow, later, tomorrow},
		},
		{
			name: "publish again", how: app.HowPublish, edit: text("v8"),
			roles: []string{"saved", "saved", "saved", "saved", "saved", "saved", "public"}, state: "published",
			first: true, shareGone: true, jobs: []time.Time{tomorrow, later, tomorrow},
		},
	}
	var firstPublic sql.NullInt64
	for i, s := range steps {
		share()
		w.clock.set(at.Add(time.Duration(i+1) * time.Minute))
		res := w.saved(t, alice, id, post.Version(i+1), s.edit, s.how)
		r := w.row(t, id)
		if got := w.roles(t, id); !slices.Equal(got, s.roles) {
			t.Errorf("%s: roles %v, want %v", s.name, got, s.roles)
		}
		if r.state != s.state || post.StateName(res.State) != s.state {
			t.Errorf("%s: state %s, answered %s, want %s", s.name, r.state, post.StateName(res.State), s.state)
		}
		if r.firstPublic.Valid != s.first {
			t.Errorf("%s: first public %v, want set %v", s.name, r.firstPublic, s.first)
		}
		if s.first && !firstPublic.Valid {
			firstPublic = r.firstPublic
			if firstPublic.Int64 != ms(w.now()) {
				t.Errorf("%s: first public %d, want now, %d", s.name, firstPublic.Int64, ms(w.now()))
			}
		} else if s.first && r.firstPublic != firstPublic {
			t.Errorf("%s: first public %v, want it kept, %v", s.name, r.firstPublic, firstPublic)
		}
		gone := w.count(t, `SELECT count(*) FROM share_links WHERE post_id = ?`, internal) == 0
		if gone != s.shareGone {
			t.Errorf("%s: share link gone %v, want %v", s.name, gone, s.shareGone)
		}
		jobs := w.publishJobs()
		var times []time.Time
		for _, j := range jobs {
			if j.args != (app.PublishArgs{Post: post.ID(internal)}) {
				t.Errorf("%s: a publish job of %+v, want the post's ID alone", s.name, j.args)
			}
			times = append(times, j.at)
		}
		if !slices.EqualFunc(times, s.jobs, time.Time.Equal) {
			t.Errorf("%s: publish jobs for %v, want %v", s.name, times, s.jobs)
		}
		if want := s.scheduleAt; !want.IsZero() && (!r.scheduled.Valid || r.scheduled.Int64 != ms(want)) {
			t.Errorf("%s: scheduled at %v, want %v", s.name, r.scheduled, want)
		}
		if want := s.date; !want.IsZero() && (!r.date.Valid || r.date.Int64 != ms(want)) {
			t.Errorf("%s: dated %v, want %v, as typed", s.name, r.date, want)
		}
		exec(t, w.s, `DELETE FROM share_links WHERE post_id = ?`, internal)
	}
	// A past date backdates: the post publishes at once, with that date.
	back := w.create(t, alice, dated("old news", at.Add(-48*time.Hour).Truncate(time.Minute)), app.HowPublish)
	if r := w.row(t, back); r.state != "published" || r.date.Int64 != ms(at.Add(-48*time.Hour).Truncate(time.Minute)) {
		t.Errorf("a backdated post is %s dated %v, want published with its date", r.state, r.date)
	}
}

// TestPruneKeepsTheNewestWhenTheClockStepsBack: with the history full, a
// save made after the clock stepped back is kept, though every other
// revision has a later time.
func TestPruneKeepsTheNewestWhenTheClockStepsBack(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	public := w.create(t, alice, text("first"), app.HowSave)
	var id int64
	if err := w.s.DB().QueryRowContext(t.Context(), "SELECT id FROM posts WHERE public_id = ?", public.String()).Scan(&id); err != nil {
		t.Fatal(err)
	}
	addRevisions(t, w.s, id, post.RevisionsKept, "old", 1, account.RoleUser)
	exec(t, w.s, "UPDATE revisions SET saved_at = ? WHERE post_id = ?", ms(w.now().Add(time.Hour)), id)
	w.saved(t, alice, public, 1, text("the newest words"), app.HowSave)
	revs := w.revisions(t, public)
	if got := revs[len(revs)-1].body; got != "the newest words" {
		t.Errorf("the newest revision holds %q, want the text just saved", got)
	}
}

// TestPruneKeepsPublicAndScheduled: 52 saves of a published post keep
// the 50 newest saved revisions and the public one; 52 of a scheduled
// post keep the 50 newest and the scheduled one.
func TestPruneKeepsPublicAndScheduled(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	future := text("kept")
	future.Date = formDate("2099-01-01T00:00")
	for _, tc := range []struct {
		role string
		edit app.Edit
	}{
		{role: "public", edit: text("kept")},
		{role: "scheduled", edit: future},
	} {
		id := w.create(t, alice, tc.edit, app.HowPublish)
		for v := range post.Version(52) {
			w.clock.set(at.Add(time.Duration(v+1) * time.Second))
			e := tc.edit
			e.Text = "save " + strings.Repeat("x", int(v)+1)
			w.saved(t, alice, id, v+1, e, app.HowSave)
		}
		revs := w.revisions(t, id)
		var saved int
		var other []string
		for _, r := range revs {
			if r.role == "saved" {
				saved++
			} else {
				other = append(other, r.role+" "+r.body)
			}
		}
		if saved != post.RevisionsKept || !slices.Equal(other, []string{tc.role + " kept"}) {
			t.Errorf("%s: %d saved and %q, want %d saved and the %s one", tc.role, saved, other, post.RevisionsKept,
				tc.role)
		}
		if revs[len(revs)-1].body != "save "+strings.Repeat("x", 52) || revs[1].body != "save xxx" {
			t.Errorf("%s: kept the revisions from %q to %q, want the newest 50", tc.role, revs[1].body,
				revs[len(revs)-1].body)
		}
	}
}
