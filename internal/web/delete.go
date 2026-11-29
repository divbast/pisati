// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/web/msg"
)

// accountDeletePath is the delete page, whose form deletes the account.
const accountDeletePath = "/account/delete"

// deleteNameField is the delete form's field the account's username is
// typed in, to confirm.
const deleteNameField = app.FieldUsername

// deleteView is what the delete page shows: whether the account owns the
// site, and so cannot be deleted, with no form; and what was wrong with
// the form it answers, "" for nothing.
type deleteView struct {
	owner   bool
	problem string
}

// deletePage serves the delete page: what a deletion does, the export
// offered first, then the form that asks for the username; for the
// site's owner, why it cannot be deleted, and no form.
func (s *Site) deletePage(w http.ResponseWriter, r *http.Request) {
	s.showDelete(w, r, http.StatusOK, "")
}

// showDelete answers with status and the delete page of r's session,
// saying problem beside its field, when it is not "".
func (s *Site) showDelete(w http.ResponseWriter, r *http.Request, status int, problem string) {
	sess, ok := SessionFrom(r.Context())
	if !ok {
		s.WriteError(w, r, &app.Unauthenticated{})
		return
	}
	v := deleteView{
		owner:   errors.Is(account.CanDelete(sess.Account()), account.ErrOwnerCannotDelete),
		problem: problem,
	}
	l := msg.English
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.render(w, r, status, msg.PageTitle(l, msg.DeleteTitle(l)), deleteContent(l, v))
}

// deletePost answers the delete page's form: the username typed,
// trimmed, goes to app.Accounts.Delete with the session. A name that is
// not the account's gets the page again, saying so; the owner's, the
// page with 409, saying why. A session that is not fresh is sent to
// confirm it is its user, back to this page, as WriteError sends it. An
// account deleted expires the session cookie, has the browser clear what
// clearSiteData names, as signing out does, and answers with the page
// that says it is gone, as to a visitor with no session.
func (s *Site) deletePost(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, deleteNameField)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	err := s.accounts.Delete(r.Context(), &app.DeleteBySession{
		Session: sess, Typed: strings.TrimSpace(form.Get(string(deleteNameField))),
	})
	l := msg.English
	if inv, wrong := errors.AsType[*app.Invalid](err); wrong && inv.Field == deleteNameField && inv.Reason == app.Mismatch {
		s.showDelete(w, r, http.StatusOK, msg.DeleteMismatch(l))
		return
	}
	switch {
	case errors.Is(err, account.ErrOwnerCannotDelete):
		s.showDelete(w, r, http.StatusConflict, "")
		return
	case err != nil:
		s.WriteError(w, r, err)
		return
	}
	expired := s.sessions.Clear()
	replaceCookie(w.Header(), &expired)
	w.Header().Set("Clear-Site-Data", clearSiteData)
	s.render(w, withoutSession(r), http.StatusOK, msg.PageTitle(l, msg.DeletedTitle(l)), deletedContent(l))
}

// withoutSession returns r as a request with no session, as SessionFrom
// reads it: for the answer to a request whose session has just gone with
// its account.
func withoutSession(r *http.Request) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), sessionKey{}, nil))
}
