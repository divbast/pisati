// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package apitoken_test

import (
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/core/apitoken"
)

// TestLife: each life offered is spelt as its days, reads back, ends
// that many days on, and none is longer than LongestLife.
func TestLife(t *testing.T) {
	from := time.Date(2026, 12, 18, 9, 30, 0, 0, time.UTC)
	for _, tc := range []struct {
		l    apitoken.Life
		word string
		days int
	}{
		{apitoken.Life30Days, "30", 30},
		{apitoken.Life90Days, "90", 90},
		{apitoken.Life1Year, "365", 365},
	} {
		if got := tc.l.String(); got != tc.word {
			t.Errorf("Life(%d).String() = %q, want %q", tc.l, got, tc.word)
		}
		if got, ok := apitoken.ParseLife(tc.word); !ok || got != tc.l {
			t.Errorf("ParseLife(%q) = %d, %t; want %d", tc.word, got, ok, tc.l)
		}
		end := tc.l.End(from)
		if want := from.Add(time.Duration(tc.days) * 24 * time.Hour); !end.Equal(want) {
			t.Errorf("Life %s ends %v, want %v", tc.word, end, want)
		}
		if end.Sub(from) > apitoken.LongestLife {
			t.Errorf("Life %s is longer than LongestLife", tc.word)
		}
	}
	for _, w := range []string{"", "7", "366", "1 year"} {
		if got, ok := apitoken.ParseLife(w); ok {
			t.Errorf("ParseLife(%q) = %d, true; want false", w, got)
		}
	}
}
