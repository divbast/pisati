// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package blog

import "github.com/pisati-platform/pisati/internal/core/closed"

// Standing is what the site's admins decided of a blog: normal, hidden
// or suspended. Only an admin changes it, apart from the writer's
// Visibility, so that lifting it puts the blog back as it was. The zero
// Standing is unspecified: String spells it "", and ParseStanding never
// returns it.
type Standing uint8

// The standings.
const (
	// StandingNormal is a blog no admin has acted on.
	StandingNormal Standing = iota + 1
	// StandingHidden is left out of the site's lists and search engines;
	// its address, feeds and followers keep working.
	StandingHidden
	// StandingSuspended answers as a blog that does not exist, sends
	// nothing, and can't be changed by its writer.
	StandingSuspended
)

// String returns s as the database spells it, as in hidden; "" for the
// zero Standing and for any value that is not one of the constants.
func (s Standing) String() string {
	switch s {
	case StandingNormal:
		return "normal"
	case StandingHidden:
		return "hidden"
	case StandingSuspended:
		return "suspended"
	}
	return ""
}

// ParseStanding returns the Standing that String spells as s and true, or
// the zero Standing and false for any other s, "" included.
func ParseStanding(s string) (Standing, bool) {
	return closed.Parse(s, StandingNormal)
}

// Writable reports whether the writer may change a blog of standing s:
// false for StandingSuspended, and for the zero Standing and any value
// that is not one of the constants, so a standing never read is never
// taken as writable.
func (s Standing) Writable() bool {
	switch s {
	case StandingNormal, StandingHidden:
		return true
	case StandingSuspended:
	}
	return false
}

// Reaches reports whether a blog of standing s reaches others: federates,
// sends newsletters and publishes its scheduled posts. It is true for
// StandingNormal and StandingHidden; false for StandingSuspended, and for
// the zero Standing and any value that is not one of the constants, so a
// standing never read never reaches anyone.
func (s Standing) Reaches() bool {
	switch s {
	case StandingNormal, StandingHidden:
		return true
	case StandingSuspended:
	}
	return false
}
