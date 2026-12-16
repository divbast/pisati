// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package outbound_test

import (
	"errors"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/divbast/pisati/internal/outbound"
)

// exempt returns the ExemptHost of raw, failing the test if NewExemptHost
// refuses it.
func exempt(t *testing.T, raw string) outbound.ExemptHost {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("url.Parse(%q): %v", raw, err)
	}
	h, err := outbound.NewExemptHost(u)
	if err != nil {
		t.Fatalf("NewExemptHost(%q): %v", raw, err)
	}
	return h
}

// privateNames are names that resolve to a private address, as an
// issuer on the operator's own network does.
func privateNames() map[string][]netip.Addr {
	return map[string][]netip.Addr{
		"idp.example":    {netip.MustParseAddr("10.0.0.5")},
		"other.internal": {netip.MustParseAddr("10.0.0.5")},
		"public.example": {netip.MustParseAddr("93.184.215.14")},
	}
}

func TestGuardedExemptHost(t *testing.T) {
	t.Parallel()

	opts := outbound.Options{Timeout: 10 * time.Second, MaxBody: 1024, MaxRedirects: 3}
	// over serves origin over loopback, which the client reaches by any
	// name privateNames resolves, with ex exempt.
	over := func(t *testing.T, ex outbound.ExemptHost, redirects ...string) (*outbound.Client, *fakeNet) {
		t.Helper()
		srv := serve(t, origin(t, redirects...))
		o := opts
		o.Exempt = ex
		n := &fakeNet{names: privateNames(), connect: toLoopback(srv)}
		return guarded(t, o, n), n
	}

	t.Run("the exempt host reaches a private address", func(t *testing.T) {
		t.Parallel()

		c, n := over(t, exempt(t, "http://idp.example:8080/realm"))
		status, body, err := fetch(t.Context(), t, c, "http://idp.example:8080/hop/1")
		if err != nil || status != http.StatusOK || body != "done" {
			t.Fatalf("GET the exempt host = %d %q, %v; want 200 done", status, body, err)
		}
		if _, dialled := n.seen(); !slices.Contains(dialled, netip.MustParseAddrPort("10.0.0.5:8080")) {
			t.Errorf("connected to %v, want 10.0.0.5:8080", dialled)
		}
	})

	t.Run("an exempt name is matched in any case", func(t *testing.T) {
		t.Parallel()

		c, _ := over(t, exempt(t, "http://IDP.example:8080"))
		if status, _, err := fetch(t.Context(), t, c, "http://idp.example:8080/hop/0"); err != nil || status != http.StatusOK {
			t.Errorf("GET the host an exempt URL in another case names = %d, %v; want 200", status, err)
		}
	})

	for _, tt := range []struct{ name, url string }{
		{"another host at the same address is refused", "http://other.internal:8080/hop/0"},
		{"the same name on another port is refused", "http://idp.example:8081/hop/0"},
		{"the same name on the scheme's default port is refused", "http://idp.example/hop/0"},
		{"a private literal is refused", "http://10.0.0.5:8080/hop/0"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c, _ := over(t, exempt(t, "http://idp.example:8080"))
			if _, _, err := fetch(t.Context(), t, c, tt.url); !errors.Is(err, outbound.ErrAddressRefused) {
				t.Errorf("GET %s: %v, want an error wrapping ErrAddressRefused", tt.url, err)
			}
		})
	}

	t.Run("a redirect from the exempt host to a private host is refused", func(t *testing.T) {
		t.Parallel()

		for _, to := range []string{"http://other.internal:8080/hop/0", "http://10.0.0.5:8080/hop/0", "http://idp.example:9090/"} {
			c, n := over(t, exempt(t, "http://idp.example:8080"), to)
			if _, _, err := fetch(t.Context(), t, c, "http://idp.example:8080/to/0"); !errors.Is(err, outbound.ErrAddressRefused) {
				t.Errorf("a redirect to %s: %v, want an error wrapping ErrAddressRefused", to, err)
			}
			if _, dialled := n.seen(); !slices.Equal(dialled, []netip.AddrPort{netip.MustParseAddrPort("10.0.0.5:8080")}) {
				t.Errorf("a redirect to %s connected to %v, want the exempt host's 10.0.0.5:8080 alone", to, dialled)
			}
		}
	})

	t.Run("a redirect onto the exempt host from another is refused", func(t *testing.T) {
		t.Parallel()

		c, n := over(t, exempt(t, "http://idp.example:8080"), "http://idp.example:8080/hop/0")
		if _, _, err := fetch(t.Context(), t, c, "http://public.example/to/0"); !errors.Is(err, outbound.ErrAddressRefused) {
			t.Errorf("a redirect from public.example onto the exempt host: %v, want an error wrapping ErrAddressRefused", err)
		}
		if _, dialled := n.seen(); slices.Contains(dialled, netip.MustParseAddrPort("10.0.0.5:8080")) {
			t.Errorf("the redirect connected to the exempt host, %v", dialled)
		}
	})

	t.Run("an exempt address literal", func(t *testing.T) {
		t.Parallel()

		c, _ := over(t, exempt(t, "http://10.0.0.5:8080"))
		if status, _, err := fetch(t.Context(), t, c, "http://10.0.0.5:8080/hop/0"); err != nil || status != http.StatusOK {
			t.Errorf("GET the exempt literal = %d, %v; want 200", status, err)
		}
		if _, _, err := fetch(t.Context(), t, c, "http://10.0.0.5:8081/hop/0"); !errors.Is(err, outbound.ErrAddressRefused) {
			t.Errorf("GET the literal on another port: %v, want an error wrapping ErrAddressRefused", err)
		}
	})

	t.Run("the zero ExemptHost exempts nothing", func(t *testing.T) {
		t.Parallel()

		c, _ := over(t, outbound.ExemptHost{})
		if _, _, err := fetch(t.Context(), t, c, "http://idp.example:8080/hop/0"); !errors.Is(err, outbound.ErrAddressRefused) {
			t.Errorf("GET with no exempt host: %v, want an error wrapping ErrAddressRefused", err)
		}
	})
}

func TestNewExemptHost(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct{ raw, want string }{
		{"https://idp.example/realms/blog", "idp.example:443"},
		{"https://IDP.Example:443", "idp.example:443"},
		{"http://localhost:8080", "localhost:8080"},
		{"http://idp.example", "idp.example:80"},
		{"https://[::1]:8443/", "[::1]:8443"},
		{"https://10.0.0.5", "10.0.0.5:443"},
	} {
		if got := exempt(t, tt.raw).String(); got != tt.want {
			t.Errorf("NewExemptHost(%q).String() = %q, want %q", tt.raw, got, tt.want)
		}
	}
	if got := (outbound.ExemptHost{}).String(); got != "" {
		t.Errorf("the zero ExemptHost's String() = %q, want empty", got)
	}
	for _, raw := range []string{
		"ftp://idp.example/", "https:///path", "mailto:someone@idp.example", "https://idp.example:0/",
		"https://idp.example:99999/",
	} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("url.Parse(%q): %v", raw, err)
		}
		if h, err := outbound.NewExemptHost(u); !errors.Is(err, outbound.ErrInvalid) || h != (outbound.ExemptHost{}) {
			t.Errorf("NewExemptHost(%q) = %v, %v; want the zero ExemptHost and an error wrapping ErrInvalid", raw, h, err)
		}
	}
	if _, err := outbound.NewExemptHost(nil); !errors.Is(err, outbound.ErrInvalid) {
		t.Errorf("NewExemptHost(nil): %v, want an error wrapping ErrInvalid", err)
	}
}

func TestGuardedHTTPClient(t *testing.T) {
	t.Parallel()
	f := newGuardedHTTPClient(t)
	t.Run("it sends as Do does", f.caseItSendsAsDoDoes)
	f.runRefusedAddresses(t)
	t.Run("a redirect is checked", f.caseARedirectIsChecked)
	t.Run("redirects are held to MaxRedirects", f.caseRedirectsAreHeldToMaxredirects)
	t.Run("the body is held to MaxBody", f.caseTheBodyIsHeldToMaxbody)
	t.Run("a caller's Accept-Encoding is refused", f.caseACallerSAcceptEncodingIs)
	t.Run("a body the transport did not decode is refused", f.caseABodyTheTransportDidNot)
	t.Run("the exempt host is exempt here too", f.caseTheExemptHostIsExemptHere)
	t.Run("a request refused has its body closed", f.caseARequestRefusedHasItsBody)
	t.Run("the zero Client's is refused", f.caseTheZeroClientSIsRefused)
}

// guardedHTTPClientBody is the body limit of the cases of TestGuardedHTTPClient.
const guardedHTTPClientBody = 1024

// guardedHTTPClient is what the cases of TestGuardedHTTPClient share.
type guardedHTTPClient struct {
	opts outbound.Options
	over func(t *testing.T, o outbound.Options, redirects ...string) (*http.Client, *fakeNet)
	get  func(t *testing.T, c *http.Client, raw string) (int, string, error)
}

// newGuardedHTTPClient makes the fixture of TestGuardedHTTPClient.
func newGuardedHTTPClient(t *testing.T) *guardedHTTPClient {
	t.Helper()

	opts := outbound.Options{Timeout: 10 * time.Second, MaxBody: guardedHTTPClientBody, MaxRedirects: 1}
	over := func(t *testing.T, o outbound.Options, redirects ...string) (*http.Client, *fakeNet) {
		t.Helper()
		srv := serve(t, origin(t, redirects...))
		names := public()
		names["idp.example"] = []netip.Addr{netip.MustParseAddr("10.0.0.5")}
		n := &fakeNet{names: names, connect: toLoopback(srv)}
		return guarded(t, o, n).HTTPClient(), n
	}
	get := func(t *testing.T, c *http.Client, raw string) (int, string, error) {
		t.Helper()
		resp, err := c.Do(getRequest(t.Context(), t, raw))
		if err != nil {
			return 0, "", err
		}
		body, err := io.ReadAll(resp.Body)
		if cerr := resp.Body.Close(); cerr != nil {
			t.Errorf("closing the body of %s: %v", raw, cerr)
		}
		return resp.StatusCode, string(body), err
	}
	return &guardedHTTPClient{opts: opts, over: over, get: get}
}

// caseItSendsAsDoDoes runs the case "it sends as Do does".
func (f *guardedHTTPClient) caseItSendsAsDoDoes(t *testing.T) {
	opts, over, get := f.opts, f.over, f.get

	t.Parallel()

	c, _ := over(t, opts)
	if status, body, err := get(t, c, "http://public.example/hop/1"); err != nil || status != http.StatusOK || body != "done" {
		t.Errorf("GET = %d %q, %v; want 200 done", status, body, err)
	}
	if c.Timeout != opts.Timeout {
		t.Errorf("its Timeout is %v, want %v", c.Timeout, opts.Timeout)
	}
}

// runRefusedAddresses runs, in parallel, the cases of addresses a guarded
// client refuses.
func (f *guardedHTTPClient) runRefusedAddresses(t *testing.T) {
	opts, over, get := f.opts, f.over, f.get

	for _, tt := range []struct{ name, url string }{
		{"a private host is refused", "http://private.example/"},
		{"a private literal is refused", "http://10.0.0.1/"},
		{"another scheme is refused", "ftp://public.example/"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			c, _ := over(t, opts)
			if _, _, err := get(t, c, tt.url); !errors.Is(err, outbound.ErrAddressRefused) {
				t.Errorf("GET %s: %v, want an error wrapping ErrAddressRefused", tt.url, err)
			}
		})
	}
}

// caseARedirectIsChecked runs the case "a redirect is checked".
func (f *guardedHTTPClient) caseARedirectIsChecked(t *testing.T) {
	opts, over, get := f.opts, f.over, f.get

	t.Parallel()

	c, _ := over(t, opts, "http://private.example/")
	if _, _, err := get(t, c, "http://public.example/to/0"); !errors.Is(err, outbound.ErrAddressRefused) {
		t.Errorf("a redirect to a private host: %v, want an error wrapping ErrAddressRefused", err)
	}
}

// caseRedirectsAreHeldToMaxredirects runs the case "redirects are held to MaxRedirects".
func (f *guardedHTTPClient) caseRedirectsAreHeldToMaxredirects(t *testing.T) {
	opts, over, get := f.opts, f.over, f.get

	t.Parallel()

	c, _ := over(t, opts)
	if _, _, err := get(t, c, "http://public.example/hop/2"); !errors.Is(err, outbound.ErrTooManyRedirects) {
		t.Errorf("two redirects with MaxRedirects 1: %v, want an error wrapping ErrTooManyRedirects", err)
	}
}

// caseTheBodyIsHeldToMaxbody runs the case "the body is held to MaxBody".
func (f *guardedHTTPClient) caseTheBodyIsHeldToMaxbody(t *testing.T) {
	opts, over, get := f.opts, f.over, f.get

	t.Parallel()

	c, _ := over(t, opts)
	for _, kind := range []string{"bytes", "chunked", "gzip"} {
		raw := "http://public.example/" + kind + "/" + strconv.Itoa(guardedHTTPClientBody+1)
		if _, body, err := get(t, c, raw); !errors.Is(err, outbound.ErrTooLarge) || len(body) != guardedHTTPClientBody {
			t.Errorf("GET %s read %d bytes, %v; want %d and an error wrapping ErrTooLarge", raw, len(body), err, guardedHTTPClientBody)
		}
		raw = "http://public.example/" + kind + "/" + strconv.Itoa(guardedHTTPClientBody)
		if _, body, err := get(t, c, raw); err != nil || len(body) != guardedHTTPClientBody {
			t.Errorf("GET %s read %d bytes, %v; want all %d", raw, len(body), err, guardedHTTPClientBody)
		}
	}
}

// caseACallerSAcceptEncodingIs runs the case "a caller's Accept-Encoding is refused".
func (f *guardedHTTPClient) caseACallerSAcceptEncodingIs(t *testing.T) {
	opts, over := f.opts, f.over

	t.Parallel()

	c, n := over(t, opts)
	req := getRequest(t.Context(), t, "http://public.example/gzip/16")
	req.Header.Set("Accept-Encoding", "gzip")
	resp, err := c.Do(req)
	if err == nil {
		if cerr := resp.Body.Close(); cerr != nil {
			t.Error(cerr)
		}
	}
	if !errors.Is(err, outbound.ErrInvalid) {
		t.Errorf("a request with Accept-Encoding: %v, want an error wrapping ErrInvalid", err)
	}
	if lookups, _ := n.seen(); len(lookups) != 0 {
		t.Errorf("looked up %q, want nothing", lookups)
	}
}

// caseABodyTheTransportDidNot runs the case "a body the transport did not decode is refused".
func (f *guardedHTTPClient) caseABodyTheTransportDidNot(t *testing.T) {
	opts, over, get := f.opts, f.over, f.get

	t.Parallel()

	c, _ := over(t, opts)
	if _, _, err := get(t, c, "http://public.example/encoded/br"); !errors.Is(err, outbound.ErrInvalid) {
		t.Errorf("GET a br-encoded body: %v, want an error wrapping ErrInvalid", err)
	}
}

// caseTheExemptHostIsExemptHere runs the case "the exempt host is exempt here too".
func (f *guardedHTTPClient) caseTheExemptHostIsExemptHere(t *testing.T) {
	opts, over, get := f.opts, f.over, f.get

	t.Parallel()

	o := opts
	o.Exempt = exempt(t, "http://idp.example")
	c, _ := over(t, o)
	if status, _, err := get(t, c, "http://idp.example/hop/0"); err != nil || status != http.StatusOK {
		t.Errorf("GET the exempt host = %d, %v; want 200", status, err)
	}
	if _, _, err := get(t, c, "http://private.example/"); !errors.Is(err, outbound.ErrAddressRefused) {
		t.Errorf("GET a private host beside the exempt one: %v, want an error wrapping ErrAddressRefused", err)
	}
}

// caseARequestRefusedHasItsBody runs the case "a request refused has its body closed".
func (f *guardedHTTPClient) caseARequestRefusedHasItsBody(t *testing.T) {
	opts, over := f.opts, f.over

	t.Parallel()

	c, _ := over(t, opts)
	var zero outbound.Client
	for name, rt := range map[string]http.RoundTripper{"the guard": c.Transport, "the zero Client": zero.HTTPClient().Transport} {
		for _, raw := range []string{"http://private.example/", "ftp://public.example/"} {
			body := &closeCount{Reader: strings.NewReader("form=1")}
			req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, raw, body)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := rt.RoundTrip(req)
			if err == nil {
				if cerr := resp.Body.Close(); cerr != nil {
					t.Error(cerr)
				}
				t.Fatalf("%s sent POST %s, want it refused", name, raw)
			}
			if body.closed != 1 {
				t.Errorf("%s refused POST %s, and closed its body %d times, want once", name, raw, body.closed)
			}
		}
	}
}

// caseTheZeroClientSIsRefused runs the case "the zero Client's is refused".
func (f *guardedHTTPClient) caseTheZeroClientSIsRefused(t *testing.T) {
	t.Parallel()

	var zero outbound.Client
	resp, err := zero.HTTPClient().Do(getRequest(t.Context(), t, "http://public.example/"))
	if err == nil {
		if cerr := resp.Body.Close(); cerr != nil {
			t.Error(cerr)
		}
		t.Error("the zero Client's HTTPClient sent a request, want an error")
	}
}

// closeCount is a request's body that counts how often it is closed, as
// a RoundTripper must close it even when it sends nothing.
type closeCount struct {
	io.Reader
	closed int
}

func (c *closeCount) Close() error {
	c.closed++
	return nil
}

// FuzzNewExemptHost: a URL is taken only with an http or https scheme, a
// host and a port of 1 to 65535 or none, and the same URL makes the same
// exempt host, whatever case the ASCII letters of its scheme and host
// are in.
func FuzzNewExemptHost(f *testing.F) {
	for _, s := range []string{
		"https://idp.example", "http://IDP.example:8080/realm", "ftp://x", "https://", "http://x:0",
		"http://x:65536", "https://[::1]:8443", "http://10.0.0.5:8080", "http://\u03d0",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		u, err := url.Parse(s)
		if err != nil {
			return
		}
		ex, err := outbound.NewExemptHost(u)
		if err != nil {
			if !errors.Is(err, outbound.ErrInvalid) || ex != (outbound.ExemptHost{}) {
				t.Fatalf("NewExemptHost(%q) = %v, %v; want the zero ExemptHost and ErrInvalid", s, ex, err)
			}
			return
		}
		scheme := strings.ToLower(u.Scheme)
		if (scheme != "http" && scheme != "https") || u.Hostname() == "" || ex == (outbound.ExemptHost{}) {
			t.Fatalf("NewExemptHost(%q) = %v, which breaks a rule", s, ex)
		}
		// ASCII letters alone: other scripts' case does not come back as it
		// was, as the Greek ϐ's upper case is Β, whose lower case is β.
		asciiUpper := func(s string) string {
			return strings.Map(func(r rune) rune {
				if r >= 'a' && r <= 'z' {
					return r - 'a' + 'A'
				}
				return r
			}, s)
		}
		upper := *u
		upper.Scheme, upper.Host = asciiUpper(u.Scheme), asciiUpper(u.Host)
		if again, err := outbound.NewExemptHost(&upper); err != nil || again != ex {
			t.Fatalf("NewExemptHost of %q in upper case = %v, %v; want %v", s, again, err, ex)
		}
	})
}
