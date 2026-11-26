// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package throttle slows down the guessing of a secret, such as a
// password, by making each attempt after a run of failures wait, without
// ever refusing anyone for good: growing waits, never a lockout, as
// OWASP's "Blocking Brute Force Attacks" describes.
//
// A Policy says how long an attempt waits after the Failures before it:
// a few free, then a wait that doubles with each further failure, up to
// a cap, and forgotten once enough time has passed since the last. The
// wait is answered at once, as a time to try again after; nothing here
// ever sleeps. Every time the package works with comes in as an
// argument: it never reads a clock.
//
// The package imports the standard library alone, so that it can be used
// by any program.
package throttle
