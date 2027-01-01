// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package temmlgen_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/pisati-platform/pisati/cmd/gentemml/internal/temmlgen"
)

// maskURL is the \cancelto arrow as Temml's stylesheets inline it.
const maskURL = `url("data:image/svg+xml,<svg xmlns='http://www.w3.org/2000/svg'><defs><marker id='a' markerHeight='5' markerUnits='strokeWidth' markerWidth='7' orient='auto' refX='7' refY='2.5'><path fill='black' d='m0 0 7 2.5L0 5z'/></marker></defs><line x2='100%25' y1='100%25' stroke='black' stroke-width='.06em' marker-end='url(%23a)' vector-effect='non-scaling-stroke'/></svg>")`

// The parts of a stylesheet laid out as Temml 0.14.0's
// Temml-Latin-Modern.css is, around the two places the generator edits.
const (
	cssHead = `@font-face {
  font-family: 'Temml';
  src: url('Temml.woff2') format('woff2');
}

math {
  font-family: "Latin Modern Math", math;
}

`
	displayRule = `/* display: block is necessary in Firefox and Safari.
 * Not in Chromium, which recognizes display: "block math" written inline. */
 math.tml-display {
  display: block;
  width: 100%;
}

`
	cssMiddle = `*.mathscr {
  font-family: "Temml";
}

.tml-cancelto {
  background-color: currentColor;
`
	mask    = "  -webkit-mask-image: " + maskURL + ";\n          mask-image: " + maskURL + ";\n"
	cssTail = `  -webkit-mask-repeat: no-repeat;
          mask-repeat: no-repeat;
}
`
	sourceCSS = cssHead + displayRule + cssMiddle + mask + cssTail
	wantCSS   = cssHead + cssMiddle +
		"  -webkit-mask-image: url(\"cancelto.svg\");\n          mask-image: url(\"cancelto.svg\");\n" +
		cssTail

	script = "\"use strict\";\n// the build, with mhchem\n"
	arrow  = "<svg xmlns='http://www.w3.org/2000/svg'></svg>\n"
)

// font stands for Temml.woff2: bytes that are not text.
var font = []byte{'w', 'O', 'F', '2', 0, 1, 0xff, 0xfe}

// pkg returns a temml package of the given version, its stylesheet css.
func pkg(version, css string) fstest.MapFS {
	return fstest.MapFS{
		"package.json":                 {Data: []byte(`{"name": "temml", "version": "` + version + `", "license": "MIT"}`)},
		"dist/temml.cjs":               {Data: []byte(script)},
		"dist/Temml.woff2":             {Data: font},
		"dist/Temml-Latin-Modern.css":  {Data: []byte(css)},
		"dist/Temml-Local.css":         {Data: []byte("/* another stylesheet, never read */\n")},
		"src/canceltoArrow.svg":        {Data: []byte(arrow)},
		"src/functions/cancelto.js":    {Data: []byte("// a source file, never read\n")},
		"contrib/mhchem/mhchem.min.js": {Data: []byte("// the plugin, never read\n")},
	}
}

// installed returns files as the temml package installed in
// node_modules/temml.
func installed(files fs.FS) temmlgen.Package {
	return temmlgen.Package{Dir: "node_modules/temml", Files: files}
}

// openRoot returns a root on a new temporary directory, and its path.
func openRoot(t *testing.T) (*os.Root, string) {
	t.Helper()
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := root.Close(); err != nil {
			t.Error(err)
		}
	})
	return root, dir
}

// The files Generate writes, by their paths under the repository's root.
var outputs = []string{
	"internal/maths/temml.cjs",
	"internal/maths/assets/temml.css",
	"internal/maths/assets/Temml.woff2",
	"internal/maths/assets/cancelto.svg",
}

func TestGenerateWritesExactCopies(t *testing.T) {
	root, _ := openRoot(t)
	if err := temmlgen.Generate(t.Context(), installed(pkg("0.14.0", sourceCSS)), "0.14.0", root); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	want := map[string]string{
		"internal/maths/temml.cjs":           script,
		"internal/maths/assets/temml.css":    wantCSS,
		"internal/maths/assets/Temml.woff2":  string(font),
		"internal/maths/assets/cancelto.svg": arrow,
	}
	for _, name := range outputs {
		got, err := root.ReadFile(name)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if string(got) != want[name] {
			t.Errorf("%s = %q, want %q", name, got, want[name])
		}
	}
	css, err := root.ReadFile("internal/maths/assets/temml.css")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(css), "math.tml-display") || strings.Contains(string(css), "display: block") {
		t.Errorf("temml.css keeps the display rule:\n%s", css)
	}
	if n := strings.Count(string(css), `url("cancelto.svg")`); n != 2 {
		t.Errorf("temml.css holds url(\"cancelto.svg\") %d times, want 2", n)
	}
	if strings.Contains(string(css), "data:") {
		t.Errorf("temml.css holds a data: URL:\n%s", css)
	}
}

// TestGenerateKeepsAFileMode checks that an existing output keeps its
// mode, so a checkout's files stay as git made them.
func TestGenerateKeepsAFileMode(t *testing.T) {
	root, _ := openRoot(t)
	if err := root.MkdirAll("internal/maths/assets", 0o750); err != nil {
		t.Fatal(err)
	}
	if err := root.WriteFile("internal/maths/temml.cjs", []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := temmlgen.Generate(t.Context(), installed(pkg("0.14.0", sourceCSS)), "0.14.0", root); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	info, err := root.Stat("internal/maths/temml.cjs")
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o644 {
		t.Errorf("temml.cjs mode = %v, want -rw-r--r--", got)
	}
}

func TestGenerateRefusesChangedSource(t *testing.T) {
	changedRule := strings.Replace(displayRule, "width: 100%;", "width: 99%;", 1)
	changedMask := strings.Replace(mask, "stroke-width='.06em'", "stroke-width='.08em'", 2)
	tests := []struct {
		name  string
		css   string
		edit  string
		found int
	}{
		{"display rule changed", cssHead + changedRule + cssMiddle + mask + cssTail, "the math.tml-display rule", 0},
		{"display rule twice", cssHead + displayRule + displayRule + cssMiddle + mask + cssTail, "the math.tml-display rule", 2},
		{"mask changed", cssHead + displayRule + cssMiddle + changedMask + cssTail, "the .tml-cancelto mask", 0},
		{"mask gone", cssHead + displayRule + cssMiddle + cssTail, "the .tml-cancelto mask", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root, dir := openRoot(t)
			err := temmlgen.Generate(t.Context(), installed(pkg("0.14.0", tt.css)), "0.14.0", root)
			editErr, ok := errors.AsType[*temmlgen.EditError](err)
			if !ok {
				t.Fatalf("Generate = %v, want an EditError", err)
			}
			if editErr.Edit != tt.edit || editErr.Found != tt.found {
				t.Errorf("EditError = %+v, want edit %q found %d", editErr, tt.edit, tt.found)
			}
			if !strings.Contains(err.Error(), tt.edit) {
				t.Errorf("error %q does not name %q", err, tt.edit)
			}
			assertNothingWritten(t, dir)
		})
	}
}

func TestGenerateRefusesAnotherVersion(t *testing.T) {
	root, dir := openRoot(t)
	err := temmlgen.Generate(t.Context(), installed(pkg("0.14.1", sourceCSS)), "0.14.0", root)
	versionErr, ok := errors.AsType[*temmlgen.VersionError](err)
	if !ok {
		t.Fatalf("Generate = %v, want a VersionError", err)
	}
	if versionErr.Found != "0.14.1" || versionErr.Pinned != "0.14.0" {
		t.Errorf("VersionError = %+v, want found 0.14.1, pinned 0.14.0", versionErr)
	}
	for _, v := range []string{"0.14.1", "0.14.0"} {
		if !strings.Contains(err.Error(), v) {
			t.Errorf("error %q does not name %s", err, v)
		}
	}
	assertNothingWritten(t, dir)
}

// TestGenerateNamesAMissingFile checks that a missing package, as on a
// clone where just setup has not run, or a missing file in it, is named
// by its path from the repository's root, with the command that installs
// it.
func TestGenerateNamesAMissingFile(t *testing.T) {
	withoutScript := pkg("0.14.0", sourceCSS)
	delete(withoutScript, "dist/temml.cjs")
	withoutArrow := pkg("0.14.0", sourceCSS)
	delete(withoutArrow, "src/canceltoArrow.svg")
	tests := []struct {
		name  string
		files fstest.MapFS
		want  string
	}{
		{"no package", fstest.MapFS{}, "node_modules/temml/package.json"},
		{"no dist file", withoutScript, "node_modules/temml/dist/temml.cjs"},
		{"no src file", withoutArrow, "node_modules/temml/src/canceltoArrow.svg"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root, dir := openRoot(t)
			err := temmlgen.Generate(t.Context(), installed(tt.files), "0.14.0", root)
			if !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("Generate = %v, want fs.ErrNotExist", err)
			}
			want := tt.want + " is missing. Run just setup, which installs the front end's packages, then run just generate again."
			if err.Error() != want {
				t.Errorf("Generate = %q, want %q", err, want)
			}
			assertNothingWritten(t, dir)
		})
	}
}

func TestGenerateStopsWhenCancelled(t *testing.T) {
	root, dir := openRoot(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := temmlgen.Generate(ctx, installed(pkg("0.14.0", sourceCSS)), "0.14.0", root); !errors.Is(err, context.Canceled) {
		t.Fatalf("Generate = %v, want context.Canceled", err)
	}
	assertNothingWritten(t, dir)
}

// assertNothingWritten fails the test when dir holds anything.
func assertNothingWritten(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("Generate wrote %v after failing", entries)
	}
}

func TestPinned(t *testing.T) {
	tests := []struct {
		name     string
		manifest string
		want     string
		ok       bool
	}{
		{"pinned", `{"dependencies": {"a": "1.0.0", "temml": "0.14.0"}, "devDependencies": {"b": "2.0.0"}}`, "0.14.0", true},
		{"missing", `{"dependencies": {"a": "1.0.0"}}`, "", false},
		{"only a dev dependency", `{"devDependencies": {"temml": "0.14.0"}}`, "", false},
		{"empty", `{"dependencies": {"temml": ""}}`, "", false},
		{"not JSON", `dependencies: temml`, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := temmlgen.Pinned([]byte(tt.manifest))
			if tt.ok {
				if err != nil || got != tt.want {
					t.Errorf("Pinned = %q, %v, want %q, nil", got, err, tt.want)
				}
				return
			}
			if err == nil {
				t.Errorf("Pinned = %q, nil, want an error", got)
			}
		})
	}
}
