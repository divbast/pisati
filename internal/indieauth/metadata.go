// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package indieauth

import "encoding/json"

// Metadata describes the server's public endpoints and available scopes.
type Metadata struct {
	Issuer                string   `json:"issuer"`
	AuthorizationEndpoint string   `json:"authorization_endpoint"`
	TokenEndpoint         string   `json:"token_endpoint"`
	RevocationEndpoint    string   `json:"revocation_endpoint"`
	Scopes                []string `json:"scopes_supported"`
}

// JSON advertises only the supported authorization flow and methods.
func (m Metadata) JSON() ([]byte, error) {
	return json.Marshal(struct {
		Metadata
		ChallengeMethods  []string `json:"code_challenge_methods_supported"`
		ResponseTypes     []string `json:"response_types_supported"`
		GrantTypes        []string `json:"grant_types_supported"`
		IssuerParameter   bool     `json:"authorization_response_iss_parameter_supported"`
		TokenMethods      []string `json:"token_endpoint_auth_methods_supported"`
		RevocationMethods []string `json:"revocation_endpoint_auth_methods_supported"`
	}{m, []string{"S256"}, []string{"code"}, []string{"authorization_code"}, true, []string{"none"}, []string{"none"}})
}
