// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/blog"
	"github.com/divbast/pisati/internal/core/render"
	"github.com/divbast/pisati/internal/testtier"
)

func TestPadIsAsBeforeForThePad(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	u := p.writer("uma", account.RoleUser)
	path := blogPath(u.blog.PublicID, "/write")
	w, doc := p.page(path, http.StatusOK, u.cookie)
	wantWriterPage(t, w, plainPage, "pad")
	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "img-src 'self';") || strings.Contains(csp, "https:") {
		t.Errorf("plain policy = %q", csp)
	}
	body := w.Body.String()
	for _, absent := range []string{"data-rich", "<dialog", richScript} {
		if strings.Contains(body, absent) {
			t.Errorf("pad contains %q", absent)
		}
	}
	f := padOf(t, doc, path)
	if f.Get("wrote") != "pad" || !f.Has("editor") || f.Get("editor") != "" {
		t.Errorf("editor fields in %v", f)
	}
	buttons := byAttr(doc, "button", "name", "do")
	if len(buttons) != 4 || buttons[0] != button(t, doc, "save") || buttons[3] != button(t, doc, "rich") || text(buttons[3]) != "Open in the rich editor" {
		t.Error("want Save first and Open in the rich editor last")
	}
}

func TestEditorInTheAddressWins(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	u := p.writer("uma", account.RoleUser)
	path := blogPath(u.blog.PublicID, "/write")
	for _, tc := range []struct{ setting, asked, field, other string }{
		{"pad", "rich", "rich", "pad"}, {"rich", "pad", "pad", "rich"}, {"rich", "x", "", "pad"},
	} {
		wantRedirect(t, p.post("/account/editor", url.Values{"editor": {tc.setting}}, u.cookie), "/account?editor-saved", "setting the editor")
		_, doc := p.page(path+"?ignore=other&editor="+tc.asked, http.StatusOK, u.cookie)
		button(t, doc, tc.other)
		if got := padOf(t, doc, path).Get("editor"); got != tc.field {
			t.Errorf("editor = %q, want %q", got, tc.field)
		}
	}
}

func TestCodeFontGetsThePad(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	u := p.writer("uma", account.RoleUser)
	e := edit("code")
	e.Font = render.FontCode
	id := p.newPost(u, e, app.HowSave)
	for _, query := range []string{"", "?editor=rich"} {
		w, doc := p.page(padPath(id)+query, http.StatusOK, u.cookie)
		wantWriterPage(t, w, plainPage, "Code font")
		button(t, doc, "rich")
		lines := byAttr(doc, "p", "data-rich-code-line", "")
		if (query == "" && len(lines) != 0) || (query != "" && text(one(t, lines, "Code font note")) != "Posts in the Code font are always written in the plain editor.") {
			t.Errorf("wrong Code font note for %q", query)
		}
	}
}

func TestSuspendedPadIsAsBefore(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	u := p.writer("uma", account.RoleUser)
	p.setStanding(u, blog.StandingSuspended, "")
	w, _ := p.page(blogPath(u.blog.PublicID, "/write")+"?editor=rich", http.StatusOK, u.cookie)
	for _, absent := range []string{"data-rich", `name="editor"`, `name="wrote"`, `name="do"`, richScript} {
		if strings.Contains(w.Body.String(), absent) {
			t.Errorf("suspended pad contains %q", absent)
		}
	}
}

func TestOpenInTheOtherEditor(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	u := p.writer("uma", account.RoleUser)
	path := blogPath(u.blog.PublicID, "/write")
	_, doc := p.page(path, http.StatusOK, u.cookie)
	form := padOf(t, doc, path)
	form.Set("do", "rich")
	form.Set("text", "first")
	w := p.post(path, form, u.cookie)
	list, err := p.posts.ListBlog(t.Context(), p.session(u.cookie), u.blog.PublicID, app.GroupPages{})
	if err != nil || len(list.Drafts.Posts) != 1 {
		t.Fatalf("switch returned %d, want one draft (%v)", w.Code, err)
	}
	id := list.Drafts.Posts[0].PublicID
	want := padPath(id) + "?editor=rich"
	wantRedirect(t, w, want, "switching on a new post")
	_, doc = p.page(padPath(id), http.StatusOK, u.cookie)
	form = padOf(t, doc, postPath(id))
	form.Set("do", "rich")
	form.Set("text", "second")
	wantRedirect(t, p.post(postPath(id), form, u.cookie), want, "switching on a post")
	if p.view(u, id).Copy.Text != "second" || p.revisionCount(id) != 0 {
		t.Error("switch should write only the working copy")
	}
	form.Set("text", "other")
	w = p.post(postPath(id), form, u.cookie)
	if w.Code != http.StatusConflict || text(button(t, parse(t, w), "rich")) != "Keep mine" {
		t.Error("missing conflict on stale switch")
	}
}

func TestSaveKeepsTheAskedEditor(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	p := newPisati(t, options{})
	u := p.writer("uma", account.RoleUser)
	id := p.newPost(u, edit("first"), app.HowAutosave)
	for _, asked := range []string{"rich", "x", ""} {
		_, doc := p.page(padPath(id), http.StatusOK, u.cookie)
		form := padOf(t, doc, postPath(id))
		form.Set("do", "save")
		form.Set("editor", asked)
		want := padPath(id)
		if asked == "rich" {
			want += "?editor=rich"
		}
		if asked == "" {
			form.Del("editor")
			form.Del("wrote")
		}
		wantRedirect(t, p.post(postPath(id), form, u.cookie), want, "save with editor="+asked)
	}
}

func TestWroteReachesTheSave(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	u := p.writer("uma", account.RoleUser)
	id := p.newPost(u, edit("first"), app.HowAutosave)
	_, doc := p.page(padPath(id), http.StatusOK, u.cookie)
	form := padOf(t, doc, postPath(id))
	form.Set("text", "second")
	form.Set("editor", "rich")
	form.Set("wrote", "rich")
	form.Set("do", "save")
	wantRedirect(t, p.post(postPath(id), form, u.cookie), padPath(id)+"?editor=rich", "rich save")
	if n := p.revisionCount(id); n != 2 {
		t.Errorf("revisions = %d, want earlier copy and save", n)
	}
	form.Set("text", "third")
	w := p.post(postPath(id), form, u.cookie)
	if w.Code != http.StatusConflict {
		t.Fatalf("stale save = %d", w.Code)
	}
	mine := padOf(t, parse(t, w), postPath(id))
	if mine.Get("editor") != "rich" || mine.Get("wrote") != "rich" {
		t.Errorf("missing editor fields in %v", mine)
	}
	mine.Set("do", "autosave")
	w = p.post(autosavePath(id), mine, u.cookie)
	if w.Code != http.StatusOK || p.revisionCount(id) != 2 || p.view(u, id).Copy.Text != "third" {
		t.Error("rich autosave should keep only the new working copy")
	}
}

func deepPad(t *testing.T, p *pisati, u blogWriter) (account.PublicID, url.Values) {
	t.Helper()
	id := p.newPost(u, edit("a"), app.HowAutosave)
	_, doc := p.page(padPath(id), http.StatusOK, u.cookie)
	f := padOf(t, doc, postPath(id))
	f.Set("text", strings.Repeat("> ", 513)+"a")
	f.Set("do", "autosave")
	if w := p.post(autosavePath(id), f, u.cookie); w.Code != http.StatusOK {
		t.Fatalf("autosave = %d", w.Code)
	}
	f.Set("text", "my words")
	f.Set("version", "2")
	f.Set("editor", "rich")
	f.Set("wrote", "rich")
	return id, f
}

func TestOpenInThePadIsNeverRefused(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	u := p.writer("uma", account.RoleUser)
	id, f := deepPad(t, p, u)
	f.Set("do", "pad")
	wantRedirect(t, p.post(postPath(id), f, u.cookie), padPath(id)+"?editor=pad", "switching back")
	if p.view(u, id).Copy.Text != "my words" || p.revisionCount(id) != 0 {
		t.Error("switch back should save the working copy alone")
	}
}

func TestRichSaveRefusedIsShown(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	u := p.writer("uma", account.RoleUser)
	id, f := deepPad(t, p, u)
	const problem = `The rich editor's changes couldn't be saved, because this post's earlier text can't be kept in its history. Your text is kept in this browser. To save it, choose "Open in the plain pad".`
	wantJSON(t, p.post(autosavePath(id), f, u.cookie), http.StatusConflict, `{"field":"form","problem":`+jsonString(t, problem)+"}", "rich autosave")
	f.Set("do", "save")
	w := p.post(postPath(id), f, u.cookie)
	doc := parse(t, w)
	if w.Code != http.StatusConflict || !strings.Contains(text(doc), problem) || padOf(t, doc, postPath(id)).Get("text") != "my words" {
		t.Errorf("refusal = %d, want the pad with the writer's text and the reason", w.Code)
	}
	button(t, doc, "pad")
}
