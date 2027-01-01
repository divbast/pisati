// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package apdoc_test

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"flag"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/activitypub"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/federation"
)

var update = flag.Bool("update", false, "rewrite the golden files from what the builders give now")

// The site, blog and post the tests build documents for.
const (
	origin   = "https://blog.example"
	host     = "blog.example"
	testKey  = "-----BEGIN PUBLIC KEY-----\nMIIBojANBgkqhkiG9w0BAQEFAAOCAY8AMIIBigKCAYEAexample\n-----END PUBLIC KEY-----\n"
	alice    = "https://mastodon.example/users/alice"
	follower = "https://gts.example/users/bob"
)

// addresses returns the test site's Addresses.
func addresses(t *testing.T) federation.Addresses {
	t.Helper()
	a, err := federation.NewAddresses(origin)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// publicID returns the PublicID whose 16 bytes are all b.
func publicID(t *testing.T, b byte) account.PublicID {
	t.Helper()
	id, err := account.NewPublicID([16]byte(bytes.Repeat([]byte{b}, 16)))
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// number returns n as an ObjectNumber.
func number(t *testing.T, n int64) federation.ObjectNumber {
	t.Helper()
	o, ok := federation.ParseObjectNumber(n)
	if !ok {
		t.Fatalf("ParseObjectNumber(%d) refused", n)
	}
	return o
}

// iri parses s, failing the test when ParseIRI refuses it.
func iri(t *testing.T, s string) activitypub.IRI {
	t.Helper()
	i, err := activitypub.ParseIRI(s)
	if err != nil {
		t.Fatalf("ParseIRI(%q): %v", s, err)
	}
	return i
}

// at parses an RFC 3339 time, failing the test when it does not parse.
func at(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatalf("time %q: %v", s, err)
	}
	return v.UTC()
}

// encode writes d with Encode, failing the test on an error.
func encode(t *testing.T, d activitypub.Document) []byte {
	t.Helper()
	out, err := activitypub.Encode(d)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	return out
}

// members decodes an encoded document into its JSON members.
func members(t *testing.T, d activitypub.Document) map[string]jsontext.Value {
	t.Helper()
	var m map[string]jsontext.Value
	if err := json.Unmarshal(encode(t, d), &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// golden compares d, encoded and indented, with testdata/golden/name,
// rewriting the file first under -update.
func golden(t *testing.T, name string, d activitypub.Document) {
	t.Helper()
	pretty := jsontext.Value(encode(t, d))
	if err := pretty.Indent(jsontext.WithIndent("  ")); err != nil {
		t.Fatal(err)
	}
	pretty = append(pretty, '\n')
	path := filepath.Join("golden", name+".json.golden")
	root, err := os.OpenRoot("testdata")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := root.Close(); err != nil {
			t.Error(err)
		}
	}()
	if *update {
		if err := root.WriteFile(path, pretty, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := root.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(pretty, want) {
		t.Errorf("%s:\n%s\nwant:\n%s", name, pretty, want)
	}
}
