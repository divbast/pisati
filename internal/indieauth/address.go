// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package indieauth

import (
	"errors"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
)

// ClientID identifies an app by its checked HTTP or HTTPS URL.
type ClientID struct{ addr address }

// Redirect is a checked return URL. The app's right to use it is checked separately.
type Redirect struct{ addr address }

type address struct {
	scheme, host, raw string
	loopback, literal bool
}

var errAddress = errors.New("invalid IndieAuth address")

// ParseClientID accepts domain names and loopback addresses only.
func ParseClientID(s string) (ClientID, error) {
	a, err := parseAddress(s, clientAddress)
	if err != nil || a.literal && !a.loopback {
		return ClientID{}, errAddress
	}
	return ClientID{addr: a}, nil
}

// ParseRedirect requires HTTPS except for loopback addresses.
func ParseRedirect(s string) (Redirect, error) {
	a, err := parseAddress(s, returnAddress)
	if err != nil {
		return Redirect{}, err
	}
	if a.scheme != "https" && !a.loopback {
		return Redirect{}, errAddress
	}
	return Redirect{addr: a}, nil
}

type addressKind uint8

const (
	clientAddress addressKind = iota + 1
	returnAddress
)

func parseAddress(s string, kind addressKind) (address, error) {
	if strings.ContainsAny(s, "#\\ ") {
		return address{}, errAddress
	}
	u, err := url.Parse(s)
	if err != nil || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return address{}, errAddress
	}
	if !validPath(u) {
		return address{}, errAddress
	}
	a, err := parseHost(u)
	if err != nil {
		return address{}, err
	}
	// A listed return URL must match the original path byte for byte.
	if kind == clientAddress && u.Path == "" {
		u.Path = "/"
	}
	if kind == returnAddress && !validCallbackQuery(u.RawQuery) {
		return address{}, errAddress
	}
	u.Host = a.host
	a.raw = u.String()
	return a, nil
}

func validPath(u *url.URL) bool {
	// Reject paths net/url would silently rewrite before comparing a listed URL.
	if u.RawPath != "" && u.RawPath != u.EscapedPath() {
		return false
	}
	for part := range strings.SplitSeq(u.EscapedPath(), "/") {
		segment, e := url.PathUnescape(part)
		if e != nil || segment == "." || segment == ".." {
			return false
		}
	}

	return true
}

// Decode names for comparison only. Re-encoding the query could change the
// return URL, and appending to an ambiguous query could repeat response fields.
func validCallbackQuery(raw string) bool {
	q, err := url.ParseQuery(raw)
	if err != nil {
		return false
	}
	for key := range q {
		switch key {
		case "code", "state", "iss", "error", "error_description", "error_uri":
			return false
		}
	}
	return true
}

func parseHost(u *url.URL) (address, error) {
	if strings.IndexFunc(u.Host, func(c rune) bool { return c > 127 }) >= 0 {
		return address{}, errAddress
	}
	name := strings.ToLower(u.Hostname())
	host := name
	ip, err := netip.ParseAddr(name)
	local := name == "localhost" || strings.HasSuffix(name, ".localhost")
	if err == nil {
		local = ip.IsLoopback()
		if ip.Is6() {
			host = "[" + name + "]"
		}
		if ip.Zone() != "" || ip.Is4In6() {
			return address{}, errAddress
		}
	} else if !domain(name) {
		return address{}, errAddress
	}
	authority, e := withPort(u, host)
	if e != nil {
		return address{}, e
	}
	return address{scheme: u.Scheme, host: authority, loopback: local, literal: err == nil}, nil
}

func withPort(u *url.URL, host string) (string, error) {
	port := u.Port()
	if port == "" {
		if !strings.EqualFold(u.Host, host) {
			return "", errAddress
		}
		return host, nil
	}
	if !strings.EqualFold(u.Host, host+":"+port) {
		return "", errAddress
	}
	n, e := strconv.ParseUint(port, 10, 16)
	if e != nil || strconv.FormatUint(n, 10) != port {
		return "", errAddress
	}
	if u.Scheme == "https" && port == "443" || u.Scheme == "http" && port == "80" {
		return host, nil
	}
	return host + ":" + port, nil
}

func domain(name string) bool {
	const maxName = 253
	const maxLabel = 63
	if len(name) > maxName {
		return false
	}
	var last string
	for label := range strings.SplitSeq(name, ".") {
		if len(label) == 0 || len(label) > maxLabel || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, ch := range label {
			if !alphaNumeric(ch) && ch != '-' {
				return false
			}
		}
		last = label
	}
	// Browsers can interpret a numeric final label as an IPv4 address.
	if hex, ok := strings.CutPrefix(last, "0x"); ok {
		return strings.Trim(hex, "0123456789abcdef") != ""
	}
	return strings.Trim(last, "0123456789") != ""
}

// String returns the canonical client URL.
func (c ClientID) String() string { return c.addr.raw }

// Host returns the client host with any non-default port.
func (c ClientID) Host() string { return c.addr.host }

// HTTPS reports whether the client uses HTTPS.
func (c ClientID) HTTPS() bool { return c.addr.scheme == "https" }

// Loopback reports whether the client names a loopback host by spelling alone.
func (c ClientID) Loopback() bool { return c.addr.loopback }

// String returns the canonical return URL.
func (r Redirect) String() string { return r.addr.raw }

// Loopback reports whether the return URL names a loopback host by spelling alone.
func (r Redirect) Loopback() bool { return r.addr.loopback }

// SameOrigin compares scheme, host and effective port.
func SameOrigin(c ClientID, r Redirect) bool {
	return c.addr.host != "" && c.addr.scheme == r.addr.scheme && c.addr.host == r.addr.host
}

// With appends encoded parameters without changing the original query.
func (r Redirect) With(params url.Values) string {
	if len(params) == 0 {
		return r.String()
	}
	sep := "?"
	if strings.Contains(r.String(), "?") {
		sep = "&"
	}
	return r.String() + sep + params.Encode()
}
