// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package maths_test

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/divbast/pisati/internal/maths"
)

// cssURL finds each url() value in a stylesheet, quoted or not. It
// leaves url-prefix() alone, which names no file.
var cssURL = regexp.MustCompile(`\burl\(\s*['"]?([^'")]*)['"]?\s*\)`)

func TestAssets(t *testing.T) {
	assets := maths.Assets()
	var names []string
	err := fs.WalkDir(assets, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			names = append(names, name)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(names)
	want := []string{"Temml.woff2", "cancelto.svg", "latinmodernmath.woff2", "temml.css"}
	if !slices.Equal(names, want) {
		t.Errorf("Assets holds %q, want %q", names, want)
	}
	for _, name := range want {
		data, err := fs.ReadFile(assets, name)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if len(data) == 0 {
			t.Errorf("%s is empty", name)
		}
	}

	css, err := fs.ReadFile(assets, "temml.css")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(css), "data:") {
		t.Error("temml.css holds a data: URL")
	}
	allowed := []string{"Temml.woff2", "./latinmodernmath.woff2", "cancelto.svg"}
	var seen []string
	for _, m := range cssURL.FindAllStringSubmatch(string(css), -1) {
		if !slices.Contains(allowed, m[1]) {
			t.Errorf("temml.css loads %q, want only %q", m[0], allowed)
		}
		seen = append(seen, m[1])
	}
	for _, url := range allowed {
		if !slices.Contains(seen, url) {
			t.Errorf("temml.css never loads %q", url)
		}
	}
}

// TestLatinModernHash pins latinmodernmath.woff2 to the copy in Temml's
// repository, site/assets/latinmodernmath.woff2 at the commit Temml 0.14.0
// was released from.
func TestLatinModernHash(t *testing.T) {
	const want = "0c1e844b33b8811709b462102e6ce3b1af800a82028bc1a7514878c362d556d5"
	data, err := fs.ReadFile(maths.Assets(), "latinmodernmath.woff2")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); got != want {
		t.Errorf("latinmodernmath.woff2 SHA-256 = %s, want %s", got, want)
	}
}

// TestTemmlSourceIsTheFullBuild checks that the script is temml.cjs,
// the build that holds mhchem's \ce, and not temml.min.js, which lacks it.
func TestTemmlSourceIsTheFullBuild(t *testing.T) {
	// temml.cjs of Temml 0.14.0. A bump of temml must update this size.
	const wantSize = 478962
	src := maths.TemmlSource()
	for _, s := range []string{"mhchem", `\\ce`} {
		if !strings.Contains(src, s) {
			t.Errorf("TemmlSource lacks %q", s)
		}
	}
	if len(src) != wantSize {
		t.Errorf("TemmlSource is %d bytes, want %d", len(src), wantSize)
	}
}
