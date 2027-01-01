// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package webfinger_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/activitypub/webfinger"
)

// planted is text put into inputs to see whether an error repeats it.
const planted = "plantedzq"

// errorTexts returns the text of err and of every error it wraps.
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

// TestErrorsHoldNoInputText checks that no error repeats a handle, a
// resource or text of a descriptor: callers log these errors, and the text
// is the sender's.
func TestErrorsHoldNoInputText(t *testing.T) {
	check := func(name string, err, want error) {
		t.Helper()
		if !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", name, err, want)
			return
		}
		for _, s := range errorTexts(err) {
			if strings.Contains(s, planted) {
				t.Errorf("%s: error text %q repeats the input", name, s)
			}
		}
	}
	for _, s := range []string{
		"@" + planted + "@b",
		"@" + planted + "@b.c:" + planted,
		planted,
		"@a@" + planted + "-.c",
		"@" + planted + "!@b.c",
	} {
		_, err := webfinger.ParseHandle(s)
		check("handle "+s, err, webfinger.ErrHandle)
	}
	for _, s := range []string{
		"acct:" + planted,
		"acct:" + planted + "@b",
		"http://" + planted + ".example/",
		"https://" + planted + ".example:8443/",
		"https://" + planted + ".example/%zz",
		planted,
	} {
		_, err := webfinger.ParseResource(s)
		check("resource "+s, err, webfinger.ErrResource)
	}
	for _, s := range []string{
		`{"subject":"` + planted + `","links":{"` + planted + `":1}}`,
		`{"` + planted + `":1,"` + planted + `":2}`,
		`{"subject":{"` + planted + `":"` + planted + `"}}`,
		`{"` + planted + `":` + strings.Repeat("[", 40) + `}`,
		`{"subject":"` + planted + `"} ` + planted,
		`["` + planted + `"]`,
	} {
		_, err := webfinger.Decode([]byte(s))
		if err == nil {
			t.Errorf("Decode(%q) succeeded", s)
			continue
		}
		for _, text := range errorTexts(err) {
			if strings.Contains(text, planted) {
				t.Errorf("Decode(%q): error text %q repeats the input", s, text)
			}
		}
	}
	_, err := webfinger.Encode(webfinger.JRD{Subject: planted + "\xff"})
	check("encode", err, webfinger.ErrJRD)
}
