// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package httpx_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/httpx"
)

func TestPermissionsDelegate(t *testing.T) {
	t.Parallel()

	delegated := func(list string) string {
		p := wantPermissionsPolicy
		for _, f := range []string{"encrypted-media", "fullscreen", "picture-in-picture"} {
			p = strings.Replace(p, f+"=()", f+"=("+list+")", 1)
		}
		return p
	}
	vimeo := origins(t, "https://player.vimeo.com")
	tests := []struct {
		name  string
		widen func(*httpx.Permissions)
		want  string
	}{
		{name: "no call", want: wantPermissionsPolicy},
		{
			name: "one frame", widen: func(p *httpx.Permissions) { p.DelegateToFrames(vimeo) },
			want: delegated(`"https://player.vimeo.com"`),
		},
		{
			name: "two frames, each once, sorted", widen: func(p *httpx.Permissions) {
				p.DelegateToFrames(origins(t, "https://w.soundcloud.com", "https://player.vimeo.com"))
				p.DelegateToFrames(vimeo)
			},
			want: delegated(`"https://player.vimeo.com" "https://w.soundcloud.com"`),
		},
		{name: "no frames", widen: func(p *httpx.Permissions) { p.DelegateToFrames(nil) }, want: wantPermissionsPolicy},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var widened, late bool
			h := httpx.Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tt.widen != nil {
					widened = httpx.WithPermissions(r.Context(), tt.widen)
				}
				w.WriteHeader(http.StatusNoContent)
				late = httpx.WithPermissions(r.Context(), func(p *httpx.Permissions) {
					p.DelegateToFrames(origins(t, "https://late.example"))
				})
			}), httpx.SecurityHeaders(baseURL(t, "https://blog.example"), config.HSTSHostOnly, config.Dev{}))
			got := get(t, h).Values("Permissions-Policy")
			if len(got) != 1 || got[0] != tt.want {
				t.Errorf("Permissions-Policy =\n%q\nwant\n%q", got, tt.want)
			}
			if widened != (tt.widen != nil) || late {
				t.Errorf("WithPermissions before the header = %t, after = %t", widened, late)
			}
		})
	}
	if httpx.WithPermissions(t.Context(), func(*httpx.Permissions) { t.Error("ran outside SecurityHeaders") }) {
		t.Error("WithPermissions on a context SecurityHeaders never saw = true")
	}
}
