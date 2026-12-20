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
// that may take an app.Caller or an app.TokenCaller: the use cases the
// API shares with the website, and the token's own Info and Used, which
// read and mark the token that called.
var takesACaller = []string{
	"Blogs.Get",
	"Blogs.ListFor",
	"Posts.Create",
	"Posts.Delete",
	"Posts.Get",
	"Posts.GetAfter",
	"Posts.IDAt",
	"Posts.ListFor",
	"Posts.Save",
	"Tokens.Info",
	"Tokens.Used",
}

// TestOnlyTheseTakeACaller: no exported function or method of package
// app takes an app.Caller but those in takesACaller, so a token reaches
// no other use case: neither as a Caller nor a TokenCaller, nor in a
// slice, a variadic parameter, a pointer, an array, a map, a struct that
// holds one, or an empty interface.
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
	callers := []types.Type{pkg.Scope().Lookup("Caller").Type(), pkg.Scope().Lookup("TokenCaller").Type()}
	takes := func(sig *types.Signature) bool {
		for v := range sig.Params().Variables() {
			if holdsCaller(v.Type(), callers, map[types.Type]bool{}) {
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

// holdsCaller reports whether a value of type t can carry one of callers:
// it is one, or a slice, an array, a pointer or a map of one, or a struct
// with a field that holds one, or an empty interface, which holds
// anything. seen stops a struct that holds itself.
func holdsCaller(t types.Type, callers []types.Type, seen map[types.Type]bool) bool {
	if slices.ContainsFunc(callers, func(c types.Type) bool { return types.Identical(t, c) }) {
		return true
	}
	if seen[t] {
		return false
	}
	seen[t] = true
	switch u := t.Underlying().(type) {
	case *types.Slice:
		return holdsCaller(u.Elem(), callers, seen)
	case *types.Array:
		return holdsCaller(u.Elem(), callers, seen)
	case *types.Pointer:
		return holdsCaller(u.Elem(), callers, seen)
	case *types.Map:
		return holdsCaller(u.Key(), callers, seen) || holdsCaller(u.Elem(), callers, seen)
	case *types.Interface:
		return u.Empty()
	case *types.Struct:
		for f := range u.Fields() {
			if holdsCaller(f.Type(), callers, seen) {
				return true
			}
		}
	}
	return false
}

// emptyImports imports each package as an empty one.
type emptyImports struct{}

func (emptyImports) Import(path string) (*types.Package, error) {
	p := types.NewPackage(path, filepath.Base(path))
	p.MarkComplete()
	return p, nil
}
