// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package indieweb

import (
	"net/http"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/indieauth"
)

func profile(p *app.BlogProfile) *indieauth.Profile {
	if p == nil {
		return nil
	}
	return &indieauth.Profile{Name: p.Name, URL: p.URL}
}

func (s *server) exchange(w http.ResponseWriter, r *http.Request, req indieauth.CodeRequest) {
	me, p, err := s.d.Apps.RedeemProfile(r.Context(), req)
	if err != nil {
		s.exchangeError(w, r, err)
		return
	}
	data, err := (indieauth.ProfileAnswer{Me: me, Profile: profile(p)}).JSON()
	if err != nil {
		s.failed(w, r, err)
		return
	}
	answer(w, http.StatusOK, data)
}
