// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package httpx_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/httpx"
)

// richCSP is the strict policy over https, widened as a rich post's page
// widens it.
func richCSP(nonce string) string {
	return "default-src 'none'; script-src 'nonce-" + nonce + "'; style-src 'self'; img-src 'self'; " +
		"font-src 'self'; connect-src 'self'; media-src https:; frame-src https:; form-action 'self'; " +
		"frame-ancestors 'none'; base-uri 'none'; object-src 'none'; style-src-attr 'unsafe-inline'; " +
		"report-uri /_/csp-report; report-to csp; upgrade-insecure-requests"
}

// rich widens the policy as a rich post's page does.
func rich(c *httpx.CSP) {
	c.AllowStyleAttributes()
	c.AllowHTTPSFrames()
	c.AllowHTTPSMedia()
}

func TestWithCSPWidensOneResponse(t *testing.T) {
	t.Parallel()

	// widened is what WithCSP returned to the last handler that called it.
	var widened bool
	mux := http.NewServeMux()
	write := func(w http.ResponseWriter) {
		if _, err := io.WriteString(w, "<p>post</p>"); err != nil {
			t.Errorf("writing the body: %v", err)
		}
	}
	mux.HandleFunc("GET /rich", func(w http.ResponseWriter, r *http.Request) {
		// The handler's own header gives way to the policy.
		w.Header().Set("Content-Security-Policy", "default-src *")
		widened = httpx.WithCSP(r.Context(), rich)
		write(w)
	})
	mux.HandleFunc("GET /flushed", func(w http.ResponseWriter, r *http.Request) {
		widened = httpx.WithCSP(r.Context(), rich)
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Errorf("flushing: %v", err)
		}
	})
	mux.HandleFunc("GET /late", func(w http.ResponseWriter, r *http.Request) {
		write(w)
		widened = httpx.WithCSP(r.Context(), rich)
	})
	mux.HandleFunc("GET /plain", func(w http.ResponseWriter, _ *http.Request) {
		write(w)
	})
	mux.HandleFunc("GET /empty", func(_ http.ResponseWriter, r *http.Request) {
		// net/http writes the header once the handler returns.
		widened = httpx.WithCSP(r.Context(), rich)
	})
	h := httpx.Chain(mux, httpx.SecurityHeaders(baseURL(t, "https://blog.example"), config.HSTSHostOnly, config.Dev{}))

	tests := []struct {
		path  string
		widen bool
		want  func(nonce string) string
	}{
		{path: "/rich", widen: true, want: richCSP},
		{path: "/plain", want: func(n string) string { return strictCSP(n) + "; upgrade-insecure-requests" }},
		{path: "/flushed", widen: true, want: richCSP},
		{path: "/late", want: func(n string) string { return strictCSP(n) + "; upgrade-insecure-requests" }},
		{path: "/empty", widen: true, want: richCSP},
		{path: "/rich", widen: true, want: richCSP},
	}
	for _, tt := range tests {
		var nonce string
		widened = false
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, tt.path, http.NoBody))
		// The nonce is the one the policy names, so read it back from there.
		got := rec.Result().Header.Values("Content-Security-Policy")
		if len(got) == 1 {
			nonce = nonceIn(got[0])
		}
		if want := tt.want(nonce); len(got) != 1 || got[0] != want {
			t.Errorf("GET %s: Content-Security-Policy = %q, want %q", tt.path, got, want)
		}
		if widened != tt.widen {
			t.Errorf("GET %s: WithCSP = %t, want %t", tt.path, widened, tt.widen)
		}
	}

	called := false
	if httpx.WithCSP(t.Context(), func(*httpx.CSP) { called = true }) || called {
		t.Errorf("WithCSP on a context SecurityHeaders never saw = true or ran its function, want false and not run")
	}
}

// nonceIn returns the nonce csp names, or "".
func nonceIn(csp string) string {
	_, rest, _ := strings.Cut(csp, "'nonce-")
	nonce, _, _ := strings.Cut(rest, "'")
	return nonce
}

// widenedCSP is the strict policy over https with each part as the
// widenings give it, in the order the policy writes them.
func widenedCSP(nonce, img, font, media, frame, attr string) string {
	s := "default-src 'none'; script-src 'nonce-" + nonce + "'; style-src 'self'; img-src 'self'" + img +
		"; font-src 'self'" + font + "; connect-src 'self'" + media + frame +
		"; form-action 'self'; frame-ancestors 'none'; base-uri 'none'; object-src 'none'" + attr +
		"; report-uri /_/csp-report; report-to csp; upgrade-insecure-requests"
	return s
}

// origins parses each of list as a SourceOrigin, failing the test on one
// that is not.
func origins(t *testing.T, list ...string) []httpx.SourceOrigin {
	t.Helper()
	out := make([]httpx.SourceOrigin, 0, len(list))
	for _, s := range list {
		o, err := httpx.ParseSourceOrigin(s)
		if err != nil {
			t.Fatalf("ParseSourceOrigin(%q): %v", s, err)
		}
		out = append(out, o)
	}
	return out
}

func TestCSPWidenings(t *testing.T) {
	t.Parallel()

	vimeo := origins(t, "https://player.vimeo.com")
	two := origins(t, "https://w.soundcloud.com", "https://player.vimeo.com", "https://w.soundcloud.com")
	tests := []struct {
		name  string
		widen func(*httpx.CSP)
		want  func(nonce string) string
	}{
		{
			name: "https images", widen: (*httpx.CSP).AllowHTTPSImages,
			want: func(n string) string { return widenedCSP(n, " https:", "", "", "", "") },
		},
		{
			name: "https fonts", widen: (*httpx.CSP).AllowHTTPSFonts,
			want: func(n string) string { return widenedCSP(n, "", " https:", "", "", "") },
		},
		{
			name: "frame origins", widen: func(c *httpx.CSP) { c.AllowFrameSources(vimeo) },
			want: func(n string) string {
				return widenedCSP(n, "", "", "", "; frame-src https://player.vimeo.com", "")
			},
		},
		{
			name: "media origins, each once, sorted", widen: func(c *httpx.CSP) { c.AllowMediaSources(two) },
			want: func(n string) string {
				return widenedCSP(n, "", "", "; media-src https://player.vimeo.com https://w.soundcloud.com", "", "")
			},
		},
		{
			name: "origins after https: add nothing", widen: func(c *httpx.CSP) {
				c.AllowHTTPSFrames()
				c.AllowFrameSources(vimeo)
				c.AllowHTTPSMedia()
				c.AllowMediaSources(two)
			},
			want: func(n string) string { return widenedCSP(n, "", "", "; media-src https:", "; frame-src https:", "") },
		},
		{
			name: "https: after origins replaces them", widen: func(c *httpx.CSP) {
				c.AllowFrameSources(vimeo)
				c.AllowHTTPSFrames()
			},
			want: func(n string) string { return widenedCSP(n, "", "", "", "; frame-src https:", "") },
		},
		{
			name: "no origins add nothing", widen: func(c *httpx.CSP) {
				c.AllowFrameSources(nil)
				c.AllowMediaSources([]httpx.SourceOrigin{})
			},
			want: func(n string) string { return widenedCSP(n, "", "", "", "", "") },
		},
		{
			name: "everything", widen: func(c *httpx.CSP) {
				c.AllowHTTPSImages()
				c.AllowHTTPSFonts()
				c.AllowStyleAttributes()
				c.AllowFrameSources(vimeo)
				c.AllowMediaSources(two)
			},
			want: func(n string) string {
				return widenedCSP(n, " https:", " https:", "; media-src https://player.vimeo.com https://w.soundcloud.com",
					"; frame-src https://player.vimeo.com", "; style-src-attr 'unsafe-inline'")
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var widened, late bool
			h := httpx.Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				widened = httpx.WithCSP(r.Context(), tt.widen)
				w.WriteHeader(http.StatusNoContent)
				// Once the header is written, nothing reaches it.
				late = httpx.WithCSP(r.Context(), func(c *httpx.CSP) {
					c.AllowHTTPSImages()
					c.AllowHTTPSFonts()
					c.AllowHTTPSFrames()
				})
			}), httpx.SecurityHeaders(baseURL(t, "https://blog.example"), config.HSTSHostOnly, config.Dev{}))
			got := get(t, h).Values("Content-Security-Policy")
			if len(got) != 1 {
				t.Fatalf("Content-Security-Policy = %q, want one", got)
			}
			nonce := nonceIn(got[0])
			if want := tt.want(nonce); got[0] != want {
				t.Errorf("Content-Security-Policy =\n%s\nwant\n%s", got[0], want)
			}
			if !widened || late {
				t.Errorf("WithCSP before the header = %t, after = %t; want true, false", widened, late)
			}
			if !strings.Contains(got[0], "; script-src 'nonce-"+nonce+"'; ") {
				t.Errorf("script-src changed: %s", got[0])
			}
		})
	}
}

func TestParseSourceOrigin(t *testing.T) {
	t.Parallel()

	for _, s := range []string{
		"https://www.youtube-nocookie.com", "https://player.vimeo.com", "https://a.b-c.example:8443",
		"https://localhost", "https://x1.org:1", "https://x.org:65535",
	} {
		o, err := httpx.ParseSourceOrigin(s)
		if err != nil || o.String() != s {
			t.Errorf("ParseSourceOrigin(%q) = %q, %v; want it as it is", s, o.String(), err)
		}
	}
	for _, s := range []string{
		"", "http://player.vimeo.com", "https://a b", "https://x.org/p", "https://x.org;", "https://x.org/",
		"https://X.org", "https://", "https://x.org:", "https://x.org:0", "https://x.org:65536", "https://x.org:080",
		"https://x.org:443x", "https://user@x.org", "https://x.org?q", "https://x.org#f", "https://-x.org",
		"https://x-.org", "https://x..org", "https://.x.org", "https://x.org.", "https://[::1]", "https://1.2.3.4",
		"https://x.org 'unsafe-inline'", "https://x.org,y.org", "HTTPS://x.org", "https://x.org\n",
		"https://" + strings.Repeat("a", 64) + ".org", "https://" + strings.Repeat("a.", 127) + "org",
		"https://*.x.org", "https://x.org:8443:1", "https://xn--b-dha.org\x00",
	} {
		if o, err := httpx.ParseSourceOrigin(s); err == nil {
			t.Errorf("ParseSourceOrigin(%q) = %q, want it refused", s, o.String())
		}
	}
	var zero httpx.SourceOrigin
	if zero.String() != "" {
		t.Errorf("the zero SourceOrigin is %q, want \"\"", zero.String())
	}
}

func FuzzParseSourceOrigin(f *testing.F) {
	for _, s := range []string{
		"https://www.youtube-nocookie.com", "https://x.org:8443", "http://x.org", "https://x.org;", "https://a b",
		"https://x.org/p", "https://xn--b-dha.org", "https://1a.org:1",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		o, err := httpx.ParseSourceOrigin(s)
		if err != nil {
			return
		}
		got := o.String()
		if got != s {
			t.Fatalf("ParseSourceOrigin(%q) accepted it as %q", s, got)
		}
		again, err := httpx.ParseSourceOrigin(got)
		if err != nil || again != o {
			t.Fatalf("ParseSourceOrigin(%q), an accepted origin, = %v, %v", got, again, err)
		}
		for _, c := range []byte(got) {
			if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '.' && c != ':' && c != '/' && c != '-' {
				t.Fatalf("ParseSourceOrigin accepted %q, which holds %q", got, c)
			}
		}
	})
}

// TestNoScript: a response whose handler calls NoScript before its header
// is written allows no script at all, script-src 'none', and names no
// nonce anywhere, every other directive as its widenings left it; Nonce
// then gives none. Called once the header is written, it changes
// nothing, as the widenings do. In dev mode it changes nothing either:
// Vite's client needs the nonce.
func TestNoScript(t *testing.T) {
	t.Parallel()

	https := baseURL(t, "https://blog.example")
	local := baseURL(t, "http://localhost:8080")
	tests := []struct {
		name string
		base config.BaseURL
		dev  config.Dev
		// late calls NoScript once the header is written.
		late bool
		// want is the policy, given the response's nonce: "" when it has
		// none.
		want func(nonce string) string
		// keepsNonce is whether Nonce still gives the nonce.
		keepsNonce bool
	}{
		{
			name: "before the header", base: https,
			want: func(string) string {
				return "default-src 'none'; script-src 'none'; style-src 'self'; img-src 'self' https:; " +
					"font-src 'self'; connect-src 'self'; media-src https:; frame-src https:; form-action 'self'; " +
					"frame-ancestors 'none'; base-uri 'none'; object-src 'none'; style-src-attr 'unsafe-inline'; " +
					"report-uri /_/csp-report; report-to csp; upgrade-insecure-requests"
			},
		},
		{
			name: "after the header", base: https, late: true, keepsNonce: true,
			want: func(n string) string {
				return widenedCSP(n, " https:", "", "; media-src https:", "; frame-src https:", "; style-src-attr 'unsafe-inline'")
			},
		},
		{
			name: "in dev mode", base: local, dev: devAt(t, "http://localhost:5174"), keepsNonce: true,
			want: func(n string) string {
				return "default-src 'none'; script-src 'nonce-" + n + "'; style-src 'self' http://localhost:5174 'nonce-" + n +
					"'; img-src 'self' https:; font-src 'self'; connect-src 'self' http://localhost:5174 ws://localhost:5174; " +
					"worker-src 'self' blob:; media-src https:; frame-src https:; form-action 'self'; frame-ancestors 'none'; " +
					"base-uri 'none'; object-src 'none'; style-src-attr 'unsafe-inline'; report-uri /_/csp-report; report-to csp"
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var ran bool
			var nonce string
			var hasNonce bool
			h := httpx.Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				httpx.WithCSP(r.Context(), func(c *httpx.CSP) {
					c.AllowHTTPSImages()
					rich(c)
				})
				if tt.late {
					w.WriteHeader(http.StatusNoContent)
				}
				ran = httpx.WithCSP(r.Context(), (*httpx.CSP).NoScript)
				nonce, hasNonce = httpx.Nonce(r.Context())
			}), httpx.SecurityHeaders(tt.base, config.HSTSHostOnly, tt.dev))
			got := get(t, h).Values("Content-Security-Policy")
			if len(got) != 1 {
				t.Fatalf("Content-Security-Policy = %q, want one", got)
			}
			if want := tt.want(nonceIn(got[0])); got[0] != want {
				t.Errorf("Content-Security-Policy =\n%s\nwant\n%s", got[0], want)
			}
			if ran == tt.late {
				t.Errorf("WithCSP(NoScript) = %t, want %t", ran, !tt.late)
			}
			if hasNonce != tt.keepsNonce || (hasNonce && nonce != nonceIn(got[0])) || (!hasNonce && nonce != "") {
				t.Errorf("Nonce = %q, %t; want the policy's nonce %t", nonce, hasNonce, tt.keepsNonce)
			}
			if !tt.keepsNonce && strings.Contains(got[0], "nonce-") {
				t.Errorf("the policy names a nonce: %s", got[0])
			}
		})
	}
}

func TestEmbedCardPolicyOnlyHere(t *testing.T) {
	t.Parallel()
	h := httpx.Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpx.WithCSP(r.Context(), func(c *httpx.CSP) {
			if r.URL.Path == "/card" {
				c.EmbedCard([32]byte{})
			}
			rich(c)
		})
		w.WriteHeader(http.StatusOK)
	}), httpx.SecurityHeaders(baseURL(t, "https://blog.example"), config.HSTSHostOnly, config.Dev{}))
	for _, path := range []string{"/card", "/post"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), "GET", path, nil))
		got := w.Header().Get("Content-Security-Policy")
		if path == "/card" {
			if got != "default-src 'none'; style-src 'self' 'sha256-AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA='; img-src data:; frame-ancestors *; base-uri 'none'; form-action 'none'; report-uri /_/csp-report; report-to csp" {
				t.Errorf("card policy = %q", got)
			}
		} else if !strings.Contains(got, "frame-ancestors 'none'") {
			t.Errorf("post policy = %q", got)
		}
	}
}
