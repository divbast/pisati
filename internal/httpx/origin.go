// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package httpx

import (
	"errors"
	"slices"
	"strconv"
	"strings"
)

// The bounds of a DNS name, as RFC 1035 gives them: 63 bytes a label,
// and 253 in all, written without its final dot.
const (
	maxLabel = 63
	maxHost  = 253
)

// SourceOrigin is an origin a response's policy may let frames or media
// load from: https://, a host name in lower case, and perhaps a port. It
// holds no byte a policy treats as a separator, so it reaches a header
// only as itself. Make one with ParseSourceOrigin. The zero SourceOrigin
// is none, and the policies skip it.
type SourceOrigin struct {
	s string
}

// errNotOrigin is ParseSourceOrigin's refusal.
var errNotOrigin = errors.New("httpx: not an https origin with a lower-case host name and perhaps a port")

// ParseSourceOrigin returns s as a SourceOrigin when it is https:// then
// a DNS host name, in lower case, of labels of a to z, digits and
// hyphens, none starting or ending with a hyphen, whose last label is not
// all digits, then perhaps : and a port from 1 to 65535 with no leading
// zero; and nothing else: no path, query, user or trailing dot. Any other
// s is refused.
func ParseSourceOrigin(s string) (SourceOrigin, error) {
	rest, ok := strings.CutPrefix(s, "https://")
	if !ok {
		return SourceOrigin{}, errNotOrigin
	}
	host, port, hasPort := strings.Cut(rest, ":")
	if !hostName(host) || hasPort && !portNumber(port) {
		return SourceOrigin{}, errNotOrigin
	}
	return SourceOrigin{s: s}, nil
}

// hostName reports whether h is a DNS host name as ParseSourceOrigin
// takes one.
func hostName(h string) bool {
	if h == "" || len(h) > maxHost {
		return false
	}
	labels := strings.Split(h, ".")
	for _, l := range labels {
		if l == "" || len(l) > maxLabel || l[0] == '-' || l[len(l)-1] == '-' {
			return false
		}
		for _, c := range []byte(l) {
			if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
				return false
			}
		}
	}
	last := labels[len(labels)-1]
	return strings.ContainsFunc(last, func(r rune) bool { return r < '0' || r > '9' })
}

// portNumber reports whether p is a port from 1 to 65535, in digits with
// no leading zero.
func portNumber(p string) bool {
	if p == "" || p[0] == '0' || len(p) > len("65535") {
		return false
	}
	n, err := strconv.Atoi(p)
	return err == nil && n >= 1 && n <= 65535 && strconv.Itoa(n) == p
}

// String returns the origin as a policy names it, or "" for the zero
// SourceOrigin.
func (o SourceOrigin) String() string { return o.s }

// addOrigins returns list with each of more that is not the zero
// SourceOrigin, each once, sorted.
func addOrigins(list []string, more []SourceOrigin) []string {
	for _, o := range more {
		if o.s != "" && !slices.Contains(list, o.s) {
			list = append(list, o.s)
		}
	}
	slices.Sort(list)
	return list
}
