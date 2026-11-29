// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package closed reads closed sets of plain values back from their
// spellings: the defined types whose constants run on from a first one,
// each spelt by String, as the database holds them.
package closed

// Set is a closed set of plain values whose constants are consecutive
// from the first, and whose String spells each of them, and "" for every
// value past the last.
type Set interface {
	~uint8
	String() string
}

// Parse returns the constant of T, counting from first, that String
// spells as s, and true; or the zero T and false when none does.
func Parse[T Set](s string, first T) (T, bool) {
	// The constants are consecutive and String spells each, so the first
	// value it does not spell is past the last, however many are added.
	for v := first; v.String() != ""; v++ {
		if v.String() == s {
			return v, true
		}
	}
	var none T
	return none, false
}
