// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// The account's email page, and the route of the form that removes the
// address.
const (
	accountEmailPath       = "/account/email"
	accountEmailRemovePath = accountEmailPath + "/remove"
	// accountEmailDigestPath is where the form that turns the daily email
	// of an owner or an admin on or off posts.
	accountEmailDigestPath = accountEmailPath + "/digest"
)

// The queries the email page is sent back to after its forms: the same
// for every request for a new address, whoever holds it, and after a
// removal.
const (
	emailSentQuery    = "sent"
	emailRemovedQuery = "removed"
	emailDigestQuery  = "digest"
)

// digestField is the checkbox of the daily email's switch, and digestOn
// the value it sends when it is checked.
const (
	digestField app.Field = "digest"
	digestOn    string    = "on"
)

// The forms of the email page, which name its fields' ids.
const (
	emailChangeForm = "email-change"
	emailRemoveForm = "email-remove"
)

// emailView is what the email page shows: notice, what its last form came
// to, and problem, what was wrong with it as a whole, each "" for
// nothing; the account's address, current, and the one a change waits
// for, pending; what a change asks for, ask; the address field as it was
// typed, and what was wrong with it; and what was wrong with the second
// factor given to the change's form and to the removal's.
type emailView struct {
	notice, problem              string
	current, pending             string
	ask                          app.FactorAsk
	address, addressProblem      string
	factorProblem, removeProblem string
	// digest is the daily email's switch, shown to an owner or an admin.
	digest digestView
}

// digestView is the switch of the daily email: whether the page shows it,
// which only an owner or an admin gets, and whether it is on.
type digestView struct {
	shown, on bool
}

// changeLabel is the label of the change form's button: it adds an
// address to an account with none.
func (v emailView) changeLabel(l msg.Lang) string {
	if v.current == "" {
		return msg.EmailSave(l)
	}
	return msg.EmailChange(l)
}

// emailOf returns the email page of sess's account, as app.Addresses.Show
// gives it.
func (s *Site) emailOf(r *http.Request, sess app.Session) (emailView, error) {
	shown, err := s.addresses.Show(r.Context(), sess)
	if err != nil {
		return emailView{}, err
	}
	choice, shownTo, err := s.adminDigest.Choice(r.Context(), sess)
	if err != nil {
		return emailView{}, err
	}
	return emailView{
		current: shown.Current, pending: shown.Pending, ask: shown.Ask,
		digest: digestView{shown: shownTo, on: choice == app.DigestOn},
	}, nil
}

// emailPage serves the email page of the signed-in account, saying what
// its last form came to, as the query it was sent back with names. A
// pending account has none: 403.
func (s *Site) emailPage(w http.ResponseWriter, r *http.Request) {
	sess, _ := SessionFrom(r.Context())
	v, err := s.emailOf(r, sess)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	l := msg.English
	switch q := r.URL.Query(); {
	case q.Has(emailSentQuery):
		v.notice = msg.EmailSent(l)
	case q.Has(emailRemovedQuery):
		v.notice = msg.EmailRemoved(l)
	case q.Has(emailDigestQuery):
		v.notice = msg.EmailDigestSaved(l)
	}
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.showEmail(w, r, http.StatusOK, v)
}

// showEmail answers with status and the email page v describes, which
// loads the passkey script for an account that confirms with a passkey.
func (s *Site) showEmail(w http.ResponseWriter, r *http.Request, status int, v emailView) {
	l := msg.English
	s.renderWithPasskey(w, r, status, s.page(r, msg.EmailHeading(l)), emailContent(l, v))
}

// factorOf returns the second factor form gives for sess's account, as
// app.FactorAskOf says it asks for one: the code typed; the passkey the
// step-up ceremony of the browser's flow cookie gave, in the form's
// credential field; or nothing.
func (s *Site) factorOf(r *http.Request, form url.Values, sess app.Session) app.Current {
	switch app.FactorAskOf(sess.Account()) {
	case app.FactorCode:
		return &app.TypedCurrent{Value: form.Get(string(app.FieldCurrentCode))}
	case app.FactorPasskey:
		flow, _ := flowToken(r, s.flows)
		return &app.PasskeyCurrent{Flow: flow, Response: form.Get(string(app.FieldPasskey))}
	case app.FactorProvider:
	}
	return nil
}

// changeEmail answers the form that adds or changes the account's
// address: the address typed and the second factor go to
// app.Addresses.Change. Every request it takes, whoever holds the
// address, is sent back to the page with 303 See Other and the same
// query, which says a link may be on its way. An address of no form, a
// wrong factor, or a factor the throttle holds back, is the page again,
// saying so beside the field; too many requests today is the page again,
// saying so; a session that has not just stepped up is sent to confirm
// it is its user, as WriteError sends it.
func (s *Site) changeEmail(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, app.FieldEmail, app.FieldCurrentCode, app.FieldPasskey)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	typed := form.Get(string(app.FieldEmail))
	ans, err := s.addresses.Change(r.Context(), sess, app.ChangeForm{Address: typed, Current: s.factorOf(r, form, sess)},
		deviceCookie(r, s.throttle))
	l := msg.English
	if err != nil {
		posted := emailView{address: typed}
		status := emailProblem(w, l, err, &posted.addressProblem, &posted.factorProblem)
		if status == 0 {
			s.WriteError(w, r, err)
			return
		}
		//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
		s.emailAgain(w, r, status, sess, posted)
		return
	}
	switch ans.(type) {
	case *app.AddressSent, *app.AddressUnchanged:
		redirectTo(w, accountEmailPath+"?"+emailSentQuery)
	case *app.AddressTooMany:
		//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
		s.emailAgain(w, r, http.StatusOK, sess, emailView{address: typed, problem: msg.EmailTooMany(l)})
	default:
		s.serverError(w, r, fmt.Errorf("app.Addresses.Change gave %T, which web does not know, which is a bug in Pisati", ans))
	}
}

// removeEmail answers the form that removes the account's address, with
// the second factor, through app.Addresses.Remove, and sends the browser
// back to the page, which says it is removed. A wrong factor, or one the
// throttle holds back, is the page again, saying so beside the form.
func (s *Site) removeEmail(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, app.FieldCurrentCode, app.FieldPasskey)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	err := s.addresses.Remove(r.Context(), sess, s.factorOf(r, form, sess), deviceCookie(r, s.throttle))
	if err != nil {
		var posted emailView
		var none string
		status := emailProblem(w, msg.English, err, &none, &posted.removeProblem)
		if status == 0 {
			s.WriteError(w, r, err)
			return
		}
		//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
		s.emailAgain(w, r, status, sess, posted)
		return
	}
	redirectTo(w, accountEmailPath+"?"+emailRemovedQuery)
}

// emailProblem words err, the refusal of one of the email page's forms,
// beside the field it is about, and returns the status the page answers
// with: an address of no form in address, and a wrong factor in factor,
// 200; a factor the throttle holds back in factor too, in the sign-in's
// words for the wait, 429 with a Retry-After of its whole seconds. It
// returns 0 for any other err, which WriteError answers.
func emailProblem(w http.ResponseWriter, l msg.Lang, err error, address, factor *string) int {
	if inv, ok := errors.AsType[*app.InvalidError](err); ok && inv.Field == app.FieldEmail {
		*address = msg.EmailInvalid(l)
		return http.StatusOK
	}
	if inv, ok := errors.AsType[*app.InvalidError](err); ok && inv.Field == app.FieldCurrentCode {
		*factor = msg.EmailWrongCode(l)
		return http.StatusOK
	}
	if inv, ok := errors.AsType[*app.InvalidError](err); ok && inv.Field == app.FieldPasskey {
		*factor = msg.PasskeyFailed(l)
		return http.StatusOK
	}
	if held, ok := errors.AsType[*app.RateLimitedError](err); ok {
		seconds := held.RetryAfterSeconds()
		w.Header().Set("Retry-After", strconv.FormatInt(seconds, 10))
		*factor = msg.SignInTryLater(l, int(seconds))
		return http.StatusTooManyRequests
	}
	return 0
}

// emailAgain answers with status and the email page of sess's account,
// as emailOf gives it, its forms and problems as posted holds them.
func (s *Site) emailAgain(w http.ResponseWriter, r *http.Request, status int, sess app.Session, posted emailView) {
	v, err := s.emailOf(r, sess)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	v.problem, v.address, v.addressProblem = posted.problem, posted.address, posted.addressProblem
	v.factorProblem, v.removeProblem = posted.factorProblem, posted.removeProblem
	s.showEmail(w, r, status, v)
}

// setDigest answers the form of the daily email's switch: the account of
// the session, if it is the owner's or an admin's, has the email on when
// the box is checked and off when it is not, through
// app.AdminDigest.SetOn, and the browser goes back to the email page,
// which says it is saved. Any other value of the box is 400; any other
// account is 404, as for the panel's pages.
func (s *Site) setDigest(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, digestField)
	if !ok {
		return
	}
	to := app.DigestOff
	switch form.Get(string(digestField)) {
	case "":
	case digestOn:
		to = app.DigestOn
	default:
		s.WriteError(w, r, &app.InvalidError{Field: digestField, Reason: app.Malformed})
		return
	}
	sess, _ := SessionFrom(r.Context())
	if err := s.adminDigest.SetOn(r.Context(), sess, to); err != nil {
		s.WriteError(w, r, err)
		return
	}
	redirectTo(w, accountEmailPath+"?"+emailDigestQuery)
}
