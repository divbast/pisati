// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package indieweb

import (
	"net/http"
	"slices"
	"strings"
)

// Protocol endpoints served beside the website.
const (
	MetadataPath  = "/.well-known/oauth-authorization-server"
	AuthorizePath = "/_/indieauth/authorize"
	TokenPath     = "/_/indieauth/token"
	RevokePath    = "/_/indieauth/revoke"
	MicropubPath  = "/_/micropub"
)

// Under leaves the authorization page and the consent form to the website.
func Under(r *http.Request) bool {
	switch r.URL.Path {
	case MetadataPath, TokenPath, RevokePath, MicropubPath:
		return true
	case AuthorizePath:
		return r.Method == http.MethodPost
	}
	return false
}

func allow(w http.ResponseWriter, r *http.Request, methods ...string) bool {
	if slices.Contains(methods, r.Method) {
		return true
	}
	w.Header().Set("Allow", strings.Join(methods, ", "))
	refusal(w, r, http.StatusMethodNotAllowed)
	return false
}
