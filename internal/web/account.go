// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"fmt"
	"net/http"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/web/msg"
)

// sessionView is one session as the sign-in and security page lists it:
// the browser and system it signed in from, when it signed in and was
// last used, each in the catalogue's words, and whether it is the
// session the page is shown to.
type sessionView struct {
	agent, signedIn, lastUsed string
	this                      bool
}

// accountPage serves the sign-in and security page: the notices this
// session shows, the newest first; the browsers the account is signed in
// from, the most recently used first, this one marked; and the form that
// signs this browser out. It shows no IP address, as Pisati keeps none.
func (s *Site) accountPage(w http.ResponseWriter, r *http.Request) {
	sess, ok := SessionFrom(r.Context())
	if !ok {
		s.WriteError(w, r, &app.Unauthenticated{})
		return
	}
	live, err := s.notices.Live(r.Context(), sess)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	infos, err := s.sessions.List(r.Context(), sess.Account().ID)
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	l := msg.English
	notices := make([]string, 0, len(live))
	for _, n := range live {
		text, err := noticeText(l, n)
		if err != nil {
			s.serverError(w, r, err)
			return
		}
		notices = append(notices, text)
	}
	views := make([]sessionView, 0, len(infos))
	for _, info := range infos {
		views = append(views, sessionView{
			agent:    msg.SessionAgent(l, info.Agent),
			signedIn: msg.SessionSignedIn(l, info.Created),
			lastUsed: msg.SessionLastUsed(l, info.LastSeen),
			this:     info.ID == sess.PublicID(),
		})
	}
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.render(w, r, http.StatusOK, msg.PageTitle(l, msg.SecurityTitle(l)), accountContent(l, notices, views))
}

// noticeText returns n's text in l, as the catalogue words its kind, with
// its date, and its browser and system for a kind that names them; an
// error for a kind web does not know, which is a bug.
func noticeText(l msg.Lang, n app.Notice) (string, error) {
	switch n.Kind {
	case app.NoticeMethodChanged:
		return msg.NoticeMethodChanged(l, n.At), nil
	case app.NoticeRecovery:
		return msg.NoticeRecovery(l, n.At), nil
	case app.NoticeSecondStepFailed:
		return msg.NoticeSecondStepFailed(l, n.At, n.Agent), nil
	case app.NoticeNewBrowser:
		return msg.NoticeNewBrowser(l, n.At, n.Agent), nil
	}
	return "", fmt.Errorf("a notice of the kind %d, which web does not know, which is a bug in Pisati", n.Kind)
}
