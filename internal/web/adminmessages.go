// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"net/http"
	"strings"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// The fields of the messages form, and the values of the one that says who
// gets the message.
const (
	toField      app.Field = "to"
	subjectField app.Field = "subject"
	bodyField    app.Field = "body"
	toEvery                = "every"
	toOne                  = "one"
)

// adminMessagesView is what the messages page shows: whether the site
// sends mail, and so the form; the form as it was typed, with what was
// wrong with each field, "" for nothing; whether the page previews what
// was typed; and whether the admin's confirmation lapsed since they typed
// it, so that the page keeps their text.
type adminMessagesView struct {
	mail                                         bool
	to, username, subject, body                  string
	usernameProblem, subjectProblem, bodyProblem string
	preview                                      bool
	stale                                        bool
	// keep is whether the page keeps the text a lapsed confirmation would lose.
	keep bool
}

// adminMessagesPage serves the messages page: the form that writes a
// message to every account or to one, which previews it before it is sent;
// on a site that sends no mail, only that it can send none.
//
//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
func (s *Site) adminMessagesPage(w http.ResponseWriter, r *http.Request) {
	s.showMessages(w, r, adminMessagesView{to: toEvery})
}

// showMessages answers with status and the messages page v describes. A
// session that has not confirmed it is its user lately is sent to confirm
// it, unless v.keep: then the page keeps what v holds, and says so.
func (s *Site) showMessages(w http.ResponseWriter, r *http.Request, v adminMessagesView) {
	var o app.Overview
	if v.keep {
		var ok bool
		if o, v.stale, ok = s.adminOverviewKeeping(w, r); !ok {
			return
		}
	} else {
		var ok bool
		if o, ok = s.adminOverview(w, r); !ok {
			return
		}
	}
	v.mail = s.mail
	l := msg.English
	s.renderAdmin(w, r, msg.AdminNavMessages(l), adminMessagesPath, o, adminMessagesContent(l, v))
}

// keepMessages answers with the messages page v describes, which keeps
// what v holds when the admin's confirmation lapsed since they typed it.
func (s *Site) keepMessages(w http.ResponseWriter, r *http.Request, v adminMessagesView) {
	v.keep = true
	s.showMessages(w, r, v)
}

// messageOf reads the messages form r posts into a view, and returns who
// it goes to, or false once it has answered: 400 for a choice of who that
// is none. What is wrong with the one account's username is in the view.
func (s *Site) messageOf(w http.ResponseWriter, r *http.Request) (adminMessagesView, app.AdminTo, bool) {
	form, ok := s.readForm(w, r, toField, usernameField, subjectField, bodyField)
	if !ok {
		return adminMessagesView{}, app.AdminTo{}, false
	}
	v := adminMessagesView{
		to: form.Get(string(toField)), username: strings.TrimSpace(form.Get(string(usernameField))),
		subject: form.Get(string(subjectField)), body: strings.ReplaceAll(form.Get(string(bodyField)), "\r\n", "\n"),
	}
	switch v.to {
	case toEvery:
		return v, app.ToEveryAccount(), true
	case toOne:
		u, err := account.ParseUsername(v.username)
		if err != nil {
			v.usernameProblem = msg.AdminMessageNeedsOne(msg.English)
			return v, app.AdminTo{}, true
		}
		return v, app.ToAccount(u), true
	}
	s.WriteError(w, r, &app.InvalidError{Field: toField, Reason: app.Malformed})
	return adminMessagesView{}, app.AdminTo{}, false
}

// problems says what is wrong with the subject or the text of v, as
// app.CheckAdminMessage judges them, in v.
func (v *adminMessagesView) problems() {
	l := msg.English
	switch err := app.CheckAdminMessage(v.subject, []byte(v.body)); {
	case errors.Is(err, app.ErrAdminSubject):
		v.subjectProblem = msg.AdminMessageSubjectProblem(l, app.AdminSubjectMax)
	case errors.Is(err, app.ErrAdminBody):
		v.bodyProblem = msg.AdminMessageBodyProblem(l, app.AdminBodyMax>>10)
	}
}

// ok reports whether nothing is wrong with any field of v.
func (v *adminMessagesView) ok() bool {
	return v.usernameProblem == "" && v.subjectProblem == "" && v.bodyProblem == ""
}

// adminMessagePreview answers the form that previews a message: the page
// again, with the message as it will go and the button that sends it, what
// was typed kept; or, for a field with something wrong, the page again with
// that said.
//
//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
func (s *Site) adminMessagePreview(w http.ResponseWriter, r *http.Request) {
	v, _, ok := s.messageOf(w, r)
	if !ok {
		return
	}
	v.problems()
	v.preview = v.ok()
	s.keepMessages(w, r, v)
}

// adminMessageSend answers the form that sends a message, through
// app.AdminMail.Queue by the admin of the session, and sends the browser
// to the messages page, saying it is queued, or that no account could get
// it. A field with something wrong, an account that cannot get it, and a
// session that has not confirmed it is its user in the last 10 minutes,
// are the page again, with what was typed kept and the line that says so;
// nothing is queued.
//
//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
func (s *Site) adminMessageSend(w http.ResponseWriter, r *http.Request) {
	v, to, ok := s.messageOf(w, r)
	if !ok {
		return
	}
	if v.usernameProblem != "" {
		s.keepMessages(w, r, v)
		return
	}
	sess, _ := SessionFrom(r.Context())
	n, err := s.adminMail.Queue(r.Context(), app.ByAdmin{Session: sess}, v.subject, []byte(v.body), to)
	switch {
	case err == nil && n > 0:
		redirectDone(w, adminMessagesPath, doneMessage)
	case err == nil:
		redirectDone(w, adminMessagesPath, doneMessageNobody)
	case errors.Is(err, app.ErrAdminSubject), errors.Is(err, app.ErrAdminBody):
		v.problems()
		s.keepMessages(w, r, v)
	case errors.Is(err, app.ErrAdminNoRecipient):
		v.usernameProblem = msg.AdminMessageNoRecipient(msg.English)
		s.keepMessages(w, r, v)
	default:
		if _, lapsed := errors.AsType[*app.StepUpRequiredError](err); lapsed {
			s.keepMessages(w, r, v)
			return
		}
		s.adminFailed(w, r, err)
	}
}
