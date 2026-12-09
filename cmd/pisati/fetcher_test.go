// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"os"
	"strings"
	"testing"
)

// TestOneFetcher: pisati builds one app.Fetcher, which the verifier of
// signatures and the lookup of mentions share, so that its bound on the
// fetches that run at once holds for the whole process. It reads this
// package's code, which calls app.NewFetcher in one place.
func TestOneFetcher(t *testing.T) {
	t.Parallel()

	files, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	var made []string
	for _, f := range files {
		name := f.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		code, err := os.ReadFile(name) //nolint:gosec // G304: a file of this package, named by its own directory listing
		if err != nil {
			t.Fatal(err)
		}
		for range strings.Count(string(code), "app.NewFetcher(") {
			made = append(made, name)
		}
	}
	if len(made) != 1 {
		t.Errorf("app.NewFetcher is called in %v, want one place", made)
	}
}
