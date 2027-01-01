// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	apidoc "github.com/pisati-platform/pisati/api"
	"github.com/pisati-platform/pisati/internal/api/apigen"
	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/telemetry"
)

// Prefix is the path every address of the API is under.
const Prefix = "/api/v1"

// maxBody is the most bytes a request's body may hold: 1 MiB, past the
// longest post with room for its JSON.
const maxBody = 1 << 20

// Deps is what New builds the API from. Every field is needed. Mode is
// the site's, which the addresses of blogs and posts depend on. ByToken
// limits the calls of each token, by its public ID; ByAddress, the calls
// from each address that bring no token that works. Missing answers as the
// site's missing page, as the API does while the site has it off.
type Deps struct {
	Posts              *app.Posts
	Blogs              *app.Blogs
	Tokens             *app.Tokens
	Settings           *app.Settings
	Base               config.BaseURL
	Mode               site.Mode
	ByToken, ByAddress *httpx.Limiter
	ClientIP           httpx.ClientIP
	Log                *slog.Logger
	Missing            http.Handler
}

// New returns the handler of every path under Prefix: while the site has
// the API on, the operations of api/openapi.yaml, the document itself at
// Prefix/openapi.yaml, and a problem for every other path and every
// refusal; while it is off, d.Missing. It returns an error when d lacks
// a dependency.
func New(d Deps) (http.Handler, error) {
	return build(d, nil)
}

// build returns New's handler, the operations served by wrap's handler
// when wrap is not nil, as a test that needs an operation to panic has
// it.
func build(d Deps, wrap func(apigen.Handler) apigen.Handler) (http.Handler, error) {
	if d.Posts == nil || d.Blogs == nil || d.Tokens == nil || d.Settings == nil || d.ByToken == nil ||
		d.ByAddress == nil || d.ClientIP == nil || d.Log == nil || d.Missing == nil {
		return nil, errors.New("the API was given a nil dependency")
	}
	s := &service{d: d}
	var h apigen.Handler = s
	if wrap != nil {
		h = wrap(s)
	}
	gen, err := apigen.NewServer(h, s,
		apigen.WithPathPrefix(Prefix),
		apigen.WithNotFound(s.notFound),
		apigen.WithMethodNotAllowed(s.notAllowed),
		apigen.WithErrorHandler(s.errorHandler),
	)
	if err != nil {
		return nil, fmt.Errorf("the API's server cannot be built: %w", err)
	}
	return &front{s: s, gen: gen}, nil
}

// Under reports whether r's path is Prefix or under it.
func Under(r *http.Request) bool {
	return r.URL.Path == Prefix || strings.HasPrefix(r.URL.Path, Prefix+"/")
}

// service is the API's operations and its security handler, over d.
type service struct {
	d Deps
}

// front is New's handler: what every call goes through before the
// generated server gen.
type front struct {
	s   *service
	gen *apigen.Server
}

// callKey is the key of a call's *call in its context.
type callKey struct{}

// call is what the API keeps of one request while it serves it: the
// writer it answers through, the request as the generated server has it,
// the route telemetry records it under, and the caller its token is, once
// the security handler has found one.
type call struct {
	w      *apiWriter
	r      *http.Request
	route  string
	caller app.TokenCaller
	authed bool
}

// callOf returns the call ctx is of, or nil for a context that did not
// come through front.
func callOf(ctx context.Context) *call {
	c, ok := ctx.Value(callKey{}).(*call)
	if !ok {
		return nil
	}
	return c
}

func (f *front) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	settings, err := f.s.d.Settings.Site(ctx)
	if err != nil {
		f.s.d.Log.ErrorContext(ctx, "the API could not read the site's settings", "request_id", requestID(ctx),
			"error", err)
		writeProblem(newWriter(w, r), serverProblem())
		return
	}
	if settings.API != site.On {
		f.s.d.Missing.ServeHTTP(w, r)
		return
	}
	aw := newWriter(w, r)
	sealHeader(aw.Header())
	route := routeOf(f.gen, r)
	telemetry.RecordRouteAs(r, route)
	if route == documentRoute {
		aw.Header().Set("Content-Type", "application/yaml")
		//nolint:errcheck // a failed write means the client has gone, and nothing is left to answer it
		aw.Write(apidoc.Document())
		return
	}
	if r.ContentLength > maxBody {
		writeProblem(aw, titled(http.StatusRequestEntityTooLarge))
		return
	}
	c := &call{w: aw, route: route}
	ctx = context.WithValue(ctx, callKey{}, c)
	r = r.WithContext(ctx)
	if r.Body != nil {
		r.Body = http.MaxBytesReader(aw, r.Body, maxBody)
	}
	c.r = r
	f.s.serveRecovering(ctx, aw, r, route, f.gen)
	if c.authed {
		// A client that hangs up once its answer starts has still used
		// its token.
		f.s.d.Tokens.Used(context.WithoutCancel(ctx), c.caller)
	}
}

// requestID returns the ID of the request ctx is of, or "" for none.
func requestID(ctx context.Context) string {
	id, _ := httpx.RequestIDFrom(ctx)
	return id
}
