// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package indieweb

import (
	"errors"
	"net/http"
	"runtime/debug"

	"github.com/pisati-platform/pisati/internal/httpx"
)

// recoverRequest logs a handler's panic, with what httpx.DescribePanic says
// of its value, which may hold a credential, and answers the server's error.
// It aborts an answer already begun, without passing the value to the outer
// logger.
func (s *server) recoverRequest(w *writer, r *http.Request) {
	if v := recover(); v != nil {
		if err, ok := v.(error); ok && errors.Is(err, http.ErrAbortHandler) {
			panic(http.ErrAbortHandler)
		}
		id, _ := httpx.RequestIDFrom(r.Context())
		s.d.Log.ErrorContext(r.Context(), "request handler crashed with a panic", "request_id", id, "route", r.URL.Path,
			"panic", httpx.DescribePanic(v), "stack", string(debug.Stack()))
		if w.wrote {
			panic(http.ErrAbortHandler)
		}
		refusal(w, r, http.StatusInternalServerError)
	}
}
