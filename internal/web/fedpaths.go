// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"net/http"
	"strings"

	"github.com/pisati-platform/pisati/internal/core/federation"
)

// documentPatterns are the paths of the federation's GET routes, as
// federation names them: the site's actor, a blog's actor, collections and
// objects, WebFinger and NodeInfo.
func documentPatterns() []string {
	return []string{
		federation.PathSiteActor, federation.PatternActor, federation.PatternOutbox, federation.PatternFollowers,
		federation.PatternFollowing, federation.PatternObject, federation.PathWebFinger, federation.PathNodeInfoWellKnown,
		federation.PathNodeInfo,
	}
}

// inboxPatterns are the paths of the two inboxes, the federation's POST
// routes: the site's and a blog's.
func inboxPatterns() []string {
	return []string{federation.PathSharedInbox, federation.PatternInbox}
}

// FederationRoute reports whether r is a request one of the federation's
// routes takes, by its method and its path as sent, escaped, as the mux
// matches it: a GET or HEAD of the site's actor, a blog's actor, its
// collections and its objects, WebFinger or NodeInfo, or a POST to an
// inbox. Each has a limiter of its own, so serve has the page limiter
// skip these, and these alone: another method to one of these paths, or a
// GET of an inbox, meets the page limiter as any request does. A wildcard
// of a route, such as a blog's public ID, matches any one segment that is
// not empty.
func FederationRoute(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead:
		return matchesAny(r.URL.EscapedPath(), documentPatterns())
	case http.MethodPost:
		return ServerPost(r)
	}
	return false
}

// ServerPost reports whether r is a POST that other servers send, which
// carries neither Sec-Fetch-Site nor Origin: a POST to an inbox, by its
// escaped path, as FederationRoute reads one. serve gives it to
// httpx.CrossOrigin, which lets such a POST through.
func ServerPost(r *http.Request) bool {
	return r.Method == http.MethodPost && matchesAny(r.URL.EscapedPath(), inboxPatterns())
}

// OneClickPost reports whether r is a POST to a newsletter's unsubscribe
// link, by its escaped path: what a mail client's server sends to
// unsubscribe in one click (RFC 8058), with neither Sec-Fetch-Site nor
// Origin. serve gives it to httpx.CrossOrigin, through HeaderlessPost,
// which lets such a POST through to the handler, and the handler refuses
// one whose form is not the one click. It is no federation route, so the
// page limiter still holds it.
func OneClickPost(r *http.Request) bool {
	return r.Method == http.MethodPost && matches(r.URL.EscapedPath(), unsubscribePattern)
}

// HeaderlessPost reports whether r is a POST that may come with neither
// Sec-Fetch-Site nor Origin: a server's POST to an inbox (ServerPost), or
// a mail client's server's one-click unsubscribe (OneClickPost). serve
// gives it to httpx.CrossOrigin.
func HeaderlessPost(r *http.Request) bool {
	return ServerPost(r) || OneClickPost(r)
}

// matchesAny reports whether path matches one of patterns, as
// FederationRoute reads them.
func matchesAny(path string, patterns []string) bool {
	for _, p := range patterns {
		if matches(path, p) {
			return true
		}
	}
	return false
}

// matches reports whether path has pattern's segments: each literal one
// the same, and each wildcard, {name}, any segment that is not empty.
func matches(path, pattern string) bool {
	got, want := strings.Split(path, "/"), strings.Split(pattern, "/")
	if len(got) != len(want) {
		return false
	}
	for i, w := range want {
		if strings.HasPrefix(w, "{") && strings.HasSuffix(w, "}") {
			if got[i] == "" {
				return false
			}
			continue
		}
		if got[i] != w {
			return false
		}
	}
	return true
}
