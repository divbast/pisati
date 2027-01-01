// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package blog_test

import (
	"errors"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/core/blog"
)

func TestNewTimeZone(t *testing.T) {
	// The shell loads a zone; the test makes one of the same name, which
	// is all the core can see of it.
	z, err := blog.NewTimeZone("Europe/Zagreb", time.FixedZone("Europe/Zagreb", 3600))
	if err != nil || z.Name() != "Europe/Zagreb" {
		t.Errorf("NewTimeZone(Europe/Zagreb) = %q, %v; want that zone", z.Name(), err)
	}
	for _, c := range []struct {
		name string
		loc  *time.Location
	}{
		{name: "Europe/Paris", loc: time.FixedZone("Europe/Zagreb", 3600)},
		{name: "europe/zagreb", loc: time.FixedZone("Europe/Zagreb", 3600)},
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
	if zero.Name() != "UTC" {
		t.Errorf("the zero TimeZone = %q, want UTC", zero.Name())
	}
}

// TestTimeZoneOneValuePerZone: a zone has one value, however often the
// shell loads it, so settings that name the same zone compare equal; and
// UTC is the zero TimeZone.
func TestTimeZoneOneValuePerZone(t *testing.T) {
	utc, err := blog.NewTimeZone("UTC", time.UTC)
	if err != nil || utc != (blog.TimeZone{}) {
		t.Errorf("NewTimeZone(UTC) = %q, %v; want the zero TimeZone", utc.Name(), err)
	}
	one, err := blog.NewTimeZone("Europe/Zagreb", time.FixedZone("Europe/Zagreb", 3600))
	if err != nil {
		t.Fatal(err)
	}
	two, err := blog.NewTimeZone("Europe/Zagreb", time.FixedZone("Europe/Zagreb", 3600))
	if err != nil {
		t.Fatal(err)
	}
	if one != two {
		t.Error("two loads of Europe/Zagreb are two TimeZones")
	}
	other, err := blog.NewTimeZone("Europe/Paris", time.FixedZone("Europe/Paris", 3600))
	if err != nil {
		t.Fatal(err)
	}
	if one == other || one == utc {
		t.Error("two zones are one TimeZone")
	}
}
