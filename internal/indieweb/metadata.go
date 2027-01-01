// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package indieweb

import (
	"net/http"

	"github.com/pisati-platform/pisati/internal/indieauth"
)

func (s *server) metadata(w *writer, r *http.Request) {
	base := s.d.Apps.Issuer()
	data, err := (indieauth.Metadata{
		Issuer: base, AuthorizationEndpoint: base + AuthorizePath, TokenEndpoint: base + TokenPath, RevocationEndpoint: base + RevokePath,
		Scopes: []string{"read", "create", "update", "delete", "draft"},
	}).JSON()
	if err != nil {
		s.failed(w, r, err)
		return
	}
	w.public = true
	answer(w, http.StatusOK, data)
}
