// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"golang.org/x/net/html"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/testtier"
	"github.com/pisati-platform/pisati/internal/web/msg"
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

// The pad's own field says which editor wrote the text. The address asks
// only which editor to show: a writer whose setting is the rich editor
// sends none, and the rich editor asked for can still have stayed on the pad.
func TestWroteReachesTheSave(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	u := p.writer("uma", account.RoleUser)
	id := p.newPost(u, edit("first"), app.HowAutosave)
	_, doc := p.page(padPath(id), http.StatusOK, u.cookie)
	form := padOf(t, doc, postPath(id))
	form.Set("text", "second")
	form.Set("editor", "")
	form.Set("wrote", "rich")
	form.Set("date", "soon")
	form.Set("do", "save")
	invalid := p.post(postPath(id), form, u.cookie)
	if invalid.Code != http.StatusOK {
		t.Fatalf("invalid date = %d, want the form again", invalid.Code)
	}
	// Correcting only a setting must still keep the earlier pad copy.
	form = padOf(t, parse(t, invalid), postPath(id))
	form.Set("date", "")
	form.Set("do", "save")
	wantRedirect(t, p.post(postPath(id), form, u.cookie), padPath(id), "rich save")
	if n := p.revisionCount(id); n != 2 {
		t.Errorf("revisions = %d, want earlier copy and save", n)
	}
	form.Set("text", "third")
	w := p.post(postPath(id), form, u.cookie)
	if w.Code != http.StatusConflict {
		t.Fatalf("stale save = %d", w.Code)
	}
	mine := padOf(t, parse(t, w), postPath(id))
	if mine.Get("editor") != "" || mine.Get("wrote") != "rich" {
		t.Errorf("missing editor fields in %v", mine)
	}
	mine.Set("do", "autosave")
	w = p.post(autosavePath(id), mine, u.cookie)
	if w.Code != http.StatusOK || p.revisionCount(id) != 2 || p.view(u, id).Copy.Text != "third" {
		t.Error("rich autosave should keep only the new working copy")
	}

	other := p.newPost(u, edit("first"), app.HowAutosave)
	_, doc = p.page(padPath(other)+"?editor=rich", http.StatusOK, u.cookie)
	form = padOf(t, doc, postPath(other))
	form.Set("text", "second")
	form.Set("do", "autosave")
	if form.Get("editor") != "rich" || form.Get("wrote") != "pad" {
		t.Fatalf("the rich page starts with editor %q and wrote %q", form.Get("editor"), form.Get("wrote"))
	}
	w = p.post(autosavePath(other), form, u.cookie)
	if w.Code != http.StatusOK || p.revisionCount(other) != 0 {
		t.Errorf("the pad's save on the rich page = %d with %d revisions, want none kept", w.Code, p.revisionCount(other))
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

func TestOpenInThePadKeepsTheEarlierText(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	u := p.writer("uma", account.RoleUser)
	id := p.newPost(u, edit("EARLIER"), app.HowAutosave)
	_, doc := p.page(padPath(id)+"?editor=rich", http.StatusOK, u.cookie)
	f := padOf(t, doc, postPath(id))
	f.Set("wrote", "rich")
	f.Set("text", "replaced by the rich editor")
	f.Set("do", "pad")
	wantRedirect(t, p.post(postPath(id), f, u.cookie), padPath(id)+"?editor=pad", "switching back")
	if got := p.view(u, id).Copy.Text; got != "replaced by the rich editor" || p.revisionCount(id) != 1 {
		t.Errorf("text %q with %d revisions, want the new text and the earlier one kept", got, p.revisionCount(id))
	}
}

func TestSwitchOfEditorRefusesUnsavedSettings(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	u := p.writer("uma", account.RoleUser)
	id := p.newPost(u, edit("first"), app.HowAutosave)
	_, doc := p.page(padPath(id), http.StatusOK, u.cookie)
	f := padOf(t, doc, postPath(id))
	saved := f.Get("slug")
	f.Set("do", "rich")
	f.Set("text", "second")
	f.Set("slug", "my-address")
	w := p.post(postPath(id), f, u.cookie)
	doc = parse(t, w)
	const problem = "Save the post first. Switching editors now would lose your changes to the address, date, kind, menu place or blog."
	if w.Code != http.StatusConflict || !strings.Contains(text(doc), problem) {
		t.Fatalf("switch with a new address = %d, want the pad with the reason", w.Code)
	}
	if kept := padOf(t, doc, postPath(id)); kept.Get("slug") != "my-address" || kept.Get("text") != "second" {
		t.Errorf("the refused form holds %q and %q, want it as sent", kept.Get("slug"), kept.Get("text"))
	}
	if got := p.view(u, id).Copy.Text; got != "first" {
		t.Errorf("the refused switch saved %q", got)
	}
	f.Set("slug", saved)
	wantRedirect(t, p.post(postPath(id), f, u.cookie), padPath(id)+"?editor=rich", "switching with the saved settings")
}

func TestKeepTheOtherOneKeepsTheEditorAskedFor(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	u := p.writer("uma", account.RoleUser)
	id := p.newPost(u, edit("first"), app.HowAutosave)
	_, doc := p.page(padPath(id), http.StatusOK, u.cookie)
	f := padOf(t, doc, postPath(id))
	f.Set("do", "save")
	f.Set("text", "second")
	p.post(postPath(id), f, u.cookie)
	f.Set("do", "rich")
	f.Set("text", "third")
	w := p.post(postPath(id), f, u.cookie)
	if got, _ := linkByText(parse(t, w), "Keep the other one"); w.Code != http.StatusConflict || got != padPath(id)+"?editor=rich" {
		t.Errorf("stale switch = %d with the way back %q, want the rich editor", w.Code, got)
	}
}

func TestRichSaveRefusedIsShown(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	u := p.writer("uma", account.RoleUser)
	id, f := deepPad(t, p, u)
	before := p.view(u, id).Copy
	const problem = `The rich editor's changes couldn't be saved, because this post's earlier text can't be kept in its history. Your text is still on this page. To save it, choose "Open in the plain editor".`
	wantJSON(t, p.post(autosavePath(id), f, u.cookie), http.StatusConflict, `{"field":"form","problem":`+jsonString(t, problem)+"}", "rich autosave")
	f.Set("do", "save")
	w := p.post(postPath(id), f, u.cookie)
	doc := parse(t, w)
	if w.Code != http.StatusConflict || !strings.Contains(text(doc), problem) || padOf(t, doc, postPath(id)).Get("text") != "my words" {
		t.Errorf("refusal = %d, want the pad with the writer's text and the reason", w.Code)
	}
	retry := padOf(t, doc, postPath(id))
	retry.Set("do", "save")
	w = p.post(postPath(id), retry, u.cookie)
	if after := p.view(u, id).Copy; after.Version != before.Version || after.Text != before.Text {
		t.Errorf("retry replaced the earlier copy at version %d with version %d", before.Version, after.Version)
	}
	if w.Code != http.StatusConflict {
		t.Fatalf("retry = %d, want another refusal", w.Code)
	}
	doc = parse(t, w)
	button(t, doc, "pad")
	switchBack := padOf(t, doc, postPath(id))
	switchBack.Set("do", "pad")
	wantRedirect(t, p.post(postPath(id), switchBack, u.cookie), padPath(id)+"?editor=pad", "choosing the pad after a refusal")
	if after := p.view(u, id).Copy; after.Text != "my words" || after.Version != before.Version+1 {
		t.Error("choosing the pad should save the submitted text")
	}
}

func TestRichPage(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	p := newPisati(t, options{})
	u := p.writer("uma", account.RoleUser)
	id := p.newPost(u, edit("words"), app.HowSave)
	plain, _ := p.page(padPath(id), http.StatusOK, u.cookie)
	wantRedirect(t, p.post("/account/editor", url.Values{"editor": {"rich"}}, u.cookie), "/account?editor-saved", "choosing rich")
	w, doc := p.page(padPath(id), http.StatusOK, u.cookie)
	policy := strings.Replace(plain.Header().Get("Content-Security-Policy"), nonceOf(t, plain), nonceOf(t, w), 1)
	policy = strings.Replace(policy, "img-src 'self';", "img-src 'self' https:;", 1)
	if got := w.Header().Get("Content-Security-Policy"); got != policy {
		t.Errorf("rich policy = %q, want %q", got, policy)
	}
	script := one(t, byAttr(doc, "script", "src", "/static/"+richScript), "rich script")
	if valueOfAttr(script, "nonce") != nonceOf(t, w) || valueOfAttr(script, "integrity") != sri(build(manifest)[richScript].Data) {
		t.Error("wrong rich script nonce or integrity")
	}
	body := w.Body.String()
	beforeRich, _, _ := strings.Cut(body, richScript)
	if !strings.Contains(beforeRich, padScript) || !strings.Contains(beforeRich, "/static/maths/") {
		t.Error("want the maths stylesheet and pad script before rich")
	}
	form := one(t, byAttr(doc, "form", "data-pad", ""), "pad form")
	for key, want := range map[string]string{
		"":                  "",
		"-endpoint":         "/blogs/{blog}/editor/",
		"-version":          "1",
		"-schemes":          render.LinkSchemes,
		"-label":            msg.TextLabel(msg.English),
		"-different":        msg.RichDifferent(msg.English),
		"-failed":           msg.RichFailed(msg.English),
		"-code-font":        msg.RichCodeFont(msg.English),
		"-files":            msg.RichFiles(msg.English),
		"-stopped":          msg.RichStopped(msg.English),
		"-code-stale":       msg.RichCodeStale(msg.English),
		"-one-line":         msg.RichOneLine(msg.English),
		"-typed":            msg.RichTyped(msg.English),
		"-read-back":        msg.RichReadBack(msg.English),
		"-tex":              msg.RichTeX(msg.English),
		"-own-line":         msg.RichOwnLine(msg.English),
		"-stale":            msg.RichStale(msg.English),
		"-plain":            msg.RichPlain(msg.English),
		"-not-one":          msg.RichNotOne(msg.English),
		"-in-table":         msg.RichInTable(msg.English),
		"-maths-selection":  msg.RichMathsSelection(msg.English),
		"-maths-off":        msg.RichMathsOff(msg.English),
		"-language":         msg.RichLanguage(msg.English),
		"-html":             msg.RichHTML(msg.English),
		"-kept":             msg.RichKept(msg.English),
		"-footnote":         msg.RichFootnoteLabel(msg.English),
		"-footnote-unused":  msg.RichFootnoteUnused(msg.English),
		"-footnote-missing": msg.RichFootnoteMissing(msg.English),
		"-marker-more":      msg.RichMarkerMore(msg.English),
		"-marker-nosig":     msg.RichNoSignature(msg.English),
		"-marker-emailsub":  msg.RichEmailSignUp(msg.English),
	} {
		if got, ok := attr(form, "data-rich"+key); !ok || got != want {
			t.Errorf("data-rich%s = %q (%t), want %q", key, got, ok, want)
		}
	}
	if _, hidden := attr(field(t, form, "text"), "hidden"); hidden || text(button(t, form, "pad")) != "Open in the plain editor" {
		t.Error("the text and the switch to the pad must be available without scripts")
	}
	checkRichToolbar(t, form)
	checkPanelFields(t, doc)
	if len(all(doc, "dialog")) != 3 || strings.Index(body, "<dialog") < strings.LastIndex(body, "</form>") {
		t.Fatal("want three dialogs after the form")
	}
	for _, key := range []string{"link", "image", "table"} {
		panel := one(t, byAttr(doc, "dialog", "data-rich-panel", key), key)
		if panel.Parent != form.Parent || valueOfAttr(panel, "aria-labelledby") != "rich-"+key+"-name" {
			t.Errorf("%s must be labelled and outside the form", key)
		}
		for node := range panel.Descendants() {
			if name, ok := attr(node, "name"); ok {
				t.Errorf("panel %s has named field %s", key, name)
			}
		}
	}
}

func checkRichToolbar(t *testing.T, form *html.Node) {
	t.Helper()
	bar := one(t, byAttr(form, "div", "data-rich-toolbar", ""), "toolbar")
	area := one(t, byAttr(form, "div", "data-rich-area", ""), "editing area")
	hint := one(t, byAttr(form, "p", "data-rich-hint", ""), "keyboard hint")
	maths := one(t, byAttr(form, "p", "data-rich-maths-hint", ""), "maths hint")
	if text(maths) != msg.RichMathsOff(msg.English) || valueOfAttr(maths, "id") == "" {
		t.Error("missing maths explanation or its ID")
	}
	for _, el := range []*html.Node{bar, area, hint, maths} {
		if _, hidden := attr(el, "hidden"); !hidden {
			t.Errorf("%v visible before mount", el.Attr)
		}
	}
	var commands []string
	for _, b := range all(bar, "button") {
		key := valueOfAttr(b, "data-rich-do")
		commands = append(commands, key)
		if label := valueOfAttr(b, "aria-label"); label == "" || valueOfAttr(b, "title") != label || valueOfAttr(b, "type") != "button" || len(all(b, "svg")) != 1 {
			t.Errorf("wrong button for %q", key)
		}
		switch key {
		case "heading", "more":
			menu := one(t, byAttr(form, "div", "data-rich-menu", key), key+" menu")
			if _, ok := attr(menu, "popover"); !ok || valueOfAttr(b, "popovertarget") != "rich-menu-"+key || valueOfAttr(menu, "id") != "rich-menu-"+key {
				t.Errorf("missing popover %q", key)
			}
		case "bold", "italic", "strike", "bullet-list", "ordered-list", "task-list", "quote", "code":
			if valueOfAttr(b, "aria-pressed") != "false" {
				t.Errorf("missing initial pressed state for %q", key)
			}
		default:
			if _, ok := attr(b, "aria-pressed"); ok {
				t.Errorf("unexpected pressed state for %q", key)
			}
		}
	}
	if strings.Join(commands, " ") != "bold italic strike heading bullet-list ordered-list task-list quote code maths link image table footnote rule more undo redo" {
		t.Errorf("toolbar commands %q", commands)
	}
}

func checkPanelFields(t *testing.T, doc *html.Node) {
	t.Helper()
	for _, tc := range []struct{ panel, fields, actions string }{
		{"link", "href:url title:text", "apply remove cancel"},
		{"image", "src:url alt:text title:text", "insert cancel"},
		{"table", "columns:number rows:number", "insert add-row add-column delete-row delete-column align-left align-center align-right align-none delete-table cancel"},
	} {
		panel := one(t, byAttr(doc, "dialog", "data-rich-panel", tc.panel), tc.panel)
		if tc.panel != "table" {
			problem := one(t, byAttr(panel, "p", "data-rich-address-problem", ""), tc.panel+" problem")
			want := msg.RichLinkProblem(msg.English)
			if tc.panel == "image" {
				want = msg.RichImageProblem(msg.English)
			}
			if _, hidden := attr(problem, "hidden"); !hidden || text(problem) != want || valueOfAttr(problem, "id") == "" {
				t.Errorf("missing hidden address problem for %s", tc.panel)
			}
		}
		var fields, actions []string
		for _, input := range all(panel, "input") {
			key := valueOfAttr(input, "data-rich-field")
			fields = append(fields, key+":"+valueOfAttr(input, "type"))
			if tc.panel == "table" {
				if _, required := attr(input, "required"); !required {
					t.Errorf("table field %s allows an empty count", key)
				}
				want := map[string]string{"columns": "3", "rows": "2"}[key]
				if valueOfAttr(input, "min") != "1" || valueOfAttr(input, "max") != "20" || valueOfAttr(input, "value") != want {
					t.Errorf("table field %s: %v", key, input.Attr)
				}
			}
		}
		for _, b := range all(panel, "button") {
			actions = append(actions, valueOfAttr(b, "data-rich-act"))
			// Only one group of the table's buttons shows at a time,
			// and a touch screen has no Escape key.
			if valueOfAttr(b, "data-rich-act") == "cancel" && b.Parent != panel {
				t.Errorf("%s: Cancel is inside a group, which can be hidden", tc.panel)
			}
		}
		if strings.Join(fields, " ") != tc.fields || strings.Join(actions, " ") != tc.actions {
			t.Errorf("%s fields %q and actions %q", tc.panel, fields, actions)
		}
	}
}

func TestConflictKeepsTheAskedEditor(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	p := newPisati(t, options{})
	u := p.writer("uma", account.RoleUser)
	id := p.newPost(u, edit("first"), app.HowAutosave)
	_, doc := p.page(padPath(id), http.StatusOK, u.cookie)
	form := padOf(t, doc, postPath(id))
	form.Set("do", "save")
	form.Set("text", "second")
	wantRedirect(t, p.post(postPath(id), form, u.cookie), padPath(id), "saving")
	form.Set("text", "third")
	for _, tc := range []struct{ asked, query string }{
		{"pad", "?editor=pad"}, {"rich", "?editor=rich"}, {"other", ""},
	} {
		form.Set("editor", tc.asked)
		w := p.post(postPath(id), form, u.cookie)
		if w.Code != http.StatusConflict {
			t.Fatalf("stale save = %d", w.Code)
		}
		got, ok := linkByText(parse(t, w), msg.KeepTheirsButton(msg.English))
		if want := padPath(id) + tc.query; !ok || got != want {
			t.Errorf("editor=%s: keep theirs returns to %q, want %q", tc.asked, got, want)
		}
	}
}
