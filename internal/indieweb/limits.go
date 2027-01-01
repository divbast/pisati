// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package indieweb

import (
	"errors"
	"io"
	"mime"
	"net/http"
	"net/url"

	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/indieauth"
)

func (s *server) post(w http.ResponseWriter, r *http.Request) {
	if wait, ok := s.d.ByAddress.Admit(r, s.d.ClientIP); !ok {
		httpx.RefuseTooMany(w, r, wait, Refuser{})
		return
	}
	httpx.BodyLimit(httpx.FormLimit, Refuser{})(http.HandlerFunc(s.form)).ServeHTTP(w, r)
}

func (s *server) form(w http.ResponseWriter, r *http.Request) {
	// Read only the bounded body. The query must never supply a credential.
	body, err := io.ReadAll(r.Body)
	if httpx.RefuseTooLarge(w, r, err, Refuser{}) {
		return
	}
	media, _, parseErr := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || parseErr != nil || media != "application/x-www-form-urlencoded" {
		refusal(w, r, http.StatusBadRequest)
		return
	}
	form, err := url.ParseQuery(string(body))
	if err != nil {
		refusal(w, r, http.StatusBadRequest)
		return
	}
	if r.URL.Path == RevokePath {
		s.revoke(w, r, form)
		return
	}
	req, err := indieauth.ParseCodeRequest(form)
	if err != nil {
		if e, ok := errors.AsType[indieauth.EndpointError](err); ok {
			oauthError(w, http.StatusBadRequest, e)
			return
		}
		s.failed(w, r, err)
		return
	}
	if r.URL.Path == AuthorizePath {
		s.exchange(w, r, req)
		return
	}
	s.token(w, r, req)
}
