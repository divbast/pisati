// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package httpx

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
)

// requestIDKey is the context key of a request's ID.
type requestIDKey struct{}

// RequestID gives every request an ID of its own: 128 bits from
// crypto/rand, as 32 lower-case hex digits. It never takes one from the
// request, whatever its headers say, so a client cannot choose the ID its
// log lines carry. It sets the ID as the response's X-Request-ID, and in
// the request's context, where RequestIDFrom finds it. It also puts in
// the context the place where MaskPath records the path that the
// request's log records show, so RequestID comes before AccessLog and
// Recover, as the outermost layer.
func RequestID() Middleware {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b := random128()
			id := hex.EncodeToString(b[:])
			w.Header().Set("X-Request-ID", id)
			ctx := context.WithValue(r.Context(), requestIDKey{}, id)
			next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, shownKey{}, &shownPath{})))
		})
	}
}

// RequestIDFrom returns the ID RequestID gave the request ctx belongs to,
// and whether there is one: a context that did not pass through RequestID
// has none.
func RequestIDFrom(ctx context.Context) (string, bool) {
	id, ok := ctx.Value(requestIDKey{}).(string)
	return id, ok
}

// LogRequestIDs returns a handler that passes each record to h, with
// the ID RequestID gave the request whose context the record is logged
// with, as request_id, when there is one: so that the lines code outside
// this package logs of a request can be matched to its access line.
func LogRequestIDs(h slog.Handler) slog.Handler {
	return requestIDs{inner: h}
}

// requestIDs is LogRequestIDs' handler, over inner.
type requestIDs struct {
	inner slog.Handler
}

func (h requestIDs) Enabled(ctx context.Context, l slog.Level) bool {
	return h.inner.Enabled(ctx, l)
}

func (h requestIDs) Handle(ctx context.Context, r slog.Record) error {
	if id, ok := RequestIDFrom(ctx); ok {
		r = r.Clone()
		r.AddAttrs(slog.String("request_id", id))
	}
	return h.inner.Handle(ctx, r)
}

func (h requestIDs) WithAttrs(attrs []slog.Attr) slog.Handler {
	return requestIDs{inner: h.inner.WithAttrs(attrs)}
}

func (h requestIDs) WithGroup(name string) slog.Handler {
	return requestIDs{inner: h.inner.WithGroup(name)}
}

// random128 returns 128 bits from crypto/rand.
func random128() [16]byte {
	var b [16]byte
	// Read never returns an error: it crashes the program instead.
	rand.Read(b[:])
	return b
}
