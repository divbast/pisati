// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package maths holds Temml, the library that turns TeX into MathML,
// and the stylesheet, fonts and image a page showing its MathML loads.
//
// cmd/gentemml copies Temml's files here from the temml package, and
// latinmodernmath.woff2 is Temml's own copy of Latin Modern Math,
// committed with its licence, README and manifest beside it.
package maths

import (
	"embed"
	"io/fs"
)

// assets are the files a page showing maths loads, and no other: the
// font's licence, README and manifest beside them are not served.
//
//go:embed assets/temml.css assets/Temml.woff2 assets/latinmodernmath.woff2 assets/cancelto.svg
var assets embed.FS

//go:embed temml.cjs
var temmlSource string

// Assets returns the files a page showing maths loads, at its root:
// temml.css, the stylesheet, which loads the other three by their names;
// Temml.woff2, the font of \mathscr; latinmodernmath.woff2, the maths
// font; and cancelto.svg, the arrow of \cancelto.
func Assets() fs.FS {
	sub, err := fs.Sub(assets, "assets")
	if err != nil {
		// fs.Sub fails only for an invalid name, and "assets" is valid.
		panic("maths: " + err.Error())
	}
	return sub
}

// TemmlSource returns Temml's script, temml.cjs: the CommonJS build,
// which holds the mhchem, physics and texvc extensions.
func TemmlSource() string {
	return temmlSource
}
