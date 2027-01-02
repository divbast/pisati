// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package activitypub_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/activitypub"
)

// seeds adds every sample, golden and shape file under testdata to f's
// corpus; Fedify's list is left out, as its documents sit in a wrapper.
func seeds(f *testing.F) {
	f.Helper()
	for _, dir := range []string{"mastodon", "gotosocial", "golden", "shapes"} {
		names, err := filepath.Glob(filepath.Join("testdata", dir, "*"))
		if err != nil {
			f.Fatal(err)
		}
		for _, n := range names {
			b, err := fs.ReadFile(os.DirFS("testdata"), filepath.ToSlash(filepath.Join(dir, filepath.Base(n))))
			if err != nil {
				f.Fatal(err)
			}
			f.Add(b)
		}
	}
}

// FuzzDecode checks that Decode never panics, that it returns a document
// or an error and never both, and that what it decodes encodes and decodes
// again to an equal value.
func FuzzDecode(f *testing.F) {
	seeds(f)
	f.Add([]byte(`{"type":"Note","to":"as:Public","contentMap":{},"tag":[],"published":"2026-01-01T00:00:00.5+01:00"}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		d, err := activitypub.Decode(data, activitypub.DefaultLimits())
		if err != nil {
			if d != nil {
				t.Fatalf("Decode returned %#v with %v", d, err)
			}
			return
		}
		if d == nil {
			t.Fatal("Decode returned neither a document nor an error")
		}
		out, err := activitypub.Encode(d)
		if err != nil {
			t.Fatalf("Encode of a decoded %#v: %v", d, err)
		}
		// The @context Encode adds can take a document near the limits
		// past them, so the second decode allows more.
		again, err := activitypub.Decode(out, activitypub.Limits{MaxBytes: 4 << 20, MaxDepth: 64, MaxItems: 1000})
		if err != nil {
			t.Fatalf("Decode of %s: %v", out, err)
		}
		if !reflect.DeepEqual(d, again) {
			t.Fatalf("round trip:\n%#v\n%#v", d, again)
		}
	})
}

// FuzzParseIRI checks that ParseIRI never panics, and that an IRI it
// accepts parses again from its String to the same IRI.
func FuzzParseIRI(f *testing.F) {
	for _, s := range []string{
		"https://a.example/u", "https://H.Example:443/x?q=1#k", "http://a.example/",
		"https://[2001:db8::1]/x", "https://u@h/", "//h/x", "https://a.example/%41",
		"https://a.example" + strings.Repeat("/x", 1100), "https://%C3%A9.example/", "https://a.example./",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		i, err := activitypub.ParseIRI(s)
		if err != nil {
			if !i.IsZero() {
				t.Fatalf("ParseIRI(%q) returned %q with %v", s, i, err)
			}
			return
		}
		again, err := activitypub.ParseIRI(i.String())
		if err != nil {
			t.Fatalf("ParseIRI(%q): %v", i.String(), err)
		}
		if again != i {
			t.Fatalf("ParseIRI(%q) = %#v, want %#v", i.String(), again, i)
		}
		if i.Host() == "" || i.Origin() != "https://"+i.Host() && !strings.Contains(i.Host(), ":") {
			t.Fatalf("ParseIRI(%q): host %q, origin %q", s, i.Host(), i.Origin())
		}
		if !i.SameOrigin(i.Document()) {
			t.Fatalf("ParseIRI(%q): its document is on another origin", s)
		}
	})
}
