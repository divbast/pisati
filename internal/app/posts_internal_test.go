// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

// SetAfterRender has each save of p run f once it has drawn its revision,
// before its write transaction begins, for the tests of a change made
// between.
func SetAfterRender(p *Posts, f func()) {
	p.afterRender = f
}
