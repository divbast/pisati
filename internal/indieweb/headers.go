// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package indieweb

import (
	"net/http"
	"strings"

	"github.com/pisati-platform/pisati/internal/httpx"
)

// Seal the headers when the response starts, including on outer refusals.
type writer struct {
	http.ResponseWriter
	wrote, public bool
}

func newWriter(w http.ResponseWriter, r *http.Request) *writer {
	httpx.WithCSP(r.Context(), (*httpx.CSP).DataOnly)
	return &writer{ResponseWriter: w}
}

func (w *writer) WriteHeader(status int) {
	if w.wrote {
		return
	}
	w.wrote = true
	h := w.Header()
	for name := range h {
		if strings.HasPrefix(name, "Access-Control-") {
			h.Del(name)
		}
	}
	h.Del("Set-Cookie")
	h.Set("Cache-Control", "no-store")
	if w.public && status == http.StatusOK {
		h.Set("Cache-Control", "public, max-age=300")
	}
	h.Set("Content-Security-Policy", httpx.DataOnlyPolicy)
	h.Set("X-Content-Type-Options", "nosniff")
	w.ResponseWriter.WriteHeader(status)
}

func (w *writer) Write(b []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap exposes the underlying writer to http.ResponseController.
func (w *writer) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func answer(w http.ResponseWriter, status int, data []byte) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if _, err := w.Write(data); err != nil {
		panic(http.ErrAbortHandler)
	}
}
