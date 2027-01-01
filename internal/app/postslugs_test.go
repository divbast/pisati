// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// slugRow is a slug the post_slugs table holds.
type slugRow struct {
	blog    int64
	slug    string
	current bool
}

// slugs returns the slugs of the post id, the oldest first.
func (w *postWorld) slugs(t *testing.T, id account.PublicID) []slugRow {
	t.Helper()
	rows, err := w.s.DB().QueryContext(t.Context(), `SELECT s.blog_id, s.slug, s.current FROM post_slugs AS s
		JOIN posts AS p ON p.id = s.post_id WHERE p.public_id = ? ORDER BY s.made_at, s.slug`, id.String())
	if err != nil {
		t.Fatal(err)
	}
	var out []slugRow
	for rows.Next() {
		var r slugRow
		if err := rows.Scan(&r.blog, &r.slug, &r.current); err != nil {
			t.Fatal(errors.Join(err, rows.Close()))
		}
		out = append(out, r)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		t.Fatal(err)
	}
	return out
}

// oldSlugs returns the old slugs of the post id, the oldest first.
func (w *postWorld) oldSlugs(t *testing.T, id account.PublicID) []string {
	t.Helper()
	var out []string
	for _, s := range w.slugs(t, id) {
		if !s.current {
			out = append(out, s.slug)
		}
	}
	return out
}

// tags returns the keys of the tags the post id records, in order.
func (w *postWorld) tags(t *testing.T, id account.PublicID) []string {
	t.Helper()
	rows, err := w.s.DB().QueryContext(t.Context(), `SELECT t.tag_key FROM post_tags AS t
		JOIN posts AS p ON p.id = t.post_id WHERE p.public_id = ? AND t.blog_id = p.blog_id ORDER BY t.tag_key`,
		id.String())
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			t.Fatal(errors.Join(err, rows.Close()))
		}
		out = append(out, k)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		t.Fatal(err)
	}
	return out
}

// wantPostInvalid fails the test unless err is, or joins, an
// *app.InvalidError of f with r, wrapping cause when cause is not nil.
func wantPostInvalid(t *testing.T, what string, err error, f app.Field, r app.Reason, cause error) {
	t.Helper()
	for _, inv := range invalidsOf(err) {
		if inv.Field == f && inv.Reason == r && (cause == nil || errors.Is(err, cause)) {
			return
		}
	}
	t.Errorf("%s: %v, want an *app.InvalidError of %s that %s, wrapping %v", what, err, f, r, cause)
}

// TestSlugRules: a slug comes from the title, else the text's first
// words, else the post's public ID; a clash with another post's slug,
// current or old, or a reserved route, gets -2 and on; a typed slug that
// is taken, reserved or empty is refused; a published post's rename
// keeps its old slug, a draft's does not, and 21 renames keep 20.
func TestSlugRules(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	first := w.create(t, alice, titled("Hello, World!", "x"), app.HowPublish)
	if s := w.row(t, first).slug; s != "hello-world" {
		t.Fatalf("the slug from the title is %q, want hello-world", s)
	}
	second := w.create(t, alice, titled("Hello World", "x"), app.HowSave)
	if s := w.row(t, second).slug; s != "hello-world-2" {
		t.Errorf("a clash gave %q, want hello-world-2", s)
	}
	fromText := w.create(t, alice, text("One two three four five six seven eight nine ten"), app.HowSave)
	if s := w.row(t, fromText).slug; s != "one-two-three-four-five-six-seven-eight" {
		t.Errorf("the slug from the text is %q, want its first 8 words", s)
	}
	none := w.create(t, alice, text(""), app.HowAutosave)
	if s := w.row(t, none).slug; s != none.String()[:8] {
		t.Errorf("a post with no words has the slug %q, want %q", s, none.String()[:8])
	}
	route := w.create(t, alice, titled("Tags", "x"), app.HowSave)
	if s := w.row(t, route).slug; s != "tags-2" {
		t.Errorf("a title that is a route gave %q, want tags-2", s)
	}

	// A published post's rename keeps its old slug, which no other post
	// takes.
	e := titled("Hello, World!", "x")
	e.Slug = "Greetings"
	w.saved(t, alice, first, 1, e, app.HowPublish)
	if got := w.row(t, first).slug; got != "greetings" || !slices.Equal(w.oldSlugs(t, first), []string{"hello-world"}) {
		t.Errorf("after the rename the slug is %q, old %v; want greetings, old hello-world", got, w.oldSlugs(t, first))
	}
	third := w.create(t, alice, titled("Hello World", "x"), app.HowSave)
	if s := w.row(t, third).slug; s != "hello-world-3" {
		t.Errorf("a clash with an old slug gave %q, want hello-world-3", s)
	}
	// A draft's rename keeps nothing.
	d := titled("Hello World", "x")
	d.Slug = "second"
	w.saved(t, alice, second, 1, d, app.HowSave)
	if got := w.slugs(t, second); len(got) != 1 || got[0].slug != "second" {
		t.Errorf("after a draft's rename its slugs are %+v, want second alone", got)
	}
	// A post takes back its own old slug.
	e.Slug = "hello-world"
	w.saved(t, alice, first, 2, e, app.HowPublish)
	if got := w.row(t, first).slug; got != "hello-world" || !slices.Equal(w.oldSlugs(t, first), []string{"greetings"}) {
		t.Errorf("after taking back its old slug: %q, old %v; want hello-world, old greetings", got,
			w.oldSlugs(t, first))
	}

	for _, tc := range []struct {
		slug   string
		reason app.Reason
		cause  error
	}{
		{slug: "TAGS", reason: app.NotAllowed, cause: post.ErrSlugReserved},
		{slug: "!!!", reason: app.Required, cause: post.ErrSlugEmpty},
		{slug: "second", reason: app.Taken},
		{slug: "hello-world-3", reason: app.Taken},
	} {
		e.Slug = tc.slug
		_, err := w.posts.Save(t.Context(), w.sess(t, alice), first, 3, e, app.HowSave)
		wantPostInvalid(t, "the slug "+tc.slug, err, app.FieldSlug, tc.reason, tc.cause)
		if w.row(t, first).version != 3 {
			t.Fatalf("a refused slug %s saved the post", tc.slug)
		}
	}

	// 21 renames keep 20 old slugs, the newest.
	v := post.Version(3)
	for i := range 21 {
		w.clock.set(at.Add(time.Duration(i+1) * time.Minute))
		e.Slug = "name-" + strconv.Itoa(i)
		w.saved(t, alice, first, v, e, app.HowSave)
		v++
	}
	old := w.oldSlugs(t, first)
	if len(old) != post.MaxOldSlugs || old[0] != "name-0" || old[len(old)-1] != "name-19" {
		t.Errorf("after 21 more renames the old slugs are %v, want the newest %d, name-0 to name-19", old,
			post.MaxOldSlugs)
	}
}

// TestTagsRecorded: a post never saved records no tags; a saved draft
// records its newest revision's; a published post its public revision's,
// whatever is saved after; an unpublished one its newest revision's
// again.
func TestTagsRecorded(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, text("Draft #zero"), app.HowAutosave)
	if got := w.tags(t, id); len(got) != 0 {
		t.Errorf("a post never saved records %v", got)
	}
	w.saved(t, alice, id, 1, text("About #One and #two, #ONE again"), app.HowSave)
	if got := w.tags(t, id); !slices.Equal(got, []string{"one", "two"}) {
		t.Errorf("a saved draft records %v, want one and two", got)
	}
	w.saved(t, alice, id, 2, text("Now #three"), app.HowPublish)
	w.saved(t, alice, id, 3, text("Later #four"), app.HowSave)
	if got := w.tags(t, id); !slices.Equal(got, []string{"three"}) {
		t.Errorf("a published post saved again records %v, want the public revision's, three", got)
	}
	var written string
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT t.written FROM post_tags AS t JOIN posts AS p
		ON p.id = t.post_id WHERE p.public_id = ?`, id.String()).Scan(&written); err != nil || written != "three" {
		t.Errorf("the tag is written %q (%v), want three", written, err)
	}
	w.saved(t, alice, id, 4, text("Later #four"), app.HowUnpublish)
	if got := w.tags(t, id); !slices.Equal(got, []string{"four"}) {
		t.Errorf("an unpublished post records %v, want its newest revision's, four", got)
	}
}

// secondBlog lets bw have two blogs, and makes its second, named name,
// in zone.
func (w *postWorld) secondBlog(t *testing.T, bw blogWriter, name, zone string) blog.Blog {
	t.Helper()
	w.perAccount(t, "2")
	b, err := w.blogs.Make(t.Context(), w.sess(t, bw), name)
	if err != nil {
		t.Fatalf("Make(%s): %v", name, err)
	}
	f := validForm()
	f.Zone = zone
	if err := w.blogs.SaveSettings(t.Context(), w.sess(t, bw), b.PublicID, f); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	return b
}

// TestMovePost: a post moved to its writer's other blog takes its slug
// there, -2 on a clash; a published post's slugs stay behind as old
// slugs, a draft's go; its tags move; its state and dates are kept; a
// job draws it again. A date and a move in one submit read the date in
// the blog it was in. A move to another account's blog is *NotFoundError,
// and moves nothing.
func TestMovePost(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	bob := w.writer(t, "bob", account.RoleUser)
	if err := w.blogs.SaveSettings(t.Context(), w.sess(t, alice), alice.blog.PublicID, validForm()); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	second := w.secondBlog(t, alice, "second", "Pacific/Auckland")
	there := e2(titled("Hello", "Already #here"), second.PublicID)
	if _, err := w.posts.Create(t.Context(), w.sess(t, alice), second.PublicID, newKey(t), there,
		app.HowPublish); err != nil {
		t.Fatalf("Create in the second blog: %v", err)
	}

	pub := w.create(t, alice, titled("Hello", "Moving #along"), app.HowPublish)
	before := w.row(t, pub)
	from := before.blog
	move := e2(titled("Hello", "Moving #along"), second.PublicID)
	move.Date = formDate("2027-01-10T10:00")
	w.saved(t, alice, pub, 1, move, app.HowPublish)
	after := w.row(t, pub)
	zagreb, err := time.LoadLocation("Europe/Zagreb")
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2027, 1, 10, 10, 0, 0, 0, zagreb); after.date.Int64 != ms(want) {
		t.Errorf("the date is %d, want 10:00 in Europe/Zagreb, the blog it was in, %d", after.date.Int64, ms(want))
	}
	if after.slug != "hello-2" || after.state != "published" || after.firstPublic != before.firstPublic {
		t.Errorf("moved, it is %+v, want hello-2, still published, its first public time kept", after)
	}
	got := w.slugs(t, pub)
	if len(got) != 2 || got[0].blog != from || got[0].slug != "hello" || got[0].current || got[1].blog != after.blog ||
		got[1].slug != "hello-2" || !got[1].current {
		t.Errorf("its slugs are %+v, want hello old in the blog it left and hello-2 current in the new", got)
	}
	if tags := w.tags(t, pub); !slices.Equal(tags, []string{"along"}) {
		t.Errorf("its tags in its new blog are %v, want along", tags)
	}
	want := app.RerenderArgs{Scope: app.RerenderPost, ID: after.id}
	if jobs := rerenders(w.postJobs); !slices.Contains(jobs, want) {
		t.Errorf("the moves queued %v, want %v among them", jobs, want)
	}

	// A draft's slugs go with it.
	draft := w.create(t, alice, titled("Notes", "x"), app.HowSave)
	w.saved(t, alice, draft, 1, e2(titled("Notes", "x"), second.PublicID), app.HowSave)
	if got := w.slugs(t, draft); len(got) != 1 || got[0].slug != "notes" || got[0].blog != after.blog {
		t.Errorf("a moved draft's slugs are %+v, want notes in the new blog alone", got)
	}
	if r := w.row(t, draft); r.state != "draft" {
		t.Errorf("a moved draft is %s", r.state)
	}

	// Another account's blog is missing.
	_, err = w.posts.Save(t.Context(), w.sess(t, alice), draft, 2, e2(titled("Notes", "x"), bob.blog.PublicID),
		app.HowSave)
	if _, ok := errors.AsType[*app.NotFoundError](err); !ok {
		t.Errorf("a move to bob's blog: %v, want *app.NotFoundError", err)
	}
	if r := w.row(t, draft); r.blog != after.blog || r.version != 2 {
		t.Errorf("the refused move left the draft %+v", r)
	}
}

// e2 returns e moved to the blog b.
func e2(e app.Edit, b account.PublicID) app.Edit {
	e.Blog = b
	return e
}

// TestEditRefusals: each field of a save is parsed by its rule, and
// every refusal is an *app.InvalidError of its own, joined, wrapping the
// core's reason; a refused save writes nothing.
func TestEditRefusals(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	if err := w.blogs.SaveSettings(t.Context(), w.sess(t, alice), alice.blog.PublicID, validForm()); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	id := w.create(t, alice, text("x"), app.HowSave)
	save := func(e app.Edit, h app.How) error {
		t.Helper()
		_, err := w.posts.Save(t.Context(), w.sess(t, alice), id, 1, e, h)
		return err
	}
	bad := app.Edit{
		Title: repeat("a", post.MaxTitleChars+1), Text: "x", Lang: "not a tag", Date: post.NoDate{},
		Kind: post.KindPage, Menu: "51",
	}
	err := save(bad, app.HowSave)
	wantInvalids(t, "a save of bad fields", err, map[app.Field]app.Reason{
		app.FieldPostTitle: app.TooLong, app.FieldLang: app.Malformed, app.FieldMenu: app.Malformed,
	})
	for _, tc := range []struct {
		name   string
		edit   app.Edit
		how    app.How
		field  app.Field
		reason app.Reason
		cause  error
	}{
		{
			"two lines of title",
			app.Edit{Date: post.NoDate{}, Title: "a\u2028b", Text: "x", Lang: "en"},
			app.HowAutosave,
			app.FieldPostTitle, app.Malformed, post.ErrTitleForm,
		},
		{
			"too long a text",
			app.Edit{Date: post.NoDate{}, Text: repeat("a", post.MaxTextBytes+1), Lang: "en"},
			app.HowAutosave,
			app.FieldText, app.TooLong, post.ErrTextLength,
		},
		{
			"a text that is not UTF-8",
			app.Edit{Date: post.NoDate{}, Text: "\xff", Lang: "en"},
			app.HowAutosave, app.FieldText,
			app.Malformed, post.ErrTextForm,
		},
		{
			"a text nested too deep",
			app.Edit{Date: post.NoDate{}, Text: repeat("<div>", 600), Lang: "en"},
			app.HowSave, app.FieldText,
			app.Malformed, render.ErrTooDeep,
		},
		{"a scheduled page", app.Edit{
			Text: "x", Lang: "en", Date: formDate("2099-01-01T00:00"), Kind: post.KindPage,
			Menu: "1",
		}, app.HowPublish, app.FieldDate, app.NotAllowed, post.ErrPageScheduled},
	} {
		wantPostInvalid(t, tc.name, save(tc.edit, tc.how), tc.field, tc.reason, tc.cause)
	}
	if r := w.row(t, id); r.version != 1 || r.body != "x" || r.kind != "post" {
		t.Errorf("the refused saves wrote %+v", r)
	}
	if err := save(text("x"), 0); err == nil || isAppError(err) {
		t.Errorf("a save of no How: %v, want an error, a bug", err)
	}
	if err := save(app.Edit{Text: "x", Lang: "en"}, app.HowAutosave); err == nil || isAppError(err) {
		t.Errorf("a save of no date: %v, want an error, a bug", err)
	}
	_, err = w.posts.Save(t.Context(), w.sess(t, alice), id, 1, text("y"), app.HowUnpublish)
	if _, ok := errors.AsType[*app.ConflictError](err); !ok || !errors.Is(err, post.ErrIsDraft) {
		t.Errorf("unpublishing a draft: %v, want *app.ConflictError wrapping post.ErrIsDraft", err)
	}
}

// TestFormDateRefusalIsUnchanged: a date not in a datetime-local
// field's form is refused by FormDate as a save refused it, and a time
// the blog's zone skips is refused by the save, once it reads the date in
// that zone; "" is no date.
func TestFormDateRefusalIsUnchanged(t *testing.T) {
	t.Parallel()
	d, err := app.FormDate("soon")
	wantPostInvalid(t, "FormDate(soon)", err, app.FieldDate, app.Malformed, post.ErrTimeForm)
	if len(invalidsOf(err)) != 1 || d != nil {
		t.Errorf("FormDate(soon) = %v, %v; want one refusal and no date", d, err)
	}
	if d, err := app.FormDate(""); d != (post.NoDate{}) || err != nil {
		t.Errorf("FormDate(\"\") = %v, %v; want NoDate", d, err)
	}
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	if err := w.blogs.SaveSettings(t.Context(), w.sess(t, alice), alice.blog.PublicID, validForm()); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	id := w.create(t, alice, text("x"), app.HowSave)
	skipped := text("x")
	if skipped.Date, err = app.FormDate("2026-03-29T02:30"); err != nil {
		t.Fatalf("FormDate: %v", err)
	}
	_, err = w.posts.Save(t.Context(), w.sess(t, alice), id, 1, skipped, app.HowSave)
	wantPostInvalid(t, "a time Zagreb skips", err, app.FieldDate, app.NotAllowed, post.ErrTimeSkipped)
}

// repeat returns s n times.
func repeat(s string, n int) string {
	out := make([]byte, 0, len(s)*n)
	for range n {
		out = append(out, s...)
	}
	return string(out)
}

// TestSlugStaysOncePublic: with no slug typed, a post that has been
// public keeps its address however its text changes, keeping no old slug;
// one moved gets -2 only on a clash.
func TestSlugStaysOncePublic(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, text("Alpha beta gamma."), app.HowPublish)
	if s := w.row(t, id).slug; s != "alpha-beta-gamma" {
		t.Fatalf("the slug is %q, want alpha-beta-gamma", s)
	}
	w.saved(t, alice, id, 1, text("Delta epsilon."), app.HowPublish)
	w.saved(t, alice, id, 2, text("Zeta eta theta."), app.HowSave)
	w.saved(t, alice, id, 3, text("Iota kappa."), app.HowUnpublish)
	w.saved(t, alice, id, 4, text("Lambda mu."), app.HowPublish)
	if s, old := w.row(t, id).slug, w.oldSlugs(t, id); s != "alpha-beta-gamma" || len(old) != 0 {
		t.Errorf("after four edits the slug is %q, old %v; want alpha-beta-gamma, none old", s, old)
	}
}

// TestSlugFromOneSource: with no slug typed, a post never public takes
// its slug from its title, else the first words of its drawn summary,
// whatever the save does: an autosave that makes it, a save, or an
// unpublish of a scheduled post.
func TestSlugFromOneSource(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	const md = "Some *emphasis* and [a link](https://example.org/x) here"
	auto := w.create(t, alice, text(md), app.HowAutosave)
	saved := w.create(t, alice, text(md), app.HowSave)
	if a, s := w.row(t, auto).slug, w.row(t, saved).slug; a != "some-emphasis-and-a-link-here" ||
		s != "some-emphasis-and-a-link-here-2" {
		t.Errorf("the autosaved post's slug is %q and the saved one's %q, want some-emphasis-and-a-link-here and -2",
			a, s)
	}
	e := text("x")
	e.Date = formDate("2099-01-01T00:00")
	sched := w.create(t, alice, e, app.HowPublish)
	w.saved(t, alice, sched, 1, text("Fresh *words* [now](https://example.org/y)"), app.HowUnpublish)
	if s := w.row(t, sched).slug; s != "fresh-words-now" {
		t.Errorf("an unpublished scheduled post's slug is %q, want fresh-words-now, from its summary", s)
	}
}

// TestDraftSlugFollowsTitle: with no slug typed, a draft's slug follows
// its title, keeping no old one.
func TestDraftSlugFollowsTitle(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, titled("One", "x"), app.HowSave)
	w.saved(t, alice, id, 1, titled("Two", "x"), app.HowSave)
	if s, old := w.row(t, id).slug, w.oldSlugs(t, id); s != "two" || len(old) != 0 {
		t.Errorf("the draft's slug is %q, old %v; want two, none old", s, old)
	}
}
