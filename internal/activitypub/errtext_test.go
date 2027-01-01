// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package activitypub_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/activitypub"
)

// planted is text put into documents to see whether an error repeats it.
const planted = "plantedzq"

// errorTexts returns the text of err and of every error it wraps, so a
// caller that logs any of them is covered.
func errorTexts(err error) []string {
	if err == nil {
		return nil
	}
	out := []string{err.Error()}
	switch e := err.(type) { //nolint:errorlint // walks the wrapped errors one level at a time
	case interface{ Unwrap() error }:
		out = append(out, errorTexts(e.Unwrap())...)
	case interface{ Unwrap() []error }:
		for _, w := range e.Unwrap() {
			out = append(out, errorTexts(w)...)
		}
	}
	return out
}

// TestErrorsHoldNoDocumentText checks that no error Decode, CheckJSON,
// ParseIRI or RSA returns, nor any error it wraps, repeats text from the
// input: a member's name, its value or an IRI. Callers log these errors,
// and a document's text is the sender's, never fit for a log.
func TestErrorsHoldNoDocumentText(t *testing.T) {
	l := activitypub.InboxLimits()
	decode := func(doc string) error {
		_, err := activitypub.Decode([]byte(doc), l)
		return err
	}
	for _, c := range []struct {
		name string
		want error
		err  error
	}{
		{"not JSON, after a member", activitypub.ErrNotJSON, decode(`{"` + planted + `":{"` + planted + `":"` + planted + `" x}}`)},
		{"not JSON, bad string", activitypub.ErrNotJSON, decode(`{"` + planted + `":"` + planted + "\x01\"}")},
		{"not JSON, trailing", activitypub.ErrNotJSON, decode(`{"` + planted + `":1}` + planted)},
		{"duplicate", activitypub.ErrDuplicate, decode(`{"a":{"` + planted + `":1,"` + planted + `":2}}`)},
		{"too deep", activitypub.ErrTooDeep, decode(`{"` + planted + `":` + strings.Repeat("[", 40) + `"` + planted + `"` + strings.Repeat("]", 40) + `}`)},
		{"too many", activitypub.ErrTooMany, decode(`{"` + planted + `":[` + strings.TrimSuffix(strings.Repeat(`"`+planted+`",`, 1001), ",") + `]}`)},
		{"shape, http IRI", activitypub.ErrShape, decode(`{"type":"Like","actor":"http://` + planted + `.example/u"}`)},
		{"shape, IRI with a space", activitypub.ErrShape, decode(`{"type":"Like","actor":"https://` + planted + `.example/a b"}`)},
		{"shape, IRI that does not parse", activitypub.ErrShape, decode(`{"type":"Like","actor":"https://` + planted + `.example/%zz"}`)},
		{"shape, time", activitypub.ErrShape, decode(`{"type":"Note","published":"` + planted + `"}`)},
		{"shape, wrong kind", activitypub.ErrShape, decode(`{"type":"Note","contentMap":{"en":["` + planted + `"]}}`)},
		{"shape, count", activitypub.ErrShape, decode(`{"type":"OrderedCollection","totalItems":"` + planted + `"}`)},
		{"shape, type", activitypub.ErrShape, decode(`{"type":{"` + planted + `":1}}`)},
	} {
		if !errors.Is(c.err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, c.err, c.want)
			continue
		}
		for _, s := range errorTexts(c.err) {
			if strings.Contains(s, planted) {
				t.Errorf("%s: error text %q repeats the document", c.name, s)
			}
		}
	}

	for _, s := range []string{
		"http://" + planted + ".example/",
		"https://" + planted + ".example/%zz",
		"https://" + planted + ".example:8443/",
		"https://" + planted + "@h.example/",
		"https://h.example/" + planted + " x",
		"https://[" + planted + "]/",
		"https://" + planted + ".example:x/",
	} {
		_, err := activitypub.ParseIRI(s)
		if !errors.Is(err, activitypub.ErrIRI) {
			t.Errorf("ParseIRI(%q): %v, want ErrIRI", s, err)
			continue
		}
		for _, text := range errorTexts(err) {
			if strings.Contains(text, planted) {
				t.Errorf("ParseIRI(%q): error text %q repeats the IRI", s, text)
			}
		}
	}

	for _, p := range []string{
		planted,
		"-----BEGIN PUBLIC KEY-----\n" + planted + "\n-----END PUBLIC KEY-----\n",
		"-----BEGIN " + planted + "-----\nAAAA\n-----END " + planted + "-----\n",
	} {
		_, err := activitypub.PublicKey{PEM: p}.RSA(2048, 4096)
		if !errors.Is(err, activitypub.ErrKey) {
			t.Errorf("RSA of %q: %v, want ErrKey", p, err)
			continue
		}
		for _, text := range errorTexts(err) {
			if strings.Contains(text, planted) {
				t.Errorf("RSA: error text %q repeats the key", text)
			}
		}
	}
}
