// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"bytes"
	"context"
	"crypto/x509"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/indieauth"
	"github.com/divbast/pisati/internal/outbound"
)

const appURL = "https://example.com/"

func clientID(t *testing.T, raw string) indieauth.ClientID {
	t.Helper()
	id, err := indieauth.ParseClientID(raw)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func guardedApp(t *testing.T, o outbound.Options) *outbound.Client {
	t.Helper()
	d, err := outbound.New(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.CloseIdleConnections)
	return d
}

func appServer(t *testing.T, h http.HandlerFunc) *outbound.Client {
	t.Helper()
	srv := httptest.NewTLSServer(h)
	t.Cleanup(srv.Close)
	o := app.IndieAuthClientOptions()
	o.RootCAs = x509.NewCertPool()
	o.RootCAs.AddCert(srv.Certificate())
	o.Lookup = func(_ context.Context, host string) ([]netip.Addr, error) {
		if host != "example.com" {
			t.Errorf("unexpected lookup %q", host)
		}
		return []netip.Addr{netip.MustParseAddr("1.2.3.4")}, nil
	}
	o.Connect = func(ctx context.Context, network string, _ netip.AddrPort) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, srv.Listener.Addr().String())
	}
	return guardedApp(t, o)
}

func TestDetailsFromAServer(t *testing.T) {
	t.Parallel()
	d := appServer(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if _, err := io.WriteString(w, `{"client_id":"https://example.com/","client_name":"Pen","redirect_uris":["https://example.com/back"]}`); err != nil {
			t.Error(err)
		}
	})
	lookup := app.AppLookup(d, slog.New(slog.DiscardHandler))
	id := clientID(t, appURL)
	got := lookup(t.Context(), id)
	if got.Loopback || !got.Client.Fetched || got.Client.Name != "Pen" || len(got.Client.Redirects) != 1 {
		t.Fatalf("details %+v", got)
	}
	for range 2 {
		got.Client.Redirects[0] = indieauth.Redirect{}
		got = lookup(t.Context(), id)
		if got.Client.Redirects[0].String() != appURL+"back" {
			t.Error("caller changed cached redirects")
		}
	}
}

func TestRequestSaysNothingOfTheWriter(t *testing.T) {
	t.Parallel()
	d := appServer(t, func(_ http.ResponseWriter, r *http.Request) {
		want := http.Header{"Accept-Encoding": {"gzip"}, "User-Agent": {"Pisati/1.0"}, "Accept": {"application/json, text/html;q=0.9"}}
		if r.Method != http.MethodGet || !reflect.DeepEqual(r.Header, want) {
			t.Errorf("%s %v", r.Method, r.Header)
		}
	})
	if !app.AppLookup(d, slog.New(slog.DiscardHandler))(t.Context(), clientID(t, appURL)).Client.Fetched {
		t.Error("no request")
	}
}

func TestNoFetchForLoopback(t *testing.T) {
	t.Parallel()
	d := new(appReplies)
	lookup := app.AppLookup(d, slog.New(slog.DiscardHandler))
	for _, raw := range []string{"http://127.0.0.1:8080/", "http://localhost/", "http://[::1]/", "https://sub.localhost/", "https://127.1.2.3/", "http://example.com/"} {
		got := lookup(t.Context(), clientID(t, raw))
		if got.Loopback != (raw != "http://example.com/") || d.calls != 0 {
			t.Errorf("%s: %+v, %d calls", raw, got, d.calls)
		}
	}
}

func TestInternalAddressIsAFailedFetch(t *testing.T) {
	t.Parallel()
	o := app.IndieAuthClientOptions()

	o.Lookup = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("10.0.0.5"), netip.MustParseAddr("127.0.0.1")}, nil
	}
	o.Connect = func(context.Context, string, netip.AddrPort) (net.Conn, error) {
		t.Error("unexpected connect")
		return nil, net.ErrClosed
	}
	var logs bytes.Buffer
	lookup := app.AppLookup(guardedApp(t, o), slog.New(slog.NewTextHandler(&logs, nil)))
	for range 2 {
		got := lookup(t.Context(), clientID(t, appURL+"?private"))
		if !reflect.DeepEqual(got, app.ClientDetails{}) {
			t.Errorf("details %+v", got)
		}
	}
	s := logs.String()
	if strings.Count(s, "\n") != 1 || !strings.Contains(s, "host=example.com") || !strings.Contains(s, "kind=refused") || strings.Contains(s, "private") {
		t.Errorf("log %q", s)
	}
}

func TestRedirectIsNotFollowed(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	d := appServer(t, func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.Header().Set("Location", "https://other.example/")
		w.WriteHeader(http.StatusFound)
	})
	if app.AppLookup(d, slog.New(slog.DiscardHandler))(t.Context(), clientID(t, appURL)).Client.Fetched || calls.Load() != 1 {
		t.Errorf("redirect, %d calls", calls.Load())
	}
}

func TestCaps(t *testing.T) {
	t.Parallel()
	d := appServer(t, func(w http.ResponseWriter, _ *http.Request) {
		if _, err := io.WriteString(w, strings.Repeat("x", 262145)); err != nil {
			t.Error(err)
		}
	})
	if app.AppLookup(d, slog.New(slog.DiscardHandler))(t.Context(), clientID(t, appURL)).Client.Fetched {
		t.Error("accepted large body")
	}
	synctest.Test(t, func(t *testing.T) {
		o := app.IndieAuthClientOptions()
		done := make(chan struct{})
		o.Lookup = func(context.Context, string) ([]netip.Addr, error) {
			defer close(done)
			time.Sleep(6 * time.Second)
			return nil, net.ErrClosed
		}
		lookup := app.AppLookup(guardedApp(t, o), slog.New(slog.DiscardHandler))
		defer func() { <-done }()
		start := time.Now()
		if lookup(t.Context(), clientID(t, appURL)).Client.Fetched || time.Since(start) != 5*time.Second {
			t.Errorf("timeout after %s", time.Since(start))
		}
	})
}

type appReplies struct {
	calls  int
	status int
	kind   string
}

func (d *appReplies) Do(ctx context.Context, _ *http.Request) (*http.Response, error) {
	d.calls++
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: d.status, Header: http.Header{"Content-Type": {d.kind}}, Body: http.NoBody}, nil
}

// TestAppStatusIsLogged: an app's site that answers with an error is told
// apart in the log from one whose document can't be used.
func TestAppStatusIsLogged(t *testing.T) {
	t.Parallel()
	for status, want := range map[int]string{
		http.StatusBadGateway: "kind=status status=502", http.StatusOK: "kind=response status=200",
	} {
		var logs strings.Builder
		d := &appReplies{status: status, kind: "application/json"}
		app.AppLookup(d, slog.New(slog.NewTextHandler(&logs, nil)))(t.Context(), clientID(t, appURL))
		if !strings.Contains(logs.String(), want) {
			t.Errorf("logged %q, want %q", logs.String(), want)
		}
	}
}

func TestCacheTimes(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := &appReplies{status: http.StatusOK}
		lookup := app.AppLookup(d, slog.New(slog.DiscardHandler))
		id := clientID(t, appURL)
		check := func(n int, good bool) {
			t.Helper()
			if got := lookup(t.Context(), id); got.Client.Fetched != good || d.calls != n {
				t.Fatalf("details %+v after %d calls, want success %t after %d", got, d.calls, good, n)
			}
		}
		check(1, true)
		d.status = http.StatusBadGateway
		time.Sleep(10*time.Minute - time.Second)
		check(1, true)
		time.Sleep(time.Second)
		check(2, false)
		d.status = http.StatusOK
		time.Sleep(time.Minute - time.Second)
		check(2, false)
		time.Sleep(time.Second)
		check(3, true)
	})
}

func TestAppCacheBound(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		d := &appReplies{status: http.StatusOK}
		lookup := app.AppLookup(d, slog.New(slog.DiscardHandler))
		for i := range 257 {
			lookup(t.Context(), clientID(t, fmt.Sprintf("%s?%d", appURL, i)))
			time.Sleep(time.Millisecond)
		}
		for i := 1; i <= 256; i++ {
			lookup(t.Context(), clientID(t, fmt.Sprintf("%s?%d", appURL, i)))
		}
		if d.calls != 257 {
			t.Errorf("%d calls before oldest", d.calls)
		}
		lookup(t.Context(), clientID(t, appURL+"?0"))
		if d.calls != 258 {
			t.Errorf("%d calls after oldest", d.calls)
		}
	})
}

func TestAppFetchCancelled(t *testing.T) {
	t.Parallel()
	d := &appReplies{status: http.StatusOK}
	lookup := app.AppLookup(d, slog.New(slog.DiscardHandler))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	id := clientID(t, appURL)
	lookup(ctx, id)
	if !lookup(t.Context(), id).Client.Fetched {
		t.Error("cached cancellation")
	}
}
