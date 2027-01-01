// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package activitypub_test

import (
	"os"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/activitypub"
)

// iri parses s, failing the test when ParseIRI refuses it.
func iri(t *testing.T, s string) activitypub.IRI {
	t.Helper()
	i, err := activitypub.ParseIRI(s)
	if err != nil {
		t.Fatalf("ParseIRI(%q): %v", s, err)
	}
	return i
}

// iris parses each of ss.
func iris(t *testing.T, ss ...string) []activitypub.IRI {
	t.Helper()
	out := make([]activitypub.IRI, 0, len(ss))
	for _, s := range ss {
		out = append(out, iri(t, s))
	}
	return out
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

// read returns a file under testdata.
func read(t *testing.T, name string) []byte {
	t.Helper()
	root, err := os.OpenRoot("testdata")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := root.Close(); err != nil {
			t.Error(err)
		}
	}()
	b, err := root.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
