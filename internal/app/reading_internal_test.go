// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import "context"

// SetOnDraw has each draw r makes of a stale render run f once the render
// is drawn, before it is stored: for the tests that count draws, and that
// hold one while others ask.
func SetOnDraw(r *Reading, f func(context.Context)) {
	r.onDraw = f
}

// SetOnBlogDraw has each draw r makes of a blog's stale texts run f once
// they are drawn, before they are stored: for the tests that count those
// draws, and that hold one while others ask.
func SetOnBlogDraw(r *Reading, f func()) {
	r.onBlogDraw = f
}
