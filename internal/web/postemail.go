// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// A post's email page, and where its forms post: the one that marks the
// post not to be emailed, and the one that sends the writer a test.
const (
	postEmailPattern     = "/posts/{post}/email"
	postEmailSkipPattern = "/posts/{post}/email/skip"
	postEmailTestPattern = "/posts/{post}/email/test"
)

// postEmailTestedQuery is the query of the page after a test was sent,
// which says so: a reload of it sends no other.
const postEmailTestedQuery = "tested"

// skipField is the form's box that stops the post being emailed: sent as
// skip when ticked, and absent when not.
const skipField app.Field = "skip"

// skipOn is the value a ticked box sends.
const skipOn = "on"

// postEmailHref returns the address of the email page of the post id, with
// rest after it: "" for the page, "/skip" or "/test" for a form.
func postEmailHref(id account.PublicID, rest string) string {
	return "/posts/" + id.String() + "/email" + rest
}

// postEmailView is what a post's email page shows: the post's ID; its
// title; the line that says where its newsletter stands; whether the box
// that stops it is offered, and ticked; whether the writer may send a test
// or is told to add an address; and the line that answers a test, or
// refuses it, "" for neither.
type postEmailView struct {
	id       account.PublicID
	title    string
	state    string
	skipOpen bool
	skip     bool
	canTest  bool
	tested   string
	refused  string
}

// dropLine returns the line that says why a newsletter was not sent, or
// not to everyone: reason's, with dropped, how many subscribers it left
// out, for the reason that counts them. It is "" for no reason.
func dropLine(l msg.Lang, reason mail.DropReason, dropped int) string {
	switch reason {
	case mail.DropMailOff:
		return msg.DropMailOff(l)
	case mail.DropSiteOff:
		return msg.DropSiteOff(l)
	case mail.DropBlogOff:
		return msg.DropBlogOff(l)
	case mail.DropNotPublic:
		return msg.DropNotPublic(l)
	case mail.DropWriterOff:
		return msg.DropWriterOff(l)
	case mail.DropSkipped:
		return msg.DropSkipped(l)
	case mail.DropRelayFailing:
		return msg.DropRelayFailing(l)
	case mail.DropNoSMTPUTF8:
		return msg.DropNoSMTPUTF8(l, dropped)
	}
	return ""
}

// stateLine returns the line that says where the newsletter of the post v
// describes stands, or an error for a state this page has no line for.
func stateLine(l msg.Lang, v app.PostEmailView) (string, error) {
	switch v.State {
	case app.PostEmailNotYet:
		return msg.PostEmailNotYet(l), nil
	case app.PostEmailNever:
		return msg.PostEmailNever(l), nil
	case app.PostEmailWaiting:
		return msg.PostEmailWaiting(l, msg.DateTime(l, v.At)), nil
	case app.PostEmailSending:
		return msg.PostEmailSending(l, v.Sent, v.Total), nil
	case app.PostEmailSent:
		return msg.PostEmailSent(l, v.Sent), nil
	case app.PostEmailPartly:
		return msg.PostEmailPartly(l, v.Sent, v.Total, dropLine(l, v.Reason, v.Dropped)), nil
	case app.PostEmailDropped:
		return msg.PostEmailNot(l, dropLine(l, v.Reason, v.Dropped)), nil
	}
	return "", errors.New("a post's newsletter is in a state the email page has no line for, which is a bug in Pisati")
}

// postEmailPage serves the email page of the post the path names, the
// account's own, which says that a test is on its way after one was sent.
func (s *Site) postEmailPage(w http.ResponseWriter, r *http.Request) {
	s.showPostEmail(w, r, http.StatusOK, func(v *postEmailView, pv app.PostEmailView) {
		if pv.CanTest && r.URL.Query().Has(postEmailTestedQuery) {
			v.tested = msg.PostEmailTestSent(msg.English, pv.Address)
		}
	})
}

// showPostEmail answers with status and the email page of the post the
// path names, read afresh, as change, which is given what was read, changes
// it: the site's 404 page for a page, a post of another account, none, and
// a site that sends no mail.
func (s *Site) showPostEmail(w http.ResponseWriter, r *http.Request, status int,
	change func(*postEmailView, app.PostEmailView),
) {
	id, ok := s.postOf(w, r)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	pv, err := s.postEmail.Show(r.Context(), sess, id)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	l := msg.English
	state, err := stateLine(l, pv)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	v := postEmailView{
		id: id, title: pv.Title, state: state, skipOpen: pv.State.SkipOpen(), skip: pv.Skip, canTest: pv.CanTest,
	}
	if v.title == "" {
		v.title = msg.Untitled(l)
	}
	change(&v, pv)
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.render(w, r, status, msg.PostEmailTitle(l, v.title), postEmailContent(l, v))
}

// saveSkip answers the form that marks a post not to be emailed, or takes
// the mark back: it goes to app.PostEmail.SetSkip, and the answer is 303 to
// the page. A form whose box says anything but on is the site's 400 page.
func (s *Site) saveSkip(w http.ResponseWriter, r *http.Request) {
	id, ok := s.postOf(w, r)
	if !ok {
		return
	}
	form, ok := s.readForm(w, r, skipField)
	if !ok {
		return
	}
	if form.Has(string(skipField)) && form.Get(string(skipField)) != skipOn {
		s.WriteError(w, r, &app.InvalidError{Field: skipField, Reason: app.Malformed})
		return
	}
	sess, _ := SessionFrom(r.Context())
	choice := app.EmailSent
	if form.Has(string(skipField)) {
		choice = app.EmailSkipped
	}
	if err := s.postEmail.SetSkip(r.Context(), sess, id, choice); err != nil {
		s.WriteError(w, r, err)
		return
	}
	redirectTo(w, postEmailHref(id, ""))
}

// sendTest answers the form that sends the writer a test of the post's
// newsletter, through app.PostEmail.Test: 303 to the page, which says where
// it is on its way. A writer with no address gets the page at once, which
// tells them to add one, and so does one past the limit, with 429 and
// Retry-After: posting those again sends nothing. A post with nothing saved to send is the site's 409 page.
func (s *Site) sendTest(w http.ResponseWriter, r *http.Request) {
	id, ok := s.postOf(w, r)
	if !ok {
		return
	}
	if _, ok := s.readForm(w, r); !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	err := s.postEmail.Test(r.Context(), sess, id)
	switch {
	case err == nil:
		redirectTo(w, postEmailHref(id, "")+"?"+postEmailTestedQuery)
		return
	case isRefusal(err, app.FieldEmail, app.Required):
		s.showPostEmail(w, r, http.StatusOK, func(*postEmailView, app.PostEmailView) {})
		return
	}
	if limited, held := errors.AsType[*app.RateLimitedError](err); held {
		w.Header().Set("Retry-After", strconv.FormatInt(limited.RetryAfterSeconds(), 10))
		s.showPostEmail(w, r, http.StatusTooManyRequests, func(v *postEmailView, _ app.PostEmailView) {
			v.refused = msg.PostEmailTestTooMany(msg.English)
		})
		return
	}
	s.WriteError(w, r, err)
}

// isRefusal reports whether err is an *app.InvalidError of field with reason.
func isRefusal(err error, field app.Field, reason app.Reason) bool {
	inv, ok := errors.AsType[*app.InvalidError](err)
	return ok && inv.Field == field && inv.Reason == reason
}
