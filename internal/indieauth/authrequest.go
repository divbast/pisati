// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package indieauth

import (
	"net/url"
	"strings"
)

// Limits on the number and size of requested OAuth scope tokens.
const (
	MaxScopes     = 20
	MaxScopeChars = 64
)

// AuthRequest holds the checked authorization parameters. Me is only a hint.
type AuthRequest struct {
	ClientID             ClientID
	Redirect             Redirect
	State, Challenge, Me string
	Scopes               []string
}

// ParseAddresses checks the two required addresses before the app is consulted.
func ParseAddresses(q url.Values) (ClientID, Redirect, error) {
	if len(q["client_id"]) > 1 {
		return ClientID{}, Redirect{}, &PageError{Why: FaultClientID}
	}
	if len(q["redirect_uri"]) > 1 {
		return ClientID{}, Redirect{}, &PageError{Why: FaultRedirect}
	}
	if q.Get("client_id") == "" || q.Get("redirect_uri") == "" {
		return ClientID{}, Redirect{}, &PageError{Why: FaultMissing}
	}
	c, err := ParseClientID(q.Get("client_id"))
	if err != nil {
		return ClientID{}, Redirect{}, &PageError{Why: FaultClientID}
	}
	r, err := ParseRedirect(q.Get("redirect_uri"))
	if err != nil {
		return ClientID{}, Redirect{}, &PageError{Why: FaultRedirect}
	}
	return c, r, nil
}

func repeated(q url.Values) bool {
	for _, values := range q {
		if len(values) > 1 {
			return true
		}
	}
	return false
}

// ParseAuthRequest returns a PageError for address faults and a RedirectError
// for other faults. It does not establish ownership of the return URL.
func ParseAuthRequest(q url.Values) (AuthRequest, error) {
	c, r, err := ParseAddresses(q)
	if err != nil {
		return AuthRequest{}, err
	}
	if repeated(q) {
		return AuthRequest{}, &RedirectError{Code: ErrInvalidRequest, Description: invalidRequest}
	}
	if q.Get("response_type") != "code" {
		return AuthRequest{}, &RedirectError{Code: ErrUnsupportedResponseType, Description: "Only the code response type is supported"}
	}
	challenge := q.Get("code_challenge")
	if !validPKCE(challenge) || q.Get("code_challenge_method") != "S256" {
		return AuthRequest{}, &RedirectError{Code: ErrInvalidRequest, Description: "A code challenge with the S256 method is needed"}
	}
	if len(q["state"]) != 1 {
		return AuthRequest{}, &RedirectError{Code: ErrInvalidRequest, Description: invalidRequest}
	}
	scopes, ok := parseScopes(q.Get("scope"))
	if !ok {
		return AuthRequest{}, &RedirectError{Code: ErrInvalidScope, Description: "The scopes are not valid"}
	}
	return AuthRequest{ClientID: c, Redirect: r, State: q.Get("state"), Challenge: challenge, Me: q.Get("me"), Scopes: scopes}, nil
}

func parseScopes(s string) ([]string, bool) {
	if s == "" {
		return nil, true
	}
	var scopes []string
	for scope := range strings.SplitSeq(s, " ") {
		if len(scopes) >= MaxScopes || scope == "" || len(scope) > MaxScopeChars {
			return nil, false
		}
		// RFC 6749 section 3.3 restricts tokens to printable ASCII excluding
		// spaces, double quotes and backslashes.
		for _, c := range scope {
			if c < '!' || c > '~' || c == '"' || c == '\\' {
				return nil, false
			}
		}
		scopes = append(scopes, scope)
	}
	return scopes, true
}
