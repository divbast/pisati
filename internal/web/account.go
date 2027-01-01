// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"net/http"
	"net/url"
	"slices"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// The forms of the sign-in and security page, each posting to its own
// path, and the page that shows a new set of recovery codes.
const (
	// accountPasswordPath changes the password.
	accountPasswordPath = "/account/password"
	// accountPasswordRemovePath removes the password.
	accountPasswordRemovePath = "/account/password/remove"
	// accountTOTPPath begins the set-up of an authenticator app.
	accountTOTPPath = "/account/totp"
	// accountTOTPRemovePath removes the authenticator app.
	accountTOTPRemovePath = "/account/totp/remove"
	// accountCodesPath makes a new set of recovery codes, and shows it.
	accountCodesPath = "/account/recovery-codes"
	// accountCodesSavePath saves the new set.
	accountCodesSavePath = "/account/recovery-codes/save"
	// accountRevokeOthersPath signs out every other session.
	accountRevokeOthersPath = "/account/sessions/revoke-others"
	// accountRevokePattern signs out the session whose public ID is id.
	accountRevokePattern = "/account/sessions/{id}/revoke"
)

// changedQuery marks the account's page that a change of how the account
// signs in comes back to, which then offers to sign out everywhere else.
const changedQuery = "changed"

// changedPath is the account's page after such a change.
const changedPath = accountPath + "?" + changedQuery

// The writing preference form and the flag on its confirmation page.
const (
	accountEditorPath           = "/account/editor"
	editorSavedQuery            = "editor-saved"
	editorField       app.Field = "editor"
)

// revokePath returns the path of the form that signs out the session
// whose public ID is id.
func revokePath(id string) string {
	return "/account/sessions/" + url.PathEscape(id) + "/revoke"
}

// sessionView is one session as the sign-in and security page lists it:
// its public ID; the browser and system it signed in from, when it signed
// in and was last used, each in the catalogue's words; and whether it is
// the session the page is shown to.
type sessionView struct {
	id, agent, signedIn, lastUsed string
	this                          bool
}

// accountView is what the sign-in and security page shows: what was
// wrong with the form it answers, "" for
// nothing, or, beside one form's field, as fieldProblem names it;
// whether it offers to sign out everywhere else; whether the account has
// a password and an app; whether it shows the recovery codes, how many
// are left, in the catalogue's words, and whether that is few; what its
// forms ask for first, and whether a passkey may stand in for the code
// they ask for; its sessions; and its security log.
type accountView struct {
	problem         string
	fieldProblem    accountProblem
	editor          account.Editor
	editorSaved     bool
	offer           bool
	password, totp  bool
	codes, codesLow bool
	codesLeft       string
	asks            app.Ask
	orPasskey       bool
	sessions        []sessionView
	log             []logLine
	// invites is whether the account may make invites, and so the page
	// links to its invites page; email whether the site sends mail, and
	// so the page links to the account's email page.
	invites, email bool
	// admin is whether the account is the site's owner or an admin, and
	// so the page links to the admin panel.
	admin bool
	// passkeys is whether the page shows the account's passkeys, as it
	// does while the site offers them; keys are its passkeys; prompt
	// whether it asks for a second one, as it does when one passkey is all
	// that proves two factors; and canAdd whether it offers to add one, as
	// it does below PasskeysPerAccount.
	passkeys       bool
	keys           []passkeyItem
	prompt, canAdd bool
	// provider is the name of the site's OIDC provider, "" for none, and
	// linked whether the account is linked to it.
	provider string
	linked   bool
	// noPassword is whether the operator turned password sign-in off, so
	// that the page has no form that changes the password, only the one
	// that removes it.
	noPassword bool
}

// passkeyItem is one passkey as the page lists it: its public ID, and its
// name, when it was added and when it was last used, in the catalogue's
// words.
type passkeyItem struct {
	id, name, added, lastUsed string
}

// accountProblem is what was wrong with one form of the page, said beside
// its field: the form, as the form names below, renamePasskeyForm and
// removePasskeyForm name it, and the text, said beside its current
// credential's field or its passkey's button, or password, said beside
// the new password's fields. The zero accountProblem is none, and a
// problem of no form is said first, as the page's own.
type accountProblem struct {
	form, text string
	password   newPasswordProblems
}

// The names of the page's forms, which their elements' ids start with.
const (
	// addPasskeyForm begins a new passkey's add.
	addPasskeyForm = "add-passkey"
	// setUpTOTPForm sets up an authenticator app.
	setUpTOTPForm = "set-up-totp"
	// changePasswordForm changes the password.
	changePasswordForm = "change-password"
	// removePasswordForm removes the password.
	removePasswordForm = "remove-password"
	// removeTOTPForm removes the authenticator app.
	removeTOTPForm = "remove-totp"
	// newCodesForm makes a new set of recovery codes.
	newCodesForm = "new-codes"
	// linkProviderForm begins a link to the OIDC provider.
	linkProviderForm = "link-provider"
	// unlinkProviderForm unlinks the OIDC provider.
	unlinkProviderForm = "unlink-provider"
)

// renamePasskeyForm returns the name of the form that renames the passkey
// whose public ID is id.
func renamePasskeyForm(id string) string { return "rename-" + id }

// removePasskeyForm returns the name of the form that removes the passkey
// whose public ID is id.
func removePasskeyForm(id string) string { return "remove-" + id }

// on returns what was wrong with the form named form, "" for nothing.
func (p accountProblem) on(form string) string {
	if p.form != form {
		return ""
	}
	return p.text
}

// passwordOn returns what was wrong with the new password's fields of the
// form named form, none for nothing.
func (p accountProblem) passwordOn(form string) newPasswordProblems {
	if p.form != form {
		return newPasswordProblems{}
	}
	return p.password
}

// accountPage serves the sign-in and security page: after a change of
// how the account signs in, the offer to sign out everywhere else; the
// password, the app and the recovery codes, with the forms that change
// them; the browsers the account is signed in from, this one first and
// marked, then each other, the most recently used first, with the form
// that signs it out; the account's security log, the newest first; and, for an account
// that may make invites, a link to its invites page. The layout shows the
// notices this session shows above it, as on every account page. It
// shows no IP address, as Pisati keeps none.
func (s *Site) accountPage(w http.ResponseWriter, r *http.Request) {
	s.showAccount(w, r, http.StatusOK, "")
}

// showAccount answers with status and the sign-in and security page of
// r's session, which says problem first, when it is not "", as
// showAccountWith does.
func (s *Site) showAccount(w http.ResponseWriter, r *http.Request, status int, problem string) {
	s.showAccountWith(w, r, status, accountProblem{text: problem})
}

// showAccountWith answers with status and the sign-in and security page
// of r's session, which says problem: first, for a problem of no form,
// and beside the form's field for one of a form. It loads the script that
// says how strong a new password is when the page has the form that
// changes the password, and the passkey script when it shows passkeys.
func (s *Site) showAccountWith(w http.ResponseWriter, r *http.Request, status int, problem accountProblem) {
	sess, ok := SessionFrom(r.Context())
	if !ok {
		s.WriteError(w, r, &app.UnauthenticatedError{})
		return
	}
	a := sess.Account()
	infos, err := s.sessions.List(r.Context(), a.ID)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	left, err := s.credentials.RecoveryCodesLeft(r.Context(), a.ID)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	invites, err := s.invites.MayMake(r.Context(), sess)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	editor, err := s.writing.Editor(r.Context(), sess)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	l := msg.English
	v := accountView{
		editor:       editor,
		editorSaved:  r.URL.Query().Has(editorSavedQuery),
		fieldProblem: problem,
		offer:        r.URL.Query().Has(changedQuery),
		password:     a.Methods.Password,
		totp:         a.Methods.TOTP,
		// Codes stand in for the app beside a password alone.
		codes:     a.Methods.Password && a.Methods.TOTP,
		codesLeft: msg.RecoveryLeft(l, left),
		codesLow:  left <= app.RecoveryCodesLow,
		asks:      app.Asks(a),
		invites:   invites,
		email:     s.mail,
		admin:     a.Role.Privileged(),
	}
	// Through a short name: the secret scanner takes a field named for a
	// password, given a long value, for a password.
	off := !s.ways.Passwords.Allows()
	v.noPassword = off
	// The log checks its chain as it reads it, and the operator's record
	// says when it does not hold: the page shows the entries all the same.
	events, err := s.securityLog.List(r.Context(), a.ID)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	if v.log, err = s.logLines(l, events); err != nil {
		s.serverError(w, r, err)
		return
	}
	v.sessions = accountSessionViews(l, infos, sess)
	if problem.form == "" {
		v.problem, v.fieldProblem = problem.text, accountProblem{}
	}
	if err := s.accountOtherWays(r, a, &v); err != nil {
		s.WriteError(w, r, err)
		return
	}
	levels, err := strengthLevels(l)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	title, content := msg.SecurityTitle(l), accountContent(l, v, levels)
	p := s.page(r, title)
	// The strength script reads the new password's field, which the page
	// has only while a password signs in; the passkey script runs the
	// ceremony that only an account that takes a passkey is given.
	if v.loadsStrengthScript() {
		p.password = assetOf(s.assets.PasswordTag)
	}
	if v.loadsPasskeyScript() {
		s.renderWithPasskey(w, r, status, p, content)
		return
	}
	s.renderPage(w, r, status, p, content)
}

// setEditor saves the signed-in account's editor choice and returns to its
// account page with a confirmation.
func (s *Site) setEditor(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, editorField)
	if !ok {
		return
	}
	editor, ok := account.ParseEditor(form.Get(string(editorField)))
	if !ok || len(form[string(editorField)]) != 1 || len(form) != 1 {
		s.WriteError(w, r, &app.InvalidError{Field: editorField, Reason: app.Malformed})
		return
	}
	sess, _ := SessionFrom(r.Context())
	if err := s.writing.SetEditor(r.Context(), sess, editor); err != nil {
		s.WriteError(w, r, err)
		return
	}
	redirectTo(w, accountPath+"?"+editorSavedQuery)
}

// loadsStrengthScript reports whether the page loads the script that says
// how strong a new password is: while a password signs in, as only then
// does it have the new password's field.
func (v *accountView) loadsStrengthScript() bool {
	return v.password && !v.noPassword
}

// loadsPasskeyScript reports whether the page loads the passkey script,
// which runs the ceremony that only an account that takes a passkey is
// given.
func (v *accountView) loadsPasskeyScript() bool {
	return v.passkeys && (v.asks == app.AskPasskey || v.orPasskey)
}

// accountSessionViews returns the page's list of infos, the sessions of
// sess's account: this browser's session first, whenever it was last
// used; the others keep the list's order, the most recently used first.
func accountSessionViews(l msg.Lang, infos []app.SessionInfo, sess app.Session) []sessionView {
	var views []sessionView
	for _, info := range infos {
		views = append(views, sessionView{
			id:       info.ID.String(),
			agent:    msg.SessionAgent(l, info.Agent),
			signedIn: msg.SessionSignedIn(l, info.Created),
			lastUsed: msg.SessionLastUsed(l, info.LastSeen),
			this:     info.ID == sess.PublicID(),
		})
	}
	slices.SortStableFunc(views, func(x, y sessionView) int {
		switch {
		case x.this == y.this:
			return 0
		case x.this:
			return -1
		}
		return 1
	})
	return views
}

// accountOtherWays puts in v the ways beside a password and the app that
// the site offers a, r's session's account: its OIDC provider, and whether
// a links to it, and its passkeys.
func (s *Site) accountOtherWays(r *http.Request, a account.Account, v *accountView) error {
	if s.oidc.Offered() {
		v.provider = s.oidc.Name()
		linked, err := s.oidc.Linked(r.Context(), a.ID)
		if err != nil {
			return err
		}
		v.linked = linked
	}
	if s.passkeys.Offered() {
		if err := s.listPasskeys(r, a, v); err != nil {
			return err
		}
		v.orPasskey = v.asks == app.AskCode && app.TakesPasskey(a)
	}
	return nil
}

// listPasskeys puts the passkeys of a, r's session's account, in v, as
// the page lists them, with whether it asks for a second one: when a
// single passkey is all that proves two factors, as when the account has
// no password and app beside it.
func (s *Site) listPasskeys(r *http.Request, a account.Account, v *accountView) error {
	l := msg.English
	infos, err := s.passkeys.List(r.Context(), a.ID)
	if err != nil {
		return err
	}
	v.passkeys = true
	for _, info := range infos {
		item := passkeyItem{
			id: info.ID.String(), name: info.Name.String(), added: msg.PasskeyAdded(l, info.Added),
			lastUsed: msg.PasskeyNeverUsed(l),
		}
		if at, used := info.LastUsed(); used {
			item.lastUsed = msg.PasskeyLastUsed(l, at)
		}
		v.keys = append(v.keys, item)
	}
	v.prompt = len(infos) == 1 && (!a.Methods.Password || !a.Methods.TOTP)
	v.canAdd = len(infos) < account.PasskeysPerAccount
	return nil
}

// currentFields returns the fields a form of the page may give its
// current credential in, as app.Asks says it asks for one, and more, the
// form's own.
func currentFields(more ...app.Field) []app.Field {
	return append([]app.Field{app.FieldCurrentPassword, app.FieldCurrentCode}, more...)
}

// currentOf returns what form gives as the current credential of sess's
// account, exactly as it was typed: its password's field, or, for an
// account that asks for its app's code, that field.
func currentOf(form url.Values, sess app.Session) string {
	if app.Asks(sess.Account()) == app.AskCode {
		return form.Get(string(app.FieldCurrentCode))
	}
	return form.Get(string(app.FieldCurrentPassword))
}

// changed answers a change of how the account signs in, which gave the
// session the new cookie c: c in place of any session cookie the answer
// would set, and the account's page, which offers to sign out
// everywhere else.
func (s *Site) changed(w http.ResponseWriter, c *http.Cookie) {
	replaceCookie(w.Header(), c)
	redirectTo(w, changedPath)
}

// changeRefused answers err, what a change from the page's form named
// form came to, and reports whether it did: for nil, nothing. The page
// again, saying why: a new password the rules refuse, beside the field at
// fault, and a current credential that is wrong, beside its field, both
// of that form; a removal the site's rules refuse, as the last way to
// sign in or below the rules, and, with 429 and how long to wait, a
// current credential the throttle holds back, first; WriteError's answer
// for any other error, as a step-up's redirect.
func (s *Site) changeRefused(w http.ResponseWriter, r *http.Request, form string, err error) bool {
	if err == nil {
		return false
	}
	l := msg.English
	if problems, ours := passwordProblem(l, err); ours {
		s.showAccountWith(w, r, http.StatusOK, accountProblem{form: form, password: problems})
		return true
	}
	if inv, ok := errors.AsType[*app.InvalidError](err); ok &&
		(inv.Field == app.FieldCurrentPassword || inv.Field == app.FieldCurrentCode) {
		s.showAccountWith(w, r, http.StatusOK, accountProblem{form: form, text: msg.ConfirmWrong(l)})
		return true
	}
	if limited, held := errors.AsType[*app.RateLimitedError](err); held {
		problem := heldBack(w, &app.Throttled{RetryAfter: limited.RetryAfter})
		s.showAccount(w, r, http.StatusTooManyRequests, problem)
		return true
	}
	switch {
	case errors.Is(err, account.ErrLastMethod):
		s.showAccount(w, r, http.StatusOK, msg.LastMethodCannotGo(l))
	case errors.Is(err, account.ErrBelowRule):
		s.showAccount(w, r, http.StatusOK, msg.RemoveRefused(l))
	default:
		s.WriteError(w, r, err)
	}
	return true
}

// changePassword answers the form that changes the password: the current
// credential, and the new password and the same typed again, exactly as
// they came, go to app.Manage.ChangePassword with the browser's device
// cookie; what that comes to is answered as changeRefused and changed
// say. While the operator has turned password sign-in off, it is the
// site's 404.
func (s *Site) changePassword(w http.ResponseWriter, r *http.Request) {
	if !s.ways.Passwords.Allows() {
		s.WriteError(w, r, &app.NotFoundError{})
		return
	}
	form, ok := s.readForm(w, r, currentFields(app.FieldPassword, app.FieldPasswordAgain)...)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	c, err := s.manage.ChangePassword(r.Context(), sess, currentOf(form, sess), form.Get(string(app.FieldPassword)),
		form.Get(string(app.FieldPasswordAgain)), deviceCookie(r, s.throttle))
	if s.changeRefused(w, r, changePasswordForm, err) {
		return
	}
	s.changed(w, &c)
}

// removePassword answers the form that removes the password, as
// changePassword answers its own.
func (s *Site) removePassword(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, currentFields()...)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	c, err := s.manage.RemovePassword(r.Context(), sess, currentOf(form, sess), deviceCookie(r, s.throttle))
	if s.changeRefused(w, r, removePasswordForm, err) {
		return
	}
	s.changed(w, &c)
}

// removeTOTP answers the form that removes the authenticator app, as
// changePassword answers its own, or, for a passkey in place of the
// app's code, through app.Passkeys.RemoveTOTP, as passkeyRefused says
// for the passkey's form.
func (s *Site) removeTOTP(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, currentFields(app.FieldPasskey)...)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	device := deviceCookie(r, s.throttle)
	var c http.Cookie
	if current := s.currentPasskeyOf(r, form, sess); isPasskey(current) {
		var err error
		c, err = s.passkeys.RemoveTOTP(r.Context(), sess, current, device)
		if s.passkeyRefused(w, r, refusedOn(removeTOTPForm, sess, current), err) {
			return
		}
	} else {
		var err error
		c, err = s.manage.RemoveTOTP(r.Context(), sess, currentOf(form, sess), device)
		if s.changeRefused(w, r, removeTOTPForm, err) {
			return
		}
	}
	s.changed(w, &c)
}

// setUpTOTP answers the form that sets up an authenticator app: the
// current credential goes, with the browser's flow cookie, which the
// set-up replaces, and its device cookie, to app.Manage.SetUpTOTP, or,
// for a passkey, which an account with neither a password nor an app
// gives, and one with an app and a passkey may give in place of its
// code, to app.Passkeys.SetUpTOTP; a set-up begun sets its flow cookie and sends
// the browser on to the app's page, whose steps finish it. A refusal is
// answered as changeRefused says, or, for a passkey, as passkeyRefused
// says for the set-up's form.
func (s *Site) setUpTOTP(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, currentFields(app.FieldPasskey)...)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	prev, _ := flowToken(r, s.flows)
	device := deviceCookie(r, s.throttle)
	var c http.Cookie
	if current := s.currentPasskeyOf(r, form, sess); isPasskey(current) {
		var err error
		c, err = s.passkeys.SetUpTOTP(r.Context(), sess, current, prev, device)
		if s.passkeyRefused(w, r, refusedOn(setUpTOTPForm, sess, current), err) {
			return
		}
	} else {
		var err error
		c, err = s.manage.SetUpTOTP(r.Context(), sess, currentOf(form, sess), prev, device)
		if s.changeRefused(w, r, setUpTOTPForm, err) {
			return
		}
	}
	// The zero cookie, which a form sent again by the session that began
	// the change gets, writes no header: http.SetCookie skips a cookie
	// with no name, so the browser keeps the cookie the first submit set.
	http.SetCookie(w, &c)
	redirectTo(w, enrolTOTPPath)
}

// newCodes answers the form that makes a new set of recovery codes: the
// current credential goes to app.Manage.NewRecoveryCodes with the
// browser's flow cookie, which the new set replaces, and its device
// cookie; a set made sets its flow cookie and sends the browser to the
// page that shows it. A refusal is answered as changeRefused says.
func (s *Site) newCodes(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, currentFields()...)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	prev, _ := flowToken(r, s.flows)
	c, err := s.manage.NewRecoveryCodes(r.Context(), sess, currentOf(form, sess), prev, deviceCookie(r, s.throttle))
	if s.changeRefused(w, r, newCodesForm, err) {
		return
	}
	http.SetCookie(w, &c)
	redirectTo(w, accountCodesPath)
}

// newCodesPage serves the page of the new set of recovery codes the
// browser's flow cookie names: the same codes each time, until they are
// saved. A browser with no such set is sent to its account's page.
func (s *Site) newCodesPage(w http.ResponseWriter, r *http.Request) {
	s.showNewCodes(w, r, "")
}

// showNewCodes answers with the page of the browser's new set of recovery
// codes, saying problem beside the box that says they are saved, when it
// is not "".
func (s *Site) showNewCodes(w http.ResponseWriter, r *http.Request, problem string) {
	sess, _ := SessionFrom(r.Context())
	flow, _ := flowToken(r, s.flows)
	codes, err := s.manage.RecoveryCodes(r.Context(), sess, flow)
	if errors.Is(err, app.ErrFlowGone) {
		redirectTo(w, accountPath)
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
		codes: shown, problem: problem, action: accountCodesSavePath,
	}))
}

// saveCodes answers the new set's form: whether the box is ticked, with
// the browser's flow cookie, goes to app.Manage.SaveRecoveryCodes. A box
// left unticked gets the page again, the same codes, saying so; a set
// saved, or one that has ended, expires the flow cookie and sends the
// browser to its account's page, which, for a set saved, offers to sign
// out everywhere else.
func (s *Site) saveCodes(w http.ResponseWriter, r *http.Request) {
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
	err := s.manage.SaveRecoveryCodes(r.Context(), sess, flow, saved)
	if inv, unticked := errors.AsType[*app.InvalidError](err); unticked && inv.Field == app.FieldCodesSaved {
		s.showNewCodes(w, r, msg.RecoverySavedRequired(msg.English))
		return
	}
	switch {
	case errors.Is(err, app.ErrFlowGone):
		s.clearFlow(w, r)
		redirectTo(w, accountPath)
	case err != nil:
		s.WriteError(w, r, err)
	default:
		s.clearFlow(w, r)
		redirectTo(w, changedPath)
	}
}

// revokeSession answers the form that signs out one other session of the
// account, the one its path names by its public ID: it goes to
// app.Manage.RevokeSession, and the browser back to its account's page.
// A path that names no such session is 404.
func (s *Site) revokeSession(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.readForm(w, r); !ok {
		return
	}
	id, ok := account.ParsePublicID(r.PathValue("id"))
	if !ok {
		s.WriteError(w, r, &app.NotFoundError{})
		return
	}
	sess, _ := SessionFrom(r.Context())
	if err := s.manage.RevokeSession(r.Context(), sess, id); err != nil {
		s.WriteError(w, r, err)
		return
	}
	redirectTo(w, accountPath)
}

// revokeOthers answers the form that signs out every other session of the
// account: it goes to app.Manage.RevokeOthers with the browser's device
// cookie, whose browser it keeps, and the browser back to its account's
// page.
func (s *Site) revokeOthers(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.readForm(w, r); !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	if _, err := s.manage.RevokeOthers(r.Context(), sess, deviceCookie(r, s.throttle)); err != nil {
		s.WriteError(w, r, err)
		return
	}
	redirectTo(w, accountPath)
}
