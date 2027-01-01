// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/importfile"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// newImport returns the world's import, which makes drafts through its
// posts.
func (w *postWorld) newImport(t *testing.T) *app.Import {
	t.Helper()
	i, err := app.NewImport(app.ImportDeps{Store: w.s, Posts: w.posts})
	if err != nil {
		t.Fatalf("NewImport: %v", err)
	}
	return i
}

// importFiles imports files into the blog blogID for bw under a fresh
// key, failing the test on an error.
func (w *postWorld) importFiles(t *testing.T, bw blogWriter, blogID account.PublicID, files ...app.ImportFile,
) []app.Imported {
	t.Helper()
	got, err := w.newImport(t).Files(t.Context(), w.sess(t, bw), blogID, newKey(t), files)
	if err != nil {
		t.Fatalf("Files: %v", err)
	}
	if len(got) != len(files) {
		t.Fatalf("Files gave %d results for %d files", len(got), len(files))
	}
	return got
}

// file returns the file name holding text.
func file(name, text string) app.ImportFile {
	return app.ImportFile{Name: name, Data: []byte(text)}
}

// wantMade fails the test unless im made a draft.
func wantMade(t *testing.T, im app.Imported) {
	t.Helper()
	if im.Refused != nil || im.Post == (account.PublicID{}) {
		t.Fatalf("%s: refused %v, post %s; want a draft made", im.Name, im.Refused, im.Post)
	}
}

// TestImportMakesDraftsOnly: three files, one a page and one dated in the
// future, make three drafts, and nothing is published, scheduled,
// federated or mailed: the only jobs queued are the ones that index each
// draft for the writer's own search.
func TestImportMakesDraftsOnly(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	got := w.importFiles(t, alice, alice.blog.PublicID,
		file("trip.md", "---\ntitle: My trip\ndate: 2099-01-01\n---\n\nWe went #north."),
		file("about.md", "---\nkind: page\n---\n\nAbout me."),
		file("recipe.txt", "Flour and water."),
	)
	for _, im := range got {
		wantMade(t, im)
		if r := w.row(t, im.Post); r.state != "draft" || r.scheduled.Valid || r.firstPublic.Valid {
			t.Errorf("%s is %s, scheduled %v, first public %v; want a draft never public", im.Name, r.state,
				r.scheduled, r.firstPublic)
		}
	}
	if got[1].Kind != post.KindPage || w.row(t, got[1].Post).kind != "page" {
		t.Errorf("about.md made a %s; want a page", w.row(t, got[1].Post).kind)
	}
	if w.row(t, got[0].Post).title != "My trip" {
		t.Errorf("trip.md's title is %q, want its front matter's", w.row(t, got[0].Post).title)
	}
	w.postJobs.mu.Lock()
	jobs := slices.Clone(w.postJobs.args)
	w.postJobs.mu.Unlock()
	if len(jobs) != len(got) {
		t.Errorf("%d jobs queued, want one index job a draft: %#v", len(jobs), jobs)
	}
	for _, j := range jobs {
		if _, ok := j.(app.IndexPostArgs); !ok {
			t.Errorf("a job of kind %s was queued; an import queues none but the search index's", j.Kind())
		}
	}
	for _, table := range []string{"mail_outbox", "outbox", "share_links"} {
		if n := w.count(t, `SELECT count(*) FROM `+table); n != 0 {
			t.Errorf("%s holds %d rows, want none", table, n)
		}
	}
}

// TestImportSentAgainKnowsItsFiles: under one form's key, a file sent again
// finds the draft it made, though the writer has edited it since, and one
// with another text or name makes a draft of its own.
func TestImportSentAgainKnowsItsFiles(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	i, key := w.newImport(t), newKey(t)
	send := func(f app.ImportFile) account.PublicID {
		t.Helper()
		got, err := i.Files(t.Context(), w.sess(t, alice), alice.blog.PublicID, key, []app.ImportFile{f})
		if err != nil {
			t.Fatalf("Files: %v", err)
		}
		wantMade(t, got[0])
		return got[0].Post
	}
	first := send(file("trip.md", "We went north."))
	exec(t, w.s, `UPDATE posts SET body = 'Edited.', version = version + 1 WHERE public_id = ?`, first.String())
	if again := send(file("trip.md", "We went north.")); again != first {
		t.Errorf("the same file made %s, want the first draft, %s", again, first)
	}
	other, renamed := send(file("trip.md", "We went south.")), send(file("notes.md", "We went north."))
	if other == first || renamed == first || other == renamed {
		t.Errorf("another text made %s and another name %s, want drafts apart from %s", other, renamed, first)
	}
}

// TestImportEachFileOnItsOwn: a file refused among three leaves the other
// two made; two files of one name make two drafts, the second's slug
// ending -2, while a slug the front matter names that another post has
// is refused, as the editor refuses it; a value the editor refuses
// refuses that file alone; and the
// blog reaching its page limit midway refuses the pages after it, while
// the files after those are made.
func TestImportEachFileOnItsOwn(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	blogID := w.count(t, `SELECT id FROM blogs WHERE public_id = ?`, alice.blog.PublicID.String())
	exec(t, w.s, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
		INSERT INTO posts (public_id, blog_id, kind, state, slug, menu_place, lang, dir, created_at, updated_at)
		SELECT 'page-' || i, ?, 'page', 'draft', 'page-' || i, 1, 'en', 'auto', 1, 1 FROM n`, post.MaxPages-1, blogID)

	page := "---\nkind: page\n---\n\nA page."
	got := w.importFiles(t, alice, alice.blog.PublicID,
		file("notes.md", "First."),
		file("photo.md", "\xff\xd8\xff"),
		file("notes.md", "Second."),
		file("bad.md", "---\nlang: \"en\\u0000\"\n---\n\nText."),
		file("named.md", "---\nslug: notes\n---\n\nThird."),
		file("last-page.md", page),
		file("over.md", page),
		file("after.md", "After."),
	)
	for _, n := range []int{0, 2, 5, 7} {
		wantMade(t, got[n])
	}
	if re, ok := errors.AsType[*importfile.RefusedError](got[1].Refused); !ok || re.Why != importfile.RefusedNotText {
		t.Errorf("photo.md: %v, want refused as not text", got[1].Refused)
	}
	if first, second := w.row(t, got[0].Post).slug, w.row(t, got[2].Post).slug; first != "notes" ||
		second != "notes-2" {
		t.Errorf("the two notes.md made %q and %q, want notes and notes-2", first, second)
	}
	if inv, ok := errors.AsType[*app.InvalidError](got[3].Refused); !ok || inv.Field != app.FieldLang {
		t.Errorf("bad.md: %v, want the language refused", got[3].Refused)
	}
	if inv, ok := errors.AsType[*app.InvalidError](got[4].Refused); !ok || inv.Field != app.FieldSlug ||
		inv.Reason != app.Taken {
		t.Errorf("named.md: %v, want its slug refused as taken", got[4].Refused)
	}
	if _, ok := errors.AsType[*app.ConflictError](got[6].Refused); !ok || !errors.Is(got[6].Refused, post.ErrPageLimit) {
		t.Errorf("over.md: %v, want refused at the page limit", got[6].Refused)
	}
	if n := w.count(t, `SELECT count(*) FROM posts WHERE blog_id = ?`, blogID); n != post.MaxPages-1+4 {
		t.Errorf("the blog holds %d posts, want the %d pages and the 4 made", n, post.MaxPages-1)
	}
}

// TestImportPagesTakeTheNextMenuPlaces: imported pages take the places
// after the blog's last page, in the order of the files, a post among
// them taking none; past the last place, they share it.
func TestImportPagesTakeTheNextMenuPlaces(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	blogID := w.count(t, `SELECT id FROM blogs WHERE public_id = ?`, alice.blog.PublicID.String())
	exec(t, w.s, `INSERT INTO posts (public_id, blog_id, kind, state, slug, menu_place, lang, dir, created_at, updated_at)
		VALUES ('page-1', ?, 'page', 'draft', 'one', 1, 'en', 'auto', 1, 1),
			('page-3', ?, 'page', 'draft', 'three', 3, 'en', 'auto', 1, 1)`, blogID, blogID)
	page := "---\nkind: page\n---\n\nA page."
	place := func(im app.Imported) int {
		t.Helper()
		wantMade(t, im)
		return w.count(t, `SELECT menu_place FROM posts WHERE public_id = ?`, im.Post.String())
	}
	got := w.importFiles(t, alice, alice.blog.PublicID, file("a.md", page), file("post.md", "A post."), file("b.md", page))
	if a, b := place(got[0]), place(got[2]); a != 4 || b != 5 {
		t.Errorf("the pages took places %d and %d, want 4 and 5", a, b)
	}
	exec(t, w.s, `UPDATE posts SET menu_place = ? WHERE public_id = ?`, post.MaxMenuPlace-1, got[2].Post.String())
	got = w.importFiles(t, alice, alice.blog.PublicID, file("c.md", page), file("d.md", page))
	if c, d := place(got[0]), place(got[1]); c != post.MaxMenuPlace || d != post.MaxMenuPlace {
		t.Errorf("past place %d the pages took %d and %d, want both %d", post.MaxMenuPlace-1, c, d, post.MaxMenuPlace)
	}
}

// TestImportExportRoundTrip: an account's export, its working copies sent
// to a new blog, gives drafts equal to the originals in title, slug,
// date, language, direction, font, kind and text; the export's extra
// copy of a published text is refused as such.
func TestImportExportRoundTrip(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newPostWorld(t)
	w.perAccount(t, "2")
	alice := w.writer(t, "alice", account.RoleUser)
	notes, err := w.blogs.Make(t.Context(), w.sess(t, alice), "notes")
	if err != nil {
		t.Fatalf("Make: %v", err)
	}
	dated := app.Edit{
		Title: `She said "hi": #1`, Text: "سلام #Garden\n\nwith two lines.\n", Slug: "hello-there",
		Date: formDate("2026-01-02T03:04"), Lang: "fa", Dir: render.DirRTL, Font: render.FontMono,
	}
	plain := text("No title, no date.")
	about := titled("About", "About me")
	about.Kind, about.Menu, about.Font = post.KindPage, "1", render.FontSans
	changed := titled("Out", "Out now #Go")
	changed.Date = formDate("2025-05-06T07:08")
	originals := []account.PublicID{
		w.create(t, alice, dated, app.HowSave),
		w.create(t, alice, plain, app.HowSave),
		w.create(t, alice, about, app.HowPublish),
		w.create(t, alice, changed, app.HowPublish),
	}
	edited := changed
	edited.Text = "Edited since #Moss"
	w.saved(t, alice, originals[3], 1, edited, app.HowAutosave)

	e, err := w.accounts.Export(t.Context(), w.sess(t, alice))
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	var files []app.ImportFile
	zipped := unzip(t, e)
	for _, name := range zipped.names {
		if strings.HasPrefix(name, "blogs/alice/") && strings.HasSuffix(name, ".md") {
			files = append(files, app.ImportFile{Name: name[strings.LastIndexByte(name, '/')+1:], Data: zipped.files[name]})
		}
	}
	got := w.importFiles(t, alice, notes.PublicID, files...)
	made := map[string]postRow{}
	for _, im := range got {
		if strings.HasSuffix(im.Name, ".published.md") {
			if re, ok := errors.AsType[*importfile.RefusedError](im.Refused); !ok || re.Why != importfile.RefusedExtraCopy {
				t.Errorf("%s: %v, want refused as the export's extra copy", im.Name, im.Refused)
			}
			continue
		}
		wantMade(t, im)
		r := w.row(t, im.Post)
		made[r.slug] = r
	}
	if len(made) != len(originals) {
		t.Fatalf("%d drafts made, want %d", len(made), len(originals))
	}
	for _, id := range originals {
		was := w.row(t, id)
		now, ok := made[was.slug]
		switch {
		case !ok:
			t.Errorf("no draft has the slug %q", was.slug)
		case now.title != was.title || now.date != was.date || now.lang != was.lang || now.dir != was.dir ||
			now.font != was.font || now.kind != was.kind || now.body != was.body:
			t.Errorf("the draft of %q is\n%+v\nwant as the original\n%+v", was.slug, now, was)
		case now.state != "draft":
			t.Errorf("the draft of %q is %s", was.slug, now.state)
		}
	}
}
