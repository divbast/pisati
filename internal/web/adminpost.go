// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"net/http"
	"net/url"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// postIDValue is the wildcard of the panel's paths that names a post or a
// report, by its public ID.
const postIDValue = "id"

// adminPostPath returns the path of the panel's page of the published
// post id of the blog n.
func adminPostPath(n blog.Name, id account.PublicID) string {
	return adminBlogPath(n) + "/" + url.PathEscape(id.String())
}

// adminPostPage serves the published post the path names, as its readers
// see it, whatever its blog's visibility but private and its standing: the
// blog's password is not asked. It draws the render as the blog's own page
// does, with the policies it needs for the frames and media it holds, and
// the maths stylesheet when it draws maths, so the page is not
// cross-origin isolated. Only a multi-user site's page links back to the
// blog's, as only it has one. A draft, a scheduled post, a post of a
// private blog, a post of another blog and none are 404.
func (s *Site) adminPostPage(w http.ResponseWriter, r *http.Request) {
	n, ok := blogIn(r)
	id, found := account.ParsePublicID(r.PathValue(postIDValue))
	if !ok || !found {
		s.notFound(w, r)
		return
	}
	o, ok := s.adminOverview(w, r)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	p, err := s.panel.Post(r.Context(), sess, n, id)
	if err != nil {
		s.adminFailed(w, r, err)
		return
	}
	if err := widenForAll(r, shownTexts{renders: []app.PostRender{p.Render}}); err != nil {
		s.serverError(w, r, err)
		return
	}
	pg := s.page(r, shownTitle(p.Title))
	if p.Render.Maths {
		pg.styles = append(pg.styles, s.maths.stylesheet())
	}
	l := msg.English
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.renderAdminWith(w, r, http.StatusOK, pg, adminBlogsPath, o, adminPostContent(l, p, s.mode == site.ModeMulti))
}
