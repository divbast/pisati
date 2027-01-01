// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package httpx_test

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pisati-platform/pisati/internal/httpx"
)

func TestLimiterPresets(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name      string
		got, want httpx.LimiterOptions
	}{
		{
			name: "PageLimiterOptions", got: httpx.PageLimiterOptions(),
			want: httpx.LimiterOptions{Rate: 10, Burst: 40, MaxEntries: 65536, Idle: 10 * time.Minute},
		},
		{
			name: "CSPReportLimiterOptions", got: httpx.CSPReportLimiterOptions(),
			want: httpx.LimiterOptions{Rate: 1, Burst: 5, MaxEntries: 65536, Idle: 10 * time.Minute},
		},
		{
			name: "AutosaveLimiterOptions", got: httpx.AutosaveLimiterOptions(),
			want: httpx.LimiterOptions{Rate: 1, Burst: 60, MaxEntries: 65536, Idle: 10 * time.Minute},
		},
		{
			name: "PreviewLimiterOptions", got: httpx.PreviewLimiterOptions(),
			want: httpx.LimiterOptions{Rate: 0.5, Burst: 20, MaxEntries: 65536, Idle: 10 * time.Minute},
		},
		{
			name: "ShareLimiterOptions", got: httpx.ShareLimiterOptions(),
			want: httpx.LimiterOptions{Rate: 0.1, Burst: 30, MaxEntries: 65536, Idle: 10 * time.Minute},
		},
		{
			name: "UnlockLimiterOptions", got: httpx.UnlockLimiterOptions(),
			want: httpx.LimiterOptions{Rate: 0.1, Burst: 10, MaxEntries: 65536, Idle: 10 * time.Minute},
		},
		{
			name: "SearchLimiterOptions", got: httpx.SearchLimiterOptions(),
			want: httpx.LimiterOptions{Rate: 1, Burst: 10, MaxEntries: 65536, Idle: 10 * time.Minute},
		},
		{
			name: "InboxLimiterOptions", got: httpx.InboxLimiterOptions(),
			want: httpx.LimiterOptions{Rate: 20, Burst: 200, MaxEntries: 65536, Idle: 10 * time.Minute},
		},
		{
			name: "InboxHostLimiterOptions", got: httpx.InboxHostLimiterOptions(),
			want: httpx.LimiterOptions{Rate: 10, Burst: 100, MaxEntries: 4096, Idle: 10 * time.Minute},
		},
		{
			name: "DocumentLimiterOptions", got: httpx.DocumentLimiterOptions(),
			want: httpx.LimiterOptions{Rate: 10, Burst: 100, MaxEntries: 65536, Idle: 10 * time.Minute},
		},
		{
			name: "WebFingerLimiterOptions", got: httpx.WebFingerLimiterOptions(),
			want: httpx.LimiterOptions{Rate: 5, Burst: 50, MaxEntries: 65536, Idle: 10 * time.Minute},
		},
		{
			name: "FollowLimiterOptions", got: httpx.FollowLimiterOptions(),
			want: httpx.LimiterOptions{Rate: 0.1, Burst: 10, MaxEntries: 65536, Idle: 10 * time.Minute},
		},
		{
			name: "FollowHostLimiterOptions", got: httpx.FollowHostLimiterOptions(),
			want: httpx.LimiterOptions{Rate: 1, Burst: 30, MaxEntries: 4096, Idle: 10 * time.Minute},
		},
		{
			name: "ImportLimiterOptions", got: httpx.ImportLimiterOptions(),
			want: httpx.LimiterOptions{Rate: 1.0 / 60, Burst: 10, MaxEntries: 65536, Idle: 10 * time.Minute},
		},
	} {
		if tt.got != tt.want {
			t.Errorf("%s() = %+v, want %+v", tt.name, tt.got, tt.want)
		}
		if _, err := httpx.NewLimiter(tt.got, time.Now); err != nil {
			t.Errorf("NewLimiter(%s()): %v", tt.name, err)
		}
	}
}

func TestNewLimiter(t *testing.T) {
	t.Parallel()

	good := httpx.LimiterOptions{Rate: 1, Burst: 5, MaxEntries: 8, Idle: 5 * time.Second}
	with := func(change func(*httpx.LimiterOptions)) httpx.LimiterOptions {
		o := good
		change(&o)
		return o
	}
	tests := []struct {
		name string
		o    httpx.LimiterOptions
		// names are what the error must name, one for each problem.
		names []string
	}{
		{name: "zero", o: httpx.LimiterOptions{}, names: []string{"Rate", "Burst", "MaxEntries", "Idle"}},
		{name: "zero rate", o: with(func(o *httpx.LimiterOptions) { o.Rate = 0 }), names: []string{"Rate"}},
		{name: "negative rate", o: with(func(o *httpx.LimiterOptions) { o.Rate = -1 }), names: []string{"Rate"}},
		{name: "NaN rate", o: with(func(o *httpx.LimiterOptions) { o.Rate = httpx.Rate(math.NaN()) }), names: []string{"Rate"}},
		{name: "infinite rate", o: with(func(o *httpx.LimiterOptions) { o.Rate = httpx.Rate(math.Inf(1)) }), names: []string{"Rate"}},
		{name: "a rate over one a nanosecond", o: with(func(o *httpx.LimiterOptions) { o.Rate = 2e9 }), names: []string{"Rate"}},
		{
			name: "a rate a /48's bucket cannot keep",
			o:    with(func(o *httpx.LimiterOptions) { o.Rate = 2e8 }), names: []string{"Rate"},
		},
		{
			name: "a burst a /48's bucket cannot count exactly",
			o:    with(func(o *httpx.LimiterOptions) { o.Burst = 1<<50 + 1 }), names: []string{"Burst is"},
		},
		{
			name: "a rate whose interval a Duration cannot hold",
			o: httpx.LimiterOptions{
				Rate: httpx.Rate(math.Ldexp(1953125, -54)), Burst: 1, MaxEntries: 8, Idle: math.MaxInt64,
			},
			names: []string{"Idle"},
		},
		{name: "zero burst", o: with(func(o *httpx.LimiterOptions) { o.Burst = 0 }), names: []string{"Burst"}},
		{name: "negative burst", o: with(func(o *httpx.LimiterOptions) { o.Burst = -1 }), names: []string{"Burst"}},
		{name: "zero entries", o: with(func(o *httpx.LimiterOptions) { o.MaxEntries = 0 }), names: []string{"MaxEntries"}},
		{name: "no room for an IPv6 client's two buckets", o: with(func(o *httpx.LimiterOptions) { o.MaxEntries = 1 }), names: []string{"MaxEntries"}},
		{name: "zero idle", o: with(func(o *httpx.LimiterOptions) { o.Idle = 0 }), names: []string{"Idle"}},
		{name: "negative idle", o: with(func(o *httpx.LimiterOptions) { o.Idle = -time.Second }), names: []string{"Idle"}},
		{
			name: "idle shorter than a bucket takes to fill",
			o:    with(func(o *httpx.LimiterOptions) { o.Idle = 5*time.Second - time.Nanosecond }), names: []string{"Idle"},
		},
		{
			name: "a slow rate",
			o:    with(func(o *httpx.LimiterOptions) { o.Rate = 1e-300 }), names: []string{"Idle"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			l, err := httpx.NewLimiter(tt.o, time.Now)
			if !errors.Is(err, httpx.ErrInvalid) || l != nil {
				t.Fatalf("NewLimiter(%+v) = %v, %v; want nil and an error wrapping ErrInvalid", tt.o, l, err)
			}
			for _, name := range tt.names {
				if !strings.Contains(err.Error(), name) {
					t.Errorf("NewLimiter(%+v)'s error %q does not name %s", tt.o, err, name)
				}
			}
		})
	}

	t.Run("the largest burst", func(t *testing.T) {
		t.Parallel()

		o := httpx.LimiterOptions{Rate: 1.25e8, Burst: 1 << 50, MaxEntries: 8, Idle: math.MaxInt64}
		l, err := httpx.NewLimiter(o, time.Now)
		if err != nil {
			t.Fatalf("NewLimiter(%+v): %v", o, err)
		}
		if w := newLimited(t, l).from("192.0.2.1:1"); w.Code != http.StatusOK {
			t.Errorf("the first request = %d, want 200", w.Code)
		}
	})

	t.Run("a nil clock", func(t *testing.T) {
		t.Parallel()

		if l, err := httpx.NewLimiter(good, nil); !errors.Is(err, httpx.ErrInvalid) || l != nil {
			t.Errorf("NewLimiter(good, nil) = %v, %v; want nil and an error wrapping ErrInvalid", l, err)
		}
	})

	t.Run("idle exactly as long as a bucket takes to fill", func(t *testing.T) {
		t.Parallel()

		if _, err := httpx.NewLimiter(good, time.Now); err != nil {
			t.Errorf("NewLimiter(%+v): %v", good, err)
		}
	})

	t.Run("the zero Limiter is a bug", func(t *testing.T) {
		t.Parallel()

		defer func() {
			if recover() == nil {
				t.Error("Middleware on the zero Limiter did not panic")
			}
		}()
		var l httpx.Limiter
		l.Middleware(httpx.NewClientIP(nil), refuser{})
	})

	t.Run("a nil ClientIP is a bug", func(t *testing.T) {
		t.Parallel()

		l, err := httpx.NewLimiter(good, time.Now)
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if recover() == nil {
				t.Error("Middleware(nil) did not panic")
			}
		}()
		l.Middleware(nil, refuser{})
	})
}

// limited serves requests through l, each from the address it is given,
// to a handler that answers 200 "ok" and counts the requests it sees.
type limited struct {
	t       *testing.T
	h       http.Handler
	reached atomic.Int64
}

// newLimited returns a limited for l, whose clients are their peers, with
// no proxy trusted.
func newLimited(t *testing.T, l *httpx.Limiter) *limited {
	t.Helper()
	return newLimitedBy(t, l, httpx.NewClientIP(nil))
}

// newLimitedBy returns a limited for l, whose clients ip finds.
func newLimitedBy(t *testing.T, l *httpx.Limiter, ip httpx.ClientIP) *limited {
	t.Helper()
	lt := &limited{t: t}
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		lt.reached.Add(1)
		w.WriteHeader(http.StatusOK)
	})
	lt.h = l.Middleware(ip, refuser{})(ok)
	return lt
}

// from sends one request from remote, and returns the answer.
func (lt *limited) from(remote string) *httptest.ResponseRecorder {
	r := httptest.NewRequestWithContext(lt.t.Context(), http.MethodGet, "/", nil)
	r.RemoteAddr = remote
	w := httptest.NewRecorder()
	lt.h.ServeHTTP(w, r)
	return w
}

// burst sends n requests from remote, and fails the test unless each is
// answered 200.
func (lt *limited) burst(remote string, n int) {
	lt.t.Helper()
	for i := range n {
		if w := lt.from(remote); w.Code != http.StatusOK {
			lt.t.Fatalf("request %d of %d from %s = %d, want 200", i+1, n, remote, w.Code)
		}
	}
}

// refused fails the test unless the next request from remote is answered
// 429, with a Retry-After of retry seconds and a generic body.
func (lt *limited) refused(remote, retry string) {
	lt.t.Helper()
	before := lt.reached.Load()
	w := lt.from(remote)
	if w.Code != http.StatusTooManyRequests {
		lt.t.Fatalf("a request from %s = %d, want 429", remote, w.Code)
	}
	if got := w.Header().Get("Retry-After"); got != retry {
		lt.t.Errorf("429 from %s has Retry-After %q, want %q", remote, got, retry)
	}
	if body, want := w.Body.String(), refusedBody(httpx.RefusedTooMany); body != want {
		lt.t.Errorf("429 body = %q, want the Refuser's %q", body, want)
	}
	if ct := w.Header().Get("Content-Type"); ct != "text/plain; charset=utf-8" {
		lt.t.Errorf("429 Content-Type = %q, want text/plain; charset=utf-8", ct)
	}
	if lt.reached.Load() != before {
		lt.t.Error("a refused request reached the handler")
	}
}

func TestLimiter(t *testing.T) {
	t.Parallel()

	pages := httpx.LimiterOptions{Rate: 10, Burst: 40, MaxEntries: 64, Idle: time.Minute}
	// inBubble runs f in a synctest bubble with a Limiter of o on the
	// bubble's clock.
	inBubble := func(t *testing.T, o httpx.LimiterOptions, f func(lt *limited)) {
		t.Helper()
		synctest.Test(t, func(t *testing.T) {
			l, err := httpx.NewLimiter(o, time.Now)
			if err != nil {
				t.Fatal(err)
			}
			f(newLimited(t, l))
		})
	}

	t.Run("a burst, then a token each interval", func(t *testing.T) {
		t.Parallel()

		inBubble(t, pages, func(lt *limited) {
			lt.burst("192.0.2.1:1", 40)
			lt.refused("192.0.2.1:1", "1")
			// A refused request takes no token.
			time.Sleep(100 * time.Millisecond)
			lt.burst("192.0.2.1:1", 1)
			lt.refused("192.0.2.1:1", "1")
			time.Sleep(time.Second)
			lt.burst("192.0.2.1:1", 10)
			lt.refused("192.0.2.1:1", "1")
		})
	})

	t.Run("a bucket fills no further than its burst", func(t *testing.T) {
		t.Parallel()

		inBubble(t, pages, func(lt *limited) {
			lt.burst("192.0.2.1:1", 40)
			time.Sleep(30 * time.Second)
			lt.burst("192.0.2.1:1", 40)
			lt.refused("192.0.2.1:1", "1")
		})
	})

	t.Run("Retry-After is whole seconds, rounded up", func(t *testing.T) {
		t.Parallel()

		// One token each 4 s.
		inBubble(t, httpx.LimiterOptions{Rate: 0.25, Burst: 1, MaxEntries: 8, Idle: time.Minute}, func(lt *limited) {
			lt.burst("192.0.2.1:1", 1)
			lt.refused("192.0.2.1:1", "4")
			time.Sleep(1500 * time.Millisecond)
			lt.refused("192.0.2.1:1", "3")
			time.Sleep(2499 * time.Millisecond)
			lt.refused("192.0.2.1:1", "1")
			time.Sleep(time.Millisecond)
			lt.burst("192.0.2.1:1", 1)
		})
	})

	t.Run("the CSP report profile", func(t *testing.T) {
		t.Parallel()

		inBubble(t, httpx.CSPReportLimiterOptions(), func(lt *limited) {
			lt.burst("192.0.2.1:1", 5)
			lt.refused("192.0.2.1:1", "1")
			time.Sleep(time.Second)
			lt.burst("192.0.2.1:1", 1)
			lt.refused("192.0.2.1:1", "1")
		})
	})

	t.Run("each client has a bucket of its own", func(t *testing.T) {
		t.Parallel()

		inBubble(t, pages, func(lt *limited) {
			lt.burst("192.0.2.1:1", 40)
			lt.refused("192.0.2.1:1", "1")
			lt.burst("192.0.2.2:1", 40)
			lt.burst("[2001:db8:0:1::1]:1", 40)
			lt.burst("[2001:db8:0:2::1]:1", 40)
		})
	})

	t.Run("an IPv6 /64 shares one bucket", func(t *testing.T) {
		t.Parallel()

		inBubble(t, pages, func(lt *limited) {
			lt.burst("[2001:db8:0:1::1]:1", 20)
			lt.burst("[2001:db8:0:1:ffff:ffff:ffff:ffff]:2", 20)
			lt.refused("[2001:db8:0:1:1234::5]:3", "1")
			lt.burst("[2001:db8:0:2::1]:1", 1)
		})
	})

	t.Run("an IPv4 address shares one bucket however it is spelt", func(t *testing.T) {
		t.Parallel()

		inBubble(t, pages, func(lt *limited) {
			lt.burst("192.0.2.1:1", 20)
			lt.burst("[::ffff:192.0.2.1]:2", 20)
			lt.refused("192.0.2.1:3", "1")
			lt.burst("192.0.2.0:1", 1)
		})
	})

	t.Run("requests with no address share one bucket", func(t *testing.T) {
		t.Parallel()

		inBubble(t, pages, func(lt *limited) {
			lt.burst("pipe", 20)
			lt.burst("", 20)
			lt.refused("pipe", "1")
			lt.burst("192.0.2.1:1", 1)
		})
	})

	t.Run("an IPv6 /48 shares a bucket eight times as large", func(t *testing.T) {
		t.Parallel()

		inBubble(t, pages, func(lt *limited) {
			for n := range 8 {
				lt.burst(fmt.Sprintf("[2001:db8:1:%x::1]:1", n), 40)
			}
			// A /64 of its own, but the /48's 320 are spent.
			lt.refused("[2001:db8:1:ff::1]:1", "1")
			// Another /48 has its own.
			lt.burst("[2001:db8:2:1::1]:1", 40)
			// The /48 gains a token each 12.5 ms.
			time.Sleep(12500 * time.Microsecond)
			lt.burst("[2001:db8:1:ff::1]:1", 1)
			lt.refused("[2001:db8:1:ff::1]:1", "1")
		})
	})

	t.Run("a /48's refusal takes nothing from the /64", func(t *testing.T) {
		t.Parallel()

		inBubble(t, pages, func(lt *limited) {
			for n := range 8 {
				lt.burst(fmt.Sprintf("[2001:db8:1:%x::1]:1", n), 40)
			}
			for range 40 {
				lt.refused("[2001:db8:1:ff::1]:1", "1")
			}
			// Enough for 40 more from the /48, and 5 from a /64 that the
			// refusals had emptied.
			time.Sleep(500 * time.Millisecond)
			lt.burst("[2001:db8:1:ff::1]:1", 40)
			lt.refused("[2001:db8:1:ff::1]:1", "1")
		})
	})

	t.Run("a /64's refusal takes nothing from the /48", func(t *testing.T) {
		t.Parallel()

		inBubble(t, pages, func(lt *limited) {
			lt.burst("[2001:db8:1::1]:1", 40)
			for range 280 {
				lt.refused("[2001:db8:1::1]:1", "1")
			}
			for n := 1; n <= 7; n++ {
				lt.burst(fmt.Sprintf("[2001:db8:1:%x::1]:1", n), 40)
			}
			lt.refused("[2001:db8:1:8::1]:1", "1")
		})
	})

	t.Run("Retry-After is the longer wait of the buckets that refuse", func(t *testing.T) {
		t.Parallel()

		// A /64 gains a token each 4 s, and its /48 one each 0.5 s.
		inBubble(t, httpx.LimiterOptions{Rate: 0.25, Burst: 1, MaxEntries: 64, Idle: time.Minute}, func(lt *limited) {
			for n := range 8 {
				lt.burst(fmt.Sprintf("[2001:db8:1:%x::1]:1", n), 1)
			}
			// Refused by the /48 alone.
			lt.refused("[2001:db8:1:ff::1]:1", "1")
			// Refused by both.
			lt.refused("[2001:db8:1:0::1]:1", "4")
		})
	})

	t.Run("a ClientIP that finds an invalid address is taken to find none", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			l, err := httpx.NewLimiter(pages, time.Now)
			if err != nil {
				t.Fatal(err)
			}
			invalid := newLimitedBy(t, l, func(*http.Request) (netip.Addr, bool) { return netip.Addr{}, true })
			none := newLimitedBy(t, l, func(*http.Request) (netip.Addr, bool) { return netip.Addr{}, false })
			// One bucket, charged once a request.
			invalid.burst("192.0.2.1:1", 20)
			none.burst("192.0.2.2:1", 20)
			invalid.refused("192.0.2.1:1", "1")
			none.refused("192.0.2.2:1", "1")
			if got := l.Len(); got != 1 {
				t.Errorf("Len() = %d, want 1: the bucket of requests with no address", got)
			}
		})
	})

	t.Run("a clock that goes back takes no token", func(t *testing.T) {
		t.Parallel()

		clock := newManualClock()
		l, err := httpx.NewLimiter(pages, clock.now)
		if err != nil {
			t.Fatal(err)
		}
		lt := newLimited(t, l)
		lt.burst("192.0.2.1:1", 39)
		clock.add(-time.Hour)
		lt.burst("192.0.2.1:1", 1)
		lt.refused("192.0.2.1:1", "1")
	})

	t.Run("a clock that goes back freezes no bucket", func(t *testing.T) {
		t.Parallel()

		clock := newManualClock()
		l, err := httpx.NewLimiter(pages, clock.now)
		if err != nil {
			t.Fatal(err)
		}
		lt := newLimited(t, l)
		lt.burst("192.0.2.1:1", 40)
		clock.add(-time.Hour)
		lt.refused("192.0.2.1:1", "1")
		// Time counts again from where the clock went back to.
		clock.add(100 * time.Millisecond)
		lt.burst("192.0.2.1:1", 1)
		lt.refused("192.0.2.1:1", "1")
	})
}

// manualClock is a clock a test sets, safe for concurrent use.
type manualClock struct {
	mu sync.Mutex
	at time.Time
}

func newManualClock() *manualClock {
	return &manualClock{at: time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)}
}

func (c *manualClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *manualClock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
}

// addrOf returns the address of the n-th client TestLimiterBounded
// invents: IPv4 for even n, and for odd n, IPv6 in a /48 of its own, so
// that it has two buckets, its /64's and its /48's.
func addrOf(n int) string {
	if n%2 == 0 {
		return fmt.Sprintf("198.18.%d.%d:1", n>>8, n&0xff)
	}
	return fmt.Sprintf("[2001:db8:%x::1]:1", n)
}

func TestLimiterBounded(t *testing.T) {
	t.Parallel()

	const maxEntries = 64
	o := httpx.LimiterOptions{Rate: 1, Burst: 2, MaxEntries: maxEntries, Idle: 10 * time.Second}

	t.Run("ten times as many clients as entries", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			l, err := httpx.NewLimiter(o, time.Now)
			if err != nil {
				t.Fatal(err)
			}
			lt := newLimited(t, l)
			// A client that spends its burst, then is pushed out by the
			// clients after it.
			lt.burst("192.0.2.1:1", 2)
			lt.refused("192.0.2.1:1", "1")
			for n := range 10 * maxEntries {
				// Every new client is let in, however full the table.
				lt.burst(addrOf(n), 1)
				if got := l.Len(); got > maxEntries {
					t.Fatalf("after %d clients, Len() = %d, over MaxEntries %d", n+2, got, maxEntries)
				}
			}
			if got := l.Len(); got != maxEntries {
				t.Errorf("Len() = %d, want MaxEntries %d", got, maxEntries)
			}
			// The clients seen last keep their buckets: each has one token
			// left of its two.
			last := addrOf(10*maxEntries - 1)
			lt.burst(last, 1)
			lt.refused(last, "1")
			// The client seen longest ago was forgotten, and starts afresh.
			lt.burst("192.0.2.1:1", 2)
			lt.refused("192.0.2.1:1", "1")
		})
	})

	t.Run("an IPv6 client's two buckets both count", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			l, err := httpx.NewLimiter(o, time.Now)
			if err != nil {
				t.Fatal(err)
			}
			lt := newLimited(t, l)
			lt.burst(addrOf(1), 1)
			if got := l.Len(); got != 2 {
				t.Errorf("after one IPv6 client, Len() = %d, want 2, its /64's bucket and its /48's", got)
			}
			lt.burst(addrOf(0), 1)
			if got := l.Len(); got != 3 {
				t.Errorf("after an IPv4 client too, Len() = %d, want 3", got)
			}
		})
	})

	t.Run("idle clients are forgotten", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			l, err := httpx.NewLimiter(o, time.Now)
			if err != nil {
				t.Fatal(err)
			}
			lt := newLimited(t, l)
			for n := range maxEntries {
				lt.burst(addrOf(n), 1)
			}
			time.Sleep(o.Idle - time.Second)
			// Seen a second before the rest go idle.
			lt.burst(addrOf(0), 1)
			lt.burst(addrOf(1), 1)
			time.Sleep(time.Second)
			// Each request forgets at least one idle client while there
			// is one, so maxEntries requests forget them all.
			for range maxEntries {
				lt.from("192.0.2.1:1")
			}
			if got := l.Len(); got != 4 {
				t.Errorf("after the others went idle, Len() = %d, want 4: the two clients seen since, one with two "+
					"buckets, and 192.0.2.1", got)
			}
		})
	})

	t.Run("a /48 that is refused makes no buckets", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			pages := httpx.LimiterOptions{Rate: 10, Burst: 40, MaxEntries: 16, Idle: time.Minute}
			l, err := httpx.NewLimiter(pages, time.Now)
			if err != nil {
				t.Fatal(err)
			}
			lt := newLimited(t, l)
			// A client that has spent its burst, and must not get it back
			// by being pushed out.
			lt.burst("192.0.2.1:1", 40)
			lt.refused("192.0.2.1:1", "1")
			// One /48 spends its own burst through eight /64s, then
			// floods fresh /64s, each refused by the /48's bucket.
			for n := range 8 {
				lt.burst(fmt.Sprintf("[2001:db8:1:%x::1]:1", n), 40)
			}
			before := l.Len()
			for n := range 1000 {
				lt.refused(fmt.Sprintf("[2001:db8:1:%x:1::1]:1", n), "1")
			}
			if got := l.Len(); got != before {
				t.Errorf("after the flood, Len() = %d, want %d: no bucket for a refused /64", got, before)
			}
			lt.refused("192.0.2.1:1", "1")
		})
	})

	t.Run("a refused client's bucket is used, and kept", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			l, err := httpx.NewLimiter(httpx.LimiterOptions{Rate: 10, Burst: 40, MaxEntries: 4, Idle: time.Minute}, time.Now)
			if err != nil {
				t.Fatal(err)
			}
			lt := newLimited(t, l)
			lt.burst("192.0.2.1:1", 40)
			lt.burst("192.0.2.2:1", 1)
			lt.burst("192.0.2.3:1", 1)
			// Refused, and so used last: the next new clients push out
			// 192.0.2.2 and 192.0.2.3 before it.
			lt.refused("192.0.2.1:1", "1")
			for _, a := range []string{"192.0.2.4:1", "192.0.2.5:1", "192.0.2.6:1"} {
				lt.burst(a, 1)
			}
			lt.refused("192.0.2.1:1", "1")
		})
	})

	t.Run("a clock that goes back stalls no forgetting", func(t *testing.T) {
		t.Parallel()

		clock := newManualClock()
		l, err := httpx.NewLimiter(o, clock.now)
		if err != nil {
			t.Fatal(err)
		}
		lt := newLimited(t, l)
		lt.burst("192.0.2.1:1", 1)
		clock.add(-time.Hour)
		lt.burst("192.0.2.2:1", 1)
		// Idle has passed for both since each was seen, counting from
		// where the clock went back to.
		clock.add(o.Idle)
		for range maxEntries {
			lt.from("192.0.2.3:1")
		}
		if got := l.Len(); got != 1 {
			t.Errorf("Len() = %d, want 1: 192.0.2.3 alone", got)
		}
	})

	t.Run("many clients at once", func(t *testing.T) {
		t.Parallel()

		synctest.Test(t, func(t *testing.T) {
			l, err := httpx.NewLimiter(o, time.Now)
			if err != nil {
				t.Fatal(err)
			}
			lt := newLimited(t, l)
			var wg sync.WaitGroup
			var refused atomic.Int64
			for g := range 8 {
				wg.Go(func() {
					for n := range 2 * maxEntries {
						if lt.from(addrOf(g*2*maxEntries+n)).Code != http.StatusOK {
							refused.Add(1)
						}
					}
				})
			}
			wg.Wait()
			if got := l.Len(); got != maxEntries {
				t.Errorf("Len() = %d, want MaxEntries %d", got, maxEntries)
			}
			if refused.Load() != 0 {
				t.Errorf("%d first requests from new clients were refused, want none", refused.Load())
			}
		})
	})

	t.Run("the zero Limiter holds nothing", func(t *testing.T) {
		t.Parallel()

		var l httpx.Limiter
		if got := l.Len(); got != 0 {
			t.Errorf("the zero Limiter's Len() = %d, want 0", got)
		}
	})
}

// TestLimiterAcceptsTheStageOneValues checks that the limits the account
// pages use are the values the presets return, that each is accepted, and
// that each admits its burst from one address, a /48 eight times as many,
// then refuses with the wait one token takes in the bucket that is empty.
func TestLimiterAcceptsTheStageOneValues(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		preset func() httpx.LimiterOptions
		o      httpx.LimiterOptions
		// retry is the whole seconds a token takes, and networkRetry the
		// same for a /48's bucket, which gains 8 times as fast.
		retry, networkRetry string
	}{
		{
			"sign-in", httpx.SignInLimiterOptions,
			httpx.LimiterOptions{Rate: 1.0 / 12, Burst: 25, MaxEntries: 65536, Idle: 10 * time.Minute},
			"12", "2",
		},
		{
			"new accounts", httpx.NewAccountLimiterOptions,
			httpx.LimiterOptions{Rate: 1.0 / 720, Burst: 5, MaxEntries: 65536, Idle: time.Hour},
			"720", "90",
		},
		{
			"setup", httpx.SetupLimiterOptions,
			httpx.LimiterOptions{Rate: 1.0 / 60, Burst: 5, MaxEntries: 65536, Idle: 10 * time.Minute},
			"60", "8",
		},
		{
			"reset", httpx.ResetLimiterOptions,
			httpx.LimiterOptions{Rate: 1.0 / 60, Burst: 5, MaxEntries: 65536, Idle: 10 * time.Minute},
			"60", "8",
		},
		{
			// The 11th within 10 s is refused, for the 10 s one token takes.
			"subscribe", httpx.SubscribeLimiterOptions,
			httpx.LimiterOptions{Rate: 0.1, Burst: 10, MaxEntries: 65536, Idle: 10 * time.Minute},
			"10", "2",
		},
		{
			// 200 a day, alone: the 201st at once is refused, for the 432 s
			// one token takes.
			"sign-in by the day", httpx.SignInDailyLimiterOptions,
			httpx.LimiterOptions{Rate: 1.0 / 432, Burst: 200, MaxEntries: 65536, Idle: 24 * time.Hour},
			"432", "54",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := tt.preset(); got != tt.o {
				t.Errorf("the %s preset = %+v, want %+v", tt.name, got, tt.o)
			}
			synctest.Test(t, func(t *testing.T) {
				l, err := httpx.NewLimiter(tt.o, time.Now)
				if err != nil {
					t.Fatalf("NewLimiter(%+v): %v", tt.o, err)
				}
				lt := newLimited(t, l)
				lt.burst("192.0.2.1:1", tt.o.Burst)
				lt.refused("192.0.2.1:1", tt.retry)

				// A /48 holds eight bursts, spent by eight /64s in it.
				for n := range 8 {
					lt.burst(fmt.Sprintf("[2001:db8:1:%x::1]:1", n), tt.o.Burst)
				}
				lt.refused("[2001:db8:1:ff::1]:1", tt.networkRetry)
			})
		})
	}
}

// TestLimiterBands: a Limiter of several bands serves a request only when
// each band's buckets have a token, takes none from any band for one it
// refuses, and tells it to wait the longest of the waits that refused it.
func TestLimiterBands(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		quick := httpx.LimiterOptions{Rate: 1, Burst: 2, MaxEntries: 16, Idle: 2 * time.Second}
		slow := httpx.LimiterOptions{Rate: 1.0 / 100, Burst: 3, MaxEntries: 16, Idle: 300 * time.Second}
		l, err := httpx.NewLimiterOf(time.Now, quick, slow)
		if err != nil {
			t.Fatalf("NewLimiterOf: %v", err)
		}
		lt := newLimited(t, l)
		const one = "192.0.2.1:1"
		lt.burst(one, 2)
		// The quick band is empty, the slow one has 1 left: the quick one
		// answers.
		lt.refused(one, "1")
		time.Sleep(time.Second)
		lt.burst(one, 1)
		// Both are empty now, the slow one 0.01 tokens in, a token a 100 s:
		// the longer wait answers.
		lt.refused(one, "99")
		time.Sleep(time.Second)
		// The quick band has a token again, the slow one none: the slow one
		// answers, and the refusal takes the quick one's token from no one,
		// so the next refusal is the slow one's too.
		lt.refused(one, "98")
		lt.refused(one, "98")
		// A pause past the quick band's idle forgets its bucket, which is
		// full by then, but not the slow band's, whose own idle is longer:
		// its count stands.
		time.Sleep(3 * time.Second)
		lt.refused(one, "95")
		if n := lt.reached.Load(); n != 3 {
			t.Errorf("%d requests reached the handler, want 3", n)
		}
		lt.burst("192.0.2.2:1", 2)
	})
}

// TestLimiterBandsKeepTheirOwn: each band of a Limiter keeps its buckets
// in a list and a bound of its own: a flood of addresses past one band's
// bound drops none of the other's entries, and each band's buckets are
// forgotten after its own idle time, whatever the other band's.
func TestLimiterBandsKeepTheirOwn(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		quick := httpx.LimiterOptions{Rate: 1, Burst: 1, MaxEntries: 2, Idle: time.Second}
		slow := httpx.LimiterOptions{Rate: 1.0 / 3600, Burst: 1, MaxEntries: 8, Idle: time.Hour}
		l, err := httpx.NewLimiterOf(time.Now, quick, slow)
		if err != nil {
			t.Fatalf("NewLimiterOf: %v", err)
		}
		lt := newLimited(t, l)
		const first = "192.0.2.1:1"
		lt.burst(first, 1)
		// Five more addresses at once: far past the quick band's 2, within
		// the slow band's 8.
		for i := range 5 {
			lt.burst(fmt.Sprintf("192.0.2.%d:1", i+2), 1)
		}
		if n := l.Len(); n != 2+6 {
			t.Errorf("the Limiter keeps %d buckets, want 2 of the quick band and 6 of the slow", n)
		}
		time.Sleep(time.Second)
		// The first address's slow bucket is still kept, and empty.
		lt.refused(first, "3599")

		// Its quick buckets idle past the quick band's second, every one
		// is forgotten, though the slow band's, used as long ago, stay.
		time.Sleep(2 * time.Second)
		lt.burst("192.0.2.99:1", 1)
		if n := l.Len(); n != 1+7 {
			t.Errorf("after the quick band's idle, the Limiter keeps %d buckets, want the new address's quick one "+
				"and 7 slow ones", n)
		}
	})
}

// TestSignInLimitsByTheDay: the sign-in's two bands, at the pace the
// 5-minute one allows, a request every 12 s: once the day's 200 and what
// the daily bucket gains meanwhile are spent, the daily band refuses with
// its own wait; another address passes; and a burst of 26 at once is
// refused by the 5-minute band, the stricter then, after 12 s.
func TestSignInLimitsByTheDay(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		l, err := httpx.NewLimiterOf(time.Now, httpx.SignInLimiterOptions(), httpx.SignInDailyLimiterOptions())
		if err != nil {
			t.Fatalf("NewLimiterOf: %v", err)
		}
		lt := newLimited(t, l)
		const one = "192.0.2.1:1"
		lt.burst(one, 25)
		lt.refused(one, "12")

		start := time.Now()
		served := 25
		var w *httptest.ResponseRecorder
		for range 400 {
			time.Sleep(12 * time.Second)
			if w = lt.from(one); w.Code != http.StatusOK {
				break
			}
			served++
		}
		// The daily bucket held 200, and gains one every 432 s.
		gained := int(time.Since(start) / (432 * time.Second))
		if served != 200+gained {
			t.Errorf("%d requests were served in %v, want %d: 200, and the %d the day's bucket gained", served,
				time.Since(start), 200+gained, gained)
		}
		retry, err := strconv.Atoi(w.Header().Get("Retry-After"))
		if w.Code != http.StatusTooManyRequests || err != nil || retry <= 12 || retry > 432 ||
			w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("the refusal = %d, Retry-After %q, Cache-Control %q; want 429, the daily bucket's wait, no-store",
				w.Code, w.Header().Get("Retry-After"), w.Header().Get("Cache-Control"))
		}
		lt.burst("192.0.2.2:1", 25)
	})
}

func FuzzLimiterOptions(f *testing.F) {
	for _, o := range []httpx.LimiterOptions{
		httpx.PageLimiterOptions(), httpx.CSPReportLimiterOptions(), httpx.SignInLimiterOptions(),
		httpx.SignInDailyLimiterOptions(), httpx.NewAccountLimiterOptions(), httpx.SetupLimiterOptions(),
		{Rate: 0.25, Burst: 1, MaxEntries: 16, Idle: 4 * time.Second},
		{Rate: httpx.Rate(math.Ldexp(1953125, -54)), Burst: 1, MaxEntries: 16, Idle: math.MaxInt64},
		{Rate: 1.25e8, Burst: 3, MaxEntries: 16, Idle: time.Second},
		{Rate: 3, Burst: 7, MaxEntries: 16, Idle: 2334 * time.Millisecond},
		{Rate: 1.25e8, Burst: 1 << 50, MaxEntries: 16, Idle: math.MaxInt64},
	} {
		f.Add(float64(o.Rate), o.Burst, int64(o.Idle))
	}
	start := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	f.Fuzz(func(t *testing.T, rate float64, burst int, idle int64) {
		o := httpx.LimiterOptions{Rate: httpx.Rate(rate), Burst: burst, MaxEntries: 16, Idle: time.Duration(idle)}
		l, err := httpx.NewLimiter(o, func() time.Time { return start })
		if err != nil {
			if !errors.Is(err, httpx.ErrInvalid) || l != nil {
				t.Fatalf("NewLimiter(%+v) = %v, %v; want nil and an error wrapping ErrInvalid", o, l, err)
			}
			return
		}
		// Accepted, so a token takes at least a nanosecond and a bucket
		// fills within Idle: at one instant, a client has exactly Burst
		// requests, and is then told to wait no longer than Idle / Burst.
		lt := newLimited(t, l)
		check := func(spend func(), refused string, buckets int) {
			spend()
			w := lt.from(refused)
			if w.Code != http.StatusTooManyRequests {
				t.Fatalf("with %+v, the request past the burst = %d, want 429", o, w.Code)
			}
			after, err := strconv.ParseInt(w.Header().Get("Retry-After"), 10, 64)
			limit := int64(math.Ceil(float64(o.Idle) / float64(buckets*o.Burst) / float64(time.Second)))
			if err != nil || after < 1 || after > limit {
				t.Fatalf("with %+v, Retry-After = %q, want 1 to %d", o, w.Header().Get("Retry-After"), limit)
			}
		}
		if burst > 32 {
			if w := lt.from("192.0.2.1:1"); w.Code != http.StatusOK {
				t.Fatalf("with %+v, a first request = %d, want 200", o, w.Code)
			}
			return
		}
		check(func() { lt.burst("192.0.2.1:1", burst) }, "192.0.2.1:1", 1)
		// A /48 holds eight bursts, spent by eight /64s in it.
		check(func() {
			for n := range 8 {
				lt.burst(fmt.Sprintf("[2001:db8:1:%x::1]:1", n), burst)
			}
		}, "[2001:db8:1:ff::1]:1", 8)
	})
}

func TestLimiterRefusalIsNotStored(t *testing.T) {
	t.Parallel()

	for name, o := range map[string]httpx.LimiterOptions{
		"pages":       httpx.PageLimiterOptions(),
		"CSP reports": httpx.CSPReportLimiterOptions(),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			synctest.Test(t, func(t *testing.T) {
				l, err := httpx.NewLimiter(o, time.Now)
				if err != nil {
					t.Fatal(err)
				}
				lt := newLimited(t, l)
				lt.burst("192.0.2.1:1", o.Burst)
				w := lt.from("192.0.2.1:1")
				if w.Code != http.StatusTooManyRequests {
					t.Fatalf("the request past the burst = %d, want 429", w.Code)
				}
				// The refusal answers this client alone, for now: no
				// cache may keep it.
				if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
					t.Errorf("the 429 has Cache-Control %q, want no-store", cc)
				}
			})
		})
	}
}

// TestLimiterSkipsWhatSkipSays: a request skip reports true for passes
// MiddlewareSkipping's limiter whatever its client has spent, and spends
// nothing; every other request is limited as Middleware limits it.
func TestLimiterSkipsWhatSkipSays(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		o := httpx.PageLimiterOptions()
		l, err := httpx.NewLimiter(o, time.Now)
		if err != nil {
			t.Fatal(err)
		}
		reached := 0
		h := l.MiddlewareSkipping(httpx.NewClientIP(nil), refuser{}, func(r *http.Request) bool {
			return r.URL.Path == "/skipped"
		})(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			reached++
			w.WriteHeader(http.StatusOK)
		}))
		send := func(path string) int {
			r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil)
			r.RemoteAddr = "192.0.2.1:1"
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			return w.Code
		}
		for i := range 3 * o.Burst {
			if code := send("/skipped"); code != http.StatusOK {
				t.Fatalf("skipped request %d = %d, want 200", i+1, code)
			}
		}
		for i := range o.Burst {
			if code := send("/limited"); code != http.StatusOK {
				t.Fatalf("limited request %d = %d, want 200: the skipped requests spent its tokens", i+1, code)
			}
		}
		if code := send("/limited"); code != http.StatusTooManyRequests {
			t.Errorf("the limited request past the burst = %d, want 429", code)
		}
		if code := send("/skipped"); code != http.StatusOK {
			t.Errorf("a skipped request once the client is refused = %d, want 200", code)
		}
		if want := 3*o.Burst + o.Burst + 1; reached != want {
			t.Errorf("%d requests reached the handler, want %d", reached, want)
		}
	})

	t.Run("no skip", func(t *testing.T) {
		t.Parallel()

		defer func() {
			if recover() == nil {
				t.Error("MiddlewareSkipping(nil skip) returned, want a panic: only a bug passes it")
			}
		}()
		l, err := httpx.NewLimiter(httpx.PageLimiterOptions(), time.Now)
		if err != nil {
			t.Fatal(err)
		}
		l.MiddlewareSkipping(httpx.NewClientIP(nil), refuser{}, nil)
	})
}

// TestLimiterByKey: AdmitKey spends from a bucket of its key alone, as
// Admit spends from a client's: Burst at once, then one each 1 / Rate,
// each key apart from the others and from every client's address, in a
// table of at most MaxEntries buckets.
func TestLimiterByKey(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		o := httpx.LimiterOptions{Rate: 10, Burst: 3, MaxEntries: 4, Idle: time.Minute}
		l, err := httpx.NewLimiter(o, time.Now)
		if err != nil {
			t.Fatal(err)
		}
		for i := range o.Burst {
			if wait, ok := l.AdmitKey("a.example"); !ok {
				t.Fatalf("AdmitKey(a.example) %d of %d refused, wait %v", i+1, o.Burst, wait)
			}
		}
		wait, ok := l.AdmitKey("a.example")
		if ok || wait != 100*time.Millisecond {
			t.Errorf("AdmitKey(a.example) past the burst = %v, %t; want 100ms, false", wait, ok)
		}
		// Another key, and a request with no address, which a key's bucket
		// never stands for, the empty key's included, have their own.
		if _, ok := l.AdmitKey("b.example"); !ok {
			t.Error("AdmitKey(b.example) refused: it spent from a.example's bucket")
		}
		if _, ok := l.AdmitKey(""); !ok {
			t.Error(`AdmitKey("") refused`)
		}
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
		if _, ok := l.Admit(r, func(*http.Request) (netip.Addr, bool) { return netip.Addr{}, false }); !ok {
			t.Error("a request with no address refused: it spent from a key's bucket")
		}
		time.Sleep(100 * time.Millisecond)
		if _, ok := l.AdmitKey("a.example"); !ok {
			t.Error("AdmitKey(a.example) refused once a token came back")
		}
		for n := range 100 {
			l.AdmitKey(strconv.Itoa(n) + ".example")
		}
		if got := l.Len(); got > o.MaxEntries {
			t.Errorf("the Limiter keeps %d buckets, want at most %d", got, o.MaxEntries)
		}
	})

	t.Run("not made", func(t *testing.T) {
		t.Parallel()

		defer func() {
			if recover() == nil {
				t.Error("AdmitKey on the zero Limiter returned, want a panic: only a bug calls it")
			}
		}()
		var l httpx.Limiter
		l.AdmitKey("a.example")
	})
}

// TestRefuseTooMany: a request a handler refuses for a limiter is answered
// as Middleware answers one: Retry-After in whole seconds, rounded up, no
// cache, and the Refuser's answer.
func TestRefuseTooMany(t *testing.T) {
	t.Parallel()

	w := httptest.NewRecorder()
	httpx.RefuseTooMany(w, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", nil), 1500*time.Millisecond, refuser{})
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "2" || w.Header().Get("Cache-Control") != "no-store" ||
		w.Body.String() != refusedBody(httpx.RefusedTooMany) {
		t.Errorf("RefuseTooMany = %d, Retry-After %q, Cache-Control %q, body %q; want 429, 2, no-store, the Refuser's",
			w.Code, w.Header().Get("Retry-After"), w.Header().Get("Cache-Control"), w.Body.String())
	}
}
