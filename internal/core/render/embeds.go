// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
)

// The bounds of a host name, in bytes (RFC 1035 section 2.3.4).
const (
	maxHostBytes  = 253
	maxLabelBytes = 63
)

// MaxEmbedHosts is the most embed hosts a site may list: the list widens
// each page's policy, so it is bounded.
const MaxEmbedHosts = 50

// The ways the embed-host rules refuse. Each is returned as it is, so
// its message is fixed and never holds the host.
var (
	// ErrEmbedHostForm is a host ParseEmbedHost refuses, or the zero
	// EmbedHost given to NewEmbedHosts.
	ErrEmbedHostForm = errors.New("the embed host must be a host name such as player.vimeo.com, " +
		"with no scheme, port or path")
	// ErrTooManyEmbedHosts is a list of more than MaxEmbedHosts hosts.
	ErrTooManyEmbedHosts = errors.New("the site may list at most 50 embed hosts")
)

// EmbedHost is a host whose frames and media a safe-set post may embed:
// a DNS name of two labels or more, in lower case. EmbedHosts compare
// with ==. The zero EmbedHost is no host, which ParseEmbedHost never
// returns.
type EmbedHost struct {
	name string
}

// ParseEmbedHost returns s as an EmbedHost, with the ASCII letters A to Z
// made lower case and nothing else changed, or ErrEmbedHostForm unless s
// is a host name of 1 to 253 bytes: two labels or more, joined by single
// dots, each of 1 to 63 of the letters a to z, digits and hyphens, not
// starting or ending with a hyphen, the last not all digits. So a scheme,
// a port, a path, user info, a trailing dot, an IP address and anything
// outside ASCII are refused: an internationalised name is written in its
// xn-- form.
func ParseEmbedHost(s string) (EmbedHost, error) {
	if s == "" || len(s) > maxHostBytes {
		return EmbedHost{}, ErrEmbedHostForm
	}
	name := lowerASCII(s)
	labels := strings.Split(name, ".")
	if len(labels) < 2 || allDigits(labels[len(labels)-1]) {
		return EmbedHost{}, ErrEmbedHostForm
	}
	for _, l := range labels {
		if !isLabel(l) {
			return EmbedHost{}, ErrEmbedHostForm
		}
	}
	return EmbedHost{name: name}, nil
}

// String returns the host, in lower case; "" for the zero EmbedHost.
func (h EmbedHost) String() string {
	return h.name
}

// StarterEmbedHosts returns the hosts a new site lists, in the order the
// plan gives them. The slice is new on each call, so a caller may change
// it.
func StarterEmbedHosts() []EmbedHost {
	return []EmbedHost{
		{name: "www.youtube-nocookie.com"},
		{name: "player.vimeo.com"},
		{name: "w.soundcloud.com"},
		{name: "open.spotify.com"},
	}
}

// EmbedHosts is the site's list of embed hosts: sorted, each once, and
// at most MaxEmbedHosts. The zero EmbedHosts lists none.
type EmbedHosts struct {
	hosts []EmbedHost
}

// NewEmbedHosts returns hs as a list, sorted and with each host once. It
// returns ErrEmbedHostForm when hs holds the zero EmbedHost, and
// ErrTooManyEmbedHosts when hs holds more than MaxEmbedHosts different
// hosts. It keeps a copy, so the caller may change hs.
func NewEmbedHosts(hs []EmbedHost) (EmbedHosts, error) {
	if slices.Contains(hs, EmbedHost{}) {
		return EmbedHosts{}, ErrEmbedHostForm
	}
	sorted := slices.SortedFunc(slices.Values(hs), compareHosts)
	sorted = slices.Compact(sorted)
	if len(sorted) > MaxEmbedHosts {
		return EmbedHosts{}, ErrTooManyEmbedHosts
	}
	return EmbedHosts{hosts: sorted}, nil
}

// All returns the hosts, sorted. The slice is a copy, so the caller may
// change it.
func (e EmbedHosts) All() []EmbedHost {
	return slices.Clone(e.hosts)
}

// Has reports whether host, as a URL names it, is one of the list's: it
// is read as ParseEmbedHost reads it, so a host that differs only in
// case is the same, and one ParseEmbedHost refuses, such as one with a
// port, is none of them.
func (e EmbedHosts) Has(host string) bool {
	h, err := ParseEmbedHost(host)
	if err != nil {
		return false
	}
	_, found := slices.BinarySearchFunc(e.hosts, h, compareHosts)
	return found
}

// Version returns the list's version: the lower-case hex SHA-256 of its
// hosts in order, each followed by a newline, which no host holds. Two
// lists have one version exactly when they hold the same hosts, so a
// render stamped with it shows which list it was made under.
func (e EmbedHosts) Version() string {
	sum := sha256.New()
	for _, h := range e.hosts {
		// A hash.Hash's Write never returns an error.
		_, _ = sum.Write([]byte(h.name + "\n"))
	}
	return hex.EncodeToString(sum.Sum(nil))
}

// compareHosts orders hosts as their names compare.
func compareHosts(a, b EmbedHost) int {
	return strings.Compare(a.name, b.name)
}

// lowerASCII returns s with the letters A to Z made lower case and
// nothing else changed.
func lowerASCII(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + ('a' - 'A')
		}
	}
	return string(b)
}

// isLabel reports whether l is one label of a host name in lower case: 1
// to 63 of the letters a to z, digits and hyphens, not starting or ending
// with a hyphen.
func isLabel(l string) bool {
	if l == "" || len(l) > maxLabelBytes || l[0] == '-' || l[len(l)-1] == '-' {
		return false
	}
	for i := range len(l) {
		c := l[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return true
}

// allDigits reports whether l, a label, is all digits, as the last label
// of an IPv4 address is and no top-level domain's is.
func allDigits(l string) bool {
	return strings.Trim(l, "0123456789") == ""
}
