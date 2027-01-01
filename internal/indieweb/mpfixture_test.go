// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package indieweb_test

import (
	"context"
	"crypto/rand"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/indieweb"
	"github.com/pisati-platform/pisati/internal/maths"
	"github.com/riverqueue/river"
)

// testEngine is the maths engine the worlds' renderers draw with, made
// once: compiling Temml is the slow part, and the engine holds nothing of
// a site.
var testEngine = sync.OnceValues(func() (*maths.Engine, error) {
	o := maths.DefaultOptions(2)
	o.CallTimeout, o.Budget = 30*time.Second, time.Minute
	return maths.NewEngine(o)
})

// Record queue requests without running workers.
type recordedJobs struct{ queued []river.JobArgs }

func (j *recordedJobs) InsertTx(_ context.Context, _ *sql.Tx, job river.JobArgs) (bool, error) {
	j.queued = append(j.queued, job)
	return true, nil
}

func (j *recordedJobs) InsertTxAt(_ context.Context, _ *sql.Tx, job river.JobArgs, _ time.Time) (bool, error) {
	j.queued = append(j.queued, job)
	return true, nil
}

// noHasher is a Hasher no test of the API reaches.
type noHasher struct{}

func (noHasher) Verify(context.Context, auth.Password, auth.Hash) (auth.Verdict, error) {
	return auth.Mismatch{}, nil
}

func (noHasher) Hash(context.Context, auth.Password) (auth.Hash, error) { return auth.Hash{}, nil }

type publisher struct {
	*world
	id   account.PublicID
	key  string
	core *render.Renderer
	jobs *recordedJobs
}

// Building the database and renderer takes more than a second under the race detector.
func newPublisher(t testing.TB) *publisher {
	w := newWorld(t, site.On)
	w.session()
	clock := func() time.Time { return w.now }
	core, err := render.New(render.Config{MathsParser: maths.NewParser(), Clock: clock})
	must(t, err)
	s := w.db
	engine, err := testEngine()
	must(t, err)
	jobs := new(recordedJobs)
	log := w.d.Log
	renderer, err := app.NewRenderer(app.RendererDeps{Store: s, Core: core, Engine: engine, Log: log, Clock: clock, Mode: site.ModeMulti})
	must(t, err)
	blogs, err := app.NewBlogs(app.BlogsDeps{Store: s, Renderer: renderer, Hasher: noHasher{}, Jobs: jobs, Zones: time.LoadLocation, Clock: clock, Rand: rand.Reader, Log: log, Mode: site.ModeMulti})
	must(t, err)
	shares, err := app.NewShares(app.SharesDeps{Store: s, Log: w.security, Clock: clock, Rand: rand.Reader})
	must(t, err)
	w.d.Posts, err = app.NewPosts(app.PostsDeps{Store: s, Renderer: renderer, Blogs: blogs, Shares: shares, Jobs: jobs, Clock: clock, Rand: rand.Reader, Base: w.d.Base, MailOn: true})
	must(t, err)
	options := httpx.LimiterOptions{Rate: 1e6, Burst: 10000, MaxEntries: 100, Idle: time.Hour}
	w.d.ByToken, err = httpx.NewLimiter(options, clock)
	must(t, err)
	w.d.ByBadToken, err = httpx.NewLimiter(options, clock)
	must(t, err)
	w.d.Tags = core.Tags
	w.h, err = indieweb.New(w.d)
	must(t, err)
	// With both on, a post made public queues work for the fediverse and
	// for mail, so a test that sees none queued has seen a draft.
	_, err = s.DB().ExecContext(t.Context(), "UPDATE site_settings SET federation=1; UPDATE blogs SET mail_on=1")
	must(t, err)
	var id string
	must(t, s.DB().QueryRowContext(t.Context(), "SELECT public_id FROM blogs").Scan(&id))
	blogID, ok := account.ParsePublicID(id)
	if !ok {
		t.Fatal("blog ID")
	}
	p := &publisher{world: w, id: blogID, core: core, jobs: jobs}
	p.key = p.makeToken("create", "read", "update", "delete")
	return p
}

func (p *publisher) makeToken(scopes ...string) string {
	m, err := p.d.Tokens.Make(p.t.Context(), p.session(), app.TokenRequest{Name: "Pen", Scopes: scopes, Blogs: []account.PublicID{p.id}, Life: "90"})
	must(p.t, err)
	return m.Secret.Reveal()
}

func (p *publisher) send(status int, body string) *httptest.ResponseRecorder {
	p.t.Helper()
	method, path, media := "POST", indieweb.MicropubPath, formType
	if strings.HasPrefix(body, "?") {
		method, path, body = "GET", path+body, ""
	}
	if strings.HasPrefix(body, "{") {
		media = "application/json"
	}
	a := p.call(method, path, body, func(r *http.Request) {
		r.Header.Set("Content-Type", media)
		if p.key != "" {
			r.Header.Set("Authorization", "Bearer "+p.key)
		}
	})
	if a.Code != status {
		p.t.Fatalf("Micropub status %d, want %d", a.Code, status)
	}
	return a
}

func (p *publisher) create(fields string) string {
	p.t.Helper()
	return p.send(201, "h=entry&"+fields).Header().Get("Location")
}
func source(at string) string      { return "?q=source&url=" + url.QueryEscape(at) }
func update(at, ops string) string { return `{"action":"update","url":"` + at + `",` + ops + `}` }
