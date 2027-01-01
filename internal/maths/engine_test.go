// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package maths_test

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/maths"
)

// updateGolden rewrites the golden files from what the engine draws now:
// go test ./internal/maths -run TestRendersCorpus -args -update-golden.
var updateGolden = flag.Bool("update-golden", false, "rewrite the golden files from what the engine draws now")

// line is one expression of a TeX file under testdata: its number,
// counting from 1 with comments left out, what its first field says,
// and the span.
type line struct {
	n      int
	expect string
	span   maths.Span
}

// readLines reads a TeX file under testdata: one expression a line, a
// word, a tab, then the TeX; lines starting with % are comments. In the
// corpus the word is the mode; in hostile.tex it is what must happen.
func readLines(t testing.TB, name string) []line {
	t.Helper()
	root, err := os.OpenRoot("testdata")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := root.Close(); err != nil {
			t.Error(err)
		}
	}()
	f, err := root.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := f.Close(); err != nil {
			t.Error(err)
		}
	}()
	var lines []line
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if strings.HasPrefix(sc.Text(), "%") {
			continue
		}
		word, tex, ok := strings.Cut(sc.Text(), "\t")
		if !ok {
			t.Fatalf("%s: %q has no tab", name, sc.Text())
		}
		mode := maths.ModeInline
		if word == "display" {
			mode = maths.ModeDisplay
		}
		lines = append(lines, line{n: len(lines) + 1, expect: word, span: maths.Span{TeX: tex, Mode: mode}})
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return lines
}

// corpus returns the corpus's expressions.
func corpus(t testing.TB) []line {
	t.Helper()
	lines := readLines(t, "corpus.tex")
	if len(lines) < 150 {
		t.Fatalf("the corpus holds %d expressions, want at least 150", len(lines))
	}
	return lines
}

// refusedInCorpus reports whether the corpus expects Temml to refuse
// tex: it has no \mspace.
func refusedInCorpus(tex string) bool { return strings.Contains(tex, `\mspace`) }

// goldenPath is where expression n's MathML is kept.
func goldenPath(n int) string {
	return filepath.Join("testdata", "golden", fmt.Sprintf("%03d.mathml", n))
}

// golden returns expression n's MathML as kept.
func golden(t testing.TB, n int) string {
	t.Helper()
	b, err := os.ReadFile(goldenPath(n))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// newEngine returns an engine with o, failing the test if it can't.
func newEngine(t testing.TB, o maths.Options) *maths.Engine {
	t.Helper()
	e, err := maths.NewEngine(o)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

// defaults returns the default options of a program on four processors,
// with CallTimeout and Budget raised to 30 s and 60 s: a test that is
// not about time must not fail because a machine running every
// package's tests at once under -race draws slowly (4,096 bytes of TeX
// then took over 1 s). The tests of the timeouts use slowOptions.
func defaults() maths.Options {
	o := maths.DefaultOptions(4)
	o.CallTimeout = 30 * time.Second
	o.Budget = time.Minute
	return o
}

// renderOne draws one span with e.
func renderOne(t testing.TB, e *maths.Engine, tex string, mode maths.Mode) maths.Result {
	t.Helper()
	r := e.RenderAll(t.Context(), []maths.Span{{TeX: tex, Mode: mode}})
	if len(r) != 1 {
		t.Fatalf("RenderAll gave %d results for one span", len(r))
	}
	return r[0]
}

// nestedFracs returns n \frac nested in each other's numerators: 10
// bytes a level, and slower to draw than any other short TeX found, as
// Temml's time grows with the square of the nesting.
func nestedFracs(n int) string {
	return strings.Repeat(`\frac{`, n) + "x" + strings.Repeat("}{y}", n)
}

// slowOptions are the real defaults, with MaxTeXBytes raised to 32 KiB, so a
// test can give Temml a span that takes longer than CallTimeout:
// within 4,096 bytes, the slowest nesting found ends in ErrTooDeep in
// about 150 ms.
func slowOptions() maths.Options {
	o := maths.DefaultOptions(4)
	o.MaxTeXBytes = 32 << 10
	return o
}

// slowTeX takes Temml longer than 1 s: 3,000 nested \frac, 30,001 bytes.
func slowTeX() string { return nestedFracs(3000) }

func TestRendersCorpus(t *testing.T) {
	// A slow test, which the fast group, run with -short, skips.
	if testing.Short() {
		t.Skip("a slow test: \"just slow\" runs it")
	}
	lines := corpus(t)
	spans := make([]maths.Span, len(lines))
	for i, l := range lines {
		spans[i] = l.span
	}
	results := newEngine(t, defaults()).RenderAll(t.Context(), spans)
	if len(results) != len(lines) {
		t.Fatalf("RenderAll gave %d results for %d spans", len(results), len(lines))
	}
	if *updateGolden {
		for i, l := range lines {
			if results[i].Err == nil {
				if err := os.WriteFile(goldenPath(l.n), []byte(results[i].MathML), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	for i, l := range lines {
		r := results[i]
		if refusedInCorpus(l.span.TeX) {
			if !errors.Is(r.Err, maths.ErrRefused) || r.MathML != "" {
				t.Errorf("%d %q: got (%q, %v), want ErrRefused", l.n, l.span.TeX, r.MathML, r.Err)
			}
			continue
		}
		if r.Err != nil {
			t.Errorf("%d %q: %v", l.n, l.span.TeX, r.Err)
			continue
		}
		if want := golden(t, l.n); r.MathML != want {
			t.Errorf("%d %q:\n got %s\nwant %s", l.n, l.span.TeX, r.MathML, want)
		}
	}
}

func TestNoStyleSurvives(t *testing.T) {
	for _, l := range corpus(t) {
		if refusedInCorpus(l.span.TeX) {
			continue
		}
		if g := golden(t, l.n); strings.Contains(g, " style=") {
			t.Errorf("%d %q holds a style: %s", l.n, l.span.TeX, g)
		}
	}
}

// annotation returns the text of the TeX annotation in mathml, still
// escaped as it is written there.
func annotation(t testing.TB, mathml string) string {
	t.Helper()
	const open = `<annotation encoding="application/x-tex">`
	_, rest, ok := strings.Cut(mathml, open)
	if !ok {
		t.Fatalf("no annotation in %s", mathml)
	}
	text, _, ok := strings.Cut(rest, "</annotation>")
	if !ok {
		t.Fatalf("the annotation never ends in %s", mathml)
	}
	return text
}

func TestAstralRewrite(t *testing.T) {
	e := newEngine(t, defaults())
	tests := map[string]struct {
		tex string
		// holds is drawn in the MathML, outside the annotation.
		holds string
	}{
		"an emoji in text":         {`\text{😀}`, "<mtext>😀</mtext>"},
		"mathematical letters":     {`𝑓(𝑥)=𝔼[𝑋]`, "<mi>𝔼</mi>"},
		"an escape in the source":  {`\char"1D4D7`, "<mi>𝓗</mi>"},
		"a letter after an emoji":  {`\text{😀A}`, "<mtext>😀A</mtext>"},
		"a hex digit after a rune": {`𝑥F`, "<mi>F</mi>"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			r := renderOne(t, e, tt.tex, maths.ModeInline)
			if r.Err != nil {
				t.Fatalf("%q: %v", tt.tex, r.Err)
			}
			body, _, _ := strings.Cut(r.MathML, "<annotation")
			if !strings.Contains(body, tt.holds) {
				t.Errorf("%q: %s does not hold %s", tt.tex, r.MathML, tt.holds)
			}
			if strings.Contains(body, `\char`) {
				t.Errorf("%q: %s draws the escape as text", tt.tex, r.MathML)
			}
		})
	}
}

func TestAnnotationKeepsTeX(t *testing.T) {
	e := newEngine(t, defaults())
	tests := map[string]struct{ tex, want string }{
		"plain":                    {`x^2`, `x^2`},
		"astral characters":        {`𝑓(𝑥)=\text{😀}`, `𝑓(𝑥)=\text{😀}`},
		"an escape as written":     {`\char"1D4D7`, `\char&#34;1D4D7`},
		"markup":                   {`\text{<b>}`, `\text{&lt;b&gt;}`},
		"a line break":             {"a\n+ b", "a\n+ b"},
		"bytes that are not UTF-8": {"x\xffy", "x\uFFFDy"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			r := renderOne(t, e, tt.tex, maths.ModeInline)
			if r.Err != nil {
				t.Fatalf("%q: %v", tt.tex, r.Err)
			}
			if got := annotation(t, r.MathML); got != tt.want {
				t.Errorf("%q: annotation %q, want %q", tt.tex, got, tt.want)
			}
		})
	}
}

func TestBlankAndCRLF(t *testing.T) {
	e := newEngine(t, defaults())
	for _, tex := range []string{"", " ", "\t\n", "\r", "\u00a0"} {
		r := renderOne(t, e, tex, maths.ModeDisplay)
		if !errors.Is(r.Err, maths.ErrEmpty) || r.MathML != "" {
			t.Errorf("%q: got (%q, %v), want ErrEmpty", tex, r.MathML, r.Err)
		}
	}
	// A fence written with CRLF line ends reaches the engine with the
	// last line's "\r": it is dropped, once.
	r := renderOne(t, e, "x^2\r", maths.ModeDisplay)
	if r.Err != nil {
		t.Fatal(r.Err)
	}
	if got := annotation(t, r.MathML); got != "x^2" {
		t.Errorf("annotation %q, want %q", got, "x^2")
	}
	r = renderOne(t, e, "a\r\n+b\r", maths.ModeDisplay)
	if r.Err != nil {
		t.Fatal(r.Err)
	}
	if got := annotation(t, r.MathML); got != "a&#xD;\n+b" {
		t.Errorf("annotation %q, want %q", got, "a&#xD;\n+b")
	}
}

func TestModes(t *testing.T) {
	e := newEngine(t, defaults())
	inline := renderOne(t, e, "x", maths.ModeInline)
	display := renderOne(t, e, "x", maths.ModeDisplay)
	if inline.Err != nil || display.Err != nil {
		t.Fatal(inline.Err, display.Err)
	}
	if strings.Contains(inline.MathML, `display=`) {
		t.Errorf("inline: %s", inline.MathML)
	}
	if !strings.HasPrefix(display.MathML, `<math display="block"`) {
		t.Errorf("display: %s", display.MathML)
	}
	if r := renderOne(t, e, "x", maths.Mode(2)); !errors.Is(r.Err, maths.ErrMode) || r.MathML != "" {
		t.Errorf("mode 2: got (%q, %v), want ErrMode", r.MathML, r.Err)
	}
}

func TestHostileTeX(t *testing.T) {
	e := newEngine(t, defaults())
	for _, l := range readLines(t, "hostile.tex") {
		r := renderOne(t, e, l.span.TeX, maths.ModeInline)
		switch l.expect {
		case "refused":
			if !errors.Is(r.Err, maths.ErrRefused) || r.MathML != "" {
				t.Errorf("%q: got (%q, %v), want ErrRefused", l.span.TeX, r.MathML, r.Err)
			}
			continue
		case "unchecked":
			if !errors.Is(r.Err, maths.ErrUnchecked) || r.MathML != "" {
				t.Errorf("%q: got (%q, %v), want ErrUnchecked", l.span.TeX, r.MathML, r.Err)
			}
			continue
		case "text", "escaped":
		default:
			t.Fatalf("hostile.tex: %q is not an expectation", l.expect)
		}
		if r.Err != nil {
			t.Errorf("%q: %v", l.span.TeX, r.Err)
			continue
		}
		body, _, _ := strings.Cut(r.MathML, "<annotation")
		if l.expect == "text" && !strings.Contains(body, "<mtext>&lt;") {
			t.Errorf("%q: no escaped markup in an mtext: %s", l.span.TeX, r.MathML)
		}
		if l.expect == "escaped" && !strings.Contains(body, "&lt;") {
			t.Errorf("%q: no escaped markup: %s", l.span.TeX, r.MathML)
		}
		for _, raw := range []string{"<script", "<img", "<svg", "<style"} {
			if strings.Contains(r.MathML, raw) {
				t.Errorf("%q: %s holds %s as markup", l.span.TeX, r.MathML, raw)
			}
		}
		if strings.Count(r.MathML, "</math>") != 1 || !strings.HasSuffix(r.MathML, "</math>") {
			t.Errorf("%q: %s ends its math early", l.span.TeX, r.MathML)
		}
	}
}

func TestRuntimesShareProgram(t *testing.T) {
	lines := corpus(t)[:50]
	spans := make([]maths.Span, len(lines))
	for i, l := range lines {
		spans[i] = l.span
	}
	e := newEngine(t, defaults())
	want := e.RenderAll(t.Context(), spans)
	const goroutines = 8
	got := make([][]maths.Result, goroutines)
	var wg sync.WaitGroup
	for g := range goroutines {
		wg.Go(func() { got[g] = e.RenderAll(t.Context(), spans) })
	}
	wg.Wait()
	for g := range goroutines {
		for i := range spans {
			if got[g][i] != want[i] {
				t.Errorf("goroutine %d, %q: got %+v, want %+v", g, spans[i].TeX, got[g][i], want[i])
			}
		}
	}
}

func TestRuntimeReplacedAfterTimeout(t *testing.T) {
	// A slow test, which the fast group, run with -short, skips.
	if testing.Short() {
		t.Skip("a slow test: \"just slow\" runs it")
	}
	o := slowOptions()
	o.Runtimes = 1
	e := newEngine(t, o)
	l := corpus(t)[0]
	before := maths.PooledRuntimes(e)
	r := e.RenderAll(t.Context(), []maths.Span{{TeX: slowTeX()}, l.span})
	if !errors.Is(r[0].Err, maths.ErrTimeout) {
		t.Fatalf("the slow span: %v, want ErrTimeout", r[0].Err)
	}
	if r[1].Err != nil || r[1].MathML != golden(t, l.n) {
		t.Errorf("the span after it: got (%q, %v), want its golden output", r[1].MathML, r[1].Err)
	}
	after := maths.PooledRuntimes(e)
	if len(before) != 1 || len(after) != 1 || before[0] == nil || after[0] == before[0] {
		t.Errorf("the runtime that timed out was put back in the pool: before %v, after %v", before, after)
	}
	// And in the next call, with the one runtime there is.
	if r := renderOne(t, e, l.span.TeX, l.span.Mode); r.Err != nil || r.MathML != golden(t, l.n) {
		t.Errorf("the next call: got (%q, %v), want its golden output", r.MathML, r.Err)
	}
	// So does a call stack too deep, which no timer interrupts. The
	// pooled runtime's stack is cut to 50 calls, so 100 nested braces
	// overflow it at once, however loaded the machine.
	before = maths.PooledRuntimes(e)
	maths.LimitPooledCallStacks(e, 50)
	if r := renderOne(t, e, strings.Repeat("{", 100)+"x"+strings.Repeat("}", 100), maths.ModeInline); !errors.Is(r.Err, maths.ErrTooDeep) {
		t.Fatalf("got %v, want ErrTooDeep", r.Err)
	}
	if after := maths.PooledRuntimes(e); after[0] == before[0] {
		t.Errorf("the runtime whose call stack overflowed was put back in the pool: %v", after)
	}
	// A refusal keeps the runtime. Fill the slot the overflow emptied
	// first.
	if r := renderOne(t, e, "x", maths.ModeInline); r.Err != nil {
		t.Fatal(r.Err)
	}
	before = maths.PooledRuntimes(e)
	if r := renderOne(t, e, `\nosuchcommand`, maths.ModeInline); !errors.Is(r.Err, maths.ErrRefused) {
		t.Fatalf("got %v, want ErrRefused", r.Err)
	}
	if after := maths.PooledRuntimes(e); after[0] != before[0] {
		t.Errorf("a refusal replaced the runtime: before %v, after %v", before, after)
	}
}

func TestRuntimeThatCannotStart(t *testing.T) {
	// A slow test, which the fast group, run with -short, skips.
	if testing.Short() {
		t.Skip("a slow test: \"just slow\" runs it")
	}
	o := slowOptions()
	o.Runtimes = 1
	e := newEngine(t, o)
	// A call stack too small to load Temml makes every replacement fail.
	maths.SetMaxCallStack(e, 1)
	r := e.RenderAll(t.Context(), []maths.Span{{TeX: slowTeX()}, {TeX: "x"}})
	if !errors.Is(r[0].Err, maths.ErrTimeout) {
		t.Fatalf("the slow span: %v, want ErrTimeout", r[0].Err)
	}
	if !errors.Is(r[1].Err, maths.ErrRuntime) || r[1].MathML != "" {
		t.Errorf("got (%q, %v), want ErrRuntime", r[1].MathML, r[1].Err)
	}
}

func TestDefinitionsStayInTheirSpan(t *testing.T) {
	o := defaults()
	o.Runtimes = 1
	e := newEngine(t, o)
	tests := map[string]struct{ define, use string }{
		`\gdef`:       {`\gdef\pisatiA{x}\pisatiA`, `\pisatiA`},
		`\global\def`: {`\global\def\pisatiB{x}\pisatiB`, `\pisatiB`},
		`\newcommand`: {`\newcommand{\pisatiC}{x}\pisatiC`, `\pisatiC`},
		`\def`:        {`\def\pisatiD{x}\pisatiD`, `\pisatiD`},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			// In the same call, then in the next, on the one runtime.
			rs := e.RenderAll(t.Context(), []maths.Span{{TeX: tt.define}, {TeX: tt.use}})
			if rs[0].Err != nil {
				t.Fatalf("%q: %v", tt.define, rs[0].Err)
			}
			if !errors.Is(rs[1].Err, maths.ErrRefused) {
				t.Errorf("%q after %q in one call: got (%q, %v), want ErrRefused", tt.use, tt.define, rs[1].MathML, rs[1].Err)
			}
			if r := renderOne(t, e, tt.use, maths.ModeInline); !errors.Is(r.Err, maths.ErrRefused) {
				t.Errorf("%q in the next call: got (%q, %v), want ErrRefused", tt.use, r.MathML, r.Err)
			}
		})
	}
}

func TestRenderAllStopsWithContext(t *testing.T) {
	// A slow test, which the fast group, run with -short, skips.
	if testing.Short() {
		t.Skip("a slow test: \"just slow\" runs it")
	}
	spans := []maths.Span{{TeX: "x"}, {TeX: "y", Mode: maths.ModeDisplay}, {TeX: "z"}}
	allStopped := func(t *testing.T, rs []maths.Result) {
		t.Helper()
		if len(rs) != len(spans) {
			t.Fatalf("%d results for %d spans", len(rs), len(spans))
		}
		for i, r := range rs {
			if !errors.Is(r.Err, maths.ErrStopped) || r.MathML != "" {
				t.Errorf("span %d: got (%q, %v), want ErrStopped", i, r.MathML, r.Err)
			}
		}
	}
	t.Run("ended before the call", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		allStopped(t, newEngine(t, defaults()).RenderAll(ctx, spans))
	})
	t.Run("ended while waiting for a runtime", func(t *testing.T) {
		o := slowOptions()
		o.Runtimes = 1
		e := newEngine(t, o)
		busy := make(chan []maths.Result)
		go func() { busy <- e.RenderAll(t.Context(), []maths.Span{{TeX: slowTeX()}}) }()
		// Let the slow call take the one runtime first.
		time.Sleep(100 * time.Millisecond)
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(100*time.Millisecond, cancel)
		allStopped(t, e.RenderAll(ctx, spans))
		if r := <-busy; !errors.Is(r[0].Err, maths.ErrTimeout) {
			t.Errorf("the slow call: %v, want ErrTimeout", r[0].Err)
		}
	})
	t.Run("ended while drawing", func(t *testing.T) {
		o := slowOptions()
		o.CallTimeout = 10 * time.Second
		// The engine is made first: compiling Temml is no part of the call
		// the bound is about, and takes over a second on a loaded machine.
		e := newEngine(t, o)
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(200*time.Millisecond, cancel)
		start := time.Now()
		rs := e.RenderAll(ctx, []maths.Span{{TeX: slowTeX()}, {TeX: "x"}})
		if d := time.Since(start); d > time.Second {
			t.Errorf("RenderAll returned after %v", d)
		}
		for i, r := range rs {
			if !errors.Is(r.Err, maths.ErrStopped) {
				t.Errorf("span %d: %v, want ErrStopped", i, r.Err)
			}
		}
	})
}

func TestDefaultOptions(t *testing.T) {
	want := maths.Options{
		Runtimes: 4, MaxTeXBytes: 4096, MaxCallStack: 1000, MaxExpressions: 500, MaxExpand: 1000,
		CallTimeout: time.Second, Budget: 5 * time.Second, MaxSize: 20, MaxSizePt: 200, MaxMathMLBytes: 256 << 10,
	}
	if got := maths.DefaultOptions(18); got != want {
		t.Errorf("DefaultOptions(18) = %+v, want %+v", got, want)
	}
	for procs, runtimes := range map[int]int{-1: 1, 0: 1, 1: 1, 3: 3, 4: 4, 64: 4} {
		if got := maths.DefaultOptions(procs).Runtimes; got != runtimes {
			t.Errorf("DefaultOptions(%d).Runtimes = %d, want %d", procs, got, runtimes)
		}
	}
}

func TestNewEngineRefusesOptions(t *testing.T) {
	tests := map[string]func(*maths.Options){
		"Runtimes":       func(o *maths.Options) { o.Runtimes = 0 },
		"MaxTeXBytes":    func(o *maths.Options) { o.MaxTeXBytes = -1 },
		"MaxCallStack":   func(o *maths.Options) { o.MaxCallStack = 0 },
		"MaxExpressions": func(o *maths.Options) { o.MaxExpressions = 0 },
		"MaxExpand":      func(o *maths.Options) { o.MaxExpand = 0 },
		"CallTimeout":    func(o *maths.Options) { o.CallTimeout = 0 },
		"Budget":         func(o *maths.Options) { o.Budget = -time.Second },
		"MaxSize":        func(o *maths.Options) { o.MaxSize = 0 },
		"MaxSizePt":      func(o *maths.Options) { o.MaxSizePt = -1 },
		"MaxMathMLBytes": func(o *maths.Options) { o.MaxMathMLBytes = 0 },
	}
	for field, change := range tests {
		t.Run(field, func(t *testing.T) {
			o := defaults()
			change(&o)
			e, err := maths.NewEngine(o)
			if !errors.Is(err, maths.ErrOptions) || e != nil {
				t.Fatalf("got (%v, %v), want ErrOptions", e, err)
			}
			if !strings.Contains(err.Error(), field) {
				t.Errorf("%q does not name %s", err, field)
			}
		})
	}
	if _, err := maths.NewEngine(maths.Options{}); !errors.Is(err, maths.ErrOptions) {
		t.Errorf("the zero Options: %v, want ErrOptions", err)
	}
	o := defaults()
	o.MaxCallStack = 1
	if _, err := maths.NewEngine(o); err == nil || errors.Is(err, maths.ErrOptions) {
		t.Errorf("a call stack too small to load Temml: %v, want an error from loading it", err)
	}
}

func FuzzRenderAll(f *testing.F) {
	// A slow test, which the fast group, run with -short, skips.
	if testing.Short() {
		f.Skip("a slow test: \"just slow\" runs it")
	}
	for _, l := range corpus(f) {
		f.Add(l.span.TeX, l.span.Mode == maths.ModeDisplay)
	}
	for _, l := range readLines(f, "hostile.tex") {
		f.Add(l.span.TeX, false)
	}
	e := newEngine(f, defaults())
	f.Fuzz(func(t *testing.T, tex string, display bool) {
		if len(tex) > 256 {
			t.Skip()
		}
		mode := maths.ModeInline
		if display {
			mode = maths.ModeDisplay
		}
		r := renderOne(t, e, tex, mode)
		if r.Err != nil {
			if r.MathML != "" {
				t.Fatalf("%q: MathML %q beside %v", tex, r.MathML, r.Err)
			}
			return
		}
		checked, err := maths.Check(r.MathML)
		if err != nil || checked != r.MathML {
			t.Fatalf("%q: %s does not check as itself: (%q, %v)", tex, r.MathML, checked, err)
		}
	})
}

func TestUncheckedNamesTheCause(t *testing.T) {
	e := newEngine(t, defaults())
	for _, tex := range []string{`\ref{x}`, `\eqref{x}`, `x\ref{y}`} {
		r := renderOne(t, e, tex, maths.ModeInline)
		if !errors.Is(r.Err, maths.ErrUnchecked) || !strings.Contains(r.Err.Error(), `element "a"`) {
			t.Errorf("%q: got %v, want ErrUnchecked naming element \"a\"", tex, r.Err)
		}
	}
}
