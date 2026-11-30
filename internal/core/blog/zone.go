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

// utcName is the name of the zone the zero TimeZone stands for.
const utcName = "UTC"

// TimeZone is the zone a blog's dates are written and read in, held by
// its IANA name. The core never loads one: the shell loads it by name,
// shows NewTimeZone what it loaded, and loads it again by Name where it
// needs the *time.Location. A zone has one value, however often it is
// loaded, so two TimeZones name the same zone exactly when they are ==,
// and Settings that name the same zone compare equal. The zero TimeZone
// is UTC, the default, and the one value for it.
type TimeZone struct {
	// name is the zone's IANA name, or "" for UTC.
	name string
}

// NewTimeZone returns the zone named name, which the shell loaded as loc.
// It returns ErrZoneUnknown unless loc is not nil and is named name, so
// that the name kept is one the shell could load; and for Local, the
// zone of the machine Pisati runs on, which no blog's dates should hang
// on. It returns the zero TimeZone for UTC.
func NewTimeZone(name string, loc *time.Location) (TimeZone, error) {
	if loc == nil || loc.String() != name || name == "Local" {
		return TimeZone{}, ErrZoneUnknown
	}
	if name == utcName {
		return TimeZone{}, nil
	}
	return TimeZone{name: name}, nil
}

// Name returns the zone's IANA name, as in Europe/Zagreb, for the shell
// to load; UTC for the zero TimeZone.
func (z TimeZone) Name() string {
	if z.name == "" {
		return utcName
	}
	return z.name
}
