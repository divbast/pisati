// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import "context"

// SetAfterRow has each rerender try of r run f each time it has drawn a
// row, before it stores its batch, for the tests of a change made, or
// time passing, between.
func SetAfterRow(r *Renderer, f func(context.Context)) {
	r.afterRow = f
}
