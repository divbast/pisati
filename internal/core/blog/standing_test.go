// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package blog_test

import (
	"testing"

	"github.com/pisati-platform/pisati/internal/core/blog"
)

// TestStandingRoundTrip: each standing reads back from its spelling, and
// nothing else, the zero Standing's "" among them, reads as one.
func TestStandingRoundTrip(t *testing.T) {
	want := map[blog.Standing]string{
		blog.StandingNormal:    "normal",
		blog.StandingHidden:    "hidden",
		blog.StandingSuspended: "suspended",
	}
	for s, spelt := range want {
		if s.String() != spelt {
			t.Errorf("%d spells %q, want %q", s, s.String(), spelt)
		}
		if got, ok := blog.ParseStanding(spelt); !ok || got != s {
			t.Errorf("ParseStanding(%q) = %v, %t; want %v", spelt, got, ok, s)
		}
	}
	for _, s := range []string{"", "Normal", "banned", "hidden "} {
		if got, ok := blog.ParseStanding(s); ok {
			t.Errorf("ParseStanding(%q) = %v, want none", s, got)
		}
	}
	if s := blog.Standing(0).String(); s != "" {
		t.Errorf("the zero Standing spells %q, want \"\"", s)
	}
}

// TestOnlySuspendedIsNotWritable: a hidden blog's writer keeps writing;
// a suspended blog can't be changed; a standing that is none of the
// constants is never writable.
func TestOnlySuspendedIsNotWritable(t *testing.T) {
	for s, want := range map[blog.Standing]bool{
		blog.StandingNormal:    true,
		blog.StandingHidden:    true,
		blog.StandingSuspended: false,
		blog.Standing(0):       false,
		blog.Standing(4):       false,
	} {
		if got := s.Writable(); got != want {
			t.Errorf("Standing(%d).Writable() = %t, want %t", s, got, want)
		}
	}
}

// TestOnlyNormalAndHiddenReachOthers: a normal or hidden blog federates,
// sends newsletters and publishes; a suspended one does not, and a
// standing that is none of the constants never does.
func TestOnlyNormalAndHiddenReachOthers(t *testing.T) {
	for s, want := range map[blog.Standing]bool{
		blog.StandingNormal:    true,
		blog.StandingHidden:    true,
		blog.StandingSuspended: false,
		blog.Standing(0):       false,
		blog.Standing(4):       false,
	} {
		if got := s.Reaches(); got != want {
			t.Errorf("Standing(%d).Reaches() = %t, want %t", s, got, want)
		}
	}
}
