// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// The race detector slows every comparison many times over, so this
// check of wall time runs only without it.

//go:build !race

package app_test

import (
	"strings"
	"testing"
	"time"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/testtier"
)

// TestCompareWallTime: two texts of 256 KiB with no line in common, in
// paragraphs or as one paragraph each, compare on the wall clock well
// within 2 s, and the comparison holds each text whole. It is skipped
// with -short.
func TestCompareWallTime(t *testing.T) {
	testtier.Slow(t)
	const size = 256 << 10
	x, y := bigText("x", size), bigText("y", size)
	for name, texts := range map[string][2]string{
		"in paragraphs":      {x, y},
		"one paragraph each": {strings.ReplaceAll(x, "\n", " "), strings.ReplaceAll(y, "\n", " ")},
	} {
		start := time.Now()
		c := app.Compare(texts[0], texts[1], time.Now)
		if took := time.Since(start); took >= 2*time.Second {
			t.Errorf("%s: the comparison took %v, want under 2s", name, took)
		}
		wantSides(t, name, c, texts[0], texts[1])
	}
}
