// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package activitypub_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/activitypub"
)

func TestParseIRITable(t *testing.T) {
	long := "https://a.example/" + strings.Repeat("x", 2049-len("https://a.example/"))
	for _, s := range []string{
		"https://a.example/u",
		"https://a.example",
		"https://a.example:443/u",
		"https://a.example/u?x=1#k",
		"HTTPS://a.example/u",
		long[:2048],
	} {
		i, err := activitypub.ParseIRI(s)
		if err != nil {
			t.Errorf("ParseIRI(%q): %v", s, err)
			continue
		}
		if i.String() != s {
			t.Errorf("ParseIRI(%q).String() = %q", s, i.String())
		}
		if i.IsZero() {
			t.Errorf("ParseIRI(%q) is zero", s)
		}
	}
	for _, s := range []string{
		"",
		"http://a.example/u",
		"ftp://a.example/u",
		"ftp:x",
		"https:///u",
		"https://",
		"https://u:p@h/",
		"https://u@h/",
		"https://h:8443/",
		"https://h:/",
		long,
		"https://a.example/a b",
		"https://a.example/a\tb",
		"https://a.example/\u00e9",
		"//h/x",
		"/x",
		"as:Public",
		"https://a.example/%zz",
		"https://%C3%A9.example/x",
		"https://%FF.example/x",
		"https://a%25b.example/x",
		"https://[fe80::1%25eth0]/x",
		"https://a.example./x",
		"https://a.example.:443/x",
	} {
		i, err := activitypub.ParseIRI(s)
		if !errors.Is(err, activitypub.ErrIRI) {
			t.Errorf("ParseIRI(%q) = %q, %v; want ErrIRI", s, i, err)
		}
		if !i.IsZero() {
			t.Errorf("ParseIRI(%q) returned a non-zero IRI with its error", s)
		}
	}

	i, err := activitypub.ParseIRI("https://H.Example/x#k")
	if err != nil {
		t.Fatal(err)
	}
	if got := i.Host(); got != "h.example" {
		t.Errorf("Host() = %q, want h.example", got)
	}
	if got := i.Origin(); got != "https://h.example" {
		t.Errorf("Origin() = %q, want https://h.example", got)
	}
	if got := i.Document().String(); got != "https://H.Example/x" {
		t.Errorf("Document() = %q, want https://H.Example/x", got)
	}
	if !i.SameOrigin(iri(t, "https://h.example:443/y")) {
		t.Error("SameOrigin with the same host on 443 = false")
	}
	if i.SameOrigin(iri(t, "https://g.example/x")) {
		t.Error("SameOrigin with another host = true")
	}
	if i.SameOrigin(iri(t, "https://x.h.example/x")) {
		t.Error("SameOrigin with a subdomain = true")
	}
	var zero activitypub.IRI
	if !zero.IsZero() || zero.String() != "" || zero.Host() != "" || zero.Origin() != "" {
		t.Errorf("zero IRI = %q %q %q", zero.String(), zero.Host(), zero.Origin())
	}
	if zero.SameOrigin(zero) {
		t.Error("the zero IRI has an origin")
	}
	if got := iri(t, "https://a.example/x").Document(); got != iri(t, "https://a.example/x") {
		t.Errorf("Document() of an IRI without a fragment = %q", got)
	}
	if got := iri(t, "https://[2001:db8::1]/x").Origin(); got != "https://[2001:db8::1]" {
		t.Errorf("Origin() of an IPv6 literal = %q", got)
	}
}

func TestIsPublic(t *testing.T) {
	if !activitypub.IsPublic(iri(t, activitypub.Public)) {
		t.Errorf("IsPublic(%q) = false", activitypub.Public)
	}
	for _, s := range []string{
		"https://www.w3.org/ns/activitystreams#public",
		"https://www.w3.org/ns/activitystreams",
		"https://a.example/followers",
	} {
		if activitypub.IsPublic(iri(t, s)) {
			t.Errorf("IsPublic(%q) = true", s)
		}
	}
	if activitypub.IsPublic(activitypub.IRI{}) {
		t.Error("IsPublic of the zero IRI = true")
	}
}

func TestMediaTypes(t *testing.T) {
	if activitypub.ContentType != "application/activity+json" {
		t.Errorf("ContentType = %q", activitypub.ContentType)
	}
	for mt, want := range map[string]bool{
		"application/activity+json":                                                         true,
		"application/activity+json; charset=utf-8":                                          true,
		"Application/Activity+JSON; charset=UTF-8":                                          true,
		`application/ld+json; profile="https://www.w3.org/ns/activitystreams"`:              true,
		`application/ld+json;profile="https://www.w3.org/ns/activitystreams";charset=utf-8`: true,
		"application/ld+json":                                                               false,
		`application/ld+json; profile="https://example.com/other"`:                          false,
		"application/activity+json; charset=latin1":                                         false,
		"application/json":                                                                  false,
		"text/html":                                                                         false,
		"":                                                                                  false,
		"application/activity+json; charset=utf-8; charset=latin1":                          false,
	} {
		if got := activitypub.IsDocumentType(mt); got != want {
			t.Errorf("IsDocumentType(%q) = %v, want %v", mt, got, want)
		}
	}
	for accept, want := range map[string]bool{
		"application/activity+json":                                                       true,
		"text/html, application/activity+json;q=0.9":                                      true,
		`application/ld+json; profile="https://www.w3.org/ns/activitystreams", text/html`: true,
		`text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8`:                 false,
		"application/ld+json":                                                             false,
		"*/*":                                                                             false,
		"application/activity+json;q=0":                                                   false,
		"application/activity+json; q=0.0, text/html":                                     false,
		"": false,
	} {
		if got := activitypub.AcceptsDocument(accept); got != want {
			t.Errorf("AcceptsDocument(%q) = %v, want %v", accept, got, want)
		}
	}
}

func TestLimits(t *testing.T) {
	if got, want := activitypub.DefaultLimits(), (activitypub.Limits{MaxBytes: 1 << 20, MaxDepth: 32, MaxItems: 1000}); got != want {
		t.Errorf("DefaultLimits() = %+v, want %+v", got, want)
	}
	if got, want := activitypub.InboxLimits(), (activitypub.Limits{MaxBytes: 256 << 10, MaxDepth: 32, MaxItems: 1000}); got != want {
		t.Errorf("InboxLimits() = %+v, want %+v", got, want)
	}
}
