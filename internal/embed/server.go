// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package embed

import (
	"cmp"
	"context"
	"errors"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"

	"github.com/a-h/templ"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/access"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// Deps supplies the public reader and the address rules for this site.
type Deps struct {
	Reading *app.Reading
	Style   func() (Style, bool)
	Single  func(context.Context) (blog.Name, bool, error)
	Mode    site.Mode
	Base    config.BaseURL
	Log     *slog.Logger
}

type server struct {
	deps       Deps
	origin     *url.URL
	frame      *template.Template
	renderCard func(cardView) templ.Component
}

// New builds the public handler without a session or an unlock cookie.
func New(d Deps) (http.Handler, error) {
	u, err := url.Parse(d.Base.String())
	if err != nil || u.Host == "" || d.Log == nil || d.Reading.Made() != nil || d.Mode == site.ModeSingle && d.Single == nil {
		return nil, errors.New("the public post reader needs the site address, blog lookup and log")
	}
	frame, err := template.New("iframe").Parse(iframe)
	if err != nil {
		return nil, err
	}
	return &server{deps: d, origin: u, frame: frame, renderCard: card}, nil
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !Under(r) {
		http.NotFound(w, r)
		return
	}
	record(r)
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		answer(w, r, http.StatusMethodNotAllowed, nil)
		return
	}
	if r.URL.Path == OEmbedPath {
		s.oembed(w, r)
		return
	}
	s.card(w, r)
}

// Both representations use the same public revision and site settings.
// A moved slug gets one more read, with the same stranger's permissions.
func (s *server) public(ctx context.Context, path string) (app.PostPage, error) {
	var own blog.Name
	if s.deps.Mode == site.ModeSingle {
		name, ok, err := s.deps.Single(ctx)
		if err != nil {
			return app.PostPage{}, err
		}
		if !ok {
			return app.PostPage{}, &app.NotFoundError{}
		}
		own = name
	}
	a, _ := address.Parse(s.deps.Mode, own, path)
	p, ok := a.(address.Post)
	if !ok {
		return app.PostPage{}, &app.NotFoundError{}
	}
	ask := app.Asking{Who: access.Stranger{}}
	page, err := s.deps.Reading.Post(ctx, ask, p.Blog, p.Slug)
	if moved, yes := errors.AsType[*app.MovedError](err); yes {
		if to, isPost := moved.To.(address.Post); isPost {
			page, err = s.deps.Reading.Post(ctx, ask, to.Blog, to.Slug)
		}
	}
	return page, err
}

// busyRetrySeconds is how long a program is told to wait for a post that is
// being drawn again.
const busyRetrySeconds = "5"

// statusOf returns the status that answers err: 200 for nil; 503, with a
// Retry-After on w, for a post being drawn again; 404 for any post a
// stranger may not read, a locked blog's among them, which says nothing of
// why; and 500 for any other error, which it logs as a fault of the
// server's, unless the client has gone, which is none.
func (s *server) statusOf(w http.ResponseWriter, r *http.Request, err error) int {
	if err == nil {
		return http.StatusOK
	}
	if errors.Is(err, app.ErrRenderBusy) {
		w.Header().Set("Retry-After", busyRetrySeconds)
		return http.StatusServiceUnavailable
	}
	_, refused := errors.AsType[app.Error](err)
	_, locked := errors.AsType[*app.LockedError](err)
	_, moved := errors.AsType[*app.MovedError](err)
	if refused || locked || moved || errors.Is(err, app.ErrSignInNeeded) {
		return http.StatusNotFound
	}
	if !errors.Is(err, context.Canceled) {
		id, _ := httpx.RequestIDFrom(r.Context())
		s.deps.Log.ErrorContext(r.Context(), "an embed request failed on the server", "request_id", id, "error", err)
	}
	return http.StatusInternalServerError
}

func (s *server) path(page app.PostPage) string {
	return address.Path(s.deps.Mode, address.Post{Blog: page.Blog.Blog.Name, Slug: page.Post.Slug})
}

func displayTitle(p app.PublicPost) string {
	return cmp.Or(p.Title, p.Render.DisplayTitle, msg.Untitled(msg.English))
}
