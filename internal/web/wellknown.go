// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/pisati-platform/pisati/internal/activitypub/nodeinfo"
	"github.com/pisati-platform/pisati/internal/activitypub/webfinger"
	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/httpx"
)

// nodeInfoCaching is the Cache-Control of the NodeInfo document: any
// cache may keep it for as long as it is kept before it is worked out
// again.
func nodeInfoCaching() string {
	return "public, max-age=" + strconv.Itoa(int(app.NodeInfoCache.Seconds()))
}

// lookupHeaders marks an answer of WebFinger or NodeInfo, while
// federation is on, as one any origin may read, as other servers' lookups
// from a browser need, and has its policy run no script, as JSON runs
// none, so that a cache keeps it as any page.
func lookupHeaders(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	httpx.WithCSP(r.Context(), (*httpx.CSP).NoScript)
}

// webFinger answers a WebFinger lookup: the JRD of the account its one
// resource names, a blog on the fediverse, by its handle, its page or its
// actor, or the site by its handle or its actor, 200; 404 with no body
// for any other, a blog that is hidden, missing or gone alike; and 400
// with no body for a lookup that names no resource, more than one, or
// one that is not an acct: URI or an https address. Federation off, it is
// the 404 page, as a route that is not there. Every other answer any
// origin may read, and any cache may keep as a page.
func (s *Site) webFinger(w http.ResponseWriter, r *http.Request) {
	if !s.federating(w, r) {
		return
	}
	lookupHeaders(w, r)
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query["resource"]) != 1 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	resource, err := webfinger.ParseResource(query["resource"][0])
	if err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	body, err := s.docs.WebFinger(r.Context(), resource)
	if _, missing := errors.AsType[*app.NotFoundError](err); missing {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if err != nil {
		s.serverError(w, r, err)
		return
	}
	writeLookup(w, webfinger.ContentType, body)
}

// nodeInfoDiscovery serves the document that links to NodeInfo's, which
// any origin may read and any cache keep as a page; federation off, the
// 404 page.
func (s *Site) nodeInfoDiscovery(w http.ResponseWriter, r *http.Request) {
	body, err := s.docs.NodeInfoDiscovery(r.Context())
	if !s.lookupServed(w, r, err) {
		return
	}
	writeLookup(w, nodeinfo.DiscoveryContentType, body)
}

// nodeInfo serves the NodeInfo document, which any origin may read and any
// cache keep for nodeInfoCaching; federation off, the 404 page, which the
// cache policy marks as any other.
func (s *Site) nodeInfo(w http.ResponseWriter, r *http.Request) {
	body, err := s.docs.NodeInfo(r.Context())
	if !s.lookupServed(w, r, err) {
		return
	}
	w.Header().Set("Cache-Control", nodeInfoCaching())
	writeLookup(w, nodeinfo.ContentType, body)
}

// lookupServed reports whether err, a NodeInfo document's, leaves it to
// be served, with lookupHeaders set. Otherwise it answers r: the 404 page
// for *app.NotFoundError, which is federation off, and the server's fault for
// any other.
func (s *Site) lookupServed(w http.ResponseWriter, r *http.Request, err error) bool {
	if _, missing := errors.AsType[*app.NotFoundError](err); missing {
		s.notFound(w, r)
		return false
	}
	if err != nil {
		s.serverError(w, r, err)
		return false
	}
	lookupHeaders(w, r)
	return true
}

// writeLookup answers 200 with body, of the type contentType.
func writeLookup(w http.ResponseWriter, contentType string, body []byte) {
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(http.StatusOK)
	//nolint:errcheck // a failed write means the client has gone, and nothing is left to answer it
	w.Write(body) //nolint:gosec // G705: body is JSON the webfinger and nodeinfo packages encode, sent with its JSON type, nosniff and a policy that runs no script
}
