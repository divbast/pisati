// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"context"
	"net/http"
	"time"

	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/httpx"
)

// The Cache-Control values the cache policy sends.
const (
	// publicPage lets any cache keep a page for 5 minutes. Such a page
	// loads no script, and its policy names no nonce, so no nonce is
	// shared by everyone the cache serves it to.
	publicPage = "public, max-age=300"
	noStore    = "no-store"
)

// response is what the cache policy decides a response's caching by.
type response struct {
	status int
	// page is whether the request is a GET or a HEAD.
	page bool
	// signedIn is whether the request came with a live session.
	signedIn bool
	// setsCookie is whether the response sets or clears a cookie.
	setsCookie bool
	// storeNothing is whether the route marked its response with
	// storeNothing or markPrivate.
	storeNothing bool
	// hidden is whether the handler marked its response with markHidden.
	hidden bool
	// scripted is whether the response's policy names a nonce: whether it
	// may run a script of the site's.
	scripted bool
	// own is the Cache-Control the static files' handler set itself,
	// during this request, if any. A Cache-Control the response held
	// before that handler ran, or that any other handler sets, is not
	// kept.
	own string
}

// robotsHidden is the X-Robots-Tag of a page no search engine should
// keep or follow, as OWASP's HTTP Headers cheat sheet gives it for
// private content.
const robotsHidden = "noindex, nofollow"

// private reports whether resp is one no search engine should keep: an
// answer to a signed-in visitor, a page its route marked with
// storeNothing, since it holds a token or depends on the browser's flow,
// or one its handler marked with markPrivate or markHidden.
func (resp response) private() bool {
	return resp.signedIn || resp.storeNothing || resp.hidden
}

// cacheControl returns the Cache-Control resp is sent with, and whether
// it varies by the request's cookies. The first rule that applies wins:
//
//  1. a response its route marked with storeNothing, or its handler with
//     markPrivate, is stored by no cache;
//  2. a response that sets or clears a cookie is stored by no cache, even
//     one that would otherwise be kept;
//  3. a static file's response keeps a Cache-Control its handler set
//     during this request, which is immutable: the only handler whose own
//     is kept;
//  4. a response to a signed-in visitor is stored by no cache, and so is
//     one whose policy names a nonce, which is the response's own: a page
//     that loads a script, as every page does in dev mode;
//  5. a GET or HEAD answered 200, 304 or 404 may be kept by any cache
//     for 5 minutes, apart for each set of cookies: Vary: Cookie. A 304
//     says the same as the 200 it stands for, since a cache takes its
//     headers in place of the ones it keeps; markHidden changes nothing
//     here;
//  6. every other response is stored by no cache.
func (resp response) cacheControl() (value string, varyCookie bool) {
	switch {
	case resp.storeNothing, resp.setsCookie:
		return noStore, false
	case resp.own != "":
		return resp.own, false
	case resp.signedIn, resp.scripted:
		return noStore, false
	case resp.page && (resp.status == http.StatusOK || resp.status == http.StatusNotModified ||
		resp.status == http.StatusNotFound):
		return publicPage, true
	}
	return noStore, false
}

// cachePolicy sets the Cache-Control of every response next sends, and
// Vary: Cookie where it may be kept, as response.cacheControl decides,
// just before its header is written, replacing whatever Cache-Control the
// response carries but a static file's (see keepsOwnCaching, and
// storeNothing for the routes that no cache may keep). A cookie
// set before next runs, as SessionMiddleware clears a stale one, counts
// as the response's. It also sends X-Robots-Tag: noindex, nofollow on
// every response that is private (see response.private).
func cachePolicy(next http.Handler) http.Handler {
	//nolint:contextcheck // decide reads the request's own context, ctx, when the header is written; contextcheck reads a closure that calls a function with a context it captured as one that makes a new context
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, signedIn := SessionFrom(r.Context())
		page := r.Method == http.MethodGet || r.Method == http.MethodHead
		served := &servedBy{}
		r = r.WithContext(context.WithValue(r.Context(), servedByKey{}, served))
		// Whether the policy names a nonce is read when the header is
		// written, after the handler has had its say.
		ctx := r.Context()
		cw := &cacheWriter{ResponseWriter: w}
		cw.decide = func(status int) {
			h := w.Header()
			own := ""
			if served.staticFiles {
				own = h.Get("Cache-Control")
			}
			_, scripted := httpx.Nonce(ctx)
			resp := response{
				status: status, page: page, signedIn: signedIn,
				setsCookie: len(h.Values("Set-Cookie")) > 0, storeNothing: served.storeNothing, hidden: served.hidden,
				own: own, scripted: scripted,
			}
			value, vary := resp.cacheControl()
			h.Set("Cache-Control", value)
			if resp.private() {
				h.Set("X-Robots-Tag", robotsHidden)
			}
			if vary {
				h.Add("Vary", "Cookie")
			}
		}
		next.ServeHTTP(cw, r)
		if !cw.decided {
			// The handler wrote nothing, so net/http sends 200 once it
			// returns.
			cw.decided = true
			cw.decide(http.StatusOK)
		}
	})
}

// servedBy records, for the cache policy, whether a request was served by
// the static files' handler, whether its route marked it with
// storeNothing or its handler with markPrivate, and whether its handler
// marked it with markHidden. A pointer to it rides in the request's
// context, so the copy the handler gets shares it.
type servedBy struct {
	staticFiles  bool
	storeNothing bool
	hidden       bool
	// site is the site's settings the request's pages show, and
	// siteChanged when they last changed, once siteRead says they were
	// read (siteSettings).
	site        site.Settings
	siteChanged time.Time
	siteRead    bool
	// siteErr is the error that kept them from being read, when it did.
	siteErr error
}

// servedFor returns r's servedBy, and whether r passed through the cache
// policy, which gives it one.
func servedFor(r *http.Request) (*servedBy, bool) {
	served, ok := r.Context().Value(servedByKey{}).(*servedBy)
	return served, ok
}

// markPrivate marks the response to r as one no cache may keep, and no
// search engine either, as storeNothing marks a route's: for a page that
// only some visitors may read, as a password or private blog's. A handler
// calls it, from what the read rule decided, before it writes the header.
// Outside the cache policy it marks nothing.
func markPrivate(r *http.Request) {
	if served, ok := servedFor(r); ok {
		served.storeNothing = true
	}
}

// markHidden marks the response to r as one a cache may keep as it keeps
// any page, but no search engine should: X-Robots-Tag: noindex, nofollow.
// It is for a page anyone with its address may read but that is not
// listed, as an unlisted blog's. A handler calls it before it writes the
// header. Outside the cache policy it marks nothing.
func markHidden(r *http.Request) {
	if served, ok := servedFor(r); ok {
		served.hidden = true
	}
}

// servedByKey keys a request's servedBy in its context.
type servedByKey struct{}

// keepsOwnCaching serves next, the static files' handler or NodeInfo's,
// and marks the response as one whose own Cache-Control the cache policy
// keeps. It
// first removes any Cache-Control the response holds, so that what the
// policy keeps is only what next sets during this request: immutable,
// for a file. A response next sets none on, a miss, falls to the
// policy's table. No other handler's is kept. A file runs no script of
// the site's, and any cache may keep it, so its policy names no nonce
// (httpx.CSP.NoScript); a miss's 404 page, which any cache may keep too,
// loads no script either.
func keepsOwnCaching(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if served, ok := servedFor(r); ok {
			served.staticFiles = true
		}
		httpx.WithCSP(r.Context(), (*httpx.CSP).NoScript)
		w.Header().Del("Cache-Control")
		next.ServeHTTP(w, r)
	})
}

// cacheWriter runs decide once, just before the response's header is
// written, with the status it is written with.
type cacheWriter struct {
	http.ResponseWriter

	decide  func(status int)
	decided bool
}

func (w *cacheWriter) WriteHeader(code int) {
	// A 1xx other than 101 leaves the final response still to come.
	if !w.decided && (code < 100 || code >= 200 || code == http.StatusSwitchingProtocols) {
		w.decided = true
		w.decide(code)
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *cacheWriter) Write(p []byte) (int, error) {
	if !w.decided {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(p)
}

// FlushError writes the header, if the handler has not, then flushes what
// is buffered to the client.
func (w *cacheWriter) FlushError() error {
	if !w.decided {
		w.WriteHeader(http.StatusOK)
	}
	return http.NewResponseController(w.ResponseWriter).Flush()
}

// Unwrap returns the ResponseWriter w wraps, for http.ResponseController.
func (w *cacheWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}
