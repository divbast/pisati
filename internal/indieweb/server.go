// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package indieweb

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/config"
	"github.com/divbast/pisati/internal/core/render"
	"github.com/divbast/pisati/internal/core/site"
	"github.com/divbast/pisati/internal/httpx"
	"github.com/divbast/pisati/internal/telemetry"
)

// Deps supplies the site's use cases and the token limits shared with the API.
type Deps struct {
	Apps                           *app.Apps
	Tokens                         *app.Tokens
	Posts                          *app.Posts
	Blogs                          *app.Blogs
	Settings                       *app.Settings
	Base                           config.BaseURL
	Mode                           site.Mode
	ByToken, ByBadToken, ByAddress *httpx.Limiter
	ClientIP                       httpx.ClientIP
	Tags                           func(string, render.Font, render.MathsSwitch) ([]render.Tag, error)
	Log                            *slog.Logger
	Missing                        http.Handler
}

// New serves app requests while the site allows them and the missing page otherwise.
func New(d Deps) (http.Handler, error) {
	if d.Posts == nil || d.Tags == nil || d.ByToken == nil || d.ByBadToken == nil ||
		d.Apps == nil || d.Tokens == nil || d.ByAddress == nil || d.ClientIP == nil || d.Log == nil || d.Missing == nil {
		return nil, errors.New("missing writing app dependency")
	}
	return &server{d: d}, nil
}

type server struct{ d Deps }

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	on, err := s.d.Apps.On(r.Context())
	if !Under(r) || err == nil && !on {
		// Even the missing page would otherwise read the visitor's theme.
		clean := r.Clone(r.Context())
		clean.Header.Del("Cookie")
		s.d.Missing.ServeHTTP(w, clean)
		return
	}
	out := newWriter(w, r)
	if err != nil {
		s.failed(out, r, err)
		return
	}
	// Under accepts only fixed paths. No other path may reach telemetry.
	telemetry.RecordRouteAs(r, r.URL.Path)
	defer s.recoverRequest(out, r)
	switch r.URL.Path {
	case MetadataPath:
		if allow(out, r, http.MethodGet) {
			s.metadata(out, r)
		}
	case MicropubPath:
		if allow(out, r, http.MethodGet, http.MethodPost) {
			s.micropub(out, r)
		}
	default:
		if allow(out, r, http.MethodPost) {
			s.post(out, r)
		}
	}
}
