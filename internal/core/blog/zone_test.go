// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package blog_test

import (
	"errors"
	"testing"
	"time"

	"github.com/divbast/pisati/internal/core/blog"
)

func TestNewTimeZone(t *testing.T) {
	// The shell loads a zone; the test makes one of the same name, which
	// is all the core can see of it.
	zagreb := time.FixedZone("Europe/Zagreb", 3600)
	z, err := blog.NewTimeZone("Europe/Zagreb", zagreb)
	if err != nil || z.Name() != "Europe/Zagreb" || z.Location() != zagreb {
		t.Errorf("NewTimeZone(Europe/Zagreb) = %q, %v; want that zone", z.Name(), err)
	}
	if z, err := blog.NewTimeZone("UTC", time.UTC); err != nil || z.Name() != "UTC" || z.Location() != time.UTC {
		t.Errorf("NewTimeZone(UTC) = %q, %v; want UTC", z.Name(), err)
	}
	for _, c := range []struct {
		name string
		loc  *time.Location
	}{
		{name: "Europe/Paris", loc: zagreb},
		{name: "europe/zagreb", loc: zagreb},
		{name: "Europe/Zagreb", loc: nil},
		{name: "", loc: time.UTC},
		{name: "Local", loc: time.Local},
		{name: "Local", loc: time.FixedZone("Local", 0)},
	} {
		z, err := blog.NewTimeZone(c.name, c.loc)
		if !errors.Is(err, blog.ErrZoneUnknown) || z != (blog.TimeZone{}) {
			t.Errorf("NewTimeZone(%q, %v) = %q, %v; want the zero zone and ErrZoneUnknown", c.name, c.loc, z.Name(), err)
		}
	}
	var zero blog.TimeZone
	if zero.Name() != "UTC" || zero.Location() != time.UTC {
		t.Errorf("the zero TimeZone = %q, %v; want UTC", zero.Name(), zero.Location())
	}
}
