// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"github.com/pisati-platform/pisati/internal/httpx"
)

// BadCookieWindow is how often, at most, the operator's log warns of one
// client's requests whose session cookie names no session Pisati knows
// of: once in each 10 minutes.
const BadCookieWindow = 10 * time.Minute

// badCookieClients is how many clients BadCookies keeps a count for at
// most: 65,536, as each per-IP limiter's table keeps.
const badCookieClients = 1 << 16

// badCookieSweep bounds how many clients one request with a bad cookie
// looks at, past their window, to report and forget, as the limiter's
// sweep is bounded.
const badCookieSweep = 64

// badCookiesSeen is the message BadCookies warns with.
const badCookiesSeen = "requests from one client came with a session cookie that names no session Pisati knows of"

// BadCookies counts, for each client, the requests that come with a
// session cookie that names no session Pisati knows of: malformed, never
// issued, or older than a cookie lives; and warns of them in the operator's log: at once for a client
// it holds no count for, and then at most once in each BadCookieWindow,
// with how many such requests the client sent since it was last warned
// of. Once a client's window has passed, the next such request from it is
// warned of at once, with its count; and Flush, or the next such request
// from anyone, for up to 64 clients at a time, warns of the count of a
// client that has sent no more, and starts its next window, or forgets a
// client with none to tell. So a count is told within about one window,
// whether or not its client comes back. It never logs a cookie's value,
// or the client's address, which it keeps in memory alone, as the
// limiters do: a client is an IPv4 address or an IPv6 /64, as the client
// IP finds it, and every request with none is one client. It keeps at
// most 65,536 clients: when it holds as many, a new one takes the place
// of the one warned of longest ago, whose count, if any, is told then.
//
// Its methods are safe for concurrent use. The zero BadCookies counts
// nothing, and the middleware refuses it.
type BadCookies struct {
	ip    httpx.ClientIP
	clock func() time.Time
	log   *slog.Logger

	mu sync.Mutex
	// clients holds each client's count; oldest and newest end the list of
	// them in the order they were last warned of.
	clients        map[netip.Prefix]*badClient
	oldest, newest *badClient
}

// badClient is one client's count: when it was last warned of, and how
// many requests with a bad cookie it sent since then.
type badClient struct {
	key          netip.Prefix
	warned       time.Time
	since        int
	newer, older *badClient
}

// badReport is one warning to write, once the lock is let go: how many
// requests it tells of.
type badReport struct {
	requests int
}

// NewBadCookies returns a BadCookies that finds each request's client with
// ip, reads the time from clock, and warns to log. It returns an error for
// a nil ip, clock or log.
func NewBadCookies(ip httpx.ClientIP, clock func() time.Time, log *slog.Logger) (*BadCookies, error) {
	var errs []error
	if ip == nil {
		errs = append(errs, errors.New("web.NewBadCookies was given no ClientIP, which is a bug in Pisati"))
	}
	if clock == nil {
		errs = append(errs, errors.New("web.NewBadCookies was given no clock, which is a bug in Pisati"))
	}
	if log == nil {
		errs = append(errs, errors.New("web.NewBadCookies was given no logger, which is a bug in Pisati"))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &BadCookies{ip: ip, clock: clock, log: log, clients: make(map[netip.Prefix]*badClient)}, nil
}

// made reports whether NewBadCookies made b.
func (b *BadCookies) made() bool {
	return b != nil && b.clients != nil
}

// seen counts r, a request whose session cookie names no session Pisati
// knows of, against its client, and warns as BadCookies says.
func (b *BadCookies) seen(r *http.Request) {
	key := clientKey(b.ip(r))
	b.mu.Lock()
	now := b.clock()
	var reports []badReport
	switch c, ok := b.clients[key]; {
	case !ok:
		if len(b.clients) >= badCookieClients {
			reports = append(reports, b.forget(b.oldest)...)
		}
		c = &badClient{key: key, warned: now}
		b.clients[key] = c
		b.pushNewest(c)
		reports = append(reports, badReport{requests: 1})
	case now.Sub(c.warned) >= BadCookieWindow:
		reports = append(reports, badReport{requests: c.since + 1})
		b.rewarn(c, now)
	default:
		c.since++
	}
	// This client was just warned of, or is within its window: the sweep
	// passes it by.
	reports = append(reports, b.sweep(now, badCookieSweep)...)
	b.mu.Unlock()
	b.write(r.Context(), reports)
}

// Flush warns of every client whose window has passed and that sent a
// request with a bad cookie since it was last warned of, starting its
// next window, and forgets every other client whose window has passed, so
// that a count is told even when its client sends nothing more. It
// returns how many clients it forgot, and an error only for a BadCookies
// that NewBadCookies did not make: it is one of the sweeps serve runs each
// 10 minutes.
func (b *BadCookies) Flush(ctx context.Context) (int, error) {
	if !b.made() {
		return 0, errors.New("web.BadCookies was used without web.NewBadCookies, which is a bug in Pisati")
	}
	b.mu.Lock()
	before := len(b.clients)
	reports := b.sweep(b.clock(), len(b.clients))
	forgot := before - len(b.clients)
	b.mu.Unlock()
	b.write(ctx, reports)
	return forgot, nil
}

// Len returns how many clients b holds a count for: never more than
// 65,536.
func (b *BadCookies) Len() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.clients)
}

// sweep looks at up to most of the clients whose window has passed by
// now, those warned of longest ago first: one that sent any request with
// a bad cookie since it was last warned of is warned of now, its report
// returned, and its next window started; any other is forgotten. It is
// called with b.mu held.
func (b *BadCookies) sweep(now time.Time, most int) []badReport {
	var reports []badReport
	for range most {
		c := b.oldest
		if c == nil || now.Sub(c.warned) < BadCookieWindow {
			break
		}
		if c.since == 0 {
			b.forget(c)
			continue
		}
		reports = append(reports, badReport{requests: c.since})
		b.rewarn(c, now)
	}
	return reports
}

// rewarn starts c's next window at now, the time it was warned of, with no
// requests counted since. It is called with b.mu held.
func (b *BadCookies) rewarn(c *badClient, now time.Time) {
	c.warned, c.since = now, 0
	b.unlink(c)
	b.pushNewest(c)
}

// forget gives up c, and returns its report when it sent any requests
// with a bad cookie since it was last warned of. It is called with b.mu
// held.
func (b *BadCookies) forget(c *badClient) []badReport {
	b.unlink(c)
	delete(b.clients, c.key)
	if c.since == 0 {
		return nil
	}
	return []badReport{{requests: c.since}}
}

// write logs each of reports.
func (b *BadCookies) write(ctx context.Context, reports []badReport) {
	for _, r := range reports {
		b.log.WarnContext(ctx, badCookiesSeen, "requests", r.requests, "window", BadCookieWindow.String())
	}
}

// unlink takes c out of the list. It is called with b.mu held.
func (b *BadCookies) unlink(c *badClient) {
	if c.newer != nil {
		c.newer.older = c.older
	} else {
		b.newest = c.older
	}
	if c.older != nil {
		c.older.newer = c.newer
	} else {
		b.oldest = c.newer
	}
	c.newer, c.older = nil, nil
}

// pushNewest puts c at the newest end of the list. It is called with b.mu
// held.
func (b *BadCookies) pushNewest(c *badClient) {
	c.older = b.newest
	if b.newest != nil {
		b.newest.newer = c
	}
	b.newest = c
	if b.oldest == nil {
		b.oldest = c
	}
}

// clientKey returns the client a, which ok says the request has, counts
// as: its IPv4 address, or its IPv6 /64; the zero Prefix for a request
// with no address.
func clientKey(a netip.Addr, ok bool) netip.Prefix {
	switch {
	case !ok || !a.IsValid():
		return netip.Prefix{}
	case a.Is4():
		return netip.PrefixFrom(a, 32)
	case a.Is4In6():
		return netip.PrefixFrom(a.Unmap(), 32)
	}
	return netip.PrefixFrom(a, 64).Masked()
}
