// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package federation

import (
	"errors"
	"slices"
	"strings"
)

// ErrDomain is a string that is not a domain name ParseDomain accepts.
// Its message never holds the string.
var ErrDomain = errors.New("not a domain name this site can list")

// The bounds of a domain name.
const (
	maxDomainBytes = 253
	maxLabelBytes  = 63
)

// Domain is a server's domain name for the block and allow lists: lower
// case ASCII (punycode for the rest), two labels or more, each of 1 to 63
// characters of letters, digits and hyphens that neither start nor end
// with one, at most 253 bytes in all, with no trailing dot, port or
// scheme. The zero Domain is none, which ParseDomain never returns.
type Domain struct {
	name string
}

// ParseDomain returns s as a Domain, folding upper case to lower, or an
// error wrapping ErrDomain.
func ParseDomain(s string) (Domain, error) {
	if len(s) > maxDomainBytes {
		return Domain{}, ErrDomain
	}
	labels := strings.Split(s, ".")
	if len(labels) < 2 {
		return Domain{}, ErrDomain
	}
	for _, l := range labels {
		if !isLabel(l) {
			return Domain{}, ErrDomain
		}
	}
	return Domain{name: asciiLower(s)}, nil
}

// asciiLower folds A to Z to lower case and leaves every other byte
// alone, so that no other character, such as the Kelvin sign, folds to a
// letter.
func asciiLower(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, s)
}

// isLabel reports whether l is one label of a domain name.
func isLabel(l string) bool {
	if l == "" || len(l) > maxLabelBytes || l[0] == '-' || l[len(l)-1] == '-' {
		return false
	}
	for i := range len(l) {
		c := l[i]
		if (c < 'a' || c > 'z') && (c < 'A' || c > 'Z') && (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return true
}

// String returns the domain in lower case; "" for the zero Domain.
func (d Domain) String() string {
	return d.name
}

// Covers reports whether host is d or a subdomain of it. host is
// compared without regard to case, and a trailing dot, which names the
// same host, is ignored. A host that is not a well-formed name, whose
// every label obeys ParseDomain's rules, is covered by no domain, so
// text that was never parsed cannot match by its ending. The zero Domain
// covers nothing.
func (d Domain) Covers(host string) bool {
	if d.name == "" {
		return false
	}
	h, ok := normalHost(host)
	if !ok {
		return false
	}
	return h == d.name || strings.HasSuffix(h, "."+d.name)
}

// Key returns the domain's host key: its labels in reverse order, each
// followed by a dot, so that a.b.example is example.b.a. The accounts of the
// domain and of every subdomain of it have keys that start with this one;
// "" for the zero Domain.
func (d Domain) Key() string {
	if d.name == "" {
		return ""
	}
	return reverseLabels(d.name)
}

// KeyRange returns the range of host keys that hold the domain and every
// subdomain: from the domain's key up to, but not with, the key with its
// last dot changed to the next byte. No other domain falls in it, as the
// key of ab.example, example.ab., is above it. Both are "" for the zero
// Domain.
func (d Domain) KeyRange() (from, to string) {
	from = d.Key()
	if from == "" {
		return "", ""
	}
	return from, strings.TrimSuffix(from, ".") + "/"
}

// HostKey returns the host key of host, as Domain.Key makes one, and true;
// or "" and false for a host that is not a well-formed name. The case of
// host and a trailing dot are ignored, as Covers ignores them.
func HostKey(host string) (string, bool) {
	h, ok := normalHost(host)
	if !ok {
		return "", false
	}
	return reverseLabels(h), true
}

// reverseLabels returns the labels of the name h in reverse order, each
// followed by a dot.
func reverseLabels(h string) string {
	labels := strings.Split(h, ".")
	var b strings.Builder
	b.Grow(len(h) + 1)
	for _, label := range slices.Backward(labels) {
		b.WriteString(label)
		b.WriteByte('.')
	}
	return b.String()
}

// normalHost returns host in lower case without one trailing dot, and
// true when every label of it obeys ParseDomain's rules; a host of one
// label is well formed, and an all-numeric one is too.
func normalHost(host string) (string, bool) {
	h := strings.TrimSuffix(asciiLower(host), ".")
	if len(h) > maxDomainBytes {
		return "", false
	}
	for l := range strings.SplitSeq(h, ".") {
		if !isLabel(l) {
			return "", false
		}
	}
	return h, true
}
