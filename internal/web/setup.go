// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"net/http"
	"strings"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/auth"
	"github.com/divbast/pisati/internal/web/msg"
)

// setupPath is the setup page, where a visitor with the setup token makes
// the site's first owner.
const setupPath = "/setup"

// setupView is what the setup page shows: the username as it was typed,
// after an attempt, which the page keeps, and what was wrong with it.
// The token is never kept: it is typed afresh.
type setupView struct {
	username, problem string
}

// setupOffered reports whether the setup page is offered, as it is while
// the operator has given a setup token and the site is not set up; for
// any other request it answers 404, as for a page that does not exist,
// and reports false.
func (s *Site) setupOffered(w http.ResponseWriter, r *http.Request) bool {
	if !s.setup.HasToken() {
		s.notFound(w, r)
		return false
	}
	done, err := s.setup.Done(r.Context())
	if err != nil {
		s.WriteError(w, r, err)
		return false
	}
	if done {
		s.notFound(w, r)
		return false
	}
	return true
}

// setupPage serves the setup page, while it is offered.
func (s *Site) setupPage(w http.ResponseWriter, r *http.Request) {
	if !s.setupOffered(w, r) {
		return
	}
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.showSetup(w, r, http.StatusOK, setupView{})
}

// showSetup answers with status and the setup page that v describes.
func (s *Site) showSetup(w http.ResponseWriter, r *http.Request, status int, v setupView) {
	l := msg.English
	s.render(w, r, status, msg.PageTitle(l, msg.SetupTitle(l)), setupForm(l, v))
}

// setupPost answers the setup page's form, while it is offered: the token
// as it was typed and the username, trimmed of the space around it, go to
// app.Setup.Begin, with this browser's session, if any, and the browser
// and system the request came from. The owner made, the browser gets its
// session's cookie in place of any it had, and goes to set up how the
// owner signs in. A wrong token, or a username that cannot be the owner's,
// gets the page again, saying so, with the username as it was typed; an
// owner already, the page that says the site is set up, 409.
func (s *Site) setupPost(w http.ResponseWriter, r *http.Request) {
	if !s.setupOffered(w, r) {
		return
	}
	form, ok := s.readForm(w, r, app.FieldToken, usernameField)
	if !ok {
		return
	}
	typed := form.Get(string(usernameField))
	prev, _ := SessionFrom(r.Context())
	c, err := s.setup.Begin(r.Context(), form.Get(string(app.FieldToken)), strings.TrimSpace(typed), prev,
		auth.ReadAgent(r.UserAgent()))
	if err == nil {
		replaceCookie(w.Header(), &c)
		redirectTo(w, enrolPath)
		return
	}
	l := msg.English
	if inv, ok := errors.AsType[*app.Invalid](err); ok {
		if problem, ours := setupProblem(l, inv); ours {
			//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
			s.showSetup(w, r, http.StatusOK, setupView{username: typed, problem: problem})
			return
		}
	}
	if _, conflict := errors.AsType[*app.Conflict](err); conflict && errors.Is(err, app.ErrOwnerExists) {
		s.problem(w, r, http.StatusConflict, msg.SetupTitle(l), msg.SetupDone(l))
		return
	}
	s.WriteError(w, r, err)
}

// setupProblem returns what the setup page says of inv, a refusal of
// app.Setup.Begin, and whether it is one the page answers itself: a wrong
// token, and a username that is not of a username's form, is reserved, or
// is taken.
func setupProblem(l msg.Lang, inv *app.Invalid) (string, bool) {
	switch {
	case inv.Field == app.FieldToken && inv.Reason == app.Wrong:
		return msg.SetupWrongToken(l), true
	case inv.Field == app.FieldUsername && inv.Reason == app.NotAllowed:
		return msg.UsernameReserved(l), true
	case inv.Field == app.FieldUsername && (inv.Reason == app.Malformed || inv.Reason == app.Taken):
		return msg.InvalidReason(l, inv.Reason), true
	}
	return "", false
}
