// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package embed

import (
	"cmp"
	"context"
	"errors"
	"html/template"
	"net/http"
	"net/url"

	"github.com/a-h/templ"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/config"
	"github.com/divbast/pisati/internal/core/access"
	"github.com/divbast/pisati/internal/core/address"
	"github.com/divbast/pisati/internal/core/blog"
	"github.com/divbast/pisati/internal/core/site"

	"github.com/divbast/pisati/internal/web/msg"
)

// Deps supplies the public reader and the address rules for this site.
type Deps struct {
	Reading *app.Reading
	Style   func() (Style, bool)
	Single  func(context.Context) (blog.Name, bool, error)
	Mode    site.Mode
	Base    config.BaseURL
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
	if err != nil || u.Host == "" || d.Reading.Made() != nil || d.Mode == site.ModeSingle && d.Single == nil {
		return nil, errors.New("the public post reader needs the site address and blog lookup")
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
func (s *server) public(ctx context.Context, path string) (app.PostPage, bool) {
	var own blog.Name
	if s.deps.Mode == site.ModeSingle {
		name, ok, err := s.deps.Single(ctx)
		if err != nil || !ok {
			return app.PostPage{}, false
		}
		own = name
	}
	a, ok := address.Parse(s.deps.Mode, own, path)
	if !ok {
		return app.PostPage{}, false
	}
	p, ok := a.(address.Post)
	if !ok {
		return app.PostPage{}, false
	}
	ask := app.Asking{Who: access.Stranger{}}
	page, err := s.deps.Reading.Post(ctx, ask, p.Blog, p.Slug)
	if moved, yes := errors.AsType[*app.MovedError](err); yes {
		if to, isPost := moved.To.(address.Post); isPost {
			page, err = s.deps.Reading.Post(ctx, ask, to.Blog, to.Slug)
		}
	}
	return page, err == nil
}

func (s *server) path(page app.PostPage) string {
	return address.Path(s.deps.Mode, address.Post{Blog: page.Blog.Blog.Name, Slug: page.Post.Slug})
}

func displayTitle(p app.PublicPost) string {
	return cmp.Or(p.Title, p.Render.DisplayTitle, msg.Untitled(msg.English))
}
