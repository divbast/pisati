// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package indieauth

import "net/url"

// CodeRequest preserves app-supplied values for comparison during redemption.
type CodeRequest struct{ Code, ClientID, RedirectURI, Verifier string }

// ParseCodeRequest leaves verifier checks to redemption, so a missing or
// incorrect verifier consumes the code just like any other failed proof.
func ParseCodeRequest(form url.Values) (CodeRequest, error) {
	if repeated(form) || form.Get("grant_type") == "" {
		return CodeRequest{}, &EndpointError{Code: ErrInvalidRequest, Description: invalidRequest}
	}
	if form.Get("grant_type") != "authorization_code" {
		return CodeRequest{}, &EndpointError{Code: ErrUnsupportedGrantType, Description: "Only the authorization_code grant is supported"}
	}
	if form.Get("code") == "" {
		return CodeRequest{}, &EndpointError{Code: ErrInvalidRequest, Description: invalidRequest}
	}
	return CodeRequest{
		Code:        form.Get("code"),
		ClientID:    form.Get("client_id"),
		RedirectURI: form.Get("redirect_uri"),
		Verifier:    form.Get("code_verifier"),
	}, nil
}

// ParseRevocation requires a single nonempty token.
func ParseRevocation(form url.Values) (string, error) {
	if repeated(form) || form.Get("token") == "" {
		return "", &EndpointError{Code: ErrInvalidRequest, Description: invalidRequest}
	}
	return form.Get("token"), nil
}
