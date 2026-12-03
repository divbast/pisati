// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package maths finds maths in Markdown and draws it as MathML with
// Temml, and holds the stylesheet, fonts and image a page showing that
// MathML loads.
//
// [NewParser] is a goldmark extension that reads maths with Pandoc's
// tex_math_dollars rules: $…$ is inline maths, and $$…$$ and a fenced
// code block whose info string is exactly "math" are display maths. Each
// becomes a node that reports its TeX, as written, through MathTeX, and
// whether it is display maths through MathDisplay.
//
// [Engine] draws TeX as MathML: Temml runs in a pool of goja runtimes,
// each call bounded in size, time and depth; an output pass turns
// Temml's inline styles into MathML attributes and classes; and [Check]
// admits only an allow-list of MathML Core, so what the engine gives is
// safe to place in a page. The package imports nothing of the program
// that uses it.
package maths
