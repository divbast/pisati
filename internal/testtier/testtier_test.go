// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package testtier_test

import (
	"testing"

	"github.com/pisati-platform/pisati/internal/testtier"
)

// recorder is a testing.TB that records the skips it is asked for. The
// embedded interface is nil: Slow may call only Helper and Skip.
type recorder struct {
	testing.TB
	skips []string
}

func (r *recorder) Helper() {}

func (r *recorder) Skip(args ...any) {
	for _, a := range args {
		if s, ok := a.(string); ok {
			r.skips = append(r.skips, s)
		}
	}
}

// TestSlowFollowsTheShortFlag checks that Slow skips exactly when go test
// runs under -short, and says how to run the test.
func TestSlowFollowsTheShortFlag(t *testing.T) {
	r := &recorder{}
	testtier.Slow(r)
	if testing.Short() {
		if len(r.skips) != 1 || r.skips[0] != "a slow test: \"just slow\" runs it" {
			t.Errorf("under -short, Slow skipped with %q, want one skip saying how to run the test", r.skips)
		}
		return
	}
	if len(r.skips) != 0 {
		t.Errorf("without -short, Slow skipped with %q, want no skip", r.skips)
	}
}
