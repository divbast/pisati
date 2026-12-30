// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package httpx

import (
	"errors"
	"net/http"
)

// ByteLimit is how many bytes of body a request or a response may have.
// BodyLimit's zero ByteLimit allows none, as does a negative one.
type ByteLimit int64

// The limits Pisati's routes hold bodies to, by what a route accepts.
const (
	// FormLimit is for a form a browser posts: 64 KiB.
	FormLimit ByteLimit = 64 << 10
	// JSONLimit is for a JSON document: 1 MiB.
	JSONLimit ByteLimit = 1 << 20
	// CSPReportLimit is for a browser's report of a CSP violation: 16 KiB.
	CSPReportLimit ByteLimit = 16 << 10
	// PasskeyLimit is for a passkey ceremony: its options, asked for with
	// no body, and its response, the JSON of the browser's credential, which
	// a form posts, a few KB with attestation none: 64 KiB.
	PasskeyLimit ByteLimit = 64 << 10
	// PadLimit is for the pad's saves: a post's text at its cap,
	// form-encoded, which may take three times its bytes, and the other
	// fields: 1 MiB.
	PadLimit ByteLimit = 1 << 20
	// CheckLimit is for the editor check, which can carry two full posts
	// in a URL-encoded form: 2 MiB.
	CheckLimit ByteLimit = 2 << 20
	// CSSLimit is for the form that saves a blog's CSS: the CSS at its
	// cap, form-encoded: 256 KiB.
	CSSLimit ByteLimit = 256 << 10
	// ImportLimit is for the form that imports files: up to 100 files,
	// together at most this many bytes, with the form around them: 16 MiB.
	ImportLimit ByteLimit = 16 << 20
)

// BodyLimit holds a request's body to n bytes. A request that declares a
// Content-Length over n is answered by refuse as RefusedTooLarge before
// the handler runs. Any other body fails to read past n bytes with an
// *http.MaxBytesError, which the handler answers the same way by passing
// it to RefuseTooLarge. A nil refuse is a bug, and BodyLimit panics on it.
func BodyLimit(n ByteLimit, refuse Refuser) Middleware {
	if refuse == nil {
		panic("httpx.BodyLimit was given no Refuser, " + bug)
	}
	limit := max(int64(n), 0)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.ContentLength > limit {
				refuse.Refuse(w, r, RefusedTooLarge)
				return
			}
			// A copy, as a handler must not change the request it is given.
			limited := *r
			limited.Body = http.MaxBytesReader(w, r.Body, limit)
			next.ServeHTTP(w, &limited)
		})
	}
}

// RefuseTooLarge has refuse answer r as RefusedTooLarge, as BodyLimit
// answers a body it refuses, when err is or wraps the
// *http.MaxBytesError of reading r's body past its limit, and reports
// whether it did. A handler passes it any error from reading the body
// before it handles the error another way.
func RefuseTooLarge(w http.ResponseWriter, r *http.Request, err error, refuse Refuser) bool {
	if _, ok := errors.AsType[*http.MaxBytesError](err); !ok {
		return false
	}
	refuse.Refuse(w, r, RefusedTooLarge)
	return true
}
