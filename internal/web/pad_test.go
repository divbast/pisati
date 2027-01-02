// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/testtier"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// padPath is the address of the pad of the post id, and postPath where its
// form posts.
func padPath(id account.PublicID) string { return "/posts/" + id.String() + "/edit" }

func postPath(id account.PublicID) string { return "/posts/" + id.String() }

// formValues returns what form, a page's form, sends as it stands, as a
// browser sends it: each named input but its buttons and the radio
// buttons and boxes not checked, each text area's text, and each
// select's chosen option.
func formValues(t *testing.T, form *html.Node) url.Values {
	t.Helper()
	v := url.Values{}
	for n := range form.Descendants() {
		if n.Type != html.ElementNode {
			continue
		}
		name, named := attr(n, "name")
		if !named {
			continue
		}
		switch n.Data {
		case "input":
			kind, _ := attr(n, "type")
			_, on := attr(n, "checked")
			if kind == "submit" || ((kind == "radio" || kind == "checkbox") && !on) {
				continue
			}
			value, _ := attr(n, "value")
			v.Add(name, value)
		case "textarea":
			var b strings.Builder
			for d := range n.Descendants() {
				if d.Type == html.TextNode {
					b.WriteString(d.Data)
				}
			}
			v.Add(name, b.String())
		case "select":
			for o := range n.Descendants() {
				if _, chosen := attr(o, "selected"); o.Type == html.ElementNode && o.Data == "option" && chosen {
					value, _ := attr(o, "value")
					v.Add(name, value)
				}
			}
		}
	}
	return v
}

// padOf returns the form of the pad page doc, which posts to action, as
// a browser would send it.
func padOf(t *testing.T, doc *html.Node, action string) url.Values {
	t.Helper()
	return formValues(t, one(t, byAttr(doc, "form", "action", action), "the pad's form posting to "+action))
}

// button returns the button of doc that sends do as its action.
func button(t *testing.T, doc *html.Node, do string) *html.Node {
	t.Helper()
	return one(t, byAttr(doc, "button", "value", do), "the button that sends do="+do)
}

// postIDOf returns the post a 303 to its pad, or to its preview, names.
func postIDOf(t *testing.T, w *httptest.ResponseRecorder) account.PublicID {
	t.Helper()
	m := regexp.MustCompile(`^/posts/([^/]+)/(edit|preview)$`).FindStringSubmatch(w.Header().Get("Location"))
	if w.Code != http.StatusSeeOther || m == nil {
		t.Fatalf("answer %d to %q, want 303 to a post's pad or preview; body:\n%s", w.Code, w.Header().Get("Location"),
			w.Body.String())
	}
	id, ok := account.ParsePublicID(m[1])
	if !ok {
		t.Fatalf("the answer names the post %q, which is no public ID", m[1])
	}
	return id
}

// view returns bw's post id as the pad reads it.
func (p *pisati) view(bw blogWriter, id account.PublicID) app.PostView {
	p.t.Helper()
	v, err := p.posts.Get(p.t.Context(), p.session(bw.cookie), id)
	if err != nil {
		p.t.Fatalf("Get: %v", err)
	}
	return v
}

// revisionCount returns how many revisions the post id keeps.
func (p *pisati) revisionCount(id account.PublicID) int {
	p.t.Helper()
	var n int
	if err := p.store.DB().QueryRowContext(p.t.Context(),
		`SELECT count(*) FROM revisions AS r JOIN posts AS p ON p.id = r.post_id WHERE p.public_id = ?`,
		id.String()).Scan(&n); err != nil {
		p.t.Fatal(err)
	}
	return n
}

func TestPadNewSavesOnce(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	target := blogPath(uma.blog.PublicID, "/write")
	w, doc := p.page(target, http.StatusOK, uma.cookie)
	wantWriterPage(t, w, plainPage, "the new post's pad")
	if h := heading(t, doc); h != msg.PadNewTitle(msg.English) {
		t.Errorf("the new post's pad is headed %q", h)
	}
	sent := padOf(t, doc, target)
	key := sent.Get("draft")
	if !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(key) {
		t.Fatalf("the pad's draft key is %q, want 128 bits in hex", key)
	}
	if _, again := p.page(target, http.StatusOK, uma.cookie); padOf(t, again, target).Get("draft") == key {
		t.Error("two loads of the new post's pad hold the same draft key")
	}
	if sent.Get("blog") != uma.blog.PublicID.String() || sent.Get("lang") != "en" || sent.Get("kind") != "post" ||
		sent.Get("font") != "serif" || sent.Get("dir") != "auto" {
		t.Errorf("the new post's pad starts as %v, want the blog's language and direction, a post, in serif", sent)
	}

	sent.Set("post-title", "Hello")
	sent.Set("text", "First words.")
	sent.Set("do", "save")
	id := postIDOf(t, p.post(target, sent, uma.cookie))
	if again := postIDOf(t, p.post(target, sent, uma.cookie)); again != id {
		t.Errorf("the same form sent twice made %s and %s, want one post", id, again)
	}
	list, err := p.posts.ListBlog(t.Context(), p.session(uma.cookie), uma.blog.PublicID, app.GroupPages{})
	if err != nil || len(list.Drafts.Posts) != 1 {
		t.Fatalf("after the same form twice the blog has %d drafts (%v), want 1", len(list.Drafts.Posts), err)
	}
	if got := p.view(uma, id); got.Copy.Title != "Hello" || got.Copy.Text != "First words." || got.Copy.Version != 1 {
		t.Errorf("the new post is %+v, want the form's copy at version 1", got.Copy)
	}

	// A newer copy sent under the same key, as from the same page once its
	// first answer was lost, saves on the post the key made: the writer's
	// own first copy is no other version.
	sent.Set("text", "First words, and more.")
	if again := postIDOf(t, p.post(target, sent, uma.cookie)); again != id {
		t.Errorf("the newer copy under the same key went to %s, want %s", again, id)
	}
	if got := p.view(uma, id); got.Copy.Text != "First words, and more." || got.Copy.Version != 2 {
		t.Errorf("after the newer copy the post is %+v, want it at version 2", got.Copy)
	}

	// Once the post has moved on past what the key made, a copy under the
	// key is a version of its own, and the writer chooses.
	sent.Set("text", "From the old page.")
	w = p.post(target, sent, uma.cookie)
	if w.Code != http.StatusConflict || heading(t, parse(t, w)) != msg.TwoVersionsTitle(msg.English) {
		t.Errorf("a copy under the key of a post that moved on = %d, want 409 with both versions", w.Code)
	}
}

func TestPadSaveShowsSaved(t *testing.T) {
	t.Parallel()

	l := msg.English
	clock := newTestClock(blogsAt)
	p := newPisati(t, options{clock: clock.now})
	uma := p.writer("uma", account.RoleUser)
	id := p.newPost(uma, app.Edit{Date: post.NoDate{}, Title: "Plans", Text: "One.", Lang: "en"}, app.HowSave)

	w, doc := p.page(padPath(id), http.StatusOK, uma.cookie)
	wantWriterPage(t, w, plainPage, "the pad")
	if h := heading(t, doc); h != msg.PadEditTitle(l, "Plans") {
		t.Errorf("the pad is headed %q", h)
	}
	sent := padOf(t, doc, postPath(id))
	if sent.Get("post-title") != "Plans" || sent.Get("text") != "One." || sent.Get("version") != "1" {
		t.Errorf("the pad's form holds %v, want the working copy at version 1", sent)
	}
	for _, link := range []string{
		"/posts/" + id.String() + "/history", "/posts/" + id.String() + "/share",
		"/posts/" + id.String() + "/delete",
	} {
		one(t, byAttr(doc, "a", "href", link), "the pad's link to "+link)
	}

	saved := blogsAt.Add(5 * time.Minute)
	clock.set(saved)
	sent.Set("text", "One.\r\n\r\nTwo.")
	sent.Set("do", "save")
	w = p.post(postPath(id), sent, uma.cookie)
	wantRedirect(t, w, padPath(id), "a save")
	if got := p.view(uma, id); got.Copy.Text != "One.\n\nTwo." && got.Copy.Text != "One.\r\n\r\nTwo." {
		t.Errorf("after the save the working copy is %q", got.Copy.Text)
	}
	if n := p.revisionCount(id); n != 2 {
		t.Errorf("the save kept %d revisions in all, want 2", n)
	}
	_, doc = p.page(padPath(id), http.StatusOK, uma.cookie)
	status := one(t, byAttr(doc, "p", "role", "status"), "the pad's status")
	if got, want := text(status), msg.SavedAt(l, msg.DateTime(l, saved)); got != want {
		t.Errorf("the pad says %q, want %q", got, want)
	}
	if v := padOf(t, doc, postPath(id)).Get("version"); v != "2" {
		t.Errorf("after the save the pad's version is %q, want 2", v)
	}
}

func TestPadPublishLabels(t *testing.T) {
	t.Parallel()

	l := msg.English
	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	labels := func(id account.PublicID) (string, string) {
		t.Helper()
		_, doc := p.page(padPath(id), http.StatusOK, uma.cookie)
		unpublish := ""
		if found := byAttr(doc, "button", "value", "unpublish"); len(found) == 1 {
			unpublish = text(found[0])
		}
		return text(button(t, doc, "publish")), unpublish
	}
	send := func(id account.PublicID, do string) {
		t.Helper()
		_, doc := p.page(padPath(id), http.StatusOK, uma.cookie)
		sent := padOf(t, doc, postPath(id))
		sent.Set("do", do)
		wantRedirect(t, p.post(postPath(id), sent, uma.cookie), padPath(id), "do="+do)
	}

	draft := p.newPost(uma, edit("x"), app.HowSave)
	if pub, un := labels(draft); pub != msg.PublishButton(l) || un != "" {
		t.Errorf("a draft's buttons: %q and %q, want %q alone", pub, un, msg.PublishButton(l))
	}
	future := edit("y")
	future.Date = formDate("2099-01-01T09:00")
	ahead := p.newPost(uma, future, app.HowSave)
	if pub, _ := labels(ahead); pub != msg.ScheduleButton(l) {
		t.Errorf("a draft dated 2099 has the button %q, want %q", pub, msg.ScheduleButton(l))
	}
	send(ahead, "publish")
	if _, ok := p.view(uma, ahead).Post.State.(post.Scheduled); !ok {
		t.Errorf("Schedule left the post %T, want it scheduled", p.view(uma, ahead).Post.State)
	}
	if pub, un := labels(ahead); pub != msg.ScheduleButton(l) || un != msg.UnscheduleButton(l) {
		t.Errorf("a scheduled post's buttons: %q and %q", pub, un)
	}
	send(ahead, "unpublish")
	if _, ok := p.view(uma, ahead).Post.State.(post.Draft); !ok {
		t.Errorf("Cancel the schedule left the post %T, want a draft", p.view(uma, ahead).Post.State)
	}

	send(draft, "publish")
	if _, ok := p.view(uma, draft).Post.State.(post.Published); !ok {
		t.Fatalf("Publish left the post %T", p.view(uma, draft).Post.State)
	}
	if pub, un := labels(draft); pub != msg.UpdateButton(l) || un != msg.UnpublishButton(l) {
		t.Errorf("a published post's buttons: %q and %q, want %q and %q", pub, un, msg.UpdateButton(l),
			msg.UnpublishButton(l))
	}
	send(draft, "unpublish")
	if _, ok := p.view(uma, draft).Post.State.(post.Draft); !ok {
		t.Errorf("Unpublish left the post %T, want a draft", p.view(uma, draft).Post.State)
	}
}

func TestPadErrorsBesideFields(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()

	l := msg.English
	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	if w := p.post(blogPath(uma.blog.PublicID, "/settings"), with(settingsForm(), "zone", "Europe/Zagreb"),
		uma.cookie); w.Code != http.StatusOK {
		t.Fatalf("the blog's settings = %d", w.Code)
	}
	p.newPost(uma, app.Edit{Date: post.NoDate{}, Title: "Taken", Text: "x", Lang: "en"}, app.HowSave)
	const kept = "Kept text\nover two lines."
	for name, c := range map[string]struct {
		set     map[string]string
		field   string
		problem string
	}{
		"a long title":         {map[string]string{"post-title": strings.Repeat("t", 201)}, "post-title", msg.PostTitleTooLong(l)},
		"a title of two lines": {map[string]string{"post-title": "one\ntwo"}, "post-title", msg.PostTitleTooLong(l)},
		"a long text":          {map[string]string{"text": strings.Repeat("x", 262_145)}, "text", msg.PostTextTooLong(l)},
		"a text too deep":      {map[string]string{"text": strings.Repeat("<b>", 600)}, "text", msg.TooDeep(l)},
		"a date not a date":    {map[string]string{"date": "soon"}, "date", msg.DateMalformed(l)},
		"a time the clocks skip": {
			map[string]string{"date": "2026-03-29T02:30"}, "date", msg.TimeSkipped(l, "Europe/Zagreb"),
		},
		"a page in the future": {
			map[string]string{"kind": "page", "menu": "1", "date": "2099-01-01T00:00", "do": "publish"},
			"date",
			msg.PageScheduled(l),
		},
		"an address of no letters": {map[string]string{"slug": "--"}, "slug", msg.SlugEmpty(l)},
		"an address of the blog's": {map[string]string{"slug": "tag"}, "slug", msg.SlugReserved(l)},
		"an address taken":         {map[string]string{"slug": "taken"}, "slug", msg.SlugTaken(l)},
		"a language not a tag":     {map[string]string{"lang": "not a tag"}, "lang", msg.LanguageMalformed(l)},
		"a place off the menu":     {map[string]string{"kind": "page", "menu": "51"}, "menu", msg.MenuPlaceRange(l)},
	} {
		func() {
			id := p.newPost(uma, app.Edit{Date: post.NoDate{}, Title: "Mine", Text: "Before.", Lang: "en"}, app.HowSave)
			_, doc := p.page(padPath(id), http.StatusOK, uma.cookie)
			sent := padOf(t, doc, postPath(id))
			sent.Set("text", kept)
			sent.Set("do", "save")
			for k, v := range c.set {
				sent.Set(k, v)
			}
			w := p.post(postPath(id), sent, uma.cookie)
			if w.Code != http.StatusOK {
				t.Errorf("%s: status %d, want 200 with the pad; body:\n%s", name, w.Code, w.Body.String())
				return
			}
			wantCache(t, w, noStore, name)
			doc = parse(t, w)
			wantProblem(t, doc, c.field, c.problem)
			back := padOf(t, doc, postPath(id))
			want := kept
			if v, ok := c.set["text"]; ok {
				want = v
			}
			if back.Get("text") != want || back.Get("version") != "1" {
				t.Errorf("%s: the pad sent back holds %d bytes of text at version %q, want what was typed, at 1",
					name, len(back.Get("text")), back.Get("version"))
			}
			if got := p.view(uma, id); got.Copy.Text != "Before." || got.Copy.Version != 1 {
				t.Errorf("%s: a refused save changed the post: %+v", name, got.Copy)
			}
		}()
	}

	// A new post's refusals are said on the new post's pad, its key kept.
	target := blogPath(uma.blog.PublicID, "/write")
	_, doc := p.page(target, http.StatusOK, uma.cookie)
	sent := padOf(t, doc, target)
	sent.Set("text", kept)
	sent.Set("slug", "--")
	sent.Set("do", "publish")
	w := p.post(target, sent, uma.cookie)
	if w.Code != http.StatusOK {
		t.Fatalf("a new post refused = %d, want 200 with its pad", w.Code)
	}
	doc = parse(t, w)
	wantProblem(t, doc, "slug", msg.SlugEmpty(l))
	if back := padOf(t, doc, target); back.Get("draft") != sent.Get("draft") || back.Get("text") != kept {
		t.Errorf("the new post's pad sent back holds %v, want the key and text as sent", back)
	}

	// A blog with as many pages as it may have says so, and keeps the text.
	p.allowBlogs("2")
	full := blogWriter{acct: uma.acct, cookie: uma.cookie, blog: p.makeBlog(uma, "full")}
	for range post.MaxPages {
		p.newPost(full, app.Edit{Date: post.NoDate{}, Text: "p", Lang: "en", Kind: post.KindPage, Menu: "1"}, app.HowSave)
	}
	id := p.newPost(full, edit("Not a page yet."), app.HowSave)
	_, doc = p.page(padPath(id), http.StatusOK, uma.cookie)
	sent = padOf(t, doc, postPath(id))
	sent.Set("kind", "page")
	sent.Set("menu", "2")
	sent.Set("text", kept)
	sent.Set("do", "save")
	w = p.post(postPath(id), sent, uma.cookie)
	if w.Code != http.StatusConflict {
		t.Fatalf("a page past the limit = %d, want 409 with the pad", w.Code)
	}
	doc = parse(t, w)
	if got := alerts(doc); len(got) != 1 || got[0] != msg.PagesLimit(l, post.MaxPages) {
		t.Errorf("a page past the limit says %q, want %q", got, msg.PagesLimit(l, post.MaxPages))
	}
	if padOf(t, doc, postPath(id)).Get("text") != kept {
		t.Error("a page past the limit lost the text typed")
	}
}

func TestPadShowsMathsFailures(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	id := p.newPost(uma, edit("$x$"), app.HowSave)
	_, doc := p.page(padPath(id), http.StatusOK, uma.cookie)
	if strings.Contains(text(doc), "couldn't be drawn") {
		t.Error("a pad with no failures says some maths couldn't be drawn")
	}
	p.exec(`UPDATE revisions SET maths_failed = 3`)
	_, doc = p.page(padPath(id), http.StatusOK, uma.cookie)
	if !strings.Contains(text(doc), msg.MathsFailed(msg.English, 3)) {
		t.Errorf("the pad does not say %q", msg.MathsFailed(msg.English, 3))
	}
}

func TestConflictPageKeepsBothTexts(t *testing.T) {
	t.Parallel()

	l := msg.English
	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	id := p.newPost(uma, app.Edit{Date: post.NoDate{}, Title: "Shared", Text: "Original.", Lang: "en"}, app.HowSave)
	_, tabA := p.page(padPath(id), http.StatusOK, uma.cookie)
	_, tabB := p.page(padPath(id), http.StatusOK, uma.cookie)

	a := padOf(t, tabA, postPath(id))
	a.Set("text", "From tab A.")
	a.Set("post-title", "A's title")
	a.Set("font", "mono")
	a.Set("do", "save")
	wantRedirect(t, p.post(postPath(id), a, uma.cookie), padPath(id), "tab A's save")
	theirs := p.view(uma, id)

	b := padOf(t, tabB, postPath(id))
	b.Set("text", "From tab B.")
	b.Set("post-title", "Mine")
	b.Set("do", "save")
	w := p.post(postPath(id), b, uma.cookie)
	if w.Code != http.StatusConflict {
		t.Fatalf("tab B's save on the old version = %d, want 409", w.Code)
	}
	wantCache(t, w, noStore, "the page of two versions")
	doc := parse(t, w)
	if h := heading(t, doc); h != msg.TwoVersionsTitle(l) || !strings.Contains(text(doc), msg.TwoVersionsIntro(l)) {
		t.Errorf("the page of two versions is headed %q", h)
	}
	other := field(t, doc, "theirs")
	if _, ro := attr(other, "readonly"); !ro || valueOf(t, doc, "theirs") != "From tab A." {
		t.Errorf("the other version is %q (read only %t), want tab A's text, read only", valueOf(t, doc, "theirs"), ro)
	}
	if _, named := attr(other, "name"); named {
		t.Error("the other version's box is sent with the form")
	}
	label := one(t, byAttr(doc, "label", "for", "theirs"), "the other version's label")
	if got, want := text(label), msg.ConflictTheirs(l, msg.DateTime(l, theirs.Copy.Saved)); got != want {
		t.Errorf("the other version is labelled %q, want %q", got, want)
	}
	if got := text(one(t, byAttr(doc, "label", "for", "text"), "your version's label")); got != msg.ConflictYours(l) {
		t.Errorf("your version is labelled %q", got)
	}
	if got := p.view(uma, id); got.Copy.Text != "From tab A." || got.Copy.Version != 2 {
		t.Errorf("tab B's refused save changed the post: %+v", got.Copy)
	}
	// The other version's title and settings are shown too, read only, so
	// a change to them alone is seen before Keep mine replaces it.
	settings := text(one(t, byAttr(doc, "dl", "id", "theirs-settings"), "the other version's settings"))
	for _, want := range []string{
		msg.TitleLabel(l), "A's title", msg.FontLabel(l), msg.FontMono(l), msg.KindLabel(l), msg.KindPost(l),
		msg.BlogLabel(l), uma.blog.Settings.Title.String(), msg.LanguageLabel(l), msg.DirectionLabel(l),
	} {
		if !strings.Contains(settings, want) {
			t.Errorf("the other version's settings do not show %q: %q", want, settings)
		}
	}
	if len(byAttr(doc, "input", "value", "A's title")) != 0 {
		t.Error("the other version's title is sent with the form")
	}
	keepTheirs := one(t, byAttr(doc, "a", "href", padPath(id)), "the link that keeps the other one")
	if text(keepTheirs) != msg.KeepTheirsButton(l) {
		t.Errorf("the link back to the pad reads %q", text(keepTheirs))
	}
	// Keep the other one goes back to the pad, which shows the other text.
	_, back := p.page(padPath(id), http.StatusOK, uma.cookie)
	if got := padOf(t, back, postPath(id)); got.Get("text") != "From tab A." || got.Get("post-title") != "A's title" {
		t.Errorf("the pad Keep the other one leads to holds %q titled %q, want tab A's", got.Get("text"),
			got.Get("post-title"))
	}

	// Keep mine sends tab B's copy on the version it saw now.
	mine := padOf(t, doc, postPath(id))
	keep := button(t, doc, "save")
	if text(keep) != msg.KeepMineButton(l) {
		t.Errorf("the button that keeps mine reads %q", text(keep))
	}
	mine.Set("do", "save")
	if mine.Get("text") != "From tab B." || mine.Get("post-title") != "Mine" || mine.Get("version") != "2" ||
		mine.Get("font") != "serif" {
		t.Errorf("Keep mine sends %v, want tab B's copy on version 2", mine)
	}
	wantRedirect(t, p.post(postPath(id), mine, uma.cookie), padPath(id), "Keep mine")
	if got := p.view(uma, id); got.Copy.Text != "From tab B." || got.Copy.Title != "Mine" || got.Copy.Version != 3 {
		t.Errorf("after Keep mine the post is %+v, want tab B's copy at version 3", got.Copy)
	}

	// Keep the other one goes back to the pad, which shows what is saved.
	_, doc = p.page(padPath(id), http.StatusOK, uma.cookie)
	if got := padOf(t, doc, postPath(id)).Get("text"); got != "From tab B." {
		t.Errorf("the pad shows %q, want the text kept", got)
	}
}

func TestPreviewButtonSavesFirst(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	id := p.newPost(uma, edit("Saved."), app.HowSave)
	_, doc := p.page(padPath(id), http.StatusOK, uma.cookie)
	sent := padOf(t, doc, postPath(id))
	sent.Set("text", "Not saved yet.")
	sent.Set("do", "preview")
	wantRedirect(t, p.post(postPath(id), sent, uma.cookie), previewPath(id), "Preview")
	if got := p.view(uma, id); got.Copy.Text != "Not saved yet." || got.Copy.Version != 2 {
		t.Errorf("after Preview the working copy is %+v, want the text sent at version 2", got.Copy)
	}
	if n := p.revisionCount(id); n != 1 {
		t.Errorf("Preview kept %d revisions in all, want the first alone", n)
	}
	w, page := p.page(previewPath(id), http.StatusOK, uma.cookie)
	wantBlogPage(t, w, "the preview")
	if !strings.Contains(text(page), "Not saved yet.") {
		t.Error("the preview does not show the text sent")
	}

	// A new post's Preview makes it, and shows its preview.
	target := blogPath(uma.blog.PublicID, "/write")
	_, doc = p.page(target, http.StatusOK, uma.cookie)
	sent = padOf(t, doc, target)
	sent.Set("text", "Brand new.")
	sent.Set("do", "preview")
	w = p.post(target, sent, uma.cookie)
	made := postIDOf(t, w)
	wantRedirect(t, w, previewPath(made), "a new post's Preview")
	if n := p.revisionCount(made); n != 0 {
		t.Errorf("a new post's Preview kept %d revisions, want none", n)
	}
}

func TestPadRefusesWhatNoPageSends(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	id := p.newPost(uma, edit("Before."), app.HowSave)
	_, doc := p.page(padPath(id), http.StatusOK, uma.cookie)
	base := padOf(t, doc, postPath(id))
	base.Set("do", "save")
	newTarget := blogPath(uma.blog.PublicID, "/write")
	_, doc = p.page(newTarget, http.StatusOK, uma.cookie)
	fresh := padOf(t, doc, newTarget)
	fresh.Set("do", "save")
	for name, c := range map[string]struct {
		target string
		form   url.Values
		key    string
		value  string
	}{
		"a kind no pad offers":          {postPath(id), base, "kind", "essay"},
		"a font no pad offers":          {postPath(id), base, "font", "comic"},
		"a direction no pad offers":     {postPath(id), base, "dir", "up"},
		"an action no pad offers":       {postPath(id), base, "do", "burn"},
		"no action":                     {postPath(id), base, "do", ""},
		"a version not a number":        {postPath(id), base, "version", "two"},
		"no version":                    {postPath(id), base, "version", ""},
		"a blog not a public ID":        {postPath(id), base, "blog", "not-an-id"},
		"a draft key not a key":         {newTarget, fresh, "draft", "abc"},
		"no draft key":                  {newTarget, fresh, "draft", ""},
		"a new post unpublished":        {newTarget, fresh, "do", "unpublish"},
		"a new post's kind forged":      {newTarget, fresh, "kind", "essay"},
		"a body that is no form at all": {postPath(id), nil, "", ""},
	} {
		form := url.Values{}
		maps.Copy(form, c.form)
		body := "%zz"
		if c.form != nil {
			form.Set(c.key, c.value)
			body = form.Encode()
		}
		w := p.do(request{method: http.MethodPost, target: c.target, body: body, cookies: []*http.Cookie{uma.cookie}})
		if w.Code != http.StatusBadRequest || heading(t, parse(t, w)) != msg.InvalidTitle(msg.English) {
			t.Errorf("%s = %d, want the site's 400 page", name, w.Code)
		}
	}
	if got := p.view(uma, id); got.Copy.Text != "Before." || got.Copy.Version != 1 {
		t.Errorf("a refused form changed the post: %+v", got.Copy)
	}
	list, err := p.posts.ListBlog(t.Context(), p.session(uma.cookie), uma.blog.PublicID, app.GroupPages{})
	if err != nil || len(list.Drafts.Posts) != 1 {
		t.Errorf("after the refused forms the blog has %d drafts (%v), want 1", len(list.Drafts.Posts), err)
	}
}

func TestPadNamesBlogsOfOneTitle(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	p.allowBlogs("3")
	diary := p.makeBlog(uma, "diary")
	p.makeBlog(uma, "notes")
	if w := p.post(blogPath(diary.PublicID, "/settings"), with(settingsForm(), "title", "uma"), uma.cookie); w.Code != http.StatusOK {
		t.Fatalf("the blog's settings = %d", w.Code)
	}
	_, doc := p.page(blogPath(uma.blog.PublicID, "/write"), http.StatusOK, uma.cookie)
	var offered []string
	for o := range field(t, doc, "blog").Descendants() {
		if o.Type == html.ElementNode && o.Data == "option" {
			offered = append(offered, text(o))
		}
	}
	if want := []string{"uma (uma)", "uma (diary)", "notes"}; !slices.Equal(offered, want) {
		t.Errorf("the blog choice offers %q, want %q", offered, want)
	}
}

func TestPadFields(t *testing.T) {
	t.Parallel()

	l := msg.English
	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	p.allowBlogs("2")
	diary := p.makeBlog(uma, "diary")
	id := p.newPost(uma, app.Edit{Date: post.NoDate{}, Title: "T", Text: "x", Lang: "en", Slug: "my-words"}, app.HowSave)
	_, doc := p.page(padPath(id), http.StatusOK, uma.cookie)
	for _, f := range []string{"post-title", "text", "menu", "lang", "slug", "date"} {
		field(t, doc, f)
		one(t, byAttr(doc, "label", "for", f), "the label of "+f)
	}
	if got, set := attr(field(t, doc, "post-title"), "maxlength"); set {
		t.Errorf("the title's maxlength is %q, which a browser counts in UTF-16 units", got)
	}
	if kind, _ := attr(field(t, doc, "date"), "type"); kind != "datetime-local" {
		t.Errorf("the date field is of type %q, want datetime-local", kind)
	}
	blogs := field(t, doc, "blog")
	var offered []string
	for o := range blogs.Descendants() {
		if o.Type == html.ElementNode && o.Data == "option" {
			v, _ := attr(o, "value")
			offered = append(offered, v)
		}
	}
	if len(offered) != 2 || !strings.Contains(strings.Join(offered, " "), diary.PublicID.String()) {
		t.Errorf("the blog choice offers %q, want both of uma's blogs", offered)
	}
	page := text(doc)
	for _, want := range []string{
		msg.SlugHint(l, origin+"/uma/"), msg.DateHint(l, "UTC"), msg.TitleHint(l), msg.TextHint(l),
		msg.MenuPlaceRange(l), msg.PostSettingsHeading(l), msg.KindPost(l), msg.FontCode(l), msg.DirRTL(l),
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the pad does not say %q", want)
		}
	}
	if got := valueOf(t, doc, "slug"); got != "my-words" {
		t.Errorf("the address field holds %q, want the post's", got)
	}

	// Once public, an empty address keeps the post's, so the pad no
	// longer says one is made from the title.
	sent := padOf(t, doc, postPath(id))
	sent.Set("do", "publish")
	wantRedirect(t, p.post(postPath(id), sent, uma.cookie), padPath(id), "Publish")
	_, doc = p.page(padPath(id), http.StatusOK, uma.cookie)
	if strings.Contains(text(doc), "Leave it empty") {
		t.Error("a published post's pad says an empty address is made from the title")
	}

	// A new post's pad has no links to pages of a post not made yet.
	_, doc = p.page(blogPath(uma.blog.PublicID, "/write"), http.StatusOK, uma.cookie)
	for _, h := range hrefs(doc) {
		if strings.HasPrefix(h, "/posts/") {
			t.Errorf("the new post's pad links to %s", h)
		}
	}
}

// TestUnpublishOfADraftKeepsTheText: Keep mine of an Unpublish whose post
// another tab unpublished already answers with the pad, the text kept,
// and never with a page that loses it.
func TestUnpublishOfADraftKeepsTheText(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	id := p.newPost(uma, edit("Out."), app.HowPublish)
	_, tabA := p.page(padPath(id), http.StatusOK, uma.cookie)
	_, tabB := p.page(padPath(id), http.StatusOK, uma.cookie)
	a := padOf(t, tabA, postPath(id))
	a.Set("do", "unpublish")
	wantRedirect(t, p.post(postPath(id), a, uma.cookie), padPath(id), "tab A's Unpublish")

	b := padOf(t, tabB, postPath(id))
	b.Set("text", "Edited in tab B.")
	b.Set("do", "unpublish")
	w := p.post(postPath(id), b, uma.cookie)
	if w.Code != http.StatusConflict {
		t.Fatalf("tab B's Unpublish on the old version = %d, want 409 with both versions", w.Code)
	}
	mine := padOf(t, parse(t, w), postPath(id))
	mine.Set("do", "unpublish")
	w = p.post(postPath(id), mine, uma.cookie)
	if w.Code != http.StatusConflict {
		t.Fatalf("Keep mine of an Unpublish of a draft = %d, want 409 with the pad", w.Code)
	}
	doc := parse(t, w)
	if h := heading(t, doc); h == msg.ConflictTitle(msg.English) {
		t.Fatalf("Keep mine of an Unpublish of a draft is the generic 409 page")
	}
	back := padOf(t, doc, postPath(id))
	if back.Get("text") != "Edited in tab B." {
		t.Errorf("the pad sent back holds %q, want the text tab B typed", back.Get("text"))
	}
	if len(byAttr(doc, "button", "value", "unpublish")) != 0 {
		t.Error("the pad of a draft still offers to unpublish it")
	}
	if got := p.view(uma, id); got.Copy.Text != "Out." {
		t.Errorf("the refused Unpublish changed the post: %+v", got.Copy)
	}
}

// TestConflictWhenBlogsCannotBeRead: when the writer's blogs cannot be
// read, the page of two versions, and the pad's stale answer, still come,
// keeping the writer's text, and name the post's blog by its public ID.
func TestConflictWhenBlogsCannotBeRead(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	p.exec(`UPDATE site_settings SET blogs_per_account = 2`)
	if _, err := p.blogs.Make(t.Context(), p.session(uma.cookie), "umas"); err != nil {
		t.Fatalf("Make: %v", err)
	}
	id := p.newPost(uma, app.Edit{Date: post.NoDate{}, Title: "Plans", Text: "One.", Lang: "en"}, app.HowSave)
	_, doc := p.page(padPath(id), http.StatusOK, uma.cookie)
	sent := padOf(t, doc, postPath(id))
	if _, err := p.posts.Save(t.Context(), p.session(uma.cookie), id, 1, app.Edit{
		Date:  post.NoDate{},
		Title: "Plans", Text: "Two.",
		Lang: "en",
	}, app.HowSave); err != nil {
		t.Fatal(err)
	}
	// A title no blog may have makes the writer's blogs unreadable.
	p.exec(`UPDATE blogs SET title = '' WHERE name = 'umas'`)

	sent.Set("text", "Typed on the old page.")
	sent.Set("do", "save")
	w := p.post(postPath(id), sent, uma.cookie)
	if w.Code != http.StatusConflict {
		t.Fatalf("a stale save: %d, want 409; body:\n%s", w.Code, w.Body)
	}
	page := parse(t, w)
	if got := one(t, byAttr(page, "textarea", "name", "text"), "the writer's text box"); !strings.Contains(text(got),
		"Typed on the old page.") {
		t.Errorf("the page of two versions holds %q, want the writer's text", text(got))
	}
	if !strings.Contains(text(one(t, byAttr(page, "dl", "id", "theirs-settings"), "their settings")),
		uma.blog.PublicID.String()) {
		t.Error("the page of two versions does not name the blog by its public ID")
	}

	sent.Set("do", "autosave")
	w = p.post(autosavePath(id), sent, uma.cookie)
	if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), uma.blog.PublicID.String()) {
		t.Errorf("a stale autosave: %d, %s; want 409 naming the blog by its public ID", w.Code, w.Body)
	}
}
