// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"

	"github.com/pisati-platform/pisati/internal/httpx"
)

// The paths of the routes whose last segment is a token, a secret that a
// link carries: a one-time link's, an invite's, a share link's, the
// links mailed to confirm an account's address and to report its change,
// the link mailed to reset an account's password, the one mailed to confirm a blog's reply-to address,
// the one mailed to confirm a subscription to a blog and a newsletter's unsubscribe link. A
// browser has the token in its address bar, but no log, redirect, cache
// or Referer of Pisati's ever holds it.
const (
	linkPattern   = "/link/{token}"
	invitePattern = "/invite/{token}"
	sharePattern  = "/share/{token}"

	emailConfirmPattern = "/_/email/{token}"
	emailReportPattern  = "/_/email-report/{token}"
	resetPattern        = "/login/reset/{token}"
	replyToPattern      = "/_/reply-to/{token}"
	subscriptionPattern = "/_/subscription/{token}"
	unsubscribePattern  = "/_/unsubscribe/{token}"
)

// tokenWildcard is the wildcard a token path's last segment is.
const tokenWildcard = "{token}"

// TokenPaths returns the paths of the routes whose last segment is a
// token, as their patterns name them, in a slice of the caller's own: what
// main builds the access log's and Recover's httpx.PathMask from, so that
// a request to such a path logs its pattern, whatever answers it.
func TokenPaths() []string {
	return []string{
		linkPattern, invitePattern, sharePattern, emailConfirmPattern, emailReportPattern, resetPattern, replyToPattern,
		subscriptionPattern, unsubscribePattern,
	}
}

// tokenPrefix returns the part of p, one of TokenPaths, before its token.
func tokenPrefix(p string) string {
	return p[:strings.LastIndexByte(p, '/')+1]
}

// tokenPathOf returns the token path that decoded, a request's path as
// net/http decodes it, lies under, once cleaned as the mux cleans one:
// the pattern of the prefix it starts with and goes past; or false when
// it lies under none.
func tokenPathOf(decoded string) (string, bool) {
	clean := path.Clean(decoded)
	i := slices.IndexFunc(TokenPaths(), func(p string) bool {
		prefix := tokenPrefix(p)
		return len(clean) > len(prefix) && strings.HasPrefix(clean, prefix)
	})
	if i < 0 {
		return "", false
	}
	return TokenPaths()[i], true
}

// leadsToToken reports whether s, a path and perhaps a query, as a next
// carries one, leads to a path that holds a token: as it is sent, once
// its escapes are decoded, and as the Location of a redirect to it
// (locationOf) reads once a browser decodes it; each read either as the
// mux reads a request's path, cleaned, or as a browser resolves a
// Location, its dot segments removed by RFC 3986, which keeps the empty
// segments that cleaning drops, so that /link//../<token> is one too. No
// redirect is ever sent there.
func leadsToToken(s string) bool {
	reads, ok := readsOf(s)
	return !ok || slices.ContainsFunc(reads, func(read string) bool {
		_, ok := tokenPathOf(read)
		return ok
	})
}

// leadsToCallback reports whether s, as leadsToToken reads it, leads to
// the provider's callback, whose query holds the provider's answer: its
// code, its state and its iss. So no page answering the callback, whose
// next would otherwise be the callback's own address, writes them.
func leadsToCallback(s string) bool {
	reads, ok := readsOf(s)
	return !ok || slices.ContainsFunc(reads, func(read string) bool {
		return path.Clean(read) == oidcCallbackPath
	})
}

// readsOf returns each path s, a path and perhaps a query, as a next
// carries one, may be read as, as leadsToToken says, or false when its
// Location cannot be parsed, which no next is let through as.
func readsOf(s string) ([]string, bool) {
	p, _, _ := strings.Cut(s, "?")
	p, _, _ = strings.Cut(p, "#")
	views := []string{p}
	if decoded, err := url.PathUnescape(p); err == nil {
		views = append(views, decoded)
	}
	loc, err := url.Parse(locationOf(localPath{path: s}))
	if err != nil {
		return nil, false
	}
	views = append(views, loc.Path)
	var reads []string
	for _, v := range views {
		resolved := (&url.URL{Path: "/"}).ResolveReference(&url.URL{Path: v}).Path
		reads = append(reads, v, resolved)
	}
	return reads, true
}

// hideToken serves next, the answer to a path that holds a token, which
// shown, its pattern, names without it: its log records show shown as
// its path (httpx.MaskPath); no cache stores it, as storeNothing marks
// it; and it is sent with Referrer-Policy: no-referrer, so that no request
// its page leads to, a redirect's included, carries its URL.
func hideToken(next http.Handler, shown string) http.Handler {
	marked := storeNothing(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpx.MaskPath(r, shown)
		w.Header().Set("Referrer-Policy", "no-referrer")
		marked.ServeHTTP(w, r)
	})
}

// hideTokens serves next, hiding the token of every request to a path
// that holds one as hideToken does, whatever next answers it with, as
// the 404 page for a longer path under a token path's prefix, or the
// mux's 405 for another method. A path the mux would send to its cleaned
// form, as /a/../link/<token>, is answered with the 404 page instead, so
// that no redirect carries the token. It runs inside the cache policy,
// whose mark storeNothing sets.
func (s *Site) hideTokens(next http.Handler) http.Handler {
	hidden := make(map[string]http.Handler)
	unclean := make(map[string]http.Handler)
	for _, p := range TokenPaths() {
		hidden[p] = hideToken(next, p)
		unclean[p] = hideToken(http.HandlerFunc(s.notFound), p)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok := tokenPathOf(r.URL.Path)
		switch {
		case !ok:
			next.ServeHTTP(w, r)
		case cleanPath(r.URL.EscapedPath()) != r.URL.EscapedPath():
			unclean[p].ServeHTTP(w, r)
		default:
			hidden[p].ServeHTTP(w, r)
		}
	})
}

// cleanPath returns p as net/http's mux cleans a request's path before it
// matches it, and redirects a request to when it is another: with one /
// first, no dot segment and no doubled /, its trailing / kept.
func cleanPath(p string) string {
	if p == "" {
		return "/"
	}
	if p[0] != '/' {
		p = "/" + p
	}
	clean := path.Clean(p)
	if strings.HasSuffix(p, "/") && clean != "/" {
		clean += "/"
	}
	return clean
}
