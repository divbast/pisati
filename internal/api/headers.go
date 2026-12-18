// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package api

import (
	"net/http"
	"strings"
)

// sealHeader gives h the headers every answer of the API carries, and
// takes from it every header none may: a CORS header, which the generated
// server writes on a 201 and an OPTIONS though the API allows no other
// origin, the headers that go with them, and a cookie, which no call of
// the API ever sets.
func sealHeader(h http.Header) {
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
	for name := range h {
		if strings.HasPrefix(name, "Access-Control-") {
			h.Del(name)
		}
	}
	h.Del("Accept-Post")
	h.Del("Accept-Patch")
	h.Del("Set-Cookie")
}

// apiWriter is the writer every answer of the API goes through: it seals
// the header as the answer starts, whatever wrote to it before, and knows
// whether the answer has started, as the recover middleware must.
type apiWriter struct {
	http.ResponseWriter
	wrote bool
}

func (a *apiWriter) WriteHeader(code int) {
	if !a.wrote {
		a.wrote = true
		sealHeader(a.Header())
	}
	a.ResponseWriter.WriteHeader(code)
}

func (a *apiWriter) Write(b []byte) (int, error) {
	if !a.wrote {
		a.WriteHeader(http.StatusOK)
	}
	return a.ResponseWriter.Write(b)
}

// Unwrap returns the writer a wraps, as http.ResponseController needs.
func (a *apiWriter) Unwrap() http.ResponseWriter {
	return a.ResponseWriter
}
