// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/auth"
	"github.com/divbast/pisati/internal/telemetry"
	"github.com/divbast/pisati/internal/web/msg"
)

// codePath is a sign-in's second step, where a code follows the password.
const codePath = "/login/code"

// The sign-in forms' own fields, beside nextField.
const (
	usernameField app.Field = "username"
	passwordField app.Field = "password"
	codeField     app.Field = "code"
)

// signInView is what the sign-in page shows: the username to fill its
// field with, as it was typed; the next its form carries, "" for none;
// what was wrong with the attempt it answers, "" for nothing; and whether
// it offers the sign-up page, as it does while anyone may sign up or
// apply.
type signInView struct {
	username, next, problem string
	signUp                  bool
}

// codeView is what a second step's page shows: the next its form
// carries, "" for none, and what was wrong with the code it answers, ""
// for nothing.
type codeView struct {
	next, problem string
}

// nextPage is the page a sign-in goes to once it is done, as the sign-in
// page carried it, through the second step too: a path that
// parseLocalPath takes. The zero nextPage carries none, and a sign-in
// done goes to the account's page.
type nextPage struct {
	path    localPath
	carried bool
}

// nextIn returns the next that v carries, in its next field: none when it
// has none, or one that parseLocalPath refuses.
func nextIn(v url.Values) nextPage {
	p, ok := parseLocalPath(v.Get(string(nextField)))
	return nextPage{path: p, carried: ok}
}

// field returns n as a form's next field holds it: "" for none.
func (n nextPage) field() string {
	if !n.carried {
		return ""
	}
	return n.path.String()
}

// done returns where a sign-in done sends the browser: n, or the
// account's page when n carries none.
func (n nextPage) done() string {
	if !n.carried {
		return accountPath
	}
	return locationOf(n.path)
}

// on returns path, a page of the sign-in, with n in its query, so that the
// page carries it on: path alone when n carries none.
func (n nextPage) on(path string) string {
	if !n.carried {
		return path
	}
	return path + "?" + url.Values{string(nextField): {n.path.String()}}.Encode()
}

// signInPage serves the sign-in page, whose form carries on the next its
// own query names.
func (s *Site) signInPage(w http.ResponseWriter, r *http.Request) {
	s.showSignIn(w, r, http.StatusOK, signInView{next: nextIn(r.URL.Query()).field()})
}

// showSignIn answers with status and the sign-in page that v describes,
// which offers the sign-up page while the site's sign-up mode, as it is
// now, lets anyone sign up or apply.
func (s *Site) showSignIn(w http.ResponseWriter, r *http.Request, status int, v signInView) {
	set, err := s.settings.Get(r.Context())
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	v.signUp = set.Signup != account.SignupClosed
	l := msg.English
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.render(w, r, status, msg.PageTitle(l, msg.SignInTitle(l)), signInForm(l, v))
}

// heldBack readies the answer to a sign-in's step that the throttle held
// back, for res's wait: a Retry-After of its whole seconds, and the text
// that says so, which the step's page shows with 429.
func heldBack(w http.ResponseWriter, res *app.Throttled) string {
	seconds := res.RetryAfterSeconds()
	w.Header().Set("Retry-After", strconv.FormatInt(seconds, 10))
	return msg.SignInTryLater(msg.English, int(seconds))
}

// signInPost answers the sign-in form: the username and the password, as
// they were typed, go to app.SignIn.Password, with the browser and system
// the request came from, the browser's device cookie, and its flow
// cookie, which a second step replaces. A wrong attempt gets the page
// again, saying so; one the throttle holds back, the page again with 429,
// saying how long to wait; a right password, the second step, the
// passkey's page, or the end of the sign-in, as Password says. Each answer
// that ends the step is counted by how it ended: a sign-in, a wrong
// attempt, or one held back.
func (s *Site) signInPost(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, usernameField, passwordField, nextField)
	if !ok {
		return
	}
	next := nextIn(form)
	flow, _ := flowToken(r, s.flows)
	device := deviceCookie(r, s.throttle)
	// The zero Session, for a request with none, ends nothing.
	old, _ := SessionFrom(r.Context())
	res, err := s.signIn.Password(r.Context(), app.PasswordAttempt{
		Username: form.Get(string(usernameField)),
		Password: form.Get(string(passwordField)),
		Agent:    auth.ReadAgent(r.UserAgent()),
		Device:   device,
		Flow:     flow,
		Session:  old,
	})
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	l := msg.English
	if err := s.countSignIn(r, res); err != nil {
		s.serverError(w, r, err)
		return
	}
	switch res := res.(type) {
	case *app.SignedIn:
		s.finishSignIn(w, r, res, next)
	case *app.NeedSecondFactor:
		http.SetCookie(w, &res.Flow)
		redirectTo(w, next.on(codePath))
	case *app.NeedPasskey:
		s.render(w, r, http.StatusOK, msg.PageTitle(l, msg.ProveTitle(l)), provePasskey(l))
	case *app.WrongCredentials:
		s.showSignIn(w, r, http.StatusOK, signInView{
			username: form.Get(string(usernameField)), next: next.field(), problem: msg.SignInWrong(l),
		})
	case *app.Throttled:
		problem := heldBack(w, res)
		s.showSignIn(w, r, http.StatusTooManyRequests, signInView{
			username: form.Get(string(usernameField)), next: next.field(), problem: problem,
		})
	case *app.WrongCode, *app.StartOver, *app.AlreadyDone, *app.Continue, *app.Waiting, *app.SignInNext:
		s.serverError(w, r, fmt.Errorf("app.SignIn.Password gave %T, which no password step gives, which is a bug "+
			"in Pisati", res))
	default:
		s.serverError(w, r, fmt.Errorf("app.SignIn.Password gave %T, which web does not know, which is a bug in "+
			"Pisati", res))
	}
}

// codePage serves a sign-in's second step, when the browser's flow cookie
// names one that is live and not yet done; its form carries on the next
// its own query names. Any other browser is sent to sign in, carrying
// that next.
func (s *Site) codePage(w http.ResponseWriter, r *http.Request) {
	next := nextIn(r.URL.Query())
	if tok, ok := flowToken(r, s.flows); ok {
		f, live, err := s.flows.Load(r.Context(), tok, app.FlowSecondStep)
		if err != nil {
			s.WriteError(w, r, err)
			return
		}
		if live && !f.Spent {
			//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
			s.showCode(w, r, codeView{next: next.field()})
			return
		}
	}
	redirectTo(w, next.on(signInPath))
}

// showCode answers with the second step's page that v describes, with
// 200.
func (s *Site) showCode(w http.ResponseWriter, r *http.Request, v codeView) {
	s.showCodeWith(w, r, http.StatusOK, v)
}

// showCodeWith answers with status and the second step's page that v
// describes.
func (s *Site) showCodeWith(w http.ResponseWriter, r *http.Request, status int, v codeView) {
	l := msg.English
	s.render(w, r, status, msg.PageTitle(l, msg.SecondStepTitle(l)), codeForm(l, v))
}

// codePost answers the second step's form. The step comes first: with no
// live one, whatever was posted as its code, the page says to start again.
// Then the code, read here as a TOTP code or a recovery code, goes to
// app.SignIn.SecondFactor with the browser's flow cookie and device
// cookie. A code of neither form gets the page again, saying so, and
// counts no try; a wrong one, the page again with the tries left; one the
// throttle holds back, the page again with 429, saying how long to wait,
// the step kept; a step that has ended, the page that says to start
// again; a step done already, the next page; and the right code, the end
// of the sign-in, as SecondFactor says. Every answer that ends the step
// expires the flow cookie. Each answer to a code is counted by how it
// ended, as signInPost's are, and so is each start-again page; a code of
// neither form is no attempt, and is not.
func (s *Site) codePost(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, codeField, nextField)
	if !ok {
		return
	}
	next := nextIn(form)
	l := msg.English
	flow, _ := flowToken(r, s.flows)
	f, live, err := s.flows.Load(r.Context(), flow, app.FlowSecondStep)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	code, ok := parseSecondCode(form.Get(string(codeField)))
	switch {
	case !live, !ok && f.Spent:
		s.signIns.Count(r.Context(), telemetry.SignInStartOver)
		s.showStartOver(w, r)
		return
	case !ok:
		//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
		s.showCode(w, r, codeView{next: next.field(), problem: msg.InvalidReason(l, app.Malformed)})
		return
	}
	old, _ := SessionFrom(r.Context())
	device := deviceCookie(r, s.throttle)
	res, err := s.signIn.SecondFactor(r.Context(), app.CodeAttempt{
		Code: code, Flow: flow, Device: device, Agent: auth.ReadAgent(r.UserAgent()), Session: old,
	})
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	if err := s.countSignIn(r, res); err != nil {
		s.serverError(w, r, err)
		return
	}
	switch res := res.(type) {
	case *app.SignedIn:
		s.finishSignIn(w, r, res, next)
	case *app.WrongCode:
		//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
		s.showCode(w, r, codeView{next: next.field(), problem: msg.SecondStepWrong(l, res.Left)})
	case *app.StartOver:
		s.showStartOver(w, r)
	case *app.AlreadyDone:
		s.clearFlow(w, r)
		redirectTo(w, next.done())
	case *app.Throttled:
		problem := heldBack(w, res)
		//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
		s.showCodeWith(w, r, http.StatusTooManyRequests, codeView{next: next.field(), problem: problem})
	case *app.NeedSecondFactor, *app.NeedPasskey, *app.WrongCredentials, *app.Continue, *app.Waiting, *app.SignInNext:
		s.serverError(w, r, fmt.Errorf("app.SignIn.SecondFactor gave %T, which no second step gives, which is a bug "+
			"in Pisati", res))
	default:
		s.serverError(w, r, fmt.Errorf("app.SignIn.SecondFactor gave %T, which web does not know, which is a bug in "+
			"Pisati", res))
	}
}

// countSignIn counts res, the answer to the sign-in step r asked for, by
// how it ended: a sign-in, a wrong password or code, the last try's wrong
// code included, a step held back, or a step that had ended. A step that
// goes on, to a second step or a passkey, and a step done already are
// counted nowhere: their sign-in ends elsewhere. A variant it does not
// know is a bug, and an error, counted nowhere.
func (s *Site) countSignIn(r *http.Request, res app.Result) error {
	var o telemetry.SignInOutcome
	switch res := res.(type) {
	case *app.SignedIn:
		o = telemetry.SignInSignedIn
	case *app.WrongCredentials, *app.WrongCode:
		o = telemetry.SignInWrong
	case *app.Throttled:
		o = telemetry.SignInThrottled
	case *app.StartOver:
		o = telemetry.SignInStartOver
		if res.TriesRanOut() {
			o = telemetry.SignInWrong
		}
	case *app.NeedSecondFactor, *app.NeedPasskey, *app.AlreadyDone, *app.Continue, *app.Waiting, *app.SignInNext:
		return nil
	default:
		return fmt.Errorf("a sign-in's step gave %T, which web does not know, which is a bug in Pisati", res)
	}
	s.signIns.Count(r.Context(), o)
	return nil
}

// parseSecondCode reads s, the code field as it was typed, once, here at
// the edge: as a TOTP code when auth.ParseCode takes it, else as a
// recovery code when auth.ParseRecoveryCode takes it, else as no code,
// false. The two never overlap: a TOTP code is 6 digits once its spaces
// are dropped, and a recovery code 24 characters.
func parseSecondCode(s string) (app.SecondCode, bool) {
	if c, err := auth.ParseCode(s); err == nil {
		return &app.TOTPCode{Code: c}, true
	}
	if c, err := auth.ParseRecoveryCode(s); err == nil {
		return &app.RecoveryCode{Code: c}, true
	}
	return nil, false
}

// showStartOver answers a step that has ended with the page that says to
// start again, and expires the flow cookie.
func (s *Site) showStartOver(w http.ResponseWriter, r *http.Request) {
	l := msg.English
	s.clearFlow(w, r)
	s.render(w, r, http.StatusOK, msg.PageTitle(l, msg.StartOverTitle(l)), startOver(l))
}

// finishSignIn answers a sign-in done, whose transaction has ended the
// session the request came with: it sets the new session's cookie in
// place of any session cookie the answer would set, so that the browser
// holds the new one alone; sets the device cookie, when the sign-in gives
// one; expires the flow cookie, when the request came with one; and sends
// the browser to next.
func (s *Site) finishSignIn(w http.ResponseWriter, r *http.Request, in *app.SignedIn, next nextPage) {
	replaceCookie(w.Header(), &in.Session)
	if in.Device.Name != "" {
		http.SetCookie(w, &in.Device)
	}
	s.clearFlow(w, r)
	redirectTo(w, next.done())
}

// clearFlow expires the browser's flow cookie, when the request came with
// one.
func (s *Site) clearFlow(w http.ResponseWriter, r *http.Request) {
	if _, err := r.Cookie(s.flows.CookieName()); err != nil {
		return
	}
	expired := s.flows.Clear()
	http.SetCookie(w, &expired)
}
