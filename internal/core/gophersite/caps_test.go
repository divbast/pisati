// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package gophersite_test

import (
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/gophersite"
	"github.com/pisati-platform/pisati/internal/gopher"
	"github.com/pisati-platform/pisati/internal/gopher/gophertest"
)

// TestCapsHasNoVersion writes caps.txt with the path separator, the
// encoding and the site's name and description, and no software or
// version.
func TestCapsHasNoVersion(t *testing.T) {
	caps := gophersite.Caps("Mia's\tsite\x1b", "Letters\nfrom the\u202E coast")
	want := "CAPS\nCapsVersion=1\nPathDelimeter=/\nPathDelimiter=/\n" +
		"ServerDefaultEncoding=utf-8\nDefaultEncoding=utf-8\n" +
		"ServerName=Mia's site\nServerDescription=Letters from the coast\n"
	if caps != want {
		t.Errorf("Caps = %q, want %q", caps, want)
	}
	for l := range strings.SplitSeq(caps, "\n") {
		key, _, _ := strings.Cut(l, "=")
		if key != "CapsVersion" && strings.Contains(key, "Version") || strings.HasPrefix(key, "ServerSoftware") {
			t.Errorf("caps.txt names the software or its version: %q", l)
		}
	}
	b, err := gopher.Encode(gopher.Text{Body: caps}, gopher.Plain{})
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if _, err := gophertest.ReadText(b); err != nil {
		t.Errorf("ReadText: %v", err)
	}
}

// TestCapsLeavesOutAnEmptyName names nothing, as on a site for members
// only.
func TestCapsLeavesOutAnEmptyName(t *testing.T) {
	caps := gophersite.Caps("", " \u200F ")
	if strings.Contains(caps, "ServerName") || strings.Contains(caps, "ServerDescription") {
		t.Errorf("Caps names the site: %q", caps)
	}
}
