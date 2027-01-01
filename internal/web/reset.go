// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// resetPath is the page that asks for a password reset link, and
// resetSentQuery the query of the page it sends every request to.
const (
	resetPath      = "/login/reset"
	resetSentQuery = "sent"
	// resetOptionsQuery is the query of the post to a reset link's own
	// path that asks for its passkey ceremony's options.
	resetOptionsQuery = "step=options"
)

// resetView is what the page that asks for a reset link shows: whether
// it is the page every request is sent to, which says a link may be on
// its way.
type resetView struct {
	sent bool
}

// resetFormView is what a reset link's page shows: the path its form
// posts to, the link's own without its query; the account's ask,
// the passkey's form for an account that gives a passkey, and what was
// wrong with the form it answers: the new password, beside its field, and
// the second factor, or a wait, beside the code's field or the button.
type resetFormView struct {
	action          string
	ask             app.FactorAsk
	passkey         passkeyView
	passwordProblem string
	factorProblem   string
}

// resetPage serves the page that asks for a reset link, or, with the
// query sent, the page every request is sent to, whatever it named.
func (s *Site) resetPage(w http.ResponseWriter, r *http.Request) {
	l := msg.English
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.render(w, r, http.StatusOK, msg.ResetTitle(l), resetContent(l, resetView{sent: r.URL.Query().Has(resetSentQuery)}))
}

// resetPost answers the request for a reset link, as app.Resets.Request
// does it: the same 303, to the same page, whatever the request named, so
// that the answer tells nothing of any account.
func (s *Site) resetPost(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, app.FieldUsername)
	if !ok {
		return
	}
	if err := s.resets.Request(r.Context(), form.Get(string(app.FieldUsername))); err != nil {
		s.WriteError(w, r, err)
		return
	}
	http.Redirect(w, r, resetPath+"?"+resetSentQuery, http.StatusSeeOther)
}

// resetLinkPage serves a reset link's page: the form that sets a new
// password, with the account's second factor. Showing it changes nothing,
// so that a mail client's preview, a prefetch or a scanner that follows
// the link leaves it working. A link that does not work, for whatever
// reason, or any link while the site sends no mail, gets the page that
// says so, 200.
func (s *Site) resetLinkPage(w http.ResponseWriter, r *http.Request) {
	v, ok, err := s.resets.Check(r.Context(), r.PathValue(tokenValue))
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	if !ok {
		s.linkGone(w, r)
		return
	}
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.showResetForm(w, r, http.StatusOK, resetFormView{ask: v.Ask})
}

// showResetForm answers with status and a reset link's page, as v says,
// for the link r asks for.
func (s *Site) showResetForm(w http.ResponseWriter, r *http.Request, status int, v resetFormView) {
	l := msg.English
	v.action = r.URL.Path
	if v.ask == app.FactorPasskey {
		v.passkey = passkeyView{
			id: "passkey-reset", action: r.URL.Path, options: r.URL.Path + "?" + resetOptionsQuery, ceremony: getPasskey,
			label: msg.ResetSave(l), problem: v.factorProblem,
		}
	}
	s.renderWithPasskey(w, r, status, s.page(r, msg.ResetFormTitle(l)), resetFormContent(l, v))
}

// resetLinkPost answers a post to a reset link: with the query
// step=options, its passkey ceremony's options, as
// app.Resets.PasskeyOptions gives them; otherwise the form's new password
// and second factor, as app.Resets.Finish takes them.
func (s *Site) resetLinkPost(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery == resetOptionsQuery {
		s.resetOptions(w, r)
		return
	}
	if r.URL.RawQuery != "" {
		s.WriteError(w, r, &app.NotFoundError{})
		return
	}
	form, ok := s.readForm(w, r, app.FieldPassword, app.FieldCurrentCode, app.FieldPasskey)
	if !ok {
		return
	}
	flow, _ := flowToken(r, s.flows)
	ans, err := s.resets.Finish(r.Context(), app.ResetForm{
		Token: r.PathValue(tokenValue), Password: form.Get(string(app.FieldPassword)),
		Code: form.Get(string(app.FieldCurrentCode)), Assertion: form.Get(string(app.FieldPasskey)), Flow: flow,
		Agent: auth.ReadAgent(r.UserAgent()), Device: deviceCookie(r, s.throttle),
	})
	l := msg.English
	if err != nil {
		s.resetRefused(w, r, err)
		return
	}
	switch a := ans.(type) {
	case *app.ResetDone:
		s.render(w, r, http.StatusOK, msg.ResetFormTitle(l), mailedLinkDone(msg.ResetFormTitle(l), msg.ResetDone(l)))
	case *app.ResetRetry:
		seconds := a.RetryAfterSeconds()
		w.Header().Set("Retry-After", strconv.FormatInt(seconds, 10))
		s.resetAgain(w, r, http.StatusTooManyRequests, resetFormView{factorProblem: msg.ResetTooMany(l, int(seconds))})
	case *app.ResetGone:
		s.linkGone(w, r)
	default:
		panic("web.Site.resetLinkPost was given an app.ResetAnswer it does not know, which is a bug in Pisati")
	}
}

// resetRefused answers err, a reset's form refused: a new password the
// rules refuse, beside its field, or a second factor that was not right,
// beside the code's field or the passkey's button, each 200 with the form
// again; any other err as WriteError answers it.
func (s *Site) resetRefused(w http.ResponseWriter, r *http.Request, err error) {
	l := msg.English
	if p, ok := passwordProblem(l, err); ok && p.first != "" {
		s.resetAgain(w, r, http.StatusOK, resetFormView{passwordProblem: p.first})
		return
	}
	if inv, ok := errors.AsType[*app.InvalidError](err); ok && (inv.Field == app.FieldCurrentCode || inv.Field == app.FieldPasskey) {
		s.resetAgain(w, r, http.StatusOK, resetFormView{factorProblem: msg.ResetWrong(l)})
		return
	}
	s.WriteError(w, r, err)
}

// resetAgain answers with status and the link's page again, saying what v
// says was wrong, for the account the link is still for; or the page that
// says the link no longer works.
func (s *Site) resetAgain(w http.ResponseWriter, r *http.Request, status int, v resetFormView) {
	link, ok, err := s.resets.Check(r.Context(), r.PathValue(tokenValue))
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	if !ok {
		s.linkGone(w, r)
		return
	}
	v.ask = link.Ask
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.showResetForm(w, r, status, v)
}

// resetOptions answers the options of a reset link's passkey ceremony,
// setting its flow cookie: 404 for a link that does not work, or is for
// an account that gives a code.
func (s *Site) resetOptions(w http.ResponseWriter, r *http.Request) {
	prev, _ := flowToken(r, s.flows)
	opts, c, err := s.resets.PasskeyOptions(r.Context(), r.PathValue(tokenValue), prev, auth.ReadAgent(r.UserAgent()))
	if s.optionsGone(w, r, err) {
		return
	}
	writeOptions(w, opts, &c)
}
