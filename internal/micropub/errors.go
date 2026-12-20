// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package micropub

import (
	"encoding/json/v2"
	"net/http"
)

// ErrorCode identifies a Micropub refusal.
type ErrorCode string

// Micropub error responses.
const (
	ErrInvalidRequest    ErrorCode = "invalid_request"
	ErrUnauthorized      ErrorCode = "unauthorized"
	ErrForbidden         ErrorCode = "forbidden"
	ErrInsufficientScope ErrorCode = "insufficient_scope"
)

// Error is an endpoint error safe to send to the client.
type Error struct {
	Code        ErrorCode `json:"error"`
	Description string    `json:"error_description"`
}

func (e Error) Error() string { return string(e.Code) }

// JSON returns the Micropub error object.
func (e Error) JSON() ([]byte, error) { return json.Marshal(e) }

// Status returns the HTTP status for this error.
func (c ErrorCode) Status() int {
	switch c {
	case ErrInvalidRequest:
		return http.StatusBadRequest
	case ErrUnauthorized, ErrInsufficientScope:
		return http.StatusUnauthorized
	case ErrForbidden:
		return http.StatusForbidden
	}
	return http.StatusInternalServerError
}

func invalid() error { return Error{ErrInvalidRequest, "The request is not valid"} }
