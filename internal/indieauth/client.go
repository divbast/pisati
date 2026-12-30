// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package indieauth

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode"
)

// MaxClientName limits the displayed name in runes.
const MaxClientName = 60

// MaxRedirects limits the number of return addresses kept per app.
const MaxRedirects = 20

// MaxClientBody limits an app's document, in bytes.
const MaxClientBody = 256 << 10

// Doer makes one request without cookies. FetchClient refuses the answer of
// a Doer that followed a redirect.
type Doer interface {
	Do(*http.Request) (*http.Response, error)
}

// Client describes a fetched app. The zero value describes an unknown app.
type Client struct {
	name, uri string
	redirects []Redirect
	fetched   bool
	declared  bool
}

// Name returns the app's name as it gives it, cleaned, or "".
func (c Client) Name() string { return c.name }

// URI returns the app's home page as it gives it, unchecked, or "".
func (c Client) URI() string { return c.uri }

// Redirects returns the return addresses the app lists.
func (c Client) Redirects() []Redirect { return slices.Clone(c.redirects) }

// Fetched reports whether the app's document was read.
func (c Client) Fetched() bool { return c.fetched }

var errClient = errors.New("cannot read app details")

// FetchClient reads a single app document, of MaxClientBody bytes at most,
// from the app's own address alone. The caller bounds its duration.
func FetchClient(ctx context.Context, d Doer, id ClientID) (Client, error) {
	if id.Loopback() || id.String() == "" {
		return Client{}, errClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, id.String(), nil)
	if err != nil {
		return Client{}, errClient
	}
	req.Header.Set("Accept", "application/json, text/html;q=0.9")
	res, err := d.Do(req)
	if err != nil {
		return Client{}, errClient
	}
	body, readErr := io.ReadAll(io.LimitReader(res.Body, MaxClientBody+1))
	closeErr := res.Body.Close()
	moved := res.Request != nil && res.Request.URL.String() != id.String()
	if readErr != nil || closeErr != nil || moved || len(body) > MaxClientBody || res.StatusCode != http.StatusOK {
		return Client{}, errClient
	}
	kind, _, _ := strings.Cut(res.Header.Get("Content-Type"), ";")
	kind = strings.ToLower(strings.TrimSpace(kind))
	if kind == "application/json" || strings.HasSuffix(kind, "+json") {
		return clientDocument(req.URL, body)
	}
	return clientLinks(req.URL, res.Header.Values("Link"), body), nil
}

func clientDocument(base *url.URL, body []byte) (Client, error) {
	var doc struct {
		ID        string   `json:"client_id"`
		Name      string   `json:"client_name"`
		URI       string   `json:"client_uri"`
		Redirects []string `json:"redirect_uris"`
	}
	if json.Unmarshal(body, &doc) != nil {
		return Client{}, errClient
	}
	// base is in the one form ParseClientID gives; the document may use any.
	if id, err := ParseClientID(doc.ID); err != nil || id.String() != base.String() {
		return Client{}, errClient
	}
	c := Client{name: cleanName(doc.Name), uri: doc.URI, fetched: true}
	for _, raw := range doc.Redirects {
		addLink(&c, base, raw)
		if len(c.redirects) == MaxRedirects {
			break
		}
	}
	return c, nil
}

func cleanName(raw string) string {
	var name strings.Builder
	n := 0
	for _, ch := range raw {
		if unicode.IsControl(ch) || unicode.Is(unicode.Cf, ch) || unicode.Is(unicode.Zl, ch) || unicode.Is(unicode.Zp, ch) {
			continue
		}
		name.WriteRune(ch)
		n++
		if n == MaxClientName {
			break
		}
	}
	return name.String()
}

func addRedirect(c *Client, raw string) {
	if r, err := ParseRedirect(raw); err == nil && len(c.redirects) < MaxRedirects {
		c.redirects = append(c.redirects, r)
	}
}

// ApprovedRedirect is a return address its app may use, as Client.Approve
// alone gives it, so no answer can be sent to one nobody checked. The zero
// ApprovedRedirect names no address.
type ApprovedRedirect struct{ to Redirect }

// Approve returns r as an address the app may use, and false when it may
// not. It judges one whose document was unavailable too.
func (c Client) Approve(id ClientID, r Redirect) (ApprovedRedirect, bool) {
	if !c.allows(id, r) {
		return ApprovedRedirect{}, false
	}
	return ApprovedRedirect{to: r}, true
}

func (c Client) allows(id ClientID, r Redirect) bool {
	if id.Loopback() {
		return r.Loopback()
	}
	// A list containing only invalid addresses grants no return address.
	if c.declared || len(c.redirects) > 0 {
		return slices.Contains(c.redirects, r)
	}
	return SameOrigin(id, r)
}

// URIElsewhere reports whether the advertised home page names a different host.
func (c Client) URIElsewhere(id ClientID) bool {
	home, err := url.Parse(c.uri)
	if err != nil || home.Hostname() == "" {
		return false
	}
	app, err := url.Parse(id.String())
	return err == nil && !strings.EqualFold(home.Hostname(), app.Hostname())
}
