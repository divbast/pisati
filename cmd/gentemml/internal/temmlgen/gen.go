// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package temmlgen copies Temml's files from the temml package pnpm
// installs into internal/maths, where go:embed compiles them into the
// binary. cmd/gentemml runs it.
//
// It copies the script, the script font and the \cancelto arrow byte for
// byte. It copies the Latin Modern stylesheet with exactly two edits, each
// of whose text must be found exactly once, so that a new release that
// changes either is stopped here for a person to look at, rather than
// edited by a guess. It refuses a package whose version is not the one
// package.json pins, and writes nothing unless every file is ready.
package temmlgen

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"strings"
)

// EditError reports an edit to Temml's stylesheet whose text was found
// some number of times other than once.
type EditError struct {
	// Edit names the edit, as "the math.tml-display rule".
	Edit string
	// Found is how many times its text was found.
	Found int
}

func (e *EditError) Error() string {
	return fmt.Sprintf("Temml-Latin-Modern.css: %s: its text is found %d times, want once", e.Edit, e.Found)
}

// MissingError reports a file of the temml package that is not there,
// as when just setup has not installed the package. It is an
// fs.ErrNotExist.
type MissingError struct {
	// Path is the file's path from the repository's root.
	Path string
}

func (e *MissingError) Error() string {
	return e.Path + " is missing. Run just setup, which installs the front end's packages, then run just generate again."
}

// Unwrap returns fs.ErrNotExist, so errors.Is finds it.
func (e *MissingError) Unwrap() error {
	return fs.ErrNotExist
}

// VersionError reports an installed temml package whose version is not
// the one package.json pins.
type VersionError struct {
	// Pinned is the version package.json pins.
	Pinned string
	// Found is the version of the installed package.
	Found string
}

func (e *VersionError) Error() string {
	return fmt.Sprintf("temml %s is installed, but package.json pins %s: run pnpm install", e.Found, e.Pinned)
}

// The display rule's text in Temml's stylesheets, with its comment.
// MathML Core's own stylesheet already shows a math element whose
// display is "block" as block maths, and this rule would replace that
// with a plain block.
const displayRule = `/* display: block is necessary in Firefox and Safari.
 * Not in Chromium, which recognizes display: "block math" written inline. */
 math.tml-display {
  display: block;
  width: 100%;
}

`

// The \cancelto arrow's mask in Temml's stylesheets, inlined as a data:
// URL, which Pisati's content policy refuses: it is served as
// cancelto.svg, a file of its own, instead.
const (
	maskURL = `url("data:image/svg+xml,<svg xmlns='http://www.w3.org/2000/svg'><defs><marker id='a' markerHeight='5' markerUnits='strokeWidth' markerWidth='7' orient='auto' refX='7' refY='2.5'><path fill='black' d='m0 0 7 2.5L0 5z'/></marker></defs><line x2='100%25' y1='100%25' stroke='black' stroke-width='.06em' marker-end='url(%23a)' vector-effect='non-scaling-stroke'/></svg>")`
	mask    = "  -webkit-mask-image: " + maskURL + ";\n          mask-image: " + maskURL + ";\n"
	newMask = "  -webkit-mask-image: url(\"cancelto.svg\");\n          mask-image: url(\"cancelto.svg\");\n"
)

// edit is one change to the stylesheet: old, found exactly once, becomes
// replacement.
type edit struct {
	name        string
	old         string
	replacement string
}

func edits() []edit {
	return []edit{
		{name: "the math.tml-display rule", old: displayRule, replacement: ""},
		{name: "the .tml-cancelto mask", old: mask, replacement: newMask},
	}
}

// copied is one file Generate writes: from, a path in the package, to
// to, a path under the repository's root, through change.
type copied struct {
	from   string
	to     string
	change func(string) (string, error)
}

func files() []copied {
	return []copied{
		{from: "dist/temml.cjs", to: "internal/maths/temml.cjs"},
		{from: "dist/Temml-Latin-Modern.css", to: "internal/maths/assets/temml.css", change: editCSS},
		{from: "dist/Temml.woff2", to: "internal/maths/assets/Temml.woff2"},
		{from: "src/canceltoArrow.svg", to: "internal/maths/assets/cancelto.svg"},
	}
}

// editCSS applies the edits to css, or returns an EditError for the first
// whose text is not found exactly once.
func editCSS(css string) (string, error) {
	for _, e := range edits() {
		if n := strings.Count(css, e.old); n != 1 {
			return "", &EditError{Edit: e.name, Found: n}
		}
		css = strings.Replace(css, e.old, e.replacement, 1)
	}
	return css, nil
}

// Pinned returns the version of temml that manifest, the repository's
// package.json, pins in its dependencies, or an error when it pins none.
func Pinned(manifest []byte) (string, error) {
	var m struct {
		Dependencies map[string]string `json:"dependencies"`
	}
	if err := json.Unmarshal(manifest, &m); err != nil {
		return "", fmt.Errorf("package.json: %w", err)
	}
	v := m.Dependencies["temml"]
	if v == "" {
		return "", errors.New("package.json: no version of temml in dependencies")
	}
	return v, nil
}

// Package is the installed temml package: Files, its files, read from
// Dir, the directory pnpm installs it in, from the repository's root.
type Package struct {
	Dir   string
	Files fs.FS
}

// Generate reads Temml's files from pkg, the temml package, and writes
// them under out, the repository's root, when pkg's version is pinned.
// It returns a *VersionError for another version, an *EditError for a
// stylesheet either edit does not fit, a *MissingError for a file that
// is not there, and writes nothing then. A new
// file is made readable by its owner alone; an existing one keeps its
// mode.
func Generate(ctx context.Context, pkg Package, pinned string, out *os.Root) error {
	manifest, err := readFile(ctx, pkg, "package.json")
	if err != nil {
		return err
	}
	var meta struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(manifest, &meta); err != nil {
		return fmt.Errorf("temml's package.json: %w", err)
	}
	if meta.Version != pinned {
		return &VersionError{Pinned: pinned, Found: meta.Version}
	}

	todo := files()
	data := make([][]byte, len(todo))
	for i, f := range todo {
		b, err := readFile(ctx, pkg, f.from)
		if err != nil {
			return err
		}
		if f.change != nil {
			s, err := f.change(string(b))
			if err != nil {
				return err
			}
			b = []byte(s)
		}
		data[i] = b
	}
	for i, f := range todo {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := out.MkdirAll(path.Dir(f.to), 0o750); err != nil {
			return err
		}
		if err := out.WriteFile(f.to, data[i], 0o600); err != nil {
			return err
		}
	}
	return nil
}

func readFile(ctx context.Context, pkg Package, name string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data, err := fs.ReadFile(pkg.Files, name)
	if err == nil {
		return data, nil
	}
	// The error names the file within the package alone, so it is named
	// again from the repository's root, which is where the operator is.
	full := path.Join(pkg.Dir, name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, &MissingError{Path: full}
	}
	if pathErr, ok := errors.AsType[*fs.PathError](err); ok {
		err = pathErr.Err
	}
	return nil, fmt.Errorf("%s could not be read: %w", full, err)
}
