// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package search turns the text a person types in a search box into
// SQLite FTS5 queries that hold none of the typist's syntax, and splits
// the snippets FTS5 gives back into marked and plain parts.
//
// [ParseQuery] reads words, and phrases in double quotes; every term
// must match. [Query.Words] and [Query.Substrings] write each term as an
// FTS5 string, in double quotes, so no operator, column filter, prefix
// or bracket a person types reaches FTS5 as one. [Clean] makes text
// ready to index, with no control character, so an indexed document
// never holds [MarkOpen] or [MarkClose], the marks FTS5's snippet()
// puts around a match. [Segments] splits such a snippet into parts that
// hold no mark, for a page to escape and show.
//
// The limits and weights are constants here, and the store binds them
// into its SQL as parameters, so each number is written once.
package search
