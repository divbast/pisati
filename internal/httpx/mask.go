// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package httpx

import (
	"errors"
	"fmt"
	"net/http"
	"path"
	"slices"
	"strings"
)

// shownKey is the context key of a request's shownPath.
type shownKey struct{}

// shownPath is the path that a request's log records show in place of the
// one it was sent to, once MaskPath sets it: "" until then. RequestID
// puts one in each request's context, outside every layer that could set
// it, so that AccessLog and Recover, which read it once the handler has
// returned or panicked, see what the handler set. Only the goroutine that
// serves the request reads or writes it.
type shownPath struct {
	path string
}

// MaskPath has the records that AccessLog and Recover log of r show shown
// as its path, in place of the one r was sent to: for a route whose path
// holds a secret, such as a one-time link's token, shown is the route's
// pattern, which names the secret's place without it. A request that did
// not pass through RequestID has no place for it, and MaskPath changes
// nothing; a PathMask still masks its path by its prefix.
func MaskPath(r *http.Request, shown string) {
	if s, ok := r.Context().Value(shownKey{}).(*shownPath); ok {
		s.path = shown
	}
}

// PathMask is the paths whose last segment is a secret, each named by its
// pattern, as in /link/{token}: a path under the pattern's prefix, /link/,
// shows in AccessLog's and Recover's records as the pattern itself, all
// that follows the prefix left out, whatever answered it. So a request
// that never reached its route, as one refused before it, or one to a
// longer path under the prefix that no route takes, logs no secret
// either. The path is judged as net/http's mux judges it, decoded and
// cleaned, so an escape or a dot segment hides nothing. The zero
// PathMask masks no prefix, and masks only what MaskPath sets.
type PathMask struct {
	masked []maskedPrefix
}

// maskedPrefix is one of a PathMask's patterns: prefix, its path up to
// its last segment, and shown, the whole pattern.
type maskedPrefix struct {
	prefix, shown string
}

// NewPathMask returns the PathMask of patterns, or an error naming each
// that is not one: a path that starts with /, whose last segment is one
// wildcard, a name in braces, as in /link/{token}, and that holds no
// other brace.
func NewPathMask(patterns ...string) (PathMask, error) {
	var errs []error
	m := PathMask{masked: make([]maskedPrefix, 0, len(patterns))}
	for _, p := range patterns {
		cut := strings.LastIndexByte(p, '/')
		last := p[cut+1:]
		switch {
		case !strings.HasPrefix(p, "/"):
			errs = append(errs, fmt.Errorf("httpx.NewPathMask was given %q, which does not start with /", p))
		case len(last) < 3 || last[0] != '{' || last[len(last)-1] != '}' ||
			strings.ContainsAny(p[:cut+1], "{}") || strings.ContainsAny(last[1:len(last)-1], "{}/"):
			errs = append(errs, fmt.Errorf("httpx.NewPathMask was given %q, whose last segment is not one wildcard, "+
				"a name in braces, after a path that holds none", p))
		default:
			m.masked = append(m.masked, maskedPrefix{prefix: p[:cut+1], shown: p})
		}
	}
	if err := errors.Join(errs...); err != nil {
		return PathMask{}, err
	}
	return m, nil
}

// pathOf returns the path that a log record of r shows: what MaskPath
// set for it; else, when r's path, decoded and cleaned, lies under one of
// m's prefixes, with more after it, that prefix's pattern; else r's path.
func (m PathMask) pathOf(r *http.Request) string {
	if s, ok := r.Context().Value(shownKey{}).(*shownPath); ok && s.path != "" {
		return s.path
	}
	clean := path.Clean(r.URL.Path)
	if i := slices.IndexFunc(m.masked, func(p maskedPrefix) bool {
		return len(clean) > len(p.prefix) && strings.HasPrefix(clean, p.prefix)
	}); i >= 0 {
		return m.masked[i].shown
	}
	return r.URL.Path
}
