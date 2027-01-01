// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"net/http"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/access"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/httpx"
)

// blogFeed serves a blog's feed, or a tag's.
func (s *Site) blogFeed(w http.ResponseWriter, r *http.Request, a address.BlogFeed) {
	doc, err := s.feeds.Blog(r.Context(), a.Blog, a.Tag, a.Format)
	s.serveFeedDoc(w, r, doc, err)
}

// readerFeed serves the reader's feed.
func (s *Site) readerFeed(w http.ResponseWriter, r *http.Request, a address.ReaderFeed) {
	doc, err := s.feeds.Reader(r.Context(), a.Format)
	s.serveFeedDoc(w, r, doc, err)
}

// sitemapFile serves the sitemap, or one of its numbered files.
func (s *Site) sitemapFile(w http.ResponseWriter, r *http.Request, a address.Sitemap) {
	doc, err := s.sitemaps.Part(r.Context(), a.Part)
	s.serveFeedDoc(w, r, doc, err)
}

// robotsFile serves robots.txt.
func (s *Site) robotsFile(w http.ResponseWriter, r *http.Request) {
	doc, err := s.sitemaps.Robots(r.Context())
	s.serveFeedDoc(w, r, doc, err)
}

// serveFeedDoc answers r with doc, a feed, the sitemap or robots.txt, as
// serveDocument serves a document: with its ETag and Last-Modified, and
// 304 to a request that already holds it. Any cache may keep it, as it
// holds no script and its policy names no nonce, and no search engine
// indexes it when its document says to hide it. An err answers as
// readingFailed does: a *app.NotFoundError is the site's 404 page, as a
// missing address's, never a redirect to sign in.
func (s *Site) serveFeedDoc(w http.ResponseWriter, r *http.Request, doc app.FeedDoc, err error) {
	if err != nil {
		s.readingFailed(w, r, err)
		return
	}
	httpx.WithCSP(r.Context(), (*httpx.CSP).NoScript)
	if doc.Robots == access.RobotsHide {
		markHidden(r)
	}
	s.serveDocument(w, r, doc.Body, doc.Type, doc.Modified)
}
