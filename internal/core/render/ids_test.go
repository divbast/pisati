// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/render"
)

func TestParseBasePath(t *testing.T) {
	for _, tc := range []struct {
		in string
		ok bool
	}{
		{"/", true},
		{"/b/", false},
		{"/alice/", true},
		{"/a-b/", true},
		{"/Alice/", false},
		{"/alice", false},
		{"alice/", false},
		{"//", false},
		{"", false},
		{"/a/b/", false},
		{"/admin/", false},
		{"/a--b/", false},
		{"/" + strings.Repeat("a", 31) + "/", false},
	} {
		b, err := render.ParseBasePath(tc.in)
		if tc.ok {
			if err != nil || b.String() != tc.in {
				t.Errorf("ParseBasePath(%q) = %q, %v", tc.in, b, err)
			}
			continue
		}
		if !errors.Is(err, render.ErrBasePathForm) {
			t.Errorf("ParseBasePath(%q) = %q, %v; want ErrBasePathForm", tc.in, b, err)
		}
	}
	if got := (render.BasePath{}).String(); got != "/" {
		t.Errorf("the zero BasePath is %q, want /", got)
	}
}

func TestNewIDPrefix(t *testing.T) {
	id := postID(t)
	if got, want := render.NewIDPrefix(id).String(), "u-"+id.String()[:8]+"-"; got != want {
		t.Fatalf("NewIDPrefix(%s) = %q, want %q", id, got, want)
	}
	if got := render.NewIDPrefix(account.PublicID{}).String(); got != "u-" {
		t.Fatalf("NewIDPrefix of no ID = %q, want u-", got)
	}
}
