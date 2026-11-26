// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import "net/http"

// storeNothing serves next, and marks its response as one no cache may
// store, whatever the cache policy's table would give it otherwise: for a
// page that shows what is the visitor's alone, or holds a token. The
// policy replaces any Cache-Control a handler sets, so the mark rides in
// the request's servedBy, as keepsOwnCaching's does. Outside the policy it
// marks nothing, and changes nothing.
func storeNothing(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if served, ok := r.Context().Value(servedByKey{}).(*servedBy); ok {
			served.storeNothing = true
		}
		next.ServeHTTP(w, r)
	})
}
