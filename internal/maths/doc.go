// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package maths finds maths in Markdown and holds Temml, the library
// that turns TeX into MathML, with the stylesheet, fonts and image a page
// showing its MathML loads.
//
// [NewParser] is a goldmark extension that reads maths with Pandoc's
// tex_math_dollars rules: $…$ is inline maths, and $$…$$ and a fenced
// code block whose info string is exactly "math" are display maths. Each
// becomes a node that reports its TeX, as written, through MathTeX, and
// whether it is display maths through MathDisplay. The package imports
// nothing of the program that uses it.
package maths
