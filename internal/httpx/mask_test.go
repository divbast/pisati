// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package httpx_test

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/httpx"
)

// secret is what the tests' paths hold where a token goes, made of a
// phrase, so that it is plainly no secret.
var secret = base64.RawURLEncoding.EncodeToString([]byte("what a token holds, for the mask"))

// linkMask returns the PathMask of the one-time links' and the invites'
// patterns, failing the test on an error.
func linkMask(t testing.TB) httpx.PathMask {
	t.Helper()
	m, err := httpx.NewPathMask("/link/{token}", "/invite/{token}")
	if err != nil {
		t.Fatalf("NewPathMask: %v", err)
	}
	return m
}

func TestNewPathMaskRefuses(t *testing.T) {
	t.Parallel()

	for _, p := range []string{
		"", "link/{token}", "/link/token", "/link/{token}/x", "/link/{}", "/{a}/{token}", "/link/{to/ken}",
		"/link/{to{ken}", "/link/token}", "/link/{token",
	} {
		if _, err := httpx.NewPathMask("/invite/{token}", p); err == nil {
			t.Errorf("NewPathMask(%q) = nil error, want one: it is no path with one wildcard last", p)
		} else if !strings.Contains(err.Error(), `"`+p+`"`) {
			t.Errorf("NewPathMask(%q) = %v, want an error naming it", p, err)
		}
	}
	if _, err := httpx.NewPathMask(); err != nil {
		t.Errorf("NewPathMask() = %v, want the PathMask that masks no prefix", err)
	}
}

// TestPathMaskInAccessLog holds the access log's path to the mask: a
// route's own pattern, as MaskPath sets it, and the pattern of a prefix
// for any longer path under it, as its mux matches it, decoded and
// cleaned, whatever answers; any other path as it was sent.
func TestPathMaskInAccessLog(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name, target, masked, want string
	}{
		{name: "a route's own pattern", target: "/x/" + secret, masked: "/x/{token}", want: "/x/{token}"},
		{name: "a link", target: "/link/" + secret, want: "/link/{token}"},
		{name: "an invite", target: "/invite/" + secret, want: "/invite/{token}"},
		{name: "a longer path under the prefix", target: "/link/" + secret + "/more", want: "/link/{token}"},
		{name: "an escaped prefix", target: "/%6Cink/" + secret, want: "/link/{token}"},
		{name: "a dot segment", target: "/a/../link/" + secret, want: "/link/{token}"},
		{name: "a doubled slash", target: "/link//" + secret, want: "/link/{token}"},
		{name: "the prefix alone", target: "/link/", want: "/link/"},
		{name: "a name that starts alike", target: "/linked/" + "nothing", want: "/linked/nothing"},
		{name: "another path", target: "/posts/hello", want: "/posts/hello"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			log, buf := newLog()
			h := httpx.Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tt.masked != "" {
					httpx.MaskPath(r, tt.masked)
				}
				w.WriteHeader(http.StatusNotFound)
			}), httpx.RequestID(), httpx.AccessLog(log, time.Now, linkMask(t)))
			h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, tt.target, http.NoBody))

			records := buf.records(t)
			if len(records) != 1 || records[0]["path"] != tt.want {
				t.Errorf("GET %s logged %s, want one record with the path %s", tt.target, buf, tt.want)
			}
			if strings.Contains(buf.String(), secret) {
				t.Errorf("GET %s logged the secret: %s", tt.target, buf)
			}
		})
	}
}

// TestPathMaskWithoutRequestID holds MaskPath to doing nothing for a
// request that did not pass through RequestID, whose prefix the mask
// still hides.
func TestPathMaskWithoutRequestID(t *testing.T) {
	t.Parallel()

	log, buf := newLog()
	h := httpx.Chain(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		httpx.MaskPath(r, "/x/{token}")
	}), httpx.AccessLog(log, time.Now, linkMask(t)))
	for _, target := range []string{"/x/" + secret, "/link/" + secret} {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(t.Context(), http.MethodGet, target, http.NoBody))
	}
	records := buf.records(t)
	if len(records) != 2 || records[0]["path"] != "/x/"+secret || records[1]["path"] != "/link/{token}" {
		t.Errorf("logged %s, want the first path as it was, and the link's pattern", buf)
	}
}

// TestPathMaskInRecover holds the record of a panic to the mask too: the
// route's pattern that MaskPath set before the panic, and a prefix's.
func TestPathMaskInRecover(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct{ target, masked, want string }{
		{target: "/x/" + secret, masked: "/x/{token}", want: "/x/{token}"},
		{target: "/link/" + secret, want: "/link/{token}"},
	} {
		log, buf := newLog()
		h := httpx.Chain(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			if tt.masked != "" {
				httpx.MaskPath(r, tt.masked)
			}
			panic("a handler that holds " + r.URL.Path)
		}), httpx.RequestID(), httpx.Recover(log, linkMask(t)))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), http.MethodGet, tt.target, http.NoBody))

		records := buf.records(t)
		if w.Code != http.StatusInternalServerError || len(records) != 1 || records[0]["path"] != tt.want {
			t.Errorf("GET %s = %d, logged %s; want 500 and one record with the path %s", tt.target, w.Code, buf, tt.want)
		}
		if strings.Contains(buf.String(), secret) {
			t.Errorf("GET %s logged the secret: %s", tt.target, buf)
		}
	}
}

// FuzzPathMask holds the access log's path, for any path a request
// arrives with, to the pattern of the prefix it lies under once decoded
// and cleaned, or to the path itself when it lies under none: nothing
// past a masked prefix is ever logged.
func FuzzPathMask(f *testing.F) {
	for _, seed := range []string{
		"/link/" + secret, "/link/", "/link", "/%6Cink/x", "/a/../link/x", "/link//x", "/linked/x", "/invite/x/y", "/",
		"/link/%2F", "/./invite/x", "//link/x", "/\xff", "/link/\xff\xfe",
	} {
		f.Add(seed)
	}
	mask := linkMask(f)
	f.Fuzz(func(t *testing.T, target string) {
		u, err := url.ParseRequestURI(target)
		if err != nil || u.Host != "" || !strings.HasPrefix(u.Path, "/") {
			t.Skip("net/http hands a handler no such request")
		}
		log, buf := newLog()
		h := httpx.Chain(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}), httpx.RequestID(),
			httpx.AccessLog(log, time.Now, mask))
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", http.NoBody)
		r.URL, r.RequestURI = u, target
		h.ServeHTTP(httptest.NewRecorder(), r)

		records := buf.records(t)
		if len(records) != 1 {
			t.Fatalf("%q: logged %d records, want 1", target, len(records))
		}
		want := u.Path
		clean := path.Clean(u.Path)
		for prefix, pattern := range map[string]string{"/link/": "/link/{token}", "/invite/": "/invite/{token}"} {
			if len(clean) > len(prefix) && strings.HasPrefix(clean, prefix) {
				want = pattern
			}
		}
		// The JSON log writes each byte of no UTF-8 character as U+FFFD,
		// as a conversion to runes reads it.
		if want = string([]rune(want)); records[0]["path"] != want {
			t.Fatalf("%q: logged the path %v, want %q", target, records[0]["path"], want)
		}
	})
}
