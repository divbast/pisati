// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package federation holds Pisati's rules for federating over ActivityPub,
// as pure functions that take values and return decisions: the settings
// and the Mode that say whom the site talks to, the Domains on the block
// and allow lists and what they admit, which blogs federate, and every
// address the site gives to ActivityPub, with the readers that take them
// apart again. It does no I/O and keeps no clock: callers pass the time.
package federation
