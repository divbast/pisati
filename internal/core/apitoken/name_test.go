// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package apitoken_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/apitoken"
)

// TestNewName: a name is trimmed, then holds 1 to MaxNameChars
// characters of one line of text; anything else is refused with ErrName.
func TestNewName(t *testing.T) {
	longest := strings.Repeat("é", apitoken.MaxNameChars)
	for _, tc := range []struct {
		in, want string
	}{
		{longest, longest},
		{"  laptop publishing script \t", "laptop publishing script"},
		{"x", "x"},
	} {
		n, err := apitoken.NewName(tc.in)
		if err != nil || n.String() != tc.want {
			t.Errorf("NewName(%q) = %q, %v; want %q", tc.in, n.String(), err, tc.want)
		}
	}
	for _, in := range []string{
		longest + "é",
		"",
		"   ",
		"two\nlines",
		"\x1b[2J",
		"right\u202eto left",
		"line\u2028break",
		"\xff",
	} {
		n, err := apitoken.NewName(in)
		if !errors.Is(err, apitoken.ErrName) || n.String() != "" {
			t.Errorf("NewName(%q) = %q, %v; want ErrName", in, n.String(), err)
		}
	}
}
