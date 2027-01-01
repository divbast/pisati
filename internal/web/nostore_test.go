// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/pisati-platform/pisati/internal/web"
)

// TestStoreNothing checks a route marked with web.StoreNothing is stored
// by no cache, whatever Cache-Control its handler sets and whatever the
// cache policy would otherwise give its answer, while the same handler
// unmarked gets the policy's public answer.
func TestStoreNothing(t *testing.T) {
	t.Parallel()

	for _, status := range []int{http.StatusOK, http.StatusNotFound} {
		page := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Cache-Control", "public, max-age=86400")
			w.WriteHeader(status)
		})
		for _, tc := range []struct {
			name string
			h    http.Handler
			want string
		}{
			{"unmarked", web.CachePolicy(page), publicPage},
			{"marked", web.CachePolicy(web.StoreNothing(page)), noStore},
		} {
			for _, method := range []string{http.MethodGet, http.MethodHead} {
				w := httptest.NewRecorder()
				tc.h.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), method, "/page", nil))
				when := tc.name + ", " + method + ", " + http.StatusText(status)
				if w.Code != status {
					t.Fatalf("%s: status %d, want %d", when, w.Code, status)
				}
				wantCache(t, w, tc.want, when)
				if tc.want == noStore && len(w.Header().Values("Vary")) != 0 {
					t.Errorf("%s: Vary %q on an answer no cache keeps", when, w.Header().Values("Vary"))
				}
			}
		}
	}

	// Outside the cache policy, the mark is no error, and changes nothing.
	w := httptest.NewRecorder()
	web.StoreNothing(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})).ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil))
	if w.Code != http.StatusNoContent {
		t.Errorf("status %d outside the policy, want the handler's 204", w.Code)
	}
}
