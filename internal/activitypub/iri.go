// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package activitypub

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
)

// ErrIRI is wrapped by every error ParseIRI returns.
var ErrIRI = errors.New("activitypub: not an accepted IRI")

// maxIRI is the most bytes an IRI may hold, as browsers and servers
// commonly cap a URL.
const maxIRI = 2048

// Public is the IRI of the public collection, which addresses an activity
// to everyone.
const Public = "https://www.w3.org/ns/activitystreams#Public"

// IRI is an https address: with a host, without user information, without
// a port other than 443, of at most 2,048 bytes of printable ASCII. Its
// host is not percent-encoded and does not end in a dot. It is kept
// exactly as written, so two IRIs are equal when their text is. The zero
// IRI is none.
type IRI struct {
	s    string
	host string // lower case, without a port or brackets
}

// ParseIRI accepts s as an IRI, or returns an error wrapping ErrIRI that
// says why without repeating s.
func ParseIRI(s string) (IRI, error) {
	if len(s) > maxIRI {
		return IRI{}, fmt.Errorf("%w: longer than %d bytes", ErrIRI, maxIRI)
	}
	for i := range len(s) {
		if c := s[i]; c <= ' ' || c >= 0x7f {
			return IRI{}, fmt.Errorf("%w: a byte outside printable ASCII", ErrIRI)
		}
	}
	u, err := url.Parse(s)
	if err != nil {
		// url.Parse's error quotes the input, which is the sender's text.
		return IRI{}, fmt.Errorf("%w: not a URL", ErrIRI)
	}
	switch {
	case u.Scheme != "https":
		return IRI{}, fmt.Errorf("%w: not https", ErrIRI)
	case u.Opaque != "" || u.Hostname() == "":
		return IRI{}, fmt.Errorf("%w: no host", ErrIRI)
	case u.User != nil:
		return IRI{}, fmt.Errorf("%w: user information", ErrIRI)
	case u.Port() != "" && u.Port() != "443":
		return IRI{}, fmt.Errorf("%w: a port other than 443", ErrIRI)
	case strings.HasSuffix(u.Host, ":"):
		return IRI{}, fmt.Errorf("%w: an empty port", ErrIRI)
	case !plainHost(u.Hostname()):
		return IRI{}, fmt.Errorf("%w: a host that is percent-encoded or ends in a dot", ErrIRI)
	}
	return IRI{s: s, host: strings.ToLower(u.Hostname())}, nil
}

// plainHost reports whether host, as url.Parse gives it, was written as it
// is: url.Parse has turned most percent-encoding into bytes, and leaves a
// percent sign of the rest.
func plainHost(host string) bool {
	return !strings.HasSuffix(host, ".") &&
		!strings.ContainsFunc(host, func(c rune) bool { return c == '%' || c > '~' })
}

// String returns the IRI as it was written; "" for the zero IRI.
func (i IRI) String() string { return i.s }

// Host returns the IRI's host in lower case, without a port, and without
// the brackets of an IPv6 literal.
func (i IRI) Host() string { return i.host }

// Origin returns "https://" and the host, without a port; "" for the zero
// IRI.
func (i IRI) Origin() string {
	switch {
	case i.host == "":
		return ""
	case strings.Contains(i.host, ":"):
		return "https://[" + i.host + "]"
	default:
		return "https://" + i.host
	}
}

// SameOrigin reports whether i and o are on the same host. The zero IRI is
// on no origin.
func (i IRI) SameOrigin(o IRI) bool { return i.host != "" && i.host == o.host }

// Document returns the IRI without its fragment: the address of the
// document a fragment IRI, such as a key's, points into.
func (i IRI) Document() IRI {
	if n := strings.IndexByte(i.s, '#'); n >= 0 {
		return IRI{s: i.s[:n], host: i.host}
	}
	return i
}

// IsZero reports whether i is the zero IRI.
func (i IRI) IsZero() bool { return i.s == "" }

// IsPublic reports whether i is the public collection. Decode reads the
// short forms as:Public and Public in to and cc as this same IRI.
func IsPublic(i IRI) bool { return i.s == Public }

// addressee parses an entry of to or cc, where the public collection may
// also be written as:Public or Public.
func addressee(s string) (IRI, error) {
	if s == "as:Public" || s == "Public" {
		s = Public
	}
	return ParseIRI(s)
}
