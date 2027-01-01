// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"context"
	"errors"
	"net/http"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/federation"
	coresite "github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// domainField is the field the federation's forms name a server in.
const domainField app.Field = "domain"

// adminFederationView is what the federation page shows: its status, and
// the servers blocked and allowed.
type adminFederationView struct {
	status           app.FedStatus
	on               bool
	blocked, allowed []federation.Domain
}

// adminFederationPage serves the federation page: whether federation is
// on, how many blogs are on the fediverse and how many followers they
// hold, on how many servers, the servers whose deliveries are failing, the
// blocked and the allowed servers, each with the button that undoes it, and
// the forms that block one, which asks first, and allow one.
func (s *Site) adminFederationPage(w http.ResponseWriter, r *http.Request) {
	o, ok := s.adminOverview(w, r)
	if !ok {
		return
	}
	status, err := s.fed.Status(r.Context())
	if err != nil {
		s.adminFailed(w, r, err)
		return
	}
	blocked, allowed, err := s.fed.Listed(r.Context())
	if err != nil {
		s.adminFailed(w, r, err)
		return
	}
	v := adminFederationView{status: status, on: status.Settings.Federation == coresite.On, blocked: blocked, allowed: allowed}
	l := msg.English
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.renderAdmin(w, r, msg.AdminNavFederation(l), adminFederationPath, o, adminFederationContent(l, v))
}

// domainIn returns the server the form or the query value v names, or false
// once it has answered 400, for a value that names none.
func (s *Site) domainIn(w http.ResponseWriter, r *http.Request, v string) (federation.Domain, bool) {
	d, err := federation.ParseDomain(v)
	if err != nil {
		s.WriteError(w, r, &app.InvalidError{Field: domainField, Reason: app.Malformed})
		return federation.Domain{}, false
	}
	return d, true
}

// reportIn returns the report a form or a query names in v, whose ID is "" for
// none, or false once it has answered 400, for one that is no public ID.
func (s *Site) reportIn(w http.ResponseWriter, r *http.Request, v string) (account.PublicID, bool, bool) {
	if v == "" {
		return account.PublicID{}, false, true
	}
	id, ok := account.ParsePublicID(v)
	if !ok {
		s.WriteError(w, r, &app.InvalidError{Field: reportField, Reason: app.Malformed})
		return account.PublicID{}, false, false
	}
	return id, true, true
}

// adminBlockView is what the page that confirms a block shows: the server,
// how many followers the block removes, and the report it comes from, if
// any.
type adminBlockView struct {
	domain    federation.Domain
	followers int
	report    string
}

// adminBlockPage serves the page that asks to confirm the block of the
// server its query's domain names, saying how many followers it removes
// from every blog, with the button that blocks it, and the report its query
// names, if any, which the browser goes back to once the server is blocked.
// A query with no domain goes to the federation page; a domain or a report
// that is none is 400.
func (s *Site) adminBlockPage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get(string(domainField)) == "" {
		redirectTo(w, adminFederationPath)
		return
	}
	d, ok := s.domainIn(w, r, q.Get(string(domainField)))
	if !ok {
		return
	}
	report, has, ok := s.reportIn(w, r, q.Get(string(reportField)))
	if !ok {
		return
	}
	o, ok := s.adminOverview(w, r)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	n, err := s.panel.BlockCount(r.Context(), sess, d)
	if err != nil {
		s.adminFailed(w, r, err)
		return
	}
	v := adminBlockView{domain: d, followers: n}
	if has {
		v.report = report.String()
	}
	l := msg.English
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.renderAdmin(w, r, msg.AdminBlockButton(l, d.String()), adminFederationPath, o, adminBlockContent(l, v))
}

// adminBlock answers the form of the block's confirm page: the server it
// names is blocked, as app.Federation.Block does, by the admin of the
// session, and the browser goes to the report it names, or to the
// federation page, saying the server is blocked. Full lists are 409.
func (s *Site) adminBlock(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, domainField, reportField)
	if !ok {
		return
	}
	d, ok := s.domainIn(w, r, form.Get(string(domainField)))
	if !ok {
		return
	}
	report, has, ok := s.reportIn(w, r, form.Get(string(reportField)))
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	if _, err := s.fed.Block(r.Context(), app.ByAdmin{Session: sess}, d); err != nil {
		s.adminListFailed(w, r, err)
		return
	}
	back := adminFederationPath
	if has {
		back = adminReportPath(report)
	}
	redirectDone(w, back, doneBlocked)
}

// adminListChange returns the handler of a form of the federation page that
// makes, as change does by the admin of the session, a change to the server
// it names, and sends the browser back to the page saying done. A change
// that changes nothing is done all the same.
func (s *Site) adminListChange(change func(context.Context, app.Changer, federation.Domain) (bool, error),
	done adminDone,
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		form, ok := s.readForm(w, r, domainField)
		if !ok {
			return
		}
		d, ok := s.domainIn(w, r, form.Get(string(domainField)))
		if !ok {
			return
		}
		sess, _ := SessionFrom(r.Context())
		if _, err := change(r.Context(), app.ByAdmin{Session: sess}, d); err != nil {
			s.adminListFailed(w, r, err)
			return
		}
		redirectDone(w, adminFederationPath, done)
	}
}

// adminListFailed answers err, a refusal of a change to the federation's
// lists: a full list is 409, saying so; any other as adminFailed answers it.
func (s *Site) adminListFailed(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, app.ErrListFull) {
		l := msg.English
		s.problem(w, r, http.StatusConflict, msg.ConflictTitle(l), msg.AdminFedFull(l))
		return
	}
	s.adminFailed(w, r, err)
}
