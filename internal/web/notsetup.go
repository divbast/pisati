// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"net/http"
	"strings"

	"github.com/divbast/pisati/internal/web/msg"
)

// beforeSetUp reports whether the route of pattern, a method and a path,
// serves before the site is set up as it does after, rather than the
// not-set-up page: every route but a page's, which is a GET's, or a
// pattern's that names no method, and so takes GETs too. Of the
// GETs, these serve: the static files, blogs' CSS files and the maths
// files; every path no page has, answered
// with the 404 page; the setup page, which answers 404 itself while it is
// not offered; a one-time link's page, and the enrolment's pages, so that
// the owner pisati user create makes can set itself up, which sets the
// site up.
func beforeSetUp(pattern string) bool {
	method, path, ok := strings.Cut(pattern, " ")
	if ok && method != http.MethodGet {
		return true
	}
	switch pattern {
	case staticRoute, blogCSSRoute, mathsRoute, pagesMissing, "GET " + setupPath, "GET " + linkPattern,
		"GET " + enrolPath:
		return true
	}
	return ok && strings.HasPrefix(path, enrolPath+"/")
}

// setUpFirst serves next while the site is set up, or while the operator
// has given a setup token, with which the setup page sets it up: and
// otherwise, with no owner that has set up how it signs in and no token,
// the page that says the site is not set up yet, 503, which no cache
// keeps.
func (s *Site) setUpFirst(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.setup.HasToken() {
			next.ServeHTTP(w, r)
			return
		}
		done, err := s.setup.Done(r.Context())
		switch {
		case err != nil:
			s.WriteError(w, r, err)
		case done:
			next.ServeHTTP(w, r)
		default:
			l := msg.English
			s.render(w, r, http.StatusServiceUnavailable, msg.PageTitle(l, msg.NotSetUpTitle(l)), notSetUpContent(l))
		}
	})
}
