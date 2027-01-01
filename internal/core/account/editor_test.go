// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package account_test

import (
	"testing"

	"github.com/pisati-platform/pisati/internal/core/account"
)

func TestParseEditor(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		want account.Editor
	}{
		{"pad", account.EditorPad},
		{"rich", account.EditorRich},
	} {
		if got, ok := account.ParseEditor(c.name); !ok || got != c.want {
			t.Errorf("ParseEditor(%q) = %d, %v, want %d, true", c.name, got, ok, c.want)
		}
		if got := c.want.String(); got != c.name {
			t.Errorf("Editor(%d).String() = %q, want %q", c.want, got, c.name)
		}
	}
	for _, name := range []string{"", "Rich", "tiptap"} {
		if _, ok := account.ParseEditor(name); ok {
			t.Errorf("ParseEditor(%q) accepted an unknown editor", name)
		}
	}
	var zero account.Editor
	if zero != account.EditorPad {
		t.Errorf("the zero Editor is %d, want pad", zero)
	}
	if got := account.Editor(255).String(); got != "" {
		t.Errorf("an invalid Editor spelled %q, want empty", got)
	}
}
