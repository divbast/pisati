// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"fmt"
	"net/http"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/web/msg"
)

// confirmView is what the page where a visitor confirms it is them shows:
// the next its form carries, "" for none; what was wrong with the
// attempt it answers, "" for nothing; and whether it has the form of a
// password and an app's code, as an account with both signs in.
type confirmView struct {
	next, problem string
	form          bool
}

// confirmable reports whether the confirm page offers sess's account its
// form: a password and an authenticator app's code.
func confirmable(sess app.Session) bool {
	m := sess.Account().Methods
	return m.Password && m.TOTP
}

// confirmPage serves the page where a signed-in visitor confirms it is
// them, whose form carries on the next its own query names. A session
// that may not do what its account's role allows is sent to set up what
// it lacks first, at /enrol: it has nothing to confirm.
func (s *Site) confirmPage(w http.ResponseWriter, r *http.Request) {
	sess, ok := SessionFrom(r.Context())
	if !ok {
		s.WriteError(w, r, &app.Unauthenticated{})
		return
	}
	if sess.Scope() != account.ScopeFull {
		redirectTo(w, enrolPath)
		return
	}
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.showConfirm(w, r, http.StatusOK, confirmView{next: nextIn(r.URL.Query()).field(), form: confirmable(sess)})
}

// showConfirm answers with status and the confirm page that v describes.
func (s *Site) showConfirm(w http.ResponseWriter, r *http.Request, status int, v confirmView) {
	l := msg.English
	s.render(w, r, status, msg.PageTitle(l, msg.ConfirmTitle(l)), confirmContent(l, v))
}

// confirmPost answers the confirm page's form: the password and the code,
// exactly as they were typed, go to app.StepUp.Password with the
// browser's device cookie. A wrong password and a wrong code get the page
// again, one answer for each, saying so; one the throttle holds back, the
// page again with 429, saying how long to wait; a step-up, the session's
// new cookie in place of the old, the device cookie, and the page next
// names, or the account's page. A session that may not step up is sent
// to /enrol. Each answer is counted, as a sign-in's steps are.
func (s *Site) confirmPost(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, passwordField, codeField, nextField)
	if !ok {
		return
	}
	next := nextIn(form)
	sess, _ := SessionFrom(r.Context())
	if sess.Scope() != account.ScopeFull {
		redirectTo(w, enrolPath)
		return
	}
	res, err := s.stepUp.Password(r.Context(), sess, form.Get(string(passwordField)), form.Get(string(codeField)),
		deviceCookie(r, s.throttle))
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	if err := s.countSignIn(r, res); err != nil {
		s.serverError(w, r, err)
		return
	}
	l := msg.English
	again := confirmView{next: next.field(), form: confirmable(sess)}
	switch res := res.(type) {
	case *app.SignedIn:
		replaceCookie(w.Header(), &res.Session)
		if res.Device.Name != "" {
			http.SetCookie(w, &res.Device)
		}
		redirectTo(w, next.done())
	case *app.WrongCredentials:
		again.problem = msg.ConfirmWrong(l)
		//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
		s.showConfirm(w, r, http.StatusOK, again)
	case *app.Throttled:
		again.problem = heldBack(w, res)
		//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
		s.showConfirm(w, r, http.StatusTooManyRequests, again)
	case *app.NeedSecondFactor, *app.NeedPasskey, *app.WrongCode, *app.StartOver, *app.AlreadyDone, *app.Continue,
		*app.Waiting, *app.SignInNext:
		s.serverError(w, r, fmt.Errorf("app.StepUp.Password gave %T, which it never gives, which is a bug in Pisati", res))
	default:
		s.serverError(w, r, fmt.Errorf("app.StepUp.Password gave %T, which web does not know, which is a bug in Pisati",
			res))
	}
}
