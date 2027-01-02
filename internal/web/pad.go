// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/a-h/templ"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/core/richdoc"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// The pad: a new post's, in a blog, whose form makes the post, and a
// post's, whose form posts to the post itself.
const (
	newPadPattern  = "/blogs/{blog}/write"
	editPadPattern = "/posts/{post}/edit"
	postPattern    = "/posts/{post}"
)

// The pad's fields beside those app names: the post's kind and font, the
// version of the working copy the form was based on, a new post's draft
// key, and the action the button pressed asks for.
const (
	kindField    app.Field = "kind"
	fontField    app.Field = "font"
	versionField app.Field = "version"
	draftField   app.Field = "draft"
	doField      app.Field = "do"
	wroteField   app.Field = "wrote"
)

// padFields returns the pad's fields, which readForm may name as
// malformed.
func padFields() []app.Field {
	return []app.Field{
		app.FieldPostTitle, app.FieldText, app.FieldBlog, kindField, app.FieldMenu, fontField, app.FieldLang,
		app.FieldDir, app.FieldSlug, app.FieldDate, versionField, draftField, doField, editorField, wroteField,
	}
}

// padAction is what the pad's button pressed asks for. The zero
// padAction is none, which no button sends.
type padAction uint8

// The pad's actions.
const (
	// actSave saves.
	actSave padAction = iota + 1
	// actPreview writes the working copy as an autosave does, then shows
	// its preview.
	actPreview
	// actPublish publishes, schedules or updates.
	actPublish
	// actUnpublish makes a published or scheduled post a draft.
	actUnpublish
	// Switching editors writes the working copy before leaving the page.
	actRich
	actPad
)

// String returns a as its button sends it; "" for none.
func (a padAction) String() string {
	switch a {
	case actSave:
		return "save"
	case actPreview:
		return "preview"
	case actPublish:
		return "publish"
	case actUnpublish:
		return "unpublish"
	case actRich:
		return account.EditorRich.String()
	case actPad:
		return account.EditorPad.String()
	}
	return ""
}

// how returns the way app saves for a. Previewing or switching editors
// saves the working copy as an autosave does.
func (a padAction) how() app.How {
	switch a {
	case actSave:
		return app.HowSave
	case actPreview, actRich, actPad:
		return app.HowAutosave
	case actPublish:
		return app.HowPublish
	case actUnpublish:
		return app.HowUnpublish
	}
	return 0
}

// parseAction returns the action s names, and false for any other.
func parseAction(s string) (padAction, bool) {
	for _, a := range []padAction{actSave, actPreview, actPublish, actUnpublish, actRich, actPad} {
		if a.String() == s {
			return a, true
		}
	}
	return 0, false
}

// padValues are the pad's fields as it shows them: the working copy's,
// or what a refused form sent.
type padValues struct {
	title, text, blog, kind, menu, font, lang, dir, slug, date string
	asked                                                      string
	wrote                                                      account.Editor
}

// padValuesOf returns the working copy c as the pad shows it.
func padValuesOf(c app.WorkingCopy) padValues {
	return padValues{
		title: c.Title, text: c.Text, blog: c.Blog.String(), kind: c.Kind.String(), menu: c.Menu,
		font: c.Font.String(), lang: c.Lang, dir: c.Dir.String(), slug: c.Slug, date: dateText(c.Date, c.Zone),
	}
}

// dateText returns d as the pad's date field shows it: a post.WallTime
// as it was typed, and a post.At as the wall clock shows it in loc, a nil
// loc being UTC, with seconds only when it has any; "" for none.
func dateText(d post.DateGiven, loc *time.Location) string {
	switch d := d.(type) {
	case post.WallTime:
		return d.String()
	case post.At:
		if loc == nil {
			loc = time.UTC
		}
		at := d.Time().In(loc)
		if at.Second() != 0 {
			return at.Format("2006-01-02T15:04:05")
		}
		return at.Format("2006-01-02T15:04")
	case post.NoDate, nil:
	}
	return ""
}

// padValuesFrom returns the pad's form as form sent it.
func padValuesFrom(form url.Values) padValues {
	get := func(f app.Field) string { return form.Get(string(f)) }
	wrote, _ := account.ParseEditor(get(wroteField))
	return padValues{
		asked: askedEditor(get(editorField)), wrote: wrote,
		title: get(app.FieldPostTitle), text: get(app.FieldText), blog: get(app.FieldBlog), kind: get(kindField),
		menu: get(app.FieldMenu), font: get(fontField), lang: get(app.FieldLang), dir: get(app.FieldDir),
		slug: get(app.FieldSlug), date: get(app.FieldDate),
	}
}

// edit returns v as app's Edit, given the date app.FormDate read from
// it, or the field that holds what no pad sends, and false: a kind, font
// or direction no pad offers, or a blog that is no public ID. A blog left
// empty keeps the post where it is.
func (v padValues) edit(date post.DateGiven) (app.Edit, app.Field, bool) {
	kind, ok := post.ParseKind(v.kind)
	if !ok {
		return app.Edit{}, kindField, false
	}
	font, ok := render.ParseFont(v.font)
	if !ok {
		return app.Edit{}, fontField, false
	}
	dir, ok := render.ParseDir(v.dir)
	if !ok {
		return app.Edit{}, app.FieldDir, false
	}
	var blogID account.PublicID
	if v.blog != "" {
		if blogID, ok = account.ParsePublicID(v.blog); !ok {
			return app.Edit{}, app.FieldBlog, false
		}
	}
	return app.Edit{
		Title: v.title, Text: v.text, Slug: v.slug, Date: date, Lang: v.lang, Menu: v.menu, Font: font, Dir: dir,
		Kind: kind, Blog: blogID, Rich: v.wrote == account.EditorRich,
	}, "", true
}

// padView is what the pad shows: its heading; where its form posts; the
// version it is based on, a post's, and the draft key, a new post's; the
// form's values; what was wrong with each field, and with the form as a
// whole, "" for nothing; when the working copy was saved, "" for a new
// post or a form sent back; how many maths expressions its render could
// not draw; the writer's blogs to choose from; the hints of the address
// and the date, the address's "" once the post has been public, and the
// name of the time zone the date is read in; the
// labels of its publishing buttons, the second's "" for a draft; the
// post's own pages, "" for a new post; and where the pad's script saves.
type padView struct {
	heading, action, version, draft string
	values                          padValues
	problems                        map[app.Field]string
	problem                         string
	saved                           string
	mathsFailed                     int
	blogs                           []choice
	slugHint, dateHint, zone        string
	publish, unpublish              string
	post                            string
	autosave                        string
	// email is whether the pad links to the post's email page.
	email bool
	// suspended is whether the blog is suspended, whose pad says so and
	// has no button that saves.
	suspended bool
	// account is the writer's public ID, which a new post's offline copy
	// is kept under; "" on a post's pad.
	account        string
	rich, codeLine bool
}

// Only recognised choices travel with a form and its redirect.
func askedEditor(value string) string {
	if _, ok := account.ParseEditor(value); ok {
		return value
	}
	return ""
}

func editorFor(setting account.Editor, asked string, f render.Font) account.Editor {
	if f == render.FontCode {
		return account.EditorPad
	}
	if editor, ok := account.ParseEditor(asked); ok {
		return editor
	}
	return setting
}

// The placeholders the pad's texts with a date or a count hold, which the
// pad's script puts the date or count in place of.
const (
	datePlaceholder  = "{date}"
	countPlaceholder = "{N}"
)

// padScriptData returns the pad form's data- attributes, which the pad's
// script reads: where it saves; the post's public ID, "" for a new post;
// each text it shows, the word count's in each plural form, by the form's
// CLDR name; and, on a new post's pad, the account its offline copy is
// kept under and the texts of the notice that offers that copy back.
func padScriptData(l msg.Lang, v padView) templ.Attributes {
	a := templ.Attributes{
		"data-autosave":           v.autosave,
		"data-post":               v.post,
		"data-saving":             msg.Saving(l),
		"data-saved-at":           msg.SavedAt(l, datePlaceholder),
		"data-kept-offline":       msg.KeptOffline(l),
		"data-other-tab":          msg.OtherTab(l),
		"data-newer-elsewhere":    msg.NewerElsewhere(l),
		"data-not-saved-yet":      msg.NotSavedYet(l),
		"data-two-versions-title": msg.TwoVersionsTitle(l),
		"data-two-versions-intro": msg.TwoVersionsIntro(l),
		"data-conflict-theirs":    msg.ConflictTheirs(l, datePlaceholder),
		"data-conflict-yours":     msg.ConflictYours(l),
		"data-keep-mine":          msg.KeepMineButton(l),
		"data-keep-theirs":        msg.KeepTheirsButton(l),
	}
	for form, text := range msg.WordCountForms(l, countPlaceholder) {
		a["data-words-"+form] = text
	}
	if v.account != "" {
		a["data-account"] = v.account
		a["data-new-kept"] = msg.NewPostKept(l)
		a["data-use-it"] = msg.UseItButton(l)
		a["data-discard-it"] = msg.DiscardItButton(l)
	}
	return a
}

// richScriptData supplies the editor's script with its endpoint, its
// version, the link schemes and the words the script puts on the page.
// The toolbar's, the menus' and the panels' words are in the page itself.
func richScriptData(l msg.Lang) templ.Attributes {
	return templ.Attributes{
		"data-rich-endpoint":         editorPathTemplate,
		"data-rich-version":          strconv.Itoa(richdoc.Version),
		"data-rich-schemes":          render.LinkSchemes,
		"data-rich-label":            msg.TextLabel(l),
		"data-rich-different":        msg.RichDifferent(l),
		"data-rich-failed":           msg.RichFailed(l),
		"data-rich-code-font":        msg.RichCodeFont(l),
		"data-rich-files":            msg.RichFiles(l),
		"data-rich-stopped":          msg.RichStopped(l),
		"data-rich-code-stale":       msg.RichCodeStale(l),
		"data-rich-one-line":         msg.RichOneLine(l),
		"data-rich-typed":            msg.RichTyped(l),
		"data-rich-read-back":        msg.RichReadBack(l),
		"data-rich-tex":              msg.RichTeX(l),
		"data-rich-own-line":         msg.RichOwnLine(l),
		"data-rich-stale":            msg.RichStale(l),
		"data-rich-plain":            msg.RichPlain(l),
		"data-rich-not-one":          msg.RichNotOne(l),
		"data-rich-in-table":         msg.RichInTable(l),
		"data-rich-maths-selection":  msg.RichMathsSelection(l),
		"data-rich-maths-off":        msg.RichMathsOff(l),
		"data-rich-language":         msg.RichLanguage(l),
		"data-rich-html":             msg.RichHTML(l),
		"data-rich-kept":             msg.RichKept(l),
		"data-rich-footnote":         msg.RichFootnoteLabel(l),
		"data-rich-footnote-unused":  msg.RichFootnoteUnused(l),
		"data-rich-footnote-missing": msg.RichFootnoteMissing(l),
		"data-rich-marker-more":      msg.RichMarkerMore(l),
		"data-rich-marker-nosig":     msg.RichNoSignature(l),
		"data-rich-marker-emailsub":  msg.RichEmailSignUp(l),
	}
}

// newAutosavePath returns where the pad's script saves a new post of the
// blog id, and autosavePath where it saves the post id.
func newAutosavePath(id account.PublicID) string { return "/blogs/" + id.String() + "/autosave" }

func autosavePath(id account.PublicID) string { return postPath(id) + "/autosave" }

// fieldProblem returns what was wrong with the field f, "" for nothing.
func (v padView) fieldProblem(f app.Field) string { return v.problems[f] }

// hints returns the hint of id, text, or none when text is "".
func hints(id, text string) []hint {
	if text == "" {
		return nil
	}
	return []hint{{id, text}}
}

// padBlogs returns the account's blogs as the pad offers them, by their
// labels.
func padBlogs(list []app.BlogSummary) []choice {
	out := make([]choice, 0, len(list))
	for _, b := range list {
		out = append(out, choice{value: b.PublicID.String(), label: blogLabel(list, b)})
	}
	return out
}

// blogLabel returns what b, one of the account's blogs in list, is called
// in a choice: its title, and its name after it when another blog there has
// the same title.
func blogLabel(list []app.BlogSummary, b app.BlogSummary) string {
	title := b.Title.String()
	for _, other := range list {
		if other.PublicID != b.PublicID && other.Title.String() == title {
			return title + " (" + b.Name.String() + ")"
		}
	}
	return title
}

// slugBase returns the start of the address of a post of the blog named
// name, which the address field's hint shows: the site's origin, the
// blog's name, then a slash.
func (s *Site) slugBase(list []app.BlogSummary, blogID account.PublicID) string {
	for _, b := range list {
		if b.PublicID == blogID {
			return s.origin + "/" + b.Name.String() + "/"
		}
	}
	return s.origin + "/"
}

// newDraftKey returns a fresh draft key, 128 random bits in hex, which a
// new post's pad holds so that its form sent twice makes one post.
func newDraftKey() string {
	var k app.CreateKey
	// crypto/rand's Read never returns an error: it crashes the program
	// instead.
	rand.Read(k[:])
	return hex.EncodeToString(k[:])
}

// parseDraftKey returns the draft key s spells, and false for any s that
// is not 128 bits in hex, or is none.
func parseDraftKey(s string) (app.CreateKey, bool) {
	var k app.CreateKey
	if hex.DecodedLen(len(s)) != len(k) {
		return app.CreateKey{}, false
	}
	if _, err := hex.Decode(k[:], []byte(s)); err != nil || k == (app.CreateKey{}) {
		return app.CreateKey{}, false
	}
	return k, true
}

// postOf returns the public ID the path of r names as its post, or false
// once it has answered with the 404 page, for a path that names none.
func (s *Site) postOf(w http.ResponseWriter, r *http.Request) (account.PublicID, bool) {
	id, ok := account.ParsePublicID(r.PathValue(postValue))
	if !ok {
		s.notFound(w, r)
	}
	return id, ok
}

// newPadPage serves the pad of a new post in the blog the path names, the
// account's own, with a fresh draft key.
func (s *Site) newPadPage(w http.ResponseWriter, r *http.Request) {
	s.showNewPad(w, r, http.StatusOK, func(v *padView) { v.draft = newDraftKey() })
}

// showNewPad answers with status and the pad of a new post in the blog
// the path names, which starts with the blog's language and direction, as
// change changes it: the site's 404 page for a blog of another account,
// and for none.
func (s *Site) showNewPad(w http.ResponseWriter, r *http.Request, status int, change func(*padView)) {
	id, ok := s.blogOf(w, r)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	b, err := s.blogs.Get(r.Context(), sess, id)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	list, err := s.blogs.List(r.Context(), sess)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	l := msg.English
	settings := b.Blog.Settings
	v := padView{
		heading: msg.PadNewTitle(l), action: newPostHref(id),
		values: padValues{
			blog: id.String(), kind: post.KindPost.String(), font: render.FontSerif.String(),
			lang: settings.Lang.String(), dir: settings.Dir.String(),
		},
		blogs: padBlogs(list), slugHint: msg.SlugHint(l, s.slugBase(list, id)),
		dateHint: msg.DateHint(l, settings.Zone.Name()), zone: settings.Zone.Name(), publish: msg.PublishButton(l),
		autosave: newAutosavePath(id), account: sess.Account().PublicID.String(),
	}
	if v.suspended = b.Standing == blog.StandingSuspended; v.suspended {
		v.problem = msg.EditingRefused(l)
	}
	v.values.asked = askedEditor(r.URL.Query().Get(string(editorField)))
	change(&v)
	s.renderPad(w, r, status, v)
}

// editPadPage serves the pad of the post the path names, the account's
// own, its form holding the working copy.
func (s *Site) editPadPage(w http.ResponseWriter, r *http.Request) {
	s.showPad(w, r, http.StatusOK, func(v *padView, pv app.PostView) {
		v.saved = msg.SavedAt(msg.English, msg.DateTime(msg.English, pv.Copy.Saved))
	})
}

// showPad answers with status and the pad of the post the path names,
// read afresh, as change changes it: the site's 404 page for a post of
// another account, and for none.
func (s *Site) showPad(w http.ResponseWriter, r *http.Request, status int, change func(*padView, app.PostView)) {
	id, ok := s.postOf(w, r)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	pv, err := s.posts.Get(r.Context(), sess, id)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	list, err := s.blogs.List(r.Context(), sess)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	l := msg.English
	v := padView{
		heading: msg.PadEditTitle(l, titleOf(l, pv)), action: postPath(id),
		version: strconv.FormatUint(uint64(pv.Copy.Version), 10), values: padValuesOf(pv.Copy),
		mathsFailed: pv.MathsFailed, blogs: padBlogs(list), dateHint: msg.DateHint(l, pv.Zone.Name()),
		zone: pv.Zone.Name(), post: id.String(), autosave: autosavePath(id), email: pv.Email,
	}
	if _, public := pv.Post.FirstPublic.Time(); !public {
		v.slugHint = msg.SlugHint(l, s.slugBase(list, pv.Copy.Blog))
	}
	v.publish, v.unpublish = publishLabels(l, pv)
	if v.suspended = suspendedIn(list, pv.Copy.Blog); v.suspended {
		v.problem = msg.EditingRefused(l)
	}
	v.values.asked = askedEditor(r.URL.Query().Get(string(editorField)))
	change(&v, pv)
	s.renderPad(w, r, status, v)
}

// suspendedIn reports whether the blog id, one of list, is suspended.
func suspendedIn(list []app.BlogSummary, id account.PublicID) bool {
	for _, b := range list {
		if b.PublicID == id {
			return b.Standing == blog.StandingSuspended
		}
	}
	return false
}

// titleOf returns the title the pad gives the post pv: its own, else its
// display title, else Untitled.
func titleOf(l msg.Lang, pv app.PostView) string {
	switch {
	case pv.Copy.Title != "":
		return pv.Copy.Title
	case pv.DisplayTitle != "":
		return pv.DisplayTitle
	}
	return msg.Untitled(l)
}

// publishLabels returns the labels of the pad's publishing buttons for
// pv: Update for a published post, Schedule for one dated in the future,
// else Publish; and Unpublish for a published post, Cancel the schedule
// for a scheduled one, "" for a draft, which has no such button.
func publishLabels(l msg.Lang, pv app.PostView) (string, string) {
	publish := msg.PublishButton(l)
	if pv.Future {
		publish = msg.ScheduleButton(l)
	}
	switch pv.Post.State.(type) {
	case post.Published:
		return msg.UpdateButton(l), msg.UnpublishButton(l)
	case post.Scheduled:
		return publish, msg.UnscheduleButton(l)
	case post.Draft, nil:
	}
	return publish, ""
}

// postPath returns where the pad's form of the post id posts.
func postPath(id account.PublicID) string {
	return "/posts/" + id.String()
}

// padForm is a pad's form as it was posted: the action asked for, and the
// copy and settings as app takes them, beside the values as typed, and
// app.FormDate's refusal of the date, nil for none, which the pad says
// instead of saving.
type padForm struct {
	act     padAction
	edit    app.Edit
	values  padValues
	refused error
}

// readPad returns the pad's form r posts, or false once it has answered:
// as readForm does, and with the site's 400 page for what no pad sends,
// an action among them, or unpublish when may is not one that takes it.
func (s *Site) readPad(w http.ResponseWriter, r *http.Request, form url.Values, may func(padAction) bool,
) (padForm, bool) {
	act, ok := parseAction(form.Get(string(doField)))
	if !ok || !may(act) {
		s.WriteError(w, r, &app.InvalidError{Field: doField, Reason: app.Malformed})
		return padForm{}, false
	}
	values := padValuesFrom(form)
	date, refused := app.FormDate(values.date)
	if refused != nil {
		date = post.NoDate{}
	}
	e, field, ok := values.edit(date)
	if !ok {
		s.WriteError(w, r, &app.InvalidError{Field: field, Reason: app.Malformed})
		return padForm{}, false
	}
	return padForm{act: act, edit: e, values: values, refused: refused}, true
}

// asked returns the editor the form asks to come back to: the one a
// switch names, else the one the page was opened with.
func (pf padForm) asked() string {
	if pf.act == actRich || pf.act == actPad {
		return pf.act.String()
	}
	return pf.values.asked
}

// errUnsavedSettings is a switch of editor on a form whose settings are
// not the saved ones. A switch saves as an autosave does and then loads
// the page afresh, so it would drop them without a word.
var errUnsavedSettings = errors.New("a switch of editor would lose settings that are not saved")

// settings returns the fields an autosave does not save.
func (v padValues) settings() [5]string {
	return [5]string{v.slug, v.date, v.kind, v.menu, v.blog}
}

// switchKeeps returns errUnsavedSettings for a switch of editor on a form
// whose settings differ from saved, and nil for any other form.
func (pf padForm) switchKeeps(saved padValues) error {
	if (pf.act == actRich || pf.act == actPad) && pf.values.settings() != saved.settings() {
		return errUnsavedSettings
	}
	return nil
}

// save runs run with the form's edit. "Open in the plain editor" is the way
// out of the rich editor, so it is never refused for an earlier text that
// cannot be kept: only then is the text saved as the pad's own, which
// keeps nothing first.
func (pf padForm) save(ctx context.Context, run func(context.Context, app.Edit) (app.SaveResult, error),
) (app.SaveResult, error) {
	res, err := run(ctx, pf.edit)
	if _, notKept := errors.AsType[*app.RevisionNotKeptError](err); notKept && pf.act == actPad {
		e := pf.edit
		e.Rich = false
		res, err = run(ctx, e)
	}
	return res, err
}

// createPost answers a new post's pad: the form goes to app.Posts.Create
// with its draft key, so that the same form sent twice makes one post. A
// copy the key's post holds another of is sent as an edit of that post,
// on the version the key made it at, so that a newer copy from the same
// page saves, and the post having moved on since is the page of two
// versions. Refusals are said on the pad, as savePost says them.
func (s *Site) createPost(w http.ResponseWriter, r *http.Request) {
	blogID, ok := s.blogOf(w, r)
	if !ok {
		return
	}
	form, ok := s.readForm(w, r, padFields()...)
	if !ok {
		return
	}
	key, ok := parseDraftKey(form.Get(string(draftField)))
	if !ok {
		s.WriteError(w, r, &app.InvalidError{Field: draftField, Reason: app.Malformed})
		return
	}
	pf, ok := s.readPad(w, r, form, func(a padAction) bool { return a != actUnpublish })
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	var id account.PublicID
	var res app.SaveResult
	err := pf.refused
	if err == nil {
		// A new pad shows these settings, and an autosave of it saves no other.
		err = pf.switchKeeps(padValues{blog: blogID.String(), kind: post.KindPost.String()})
	}
	if err == nil {
		var made app.Created
		made, err = s.posts.Create(r.Context(), sess, blogID, key, pf.edit, pf.act.how())
		id, res = made.ID, made.Result
	}
	if _, stale := res.(*app.Stale); err == nil && stale {
		// The key made its post at version 1, with this page's first copy.
		res, err = pf.save(r.Context(), func(ctx context.Context, e app.Edit) (app.SaveResult, error) {
			return s.posts.Save(ctx, sess, id, 1, e, pf.act.how())
		})
	}
	if err != nil {
		s.padRefused(w, r, err, pf, func(status int, change func(*padView)) {
			s.showNewPad(w, r, status, func(v *padView) {
				v.draft = form.Get(string(draftField))
				change(v)
			})
		})
		return
	}
	s.answerSave(w, r, id, pf, res)
}

// savePost answers a post's pad: the form goes to app.Posts.Save on the
// version it was based on. Saved, the browser goes back to the pad, or to
// the preview for Preview; based on a version that is no longer the
// post's, it gets the page of two versions, 409. A refusal of a field is
// the pad again, the form as it was sent, saying why beside the field; a
// blog at its limit, the pad with 409, saying so. A refusal the pad has
// no words for is the site's 400 page, as WriteError answers it.
func (s *Site) savePost(w http.ResponseWriter, r *http.Request) {
	id, ok := s.postOf(w, r)
	if !ok {
		return
	}
	form, ok := s.readForm(w, r, padFields()...)
	if !ok {
		return
	}
	base, err := strconv.ParseUint(form.Get(string(versionField)), 10, 64)
	if err != nil {
		s.WriteError(w, r, &app.InvalidError{Field: versionField, Reason: app.Malformed})
		return
	}
	pf, ok := s.readPad(w, r, form, func(padAction) bool { return true })
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	var res app.SaveResult
	err = pf.refused
	if err == nil && (pf.act == actRich || pf.act == actPad) {
		var pv app.PostView
		if pv, err = s.posts.Get(r.Context(), sess, id); err == nil {
			err = pf.switchKeeps(padValuesOf(pv.Copy))
		}
	}
	if err == nil {
		res, err = pf.save(r.Context(), func(ctx context.Context, e app.Edit) (app.SaveResult, error) {
			return s.posts.Save(ctx, sess, id, post.Version(base), e, pf.act.how())
		})
	}
	if err != nil {
		s.padRefused(w, r, err, pf, func(status int, change func(*padView)) {
			s.showPad(w, r, status, func(v *padView, _ app.PostView) {
				v.version = form.Get(string(versionField))
				change(v)
			})
		})
		return
	}
	s.answerSave(w, r, id, pf, res)
}

// answerSave answers a save of the post id that came to res: saved, 303
// to the pad, or to the preview for Preview; stale, 409 with the page of
// two versions.
func (s *Site) answerSave(w http.ResponseWriter, r *http.Request, id account.PublicID, pf padForm, res app.SaveResult) {
	switch res := res.(type) {
	case *app.Saved:
		if pf.act == actPreview {
			redirectTo(w, previewHref(id))
			return
		}
		redirectTo(w, editorPath(id, pf.asked()))
	case *app.Stale:
		s.showConflict(w, r, id, pf, res.Theirs)
	default:
		s.serverError(w, r, fmt.Errorf("a save of a post came to %T, which web does not know, which is a bug in Pisati",
			res))
	}
}

// editorPath carries the validated editor choice back to the post.
func editorPath(id account.PublicID, asked string) string {
	if asked == "" {
		return padPath(id)
	}
	return padPath(id) + "?editor=" + asked
}

// formRefusal returns what the pad says about the whole form for err, ""
// for nothing, and whether err is such a refusal by itself, not only
// inside a *app.ConflictError.
func formRefusal(l msg.Lang, err error) (string, bool) {
	_, notKept := errors.AsType[*app.RevisionNotKeptError](err)
	switch {
	case notKept:
		return msg.RichSaveRefused(l), true
	case errors.Is(err, errUnsavedSettings):
		return msg.RichSwitchRefused(l), true
	case errors.Is(err, post.ErrPageLimit):
		return msg.PagesLimit(l, post.MaxPages), false
	case errors.Is(err, post.ErrPostLimit):
		return msg.PostsLimit(l, post.MaxPosts), false
	case errors.Is(err, app.ErrBlogSuspended):
		return msg.EditingRefused(l), false
	}
	return "", false
}

// padRefused answers a save that err refused, with show, which answers
// with the pad and status, as its change sets it: a blog at its limit, an
// earlier text that cannot be kept and a switch of editor that would lose
// unsaved settings are the pad with 409, saying so; an Unpublish of a
// post that is a draft already, the pad with 409, which shows it as one;
// each refused field, the pad with 200, saying why beside it. The form is kept as pf sent it. Any other error,
// and a refusal the pad has no words for, is answered as WriteError does.
func (s *Site) padRefused(w http.ResponseWriter, r *http.Request, err error, pf padForm,
	show func(status int, change func(*padView)),
) {
	l := msg.English
	keep := func(v *padView) { v.values, v.saved = pf.values, "" }
	limit, always := formRefusal(l, err)
	_, conflict := errors.AsType[*app.ConflictError](err)
	switch {
	case always || (conflict && limit != ""):
		show(http.StatusConflict, func(v *padView) {
			keep(v)
			v.problem = limit
		})
		return
	case conflict && errors.Is(err, post.ErrIsDraft):
		// Another tab or device made the post a draft already: the pad,
		// read afresh, shows it so, with the text typed kept.
		show(http.StatusConflict, keep)
		return
	}
	refusals := invalidsOf(err)
	if len(refusals) == 0 {
		s.WriteError(w, r, err)
		return
	}
	for _, inv := range refusals {
		if _, ok := msg.PadProblem(l, err, inv, ""); !ok {
			s.WriteError(w, r, inv)
			return
		}
	}
	show(http.StatusOK, func(v *padView) {
		keep(v)
		v.problems = make(map[app.Field]string, len(refusals))
		for _, inv := range refusals {
			v.problems[inv.Field], _ = msg.PadProblem(l, err, inv, v.zone)
		}
	})
}

// conflictView is what the page of two versions shows: where its form
// posts, the other version's text and when it was saved, and its title
// and settings, each by its label; the writer's own form, to send on the
// other version's version with the action first asked for; and the pad,
// which keeps the other version.
type conflictView struct {
	action, theirs, theirsSaved string
	theirSettings               []shownSetting
	version, do                 string
	yours                       padValues
	back                        string
}

// shownSetting is a post's title or one of its settings as a page shows
// it, read only: its label, and its value as the reader sees it.
type shownSetting struct {
	label, value string
}

// settingsShown returns the title and settings of c, each as the page of
// two versions shows it, by its label, list the writer's blogs, which
// name c's blog by its label.
func settingsShown(l msg.Lang, c app.WorkingCopy, list []app.BlogSummary) []shownSetting {
	blogName := c.Blog.String()
	for _, b := range list {
		if b.PublicID == c.Blog {
			blogName = blogLabel(list, b)
		}
	}
	kind := msg.KindPost(l)
	if c.Kind == post.KindPage {
		kind = msg.KindPage(l)
	}
	font := map[render.Font]func(msg.Lang) string{
		render.FontSerif: msg.FontSerif, render.FontSans: msg.FontSans, render.FontMono: msg.FontMono,
		render.FontWrap: msg.FontWrap, render.FontCode: msg.FontCode,
	}[c.Font]
	dir := map[render.Dir]func(msg.Lang) string{
		render.DirAuto: msg.DirAuto, render.DirLTR: msg.DirLTR, render.DirRTL: msg.DirRTL,
	}[c.Dir]
	shown := func(f func(msg.Lang) string) string {
		if f == nil {
			return ""
		}
		return f(l)
	}
	return []shownSetting{
		{msg.TitleLabel(l), c.Title},
		{msg.BlogLabel(l), blogName},
		{msg.KindLabel(l), kind},
		{msg.MenuPlaceLabel(l), c.Menu},
		{msg.FontLabel(l), shown(font)},
		{msg.LanguageLabel(l), c.Lang},
		{msg.DirectionLabel(l), shown(dir)},
		{msg.SlugLabel(l), c.Slug},
		{msg.DateLabel(l), dateText(c.Date, c.Zone)},
	}
}

// blogLabels returns the writer's blogs, which name a post's blog by its
// title on the page of two versions; when they cannot be read, none, so
// that the page names the blog by its public ID and still keeps the
// writer's text, and the failure is logged.
func (s *Site) blogLabels(ctx context.Context) []app.BlogSummary {
	sess, _ := SessionFrom(ctx)
	list, err := s.blogs.List(ctx, sess)
	if err != nil {
		s.log.WarnContext(ctx, "the blogs that name a post's blog could not be read", "error", err)
		return nil
	}
	return list
}

// showConflict answers with 409 and the page of two versions of the post
// id: theirs, the copy saved elsewhere, its text, title and settings read
// only, and the writer's own, as pf sent it, in a form that sends it on
// theirs's version.
func (s *Site) showConflict(w http.ResponseWriter, r *http.Request, id account.PublicID, pf padForm,
	theirs app.WorkingCopy,
) {
	list := s.blogLabels(r.Context())
	l := msg.English
	v := conflictView{
		action: postPath(id), theirs: theirs.Text, theirsSaved: msg.DateTime(l, theirs.Saved),
		theirSettings: settingsShown(l, theirs, list),
		version:       strconv.FormatUint(uint64(theirs.Version), 10), do: pf.act.String(), yours: pf.values,
		back: editorPath(id, pf.asked()),
	}
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.render(w, r, http.StatusConflict, msg.TwoVersionsTitle(l), conflictContent(l, v))
}
