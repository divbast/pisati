// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package plaintext_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/pisati-platform/pisati/internal/core/plaintext"
)

// The characters the width tests are built from.
const (
	// family is a man, a woman, a girl and a boy, joined by zero-width
	// joiners: seven characters that show as one, two columns wide.
	family = "\U0001F468\u200D\U0001F469\u200D\U0001F467\u200D\U0001F466"
	// flagAU is two regional indicators, which show as one flag.
	flagAU = "\U0001F1E6\U0001F1FA"
	// eAcute is e and a combining acute accent.
	eAcute = "e\u0301"
	// heart is a heart with the variation selector that asks for it
	// drawn as an emoji, two columns wide.
	heart = "\u2764\uFE0F"
	// thumb is a thumbs-up with a skin tone modifier.
	thumb = "\U0001F44D\U0001F3FD"
)

// TestColumns counts the columns a terminal gives text.
func TestColumns(t *testing.T) {
	tests := []struct {
		s    string
		want int
	}{
		{"", 0},
		{"abc", 3},
		{"日本", 4},
		{"ｱ", 1},
		{eAcute, 1},
		{"\u0301", 0},
		{family, 2},
		{flagAU, 2},
		{flagAU + "\U0001F1E6", 4},
		{thumb, 2},
		{"\u2764\uFE0F", 2},
		{"1\uFE0F\u20E3", 2},
		// A space is no emoji: a word that begins with the selector does
		// not widen the space before it, so widths add up across a join.
		{"a \uFE0Fb", 3},
		{"a\u200Fb", 2},
		{"\u0645\u064E\u0631\u0652\u062D\u064E\u0628\u064B\u0627", 5},
		{"…", 1},
	}
	for _, tt := range tests {
		if got := plaintext.Columns(tt.s); got != tt.want {
			t.Errorf("Columns(%q) = %d, want %d", tt.s, got, tt.want)
		}
	}
}

// TestClip cuts text to a number of characters and columns, never
// through a character, and marks the cut.
func TestClip(t *testing.T) {
	tests := []struct {
		name string
		s    string
		most int
		want string
	}{
		{"fits", "Storm season", 69, "Storm season"},
		{"exactly", strings.Repeat("a", 69), 69, strings.Repeat("a", 69)},
		{"one over", strings.Repeat("a", 70), 69, strings.Repeat("a", 68) + "…"},
		{"69 wide characters", strings.Repeat("語", 69), 69, strings.Repeat("語", 34) + "…"},
		{"wide fits by characters, not columns", strings.Repeat("語", 35), 69, strings.Repeat("語", 34) + "…"},
		{"families", strings.Repeat(family, 40), 69, strings.Repeat(family, 9) + "…"},
		{"flags", strings.Repeat(flagAU, 40), 69, strings.Repeat(flagAU, 34) + "…"},
		{"combining marks", strings.Repeat(eAcute, 80), 69, strings.Repeat(eAcute, 34) + "…"},
		{"a mark too many for the room", "ab" + "c" + strings.Repeat("\u0301", 80), 10, "ab…"},
		{"emoji drawn as emoji", strings.Repeat(heart, 3), 5, heart + heart + "…"},
		{"space before the cut", "hello world", 7, "hello…"},
		{"one", "hello", 1, "…"},
		{"none", "hello", 0, ""},
		{"less than none", "hello", -1, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := plaintext.Clip(tt.s, tt.most)
			if got != tt.want {
				t.Errorf("Clip(%q, %d) = %q, want %q", tt.s, tt.most, got, tt.want)
			}
			if n := utf8.RuneCountInString(got); n > max(tt.most, 0) {
				t.Errorf("Clip(%q, %d) has %d characters", tt.s, tt.most, n)
			}
			if c := plaintext.Columns(got); c > max(tt.most, 0) {
				t.Errorf("Clip(%q, %d) is %d columns wide", tt.s, tt.most, c)
			}
		})
	}
}
