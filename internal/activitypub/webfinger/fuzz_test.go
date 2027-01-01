// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package webfinger_test

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/pisati-platform/pisati/internal/activitypub/webfinger"
)

// FuzzParseHandle checks that a handle that parses writes itself in forms
// that parse to the same handle.
func FuzzParseHandle(f *testing.F) {
	for _, s := range []string{"@a@b.c", "a@b.c", "@A@B.C", "@a.b-c@xn--x.example", "@a@b", "@@b.c", "a@b.c:1", ""} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		h, err := webfinger.ParseHandle(s)
		if err != nil {
			if !h.IsZero() {
				t.Fatalf("%q: a handle beside an error", s)
			}
			return
		}
		for _, w := range []string{h.String(), h.At()} {
			again, err := webfinger.ParseHandle(w)
			if err != nil || again != h {
				t.Fatalf("%q wrote %q, which parses to %v, %v", s, w, again, err)
			}
		}
		r, err := webfinger.ParseResource(h.URI())
		if a, ok := r.(webfinger.Account); err != nil || !ok || a.Handle != h {
			t.Fatalf("%q: %q reads as %v, %v", s, h.URI(), r, err)
		}
	})
}

// FuzzParseResource checks that ParseResource returns a resource or an
// error and never both, and that an address it gives is https.
func FuzzParseResource(f *testing.F) {
	for _, s := range []string{"acct:a@b.c", "https://blog.example/", "https://b.c:443/x?y=1", "http://b.c/", "acct:", "", "ACCT:A@B.C"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		r, err := webfinger.ParseResource(s)
		if err != nil {
			if r != nil {
				t.Fatalf("%q: a resource beside an error", s)
			}
			return
		}
		switch v := r.(type) {
		case webfinger.Account:
			if v.Handle.IsZero() {
				t.Fatalf("%q: a zero handle", s)
			}
		case webfinger.Address:
			if v.URL == nil || v.URL.Scheme != "https" || v.URL.Hostname() == "" {
				t.Fatalf("%q: the address %v", s, v.URL)
			}
		default:
			t.Fatalf("%q: resource %T", s, r)
		}
	})
}

// FuzzDecodeJRD checks that Decode never panics, returns a descriptor or
// an error and never both, and that what it decodes encodes and decodes to
// an equal descriptor.
func FuzzDecodeJRD(f *testing.F) {
	for _, dir := range []string{"mastodon", "gotosocial", "shapes", "golden"} {
		names, err := filepath.Glob(filepath.Join("testdata", dir, "*"))
		if err != nil {
			f.Fatal(err)
		}
		for _, n := range names {
			f.Add(read(f, filepath.ToSlash(filepath.Join(dir, filepath.Base(n)))))
		}
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		d, err := webfinger.Decode(data)
		if err != nil {
			if !reflect.DeepEqual(d, webfinger.JRD{}) {
				t.Fatal("a descriptor beside an error")
			}
			return
		}
		b, err := webfinger.Encode(d)
		if err != nil {
			t.Fatalf("Encode of a decoded descriptor: %v", err)
		}
		again, err := webfinger.Decode(b)
		if err != nil || !reflect.DeepEqual(again, d) {
			t.Fatalf("encode then decode: %+v, %v; want %+v", again, err, d)
		}
		d.Self()
		d.FollowTemplate()
	})
}
