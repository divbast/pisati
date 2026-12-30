// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/divbast/pisati/internal/indieauth"
	"github.com/divbast/pisati/internal/outbound"
)

// ClientDetails describes an app for consent and redirect checks.
type ClientDetails struct {
	Client   indieauth.Client
	Loopback bool
}

type appClients struct {
	d     appTransport
	clock func() time.Time
	log   *slog.Logger
	mu    sync.Mutex
	cache map[string]appEntry
	agent string
}

func newAppClients(d appTransport, clock func() time.Time, log *slog.Logger, version string) *appClients {
	return &appClients{cache: make(map[string]appEntry), d: d, clock: clock, log: log, agent: "Pisati/" + version}
}

const (
	appDetailsGood   = 10 * time.Minute
	appDetailsFailed = time.Minute
	appDetailsMax    = 256
	appTimeout       = 5 * time.Second
	appMaxBody       = 256 << 10
)

// IndieAuthClientOptions limits the app lookup to one short, bounded exchange.
func IndieAuthClientOptions() outbound.Options {
	return outbound.Options{Timeout: appTimeout, MaxBody: appMaxBody, MaxRedirects: 0}
}

type appEntry struct {
	client indieauth.Client
	stored time.Time
}

func (a *appClients) details(ctx context.Context, id indieauth.ClientID) ClientDetails {
	if id.Loopback() || !id.HTTPS() {
		return ClientDetails{Loopback: id.Loopback()}
	}
	key := id.String()
	c, ok := a.cached(key)
	if !ok {
		// Independent misses may fetch concurrently. Never hold the cache lock during I/O.
		req := &appRequest{d: a.d, agent: a.agent, kind: "response"}
		var err error
		c, err = indieauth.FetchClient(ctx, req, id)
		if err != nil {
			if ctx.Err() != nil {
				return ClientDetails{}
			}
			a.log.WarnContext(ctx, "could not fetch app details", "host", id.Host(), "kind", req.kind, "status", req.status)
		}
		a.remember(key, c)
	}
	c.Redirects = slices.Clone(c.Redirects)
	return ClientDetails{Client: c}
}

func (a *appClients) cached(key string) (indieauth.Client, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	entry, ok := a.cache[key]
	lifetime := appDetailsFailed
	if entry.client.Fetched {
		lifetime = appDetailsGood
	}
	return entry.client, ok && a.clock().Sub(entry.stored) < lifetime
}

func (a *appClients) remember(key string, c indieauth.Client) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.cache[key]; !ok && len(a.cache) >= appDetailsMax {
		var oldest string
		for k, e := range a.cache {
			if oldest == "" || e.stored.Before(a.cache[oldest].stored) {
				oldest = k
			}
		}
		delete(a.cache, oldest)
	}
	a.cache[key] = appEntry{client: c, stored: a.clock()}
}

type appTransport interface {
	Do(context.Context, *http.Request) (*http.Response, error)
}

// appRequest retains only a category for logging. Transport errors may
// include the full address, including the app's query string.
type appRequest struct {
	d           appTransport
	agent, kind string
	// status is the answer's, 0 for none.
	status int
}

func (r *appRequest) Do(req *http.Request) (*http.Response, error) {
	req.Header.Set("User-Agent", r.agent)
	resp, err := r.d.Do(req.Context(), req)
	switch {
	case errors.Is(err, outbound.ErrAddressRefused):
		r.kind = "refused"
	case errors.Is(err, outbound.ErrTooManyRedirects):
		r.kind = "redirect"
	case errors.Is(err, context.DeadlineExceeded):
		r.kind = "timeout"
	case err != nil:
		r.kind = "transport"
	default:
		if r.status = resp.StatusCode; r.status != http.StatusOK {
			r.kind = "status"
		}
	}
	return resp, err
}
