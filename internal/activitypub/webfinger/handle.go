// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package webfinger

import (
	"errors"
	"net/url"
	"strings"
)

// ErrHandle is returned by ParseHandle for text that is not a handle.
var ErrHandle = errors.New("webfinger: not a handle")

const (
	maxHost  = 253 // the longest DNS name, without its final dot
	maxLabel = 63  // the longest DNS label
)

// Handle is the address of an account on a server, such as
// alice@example.org. Both parts are held in lower case. The zero Handle is
// none.
type Handle struct {
	user string
	host string
}

// ParseHandle reads "@user@host" or "user@host".
//
// The user is as a post's mention parser reads it: ASCII letters, digits
// and underscores, with a dot or a hyphen allowed only between them. The
// host is a DNS name of two labels or more, made of ASCII letters, digits
// and inner hyphens (so a punycode label is fine), of at most 253 bytes,
// without a port. Both are folded to lower case. Anything else returns
// ErrHandle, which never repeats s.
func ParseHandle(s string) (Handle, error) {
	h, ok := parseHandle(strings.TrimPrefix(s, "@"))
	if !ok {
		return Handle{}, ErrHandle
	}
	return h, nil
}

func parseHandle(s string) (Handle, bool) {
	user, host, found := strings.Cut(s, "@")
	if !found || !validUser(user) || !validHost(host) {
		return Handle{}, false
	}
	return Handle{user: strings.ToLower(user), host: strings.ToLower(host)}, true
}

// validUser reports whether s is one user part, as render's scanUser
// reads it from the start of a mention.
func validUser(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		switch c := s[i]; {
		case alnum(c) || c == '_':
		case (c == '.' || c == '-') && i > 0 && i < len(s)-1 && (alnum(s[i-1]) || s[i-1] == '_'):
		default:
			return false
		}
	}
	return true
}

// validHost reports whether s is a DNS name of two labels or more.
func validHost(s string) bool {
	if len(s) > maxHost {
		return false
	}
	labels := strings.Split(s, ".")
	if len(labels) < 2 {
		return false
	}
	for _, l := range labels {
		if !validLabel(l) {
			return false
		}
	}
	return true
}

func validLabel(l string) bool {
	if l == "" || len(l) > maxLabel || l[0] == '-' || l[len(l)-1] == '-' {
		return false
	}
	for i := range len(l) {
		if c := l[i]; !alnum(c) && c != '-' {
			return false
		}
	}
	return true
}

func alnum(c byte) bool {
	return ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') || ('0' <= c && c <= '9')
}

// User returns the part before the "@", in lower case.
func (h Handle) User() string { return h.user }

// Host returns the server's name, in lower case.
func (h Handle) Host() string { return h.host }

// IsZero reports whether h is the zero Handle.
func (h Handle) IsZero() bool { return h == Handle{} }

// String returns "user@host"; "" for the zero Handle.
func (h Handle) String() string {
	if h.IsZero() {
		return ""
	}
	return h.user + "@" + h.host
}

// At returns "@user@host", the way people write a handle; "" for the zero
// Handle.
func (h Handle) At() string {
	if h.IsZero() {
		return ""
	}
	return "@" + h.String()
}

// URI returns the acct: URI, "acct:user@host"; "" for the zero Handle.
func (h Handle) URI() string {
	if h.IsZero() {
		return ""
	}
	return "acct:" + h.String()
}

// QueryURL returns the address to ask for the account's descriptor:
// https://host/.well-known/webfinger?resource=acct%3Auser%40host; "" for
// the zero Handle.
func (h Handle) QueryURL() string {
	if h.IsZero() {
		return ""
	}
	return "https://" + h.host + "/.well-known/webfinger?resource=" + url.QueryEscape(h.URI())
}
