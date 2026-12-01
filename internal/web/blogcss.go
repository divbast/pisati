// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"net/http"
	"strings"
	"time"
)

// The route of blogs' CSS files, and where each is linked from: the
// prefix, then the file's name, the hex SHA-256 of its bytes, then .css.
const (
	blogCSSRoute  = "GET /_/blog-css/{file}"
	blogCSSPrefix = "/_/blog-css/"
	blogCSSSuffix = ".css"
)

// blogCSSURL returns the address of the blog CSS file named hash.
func blogCSSURL(hash string) string {
	return blogCSSPrefix + hash + blogCSSSuffix
}

// blogCSSFile serves the blog CSS file the route's {file} names, as
// app.Blogs.CSSFile finds it, which rewrites a demoted writer's first:
// text/css, kept for good, since its name changes whenever its bytes do.
// Any blog's file is served to anyone who names it, as its name, the
// hash of what it holds, tells nothing the file does not. A name that is
// no file's is the site's 404 page.
func (s *Site) blogCSSFile(w http.ResponseWriter, r *http.Request) {
	hash, ok := strings.CutSuffix(r.PathValue("file"), blogCSSSuffix)
	if !ok {
		s.notFound(w, r)
		return
	}
	file, found, err := s.blogs.CSSFile(r.Context(), hash)
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	if !found {
		s.notFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/css; charset=utf-8")
	h.Set("Cache-Control", immutable)
	http.ServeContent(w, r, hash+blogCSSSuffix, time.Time{}, strings.NewReader(file))
}
