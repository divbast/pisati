// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package indieauth_test

import (
	"net/url"
	"testing"

	ia "github.com/divbast/pisati/internal/indieauth"
)

func TestClientIDRules(t *testing.T) {
	for name, tc := range map[string]struct{ raw, want string }{
		"bare":           {"https://example.com", "https://example.com/"},
		"port and query": {"http://example.com:81/app?x", "http://example.com:81/app?x"},
		"IPv4":           {"http://127.0.0.1", "http://127.0.0.1/"},
		"IPv6":           {"http://[::1]", "http://[::1]/"},
		"other IPv4":     {"https://192.0.2.1/", ""},
		"other IPv6":     {"https://[2001:db8::1]/", ""},
		"short IPv4":     {"https://192.1/", ""},
		"numeric":        {"https://0xC0000201/", ""},
		"missing scheme": {"example.com", ""},
	} {
		t.Run(name, func(t *testing.T) {
			c, err := ia.ParseClientID(tc.raw)
			if (err == nil) != (tc.want != "") || c.String() != tc.want {
				t.Errorf("got %q, %v", c, err)
			}
		})
	}
}

func TestRedirectSpelling(t *testing.T) {
	r, err := ia.ParseRedirect("HTTPS://APP.example:443/café/%2f?x=%20")
	if err == nil && r.String() != "https://app.example/café/%2f?x=%20" {
		t.Error("changed path or query")
	}
}

func TestAddressSpellings(t *testing.T) {
	for _, raw := range []string{"https://example.com./", "https://example.com/%2e%2E", "https://example.com/.", "https://example.com/../cb", "https://example.com/#", "https://user@example.com/", "https://example.com\\other", "app://example.com", "https://[example.com]/", "https://example.com:65536/"} {
		if _, err := ia.ParseClientID(raw); err == nil {
			t.Errorf("accepted client %q", raw)
		}
		if _, err := ia.ParseRedirect(raw); err == nil {
			t.Errorf("accepted redirect %q", raw)
		}
	}
	c, err := ia.ParseClientID("HTTPS://XN--BCHER-KVA.example:443")
	if err != nil || c.Host() != "xn--bcher-kva.example" || !c.HTTPS() {
		t.Fatal(c, err)
	}
	for raw, want := range map[string]bool{"https://xn--bcher-kva.example/cb": true, "https://xn--bcher-kva.example:444/cb": false, "http://xn--bcher-kva.example": false, "https://example.com": false} {
		r, e := ia.ParseRedirect(raw)
		if e != nil || ia.SameOrigin(c, r) != want {
			t.Error(raw, e)
		}
	}
	for host, want := range map[string]bool{"localhost": true, "App.LOCALHOST": true, "127.2.3.4": true, "[::1]": true, "notlocalhost": false, "localhost.example": false} {
		raw := "http://" + host + ":9090/"
		app, e := ia.ParseClientID(raw)
		r, re := ia.ParseRedirect(raw)
		if e != nil || re != nil || app.Loopback() != want || r.Loopback() != want {
			t.Error(host, e, re)
		}
	}
}

func FuzzClientID(f *testing.F) {
	f.Add("https://Example.com:443", "https://else.example/")
	f.Fuzz(func(t *testing.T, raw, other string) {
		c, err := ia.ParseClientID(raw)
		if err != nil {
			return
		}
		again, err := ia.ParseClientID(c.String())
		if err != nil || again != c {
			t.Fatal("client did not round trip")
		}
		r, err := ia.ParseRedirect(other)
		if err == nil && ia.SameOrigin(c, r) {
			u, e := url.Parse(r.String())
			if e != nil || u.Host != c.Host() {
				t.Fatal("different hosts")
			}
		}
	})
}

func FuzzRedirect(f *testing.F) {
	f.Add("https://example.com/cb?q=a+b")
	f.Fuzz(func(t *testing.T, raw string) {
		r, err := ia.ParseRedirect(raw)
		if err != nil {
			return
		}
		again, err := ia.ParseRedirect(r.String())
		if err != nil || again != r {
			t.Fatal("redirect did not round trip")
		}
	})
}

func TestEmptyRedirectPath(t *testing.T) {
	for _, query := range []string{"", "?x=%2f"} {
		const base = "https://app.example"
		c, err := ia.ParseClientID(base + query)
		if err != nil || c.String() != base+"/"+query {
			t.Error("client path", err)
		}
		for _, path := range []string{"", "/"} {
			r, e := ia.ParseRedirect("HTTPS://APP.example:443" + path + query)
			if e != nil || r.String() != base+path+query {
				t.Error("redirect path", path, e)
			}
		}
	}
}
