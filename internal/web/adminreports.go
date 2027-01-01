// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/admin"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// The queries of the reports list: the state it shows, closed or, with
// none, open; and the report it starts after.
const (
	closedQuery = "closed"
)

// adminReportPath returns the path of the panel's page of the report id.
func adminReportPath(id account.PublicID) string {
	return adminReportsPath + "/" + url.PathEscape(id.String())
}

// reportsView is what a page of the reports list shows: the state it
// lists, its reports, oldest first, and the path of the next page, "" for
// none.
type reportsView struct {
	closed  bool
	reports []app.ReportItem
	next    string
}

// adminReportsPage serves a page of the reports, app.ReportsShown at a
// time, the open ones, or, for ?closed=1, the closed ones, each linked to
// its page. A report to start after that is none is 400.
func (s *Site) adminReportsPage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	state, closed := app.ReportOpen, q.Get(closedQuery) == "1"
	if closed {
		state = app.ReportClosed
	}
	var after int64
	if v := q.Get(afterQuery); v != "" {
		var err error
		if after, err = strconv.ParseInt(v, 10, 64); err != nil || after < 1 {
			s.WriteError(w, r, &app.InvalidError{Field: app.Field(afterQuery), Reason: app.Malformed})
			return
		}
	}
	o, ok := s.adminOverview(w, r)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	page, err := s.adminReports.Page(r.Context(), sess, state, after)
	if err != nil {
		s.adminFailed(w, r, err)
		return
	}
	v := reportsView{closed: closed, reports: page.Reports}
	if page.Next != 0 {
		next := url.Values{afterQuery: {strconv.FormatInt(page.Next, 10)}}
		if closed {
			next.Set(closedQuery, "1")
		}
		v.next = adminReportsPath + "?" + next.Encode()
	}
	l := msg.English
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.renderAdmin(w, r, msg.AdminReportsTitle(l), adminReportsPath, o, reportsContent(l, v))
}

// reportView is what a report's page shows: the report; the blog's
// standings its form offers, those that act on the blog but the one it
// has, none when the admin may change none or the blog is gone; whether
// the admin may close the report or open it again; and whether the page
// links to the blog's page, as only a multi-user site has one.
type reportView struct {
	item     app.ReportItem
	offered  []blog.Standing
	may      bool
	blogPage bool
}

// adminReportPage serves the page of the report the path names: what the
// server said, as plain text under its name; the posts it names, each
// linked when an admin may read it; the blog's page; the forms that hide
// or suspend the blog, which come back to this page; the link to the page
// that blocks the server; and the button that closes the report, or opens
// it again. No report of that ID is 404.
func (s *Site) adminReportPage(w http.ResponseWriter, r *http.Request) {
	id, ok := account.ParsePublicID(r.PathValue(postIDValue))
	if !ok {
		s.notFound(w, r)
		return
	}
	o, ok := s.adminOverview(w, r)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	item, err := s.adminReports.Get(r.Context(), sess, id)
	if err != nil {
		s.adminFailed(w, r, err)
		return
	}
	v := reportView{item: item, may: true, blogPage: s.mode == site.ModeMulti}
	if s.mode == site.ModeMulti {
		if v.offered, v.may, err = s.reportActions(r, item); err != nil {
			s.adminFailed(w, r, err)
			return
		}
	}
	l := msg.English
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.renderAdmin(w, r, msg.AdminReportLine(l, item.Host, item.Blog.Name.String()), adminReportsPath, o, reportContent(l, v))
}

// reportActions returns what the admin of r may do about the report item
// on a multi-user site: the standings that act on its blog, which the
// form offers, and whether they may close it or open it again. A blog the
// report names that is gone is neither.
func (s *Site) reportActions(r *http.Request, item app.ReportItem) ([]blog.Standing, bool, error) {
	sess, _ := SessionFrom(r.Context())
	b, err := s.panel.Blog(r.Context(), sess, item.Blog.Name, 0)
	if _, gone := errors.AsType[*app.NotFoundError](err); gone {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	a, err := s.panel.Account(r.Context(), sess, b.Owner)
	if err != nil {
		return nil, false, err
	}
	var offered []blog.Standing
	if slices.Contains(a.May, admin.ActStanding) {
		for _, st := range []blog.Standing{blog.StandingHidden, blog.StandingSuspended} {
			if st != b.Row.Standing {
				offered = append(offered, st)
			}
		}
	}
	return offered, slices.Contains(a.May, admin.ActReport), nil
}

// adminReportChange returns the handler of the form that changes the
// report the path names, as change does by the admin of the request's
// session, and sends the browser back to its page, saying done. No report
// of that ID is 404; change's errors are answered as adminFailed answers
// them.
func (s *Site) adminReportChange(change func(context.Context, app.Changer, account.PublicID) error,
	done adminDone,
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := s.readForm(w, r); !ok {
			return
		}
		id, ok := account.ParsePublicID(r.PathValue(postIDValue))
		if !ok {
			s.notFound(w, r)
			return
		}
		sess, _ := SessionFrom(r.Context())
		if err := change(r.Context(), app.ByAdmin{Session: sess}, id); err != nil {
			s.adminFailed(w, r, err)
			return
		}
		redirectDone(w, adminReportPath(id), done)
	}
}
