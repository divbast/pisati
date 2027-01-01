// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mail

import (
	"time"

	"github.com/pisati-platform/pisati/internal/core/closed"
)

// Window is a limit on how many messages of one purpose go to one
// address or account in a span of time, counted by the keyed hash of the
// address, account or name typed. Every request of that purpose counts
// against it, and one past the limit gets the same answer as any other,
// with no message. The zero Window is unspecified: String spells it "",
// ParseWindow never returns it, and it has no limit.
type Window uint8

// The windows.
const (
	// WindowSubscribe is subscription confirmations to one address,
	// whatever the blog.
	WindowSubscribe Window = iota + 1
	// WindowReset is reset links to one account.
	WindowReset
	// WindowTaken is notices to one address that another account tried
	// to add it.
	WindowTaken
	// WindowChange is confirmations of a new address for one account.
	WindowChange
	// WindowTest is test sends of a newsletter by one account.
	WindowTest
	// WindowReplyTo is confirmations of a blog's reply-to address to one
	// address.
	WindowReplyTo
)

// String returns w as the database spells it, as in reply-to; "" for the
// zero Window and for any value that is not one of the constants.
func (w Window) String() string {
	switch w {
	case WindowSubscribe:
		return "subscribe"
	case WindowReset:
		return "reset"
	case WindowTaken:
		return "taken"
	case WindowChange:
		return "change"
	case WindowTest:
		return "test"
	case WindowReplyTo:
		return "reply-to"
	}
	return ""
}

// ParseWindow returns the Window that String spells as s and true, or the
// zero Window and false for any other s, "" included.
func ParseWindow(s string) (Window, bool) {
	return closed.Parse(s, WindowSubscribe)
}

// Limit returns how many messages w lets through in how long: most in
// each span, counted from the first of them. It returns 0 and 0 for the
// zero Window and any value that is not one of the constants.
func (w Window) Limit() (most int, span time.Duration) {
	switch w {
	case WindowSubscribe, WindowTaken, WindowReplyTo:
		return 1, 24 * time.Hour
	case WindowReset:
		return 1, 15 * time.Minute
	case WindowChange:
		return 5, 24 * time.Hour
	case WindowTest:
		return 5, time.Hour
	}
	return 0, 0
}
