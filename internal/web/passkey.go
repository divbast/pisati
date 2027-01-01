// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/a-h/templ"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// The passkey ceremonies' paths: each ceremony's options, which the
// passkey script asks for, and the form its response is posted with.
const (
	// signInPasskeyPath signs in with a passkey alone.
	signInPasskeyPath = "/login/passkey"
	// codePasskeyPath gives a passkey at a sign-in's second step.
	codePasskeyPath = "/login/code/passkey"
	// enrolPasskeyPath makes a passkey.
	enrolPasskeyPath = "/enrol/passkey"
	// confirmPasskeyPath steps up with a passkey, or proves one.
	confirmPasskeyPath = "/account/confirm/passkey"
	// optionsSuffix ends the path of each ceremony's options.
	optionsSuffix = "/options"
	// autofillOptionsPath is where the sign-in page's autofill asks for a
	// passkey sign-in's options, on every view of the page: the page's
	// limit judges it, not the sign-in's, which a person's own tries
	// spend.
	autofillOptionsPath = signInPasskeyPath + "/autofill-options"
	// accountPasskeysPath begins the add of a passkey from the sign-in and
	// security page.
	accountPasskeysPath = "/account/passkeys"
	// accountPasskeyNewPath is the page that runs that add's ceremony.
	accountPasskeyNewPath = "/account/passkeys/new"
	// The forms that rename and remove the passkey whose public ID is id.
	accountPasskeyRenamePattern = "/account/passkeys/{id}/rename"
	accountPasskeyRemovePattern = "/account/passkeys/{id}/remove"
)

// passkeyPath returns the path of the form that does what of the passkey
// whose public ID is id: rename or remove.
func passkeyPath(id, what string) string {
	return accountPasskeysPath + "/" + url.PathEscape(id) + "/" + what
}

// ceremony is what a passkey ceremony asks the browser for: an existing
// passkey, or a new one. The zero ceremony is none.
type ceremony uint8

const (
	// getPasskey asks for an existing passkey.
	getPasskey ceremony = iota + 1
	// createPasskey makes a new one.
	createPasskey
)

// String returns c as the passkey script reads it, in a form's
// data-passkey: get or create; "" for the zero ceremony.
func (c ceremony) String() string {
	switch c {
	case getPasskey:
		return "get"
	case createPasskey:
		return "create"
	}
	return ""
}

// passkeyView is the form of one passkey ceremony, as passkeyForm draws
// it: id, which names the form's elements on its page; where it posts its
// response, action, and asks for its options, options; its ceremony; its
// button's label, and the element that describes the button, if any; the
// next it carries, "" for none; whether it starts the browser's autofill;
// whether it has the field that names a new passkey, and what was wrong
// with the name, "" for nothing; whether it has the field of the
// account's current password, and what was wrong with it, "" for
// nothing; what was wrong with the ceremony it answers, "" for nothing;
// and whether the browser leaves the check of its fields to the server.
type passkeyView struct {
	id, action, options string
	ceremony            ceremony
	label, describedBy  string
	next                string
	autofill, named     bool
	nameProblem         string
	current             bool
	currentProblem      string
	problem             string
	noValidate          bool
}

// statusID returns the id of the paragraph beside the form's button that
// says what went wrong.
func (v passkeyView) statusID() string {
	return v.id + "-status"
}

// signInPasskey returns the form that signs in with a passkey alone,
// carrying next.
func signInPasskey(l msg.Lang, next string) passkeyView {
	return passkeyView{
		id: "passkey-sign-in", action: signInPasskeyPath, options: signInPasskeyPath + optionsSuffix,
		ceremony: getPasskey, label: msg.PasskeySignInButton(l), next: next,
	}
}

// confirmPasskey returns the form that steps a session up with one of its
// account's passkeys, or proves one, carrying next.
func confirmPasskey(l msg.Lang, next string) passkeyView {
	return passkeyView{
		id: "passkey-confirm", action: confirmPasskeyPath, options: confirmPasskeyPath + optionsSuffix,
		ceremony: getPasskey, label: msg.PasskeySignInButton(l), next: next,
	}
}

// makePasskey returns the form that makes a passkey, its button labelled
// label.
func makePasskey(label string) passkeyView {
	return passkeyView{
		id: "passkey-create", action: enrolPasskeyPath, options: enrolPasskeyPath + optionsSuffix, ceremony: createPasskey,
		label: label,
	}
}

// renderWithPasskey answers as render does, for a page with a passkey
// ceremony, which loads the passkey script beside the page's own when the
// site offers passkeys.
func (s *Site) renderWithPasskey(w http.ResponseWriter, r *http.Request, status int, p page, content templ.Component) {
	if s.passkeys.Offered() {
		p.passkey = assetOf(s.assets.PasskeyTag)
	}
	s.renderPage(w, r, status, p, content)
}

// writeOptions answers with opts, a ceremony's options, as JSON, setting
// c, the flow cookie of a new ceremony, when it has a name.
func writeOptions(w http.ResponseWriter, opts json.RawMessage, c *http.Cookie) {
	if c.Name != "" {
		http.SetCookie(w, c)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	//nolint:errcheck // a failed write means the client has gone, and nothing is left to answer it
	json.NewEncoder(w).Encode(opts)
}

// optionsGone answers err, a ceremony's options refused, and reports
// whether there was one: a ceremony whose flow has ended, as
// app.ErrFlowGone says, is 404, as is a page that is not there; any other
// error is WriteError's.
func (s *Site) optionsGone(w http.ResponseWriter, r *http.Request, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, app.ErrFlowGone):
		s.WriteError(w, r, &app.NotFoundError{})
	default:
		s.WriteError(w, r, err)
	}
	return true
}

// signInPasskeyOptions answers the options of a sign-in with a passkey
// alone, for the browser and system the request came from, replacing the
// browser's flow.
func (s *Site) signInPasskeyOptions(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.readForm(w, r); !ok {
		return
	}
	prev, _ := flowToken(r, s.flows)
	opts, c, err := s.passkeys.SignInOptions(r.Context(), prev, auth.ReadAgent(r.UserAgent()))
	if s.optionsGone(w, r, err) {
		return
	}
	writeOptions(w, opts, &c)
}

// credentialOf returns the credential field of form, the response the
// passkey script put there, as the use case reads it.
func credentialOf(form url.Values) *strings.Reader {
	return strings.NewReader(form.Get(string(app.FieldPasskey)))
}

// signInPasskey answers the response of a sign-in with a passkey alone, as
// app.Passkeys.SignInFinish says: a sign-in done, as finishSignIn answers
// it, to the page next names; a passkey refused, the sign-in page again,
// saying so; a ceremony that has ended, the page that says to start
// again; one done already, the next page. Each answer is counted, as a
// sign-in's steps are.
func (s *Site) signInPasskey(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, app.FieldPasskey, nextField)
	if !ok {
		return
	}
	next := nextIn(form)
	flow, _ := flowToken(r, s.flows)
	old, _ := SessionFrom(r.Context())
	res, err := s.passkeys.SignInFinish(r.Context(), app.PasskeyAttempt{
		Flow: flow, Response: credentialOf(form), Agent: auth.ReadAgent(r.UserAgent()),
		Device: deviceCookie(r, s.throttle), Session: old,
	})
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	if err := s.countSignIn(r, res); err != nil {
		s.serverError(w, r, err)
		return
	}
	l := msg.English
	switch res := res.(type) {
	case *app.SignedIn:
		s.finishSignIn(w, r, res, next)
	case *app.WrongCredentials:
		s.showSignIn(w, r, http.StatusOK, signInView{next: next.field(), passkeyProblem: msg.PasskeyFailed(l)})
	case *app.StartOver:
		s.showStartOver(w, r)
	case *app.AlreadyDone:
		s.clearFlow(w, r)
		redirectTo(w, next.done())
	case *app.NeedSecondFactor, *app.NeedPasskey, *app.WrongCode, *app.Throttled, *app.Continue, *app.Waiting,
		*app.SignInNext,
		*app.GoToProvider, *app.ProviderUnreachable, *app.ProviderFailed, *app.ProviderInUse, *app.ChooseUsername,
		*app.SignupRefused, *app.Linked,
		*app.SetUpInRecovery:
		s.serverError(w, r, fmt.Errorf("app.Passkeys.SignInFinish gave %T, which it never gives, which is a bug in Pisati",
			res))
	default:
		s.serverError(w, r, fmt.Errorf("app.Passkeys.SignInFinish gave %T, which web does not know, which is a bug in "+
			"Pisati", res))
	}
}

// codePasskeyOptions answers the options of a passkey given at the second
// step the browser's flow cookie names, which the step's flow keeps: 404
// for a step that has ended, or an account with no passkey.
func (s *Site) codePasskeyOptions(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.readForm(w, r); !ok {
		return
	}
	flow, _ := flowToken(r, s.flows)
	opts, err := s.passkeys.SecondStepOptions(r.Context(), flow)
	if s.optionsGone(w, r, err) {
		return
	}
	writeOptions(w, opts, &http.Cookie{})
}

// codePasskey answers the response of a passkey given at a sign-in's
// second step, as codePost answers a code: the right passkey ends the
// sign-in, and one that is not right is answered as a wrong code is,
// with the tries left.
func (s *Site) codePasskey(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, app.FieldPasskey, nextField)
	if !ok {
		return
	}
	next := nextIn(form)
	flow, _ := flowToken(r, s.flows)
	old, _ := SessionFrom(r.Context())
	res, err := s.passkeys.SecondStepFinish(r.Context(), app.PasskeyAttempt{
		Flow: flow, Response: credentialOf(form), Agent: auth.ReadAgent(r.UserAgent()),
		Device: deviceCookie(r, s.throttle), Session: old,
	})
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.answerCode(w, r, res, next, "app.Passkeys.SecondStepFinish")
}

// enrolPasskeyOptions answers the options of a ceremony that makes a
// passkey for the request's session, as app.Passkeys.AddOptions says,
// setting the flow cookie of a new ceremony.
func (s *Site) enrolPasskeyOptions(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.readForm(w, r); !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	prev, _ := flowToken(r, s.flows)
	opts, c, err := s.passkeys.AddOptions(r.Context(), sess, prev)
	if s.optionsGone(w, r, err) {
		return
	}
	writeOptions(w, opts, &c)
}

// enrolPasskey answers the response of a ceremony that made a passkey, as
// app.Passkeys.AddFinish says, with the name the form gave it, and the
// current password, where the form asks for it: a wrong one, the page
// again, saying so beside it, and one held back, the page with 429 and
// how long to wait; otherwise what a
// finished set-up comes to, as finishEnrol answers it; after a recovery,
// the page of the new recovery codes, which the passkey waits on; a name
// refused, or a passkey refused, the page the ceremony ran on again,
// saying so; and a ceremony that has ended, the page that says to start
// again.
func (s *Site) enrolPasskey(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, app.FieldPasskey, app.FieldPasskeyName, app.FieldCurrentPassword)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	flow, _ := flowToken(r, s.flows)
	res, err := s.passkeys.AddFinish(r.Context(), sess, app.NewPasskey{
		Flow: flow, Response: credentialOf(form), Name: form.Get(string(app.FieldPasskeyName)),
		Current: form.Get(string(app.FieldCurrentPassword)), Device: deviceCookie(r, s.throttle),
	})
	l := msg.English
	if inv, wrong := errors.AsType[*app.InvalidError](err); wrong && inv.Field == app.FieldCurrentPassword {
		s.showEnrolWith(w, r, http.StatusOK, enrolProblems{current: msg.ConfirmWrong(l)})
		return
	}
	if limited, held := errors.AsType[*app.RateLimitedError](err); held {
		problem := heldBack(w, &app.Throttled{RetryAfter: limited.RetryAfter})
		s.showEnrolWith(w, r, http.StatusTooManyRequests, enrolProblems{problem: problem})
		return
	}
	if inv, refused := errors.AsType[*app.InvalidError](err); refused && (inv.Field == app.FieldPasskeyName ||
		inv.Field == app.FieldPasskey && inv.Reason == app.Wrong) {
		v := passkeyView{problem: msg.PasskeyFailed(l)}
		if inv.Field == app.FieldPasskeyName {
			v = passkeyView{nameProblem: msg.InvalidReason(l, inv.Reason)}
		}
		if sess.Scope() == account.ScopeFull {
			//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
			s.showAddPasskey(w, r, v)
			return
		}
		s.showEnrolWith(w, r, http.StatusOK, enrolProblems{passkey: v.problem + v.nameProblem})
		return
	}
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	if s.enrolGone(w, r, err) {
		return
	}
	if _, codes := res.(*app.Continue); codes {
		redirectTo(w, enrolCodesPath)
		return
	}
	s.finishEnrol(w, r, res)
}

// confirmPasskeyOptions answers the options of a ceremony for one of the
// passkeys of the request's session's account, as
// app.Passkeys.StepUpOptions says, setting its flow cookie.
func (s *Site) confirmPasskeyOptions(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.readForm(w, r); !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	prev, _ := flowToken(r, s.flows)
	opts, c, err := s.passkeys.StepUpOptions(r.Context(), sess, prev)
	if s.optionsGone(w, r, err) {
		return
	}
	writeOptions(w, opts, &c)
}

// confirmPasskey answers the response of a step-up with a passkey, or of
// the proof a session that may only enrol gives with one, as
// app.Passkeys.StepUpFinish says: the session's new cookie in place of the
// old, the device cookie, and the page next names, or, for a proof, the
// account's page; a passkey refused, the page the ceremony ran on again,
// saying so; a ceremony that has ended, the page that says to start
// again; one done already, the next page. Each answer is counted, as a
// sign-in's steps are.
func (s *Site) confirmPasskey(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, app.FieldPasskey, nextField)
	if !ok {
		return
	}
	next := nextIn(form)
	sess, _ := SessionFrom(r.Context())
	flow, _ := flowToken(r, s.flows)
	res, err := s.passkeys.StepUpFinish(r.Context(), sess, app.PasskeyAttempt{
		Flow: flow, Response: credentialOf(form), Agent: auth.ReadAgent(r.UserAgent()),
		Device: deviceCookie(r, s.throttle), Session: sess,
	})
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	if err := s.countSignIn(r, res); err != nil {
		s.serverError(w, r, err)
		return
	}
	l := msg.English
	switch res := res.(type) {
	case *app.SignedIn:
		if sess.Scope() != account.ScopeFull {
			s.signedInAgain(w, r, res, accountPath)
			return
		}
		replaceCookie(w.Header(), &res.Session)
		if res.Device.Name != "" {
			http.SetCookie(w, &res.Device)
		}
		s.clearFlow(w, r)
		redirectTo(w, next.done())
	case *app.WrongCredentials:
		if sess.Scope() != account.ScopeFull {
			s.showEnrolWith(w, r, http.StatusOK, enrolProblems{passkey: msg.PasskeyFailed(l)})
			return
		}
		s.showConfirm(w, r, http.StatusOK, s.confirmViewOf(sess, next.field(), msg.PasskeyFailed(l)))
	case *app.StartOver:
		s.showStartOver(w, r)
	case *app.AlreadyDone:
		s.clearFlow(w, r)
		redirectTo(w, next.done())
	case *app.SetUpInRecovery:
		s.showConfirm(w, r, http.StatusOK, s.confirmViewOf(sess, next.field(), msg.StepUpAfterRecovery(l, res.CountsFrom)))
	case *app.NeedSecondFactor, *app.NeedPasskey, *app.WrongCode, *app.Throttled, *app.Continue, *app.Waiting,
		*app.SignInNext,
		*app.GoToProvider, *app.ProviderUnreachable, *app.ProviderFailed, *app.ProviderInUse, *app.ChooseUsername,
		*app.SignupRefused, *app.Linked:
		s.serverError(w, r, fmt.Errorf("app.Passkeys.StepUpFinish gave %T, which it never gives, which is a bug in Pisati",
			res))
	default:
		s.serverError(w, r, fmt.Errorf("app.Passkeys.StepUpFinish gave %T, which web does not know, which is a bug in "+
			"Pisati", res))
	}
}

// currentPasskeyOf returns what form gives as the current credential of
// sess's account, as app.Asks and app.TakesPasskey say it takes one: the
// passkey the step-up ceremony of the browser's flow cookie gave, in the
// form's credential field, for an account with neither a password nor an
// app, and for one that takes a passkey in place of its app's code, when
// the form gives one; else the password or the code, exactly as it was
// typed.
func (s *Site) currentPasskeyOf(r *http.Request, form url.Values, sess app.Session) app.Current {
	a := sess.Account()
	if app.Asks(a) == app.AskPasskey || app.TakesPasskey(a) && form.Get(string(app.FieldPasskey)) != "" {
		flow, _ := flowToken(r, s.flows)
		return &app.PasskeyCurrent{Flow: flow, Response: form.Get(string(app.FieldPasskey))}
	}
	return &app.TypedCurrent{Value: currentOf(form, sess)}
}

// isPasskey reports whether c, a current credential, is a passkey's.
func isPasskey(c app.Current) bool {
	switch c.(type) {
	case *app.PasskeyCurrent:
		return true
	case *app.TypedCurrent:
	}
	return false
}

// refusedOn returns the form of the page that a refusal of c, the
// current credential the form named form gave for sess's account, is said
// beside: a passkey given in place of the app's code, beside the passkey's
// own form, as passkeyAlternative names it; anything else, beside form.
func refusedOn(form string, sess app.Session, c app.Current) string {
	if isPasskey(c) && app.Asks(sess.Account()) != app.AskPasskey {
		return passkeyAlternative(form)
	}
	return form
}

// passkeyAlternative returns the name of the passkey's form beside the
// form named form, which a passkey goes through in place of the app's
// code.
func passkeyAlternative(form string) string {
	return form + "-passkey"
}

// addPasskey answers the sign-in and security page's form that begins
// the add of a passkey: the current credential goes to
// app.Passkeys.BeginAdd with the browser's flow cookie, which the add
// replaces, and its device cookie; an add begun sets its flow cookie and
// sends the browser on to the page that runs its ceremony. A refusal is
// answered as passkeyRefused says, for the add form.
func (s *Site) addPasskey(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, currentFields(app.FieldPasskey)...)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	prev, _ := flowToken(r, s.flows)
	current := s.currentPasskeyOf(r, form, sess)
	c, err := s.passkeys.BeginAdd(r.Context(), sess, current, prev, deviceCookie(r, s.throttle))
	if s.passkeyRefused(w, r, refusedOn(addPasskeyForm, sess, current), err) {
		return
	}
	// The zero cookie, which a form sent again by the session that began
	// the change gets, writes no header: http.SetCookie skips a cookie
	// with no name, so the browser keeps the cookie the first submit set.
	http.SetCookie(w, &c)
	redirectTo(w, accountPasskeyNewPath)
}

// addPasskeyPage serves the page that runs the ceremony of an add the
// browser's flow cookie names, begun on its session's sign-in and
// security page; any other browser is sent back to that page.
func (s *Site) addPasskeyPage(w http.ResponseWriter, r *http.Request) {
	sess, _ := SessionFrom(r.Context())
	flow, _ := flowToken(r, s.flows)
	adding, err := s.passkeys.Adding(r.Context(), sess, flow)
	if err != nil && !errors.Is(err, app.ErrPasskeysNeedDomain) {
		s.WriteError(w, r, err)
		return
	}
	if !adding {
		redirectTo(w, accountPath)
		return
	}
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.showAddPasskey(w, r, passkeyView{})
}

// showAddPasskey answers with the page that runs an add's ceremony, its
// form saying what was wrong as v does.
func (s *Site) showAddPasskey(w http.ResponseWriter, r *http.Request, v passkeyView) {
	l := msg.English
	form := makePasskey(msg.EnrolPasskeyButton(l))
	form.named, form.nameProblem, form.problem = true, v.nameProblem, v.problem
	s.renderWithPasskey(w, r, http.StatusOK, s.page(r, msg.AddPasskeyButton(l)), addPasskeyContent(l, form))
}

// renamePasskey answers the form that renames the passkey its path names
// by its public ID: the name goes to app.Passkeys.Rename, and the browser
// back to its account's page; a name refused gets the page again, saying
// why beside the passkey's name field. A path that names no passkey of
// the account is 404.
func (s *Site) renamePasskey(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, app.FieldPasskeyName)
	if !ok {
		return
	}
	id, ok := account.ParsePublicID(r.PathValue("id"))
	if !ok {
		s.WriteError(w, r, &app.NotFoundError{})
		return
	}
	sess, _ := SessionFrom(r.Context())
	err := s.passkeys.Rename(r.Context(), sess, id, form.Get(string(app.FieldPasskeyName)))
	if inv, refused := errors.AsType[*app.InvalidError](err); refused && inv.Field == app.FieldPasskeyName {
		s.showAccountWith(w, r, http.StatusOK, accountProblem{
			form: renamePasskeyForm(id.String()), text: msg.InvalidReason(msg.English, inv.Reason),
		})
		return
	}
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	redirectTo(w, accountPath)
}

// removePasskey answers the form that removes the passkey its path names
// by its public ID: the current credential goes to app.Passkeys.Remove
// with the browser's device cookie; a removal changes the session's
// cookie, as changed says. A refusal is answered as passkeyRefused says,
// for the passkey's remove form. A path that names no passkey of the
// account is 404.
func (s *Site) removePasskey(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, currentFields(app.FieldPasskey)...)
	if !ok {
		return
	}
	id, ok := account.ParsePublicID(r.PathValue("id"))
	if !ok {
		s.WriteError(w, r, &app.NotFoundError{})
		return
	}
	sess, _ := SessionFrom(r.Context())
	current := s.currentPasskeyOf(r, form, sess)
	c, err := s.passkeys.Remove(r.Context(), sess, id, current, deviceCookie(r, s.throttle))
	if s.passkeyRefused(w, r, refusedOn(removePasskeyForm(id.String()), sess, current), err) {
		return
	}
	s.changed(w, &c)
}

// passkeyRefused answers err, what a change of a passkey from the sign-in
// and security page came to, and reports whether it did: for nil,
// nothing. The page again, saying why beside the field of formID that
// was wrong: a current credential that is wrong, beside it; a passkey
// that did not prove the account, beside the form's button; and a
// removal the site's rules refuse, as the last way to sign in or below
// the rules, beside the form; with 429 and how long to wait, a current
// credential the throttle holds back; WriteError's answer for any other
// error, as a step-up's redirect.
func (s *Site) passkeyRefused(w http.ResponseWriter, r *http.Request, formID string, err error) bool {
	if err == nil {
		return false
	}
	l := msg.English
	problem := accountProblem{form: formID}
	if inv, ok := errors.AsType[*app.InvalidError](err); ok && (inv.Field == app.FieldCurrentPassword ||
		inv.Field == app.FieldCurrentCode) {
		problem.text = msg.ConfirmWrong(l)
	}
	if inv, ok := errors.AsType[*app.InvalidError](err); ok && inv.Field == app.FieldPasskey {
		problem.text = msg.PasskeyFailed(l)
	}
	if limited, held := errors.AsType[*app.RateLimitedError](err); held {
		problem.text = heldBack(w, &app.Throttled{RetryAfter: limited.RetryAfter})
		s.showAccountWith(w, r, http.StatusTooManyRequests, problem)
		return true
	}
	switch {
	case errors.Is(err, account.ErrLastMethod):
		problem.text = msg.LastMethodCannotGo(l)
	case errors.Is(err, account.ErrBelowRule):
		problem.text = msg.RemoveRefused(l)
	}
	if problem.text == "" {
		s.WriteError(w, r, err)
		return true
	}
	s.showAccountWith(w, r, http.StatusOK, problem)
	return true
}
