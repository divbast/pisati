// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/pisati-platform/pisati/internal/api/apigen"
	"github.com/pisati-platform/pisati/internal/app"
)

// errNoCall is a context that did not come through front, which is a
// bug.
var errNoCall = errors.New("an API call has no call in its context")

// HandleBearerAuth finds the caller the call's token is, and keeps it in
// the call: what the token may do is the use case's to check, never the
// generated server's. A header that is not exactly one, starting with
// "Bearer " and then the token, and a token that is no live one, all
// spend from the call's address's budget of calls with no token that
// works, and are answered as no token is; a token that works spends from
// its own budget.
func (s *service) HandleBearerAuth(ctx context.Context, _ apigen.OperationName, t apigen.BearerAuth) (
	context.Context, error,
) {
	c := callOf(ctx)
	if c == nil {
		return ctx, errNoCall
	}
	if !oneBearer(c.r.Header, t.Token) {
		return ctx, s.badToken(c)
	}
	caller, err := s.d.Tokens.Caller(ctx, t.Token)
	if _, ok := errors.AsType[*app.UnauthenticatedError](err); ok {
		return ctx, s.badToken(c)
	}
	if err != nil {
		return ctx, err
	}
	if err := s.admitToken(caller); err != nil {
		return ctx, err
	}
	c.caller, c.authed = caller, true
	return ctx, nil
}

// oneBearer reports whether h holds one Authorization header, which is
// "Bearer " and token: the generated server finds the token in the first
// header whose scheme is bearer in any case, after any spaces.
func oneBearer(h http.Header, token string) bool {
	v := h.Values("Authorization")
	return len(v) == 1 && v[0] == "Bearer "+token && token != ""
}

// callerOf returns the caller of the call ctx is of, which the security
// handler found before any operation runs.
func callerOf(ctx context.Context) (app.TokenCaller, error) {
	c := callOf(ctx)
	if c == nil || !c.authed {
		return app.TokenCaller{}, errNoCall
	}
	return c.caller, nil
}
