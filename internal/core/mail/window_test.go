// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mail_test

import (
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/core/mail"
)

// windowList is the plan's list of mail windows, in its order, each with
// how many messages it lets through in how long.
var windowList = []struct {
	name string
	most int
	span time.Duration
}{
	{"subscribe", 1, 24 * time.Hour},
	{"reset", 1, 15 * time.Minute},
	{"taken", 1, 24 * time.Hour},
	{"change", 5, 24 * time.Hour},
	{"test", 5, time.Hour},
	{"reply-to", 1, 24 * time.Hour},
}

// TestWindowNames: the windows are exactly the plan's list, in its order,
// each read back from its name, with its limit.
func TestWindowNames(t *testing.T) {
	var got []mail.Window
	for w := mail.Window(1); w.String() != ""; w++ {
		got = append(got, w)
	}
	if len(got) != len(windowList) {
		t.Fatalf("%d windows, want %d", len(got), len(windowList))
	}
	for i, want := range windowList {
		w := got[i]
		if w.String() != want.name {
			t.Errorf("window %d = %q, want %q", i+1, w.String(), want.name)
		}
		if back, ok := mail.ParseWindow(want.name); !ok || back != w {
			t.Errorf("ParseWindow(%q) = %v, %t; want %v", want.name, back, ok, w)
		}
		if most, span := w.Limit(); most != want.most || span != want.span {
			t.Errorf("%s.Limit() = %d, %v; want %d, %v", w, most, span, want.most, want.span)
		}
	}
	for _, s := range []string{"", "Reset", "reply_to", "reset "} {
		if _, ok := mail.ParseWindow(s); ok {
			t.Errorf("ParseWindow(%q) kept, want refused", s)
		}
	}
	for _, w := range []mail.Window{0, got[len(got)-1] + 1} {
		if most, span := w.Limit(); most != 0 || span != 0 || w.String() != "" {
			t.Errorf("window %d = %q, %d, %v; want no name and no limit", w, w.String(), most, span)
		}
	}
}
