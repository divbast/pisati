// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package indieweb

import (
	"net/http"
	"net/url"

	"github.com/pisati-platform/pisati/internal/indieauth"
)

func (s *server) revoke(w http.ResponseWriter, r *http.Request, form url.Values) {
	token, err := indieauth.ParseRevocation(form)
	if err != nil {
		refusal(w, r, http.StatusBadRequest)
		return
	}
	if err := s.d.Tokens.RevokePresented(r.Context(), token); err != nil {
		s.failed(w, r, err)
		return
	}
	w.WriteHeader(http.StatusOK)
}
