// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package testtier sorts the tests into two groups. The fast group runs
// under go test -short, on every commit. The slow group, which holds the
// tests that take a second or more and those that run pisati serve whole,
// runs everything, with just slow.
package testtier

import "testing"

// Slow marks a test, or a fuzz target, as one of the slow group: under
// go test -short it skips it, and otherwise it does nothing. It is the
// first statement of the test, so that nothing the test would set up runs
// when it is skipped.
func Slow(tb testing.TB) {
	tb.Helper()
	if testing.Short() {
		tb.Skip("a slow test: \"just slow\" runs it")
	}
}
