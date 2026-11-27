// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package httpx

import (
	"net/http"

	"github.com/divbast/pisati/internal/config"
)

// CrossOrigin refuses a browser's request from another origin by any
// method but GET, HEAD or OPTIONS: one its Sec-Fetch-Site says is
// cross-site or same-site, or, from a browser too old to send that, one
// whose Origin is not its Host. It is http.CrossOriginProtection, with
// base's origin trusted too, since a reverse proxy may pass another Host.
// A refused request gets 403 with a generic body and Cache-Control:
// no-store, as the refusal answers that request alone, and never reaches
// the handler. So is a request by any of those methods with neither header:
// a browser sends at least one of them, so a request with neither is not
// one it made, and passes no check. GET, HEAD and OPTIONS pass whatever
// they carry.
//
// The zero BaseURL is a bug, since config.Load never returns one, and
// CrossOrigin panics on it.
func CrossOrigin(base config.BaseURL) Middleware {
	p := http.NewCrossOriginProtection()
	// Every BaseURL but the zero one is an origin, which this accepts.
	// The panic leaves err out: net/http's text quotes the origin, and a
	// URL is never shown.
	if err := p.AddTrustedOrigin(base.String()); err != nil {
		panic("httpx.CrossOrigin was given a base URL that net/http does not take as an origin, " + bug +
			": config.Load never gives one")
	}
	p.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
	}))
	check := p.Handler
	return func(next http.Handler) http.Handler {
		guarded := check(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !safeMethod(r.Method) && r.Header.Get("Sec-Fetch-Site") == "" && r.Header.Get("Origin") == "" {
				w.Header().Set("Cache-Control", "no-store")
				http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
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
