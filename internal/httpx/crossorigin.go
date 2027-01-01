// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package httpx

import (
	"net/http"

	"github.com/pisati-platform/pisati/internal/config"
)

// CrossOrigin refuses a browser's request from another origin by any
// method but GET, HEAD or OPTIONS: one its Sec-Fetch-Site says is
// cross-site or same-site, or, from a browser too old to send that, one
// whose Origin is not its Host. It is http.CrossOriginProtection, with
// base's origin trusted too, since a reverse proxy may pass another Host.
// A refused request gets Cache-Control: no-store, as the refusal answers
// that request alone, and refuse's answer to RefusedCrossOrigin, and
// never reaches the handler. So is a request by any of those methods with neither
// header: a browser sends at least one of them, so a request with neither
// is not one it made, and is refused. GET, HEAD and OPTIONS pass whatever
// they carry.
//
// headerless names the requests that programs send, which carry neither
// header, as another server's delivery to an inbox does, or a call of the
// API: it is asked of every request by a method but GET, HEAD or OPTIONS
// that carries neither header, and such a request it names passes, by
// whatever method. Every other rule holds for it: one that says it is
// cross-site or same-site, or carries an Origin that is not the site's,
// is refused as any other. A nil headerless names none.
//
// The zero BaseURL is a bug, since config.Load never returns one, and so
// is a nil refuse: CrossOrigin panics on either.
func CrossOrigin(base config.BaseURL, refuse Refuser, headerless func(*http.Request) bool) Middleware {
	if refuse == nil {
		panic("httpx.CrossOrigin was given no Refuser, " + bug)
	}
	p := http.NewCrossOriginProtection()
	// Every BaseURL but the zero one is an origin, which this accepts.
	// The panic leaves err out: net/http's text quotes the origin, and a
	// URL is never shown.
	if err := p.AddTrustedOrigin(base.String()); err != nil {
		panic("httpx.CrossOrigin was given a base URL that net/http does not take as an origin, " + bug +
			": config.Load never gives one")
	}
	deny := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		refuse.Refuse(w, r, RefusedCrossOrigin)
	})
	p.SetDenyHandler(deny)
	check := p.Handler
	return func(next http.Handler) http.Handler {
		guarded := check(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !safeMethod(r.Method) && r.Header.Get("Sec-Fetch-Site") == "" && r.Header.Get("Origin") == "" {
				if headerless != nil && headerless(r) {
					next.ServeHTTP(w, r)
					return
				}
				deny.ServeHTTP(w, r)
				return
			}
			guarded.ServeHTTP(w, r)
		})
	}
}

// safeMethod reports whether m is one http.CrossOriginProtection lets
// through whatever the request carries.
func safeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}
