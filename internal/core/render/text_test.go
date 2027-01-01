// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render_test

import (
	"testing"

	"github.com/pisati-platform/pisati/internal/core/render"
)

func TestLimits(t *testing.T) {
	for _, tc := range []struct {
		name      string
		got, want int
	}{
		{"MaxTextBytes", render.MaxTextBytes, 262_144},
		{"MaxSlugRunes", render.MaxSlugRunes, 80},
		{"MaxTags", render.MaxTags, 100},
		{"MaxTagRunes", render.MaxTagRunes, 100},
		{"SummaryRunes", render.SummaryRunes, 200},
		{"DisplayTitleRunes", render.DisplayTitleRunes, 80},
	} {
		if tc.got != tc.want {
			t.Errorf("%s = %d, want %d", tc.name, tc.got, tc.want)
		}
	}
}
