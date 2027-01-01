// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package site_test

import (
	"errors"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/site"
)

// TestMembersOnlyRefusedWhileFederating: members-only reading and
// federation do not go together, in either mode, and the refusal joins
// the mode's own.
func TestMembersOnlyRefusedWhileFederating(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name       string
		s          site.Settings
		m          site.Mode
		federating site.Switch
		want       []error
	}{
		{
			"members-only, federating, multi",
			site.Settings{MembersOnly: site.On},
			site.ModeMulti, site.On,
			[]error{site.ErrMembersOnlyFederates},
		},
		{
			"members-only, federating, single",
			site.Settings{MembersOnly: site.On},
			site.ModeSingle, site.On,
			[]error{site.ErrMembersOnlyFederates},
		},
		{"members-only, not federating", site.Settings{MembersOnly: site.On}, site.ModeMulti, site.Off, nil},
		{"open, federating", site.Settings{}, site.ModeMulti, site.On, nil},
		{
			"joined with the mode's",
			site.Settings{MembersOnly: site.On, Reader: site.On},
			site.ModeSingle, site.On,
			[]error{site.ErrMembersOnlyFederates, site.ErrSingleHasNoReader},
		},
	} {
		err := tc.s.CheckWith(tc.m, tc.federating)
		if tc.want == nil && err != nil {
			t.Errorf("%s: CheckWith = %v, want nil", tc.name, err)
		}
		for _, w := range tc.want {
			if !errors.Is(err, w) {
				t.Errorf("%s: CheckWith = %v, want %v", tc.name, err, w)
			}
		}
	}
	if err := (site.Settings{MembersOnly: site.On}).Check(site.ModeMulti); err != nil {
		t.Errorf("Check = %v, want nil: it asks with federation off", err)
	}
}
