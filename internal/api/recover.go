// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"runtime"
	"runtime/debug"
)

// serveRecovering serves r, whose context is ctx and which route names, through next, and answers
// a panic in it with a problem, as httpx.Recover answers one with a page:
// logged, by route and never by path, and, when the answer has started,
// aborted instead.
func (s *service) serveRecovering(ctx context.Context, w *apiWriter, r *http.Request, route string,
	next http.Handler,
) {
	defer func() {
		v := recover()
		if v == nil {
			return
		}
		// net/http aborts the response without a log line for
		// http.ErrAbortHandler alone.
		if err, ok := v.(error); ok && errors.Is(err, http.ErrAbortHandler) {
			panic(http.ErrAbortHandler)
		}
		s.d.Log.ErrorContext(ctx, "request handler crashed with a panic", "request_id", requestID(ctx),
			"method", r.Method, "route", route, "panic", describePanic(v), "stack", string(debug.Stack()))
		if w.wrote {
			panic(http.ErrAbortHandler)
		}
		writeProblem(w, serverProblem())
	}()
	next.ServeHTTP(w, r)
}

// describePanic returns what the log says of a panic's value v: the
// message of a runtime error, which holds nothing of a request, and only
// the type of anything else, which might.
func describePanic(v any) string {
	if err, ok := v.(runtime.Error); ok {
		return err.Error()
	}
	return fmt.Sprintf("a value of type %T", v)
}
