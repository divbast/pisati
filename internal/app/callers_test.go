// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"go/ast"
	"go/build"
	"go/parser"
	gotoken "go/token"
	"go/types"
	"path/filepath"
	"slices"
	"testing"
)

// takesACaller lists the exported functions and methods of package app
// that may take an app.Caller: the use cases the API shares with the
// website.
var takesACaller = []string{
	"Blogs.Get",
	"Posts.Create",
	"Posts.Delete",
	"Posts.Get",
	"Posts.Save",
}

// TestOnlyTheseTakeACaller: no exported function or method of package
// app takes an app.Caller but those in takesACaller, so a token reaches
// no other use case.
func TestOnlyTheseTakeACaller(t *testing.T) {
	t.Parallel()
	bp, err := build.ImportDir(".", 0)
	if err != nil {
		t.Fatal(err)
	}
	fset := gotoken.NewFileSet()
	var files []*ast.File
	for _, name := range bp.GoFiles {
		f, err := parser.ParseFile(fset, filepath.Join(bp.Dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	// Only the package's own Caller matters, so each import is an empty
	// package: what the files name from one stays unresolved, an error
	// the check passes over, and its type is never Caller. Checking the
	// imports themselves, or the bodies, would take seconds.
	conf := types.Config{Importer: emptyImports{}, IgnoreFuncBodies: true, Error: func(error) {}}
	pkg, err := conf.Check(bp.ImportPath, fset, files, nil)
	if pkg == nil || pkg.Scope().Lookup("Caller") == nil {
		t.Fatalf("package app has no Caller: %v", err)
	}
	caller := pkg.Scope().Lookup("Caller")
	takes := func(sig *types.Signature) bool {
		for v := range sig.Params().Variables() {
			if types.Identical(v.Type(), caller.Type()) {
				return true
			}
		}
		return false
	}
	var got []string
	for _, name := range pkg.Scope().Names() {
		switch o := pkg.Scope().Lookup(name).(type) {
		case *types.Func:
			if o.Exported() && takes(o.Signature()) {
				got = append(got, name)
			}
		case *types.TypeName:
			named, ok := o.Type().(*types.Named)
			if !ok || !o.Exported() {
				continue
			}
			for m := range named.Methods() {
				if m.Exported() && takes(m.Signature()) {
					got = append(got, name+"."+m.Name())
				}
			}
		}
	}
	slices.Sort(got)
	if !slices.Equal(got, takesACaller) {
		t.Errorf("these take an app.Caller: %q, want only %q", got, takesACaller)
	}
}

// emptyImports imports each package as an empty one.
type emptyImports struct{}

func (emptyImports) Import(path string) (*types.Package, error) {
	p := types.NewPackage(path, filepath.Base(path))
	p.MarkComplete()
	return p, nil
}
