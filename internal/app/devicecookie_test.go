// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
)

// FuzzParseDeviceCookie: a value ParseDeviceCookie takes is 1 to 20
// distinct tokens and spells itself back exactly; one it refuses gives
// the zero DeviceCookie.
func FuzzParseDeviceCookie(f *testing.F) {
	one := strings.Repeat("A", 42) + "E"
	two := strings.Repeat("B", 42) + "A"
	for _, seed := range []string{
		"", one, one + "." + two, one + "." + one, one + ".", "." + one, strings.Repeat(one+".", 21) + one, "x.y",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, value string) {
		d, ok := app.ParseDeviceCookie(value)
		n := len(d.Digests())
		if !ok {
			if n != 0 || d.Value() != "" {
				t.Fatalf("ParseDeviceCookie refused %q but gave %d tokens", value, n)
			}
			return
		}
		if n < 1 || n > app.DeviceTokensKept || d.Value() != value {
			t.Fatalf("ParseDeviceCookie took %q as %d tokens spelt %q", value, n, d.Value())
		}
		seen := map[[32]byte]bool{}
		for _, dg := range d.Digests() {
			if seen[dg] {
				t.Fatalf("ParseDeviceCookie took %q with a token twice", value)
			}
			seen[dg] = true
		}
	})
}
