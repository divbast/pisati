// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"bytes"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/httpx"
)

// The fields every form may have, beside its own: nextField, the page a
// form comes back to, and formField, which names the form as a whole, for
// what fails that is none of its fields: a pair of another name, or the
// request's query.
const (
	nextField app.Field = "next"
	formField app.Field = "form"
)

// readForm returns the form r posts, its body held to its route's limit
// already, or false once it has answered: 413 for a body past the limit,
// and 400 for a form ParseForm refuses, naming as its field the first of
// fields that is malformed, or formField. It parses a copy of r, whose
// body it keeps as it reads it, so that the malformed field can be
// named: a handler must not change the request it is given.
func (s *Site) readForm(w http.ResponseWriter, r *http.Request, fields ...app.Field) (url.Values, bool) {
	form, malformed, err := parseForm(r, fields)
	if err != nil {
		if httpx.RefuseTooLarge(w, r, err, s) {
			return nil, false
		}
		s.WriteError(w, r, &app.InvalidError{Field: malformed, Reason: app.Malformed})
		return nil, false
	}
	return form, true
}

// parseForm returns the form r posts, or ParseForm's error with the
// field it names as malformed, as readForm says. It parses a copy of r.
func parseForm(r *http.Request, fields []app.Field) (url.Values, app.Field, error) {
	var body bytes.Buffer
	form := *r
	form.Body = io.NopCloser(io.TeeReader(r.Body, &body))
	if err := form.ParseForm(); err != nil {
		return nil, malformedField(body.String(), fields), err
	}
	return form.PostForm, "", nil
}

// malformedField returns the field of the first pair in body, a form
// ParseForm refused, that is malformed: one of fields when the pair is
// one of theirs, and formField for any other pair. When every pair of
// body is well formed, what ParseForm refused is something else: the
// request's query, or the body's number of pairs, which Go's form parser
// holds to 10000. Then it is formField too. It never names a field from
// what body holds.
func malformedField(body string, fields []app.Field) app.Field {
	for pair := range strings.SplitSeq(body, "&") {
		key, value, _ := strings.Cut(pair, "=")
		name, err := url.QueryUnescape(key)
		if err != nil || strings.Contains(key, ";") {
			return formField
		}
		if _, err := url.QueryUnescape(value); err == nil && !strings.Contains(value, ";") {
			continue
		}
		if i := slices.Index(fields, app.Field(name)); i >= 0 {
			return fields[i]
		}
		return formField
	}
	return formField
}
