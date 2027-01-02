// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// part is a DiffPart as a test writes it.
type part struct {
	kind app.DiffKind
	text string
}

// shape returns c's paragraphs, each as its kind and its parts.
func shape(c app.Comparison) [][]part {
	out := make([][]part, 0, len(c.Paragraphs))
	for _, p := range c.Paragraphs {
		ps := []part{{kind: p.Kind}}
		for _, d := range p.Parts {
			ps = append(ps, part{d.Kind, d.Text})
		}
		out = append(out, ps)
	}
	return out
}

// sides returns the paragraphs of the old text and of the new one that
// c holds: each paragraph's parts but the added ones, and but the removed
// ones.
func sides(c app.Comparison) ([]string, []string) {
	var old, now []string
	for _, p := range c.Paragraphs {
		var o, n strings.Builder
		for _, d := range p.Parts {
			switch d.Kind {
			case app.DiffSame:
				o.WriteString(d.Text)
				n.WriteString(d.Text)
			case app.DiffRemoved:
				o.WriteString(d.Text)
			case app.DiffAdded:
				n.WriteString(d.Text)
			case app.DiffChanged:
			}
		}
		if p.Kind != app.DiffAdded {
			old = append(old, o.String())
		}
		if p.Kind != app.DiffRemoved {
			now = append(now, n.String())
		}
	}
	return old, now
}

// paragraphsOf returns s's paragraphs as Compare splits them: its runs
// of lines that are not blank, each joined by line breaks.
func paragraphsOf(s string) []string {
	var out, lines []string
	for line := range strings.SplitSeq(s+"\n", "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, line)
			continue
		}
		if len(lines) > 0 {
			out = append(out, strings.Join(lines, "\n"))
			lines = nil
		}
	}
	return out
}

// wantSides fails the test unless c holds old and now whole, each
// paragraph in order.
func wantSides(t *testing.T, what string, c app.Comparison, old, now string) {
	t.Helper()
	gotOld, gotNow := sides(c)
	if !slices.Equal(gotOld, paragraphsOf(old)) {
		t.Errorf("%s: the old side is %q, want %q", what, gotOld, paragraphsOf(old))
	}
	if !slices.Equal(gotNow, paragraphsOf(now)) {
		t.Errorf("%s: the new side is %q, want %q", what, gotNow, paragraphsOf(now))
	}
}

// stillClock is a clock that stands still, so a comparison's deadline
// never passes.
func stillClock() time.Time { return time.Unix(0, 0) }

// TestCompareWords: a comparison marks only the words that changed inside
// a changed paragraph, and whole paragraphs added or removed, in any
// script; texts the same are one paragraph the same.
func TestCompareWords(t *testing.T) {
	t.Parallel()

	const spacing = "one more blank line"
	long := "The quick brown fox jumps over the lazy dog, and then it runs far away into the hills, where " +
		"nobody ever sees it again."
	for name, tc := range map[string]struct {
		old, now string
		want     [][]part
	}{
		"one word in a long paragraph": {
			old: long, now: strings.Replace(long, "quick", "slow", 1),
			want: [][]part{{
				{kind: app.DiffChanged},
				{app.DiffSame, "The "},
				{app.DiffRemoved, "quick"},
				{app.DiffAdded, "slow"},
				{app.DiffSame, strings.TrimPrefix(long, "The quick")},
			}},
		},
		"a paragraph added and one removed": {
			old: "First.\n\nGone.\n\nThird.", now: "First.\n\nThird.\n\nNew.",
			want: [][]part{
				{{kind: app.DiffSame}, {app.DiffSame, "First."}},
				{{kind: app.DiffRemoved}, {app.DiffRemoved, "Gone."}},
				{{kind: app.DiffSame}, {app.DiffSame, "Third."}},
				{{kind: app.DiffAdded}, {app.DiffAdded, "New."}},
			},
		},
		"Persian, split at its spaces": {
			old: "سلام به دنیای زیبا و آرام", now: "سلام به دنیای بزرگ و آرام",
			want: [][]part{{
				{kind: app.DiffChanged},
				{app.DiffSame, "سلام به دنیای "},
				{app.DiffRemoved, "زیبا"},
				{app.DiffAdded, "بزرگ"},
				{app.DiffSame, " و آرام"},
			}},
		},
		"Japanese, split at each character": {
			old: "今日はとても良い天気ですね。", now: "今日はとても悪い天気ですね。",
			want: [][]part{{
				{kind: app.DiffChanged},
				{app.DiffSame, "今日はとても"},
				{app.DiffRemoved, "良"},
				{app.DiffAdded, "悪"},
				{app.DiffSame, "い天気ですね。"},
			}},
		},
		"Thai, each vowel sign with its letter": {
			old: "ไปกินข้าว", now: "ไปกันข้าว",
			want: [][]part{{
				{kind: app.DiffChanged},
				{app.DiffSame, "ไป"},
				{app.DiffRemoved, "กิ"},
				{app.DiffAdded, "กั"},
				{app.DiffSame, "นข้าว"},
			}},
		},
		"the same": {
			old: long, now: long,
			want: [][]part{{{kind: app.DiffSame}, {app.DiffSame, long}}},
		},
		"the same, in paragraphs": {
			old: "One.\n\nTwo.", now: "One.\n\nTwo.",
			want: [][]part{{{kind: app.DiffSame}, {app.DiffSame, "One."}}, {{kind: app.DiffSame}, {app.DiffSame, "Two."}}},
		},
		spacing: {
			old: "a\n\nb", now: "a\n\n\nb",
			want: [][]part{{{kind: app.DiffSame}, {app.DiffSame, "a"}}, {{kind: app.DiffSame}, {app.DiffSame, "b"}}},
		},
		"both empty": {old: "", now: "", want: [][]part{}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c := app.Compare(tc.old, tc.now, stillClock)
			if got := shape(c); !slices.EqualFunc(got, tc.want, slices.Equal) {
				t.Errorf("Compare(%q, %q) = %q,\nwant %q", tc.old, tc.now, got, tc.want)
			}
			wantSides(t, name, c, tc.old, tc.now)
			if got := c.Same(); got != (tc.old == tc.now) {
				t.Errorf("Compare(%q, %q).Same() = %t", tc.old, tc.now, got)
			}
			if got := c.SpacingOnly(); got != (name == spacing) {
				t.Errorf("Compare(%q, %q).SpacingOnly() = %t", tc.old, tc.now, got)
			}
		})
	}
}

// bigText returns a text of about 256 KiB in paragraphs of lines, none
// of which another seed's text holds, nor any word of them.
func bigText(seed string) string {
	const size = 256 << 10
	var b strings.Builder
	for i := 0; b.Len() < size; i++ {
		fmt.Fprintf(&b, "%s%da %s%db %s%dc\n", seed, i, seed, i, seed, i)
		if i%3 == 2 {
			b.WriteString("\n")
		}
	}
	return b.String()
}

// jumpingClock returns a clock that reads first for its first reads
// readings, and after from then on.
func jumpingClock(first, after time.Time, reads int32) func() time.Time {
	var n atomic.Int32
	return func() time.Time {
		if n.Add(1) > reads {
			return after
		}
		return first
	}
}

// TestCompareIsBounded: once the deadline has passed, two texts of
// 256 KiB with no line in common, in paragraphs or as one paragraph
// each, compare as whole paragraphs removed and added, none word by
// word, and still hold each text whole; a paragraph both hold stays the
// same. The clock jumps past the deadline once the comparison has read
// it and compared the paragraphs, so no wall time is measured.
func TestCompareIsBounded(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()

	start := time.Unix(0, 0)
	late := start.Add(app.CompareBudget + time.Second)
	x, y := bigText("x"), bigText("y")
	for name, tc := range map[string]struct {
		old, now string
		same     []string
	}{
		"in paragraphs": {old: x, now: y},
		"one paragraph each": {
			old: strings.ReplaceAll(x, "\n", " "), now: strings.ReplaceAll(y, "\n", " "),
		},
		"beside a paragraph both hold": {old: "Kept.\n\n" + x, now: "Kept.\n\n" + y, same: []string{"Kept."}},
	} {
		c := app.Compare(tc.old, tc.now, jumpingClock(start, late, 2))
		var same []string
		for i, p := range c.Paragraphs {
			if len(p.Parts) != 1 || p.Parts[0].Kind != p.Kind || p.Kind == app.DiffChanged {
				t.Fatalf("%s: paragraph %d is %v with %d parts, want it whole", name, i, p.Kind, len(p.Parts))
			}
			if p.Kind == app.DiffSame {
				same = append(same, p.Parts[0].Text)
			}
		}
		if !slices.Equal(same, tc.same) {
			t.Errorf("%s: the paragraphs the same are %q, want %q", name, same, tc.same)
		}
		wantSides(t, name, c, tc.old, tc.now)
	}
}

// steppingClock is a clock that moves on by step each time it is read.
type steppingClock struct {
	mu   sync.Mutex
	at   time.Time
	step time.Duration
}

func (c *steppingClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(c.step)
	return c.at
}

// TestCompareDeadlineCoversTheWhole: one deadline covers the whole
// comparison, the paragraphs' and each paragraph's words alike: a changed
// paragraph compared before it passes is marked word by word, and each
// one left once it has passed is shown whole, removed and then added;
// with no time left to compare the paragraphs, every paragraph is.
func TestCompareDeadlineCoversTheWhole(t *testing.T) {
	t.Parallel()

	for name, tc := range map[string]struct {
		step     time.Duration
		old, now string
		want     [][]part
	}{
		// The deadline is 1 s after the first reading, 0.3 s on, so
		// 1.3 s on. The paragraphs are compared at 0.6 s; the first
		// changed paragraph is reached at 0.9 s and compared by 1.2 s;
		// the second is reached at 1.5 s.
		"past it in the second paragraph": {
			step: 300 * time.Millisecond, old: "One old.\n\nTwo old.", now: "One new.\n\nTwo new.",
			want: [][]part{
				{{kind: app.DiffChanged}, {app.DiffSame, "One "}, {app.DiffRemoved, "old."}, {app.DiffAdded, "new."}},
				{{kind: app.DiffRemoved}, {app.DiffRemoved, "Two old."}},
				{{kind: app.DiffAdded}, {app.DiffAdded, "Two new."}},
			},
		},
		// The deadline is 2.1 s on; the paragraphs are reached at 2.2 s.
		"past it before the paragraphs": {
			step: 1100 * time.Millisecond, old: "Same.\n\nOne old.", now: "Same.\n\nOne new.",
			want: [][]part{
				{{kind: app.DiffRemoved}, {app.DiffRemoved, "Same."}},
				{{kind: app.DiffAdded}, {app.DiffAdded, "Same."}},
				{{kind: app.DiffRemoved}, {app.DiffRemoved, "One old."}},
				{{kind: app.DiffAdded}, {app.DiffAdded, "One new."}},
			},
		},
	} {
		clock := &steppingClock{at: time.Unix(0, 0), step: tc.step}
		c := app.Compare(tc.old, tc.now, clock.now)
		if got := shape(c); !slices.EqualFunc(got, tc.want, slices.Equal) {
			t.Errorf("%s: Compare = %q,\nwant %q", name, got, tc.want)
		}
		wantSides(t, name, c, tc.old, tc.now)
	}
}
