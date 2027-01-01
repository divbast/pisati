// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"fmt"
	"net/http"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// confirmView is what the page where a visitor confirms it is them shows:
// the next its form carries, "" for none; what was wrong with the
// attempt it answers, "" for nothing: wrong, that the password and code
// do not match, said in their form, or problem, anything else, as a wait,
// said first; whether it has the form of a
// password and an app's code, as an account with both signs in; and
// whether it offers one of the account's passkeys, with the passkey's
// form, which says beside its button what was wrong with the passkey.
type confirmView struct {
	next, problem string
	wrong         string
	form          bool
	passkeys      bool
	passkey       passkeyView
	// provider is the name of the site's OIDC provider, whose step-up the
	// page offers an account linked to it: "" for none.
	provider string
}

// confirmViewOf returns the confirm page of sess, carrying next, which
// offers the account's passkey while the site offers passkeys and the
// account holds one, saying passkeyProblem beside it, when it is not "".
func (s *Site) confirmViewOf(sess app.Session, next, passkeyProblem string) confirmView {
	v := confirmView{next: next, form: confirmable(sess) && s.ways.Passwords.Allows()}
	if s.passkeys.Offered() && sess.Account().Methods.Passkeys > 0 {
		v.passkeys, v.passkey = true, confirmPasskey(msg.English, next)
		v.passkey.problem = passkeyProblem
	}
	return v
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
		s.WriteError(w, r, &app.UnauthenticatedError{})
		return
	}
	if sess.Scope() != account.ScopeFull {
		redirectTo(w, enrolPath)
		return
	}
	s.showConfirm(w, r, http.StatusOK, s.confirmViewOf(sess, nextIn(r.URL.Query()).field(), ""))
}

// showConfirm answers with status and the confirm page that v describes,
// which loads the passkey script when it offers a passkey, and offers a
// step-up through the site's OIDC provider to an account linked to it.
func (s *Site) showConfirm(w http.ResponseWriter, r *http.Request, status int, v confirmView) {
	l := msg.English
	if sess, ok := SessionFrom(r.Context()); ok && s.oidc.Offered() {
		user, _ := sess.User()
		linked, err := s.oidc.Linked(r.Context(), user)
		if err != nil {
			s.WriteError(w, r, err)
			return
		}
		if linked {
			v.provider = s.oidc.Name()
		}
	}
	p := s.page(r, msg.ConfirmTitle(l))
	if v.passkeys {
		//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
		s.renderWithPasskey(w, r, status, p, confirmContent(l, v))
		return
	}
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.renderPage(w, r, status, p, confirmContent(l, v))
}

// confirmPost answers the confirm page's form: the password and the code,
// exactly as they were typed, go to app.StepUp.Password with the
// browser's device cookie. A wrong password and a wrong code get the page
// again, one answer for each, saying so; one the throttle holds back, the
// page again with 429, saying how long to wait; a step-up, the session's
// new cookie in place of the old, the device cookie, and the page next
// names, or the account's page. A session that may not step up is sent
// to /enrol. Each answer is counted, as a sign-in's steps are. While the
// operator has turned password sign-in off, it is the site's 404.
func (s *Site) confirmPost(w http.ResponseWriter, r *http.Request) {
	if !s.ways.Passwords.Allows() {
		s.WriteError(w, r, &app.NotFoundError{})
		return
	}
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
	again := s.confirmViewOf(sess, next.field(), "")
	switch res := res.(type) {
	case *app.SignedIn:
		replaceCookie(w.Header(), &res.Session)
		if res.Device.Name != "" {
			http.SetCookie(w, &res.Device)
		}
		redirectTo(w, next.done())
	case *app.WrongCredentials:
		again.wrong = msg.ConfirmWrong(l)
		s.showConfirm(w, r, http.StatusOK, again)
	case *app.Throttled:
		again.problem = heldBack(w, res)
		s.showConfirm(w, r, http.StatusTooManyRequests, again)
	case *app.SetUpInRecovery:
		again.wrong = msg.StepUpAfterRecovery(l, res.CountsFrom)
		s.showConfirm(w, r, http.StatusOK, again)
	case *app.AlreadyDone:
		// The same form sent twice: the first stepped the session up.
		redirectTo(w, next.done())
	case *app.NeedSecondFactor, *app.NeedPasskey, *app.WrongCode, *app.StartOver, *app.Continue,
		*app.Waiting, *app.SignInNext,
		*app.GoToProvider, *app.ProviderUnreachable, *app.ProviderFailed, *app.ProviderInUse, *app.ChooseUsername,
		*app.SignupRefused, *app.Linked:
		s.serverError(w, r, fmt.Errorf("app.StepUp.Password gave %T, which it never gives, which is a bug in Pisati", res))
	default:
		s.serverError(w, r, fmt.Errorf("app.StepUp.Password gave %T, which web does not know, which is a bug in Pisati",
			res))
	}
}
