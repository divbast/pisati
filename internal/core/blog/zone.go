// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package blog

import (
	"errors"
	"time"
)

// ErrZoneUnknown is a time zone NewTimeZone refuses. It is returned as it
// is, so its message is fixed and never holds the name.
var ErrZoneUnknown = errors.New("the time zone is not one Pisati knows: choose one from the list")

// TimeZone is the zone a blog's dates are written and read in. The core
// never loads one: the shell loads it by name and passes it to
// NewTimeZone. The zero TimeZone is UTC, the default.
type TimeZone struct {
	loc *time.Location
}

// NewTimeZone returns the zone loc, which the shell loaded by name. It
// returns ErrZoneUnknown unless loc is not nil and is named name, so that
// the name stored is the name loaded; and for Local, the zone of the
// machine Pisati runs on, which no blog's dates should hang on.
func NewTimeZone(name string, loc *time.Location) (TimeZone, error) {
	if loc == nil || loc.String() != name || name == "Local" {
		return TimeZone{}, ErrZoneUnknown
	}
	return TimeZone{loc: loc}, nil
}

// Name returns the zone's IANA name, as in Europe/Zagreb; UTC for the
// zero TimeZone.
func (z TimeZone) Name() string {
	return z.Location().String()
}

// Location returns the zone, to read and write times in; time.UTC for
// the zero TimeZone.
func (z TimeZone) Location() *time.Location {
	if z.loc == nil {
		return time.UTC
	}
	return z.loc
}
