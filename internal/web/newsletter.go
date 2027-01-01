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

// The addresses of a blog's newsletter page, whose form saves its
// settings, and of the link that confirms a blog's reply-to address.
const (
	newsletterPattern = "/blogs/{blog}/newsletter"
)

// newsletterOnField is the form's box that turns the newsletter on: sent
// as newsletterOn when ticked, and absent when not.
const newsletterOnField app.Field = "newsletter-on"

// newsletterOn is the value a ticked box sends.
const newsletterOn = "on"

// newsletterFields returns the newsletter form's fields, which readForm
// may name as malformed.
func newsletterFields() []app.Field {
	return []app.Field{
		newsletterOnField, app.FieldNewsletterFormat, app.FieldNewsletterLength, app.FieldHold, app.FieldPostal,
		app.FieldReplyTo,
	}
}

// newsletterValues are the form's fields as the page shows them.
type newsletterValues struct {
	on                                    bool
	format, length, hold, postal, replyTo string
}

// newsletterView is what the newsletter page shows: the form's values,
// what was wrong with each field, whether the page answers a save, and its
// lines of text: the count, why the blog is paused, that the site is for
// members only, and that the reply-to address waits to be confirmed; each
// "" for none.
type newsletterView struct {
	id       account.PublicID
	values   newsletterValues
	problems map[app.Field]string
	saved    bool
	count    string
	paused   string
	members  string
	pending  string
	// subscribers is the address of the blog's subscribers page, linked
	// under the count.
	subscribers string
	// suspended is whether the blog is suspended, whose page has no button
	// that saves.
	suspended bool
}

// problem returns what was wrong with the field f, "" for nothing.
func (v newsletterView) problem(f app.Field) string { return v.problems[f] }

// newsletterValuesOf returns the form as the page shows it for v.
func newsletterValuesOf(v app.NewsletterView) newsletterValues {
	reply := v.ReplyTo
	if reply == "" {
		reply = v.ReplyToPending
	}
	return newsletterValues{
		on: v.Settings.On, format: v.Settings.Format.String(), length: v.Settings.Length.String(),
		hold: strconv.Itoa(v.Settings.Hold.Minutes()), postal: v.Settings.Postal.String(), replyTo: reply,
	}
}

// pausedLine returns the line that says why a blog's subscriptions are
// paused, or an error for a writer whose account is not active, who could
// not have signed in to see it.
func pausedLine(l msg.Lang, r mail.PauseReason) (string, error) {
	switch r {
	case mail.PausedSite:
		return msg.NewsletterPausedSite(l), nil
	case mail.PausedVisibility:
		return msg.NewsletterPausedVisibility(l), nil
	case mail.PausedOff:
		return msg.NewsletterPausedOff(l), nil
	case mail.PausedWriter:
		return "", errors.New("a blog's newsletter page was shown to a writer whose account is not active, which is a bug in Pisati")
	case mail.PausedSuspended:
		return msg.BlogSuspended(l), nil
	}
	return "", errors.New("a blog's newsletter is paused for a reason that is none, which is a bug in Pisati")
}

// newsletterPage serves the newsletter settings of the blog the path
// names, the account's own.
func (s *Site) newsletterPage(w http.ResponseWriter, r *http.Request) {
	s.showNewsletter(w, r, func(*newsletterView) {})
}

// showNewsletter answers with the newsletter page of the blog the path
// names, read afresh, as change changes it: the site's 404 page for a blog
// of another account, for none, and for a site that sends no mail.
func (s *Site) showNewsletter(w http.ResponseWriter, r *http.Request, change func(*newsletterView)) {
	id, ok := s.blogOf(w, r)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	nv, err := s.news.Show(r.Context(), sess, id)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	l := msg.English
	v := newsletterView{
		id: id, values: newsletterValuesOf(nv), count: msg.NewsletterCount(l, nv.Count),
		subscribers: subscribersHref(id, account.PublicID{}), suspended: nv.Suspended,
	}
	if nv.Paused {
		if v.paused, err = pausedLine(l, nv.PauseReason); err != nil {
			s.WriteError(w, r, err)
			return
		}
	}
	if nv.MembersOnly {
		v.members = msg.NewsletterMembersOnly(l)
	}
	if nv.ReplyToPending != "" {
		v.pending = msg.NewsletterReplyToPending(l, nv.ReplyToPending)
	}
	change(&v)
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.render(w, r, http.StatusOK, msg.NewsletterHeading(l), newsletterContent(l, v))
}

// saveNewsletter answers the newsletter form: every field goes to
// app.Newsletter.Save with the session. Saved, the page shows the settings
// again, saying so. Refused, it shows the form as it was sent, with each
// refusal beside its field. A refusal the page has no words for, as of a
// choice no page offers, is the site's 400 page.
func (s *Site) saveNewsletter(w http.ResponseWriter, r *http.Request) {
	id, ok := s.blogOf(w, r)
	if !ok {
		return
	}
	form, ok := s.readForm(w, r, newsletterFields()...)
	if !ok {
		return
	}
	if form.Has(string(newsletterOnField)) && form.Get(string(newsletterOnField)) != newsletterOn {
		s.WriteError(w, r, &app.InvalidError{Field: newsletterOnField, Reason: app.Malformed})
		return
	}
	get := func(f app.Field) string { return form.Get(string(f)) }
	values := newsletterValues{
		on: form.Has(string(newsletterOnField)), format: get(app.FieldNewsletterFormat),
		length: get(app.FieldNewsletterLength), hold: get(app.FieldHold), postal: get(app.FieldPostal),
		replyTo: get(app.FieldReplyTo),
	}
	sess, _ := SessionFrom(r.Context())
	err := s.news.Save(r.Context(), sess, id, app.NewsletterForm{
		On: values.on, Format: values.format, Length: values.length, Hold: values.hold, Postal: values.postal,
		ReplyTo: values.replyTo,
	})
	if err == nil {
		s.showNewsletter(w, r, func(v *newsletterView) { v.saved = true })
		return
	}
	problems, ok := s.newsletterProblems(w, r, err)
	if !ok {
		return
	}
	s.showNewsletter(w, r, func(v *newsletterView) { v.values, v.problems = values, problems })
}

// newsletterProblems returns what the page says beside each field err
// refuses, an error Save returns, or false once it has answered: as
// WriteError does for an error that refuses no field, and for a refusal
// the page has no words for.
func (s *Site) newsletterProblems(w http.ResponseWriter, r *http.Request, err error) (map[app.Field]string, bool) {
	refusals := invalidsOf(err)
	if len(refusals) == 0 {
		s.WriteError(w, r, err)
		return nil, false
	}
	l := msg.English
	problems := make(map[app.Field]string, len(refusals))
	for _, inv := range refusals {
		line, ok := map[refusal]func(msg.Lang) string{
			{app.FieldHold, app.Malformed}:     msg.NewsletterHoldInvalid,
			{app.FieldPostal, app.Malformed}:   msg.NewsletterPostalInvalid,
			{app.FieldReplyTo, app.Malformed}:  msg.EmailInvalid,
			{app.FieldReplyTo, app.NotAllowed}: msg.NewsletterReplyToASCII,
		}[refusal{inv.Field, inv.Reason}]
		if !ok {
			s.WriteError(w, r, inv)
			return nil, false
		}
		problems[inv.Field] = line(l)
	}
	return problems, true
}

// replyToPage serves the page of the link that confirms a blog's reply-to
// address: the address and the blog, and a button that confirms it.
// Showing it changes nothing, so that a mail client's preview, a prefetch
// or a scanner that follows the link leaves it as it was. A link that does
// not work, for whatever reason, or any link while the site sends no mail,
// gets the page that says so, 200.
func (s *Site) replyToPage(w http.ResponseWriter, r *http.Request) {
	v, ok, err := s.replyTo.Check(r.Context(), r.PathValue(tokenValue))
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	if !ok {
		s.linkGone(w, r)
		return
	}
	l := msg.English
	s.render(w, r, http.StatusOK, msg.ReplyToConfirmTitle(l), mailedLinkContent(msg.ReplyToConfirmTitle(l),
		msg.ReplyToConfirmBody(l, v.Address, v.Blog), msg.ReplyToConfirmButton(l)))
}

// replyToPost answers the page's button: it confirms the address, as
// app.ReplyTo.Confirm does, and says so. A link that does not work, a
// second post of it among them, gets the page that says so.
func (s *Site) replyToPost(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.readForm(w, r); !ok {
		return
	}
	v, ok, err := s.replyTo.Confirm(r.Context(), r.PathValue(tokenValue))
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	if !ok {
		s.linkGone(w, r)
		return
	}
	l := msg.English
	s.render(w, r, http.StatusOK, msg.ReplyToConfirmTitle(l), mailedLinkDone(msg.ReplyToConfirmTitle(l),
		msg.ReplyToConfirmed(l, v.Address)))
}
