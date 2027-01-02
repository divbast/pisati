// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/a-h/templ"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/telemetry"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// The enrolment's pages beside enrolPath, its first.
const (
	// enrolPasswordPath takes the new password.
	enrolPasswordPath = "/enrol/password"
	// enrolTOTPPath sets up the authenticator app.
	enrolTOTPPath = "/enrol/totp"
	// enrolCodesPath shows the recovery codes, and finishes.
	enrolCodesPath = "/enrol/recovery-codes"
	// enrolProvePath takes the code a session proves its account's second
	// factor with.
	enrolProvePath = "/enrol/prove"
)

// codesSavedValue is what the box that says the codes are saved sends
// when it is ticked.
const codesSavedValue = "yes"

// enrolView is what the enrolment page shows: its heading and the
// sentence under it, if any; what was wrong with the form it answers, ""
// for nothing; and the ways it offers: the passkey's ceremony, which the
// passkey script runs, making one or, for a session that proves what its
// account holds, giving one, as passkeyForm says; a new password, under
// the heading passwordHeading when it has one; the link to set up an app;
// and the form that proves the app's code.
type enrolView struct {
	title, intro, problem string
	passkey, totp, prove  bool
	passkeyForm           passkeyView
	password              bool
	passwordHeading       string
	// passwordProblems and codeProblem are what was wrong with the new
	// password's fields and the proof's code, each said beside its field.
	passwordProblems newPasswordProblems
	codeProblem      string
}

// enrolProblems are what was wrong with the form the enrolment page
// answers: one of the page's own, as a wait, said first; the passkey's
// ceremony, said beside its button; and the new password's fields, the
// proof's code and the passkey's current password, each said beside its
// field.
type enrolProblems struct {
	problem, passkey string
	password         newPasswordProblems
	code, current    string
}

// newPasswordProblems are what was wrong with a new password's two
// fields, each said beside its field: first, the password, as one too
// short; again, the same typed again, as one that differs. The zero
// newPasswordProblems is nothing wrong.
type newPasswordProblems struct {
	first, again string
}

// enrolViewOf returns the enrolment page that v describes, in l: the
// heading and sentence of a session after a recovery, or of one that
// proves its app or its passkey, or the enrolment's own, with the
// sentence that says the page offers more than one way when it does; and
// each way v offers. A passkey is a proof of one of the account's own
// for a session that may only enrol, of an account that lacks nothing,
// and else the passkey the enrolment makes, as after a recovery.
func enrolViewOf(l msg.Lang, v app.EnrolView) enrolView {
	e := enrolView{title: msg.EnrolTitle(l), passkeyForm: makePasskey(msg.EnrolPasskeyButton(l))}
	proof := v.Scope == account.ScopeEnrol && v.Missing == account.MissingNothing
	if proof {
		e.passkeyForm = confirmPasskey(l, accountPath)
	}
	for _, c := range v.Offers {
		switch c {
		case app.ChoosePasskey:
			e.passkey = true
		case app.ChoosePasswordTOTP:
			e.password, e.passwordHeading = true, msg.EnrolPasswordChoice(l)
		case app.ChoosePassword:
			e.password = true
		case app.ChooseTOTP:
			e.totp = true
		case app.ChooseProve, app.ChooseCodeThenPasskey:
			e.prove = true
		}
	}
	switch {
	case v.Scope == account.ScopeRecover:
		e.title, e.intro = msg.RecoverTitle(l), msg.RecoverIntro(l)
	case slices.Contains(v.Offers, app.ChooseCodeThenPasskey):
		e.title, e.intro = msg.ProveTitle(l), msg.ProveThenPasskeyIntro(l)
	case e.prove:
		e.title, e.intro = msg.ProveTitle(l), msg.ProveIntro(l)
	case proof && e.passkey:
		e.title = msg.ProveTitle(l)
	case len(v.Offers) > 1:
		e.intro = msg.EnrolIntro(l)
	}
	return e
}

// offeredHere returns v with its passkey dropped from its offers when the
// site offers no passkeys, as one served at an IP address.
func (s *Site) offeredHere(v app.EnrolView) app.EnrolView {
	if s.passkeys.Offered() {
		return v
	}
	var kept []app.EnrolChoice
	for _, c := range v.Offers {
		if c != app.ChoosePasskey {
			kept = append(kept, c)
		}
	}
	v.Offers = kept
	return v
}

// enrolPage serves the enrolment page of the request's session, as
// app.Enrolment.View says: a full session has nothing to set up here,
// and is sent to its account's page.
func (s *Site) enrolPage(w http.ResponseWriter, r *http.Request) {
	s.showEnrol(w, r, http.StatusOK, "")
}

// showEnrol answers with status and the enrolment page of r's session,
// which says problem first, when it is not "", as showEnrolWith does.
func (s *Site) showEnrol(w http.ResponseWriter, r *http.Request, status int, problem string) {
	s.showEnrolWith(w, r, status, enrolProblems{problem: problem})
}

// showEnrolWith answers with status and the enrolment page of r's
// session, which says what problems holds: its own problem first, and the
// passkey's beside its button. A page with a password form loads the
// script that says how strong the password typed is, and one with a
// passkey's ceremony the passkey script.
func (s *Site) showEnrolWith(w http.ResponseWriter, r *http.Request, status int, problems enrolProblems) {
	sess, ok := SessionFrom(r.Context())
	if !ok {
		s.WriteError(w, r, &app.UnauthenticatedError{})
		return
	}
	v, err := s.enrolment.View(sess)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	if v.Scope == account.ScopeFull {
		redirectTo(w, accountPath)
		return
	}
	// Once the app's code has begun the passkey's add, the page runs its
	// ceremony.
	if slices.Contains(v.Offers, app.ChooseCodeThenPasskey) {
		flow, _ := flowToken(r, s.flows)
		adding, err := s.passkeys.Adding(r.Context(), sess, flow)
		if err != nil {
			s.WriteError(w, r, err)
			return
		}
		if adding {
			v = v.CodeGiven()
		}
	}
	l := msg.English
	e := enrolViewOf(l, s.offeredHere(v))
	e.problem, e.passkeyForm.problem = problems.problem, problems.passkey
	e.passwordProblems, e.codeProblem = problems.password, problems.code
	// A passkey made here asks for the current password where the app's
	// set-up does.
	if e.passkey && e.passkeyForm.ceremony == createPasskey {
		if e.passkeyForm.current, err = s.enrolment.AsksPassword(r.Context(), sess); err != nil {
			s.WriteError(w, r, err)
			return
		}
		e.passkeyForm.currentProblem = problems.current
	}
	levels, err := strengthLevels(l)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	title, content := e.title, enrolContent(l, e, levels)
	p := s.page(r, title)
	if e.password {
		p.password = assetOf(s.assets.PasswordTag)
	}
	if e.passkey {
		s.renderWithPasskey(w, r, status, p, content)
		return
	}
	s.renderPage(w, r, status, p, content)
}

// strengthLevels returns the words of each strength a new password's
// line may show, as the strength script reads them: data-strength-0 to
// data-strength-4, by zxcvbn's score.
func strengthLevels(l msg.Lang) (templ.Attributes, error) {
	levels := templ.Attributes{}
	for _, st := range msg.Strengths() {
		words, err := msg.PasswordStrength(l, st)
		if err != nil {
			return nil, err
		}
		levels[fmt.Sprintf("data-strength-%d", st)] = words
	}
	return levels, nil
}

// enrolPassword answers the new password's form: the password and the
// same typed again, exactly as they came, go to app.Enrolment.SetPassword.
// A password refused gets the enrolment page again, saying why, with
// both fields empty; one set sends the browser on to the authenticator
// app, or, for an account that keeps its app through a reset, back to
// the enrolment page, which then asks for the app's code.
func (s *Site) enrolPassword(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, app.FieldPassword, app.FieldPasswordAgain)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	before := sess.Account().Missing()
	res, err := s.enrolment.SetPassword(r.Context(), sess, form.Get(string(app.FieldPassword)),
		form.Get(string(app.FieldPasswordAgain)))
	if problems, ours := passwordProblem(msg.English, err); ours {
		s.showEnrolWith(w, r, http.StatusOK, enrolProblems{password: problems})
		return
	}
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	switch res := res.(type) {
	case *app.Continue:
		if before == account.MissingPassword {
			redirectTo(w, enrolPath)
			return
		}
		redirectTo(w, enrolTOTPPath)
	case *app.SignInNext:
		s.signInNext(w, r, res)
	case *app.SignedIn, *app.NeedSecondFactor, *app.NeedPasskey, *app.WrongCredentials, *app.WrongCode,
		*app.StartOver, *app.AlreadyDone, *app.Throttled, *app.Waiting,
		*app.GoToProvider, *app.ProviderUnreachable, *app.ProviderFailed, *app.ProviderInUse, *app.ChooseUsername,
		*app.SignupRefused, *app.Linked,
		*app.SetUpInRecovery:
		s.serverError(w, r, fmt.Errorf("app.Enrolment.SetPassword gave %T, which it never gives, which is a bug in "+
			"Pisati", res))
	default:
		s.serverError(w, r, fmt.Errorf("app.Enrolment.SetPassword gave %T, which web does not know, which is a bug in "+
			"Pisati", res))
	}
}

// passwordProblem returns what a page says of err, a new password
// refused, beside the field at fault, and true; false for any other
// error.
func passwordProblem(l msg.Lang, err error) (newPasswordProblems, bool) {
	inv, ok := errors.AsType[*app.InvalidError](err)
	if !ok {
		return newPasswordProblems{}, false
	}
	switch {
	case inv.Field == app.FieldPasswordAgain && inv.Reason == app.Mismatch:
		return newPasswordProblems{again: msg.PasswordsDiffer(l)}, true
	case inv.Field != app.FieldPassword:
		return newPasswordProblems{}, false
	case inv.Reason == app.TooShort:
		return newPasswordProblems{first: msg.PasswordTooShort(l)}, true
	case inv.Reason == app.TooLong:
		return newPasswordProblems{first: msg.PasswordTooLong(l)}, true
	case inv.Reason == app.NotAllowed:
		return newPasswordProblems{first: msg.PasswordContextWord(l)}, true
	}
	return newPasswordProblems{first: msg.InvalidReason(l, inv.Reason)}, true
}

// totpView is what the page that sets up an authenticator app shows: the
// QR code, the key as text, whether its form asks for the current
// password, and what was wrong with the form it answers, as totpProblems
// says.
type totpView struct {
	qr           templ.Component
	key, problem string
	asks         bool
	// currentProblem and codeProblem are what was wrong with the current
	// password and the code, each said beside its field.
	currentProblem, codeProblem string
}

// totpProblems are what was wrong with the form the page that sets up an
// authenticator app answers: page, said first, as a wait; current, the
// current password, and code, the code, each said beside its field. The
// zero totpProblems is nothing wrong.
type totpProblems struct {
	page, current, code string
}

// totpPage serves the page that sets up an authenticator app, for the
// set-up of the browser's flow cookie, or a new one, as
// app.Enrolment.StartTOTP says, whose flow cookie it sets. A session
// that sets up no app here is sent to the enrolment page.
func (s *Site) totpPage(w http.ResponseWriter, r *http.Request) {
	s.showTOTP(w, r, http.StatusOK, totpProblems{})
}

// showTOTP answers with status and the page that sets up an
// authenticator app, saying what problems holds. StartTOTP refuses while
// the browser's flow is a passkey's ceremony, which a link on another
// site must not end; a link of the site's own page, as Sec-Fetch-Site
// says, is its user's choice, and begins a set-up beside it.
func (s *Site) showTOTP(w http.ResponseWriter, r *http.Request, status int, problems totpProblems) {
	sess, _ := SessionFrom(r.Context())
	flow, _ := flowToken(r, s.flows)
	setup, c, err := s.enrolment.StartTOTP(r.Context(), sess, flow)
	if _, refused := errors.AsType[*app.ForbiddenError](err); refused && r.Header.Get("Sec-Fetch-Site") == "same-origin" {
		setup, c, err = s.enrolment.StartTOTP(r.Context(), sess, auth.Token{})
	}
	if _, refused := errors.AsType[*app.ForbiddenError](err); refused {
		redirectTo(w, enrolPath)
		return
	}
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	qr, err := qrSVG(msg.English, setup.URI())
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if c.Name != "" {
		http.SetCookie(w, &c)
	}
	l := msg.English
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.render(w, r, status, msg.TOTPTitle(l), totpContent(l, totpView{
		qr: qr, key: setup.Key(), problem: problems.page, asks: setup.AsksPassword(),
		currentProblem: problems.current, codeProblem: problems.code,
	}))
}

// totpPost answers the authenticator app's code: a code that reads as
// one goes to app.Enrolment.ConfirmTOTP with the browser's flow cookie,
// and, as the form of an account set up before asks for it, the current
// password, exactly as it was typed, with the browser's device cookie. A
// code of no TOTP code's form, or a wrong one, gets the page again,
// saying so; a wrong current password, the page saying the password or
// the code is wrong; one the throttle holds back, the page with 429,
// saying how long to wait; a set-up that has ended, or whose account has
// set up a second factor meanwhile, the page that says to start again;
// the right one sends the browser on to its recovery codes, or, for an
// account that gets none, finishes the set-up at once.
func (s *Site) totpPost(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, codeField, app.FieldCurrentPassword)
	if !ok {
		return
	}
	l := msg.English
	code, err := auth.ParseCode(form.Get(string(codeField)))
	if err != nil {
		s.showTOTP(w, r, http.StatusOK, totpProblems{code: msg.InvalidReason(l, app.Malformed)})
		return
	}
	sess, _ := SessionFrom(r.Context())
	flow, _ := flowToken(r, s.flows)
	err = s.enrolment.ConfirmTOTP(r.Context(), sess, flow, code, form.Get(string(app.FieldCurrentPassword)),
		deviceCookie(r, s.throttle))
	if inv, wrong := errors.AsType[*app.InvalidError](err); wrong && inv.Field == app.FieldCode {
		s.showTOTP(w, r, http.StatusOK, totpProblems{code: msg.TOTPWrong(l)})
		return
	}
	if inv, wrong := errors.AsType[*app.InvalidError](err); wrong && inv.Field == app.FieldCurrentPassword {
		s.showTOTP(w, r, http.StatusOK, totpProblems{current: msg.ConfirmWrong(l)})
		return
	}
	if limited, held := errors.AsType[*app.RateLimitedError](err); held {
		problem := heldBack(w, &app.Throttled{RetryAfter: limited.RetryAfter})
		s.showTOTP(w, r, http.StatusTooManyRequests, totpProblems{page: problem})
		return
	}
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	if s.enrolGone(w, r, err) {
		return
	}
	codes, err := s.enrolment.Codes(r.Context(), sess, flow)
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	if s.enrolGone(w, r, err) {
		return
	}
	if len(codes) > 0 {
		redirectTo(w, enrolCodesPath)
		return
	}
	// No codes, for an account that signs in with the provider: nothing
	// to save, so the set-up ends here.
	res, err := s.enrolment.Finish(r.Context(), sess, flow, app.CodesSavedNotTicked, deviceCookie(r, s.throttle))
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	if s.enrolGone(w, r, err) {
		return
	}
	s.finishEnrol(w, r, res)
}

// enrolGone answers err, an enrolment step's error, and reports whether
// it did: the page that says to start again for a set-up that has ended,
// as app.ErrFlowGone says, or one that cannot go on, an *app.ConflictError, as
// when another session of the account has set up its second factor
// meanwhile, expiring the flow cookie; WriteError's page for any other
// error; nothing for none.
func (s *Site) enrolGone(w http.ResponseWriter, r *http.Request, err error) bool {
	_, conflict := errors.AsType[*app.ConflictError](err)
	switch {
	case err == nil:
		return false
	case errors.Is(err, app.ErrFlowGone), conflict:
		l := msg.English
		s.clearFlow(w, r)
		s.render(w, r, http.StatusOK, msg.StartOverTitle(l), enrolStartOver(l))
	default:
		s.WriteError(w, r, err)
	}
	return true
}

// codesView is what the page of the recovery codes shows: each code in
// its display form, what was wrong with the form it answers, "" for
// nothing, and where its form posts.
type codesView struct {
	codes           []string
	problem, action string
}

// codesPage serves the page of the recovery codes of the browser's
// set-up, once a code has confirmed it: the same codes each time, until
// the user says they are saved. A browser with no such set-up is sent
// back: a full session to its account's page, any other to enrol.
func (s *Site) codesPage(w http.ResponseWriter, r *http.Request) {
	s.showCodes(w, r, "")
}

// showCodes answers with the page of the recovery codes, saying problem
// beside the box that says they are saved, when it is not "".
func (s *Site) showCodes(w http.ResponseWriter, r *http.Request, problem string) {
	sess, _ := SessionFrom(r.Context())
	flow, _ := flowToken(r, s.flows)
	codes, err := s.codesOf(r, sess, flow)
	_, conflict := errors.AsType[*app.ConflictError](err)
	if errors.Is(err, app.ErrFlowGone) || conflict || err == nil && len(codes) == 0 {
		if sess.Scope() == account.ScopeFull {
			redirectTo(w, accountPath)
			return
		}
		redirectTo(w, enrolPath)
		return
	}
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	shown := make([]string, 0, len(codes))
	for _, c := range codes {
		shown = append(shown, c.Reveal())
	}
	l := msg.English
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.render(w, r, http.StatusOK, msg.RecoveryTitle(l), codesContent(l, codesView{
		codes: shown, problem: problem, action: enrolCodesPath,
	}))
}

// codesPost answers the recovery codes' form: whether the box is ticked,
// with the browser's flow cookie and device cookie, goes to
// app.Enrolment.Finish. A box left unticked gets the page again, the
// same codes, saying so; a set-up that has ended, the page that says to
// start again; and a finish, what finishEnrol answers.
func (s *Site) codesPost(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, app.FieldCodesSaved)
	if !ok {
		return
	}
	saved := app.CodesSavedNotTicked
	if form.Get(string(app.FieldCodesSaved)) == codesSavedValue {
		saved = app.CodesSavedTicked
	}
	sess, _ := SessionFrom(r.Context())
	flow, _ := flowToken(r, s.flows)
	res, err := s.finishCodes(r, sess, flow, saved)
	if inv, unticked := errors.AsType[*app.InvalidError](err); unticked && inv.Field == app.FieldCodesSaved {
		s.showCodes(w, r, msg.RecoverySavedRequired(msg.English))
		return
	}
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	if s.enrolGone(w, r, err) {
		return
	}
	s.finishEnrol(w, r, res)
}

// codesOf returns the recovery codes the browser's set-up, flow, holds
// for sess: a passkey's made after a recovery, which waits on them, as
// app.Passkeys.Codes says, or an app's, as app.Enrolment.Codes says.
func (s *Site) codesOf(r *http.Request, sess app.Session, flow auth.Token) ([]auth.RecoveryCode, error) {
	passkey, err := s.passkeyFlow(r, flow)
	if err != nil {
		return nil, err
	}
	if passkey {
		return s.passkeys.Codes(r.Context(), sess, flow)
	}
	return s.enrolment.Codes(r.Context(), sess, flow)
}

// passkeyFlow reports whether flow names a passkey's ceremony that is
// live, as a passkey made after a recovery waits on its codes in: while
// the site offers passkeys.
func (s *Site) passkeyFlow(r *http.Request, flow auth.Token) (bool, error) {
	if !s.passkeys.Offered() {
		return false, nil
	}
	k, live, err := s.flows.LiveKind(r.Context(), flow)
	return live && k == app.FlowPasskey, err
}

// finishCodes ends the set-up flow names, once saved says its codes are
// saved: a passkey's made after a recovery, as app.Passkeys.FinishCodes
// says, when flow holds one, and else an app's, as app.Enrolment.Finish
// says.
func (s *Site) finishCodes(r *http.Request, sess app.Session, flow auth.Token, saved app.CodesSaved) (app.Result, error) {
	passkey, err := s.passkeyFlow(r, flow)
	if err != nil {
		return nil, err
	}
	if passkey {
		return s.passkeys.FinishCodes(r.Context(), sess, flow, saved, deviceCookie(r, s.throttle))
	}
	return s.enrolment.Finish(r.Context(), sess, flow, saved, deviceCookie(r, s.throttle))
}

// finishEnrol answers res, what a finished set-up comes to: the new
// session's cookie in place of the old, the device cookie, the flow
// cookie expired, and the account's page, which offers to sign out
// everywhere else when the set-up changed how a signed-in account signs
// in, as one a full session began on its sign-in and security page, or
// one after a recovery; for an applicant whose account waits, the
// session cookie expired and the page that says so; and for a finish
// sent twice, the account's page.
func (s *Site) finishEnrol(w http.ResponseWriter, r *http.Request, res app.Result) {
	switch res := res.(type) {
	case *app.SignedIn:
		done := accountPath
		if before, _ := SessionFrom(r.Context()); before.Scope() != account.ScopeEnrol {
			done = changedPath
		}
		s.signedInAgain(w, r, res, done)
	case *app.Waiting:
		replaceCookie(w.Header(), &res.Session)
		if res.Device.Name != "" {
			http.SetCookie(w, &res.Device)
		}
		s.clearFlow(w, r)
		l := msg.English
		// The session the request came with has ended: the page has none
		// to sign out.
		p := s.page(r, msg.WaitingTitle(l))
		p.signedIn = false
		s.renderPage(w, r, http.StatusOK, p, waitingContent(l))
	case *app.SignInNext:
		s.signInNext(w, r, res)
	case *app.AlreadyDone:
		s.clearFlow(w, r)
		redirectTo(w, accountPath)
	case *app.NeedSecondFactor, *app.NeedPasskey, *app.WrongCredentials, *app.WrongCode, *app.StartOver,
		*app.Throttled, *app.Continue,
		*app.GoToProvider, *app.ProviderUnreachable, *app.ProviderFailed, *app.ProviderInUse, *app.ChooseUsername,
		*app.SignupRefused, *app.Linked,
		*app.SetUpInRecovery:
		s.serverError(w, r, fmt.Errorf("app.Enrolment.Finish gave %T, which it never gives, which is a bug in Pisati",
			res))
	default:
		s.serverError(w, r, fmt.Errorf("app.Enrolment.Finish gave %T, which web does not know, which is a bug in Pisati",
			res))
	}
}

// signInNext answers next, an enrolment that a one-time link began, done:
// the session cookie expired in place of any the middleware set, the
// device cookie, the flow cookie expired, and the sign-in page, where the
// browser signs in with what it has just set up.
func (s *Site) signInNext(w http.ResponseWriter, r *http.Request, next *app.SignInNext) {
	replaceCookie(w.Header(), &next.Session)
	if next.Device.Name != "" {
		http.SetCookie(w, &next.Device)
	}
	s.clearFlow(w, r)
	redirectTo(w, signInPath)
}

// signedInAgain answers in, a session that has just proved more than it
// did, under a new ID: its cookie in place of the old, the device cookie,
// the flow cookie expired, and full, a page of the account, for a full
// session, or the enrolment page for one that must still set up a new
// second factor.
func (s *Site) signedInAgain(w http.ResponseWriter, r *http.Request, in *app.SignedIn, full string) {
	replaceCookie(w.Header(), &in.Session)
	if in.Device.Name != "" {
		http.SetCookie(w, &in.Device)
	}
	s.clearFlow(w, r)
	if in.Scope == account.ScopeFull {
		redirectTo(w, full)
		return
	}
	redirectTo(w, enrolPath)
}

// provePost answers the form that proves the second factor of an
// enrolling session's account: the code, read here as a TOTP code or a
// recovery code, goes to app.Enrolment.ProveTOTP with the browser's
// device cookie, and its flow cookie, whose set-up a proof ends. A code
// of neither form gets the enrolment page again,
// saying so, and counts no try; a wrong one, the page saying so; one the
// throttle holds back, the page with 429, saying how long to wait; the
// right one, what signedInAgain answers. Each answer to a code is
// counted, as a sign-in's steps are.
func (s *Site) provePost(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, codeField)
	if !ok {
		return
	}
	l := msg.English
	sess, _ := SessionFrom(r.Context())
	v, err := s.enrolment.View(sess)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	if slices.Contains(v.Offers, app.ChooseCodeThenPasskey) {
		s.codeThenPasskey(w, r, sess, form.Get(string(codeField)))
		return
	}
	code, ok := parseSecondCode(form.Get(string(codeField)))
	if !ok {
		s.showEnrolWith(w, r, http.StatusOK, enrolProblems{code: msg.InvalidReason(l, app.Malformed)})
		return
	}
	flow, _ := flowToken(r, s.flows)
	res, err := s.enrolment.ProveTOTP(r.Context(), sess, code, deviceCookie(r, s.throttle), flow)
	if inv, wrong := errors.AsType[*app.InvalidError](err); wrong && inv.Field == app.FieldCode {
		s.signIns.Count(r.Context(), telemetry.SignInWrong)
		s.showEnrolWith(w, r, http.StatusOK, enrolProblems{code: msg.InvalidReason(l, app.Wrong)})
		return
	}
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
		s.signedInAgain(w, r, res, accountPath)
	case *app.Throttled:
		problem := heldBack(w, res)
		s.showEnrol(w, r, http.StatusTooManyRequests, problem)
	case *app.AlreadyDone:
		// The same form sent twice: the first proved the code.
		redirectTo(w, accountPath)
	case *app.NeedSecondFactor, *app.NeedPasskey, *app.WrongCredentials, *app.WrongCode, *app.StartOver,
		*app.Continue, *app.Waiting, *app.SignInNext,
		*app.GoToProvider, *app.ProviderUnreachable, *app.ProviderFailed, *app.ProviderInUse, *app.ChooseUsername,
		*app.SignupRefused, *app.Linked,
		*app.SetUpInRecovery:
		s.serverError(w, r, fmt.Errorf("app.Enrolment.ProveTOTP gave %T, which it never gives, which is a bug in Pisati",
			res))
	default:
		s.serverError(w, r, fmt.Errorf("app.Enrolment.ProveTOTP gave %T, which web does not know, which is a bug in "+
			"Pisati", res))
	}
}

// codeThenPasskey answers the code that the enrolment page asks for
// before a passkey, as app.ChooseCodeThenPasskey says: typed, exactly as
// given, it goes to app.Passkeys.BeginAdd, which checks it as the sign-in
// and security page's current code is checked, with its throttle. The
// right one sets the cookie of the passkey's add and sends the browser
// back to the page, which then runs its ceremony; a wrong one gets the
// page again, saying so; one the throttle holds back, the page again with
// 429, saying how long to wait, as the sign-in's code step does. Each is counted as a step-up's answer is: right, as signed in;
// wrong; and held back.
func (s *Site) codeThenPasskey(w http.ResponseWriter, r *http.Request, sess app.Session, typed string) {
	l := msg.English
	prev, _ := flowToken(r, s.flows)
	c, err := s.passkeys.BeginAdd(r.Context(), sess, &app.TypedCurrent{Value: typed}, prev, deviceCookie(r, s.throttle))
	if inv, wrong := errors.AsType[*app.InvalidError](err); wrong && inv.Reason == app.Wrong {
		s.signIns.Count(r.Context(), telemetry.SignInWrong)
		s.showEnrolWith(w, r, http.StatusOK, enrolProblems{code: msg.InvalidReason(l, app.Wrong)})
		return
	}
	if limited, held := errors.AsType[*app.RateLimitedError](err); held {
		s.signIns.Count(r.Context(), telemetry.SignInThrottled)
		// As the sign-in's code step says how long to wait.
		s.showEnrolWith(w, r, http.StatusTooManyRequests,
			enrolProblems{code: heldBack(w, &app.Throttled{RetryAfter: limited.RetryAfter})})
		return
	}
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	s.signIns.Count(r.Context(), telemetry.SignInSignedIn)
	// The zero cookie, which a form sent again by the session that began
	// the change gets, writes no header: http.SetCookie skips a cookie
	// with no name, so the browser keeps the cookie the first submit set.
	http.SetCookie(w, &c)
	redirectTo(w, enrolPath)
}
