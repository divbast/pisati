// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package indieauth

import "encoding/json"

// PageFault identifies a failure that prevents redirection.
type PageFault uint8

// Page faults distinguish missing addresses from invalid ones.
const (
	FaultMissing PageFault = iota + 1
	FaultClientID
	FaultRedirect
)

// PageError requires a local error page.
type PageError struct{ Why PageFault }

// Error reports a failure without echoing the request.
func (e *PageError) Error() string { return "invalid IndieAuth addresses" }

// ErrorCode is a protocol error identifier.
type ErrorCode string

// OAuth error identifiers used by IndieAuth.
const (
	ErrInvalidRequest          ErrorCode = "invalid_request"
	ErrAccessDenied            ErrorCode = "access_denied"
	ErrUnsupportedResponseType ErrorCode = "unsupported_response_type"
	ErrInvalidScope            ErrorCode = "invalid_scope"
	ErrInvalidGrant            ErrorCode = "invalid_grant"
	ErrUnsupportedGrantType    ErrorCode = "unsupported_grant_type"
	ErrServerError             ErrorCode = "server_error"
	ErrTemporarilyUnavailable  ErrorCode = "temporarily_unavailable"
)

const invalidRequest = "The request is not valid"

// RedirectError can be sent to an already verified return URL.
type RedirectError struct {
	Code        ErrorCode
	Description string
}

// Error returns the public error description.
func (e *RedirectError) Error() string { return e.Description }

// EndpointError is an OAuth error for a direct response.
type EndpointError struct {
	Code        ErrorCode `json:"error"`
	Description string    `json:"error_description"`
}

// Error returns the public error description.
func (e EndpointError) Error() string { return e.Description }

// JSON encodes an endpoint error.
func (e EndpointError) JSON() ([]byte, error) { return json.Marshal(e) }
