// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package gopherview

// SetOnLayout has h run f each time it lays a post out as text, for the
// tests that count layouts.
func SetOnLayout(h *Handler, f func()) {
	h.onLayout = f
}

// FillSearches takes every slot h has for searches at once, as searches
// running would, until the function it returns gives them back.
func FillSearches(h *Handler) (release func()) {
	for range cap(h.searches) {
		h.searches <- struct{}{}
	}
	return func() {
		for range cap(h.searches) {
			<-h.searches
		}
	}
}
