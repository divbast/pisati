// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"net/http"
	"strings"

	"github.com/divbast/pisati/internal/core/federation"
)

// federationPatterns are the paths of the federation's routes, as
// federation names them: the site's actor and its inbox, a blog's actor,
// inbox, collections and objects, WebFinger and NodeInfo.
func federationPatterns() []string {
	return []string{
		federation.PathSiteActor, federation.PathSharedInbox, federation.PatternActor, federation.PatternInbox,
		federation.PatternOutbox, federation.PatternFollowers, federation.PatternFollowing, federation.PatternObject,
		federation.PathWebFinger, federation.PathNodeInfoWellKnown, federation.PathNodeInfo,
	}
}

// inboxPatterns are the paths of the two inboxes: the site's and a blog's.
func inboxPatterns() []string {
	return []string{federation.PathSharedInbox, federation.PatternInbox}
}

// FederationPath reports whether path, a request's path, is one of the
// federation's routes: the site's actor, the inboxes, a blog's actor, its
// collections and its objects, WebFinger and NodeInfo. Each has a limiter
// of its own, so serve has the page limiter skip them. A wildcard of a
// route, such as a blog's public ID, matches any one segment that is not
// empty; any other path, one with a segment more or less among them, is
// not one.
func FederationPath(path string) bool {
	return matchesAny(path, federationPatterns())
}

// InboxPath reports whether path is one of the two inboxes, the site's
// or a blog's, as FederationPath reads a path.
func InboxPath(path string) bool {
	return matchesAny(path, inboxPatterns())
}

// ServerPost reports whether r is a POST that other servers send, which
// carries neither Sec-Fetch-Site nor Origin: a POST to an inbox. serve
// gives it to httpx.CrossOrigin, which lets such a POST through.
func ServerPost(r *http.Request) bool {
	return r.Method == http.MethodPost && InboxPath(r.URL.Path)
}

// matchesAny reports whether path matches one of patterns, as
// FederationPath reads them.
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
