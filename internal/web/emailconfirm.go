// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"net/http"

	"github.com/pisati-platform/pisati/internal/web/msg"
)

// emailConfirmPage serves the page of the link that confirms an account's
// new address: the address, and a button that confirms it. Showing it
// changes nothing, so that a mail client's preview, a prefetch or a
// scanner that follows the link leaves it as it was. A link that does not
// work, for whatever reason, or any link while the site sends no mail,
// gets the page that says so, 200.
func (s *Site) emailConfirmPage(w http.ResponseWriter, r *http.Request) {
	v, ok, err := s.addresses.CheckConfirm(r.Context(), r.PathValue(tokenValue))
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	if !ok {
		s.linkGone(w, r)
		return
	}
	l := msg.English
	s.render(w, r, http.StatusOK, msg.EmailConfirmTitle(l),
		mailedLinkContent(msg.EmailConfirmTitle(l), msg.EmailConfirmBody(l, v.Address), msg.EmailConfirmButton(l)))
}

// emailConfirmPost answers the confirm page's button: it confirms the
// address, as app.Addresses.Confirm does, and says so. A link that does
// not work, a second post of it among them, gets the page that says so.
func (s *Site) emailConfirmPost(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.readForm(w, r); !ok {
		return
	}
	v, ok, err := s.addresses.Confirm(r.Context(), r.PathValue(tokenValue))
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	if !ok {
		s.linkGone(w, r)
		return
	}
	l := msg.English
	s.render(w, r, http.StatusOK, msg.EmailConfirmTitle(l), mailedLinkDone(msg.EmailConfirmTitle(l), msg.EmailConfirmed(l, v.Address)))
}

// emailReportPage serves the page of the link that reports a change of
// an account's address: what a report does, and a button that reports
// it. Showing it changes nothing, as the confirm page's does not.
func (s *Site) emailReportPage(w http.ResponseWriter, r *http.Request) {
	ok, err := s.addresses.CheckReport(r.Context(), r.PathValue(tokenValue))
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	if !ok {
		s.linkGone(w, r)
		return
	}
	l := msg.English
	s.render(w, r, http.StatusOK, msg.ReportTitle(l), mailedLinkContent(msg.ReportTitle(l), msg.ReportBody(l), msg.ReportButton(l)))
}

// emailReportPost answers the report page's button: it reports the
// change, as app.Addresses.Report does, which undoes it and signs the
// account out everywhere, and says so.
func (s *Site) emailReportPost(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.readForm(w, r); !ok {
		return
	}
	ok, err := s.addresses.Report(r.Context(), r.PathValue(tokenValue))
	if err != nil {
		s.WriteError(w, r, err)
		return
	}
	if !ok {
		s.linkGone(w, r)
		return
	}
	l := msg.English
	s.render(w, r, http.StatusOK, msg.ReportTitle(l), mailedLinkDone(msg.ReportTitle(l), msg.Reported(l)))
}

// linkGone answers with 200 and the page that says a mailed link no
// longer works: the same page whether its token is malformed, unknown,
// past its time or used.
func (s *Site) linkGone(w http.ResponseWriter, r *http.Request) {
	l := msg.English
	s.render(w, r, http.StatusOK, msg.LinkGoneTitle(l), linkGoneContent(l))
}
