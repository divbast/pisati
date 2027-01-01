// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package maths_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/maths"
)

// TestBounds runs in real time: testing/synctest cannot advance its
// clock while a runtime is busy drawing, so the timeouts are real. Rows
// about other bounds use defaults, whose timeouts leave room. The
// rows whose TeX is longer than the default MaxTeXBytes (4,096) say so
// and use slowOptions, whose MaxTeXBytes is 32 KiB: within 4,096 bytes
// neither nesting reaches CallTimeout.
func TestBounds(t *testing.T) {
	// A slow test, which the fast group, run with -short, skips.
	if testing.Short() {
		t.Skip("a slow test: \"just slow\" runs it")
	}
	// within checks that RenderAll on spans with o took less than limit,
	// and returns its results.
	within := func(t *testing.T, o maths.Options, spans []maths.Span, limit time.Duration) []maths.Result {
		t.Helper()
		e := newEngine(t, o)
		start := time.Now()
		rs := e.RenderAll(t.Context(), spans)
		if d := time.Since(start); d > limit {
			t.Errorf("RenderAll took %v, want at most %v", d, limit)
		}
		if len(rs) != len(spans) {
			t.Fatalf("%d results for %d spans", len(rs), len(spans))
		}
		return rs
	}
	one := func(tex string) []maths.Span { return []maths.Span{{TeX: tex}} }
	is := func(t *testing.T, r maths.Result, want ...error) {
		t.Helper()
		for _, w := range want {
			if errors.Is(r.Err, w) && r.MathML == "" {
				return
			}
		}
		t.Errorf("got (%q, %v), want one of %v", r.MathML, r.Err, want)
	}

	t.Run("4,097 bytes", func(t *testing.T) {
		rs := within(t, defaults(), one(strings.Repeat("x", 4097)), 50*time.Millisecond)
		is(t, rs[0], maths.ErrTooLong)
		rs = within(t, defaults(), one(strings.Repeat("x", 4096)), 30*time.Second)
		if rs[0].Err != nil {
			t.Errorf("4,096 bytes: %v", rs[0].Err)
		}
	})
	t.Run("MathML longer than MaxMathMLBytes", func(t *testing.T) {
		const tex = `\begin{matrix} a & b \\ c & d \end{matrix}`
		rs := within(t, defaults(), one(tex), 30*time.Second)
		if rs[0].Err != nil {
			t.Fatalf("the default cap: %v", rs[0].Err)
		}
		o := defaults()
		o.MaxMathMLBytes = len(rs[0].MathML)
		if rs = within(t, o, one(tex), 30*time.Second); rs[0].Err != nil {
			t.Errorf("MathML exactly at the cap: %v", rs[0].Err)
		}
		o.MaxMathMLBytes--
		rs = within(t, o, one(tex), 30*time.Second)
		is(t, rs[0], maths.ErrMathMLTooLong)
		if errors.Is(rs[0].Err, maths.ErrBudget) || errors.Is(rs[0].Err, maths.ErrStopped) {
			t.Errorf("%v is one that passes", rs[0].Err)
		}
	})
	t.Run("501 spans", func(t *testing.T) {
		spans := make([]maths.Span, 501)
		for i := range spans {
			spans[i] = maths.Span{TeX: "x"}
		}
		rs := within(t, defaults(), spans, 30*time.Second)
		for i, r := range rs[:500] {
			if r.Err != nil {
				t.Fatalf("span %d: %v", i, r.Err)
			}
		}
		is(t, rs[500], maths.ErrTooMany)
	})
	t.Run("a macro that calls itself", func(t *testing.T) {
		is(t, within(t, defaults(), one(`\def\a{\a}\a`), 30*time.Second)[0], maths.ErrRefused)
	})
	t.Run("a macro bomb of 10^7 expansions", func(t *testing.T) {
		const bomb = `\def\a{xxxxxxxxxx}\def\b{\a\a\a\a\a\a\a\a\a\a}\def\c{\b\b\b\b\b\b\b\b\b\b}` +
			`\def\d{\c\c\c\c\c\c\c\c\c\c}\def\e{\d\d\d\d\d\d\d\d\d\d}\def\f{\e\e\e\e\e\e\e\e\e\e}` +
			`\def\g{\f\f\f\f\f\f\f\f\f\f}\g`
		is(t, within(t, defaults(), one(bomb), 30*time.Second)[0], maths.ErrRefused)
	})
	t.Run("10,000 nested braces, 20,001 bytes", func(t *testing.T) {
		tex := strings.Repeat("{", 10000) + "x" + strings.Repeat("}", 10000)
		is(t, within(t, slowOptions(), one(tex), 1200*time.Millisecond)[0], maths.ErrTooDeep, maths.ErrTimeout)
	})
	t.Run("3,000 nested fractions, 30,001 bytes", func(t *testing.T) {
		is(t, within(t, slowOptions(), one(slowTeX()), 1200*time.Millisecond)[0], maths.ErrTimeout)
	})
	t.Run("a rule wider than maxSize is drawn at the cap", func(t *testing.T) {
		r := within(t, defaults(), one(`\rule{100000em}{1em}`), 30*time.Second)[0]
		if r.Err != nil {
			t.Fatal(r.Err)
		}
		if !strings.Contains(r.MathML, `<mspace mathbackground="black" width="20em" height="1em">`) {
			t.Errorf("not drawn at 20 em: %s", r.MathML)
		}
		r = within(t, defaults(), one(`\rule{100000pt}{1em}`), 30*time.Second)[0]
		if r.Err != nil || !strings.Contains(r.MathML, `width="200pt"`) {
			t.Errorf("not drawn at 200 pt: (%s, %v)", r.MathML, r.Err)
		}
	})
	t.Run("eight 1-s spans with a 3-s budget", func(t *testing.T) {
		o := slowOptions()
		o.Budget = 3 * time.Second
		spans := make([]maths.Span, 8)
		for i := range spans {
			spans[i] = maths.Span{TeX: slowTeX()}
		}
		rs := within(t, o, spans, 3300*time.Millisecond)
		is(t, rs[0], maths.ErrTimeout)
		is(t, rs[1], maths.ErrTimeout)
		budget := false
		for i, r := range rs {
			is(t, r, maths.ErrTimeout, maths.ErrBudget)
			if errors.Is(r.Err, maths.ErrBudget) {
				budget = true
			} else if budget {
				t.Errorf("span %d timed out after an earlier one ran out of budget", i)
			}
		}
		is(t, rs[7], maths.ErrBudget)
	})
}
