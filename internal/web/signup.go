// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"net/http"
	"strings"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// signupPath is the sign-up page, where a visitor signs up or applies, as
// the site's sign-up mode says.
const signupPath = "/signup"

// noteField is the application's note, as the sign-up form names it.
const noteField = app.FieldNote

// usernameView is a form's username field as a page shows it: the name as
// it was typed, which the page keeps, and what was wrong with it, "" for
// nothing.
type usernameView struct {
	value, problem string
}

// hinted reports whether the field shows its hint, as it does but when
// its problem is the hint itself, which l's UsernameHint words, and would
// only repeat it.
func (v usernameView) hinted(l msg.Lang) bool {
	return v.problem != msg.UsernameHint(l)
}

// describedBy returns what describes the field: its problem, when it has
// one, then its hint, when the page shows it.
func (v usernameView) describedBy(l msg.Lang) string {
	var ids []string
	if v.problem != "" {
		ids = append(ids, "username-error")
	}
	if v.hinted(l) {
		ids = append(ids, "username-hint")
	}
	return strings.Join(ids, " ")
}

// noteView is the application's note as the sign-up page shows it: as it
// was typed, and what was wrong with it, "" for nothing.
type noteView struct {
	value, problem string
}

// hinted reports whether the field shows its hint, as usernameView's
// does.
func (v noteView) hinted(l msg.Lang) bool {
	return v.problem != msg.NoteHint(l)
}

// describedBy returns what describes the field, as usernameView's does.
func (v noteView) describedBy(l msg.Lang) string {
	var ids []string
	if v.problem != "" {
		ids = append(ids, "note-error")
	}
	if v.hinted(l) {
		ids = append(ids, "note-hint")
	}
	return strings.Join(ids, " ")
}

// usernameProblem returns what a form says beside the username's field
// of inv, a refusal of a name, and whether it is one: for a name not of a
// username's form, the username's rules, as its hint words them; for a
// reserved one, that it is reserved; for one an account has, or had, that
// it is taken.
func usernameProblem(l msg.Lang, inv *app.InvalidError) (string, bool) {
	if inv.Field != app.FieldUsername {
		return "", false
	}
	switch inv.Reason {
	case app.Malformed:
		return msg.UsernameHint(l), true
	case app.NotAllowed:
		return msg.UsernameReserved(l), true
	case app.Taken:
		return msg.InvalidReason(l, app.Taken), true
	case app.Required, app.TooShort, app.TooLong, app.Wrong, app.Expired, app.Mismatch:
	}
	return "", false
}

// noteProblem returns what the sign-up form says beside the note's field
// of inv, a refusal of a note, and whether it is one: for a note too long,
// how long it may be, as its hint words it; for one left out, or of what
// is not text, the reason's own words.
func noteProblem(l msg.Lang, inv *app.InvalidError) (string, bool) {
	if inv.Field != app.FieldNote {
		return "", false
	}
	switch inv.Reason {
	case app.TooLong:
		return msg.NoteHint(l), true
	case app.Required, app.Malformed:
		return msg.InvalidReason(l, inv.Reason), true
	case app.TooShort, app.NotAllowed, app.Taken, app.Wrong, app.Expired, app.Mismatch:
	}
	return "", false
}

// invalidsIn returns every *app.InvalidError that err holds, through its joins
// and the errors that wrap several, as a sign-up's refusal of a name and
// a note together holds two.
func invalidsIn(err error) []*app.InvalidError {
	if j, ok := err.(interface{ Unwrap() []error }); ok {
		var out []*app.InvalidError
		for _, e := range j.Unwrap() {
			out = append(out, invalidsIn(e)...)
		}
		return out
	}
	if inv, ok := errors.AsType[*app.InvalidError](err); ok {
		return []*app.InvalidError{inv}
	}
	return nil
}

// signupView is what the sign-up page shows: the form of the sign-up mode
// it is shown in, and each field as it was typed, with what was wrong.
type signupView struct {
	mode     account.SignupMode
	username usernameView
	note     noteView
}

// signupPage serves the sign-up page, as the site's sign-up mode is now.
func (s *Site) signupPage(w http.ResponseWriter, r *http.Request) {
	set, err := s.settings.Get(r.Context())
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.showSignup(w, r, http.StatusOK, signupView{mode: site.SignUpOpen(s.mode, set.Signup)})
}

// showSignup answers with status and the sign-up page that v describes.
func (s *Site) showSignup(w http.ResponseWriter, r *http.Request, status int, v signupView) {
	l := msg.English
	s.render(w, r, status, msg.SignupTitle(l), signupContent(l, v))
}

// signupPost answers the sign-up page's form: the username and the note,
// each trimmed of the space around it, the note's line breaks sent as CR
// LF read as LF, go to app.Signups.Begin, with this
// browser's session, if any, and the browser and system the request came
// from. The account made, the browser gets its session's cookie in place
// of any it had, and goes to set up how the account signs in. A name or a
// note refused gets the page again, saying so beside each field at fault,
// with each as it was typed; a sign-up that is closed, the page that says
// so, 403.
func (s *Site) signupPost(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, usernameField, noteField)
	if !ok {
		return
	}
	// A browser sends a textarea's line breaks as CR LF, which the field's
	// maxlength, and its hint, count as one character, as the note is.
	typed, note := form.Get(string(usernameField)), strings.ReplaceAll(form.Get(string(noteField)), "\r\n", "\n")
	prev, _ := SessionFrom(r.Context())
	c, err := s.signups.Begin(r.Context(), app.SignupForm{
		Username: strings.TrimSpace(typed), Note: strings.TrimSpace(note), Agent: auth.ReadAgent(r.UserAgent()),
		Session: prev,
	})
	if err == nil {
		replaceCookie(w.Header(), &c)
		redirectTo(w, enrolPath)
		return
	}
	l := msg.English
	if _, closed := errors.AsType[*app.ForbiddenError](err); closed {
		s.problem(w, r, http.StatusForbidden, msg.SignupTitle(l), msg.SignupClosed(l))
		return
	}
	v, ours := signupProblems(l, err)
	if !ours {
		s.WriteError(w, r, err)
		return
	}
	set, err := s.settings.Get(r.Context())
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	v.mode, v.username.value, v.note.value = site.SignUpOpen(s.mode, set.Signup), typed, note
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.showSignup(w, r, http.StatusOK, v)
}

// signupProblems returns the sign-up page that says each refusal err
// holds beside its field, and whether err holds any that the page answers
// itself: a name or a note refused.
func signupProblems(l msg.Lang, err error) (signupView, bool) {
	var v signupView
	ours := false
	for _, inv := range invalidsIn(err) {
		if p, ok := usernameProblem(l, inv); ok {
			v.username.problem, ours = p, true
		}
		if p, ok := noteProblem(l, inv); ok {
			v.note.problem, ours = p, true
		}
	}
	return v, ours
}

// invitePage serves an invite's page, which asks for a username, and
// changes nothing, so that a chat's preview of the link leaves it as it
// was. An invite that does not work gets the page that says so, 404.
func (s *Site) invitePage(w http.ResponseWriter, r *http.Request) {
	if s.mode == site.ModeSingle {
		// The site has one account, so no invite opens anything.
		s.deadInvite(w, r)
		return
	}
	tok, ok := linkToken(r)
	if !ok {
		s.deadInvite(w, r)
		return
	}
	_, err := s.invites.Check(r.Context(), tok)
	if _, dead := errors.AsType[*app.NotFoundError](err); dead {
		s.deadInvite(w, r)
		return
	}
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.showInvite(w, r, http.StatusOK, usernameView{})
}

// showInvite answers with status and an invite's page, its username's
// field as v says.
func (s *Site) showInvite(w http.ResponseWriter, r *http.Request, status int, v usernameView) {
	l := msg.English
	s.render(w, r, status, msg.InviteTitle(l), inviteContent(l, v, s.oidc.Name()))
}

// invitePost answers an invite's form: the username, trimmed of the space
// around it, goes to app.Signups.Begin with the invite, as signupPost's
// does, and the account made, the browser goes to set it up. A name
// refused gets the page again, saying so; an invite that does not work,
// the page that says so, 404.
func (s *Site) invitePost(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, usernameField, viaField)
	if !ok {
		return
	}
	tok, ok := linkToken(r)
	if !ok || s.mode == site.ModeSingle {
		s.deadInvite(w, r)
		return
	}
	if form.Get(string(viaField)) == viaProvider {
		// The invite's own form, which signs in with the provider: the
		// invite rides in the provider's flow, never in the page.
		s.startProvider(w, r, app.ProviderRequest{Purpose: app.PurposeSignIn, Invite: tok}, nextPage{})
		return
	}
	typed := form.Get(string(usernameField))
	prev, _ := SessionFrom(r.Context())
	c, err := s.signups.Begin(r.Context(), app.SignupForm{
		Username: strings.TrimSpace(typed), Invite: tok, Agent: auth.ReadAgent(r.UserAgent()), Session: prev,
	})
	if err == nil {
		replaceCookie(w.Header(), &c)
		redirectTo(w, enrolPath)
		return
	}
	if _, dead := errors.AsType[*app.NotFoundError](err); dead {
		s.deadInvite(w, r)
		return
	}
	l := msg.English
	v, ours := signupProblems(l, err)
	if !ours {
		s.WriteError(w, r, err)
		return
	}
	v.username.value = typed
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.showInvite(w, r, http.StatusOK, v.username)
}

// deadInvite answers with 404 and the page that says an invite does not
// work, and why it may not.
func (s *Site) deadInvite(w http.ResponseWriter, r *http.Request) {
	l := msg.English
	s.problem(w, r, http.StatusNotFound, msg.DeadLinkTitle(l), msg.InviteDead(l))
}
