// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render_test

import (
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/render"
)

// TestTaskBoxNeedsSpace: a list item starts with a task box only when
// white space or the line's end follows it, so a link named x stays one.
func TestTaskBoxNeedsSpace(t *testing.T) {
	r := newRenderer(t)
	for _, tc := range []struct {
		text, holds string
		box         bool
	}{
		{"- [X](https://e.org)", `<a href="https://e.org" rel="ugc nofollow">X</a>`, false},
		{"- # [x](https://e.org)", `<a href="https://e.org" rel="ugc nofollow">x</a>`, false},
		{"- [x]done", "[x]done", false},
		{"- [x] a", `<span class="task done">`, true},
		{"- [ ]", `<span class="task">`, true},
		{"- [x]", `<span class="task done">`, true},
	} {
		body := renderText(t, r, tc.text, render.TrustSafe).Body.String()
		if !strings.Contains(body, tc.holds) || strings.Contains(body, `class="task`) != tc.box {
			t.Errorf("%q is drawn as %q; want %q in it, and a box %t", tc.text, body, tc.holds, tc.box)
		}
	}
}
