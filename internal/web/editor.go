// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// The writing page gives the path template to the editor's script.
const (
	editorPathTemplate    = "/blogs/{blog}/editor/"
	editorDocumentPattern = editorPathTemplate + "document"
	editorCheckPattern    = editorPathTemplate + "check"
	editorDrawPattern     = editorPathTemplate + "draw"

	writtenField  app.Field = "written"
	drawInfoField app.Field = "info"
)

type editorCheckAnswer struct {
	Kept bool `json:"kept"`
}

type editorDrawAnswer struct {
	HTML  string `json:"html"`
	State string `json:"state"`
}

func (s *Site) editorDocument(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.admitEditor(w, r, s.editorOpenLimit)
	if !ok {
		return
	}
	blog, ok := s.blogOf(w, r)
	if !ok {
		return
	}
	form, font, ok := s.editorTextForm(w, r, app.FieldText, fontField)
	if !ok {
		return
	}
	d, err := s.posts.EditorDocument(r.Context(), sess, blog, form.Get(string(app.FieldText)), font)
	if err != nil {
		s.editorFailed(w, r, err)
		return
	}
	body, err := d.Doc.JSON(d.Maths)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	httpx.WithCSP(r.Context(), (*httpx.CSP).DataOnly)
	writeJSONBody(w, http.StatusOK, body)
}

func (s *Site) editorCheck(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.admitEditor(w, r, s.editorOpenLimit)
	if !ok {
		return
	}
	blog, ok := s.blogOf(w, r)
	if !ok {
		return
	}
	form, font, ok := s.editorTextForm(w, r, app.FieldText, writtenField, fontField)
	if !ok {
		return
	}
	kept, err := s.posts.EditorKept(r.Context(), sess, blog, form.Get(string(app.FieldText)), form.Get(string(writtenField)), font)
	if err != nil {
		s.editorFailed(w, r, err)
		return
	}
	answerEditor(s, w, r, editorCheckAnswer{Kept: kept})
}

func (s *Site) editorDraw(w http.ResponseWriter, r *http.Request) {
	sess, ok := s.admitEditor(w, r, s.editorDrawLimit)
	if !ok {
		return
	}
	blog, ok := s.blogOf(w, r)
	if !ok {
		return
	}
	form, ok := s.readEditorForm(w, r, app.FieldDrawKind, app.FieldDrawSource, drawInfoField)
	if !ok {
		return
	}
	d, err := s.posts.EditorDraw(r.Context(), sess, blog, app.EditorDraw{
		Kind:   editorDrawKind(form.Get(string(app.FieldDrawKind))),
		Source: form.Get(string(app.FieldDrawSource)),
		Info:   form.Get(string(drawInfoField)),
	})
	if err != nil {
		s.editorFailed(w, r, err)
		return
	}
	answerEditor(s, w, r, editorDrawAnswer{HTML: d.HTML, State: editorDrawState(d.State)})
}

func (s *Site) admitEditor(w http.ResponseWriter, r *http.Request, limiter *httpx.Limiter) (app.Session, bool) {
	sess, _ := SessionFrom(r.Context())
	if wait, ok := limiter.AdmitKey(sess.Account().PublicID.String()); !ok {
		httpx.RefuseTooMany(w, r, wait, s)
		return app.Session{}, false
	}
	return sess, true
}

// readEditorForm holds each editor request to the fields of its endpoint.
func (s *Site) readEditorForm(w http.ResponseWriter, r *http.Request, fields ...app.Field) (url.Values, bool) {
	form, ok := s.readForm(w, r, fields...)
	if !ok {
		return nil, false
	}
	for name := range form {
		if !slices.Contains(fields, app.Field(name)) {
			s.WriteError(w, r, &app.InvalidError{Field: formField, Reason: app.Malformed})
			return nil, false
		}
	}
	return form, true
}

func (s *Site) editorTextForm(w http.ResponseWriter, r *http.Request, fields ...app.Field) (url.Values, render.Font, bool) {
	form, ok := s.readEditorForm(w, r, fields...)
	if !ok {
		return nil, 0, false
	}
	font, ok := render.ParseFont(form.Get(string(fontField)))
	if !ok {
		s.WriteError(w, r, &app.InvalidError{Field: fontField, Reason: app.Malformed})
		return nil, 0, false
	}
	return form, font, true
}

func editorDrawKind(kind string) app.DrawKind {
	switch kind {
	case "maths":
		return app.DrawMaths
	case "maths-display":
		return app.DrawMathsDisplay
	case "maths-block":
		return app.DrawMathsBlock
	case "code":
		return app.DrawCode
	default:
		return 0
	}
}

func editorDrawState(state render.DrawState) string {
	switch state {
	case render.StateDrawn:
		return "drawn"
	case render.StatePlain:
		return "plain"
	case render.StateNotOne:
		return "not-one"
	default:
		panic("the editor received an unknown drawing state, which is a bug in Pisati")
	}
}

func (s *Site) editorFailed(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, render.ErrNoDocument):
		s.WriteError(w, r, &app.InvalidError{Field: fontField, Reason: app.NotAllowed})
	case errors.Is(err, app.ErrEditorBusy):
		l := msg.English
		w.Header().Set("Retry-After", strconv.Itoa(busyRetrySeconds))
		s.problem(w, r, http.StatusServiceUnavailable, msg.BusyTitle(l), msg.BusyBody(l))
	default:
		s.WriteError(w, r, err)
	}
}

type editorAnswer interface {
	editorCheckAnswer | editorDrawAnswer
}

func answerEditor[T editorAnswer](s *Site, w http.ResponseWriter, r *http.Request, v T) {
	httpx.WithCSP(r.Context(), (*httpx.CSP).DataOnly)
	writeJSON(s, w, r, http.StatusOK, v)
}
