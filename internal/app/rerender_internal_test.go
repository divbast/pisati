// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import "context"

// SetAfterRender has each rerender try of r run f after it has drawn its
// batch and before it stores it, for the tests of a change made between.
func SetAfterRender(r *Renderer, f func(context.Context)) {
	r.afterRender = f
}
