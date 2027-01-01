// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// Where the pad's script saves as the writer types: a new post's, in a
// blog, until its first save names it, and a post's.
const (
	newAutosavePattern = "/blogs/{blog}/autosave"
	autosavePattern    = "/posts/{post}/autosave"
)

// isAutosave reports whether r came to one of the autosave routes, whose
// every answer is JSON.
func isAutosave(r *http.Request) bool {
	return r.Pattern == "POST "+newAutosavePattern || r.Pattern == "POST "+autosavePattern
}

// autosaveAction is the do the pad's script sends with every save.
const autosaveAction = "autosave"

// autosaved is the answer to a save that was written: the version the
// working copy is now at, when it was saved, as the pad shows a date, and
// the post's public ID, which a new post's pad moves to.
type autosaved struct {
	Version uint64 `json:"version"`
	Saved   string `json:"saved"`
	Post    string `json:"post"`
}

// autosaveStale is the answer to a save based on a version that is no
// longer the post's: the server's copy, which the pad shows beside the
// writer's own, and the title and settings of each, theirs and the
// writer's as sent, as the page of two versions shows them.
type autosaveStale struct {
	Version  uint64             `json:"version"`
	Title    string             `json:"title"`
	Text     string             `json:"text"`
	Saved    string             `json:"saved"`
	Settings []shownSettingJSON `json:"settings"`
	Yours    []shownSettingJSON `json:"yours"`
}

// shownSettingJSON is one setting of a stale answer: its label and its
// value, as settingsShown gives them.
type shownSettingJSON struct {
	Label string `json:"label"`
	Value string `json:"value"`
}

// settingsJSON returns list as a stale answer gives it.
func settingsJSON(list []shownSetting) []shownSettingJSON {
	out := make([]shownSettingJSON, len(list))
	for i, s := range list {
		out[i] = shownSettingJSON{Label: s.label, Value: s.value}
	}
	return out
}

// autosaveRefused is the answer to a save that was refused: the field at
// fault, or form for the form as a whole, and what the pad says of it.
type autosaveRefused struct {
	Field   string `json:"field"`
	Problem string `json:"problem"`
}

// autosaveNew saves a new post of the blog the path names, under its
// pad's draft key, as createPost does, writing the working copy alone: a
// copy the key's post holds another of is sent as an edit of that post,
// on the version the form names, or else the version the key made it at,
// so that a newer copy from the same page, its first answer lost, saves,
// and one sent on the version a 409 gave it, as Keep mine sends it, saves
// too. It answers as answerAutosave does.
func (s *Site) autosaveNew(w http.ResponseWriter, r *http.Request) {
	blogID, ok := s.blogOf(w, r)
	if !ok {
		return
	}
	e, form, ok := s.readAutosave(w, r)
	if !ok {
		return
	}
	key, ok := parseDraftKey(form.Get(string(draftField)))
	if !ok {
		s.refuseAutosave(w, r, http.StatusBadRequest, draftField, msg.InvalidReason(msg.English, app.Malformed))
		return
	}
	// The key made its post at version 1, with this page's first copy.
	base := post.Version(1)
	if v := form.Get(string(versionField)); v != "" {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			s.refuseAutosave(w, r, http.StatusBadRequest, versionField, msg.InvalidReason(msg.English, app.Malformed))
			return
		}
		base = post.Version(n)
	}
	sess, _ := SessionFrom(r.Context())
	made, err := s.posts.Create(r.Context(), sess, blogID, key, e, app.HowAutosave)
	id, res := made.ID, made.Result
	if _, stale := res.(*app.Stale); err == nil && stale {
		res, err = s.posts.Save(r.Context(), sess, id, base, e, app.HowAutosave)
	}
	if err != nil {
		s.autosaveFailed(w, r, err, func(ctx context.Context) string {
			b, err := s.blogs.Get(ctx, sess, blogID)
			if err != nil {
				return ""
			}
			return b.Blog.Settings.Zone.Name()
		})
		return
	}
	s.answerAutosave(w, r, id, res, e)
}

// autosavePost saves the post the path names on the version its form
// was based on, writing the working copy alone, and answers as
// answerAutosave does.
func (s *Site) autosavePost(w http.ResponseWriter, r *http.Request) {
	id, ok := s.postOf(w, r)
	if !ok {
		return
	}
	e, form, ok := s.readAutosave(w, r)
	if !ok {
		return
	}
	base, err := strconv.ParseUint(form.Get(string(versionField)), 10, 64)
	if err != nil {
		s.refuseAutosave(w, r, http.StatusBadRequest, versionField, msg.InvalidReason(msg.English, app.Malformed))
		return
	}
	sess, _ := SessionFrom(r.Context())
	res, err := s.posts.Save(r.Context(), sess, id, post.Version(base), e, app.HowAutosave)
	if err != nil {
		s.autosaveFailed(w, r, err, func(ctx context.Context) string {
			pv, err := s.posts.Get(ctx, sess, id)
			if err != nil {
				return ""
			}
			return pv.Zone.Name()
		})
		return
	}
	s.answerAutosave(w, r, id, res, e)
}

// readAutosave returns the pad's form r posts, as app's Edit and as sent,
// or false once it has answered, in JSON: 413 for a body past the
// route's limit, as a text too long; and 400, naming the field, for a
// form that cannot be read, an action other than an autosave, and what no
// pad sends.
func (s *Site) readAutosave(w http.ResponseWriter, r *http.Request) (app.Edit, url.Values, bool) {
	malformed := msg.InvalidReason(msg.English, app.Malformed)
	form, field, err := parseForm(r, padFields())
	// Site.Refuse answers an autosave's body past the limit in JSON.
	if httpx.RefuseTooLarge(w, r, err, s) {
		return app.Edit{}, nil, false
	}
	if err != nil {
		s.refuseAutosave(w, r, http.StatusBadRequest, field, malformed)
		return app.Edit{}, nil, false
	}
	if form.Get(string(doField)) != autosaveAction {
		s.refuseAutosave(w, r, http.StatusBadRequest, doField, malformed)
		return app.Edit{}, nil, false
	}
	values := padValuesFrom(form)
	// An autosave writes no date, so one app.FormDate refuses is none.
	date, err := app.FormDate(values.date)
	if err != nil {
		date = post.NoDate{}
	}
	e, field, ok := values.edit(date)
	if !ok {
		s.refuseAutosave(w, r, http.StatusBadRequest, field, malformed)
		return app.Edit{}, nil, false
	}
	return e, form, true
}

// answerAutosave answers a save of the post id, sent as mine, that came
// to res: saved, 200 with its version, when, and the post; stale, 409
// with the server's copy, and both sides' titles and settings.
func (s *Site) answerAutosave(w http.ResponseWriter, r *http.Request, id account.PublicID, res app.SaveResult,
	mine app.Edit,
) {
	l := msg.English
	switch res := res.(type) {
	case *app.Saved:
		writeJSON(s, w, r, http.StatusOK, autosaved{
			Version: uint64(res.Version), Saved: msg.DateTime(l, res.At), Post: id.String(),
		})
	case *app.Stale:
		list := s.blogLabels(r.Context())
		yours := app.WorkingCopy{Edit: mine}
		if yours.Blog == (account.PublicID{}) {
			// A blog left empty keeps the post where it is.
			yours.Blog = res.Theirs.Blog
		}
		writeJSON(s, w, r, http.StatusConflict, autosaveStale{
			Version: uint64(res.Theirs.Version), Title: res.Theirs.Title, Text: res.Theirs.Text,
			Saved:    msg.DateTime(l, res.Theirs.Saved),
			Settings: settingsJSON(settingsShown(l, res.Theirs, list)),
			Yours:    settingsJSON(settingsShown(l, yours, list)),
		})
	default:
		s.serverError(w, r, fmt.Errorf("an autosave of a post came to %T, which web does not know, which is a bug in "+
			"Pisati", res))
	}
}

// autosaveFailed answers a save that err refused: a blog at its limit is
// 409, saying so; a refused field, 400 with the pad's line for it, the
// first field's when there are more, a date read in the time zone whose
// name zone reads, "" when it cannot; anything else is answered as
// WriteError does, a post or blog of another account among them.
func (s *Site) autosaveFailed(w http.ResponseWriter, r *http.Request, err error, zone func(context.Context) string) {
	l := msg.English
	if _, ok := errors.AsType[*app.RevisionNotKeptError](err); ok {
		s.refuseAutosave(w, r, http.StatusConflict, formField, msg.RichSaveRefused(l))
		return
	}
	_, conflict := errors.AsType[*app.ConflictError](err)
	switch {
	case conflict && errors.Is(err, post.ErrPageLimit):
		s.refuseAutosave(w, r, http.StatusConflict, formField, msg.PagesLimit(l, post.MaxPages))
		return
	case conflict && errors.Is(err, post.ErrPostLimit):
		s.refuseAutosave(w, r, http.StatusConflict, formField, msg.PostsLimit(l, post.MaxPosts))
		return
	case conflict && errors.Is(err, app.ErrBlogSuspended):
		s.refuseAutosave(w, r, http.StatusConflict, formField, msg.EditingRefused(l))
		return
	}
	refusals := invalidsOf(err)
	if len(refusals) == 0 {
		s.WriteError(w, r, err)
		return
	}
	inv := refusals[0]
	line, ok := msg.PadProblem(l, err, inv, "")
	if inv.Field == app.FieldDate && errors.Is(err, post.ErrTimeSkipped) {
		line, ok = msg.PadProblem(l, err, inv, zone(r.Context()))
	}
	if !ok {
		line = msg.InvalidReason(l, inv.Reason)
	}
	s.refuseAutosave(w, r, http.StatusBadRequest, inv.Field, line)
}

// refuseAutosave answers with status and, in JSON, the field at fault and
// problem, what the pad says of it.
func (s *Site) refuseAutosave(w http.ResponseWriter, r *http.Request, status int, field app.Field, problem string) {
	writeJSON(s, w, r, status, autosaveRefused{Field: string(field), Problem: problem})
}

// jsonAnswer is each body the writing endpoints answer with.
type jsonAnswer interface {
	autosaved | autosaveStale | autosaveRefused | editorAnswer
}

// writeJSON answers with status and v in JSON, or as s.serverError does
// when v cannot be written, which none of jsonAnswer's can fail.
func writeJSON[T jsonAnswer](s *Site, w http.ResponseWriter, r *http.Request, status int, v T) {
	body, err := json.Marshal(v)
	if err != nil {
		s.serverError(w, r, fmt.Errorf("an answer could not be written as JSON, which is a bug in Pisati: %w", err))
		return
	}
	writeJSONBody(w, status, body)
}

func writeJSONBody(w http.ResponseWriter, status int, body []byte) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	//nolint:errcheck // a failed write means the client has gone, and nothing is left to answer it
	w.Write(body)
}
