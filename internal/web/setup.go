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
// after an attempt, which the page keeps, and what was wrong with the
// field at fault, tokenError or usernameError, which the page shows beside
// it; "" for none. The token is never kept: it is typed afresh.
type setupView struct {
	username, tokenError, usernameError string
}

// usernameHinted reports whether the page shows the username's hint, as
// it does but when the username's error is the hint itself, which l's
// UsernameHint words, and would only repeat it.
func (v setupView) usernameHinted(l msg.Lang) bool {
	return v.usernameError != msg.UsernameHint(l)
}

// usernameDescribedBy returns what describes the username's field: its
// error, when there is one, then its hint, when the page shows it.
func (v setupView) usernameDescribedBy(l msg.Lang) string {
	var ids []string
	if v.usernameError != "" {
		ids = append(ids, "username-error")
	}
	if v.usernameHinted(l) {
		ids = append(ids, "username-hint")
	}
	return strings.Join(ids, " ")
}

// asciiSpace is the ASCII white space a pasted token may come with: tab,
// line feed, form feed, carriage return and space, as the WHATWG's
// Infra standard counts it. Base64 holds none of them.
const asciiSpace = "\t\n\f\r "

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

// setupPost answers the setup page's form, while it is offered: the token,
// trimmed of the ASCII space around it, which base64 never holds, and the
// username, trimmed of the space around it, go to app.Setup.Begin, with
// this browser's session, if any, and the browser and system the request
// came from. The owner made, the browser gets its session's cookie in
// place of any it had, and goes to set up how the owner signs in. A wrong
// token, or a username that cannot be the owner's, gets the page again,
// saying so beside the field at fault, with the username as it was typed;
// an owner already, the page that says the site is set up, 409.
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
	token := strings.Trim(form.Get(string(app.FieldToken)), asciiSpace)
	c, err := s.setup.Begin(r.Context(), token, strings.TrimSpace(typed), prev, auth.ReadAgent(r.UserAgent()))
	if err == nil {
		replaceCookie(w.Header(), &c)
		redirectTo(w, enrolPath)
		return
	}
	l := msg.English
	if inv, ok := errors.AsType[*app.Invalid](err); ok {
		if v, ours := setupProblem(l, inv); ours {
			v.username = typed
			//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
			s.showSetup(w, r, http.StatusOK, v)
			return
		}
	}
	if _, conflict := errors.AsType[*app.Conflict](err); conflict && errors.Is(err, app.ErrOwnerExists) {
		s.problem(w, r, http.StatusConflict, msg.SetupTitle(l), msg.SetupDone(l))
		return
	}
	s.WriteError(w, r, err)
}

// setupProblem returns the setup page that says what was wrong of inv, a
// refusal of app.Setup.Begin, beside its field, and whether it is one the
// page answers itself: a wrong token; and a username that is not of a
// username's form, which the username's rules answer, as its hint words
// them, is reserved, or is taken.
func setupProblem(l msg.Lang, inv *app.Invalid) (setupView, bool) {
	switch {
	case inv.Field == app.FieldToken && inv.Reason == app.Wrong:
		return setupView{tokenError: msg.SetupWrongToken(l)}, true
	case inv.Field == app.FieldUsername && inv.Reason == app.Malformed:
		return setupView{usernameError: msg.UsernameHint(l)}, true
	case inv.Field == app.FieldUsername && inv.Reason == app.NotAllowed:
		return setupView{usernameError: msg.UsernameReserved(l)}, true
	case inv.Field == app.FieldUsername && inv.Reason == app.Taken:
		return setupView{usernameError: msg.InvalidReason(l, app.Taken)}, true
	}
	return setupView{}, false
}
