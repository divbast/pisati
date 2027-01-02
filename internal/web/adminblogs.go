// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/admin"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// The fields of the panel's blog pages, which are also the keys of their
// queries: the blog name a list starts after, and the post a blog's posts
// start before; and of the standing form: the standing chosen, the reason
// typed and, for the form on a report's page, the report to come back to.
const (
	beforeField   app.Field = "before"
	standingField app.Field = "standing"
	reasonField   app.Field = "reason"
	reportField   app.Field = "report"
)

// adminBlogValue is the wildcard of the panel's paths that names a blog.
const adminBlogValue = "name"

// adminBlogPath returns the path of the panel's page of the blog n.
func adminBlogPath(n blog.Name) string {
	return adminBlogsPath + "/" + url.PathEscape(n.String())
}

// blogIn returns the blog r's path names, or false when it names none a
// blog could be called.
func blogIn(r *http.Request) (blog.Name, bool) {
	n, err := blog.ParseName(r.PathValue(adminBlogValue))
	return n, err == nil
}

// adminBlogsView is what a page of the blogs list shows: its blogs, and the
// path of the next page, "" for none.
type adminBlogsView struct {
	blogs []app.AdminBlogRow
	next  string
}

// adminBlogsPage serves a page of the blogs, app.BlogsShown at a time, in
// the order of their names, each linked to its page. A name to start after
// that is none is 400.
func (s *Site) adminBlogsPage(w http.ResponseWriter, r *http.Request) {
	after := ""
	if v := r.URL.Query().Get(afterQuery); v != "" {
		n, err := blog.ParseName(v)
		if err != nil {
			s.WriteError(w, r, &app.InvalidError{Field: app.FieldBlogName, Reason: app.Malformed})
			return
		}
		after = n.String()
	}
	o, ok := s.adminOverview(w, r)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	rows, err := s.panel.Blogs(r.Context(), sess, after)
	if err != nil {
		s.adminFailed(w, r, err)
		return
	}
	v := adminBlogsView{blogs: rows}
	if len(rows) == app.BlogsShown {
		v.next = adminBlogsPath + "?" + url.Values{afterQuery: {rows[len(rows)-1].Name.String()}}.Encode()
	}
	l := msg.English
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.renderAdmin(w, r, msg.AdminBlogsHeading(l), adminBlogsPath, o, adminBlogsContent(l, v))
}

// adminBlogView is what a blog's page in the panel shows: the blog, as
// app.Panel.Blog reads it; the standings its form offers, none when the
// admin may change none; the reason typed in the form and what was wrong
// with it, "" for nothing; and the report it comes back to, "" for none.
type adminBlogView struct {
	b       app.AdminBlogView
	offered []blog.Standing
	typed   string
	problem string
	report  string
	next    string
}

// adminBlogPage serves the page of the blog the path names.
func (s *Site) adminBlogPage(w http.ResponseWriter, r *http.Request) {
	n, ok := blogIn(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	var before int64
	if v := r.URL.Query().Get(string(beforeField)); v != "" {
		var err error
		if before, err = strconv.ParseInt(v, 10, 64); err != nil || before < 1 {
			s.WriteError(w, r, &app.InvalidError{Field: beforeField, Reason: app.Malformed})
			return
		}
	}
	s.showBlog(w, r, n, before, adminBlogView{})
}

// showBlog answers with the page of the blog n, its posts those made
// before the post before, as v says what its form holds: its typed reason
// and problem.
func (s *Site) showBlog(w http.ResponseWriter, r *http.Request, n blog.Name, before int64, v adminBlogView) {
	o, ok := s.adminOverview(w, r)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	b, err := s.panel.Blog(r.Context(), sess, n, before)
	if err != nil {
		s.adminFailed(w, r, err)
		return
	}
	v.b = b
	if v.offered, err = s.standingsOffered(r, b); err != nil {
		s.adminFailed(w, r, err)
		return
	}
	if b.Next != 0 {
		v.next = adminBlogPath(n) + "?" + url.Values{string(beforeField): {strconv.FormatInt(b.Next, 10)}}.Encode()
	}
	l := msg.English
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.renderAdmin(w, r, n.String(), adminBlogsPath, o, adminBlogContent(l, v))
}

// standingsOffered returns the standings the form of the blog b's page
// offers the admin of r: those but the one it has, while the admin may
// change the standing of its writer's blogs, as admin.May says; none
// otherwise.
func (s *Site) standingsOffered(r *http.Request, b app.AdminBlogView) ([]blog.Standing, error) {
	sess, _ := SessionFrom(r.Context())
	a, err := s.panel.Account(r.Context(), sess, b.Owner)
	if err != nil {
		return nil, err
	}
	if !slices.Contains(a.May, admin.ActStanding) {
		return nil, nil
	}
	var out []blog.Standing
	for _, st := range []blog.Standing{blog.StandingNormal, blog.StandingHidden, blog.StandingSuspended} {
		if st != b.Row.Standing {
			out = append(out, st)
		}
	}
	return out, nil
}

// adminStanding answers the standing form of a blog's page: it gives the
// blog the path names the standing posted, with the reason typed, as
// app.Moderation.SetStanding does, and sends the browser back to the blog's
// page, or to the report the form names. A standing or a report that is
// none is 400; a reason that is not one paragraph of 500 characters or
// fewer is answered with the blog's page again, which says so and holds
// what was typed.
func (s *Site) adminStanding(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, standingField, reasonField, reportField)
	if !ok {
		return
	}
	n, ok := blogIn(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	to, ok := blog.ParseStanding(form.Get(string(standingField)))
	if !ok {
		s.WriteError(w, r, &app.InvalidError{Field: standingField, Reason: app.Malformed})
		return
	}
	back := adminBlogPath(n)
	var report string
	if v := form.Get(string(reportField)); v != "" {
		id, ok := account.ParsePublicID(v)
		if !ok {
			s.WriteError(w, r, &app.InvalidError{Field: reportField, Reason: app.Malformed})
			return
		}
		report = id.String()
		back = adminReportPath(id)
	}
	typed := strings.TrimSpace(form.Get(string(reasonField)))
	why, err := admin.NewReason(typed)
	if err != nil {
		problem := msg.InvalidReason(msg.English, app.NotAllowed)
		if errors.Is(err, admin.ErrReasonLong) {
			problem = msg.AdminReasonTooLong(msg.English, admin.MaxReason)
		}
		s.showBlog(w, r, n, 0, adminBlogView{typed: typed, problem: problem, report: report})
		return
	}
	sess, _ := SessionFrom(r.Context())
	if err := s.moderation.SetStanding(r.Context(), app.ByAdmin{Session: sess}, n, to, why); err != nil {
		s.adminFailed(w, r, err)
		return
	}
	redirectDone(w, back, doneStanding)
}
