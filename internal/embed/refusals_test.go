// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package embed_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/pisati-platform/pisati/internal/embed"
	"github.com/pisati-platform/pisati/internal/httpx"
)

type website struct{}

func (website) Refuse(w http.ResponseWriter, _ *http.Request, why httpx.Refusal) {
	w.Header().Set("Content-Type", "text/html")
	w.WriteHeader(why.Status())
}

func TestEmbedRefusals(t *testing.T) {
	t.Parallel()
	f := embed.Refusals(website{})
	for path, kind := range map[string]string{"/_/oembed": "application/json", "/_/embed/uma/title": "application/json", "/_/embedded": "text/html", "/_/oembed/else": "text/html"} {
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil)
		w := httptest.NewRecorder()
		w.Header().Set("Retry-After", "12")
		f.Refuse(w, r, httpx.RefusedTooMany)
		if w.Code != 429 || w.Header().Get("Content-Type") != kind || w.Header().Get("Retry-After") != "12" {
			t.Error(path, w.Code, w.Header())
		}
	}
}
