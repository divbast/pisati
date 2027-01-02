// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package httpsig

import (
	"cmp"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The parts of a request a draft-cavage signature names, besides header
// fields.
const (
	partTarget  = "(request-target)"
	partCreated = "(created)"
	partExpires = "(expires)"
	partHost    = "host"
	partDate    = "date"
	partDigest  = "digest"
)

// The algorithm parameters accepted, each meaning RSASSA-PKCS1-v1_5 with
// SHA-256: rsa-sha256 by name, and hs2019, which leaves the algorithm to
// the key, as GoToSocial sends it.
const (
	algRSASHA256 = "rsa-sha256"
	algHS2019    = "hs2019"
)

// targetForm is how the request target is written in a signed string.
type targetForm int

const (
	// withQuery writes the path and, when there is one, the query.
	withQuery targetForm = iota + 1
	// pathOnly writes the path alone, as some servers sign it.
	pathOnly
)

// Errors for a call SignCavage cannot make; they are the caller's, not a
// refusal of a request.
var (
	errNoKey    = errors.New("httpsig: key has no private key")
	errKeyID    = errors.New("httpsig: key ID is empty or cannot be quoted")
	errNoTarget = errors.New("httpsig: request has no URL or no host")
)

// SignCavage signs r with k at the time now, as a draft-cavage signature.
// It sets r.Host from r.URL when r.Host is empty, and the Date field to
// now. On a POST, or a request with a body, it sets the Digest field to
// body's SHA-256 (LegacyDigest) and covers it. It then sets the Signature
// field, with keyId, algorithm="rsa-sha256" and
// headers="(request-target) host date digest", leaving digest out of the
// list when it sets none. body must be the bytes r will send. It first
// removes any signature r carries, and on a request that needs no digest
// any Digest field. On an error, r carries no signature, but its Host,
// Date and Digest may already be set.
func SignCavage(r *http.Request, body []byte, k Key, now time.Time) error {
	covered, err := prepare(r, k)
	if err != nil {
		return err
	}
	r.Header.Set("Date", now.UTC().Format(http.TimeFormat))
	parts := []string{partTarget, partHost, partDate}
	if needsDigest(covered.Method, body) {
		r.Header.Set("Digest", LegacyDigest(body))
		parts = append(parts, partDigest)
	} else {
		r.Header.Del("Digest")
	}
	signed, err := cavageString(covered, Signature{headers: parts}, withQuery)
	if err != nil {
		return err
	}
	sum := sha256.Sum256([]byte(signed))
	// The random source is ignored for PKCS #1 v1.5, which is deterministic.
	sig, err := rsa.SignPKCS1v15(nil, k.Private, crypto.SHA256, sum[:])
	if err != nil {
		return fmt.Errorf("httpsig: sign: %w", err)
	}
	r.Header.Set("Signature", `keyId="`+k.ID+`",algorithm="`+algRSASHA256+`",headers="`+strings.Join(parts, " ")+`",signature="`+base64.StdEncoding.EncodeToString(sig)+`"`)
	return nil
}

// prepare makes r ready to be signed with k: it removes any signature r
// carries, checks k and r, and sets r's Host when it is empty. It returns
// what the signature covers, whose header fields are r's own.
func prepare(r *http.Request, k Key) (Request, error) {
	r.Header.Del("Signature")
	r.Header.Del("Signature-Input")
	if k.Private == nil {
		return Request{}, errNoKey
	}
	if k.ID == "" || !quotable(k.ID) {
		return Request{}, errKeyID
	}
	if r.URL == nil {
		return Request{}, errNoTarget
	}
	if r.Host == "" {
		r.Host = r.URL.Host
	}
	if r.Host == "" {
		return Request{}, errNoTarget
	}
	if r.Header == nil {
		r.Header = http.Header{}
	}
	target := *r.URL
	target.Host = r.Host
	return Request{Method: cmp.Or(r.Method, http.MethodGet), Target: &target, Header: r.Header}, nil
}

// needsDigest reports whether a request must carry and cover a digest:
// a POST, or any request with a body.
func needsDigest(method string, body []byte) bool {
	return method == http.MethodPost || len(body) > 0
}

// parseCavage reads a draft-cavage Signature field.
func parseCavage(field string) (Signature, error) {
	if len(field) > maxField {
		return Signature{}, refuse(ErrMalformed, "Signature field past the size limit")
	}
	params, err := cavageParams(field)
	if err != nil {
		return Signature{}, err
	}
	s := Signature{scheme: Cavage, keyID: params["keyId"], algorithm: params["algorithm"]}
	if s.keyID == "" {
		return Signature{}, refuse(ErrMalformed, "no keyId")
	}
	s.sig, err = base64.StdEncoding.DecodeString(params["signature"])
	if err != nil || len(s.sig) == 0 {
		return Signature{}, refuse(ErrMalformed, "signature is not base64")
	}
	if list, ok := params["headers"]; ok {
		s.headers = strings.Fields(strings.ToLower(list))
		if len(s.headers) == 0 {
			return Signature{}, refuse(ErrMalformed, "empty headers list")
		}
		sorted := slices.Sorted(slices.Values(s.headers))
		if len(slices.Compact(sorted)) != len(s.headers) {
			return Signature{}, refuse(ErrMalformed, "a part named twice in headers")
		}
	}
	if s.created, err = unixParam(params, "created"); err != nil {
		return Signature{}, err
	}
	if s.expires, err = unixParam(params, "expires"); err != nil {
		return Signature{}, err
	}
	if slices.Contains(s.headers, partCreated) && !s.created.set {
		return Signature{}, refuse(ErrMalformed, "(created) covered without created")
	}
	if slices.Contains(s.headers, partExpires) && !s.expires.set {
		return Signature{}, refuse(ErrMalformed, "(expires) covered without expires")
	}
	return s, nil
}

// cavageValue reads the value at the start of rest, quoted or digits,
// and returns it and what follows it.
func cavageValue(rest string) (string, string, error) {
	if !strings.HasPrefix(rest, `"`) {
		end := strings.IndexFunc(rest, func(c rune) bool { return c < '0' || c > '9' })
		if end < 0 {
			end = len(rest)
		}
		if end == 0 {
			return "", "", refuse(ErrMalformed, "parameter without a value")
		}
		return rest[:end], rest[end:], nil
	}
	closing := strings.IndexByte(rest[1:], '"')
	if closing < 0 {
		return "", "", refuse(ErrMalformed, "unterminated quoted value")
	}
	value := rest[1 : closing+1]
	if !quotable(value) {
		return "", "", refuse(ErrMalformed, "quoted value holds a character not allowed")
	}
	return value, rest[closing+2:], nil
}

// cavageParams splits a Signature field into its parameters: name="value"
// or name=digits, separated by commas with optional spaces and tabs. A
// name given twice, a quoted value holding a backslash or a control
// character, and anything else out of form are refused.
func cavageParams(field string) (map[string]string, error) {
	params := map[string]string{}
	rest := field
	for {
		rest = strings.TrimLeft(rest, " \t")
		end := strings.IndexFunc(rest, func(c rune) bool { return !isNameChar(c) })
		if end <= 0 || rest[end] != '=' {
			return nil, refuse(ErrMalformed, "parameter without a name")
		}
		name := rest[:end]
		rest = rest[end+1:]
		var value string
		var err error
		if value, rest, err = cavageValue(rest); err != nil {
			return nil, err
		}
		if _, dup := params[name]; dup {
			return nil, refuse(ErrMalformed, "parameter given twice")
		}
		params[name] = value
		rest = strings.TrimLeft(rest, " \t")
		if rest == "" {
			return params, nil
		}
		if rest[0] != ',' {
			return nil, refuse(ErrMalformed, "parameters not separated by a comma")
		}
		rest = rest[1:]
	}
}

func isNameChar(c rune) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_'
}

// quotable reports whether s can stand between double quotes in a
// Signature field: visible ASCII and spaces, without a quote or a
// backslash.
func quotable(s string) bool {
	for i := range len(s) {
		if c := s[i]; c < ' ' || c > '~' || c == '"' || c == '\\' {
			return false
		}
	}
	return true
}

// unixParam reads the parameter name as Unix seconds, when it is given.
func unixParam(params map[string]string, name string) (optionalTime, error) {
	v, ok := params[name]
	if !ok {
		return optionalTime{}, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 {
		return optionalTime{}, refuse(ErrMalformed, "created or expires is not a time")
	}
	return optionalTime{unix: n, set: true}, nil
}

func (s Signature) verifyCavage(r Request, body []byte, key *rsa.PublicKey, now time.Time, w Window) error {
	switch s.algorithm {
	case "", algRSASHA256, algHS2019:
	default:
		return refuse(ErrAlgorithm, "algorithm is not rsa-sha256 or hs2019")
	}
	if r.Target == nil {
		return refuse(ErrCoverage, "request has no target")
	}
	required := []string{partTarget, partHost, partDate}
	if needsDigest(r.Method, body) {
		required = append(required, partDigest)
	}
	for _, p := range required {
		if !slices.Contains(s.headers, p) {
			return refuse(ErrCoverage, "a required part is not covered")
		}
	}
	if err := s.checkDates(r, now, w); err != nil {
		return err
	}
	if slices.Contains(s.headers, partDigest) {
		fields := r.Header.Values("Digest")
		if len(fields) == 0 {
			return refuse(ErrDigest, "digest covered, no Digest field")
		}
		if err := CheckLegacyDigest(strings.Join(fields, ", "), body); err != nil {
			return err
		}
	}
	if key == nil {
		return refuse(ErrSignature, "no key given")
	}
	forms := []targetForm{withQuery}
	if r.Target.RawQuery != "" {
		forms = append(forms, pathOnly)
	}
	for _, form := range forms {
		signed, err := cavageString(r, s, form)
		if err != nil {
			return err
		}
		sum := sha256.Sum256([]byte(signed))
		if rsa.VerifyPKCS1v15(key, crypto.SHA256, sum[:], s.sig) == nil {
			return nil
		}
	}
	return refuse(ErrSignature, "RSA check failed")
}

// checkDates checks the Date field, and created and expires when given.
func (s Signature) checkDates(r Request, now time.Time, w Window) error {
	dates := r.Header.Values("Date")
	if len(dates) != 1 {
		return refuse(ErrDate, "not one Date field")
	}
	date, err := http.ParseTime(dates[0])
	if err != nil {
		// The parser's error quotes the field, so it is dropped.
		return refuse(ErrDate, "Date field is not a date")
	}
	if !within(date, now, w) {
		return refuse(ErrDate, "Date outside the window")
	}
	if s.created.set && !within(time.Unix(s.created.unix, 0), now, w) {
		return refuse(ErrDate, "created outside the window")
	}
	if s.expires.set && !time.Unix(s.expires.unix, 0).After(now) {
		return refuse(ErrDate, "signature expired")
	}
	return nil
}

// cavageString builds the string a draft-cavage signature signs: one line
// per covered part, name: value, joined by line feeds. The request target
// is the lower-case method and the request target written in form.
func cavageString(r Request, s Signature, form targetForm) (string, error) {
	var b strings.Builder
	for i, part := range s.headers {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(part)
		b.WriteString(": ")
		switch part {
		case partTarget:
			b.WriteString(strings.ToLower(r.Method))
			b.WriteByte(' ')
			b.WriteString(requestTarget(r.Target, form))
		case partCreated:
			b.WriteString(strconv.FormatInt(s.created.unix, 10))
		case partExpires:
			b.WriteString(strconv.FormatInt(s.expires.unix, 10))
		case partHost:
			b.WriteString(r.Target.Host)
		default:
			values := r.Header.Values(part)
			if len(values) == 0 {
				return "", refuse(ErrCoverage, "a covered field is missing")
			}
			for j, v := range values {
				if j > 0 {
					b.WriteString(", ")
				}
				b.WriteString(strings.TrimSpace(v))
			}
		}
	}
	return b.String(), nil
}

// requestTarget returns u's escaped path, "/" when empty, followed by its
// query when form is withQuery and u has one.
func requestTarget(u *url.URL, form targetForm) string {
	p := u.EscapedPath()
	if p == "" {
		p = "/"
	}
	if form == withQuery && u.RawQuery != "" {
		p += "?" + u.RawQuery
	}
	return p
}
