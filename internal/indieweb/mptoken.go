// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package indieweb

import (
	"errors"
	"net/http"
	"strings"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/apitoken"
)

func (s *server) mpToken(r *http.Request, token string) (app.TokenCaller, error) {
	var none app.TokenCaller
	header := r.Header.Values("Authorization")
	if len(header) > 1 {
		return none, invalid("The request is not valid")
	}
	if len(header) == 1 {
		scheme, value, ok := strings.Cut(header[0], " ")
		if ok && strings.EqualFold(scheme, "Bearer") {
			token = strings.TrimLeft(value, " ")
		}
	}
	if _, ok := apitoken.ParseSecret(token); !ok {
		return none, s.badToken(r)
	}
	caller, err := s.d.Tokens.CallerFor(r.Context(), token, app.SurfaceMicropub)
	if _, bad := errors.AsType[*app.UnauthenticatedError](err); bad {
		return none, s.badToken(r)
	}
	if err != nil {
		return none, err
	}
	if wait, ok := s.d.ByToken.AdmitKey(s.d.Tokens.Info(caller).PublicID.String()); !ok {
		return none, &app.RateLimitedError{RetryAfter: wait}
	}
	return caller, nil
}

func (s *server) badToken(r *http.Request) error {
	if wait, ok := s.d.ByBadToken.Admit(r, s.d.ClientIP); !ok {
		return &app.RateLimitedError{RetryAfter: wait}
	}
	return &app.UnauthenticatedError{}
}

func (c mpCall) may(act apitoken.Action) bool {
	return apitoken.May(c.caller.Grant(), act, apitoken.AnyBlog{}) == apitoken.Allowed
}
