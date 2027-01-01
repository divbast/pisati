// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"runtime/debug"

	"github.com/pisati-platform/pisati/internal/core/render"
	coresite "github.com/pisati-platform/pisati/internal/core/site"
)

// renderModules returns the modules whose code decides what a render
// holds: the Markdown parser, the highlighter, the maths engine's
// JavaScript runtime, the cleaner, the CSS parser, the HTML tokenizer,
// and the Unicode normalisation and case folding that slugs and heading
// IDs use.
func renderModules() []string {
	return []string{
		"github.com/yuin/goldmark/v2",
		"github.com/alecthomas/chroma/v3",
		"github.com/dop251/goja",
		"github.com/microcosm-cc/bluemonday",
		"github.com/tdewolff/parse/v2",
		"golang.org/x/net",
		"golang.org/x/text",
	}
}

// renderFingerprint returns the fingerprint of what this build renders
// with on a site in mode m, from info, its build information, and temml,
// Temml's source: each render module's path and version as built, a
// replacement's too, the Go toolchain that built it, whose Unicode tables
// slugs and links read, the SHA-256 of Temml's source, and base=<m>, as
// in base=single, since the mode says where every blog's links start. A
// module info lacks, or a nil info, counts as a version of its own, so
// such a build never shares a fingerprint with one that names it.
func renderFingerprint(m coresite.Mode, info *debug.BuildInfo, temml string) render.Fingerprint {
	built := map[string]*debug.Module{}
	if info != nil {
		for _, d := range info.Deps {
			built[d.Path] = d
		}
	}
	parts := make([]string, 0, len(renderModules())+3)
	for _, path := range renderModules() {
		d, ok := built[path]
		switch {
		case !ok:
			parts = append(parts, path+" unknown")
		case d.Replace != nil:
			parts = append(parts, path+" "+d.Version+" => "+d.Replace.Path+" "+d.Replace.Version+" "+d.Replace.Sum)
		default:
			parts = append(parts, path+" "+d.Version+" "+d.Sum)
		}
	}
	if info != nil && info.GoVersion != "" {
		parts = append(parts, "go "+info.GoVersion)
	} else {
		parts = append(parts, "go unknown")
	}
	sum := sha256.Sum256([]byte(temml))
	parts = append(parts, "temml "+hex.EncodeToString(sum[:]), "base="+m.String())
	return render.NewFingerprint(parts)
}

// buildFingerprint returns the fingerprint of what this binary renders
// with on a site in mode m, read from its own build information.
func buildFingerprint(m coresite.Mode, temml string) render.Fingerprint {
	info, _ := debug.ReadBuildInfo()
	return renderFingerprint(m, info, temml)
}
