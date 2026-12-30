// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package indieauth

import (
	"encoding/json"
	"net/url"
	"strings"
	"time"
)

// ErrorRedirect returns an authorization failure with issuer, and state
// unless the request had none.
func ErrorRedirect(r ApprovedRedirect, code ErrorCode, description, state, issuer string) string {
	return redirect(r, url.Values{"error": {string(code)}, "error_description": {description}}, state, issuer)
}

// CodeRedirect returns an authorization success with issuer, and state
// unless the request had none.
func CodeRedirect(r ApprovedRedirect, code, state, issuer string) string {
	return redirect(r, url.Values{"code": {code}}, state, issuer)
}

func redirect(r ApprovedRedirect, params url.Values, state, issuer string) string {
	params.Set("iss", issuer)
	if state != "" {
		params.Set("state", state)
	}
	return r.to.with(params)
}

// Profile exposes the public blog name and address.
type Profile struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// ProfileAnswer identifies the blog without granting access.
type ProfileAnswer struct {
	Me      string   `json:"me"`
	Profile *Profile `json:"profile,omitempty"`
}

// JSON omits the profile unless granted.
func (a ProfileAnswer) JSON() ([]byte, error) { return json.Marshal(a) }

// TokenAnswer describes the access granted to an app.
type TokenAnswer struct {
	AccessToken string
	Scopes      []string
	ExpiresIn   time.Duration
	Me          string
	Profile     *Profile
}

// JSON reports the lifetime in whole seconds.
func (a TokenAnswer) JSON() ([]byte, error) {
	//nolint:gosec // G117: RFC 6749 section 5.1 requires the access token in this response to the app.
	return json.Marshal(struct {
		AccessToken string   `json:"access_token"`
		TokenType   string   `json:"token_type"`
		Scope       string   `json:"scope"`
		ExpiresIn   int64    `json:"expires_in"`
		Me          string   `json:"me"`
		Profile     *Profile `json:"profile,omitempty"`
	}{a.AccessToken, "Bearer", strings.Join(a.Scopes, " "), int64(a.ExpiresIn / time.Second), a.Me, a.Profile})
}
