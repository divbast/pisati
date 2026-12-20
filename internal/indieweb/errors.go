// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package indieweb

import (
	"errors"
	"net/http"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/indieauth"
	"github.com/divbast/pisati/internal/micropub"
)

func (s *server) failed(w http.ResponseWriter, r *http.Request) {
	s.d.Log.ErrorContext(r.Context(), "writing app request failed", "route", r.URL.Path, "code", indieauth.ErrServerError)
	refusal(w, r, http.StatusInternalServerError)
}

func (s *server) exchangeError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, app.ErrBadCode) {
		oauthError(w, http.StatusBadRequest, indieauth.EndpointError{Code: indieauth.ErrInvalidGrant, Description: "The code is not valid"})
		return
	}
	s.failed(w, r)
}

func oauthError(w http.ResponseWriter, status int, e indieauth.EndpointError) {
	data, err := e.JSON()
	if err != nil {
		panic("cannot encode an OAuth error")
	}
	answer(w, status, data)
}

func refusal(w http.ResponseWriter, r *http.Request, status int) {
	e := indieauth.EndpointError{Code: indieauth.ErrInvalidRequest, Description: "The request is not valid"}
	switch status {
	case http.StatusForbidden:
		e.Description = "Requests from web pages on other sites are not accepted"
	case http.StatusRequestEntityTooLarge:
		e.Description = "The request is too large"
	case http.StatusTooManyRequests:
		e.Code, e.Description = indieauth.ErrTemporarilyUnavailable, "Too many requests"
	case http.StatusInternalServerError:
		e.Code, e.Description = indieauth.ErrServerError, "Something went wrong on the server"
	}
	if r.URL.Path != MicropubPath {
		oauthError(w, status, e)
		return
	}
	code := micropub.ErrorCode(e.Code)
	if status == http.StatusForbidden {
		code = micropub.ErrForbidden
	}
	mpError(w, status, code, e.Description)
}

func mpError(w http.ResponseWriter, status int, code micropub.ErrorCode, line string) {
	data, err := (micropub.Error{Code: code, Description: line}).JSON()
	if err != nil {
		panic("cannot encode a Micropub error")
	}
	answer(w, status, data)
}
