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

// Doer makes one bounded request without cookies or following redirects.
type Doer interface {
	Do(*http.Request) (*http.Response, error)
}

// Client describes a fetched app. The zero value describes an unknown app.
type Client struct {
	Name, URI string
	Redirects []Redirect
	Fetched   bool
	declared  bool
}

var errClient = errors.New("cannot read app details")

// FetchClient reads a single app document. The caller bounds its size and duration.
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
	body, readErr := io.ReadAll(res.Body)
	closeErr := res.Body.Close()
	if readErr != nil || closeErr != nil || res.StatusCode != http.StatusOK {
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
	c := Client{Name: cleanName(doc.Name), URI: doc.URI, Fetched: true}
	for _, raw := range doc.Redirects {
		addLink(&c, base, raw)
		if len(c.Redirects) == MaxRedirects {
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
	if r, err := ParseRedirect(raw); err == nil && len(c.Redirects) < MaxRedirects {
		c.Redirects = append(c.Redirects, r)
	}
}

// Allows checks whether the app may use r, even when its document was unavailable.
func (c Client) Allows(id ClientID, r Redirect) bool {
	if id.Loopback() {
		return r.Loopback()
	}
	// A list containing only invalid addresses grants no return address.
	if c.declared || len(c.Redirects) > 0 {
		return slices.Contains(c.Redirects, r)
	}
	return SameOrigin(id, r)
}

// URIElsewhere reports whether the advertised home page names a different host.
func (c Client) URIElsewhere(id ClientID) bool {
	home, err := url.Parse(c.URI)
	if err != nil || home.Hostname() == "" {
		return false
	}
	app, err := url.Parse(id.String())
	return err == nil && !strings.EqualFold(home.Hostname(), app.Hostname())
}
