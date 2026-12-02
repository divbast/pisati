// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"runtime/debug"
	"testing"
)

// buildWith returns build information whose dependencies are every
// render module at the version v, beside a module renders do not use.
func buildWith(v string) *debug.BuildInfo {
	info := &debug.BuildInfo{}
	for _, path := range renderModules() {
		info.Deps = append(info.Deps, &debug.Module{Path: path, Version: v})
	}
	info.Deps = append(info.Deps, &debug.Module{Path: "example.org/unrelated", Version: v})
	return info
}

// TestRenderFingerprint: the fingerprint changes with the version of each
// module renders depend on, golang.org/x/text's among them, with a
// replacement of one, with the Go toolchain, whose Unicode tables slugs
// and links read, and with Temml's source, and with nothing else.
func TestRenderFingerprint(t *testing.T) {
	const temml = "temml's source"
	base := renderFingerprint(buildWith("v1.0.0"), temml)
	if base.String() == "" {
		t.Fatal("the fingerprint is empty")
	}
	if again := renderFingerprint(buildWith("v1.0.0"), temml); again != base {
		t.Fatalf("the same build gives %q, then %q", base, again)
	}
	for i, path := range renderModules() {
		info := buildWith("v1.0.0")
		info.Deps[i].Version = "v1.0.1"
		if renderFingerprint(info, temml) == base {
			t.Errorf("a new version of %s leaves the fingerprint as it was", path)
		}
		info = buildWith("v1.0.0")
		info.Deps[i].Replace = &debug.Module{Path: "example.org/fork", Version: "v1.0.0"}
		if renderFingerprint(info, temml) == base {
			t.Errorf("a replacement of %s leaves the fingerprint as it was", path)
		}
	}
	if renderFingerprint(buildWith("v1.0.0"), temml+" changed") == base {
		t.Error("another Temml leaves the fingerprint as it was")
	}
	other := buildWith("v1.0.0")
	other.Deps[len(other.Deps)-1].Version = "v9.9.9"
	if renderFingerprint(other, temml) != base {
		t.Error("a module renders do not use changes the fingerprint")
	}
	for _, path := range []string{"golang.org/x/text"} {
		before, after := buildWith("v1.0.0"), buildWith("v1.0.0")
		before.Deps = append(before.Deps, &debug.Module{Path: path, Version: "v1.0.0"})
		after.Deps = append(after.Deps, &debug.Module{Path: path, Version: "v1.0.1"})
		if renderFingerprint(before, temml) == renderFingerprint(after, temml) {
			t.Errorf("a new version of %s leaves the fingerprint as it was", path)
		}
	}
	before, after := buildWith("v1.0.0"), buildWith("v1.0.0")
	before.GoVersion, after.GoVersion = "go1.26.0", "go1.26.1"
	if renderFingerprint(before, temml) == renderFingerprint(after, temml) {
		t.Error("another Go toolchain leaves the fingerprint as it was")
	}
	if renderFingerprint(nil, temml) == base {
		t.Error("a build with no information has the same fingerprint as one with every module")
	}
}

// TestRenderModulesNamed: the modules the fingerprint reads are the ones
// this build has, so a module renamed in go.mod is not silently left out.
func TestRenderModulesNamed(t *testing.T) {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		t.Fatal("this test binary has no build information")
	}
	have := map[string]bool{}
	for _, d := range info.Deps {
		have[d.Path] = true
	}
	for _, path := range renderModules() {
		if !have[path] {
			t.Errorf("the render module %s is not among this build's dependencies", path)
		}
	}
}
