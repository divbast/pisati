// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package indieweb

import (
	"net/http"

	"github.com/pisati-platform/pisati/internal/indieauth"
)

func (s *server) token(w http.ResponseWriter, r *http.Request, req indieauth.CodeRequest) {
	got, err := s.d.Apps.Redeem(r.Context(), req)
	if err != nil {
		s.exchangeError(w, r, err)
		return
	}
	var scopes []string
	for _, sc := range got.Scopes.List() {
		scopes = append(scopes, sc.String())
	}
	data, err := (indieauth.TokenAnswer{
		AccessToken: got.Secret.Reveal(), Scopes: scopes,
		ExpiresIn: got.ExpiresIn, Me: got.Me, Profile: profile(got.Profile),
	}).JSON()
	if err != nil {
		s.failed(w, r, err)
		return
	}
	w.Header().Set("Pragma", "no-cache")
	answer(w, http.StatusOK, data)
}
