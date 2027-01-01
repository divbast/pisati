// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// historyPath is the address of the history of the post id, with rest
// after it: "" for the list, "/N" for revision N's comparison and
// "/N/restore" for its restore.
func historyPath(id account.PublicID, rest string) string {
	return "/posts/" + id.String() + "/history" + rest
}

// historyStart is when the history tests' clock starts.
var historyStart = time.Date(2026, time.November, 26, 14, 5, 0, 0, time.UTC)

// save saves e on base as h for bw, failing the test unless it is saved.
func (p *pisati) save(bw blogWriter, id account.PublicID, base post.Version, e app.Edit, h app.How) {
	p.t.Helper()
	res, err := p.posts.Save(p.t.Context(), p.session(bw.cookie), id, base, e, h)
	if err != nil {
		p.t.Fatalf("Save: %v", err)
	}
	if _, ok := res.(*app.Saved); !ok {
		p.t.Fatalf("Save = %#v, want *app.Saved", res)
	}
}

// historyWorld makes uma's post titled Notes: saved "Draft one." at the
// start plus 1 minute (revision 1), published as "Public two." at plus 2
// (revision 2), and saved as "Saved three." at plus 3 (revision 3), its
// working copy at version 3.
func historyWorld(t *testing.T) (*pisati, blogWriter, account.PublicID) {
	t.Helper()
	clock := newTestClock(historyStart)
	p := newPisati(t, options{clock: clock.now})
	uma := p.writer("uma", account.RoleUser)
	clock.set(historyStart.Add(time.Minute))
	id := p.newPost(uma, app.Edit{Date: post.NoDate{}, Title: "Notes", Text: "Draft one.", Lang: "en"}, app.HowSave)
	clock.set(historyStart.Add(2 * time.Minute))
	p.save(uma, id, 1, app.Edit{Date: post.NoDate{}, Title: "Notes", Text: "Public two.", Lang: "en"}, app.HowPublish)
	clock.set(historyStart.Add(3 * time.Minute))
	p.save(uma, id, 2, app.Edit{Date: post.NoDate{}, Title: "Notes", Text: "Saved three.", Lang: "en"}, app.HowSave)
	return p, uma, id
}

// TestHistoryPage: a post's history, headed with its title, says how
// many saved versions are kept, and lists its versions newest first, each
// named by its role and when it was kept, with a link to its comparison
// with the current text. It is no cross-origin isolated page, and is
// never stored.
func TestHistoryPage(t *testing.T) {
	t.Parallel()

	l := msg.English
	p, uma, id := historyWorld(t)
	w, doc := p.page(historyPath(id, ""), http.StatusOK, uma.cookie)
	wantWriterPage(t, w, plainPage, "the history")
	if got, want := heading(t, doc), msg.HistoryTitle(l, "Notes"); got != want {
		t.Errorf("the history is headed %q, want %q", got, want)
	}
	if !strings.Contains(text(doc), msg.HistoryKept(l, 50)) {
		t.Errorf("the history does not say %q", msg.HistoryKept(l, 50))
	}
	items := all(one(t, all(doc, "ol"), "lists of versions"), "li")
	at := func(m int) string { return msg.DateTime(l, historyStart.Add(time.Duration(m)*time.Minute)) }
	want := []struct{ label, href string }{
		{msg.RevisionSaved(l, at(3)), historyPath(id, "/3")},
		{msg.RevisionPublished(l, at(2)), historyPath(id, "/2")},
		{msg.RevisionSaved(l, at(1)), historyPath(id, "/1")},
	}
	if len(items) != len(want) {
		t.Fatalf("the history lists %d versions, want %d", len(items), len(want))
	}
	for i, item := range items {
		link := one(t, all(item, "a"), "links of a version")
		href, _ := attr(link, "href")
		if got := text(item); !strings.HasPrefix(got, want[i].label) || href != want[i].href ||
			text(link) != msg.CompareLink(l) {
			t.Errorf("version %d reads %q and links to %q, want %q linking %q to %q", i, got, href, want[i].label,
				msg.CompareLink(l), want[i].href)
		}
		// Each link says which version it compares, to a screen reader
		// that lists the page's links alone.
		described, _ := attr(link, "aria-describedby")
		label := one(t, byAttr(item, "span", "id", described), "the version's label")
		if described == "" || text(label) != want[i].label {
			t.Errorf("version %d's link is described by %q, want its label", i, described)
		}
	}
	one(t, byAttr(doc, "a", "href", padPath(id)), "links back to the pad")

	// A scheduled post's scheduled version says so.
	future := app.Edit{Title: "Later", Text: "Soon.", Lang: "en", Date: formDate("2099-01-01T09:00")}
	later := p.newPost(uma, future, app.HowPublish)
	_, doc = p.page(historyPath(later, ""), http.StatusOK, uma.cookie)
	if got := text(one(t, all(doc, "li"), "versions of the scheduled post")); !strings.HasPrefix(got,
		msg.RevisionScheduled(l, at(3))) {
		t.Errorf("the scheduled version reads %q, want %q", got, msg.RevisionScheduled(l, at(3)))
	}
}

// parts returns the comparison of doc: each paragraph as its text, with
// removed text in [-…-] and added text in {+…+}, each checked to be named
// by its hidden word first.
func parts(t *testing.T, doc *html.Node) []string {
	t.Helper()
	l := msg.English
	var out []string
	box := one(t, byAttr(doc, "div", "class", "comparison"), "comparisons")
	for _, para := range all(box, "p") {
		var b strings.Builder
		for c := range para.ChildNodes() {
			switch {
			case c.Type == html.TextNode:
				b.WriteString(c.Data)
			case c.Type == html.ElementNode && (c.Data == "del" || c.Data == "ins"):
				name, mark := msg.DiffRemoved(l), "-"
				if c.Data == "ins" {
					name, mark = msg.DiffAdded(l), "+"
				}
				first := c.FirstChild
				if first == nil || first.Data != "span" || text(first) != name {
					t.Errorf("a <%s> does not start with its name %q", c.Data, name)
					continue
				}
				if class, _ := attr(first, "class"); class != "visually-hidden" {
					t.Errorf("a <%s>'s name is shown: class %q", c.Data, class)
				}
				var inner strings.Builder
				for d := first.NextSibling; d != nil; d = d.NextSibling {
					if d.Type == html.TextNode {
						inner.WriteString(d.Data)
					} else {
						inner.WriteString(text(d))
					}
				}
				b.WriteString("[" + mark + inner.String() + mark + "]")
			default:
				t.Errorf("a paragraph of the comparison holds %q", c.Data)
			}
		}
		out = append(out, b.String())
	}
	return out
}

// TestComparePage: a version's comparison, headed with when it was kept,
// marks the words removed since and the words added, each named for a
// screen reader, and offers to restore it on the post's version; a
// version whose text is the current text says so. A version the post
// does not have, and a number no version has, are the 404 page.
func TestComparePage(t *testing.T) {
	t.Parallel()

	l := msg.English
	p, uma, id := historyWorld(t)
	p.save(uma, id, 3, app.Edit{Date: post.NoDate{}, Title: "Notes", Text: "Saved three.\n\nAnd four.", Lang: "en"}, app.HowAutosave)
	w, doc := p.page(historyPath(id, "/2"), http.StatusOK, uma.cookie)
	wantWriterPage(t, w, plainPage, "the comparison")
	if got, want := heading(t, doc), msg.CompareTitle(l, msg.DateTime(l, historyStart.Add(2*time.Minute))); got != want {
		t.Errorf("the comparison is headed %q, want %q", got, want)
	}
	if got, want := parts(t, doc), []string{"[-Public two.-][+Saved three.+]", "[+And four.+]"}; !slices.Equal(got, want) {
		t.Errorf("the comparison reads %q, want %q", got, want)
	}
	if strings.Contains(text(doc), msg.NoChanges(l)) {
		t.Errorf("a comparison with changes says %q", msg.NoChanges(l))
	}
	form := one(t, byAttr(doc, "form", "action", historyPath(id, "/2/restore")), "restore forms")
	if v := formValues(t, form); v.Get("version") != "4" {
		t.Errorf("the restore form sends version %q, want 4", v.Get("version"))
	}
	button := one(t, all(form, "button"), "restore buttons")
	hint, _ := attr(button, "aria-describedby")
	if text(button) != msg.RestoreButton(l) || hint == "" ||
		text(one(t, byAttr(doc, "p", "id", hint), "the restore hint")) != msg.RestoreHint(l) {
		t.Errorf("the restore button reads %q, described by %q", text(button), hint)
	}
	one(t, byAttr(doc, "a", "href", historyPath(id, "")), "links back to the history")

	// One word changed in a paragraph is all that is marked.
	p.save(uma, id, 4, app.Edit{Date: post.NoDate{}, Title: "Notes", Text: "Public too.", Lang: "en"}, app.HowAutosave)
	_, doc = p.page(historyPath(id, "/2"), http.StatusOK, uma.cookie)
	if got, want := parts(t, doc), []string{"Public [-two.-][+too.+]"}; !slices.Equal(got, want) {
		t.Errorf("the comparison reads %q, want %q", got, want)
	}

	// The same text says there is no change.
	p.save(uma, id, 5, app.Edit{Date: post.NoDate{}, Title: "Notes", Text: "Public two.", Lang: "en"}, app.HowAutosave)
	_, doc = p.page(historyPath(id, "/2"), http.StatusOK, uma.cookie)
	if !strings.Contains(text(doc), msg.NoChanges(l)) || len(all(doc, "del"))+len(all(doc, "ins")) != 0 {
		t.Errorf("a comparison of the same text does not say %q alone", msg.NoChanges(l))
	}

	for _, rev := range []string{"4", "0", "-1", "01", "+1", "x", "99999999999999999999"} {
		w := p.do(request{method: http.MethodGet, target: historyPath(id, "/"+rev), cookies: []*http.Cookie{uma.cookie}})
		if w.Code != http.StatusNotFound {
			t.Errorf("the comparison of version %q = %d, want 404", rev, w.Code)
		}
		w = p.do(request{
			method: http.MethodPost, target: historyPath(id, "/"+rev+"/restore"), body: "version=6",
			cookies: []*http.Cookie{uma.cookie},
		})
		if w.Code != http.StatusNotFound {
			t.Errorf("the restore of version %q = %d, want 404", rev, w.Code)
		}
	}
}

// TestRestoreFromHistory: the restore form puts the version's copy in
// the working copy, one version on, and goes back to the pad, which
// holds it; the published version, the post's address and its history
// stay as they were.
func TestRestoreFromHistory(t *testing.T) {
	t.Parallel()

	p, uma, id := historyWorld(t)
	before := p.view(uma, id)
	_, doc := p.page(historyPath(id, "/1"), http.StatusOK, uma.cookie)
	form := one(t, byAttr(doc, "form", "action", historyPath(id, "/1/restore")), "restore forms")
	w := p.post(historyPath(id, "/1/restore"), formValues(t, form), uma.cookie)
	wantRedirect(t, w, padPath(id), "the restore")
	after := p.view(uma, id)
	if after.Copy.Text != "Draft one." || after.Copy.Version != 4 {
		t.Errorf("the working copy is %q at %d, want version 1's at 4", after.Copy.Text, after.Copy.Version)
	}
	if after.Copy.Slug != before.Copy.Slug || after.Post.State != before.Post.State {
		t.Errorf("the restore changed the post: %+v, before %+v", after.Post, before.Post)
	}
	if n := p.revisionCount(id); n != 3 {
		t.Errorf("the post has %d versions after the restore, want its 3", n)
	}
	_, pad := p.page(padPath(id), http.StatusOK, uma.cookie)
	if got := padOf(t, pad, postPath(id)); got.Get("text") != "Draft one." || got.Get("version") != "4" {
		t.Errorf("the pad holds %q on version %q, want version 1's text on 4", got.Get("text"), got.Get("version"))
	}
	// The published version is the one readers still see.
	_, doc = p.page(historyPath(id, "/2"), http.StatusOK, uma.cookie)
	if got := parts(t, doc); !slices.Equal(got, []string{"[-Public two.-][+Draft one.+]"}) {
		t.Errorf("the published version compares as %q", got)
	}
}

// TestRestoreStale: a restore sent from a comparison the post has moved
// on from answers with the page of two versions, 409: the text saved
// since, read only, and the version's text as the writer's, which Keep
// mine saves on the version saved since.
func TestRestoreStale(t *testing.T) {
	t.Parallel()

	l := msg.English
	p, uma, id := historyWorld(t)
	_, doc := p.page(historyPath(id, "/1"), http.StatusOK, uma.cookie)
	form := formValues(t, one(t, byAttr(doc, "form", "action", historyPath(id, "/1/restore")), "restore forms"))
	p.save(uma, id, 3, app.Edit{Date: post.NoDate{}, Title: "Elsewhere", Text: "Typed elsewhere.", Lang: "en"}, app.HowAutosave)

	w := p.post(historyPath(id, "/1/restore"), form, uma.cookie)
	if w.Code != http.StatusConflict {
		t.Fatalf("the stale restore = %d, want 409", w.Code)
	}
	wantCache(t, w, noStore, "the page of two versions")
	doc = parse(t, w)
	if h := heading(t, doc); h != msg.TwoVersionsTitle(l) {
		t.Errorf("the stale restore's page is headed %q", h)
	}
	if got := valueOf(t, doc, "theirs"); got != "Typed elsewhere." {
		t.Errorf("the other version is %q, want the text saved since", got)
	}
	if got := p.view(uma, id); got.Copy.Text != "Typed elsewhere." || got.Copy.Version != 4 {
		t.Errorf("the stale restore changed the post: %+v", got.Copy)
	}
	mine := padOf(t, doc, postPath(id))
	keep := button(t, doc, "save")
	if text(keep) != msg.KeepMineButton(l) {
		t.Errorf("the button that keeps mine reads %q", text(keep))
	}
	if mine.Get("text") != "Draft one." || mine.Get("post-title") != "Notes" || mine.Get("version") != "4" {
		t.Errorf("Keep mine sends %q titled %q on %q, want version 1's copy on 4", mine.Get("text"),
			mine.Get("post-title"), mine.Get("version"))
	}
	mine.Set("do", "save")
	wantRedirect(t, p.post(postPath(id), mine, uma.cookie), padPath(id), "Keep mine")
	if got := p.view(uma, id); got.Copy.Text != "Draft one." || got.Copy.Version != 5 {
		t.Errorf("after Keep mine the post holds %q at %d, want version 1's text at 5", got.Copy.Text,
			got.Copy.Version)
	}
}

// restoreForm is the restore form as a browser sends it, on version 1.
func restoreForm() url.Values {
	return url.Values{"version": {"1"}}
}

// TestCompareMarksTheTextsLanguage: the comparison is marked with the
// post's language and direction, as its preview is, so a Persian post's
// paragraphs start on the right and are read as Persian; a post whose
// direction is auto leaves it to the browser.
func TestCompareMarksTheTextsLanguage(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	for _, dir := range []render.Dir{render.DirRTL, render.DirAuto} {
		id := p.newPost(uma, app.Edit{Date: post.NoDate{}, Text: "سلام دنیا", Lang: "fa", Dir: dir}, app.HowSave)
		p.save(uma, id, 1, app.Edit{Date: post.NoDate{}, Text: "سلام دنیای زیبا", Lang: "fa", Dir: dir}, app.HowAutosave)
		_, doc := p.page(historyPath(id, "/1"), http.StatusOK, uma.cookie)
		box := one(t, byAttr(doc, "div", "class", "comparison"), "comparisons")
		lang, _ := attr(box, "lang")
		got, _ := attr(box, "dir")
		if lang != "fa" || got != dir.String() {
			t.Errorf("a %s Persian post's comparison is marked lang %q dir %q, want fa and %s", dir, lang, got, dir)
		}
	}
}

// TestCompareShowsMarkupAsText: HTML in a post's text is shown in the
// comparison as the text it is, never as markup.
func TestCompareShowsMarkupAsText(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	id := p.newPost(uma, edit("Use <b>bold</b> & more."), app.HowSave)
	p.save(uma, id, 1, edit("Use <b>bold</b> & less."), app.HowAutosave)
	_, doc := p.page(historyPath(id, "/1"), http.StatusOK, uma.cookie)
	box := one(t, byAttr(doc, "div", "class", "comparison"), "comparisons")
	if n := len(all(box, "b")); n != 0 {
		t.Errorf("the comparison holds %d <b> elements, want the text alone", n)
	}
	if got, want := parts(t, doc), []string{"Use <b>bold</b> & [-more.-][+less.+]"}; !slices.Equal(got, want) {
		t.Errorf("the comparison reads %q, want %q", got, want)
	}
}

// TestHistoryEmpty: a post with no versions kept, whose text was only
// ever saved as the writer typed, has a history that says there is
// nothing in it yet, and no empty list.
func TestHistoryEmpty(t *testing.T) {
	t.Parallel()

	l := msg.English
	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	id := p.newPost(uma, edit("Typed."), app.HowAutosave)
	_, doc := p.page(historyPath(id, ""), http.StatusOK, uma.cookie)
	if !strings.Contains(text(doc), msg.NothingHere(l)) || len(all(doc, "ol")) != 0 {
		t.Errorf("an empty history does not say %q alone", msg.NothingHere(l))
	}
}
