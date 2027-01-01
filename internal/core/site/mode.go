// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package site

import "github.com/pisati-platform/pisati/internal/core/closed"

// Mode is how many accounts and blogs the site serves. The zero Mode is
// ModeMulti, the default; String spells each as the setting site.mode
// does, and ParseMode reads that spelling back.
type Mode uint8

// The site's modes.
const (
	// ModeMulti is the default: many accounts, each with its blogs, under
	// /<blog name>/.
	ModeMulti Mode = iota
	// ModeSingle serves one account's one blog at the site's root, with no
	// reader, no Chorus and no sign-up.
	ModeSingle
)

// String returns m as site.mode spells it, as in single; "" for any
// value that is not one of the constants.
func (m Mode) String() string {
	switch m {
	case ModeMulti:
		return "multi"
	case ModeSingle:
		return "single"
	}
	return ""
}

// ParseMode returns the Mode that String spells as s and true, or the
// zero Mode and false for any other s, "" included.
func ParseMode(s string) (Mode, bool) {
	return closed.Parse(s, ModeMulti)
}

// Switch is a site feature that is on or off. The zero Switch is Off.
type Switch uint8

// The two states of a Switch.
const (
	// Off is the default.
	Off Switch = iota
	// On turns the feature on.
	On
)

// String returns s as the CLI spells it, on or off; "" for any value that
// is not one of the constants.
func (s Switch) String() string {
	switch s {
	case Off:
		return "off"
	case On:
		return "on"
	}
	return ""
}

// ParseSwitch returns the Switch that String spells as s and true, or the
// zero Switch and false for any other s, "" included.
func ParseSwitch(s string) (Switch, bool) {
	return closed.Parse(s, Off)
}
