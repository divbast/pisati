// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/url"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/explain"
	"github.com/pisati-platform/pisati/internal/gopher"
	"github.com/pisati-platform/pisati/internal/gopher/gopherserver"
	"github.com/pisati-platform/pisati/internal/gopherview"
	"github.com/pisati-platform/pisati/internal/telemetry"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// The Gopher server's limits. Each connection uses at most one of the
// database's 64 connections, so half of them stay with the website.
const (
	// gopherMaxConns is the most Gopher connections open at once.
	gopherMaxConns = 32
	// gopherMaxSearches is the most Gopher searches running at once: a
	// search may take up to 2 s.
	gopherMaxSearches = 2
	// gopherRequestTimeout is the time a client has to send its request,
	// which is one line.
	gopherRequestTimeout = 10 * time.Second
	// gopherExchangeTimeout is the time a whole exchange may take: a long
	// post over a slow line. As serve stops, drain wins.
	gopherExchangeTimeout = 60 * time.Second
	// gopherMaxRequest is the longest request, in bytes, its line end
	// included: the longest real selector, fully encoded, is under 1,400.
	gopherMaxRequest = 4096
)

// gopherListenSetting is the setting the Gopher listener's address comes
// from, and its variable, for the errors that name it.
const gopherListenSetting = "gopher.listen (PISATI_GOPHER_LISTEN)"

// gopherUseCases are the web's use cases, which Gopher reads through.
type gopherUseCases struct {
	reading  *app.Reading
	search   *app.Search
	blogs    *app.Blogs
	settings *app.Settings
}

// newGopher returns the Gopher server cfg's gopher section sets up, which
// must be on: its handler answers from uc as a stranger, within the
// limits above, and tel records and logs each exchange to log.
func newGopher(cfg config.Config, uc gopherUseCases, tel telemetry.Providers, h Host, log *slog.Logger,
) (*gopherserver.Server, error) {
	mode := cfg.Site.Mode
	observer, err := tel.Gopher(func(r gopher.Request) string { return gopherview.Kind(mode, r).String() }, log)
	if err != nil {
		return nil, err
	}
	lists, err := app.NewGopherLists(app.GopherListsDeps{Reading: uc.reading})
	if err != nil {
		return nil, err
	}
	base, err := url.Parse(cfg.Server.BaseURL.String())
	if err != nil {
		return nil, explain.Wrap(err, "Pisati cannot read its own base URL for Gopher, which is a bug in Pisati")
	}
	handler, err := gopherview.New(gopherview.Deps{
		Reading: uc.reading, Search: uc.search, Lists: lists, Blogs: uc.blogs, Settings: uc.settings,
		Origin: gopherOrigin(cfg.Gopher), Base: base, Mode: mode, MaxSearches: gopherMaxSearches, Busy: observer.Busy,
		Log: log,
	})
	if err != nil {
		return nil, err
	}
	l := msg.English
	return gopherserver.New(gopherserver.Options{
		Handler: handler, Observer: observer, Contact: cfg.Gopher.Contact.String(),
		Messages: gopherserver.Messages{
			Malformed: msg.GopherMalformed(l), Data: msg.GopherData(l), Fault: msg.GopherFault(l),
		},
		MaxConns: gopherMaxConns, MaxRequestBytes: gopherMaxRequest, RequestTimeout: gopherRequestTimeout,
		ExchangeTimeout: gopherExchangeTimeout, Now: h.Clock,
	})
}

// logGopher logs whether g turns Gopher on, and where.
func logGopher(ctx context.Context, g config.Gopher, log *slog.Logger) {
	if !g.On() {
		log.InfoContext(ctx, "gopher is off: no gopher section is set")
		return
	}
	log.InfoContext(ctx, "gopher is on", "listen", g.Listen.String(), "host", g.Host.String(), "port", g.Port)
}

// serveGopher serves srv on ln until srv is shut down, and returns why it
// stopped otherwise: ln, the address gopher.listen gives, failed.
func serveGopher(srv *gopherserver.Server, ln net.Listener) error {
	if err := srv.Serve(ln); err != nil {
		return explain.New(err, "Pisati stopped serving on %s, the address that %s sets, because accepting connections there "+
			"failed: %s", ln.Addr(), gopherListenSetting, reason(err))
	}
	return nil
}

// shutdownGopher shuts srv down within ctx's deadline, which cuts the
// exchanges still under way when it passes: no failure, unlike a listener
// that failed to close.
func shutdownGopher(ctx context.Context, srv *gopherserver.Server, log *slog.Logger) error {
	err := srv.Shutdown(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	log.WarnContext(ctx, "connections still open at the stop deadline were closed", "listener", gopherListenSetting,
		"waited", drain.String())
	return without(err, context.DeadlineExceeded)
}

// without returns err without target, such as the context's error that a
// Shutdown on an ended context always returns: nil when nothing else is
// left, and otherwise the rest, such as a listener that failed to close.
func without(err, target error) error {
	var joined interface{ Unwrap() []error }
	if !errors.As(err, &joined) {
		if errors.Is(err, target) {
			return nil
		}
		return err
	}
	var rest []error
	for _, e := range joined.Unwrap() {
		if !errors.Is(e, target) {
			rest = append(rest, e)
		}
	}
	return errors.Join(rest...)
}
