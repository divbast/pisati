// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package outbound_test

import (
	"errors"
	"net/http"
	"slices"
	"sync"
	"testing"

	"github.com/pisati-platform/pisati/internal/outbound"
)

// hits records the host and path of each request a server receives,
// with its X-Mark field.
type hits struct {
	mu   sync.Mutex
	seen []string
}

func (h *hits) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		h.seen = append(h.seen, r.Host+r.URL.Path+" "+r.Header.Get("X-Mark"))
		h.mu.Unlock()
		next.ServeHTTP(w, r)
	})
}

func (h *hits) all() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.seen)
}

// TestClientRedirectHook: Options.Redirect is called for each redirect
// the client's own checks pass, before the redirect is sent. What it
// changes in the request is sent, and an error it returns stops the
// redirect, so that nothing reaches its target. A redirect to an address
// the client refuses, or past its limit, never reaches the hook.
func TestClientRedirectHook(t *testing.T) {
	t.Parallel()

	var h hits
	srv := serve(t, h.wrap(origin(t, "http://other.example/hop/0", "http://192.168.1.1/hop/0")))
	n := &fakeNet{names: public(), connect: toLoopback(srv)}
	errRefused := errors.New("test: the hook refuses another host")

	var mu sync.Mutex
	var calls []string
	o := outbound.DefaultOptions()
	o.MaxRedirects = 2
	o.Redirect = func(req *http.Request, via []*http.Request) error {
		mu.Lock()
		calls = append(calls, req.URL.Host+req.URL.Path)
		mu.Unlock()
		if req.URL.Host != via[0].URL.Host {
			return errRefused
		}
		req.Header.Set("X-Mark", "changed")
		return nil
	}
	c := guarded(t, o, n)
	called := func() []string {
		mu.Lock()
		defer mu.Unlock()
		out := slices.Clone(calls)
		calls = nil
		return out
	}

	t.Run("a change is sent", func(t *testing.T) {
		req := getRequest(t.Context(), t, "http://public.example/hop/1")
		req.Header.Set("X-Mark", "first")
		resp, err := c.Do(t.Context(), req)
		if err != nil {
			t.Fatal(err)
		}
		if err := resp.Body.Close(); err != nil {
			t.Error(err)
		}
		want := []string{"public.example/hop/1 first", "public.example/hop/0 changed"}
		if got := h.all(); !slices.Equal(got, want) {
			t.Errorf("the server received %q, want %q", got, want)
		}
		if got := called(); !slices.Equal(got, []string{"public.example/hop/0"}) {
			t.Errorf("the hook was called for %q, want the one redirect", got)
		}
	})
	t.Run("an error stops the redirect", func(t *testing.T) {
		before := len(h.all())
		_, _, err := fetch(t.Context(), t, c, "http://public.example/to/0")
		if !errors.Is(err, errRefused) {
			t.Errorf("Do: %v, want the hook's error", err)
		}
		if got := h.all()[before:]; !slices.Equal(got, []string{"public.example/to/0 "}) {
			t.Errorf("the server received %q, want the first request alone", got)
		}
		if got := called(); !slices.Equal(got, []string{"other.example/hop/0"}) {
			t.Errorf("the hook was called for %q, want the one redirect", got)
		}
	})
	t.Run("the client's own checks come first", func(t *testing.T) {
		_, _, err := fetch(t.Context(), t, c, "http://public.example/to/1")
		if !errors.Is(err, outbound.ErrAddressRefused) {
			t.Errorf("a redirect to a refused address: %v, want ErrAddressRefused", err)
		}
		_, _, err = fetch(t.Context(), t, c, "http://public.example/hop/3")
		if !errors.Is(err, outbound.ErrTooManyRedirects) {
			t.Errorf("three redirects: %v, want ErrTooManyRedirects", err)
		}
		want := []string{"public.example/hop/2", "public.example/hop/1"}
		if got := called(); !slices.Equal(got, want) {
			t.Errorf("the hook was called for %q, want %q: not for a refused address or a redirect past the limit", got, want)
		}
	})
}
