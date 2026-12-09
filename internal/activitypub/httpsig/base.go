// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package httpsig

import (
	"net/url"
	"strings"
)

// signatureBase builds the string an RFC 9421 signature signs, as its
// Section 2.5 says: one line for each covered component, its name quoted,
// a colon, a space and its value, then the @signature-params line, which
// holds the signature's parameters as Signature-Input gave them, written
// again in the canonical form of RFC 9651. Lines are joined by line feeds,
// with none after the last.
//
// The derived components come from r.Target and r.Method. The host field
// is Target's host, as for draft-cavage, since a server takes Host out of
// a request's header fields; every other field is read from r.Header, its
// lines trimmed and joined by ", ". A covered field r lacks, or one whose
// value holds a line break, is refused with ErrCoverage.
func signatureBase(r Request, s Signature) (string, error) {
	if r.Target == nil {
		return "", refuse(ErrCoverage, "request has no target")
	}
	var b strings.Builder
	for _, c := range s.headers {
		v, err := componentValue(r, c)
		if err != nil {
			return "", err
		}
		b.WriteString(`"` + c + `": ` + v + "\n")
	}
	b.WriteString(`"@signature-params": ` + s.params)
	return b.String(), nil
}

// componentValue returns the value of the component c of r.
func componentValue(r Request, c string) (string, error) {
	u := r.Target
	switch c {
	case compMethod:
		return r.Method, nil
	case compTargetURI:
		return strings.ToLower(u.Scheme) + "://" + u.Host + originForm(u), nil
	case compAuthority:
		return authority(u), nil
	case compScheme:
		return strings.ToLower(u.Scheme), nil
	case compRequestTarget:
		return originForm(u), nil
	case compPath:
		return path(u), nil
	case compQuery:
		return "?" + u.RawQuery, nil
	case partHost:
		return u.Host, nil
	default:
		lines := r.Header.Values(c)
		if len(lines) == 0 {
			return "", refuse(ErrCoverage, "a covered field is missing")
		}
		trimmed := make([]string, 0, len(lines))
		for _, l := range lines {
			if strings.ContainsAny(l, "\r\n") {
				return "", refuse(ErrCoverage, "a covered field holds a line break")
			}
			trimmed = append(trimmed, strings.Trim(l, " \t"))
		}
		return strings.Join(trimmed, ", "), nil
	}
}

// path returns u's escaped path, "/" when it is empty.
func path(u *url.URL) string {
	if p := u.EscapedPath(); p != "" {
		return p
	}
	return "/"
}

// originForm returns the request target as a request line writes it: the
// path and, when there is one, even empty, the query.
func originForm(u *url.URL) string {
	if u.RawQuery != "" || u.ForceQuery {
		return path(u) + "?" + u.RawQuery
	}
	return path(u)
}

// authority returns u's host and port in lower case, without the default
// port of its scheme, as HTTP normalises an authority.
func authority(u *url.URL) string {
	host := strings.ToLower(u.Host)
	switch strings.ToLower(u.Scheme) {
	case "https":
		host = strings.TrimSuffix(host, ":443")
	case "http":
		host = strings.TrimSuffix(host, ":80")
	}
	return host
}
