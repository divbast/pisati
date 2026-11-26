// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package throttle slows down the guessing of a secret, such as a
// password, by making each attempt after a run of failures wait, without
// ever refusing anyone for good: growing waits, never a lockout, as
// OWASP's "Blocking Brute Force Attacks" describes, with its device
// cookies.
//
// A subject is what attempts are made against, whatever the caller counts
// failures for; a device is where an attempt comes from, as the caller
// recognises it, such as a browser holding a cookie the caller gave it
// when an attempt from it succeeded. A Policy says how long an attempt
// waits after the Failures before it: a few free, then a wait that
// doubles with each further failure, up to a cap, and forgotten once
// enough time has passed since the last.
//
// A Throttle judges each attempt by one counter: the device's own, when
// the device has succeeded for the subject before, and the subject's
// otherwise. So failures from elsewhere never slow a device the subject
// has used, and a success resets only the counter that judged it. The
// caller keeps the counters, behind Counters, which it implements on its
// own storage. A Table keeps subjects in memory, with a bounded size, for
// those the caller keeps no record of, so that they wait as the others
// do.
//
// Nothing here ever sleeps: a refused attempt is answered at once, with
// how long it has to wait. Every time the package works with comes in as
// an argument: it never reads a clock.
//
// The package imports the standard library alone, so that it can be used
// by any program.
package throttle
