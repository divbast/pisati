// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestZonesFromTheBinary: with ZONEINFO naming an empty directory, a
// zone still loads.
func TestZonesFromTheBinary(t *testing.T) {
	t.Setenv("ZONEINFO", t.TempDir())
	if loc, err := time.LoadLocation("Europe/Zagreb"); err != nil || loc.String() != "Europe/Zagreb" {
		t.Errorf("LoadLocation(Europe/Zagreb) = %v, %v; want the zone", loc, err)
	}
}

// TestBinaryHoldsTimeZones: the binary carries the time zone database,
// time/tzdata, so that a blog's zone loads on a host that has none, as
// the image's runtime may be.
func TestBinaryHoldsTimeZones(t *testing.T) {
	out, err := exec.CommandContext(t.Context(), "go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatalf("go list -deps: %v", err)
	}
	if !slices.Contains(strings.Fields(string(out)), "time/tzdata") {
		t.Error("pisati does not import time/tzdata")
	}
}
