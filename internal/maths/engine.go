// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package maths

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/dop251/goja"
)

// Mode says how a span is drawn.
type Mode int

const (
	// ModeInline draws the span inside its line of text: the zero Mode.
	ModeInline Mode = iota
	// ModeDisplay draws the span as a block of its own.
	ModeDisplay
)

// Span is one expression to draw: its TeX, as written, and its mode.
type Span struct {
	TeX  string
	Mode Mode
}

// Result is one span's MathML, or why there is none: exactly one of
// MathML and Err is set.
type Result struct {
	// MathML is checked MathML: [Check] gives it back unchanged.
	MathML string
	// Err wraps one of the package's errors.
	Err error
}

// Engine draws TeX as checked MathML with Temml, run in a pool of goja
// runtimes. It is safe for concurrent use.
type Engine struct {
	program *goja.Program
	// pool holds Options.Runtimes slots. A nil slot is a runtime yet to
	// be made from program, which the goroutine that takes it makes.
	pool chan *runtime
	o    Options
}

// NewEngine returns an engine with the bounds o: it compiles Temml once
// into one program and runs it into o.Runtimes runtimes, each with a
// call stack of at most o.MaxCallStack calls. It refuses Options with a
// field that is not above zero, with an error wrapping [ErrOptions], and
// returns any error loading Temml gives.
func NewEngine(o Options) (*Engine, error) {
	if err := o.validate(); err != nil {
		return nil, err
	}
	p, err := compile()
	if err != nil {
		return nil, err
	}
	e := &Engine{program: p, pool: make(chan *runtime, o.Runtimes), o: o}
	for range o.Runtimes {
		rt, err := newRuntime(p, o.MaxCallStack)
		if err != nil {
			return nil, err
		}
		e.pool <- rt
	}
	return e, nil
}

// interruption is why the engine interrupts a runtime.
type interruption int

const (
	// interruptTimeout is a drawing that reached Options.CallTimeout.
	interruptTimeout interruption = iota + 1
	// interruptContext is a call whose budget passed or whose context
	// ended.
	interruptContext
)

// RenderAll draws spans, and returns one result for each, in order.
//
// It first takes a runtime, waiting at most until ctx ends (every
// result is then [ErrStopped]) or Options.Budget passes ([ErrBudget]).
// Then, for each span:
//   - one "\r" at the end of its TeX is dropped (a fence with CRLF line
//     ends leaves one), and TeX that is empty or only white space is
//     [ErrEmpty];
//   - TeX longer than Options.MaxTeXBytes is [ErrTooLong], and a span
//     past the first Options.MaxExpressions is [ErrTooMany];
//   - once the budget has passed it is [ErrBudget], and once ctx has
//     ended [ErrStopped];
//   - else every character above U+FFFF is written as {\char"XXXXX},
//     and Temml draws it, with displayMode, throwOnError, trust false,
//     annotate, maxSize [MaxSize, MaxSizePt] and maxExpand, stopped by
//     an interrupt at Options.CallTimeout ([ErrTimeout]), or when the
//     budget passes or ctx ends; a call stack past Options.MaxCallStack
//     is [ErrTooDeep], and TeX Temml refuses [ErrRefused];
//   - the output pass then rewrites Temml's styles, and [Check]'s
//     allow-list checks the result, a refusal being [ErrUnchecked]; then
//     the span's TeX, as written and before the rewrite above, goes into
//     the TeX annotation in place of the rewritten TeX Temml put there,
//     escaped when it is written; MathML then longer than
//     Options.MaxMathMLBytes is [ErrMathMLTooLong];
//   - a runtime that must be replaced and whose replacement does not
//     start gives [ErrRuntime].
//
// A runtime whose drawing ended in any error but ErrRefused is replaced
// by a fresh one from the program before it is used again.
func (e *Engine) RenderAll(ctx context.Context, spans []Span) []Result {
	results := make([]Result, len(spans))
	ctx, cancel := context.WithTimeoutCause(ctx, e.o.Budget, ErrBudget)
	defer cancel()
	fill := func(from int, err error) {
		for i := from; i < len(results); i++ {
			results[i] = Result{Err: err}
		}
	}
	if ctx.Err() != nil {
		fill(0, stopped(ctx))
		return results
	}
	var rt *runtime
	select {
	case rt = <-e.pool:
	case <-ctx.Done():
		fill(0, stopped(ctx))
		return results
	}
	defer func() { e.pool <- rt }()
	for i, s := range spans {
		if i >= e.o.MaxExpressions {
			fill(i, ErrTooMany)
			break
		}
		results[i] = e.renderSpan(ctx, &rt, s)
	}
	return results
}

// stopped returns why ctx, a call's context with its budget, ended:
// [ErrBudget] when the budget passed, else [ErrStopped].
func stopped(ctx context.Context) error {
	if errors.Is(context.Cause(ctx), ErrBudget) {
		return ErrBudget
	}
	return ErrStopped
}

// renderSpan draws s with *rt, making the runtime first when *rt is nil,
// and setting *rt to nil when the runtime must be replaced.
func (e *Engine) renderSpan(ctx context.Context, rt **runtime, s Span) Result {
	tex := strings.TrimSuffix(s.TeX, "\r")
	var display bool
	switch s.Mode {
	case ModeInline:
	case ModeDisplay:
		display = true
	default:
		return Result{Err: ErrMode}
	}
	switch {
	case len(tex) > e.o.MaxTeXBytes:
		return Result{Err: ErrTooLong}
	case strings.TrimFunc(tex, unicode.IsSpace) == "":
		return Result{Err: ErrEmpty}
	case ctx.Err() != nil:
		return Result{Err: stopped(ctx)}
	}
	if *rt == nil {
		fresh, err := newRuntime(e.program, e.o.MaxCallStack)
		if err != nil {
			return Result{Err: fmt.Errorf("%w: %w", ErrRuntime, err)}
		}
		*rt = fresh
	}
	out, clean, err := e.call(ctx, *rt, rewriteAstral(tex), display)
	if !clean {
		*rt = nil
	}
	if err != nil {
		return Result{Err: err}
	}
	mathml, err := finish(out, tex)
	if err != nil {
		return Result{Err: err}
	}
	if len(mathml) > e.o.MaxMathMLBytes {
		return Result{Err: ErrMathMLTooLong}
	}
	return Result{MathML: mathml}
}

// runtimeState says whether a runtime may be used again after a call.
type runtimeState bool

const (
	// runtimeClean may be used again.
	runtimeClean runtimeState = true
	// runtimeSpent must be replaced: its drawing was stopped part way, or
	// an interrupt may still reach it.
	runtimeSpent runtimeState = false
)

// call runs Temml in rt on tex, interrupted at Options.CallTimeout or
// when ctx ends, and maps goja's errors to the package's.
func (e *Engine) call(ctx context.Context, rt *runtime, tex string, display bool) (string, runtimeState, error) {
	timer := time.AfterFunc(e.o.CallTimeout, func() { rt.vm.Interrupt(interruptTimeout) })
	stop := context.AfterFunc(ctx, func() { rt.vm.Interrupt(interruptContext) })
	v, err := rt.render(goja.Undefined(),
		rt.vm.ToValue(tex), rt.vm.ToValue(display),
		rt.vm.ToValue(e.o.MaxSize), rt.vm.ToValue(e.o.MaxSizePt), rt.vm.ToValue(e.o.MaxExpand))
	// An interrupt whose function has already begun may land after
	// ClearInterrupt, so a runtime either stop misses is replaced.
	state := runtimeClean
	timerStopped := timer.Stop()
	contextStopped := stop()
	if !timerStopped || !contextStopped {
		state = runtimeSpent
	}
	rt.vm.ClearInterrupt()
	if err != nil {
		mapped := e.mapError(ctx, err)
		if !errors.Is(mapped, ErrRefused) {
			state = runtimeSpent
		}
		return "", state, mapped
	}
	out, ok := v.Export().(string)
	if !ok {
		return "", state, fmt.Errorf("%w: Temml gave no string", ErrUnchecked)
	}
	return out, state, nil
}

// mapError maps an error from Temml's call to the package's: an
// interrupt to ErrTimeout, or to why ctx ended; a call stack too deep to
// ErrTooDeep; and an exception Temml threw to ErrRefused. Temml's own
// message is dropped: it quotes the TeX.
func (e *Engine) mapError(ctx context.Context, err error) error {
	if ie, ok := errors.AsType[*goja.InterruptedError](err); ok {
		if ie.Value() == interruptTimeout {
			return ErrTimeout
		}
		return stopped(ctx)
	}
	if _, ok := errors.AsType[*goja.StackOverflowError](err); ok {
		return ErrTooDeep
	}
	if _, ok := errors.AsType[*goja.Exception](err); ok {
		return ErrRefused
	}
	return fmt.Errorf("%w: Temml failed in an unexpected way", ErrRefused)
}

// finish is the output pass and the check on Temml's output out, for the
// span whose TeX, as written, is tex.
func finish(out, tex string) (string, error) {
	root, err := parse(out)
	if err != nil {
		return "", err
	}
	// Check before the annotation is touched, so a refusal names what
	// Temml wrote, not the annotation it may lack.
	root, err = check(restyle(root))
	if err != nil {
		return "", err
	}
	root, err = withAnnotation(root, tex)
	if err != nil {
		return "", err
	}
	return root.String(), nil
}

// withAnnotation returns root, Temml's math element, with the text of its
// TeX annotation replaced by tex. Temml annotates the TeX it was given,
// in which characters above U+FFFF are rewritten; the annotation keeps
// the TeX as the writer wrote it. Temml writes the annotation as the last
// child of a semantics element, the math element's only child.
func withAnnotation(root element, tex string) (element, error) {
	if len(root.children) != 1 {
		return element{}, fmt.Errorf("%w: no TeX annotation", ErrUnchecked)
	}
	sem, ok := root.children[0].(element)
	if !ok || sem.name != "semantics" || len(sem.children) == 0 {
		return element{}, fmt.Errorf("%w: no TeX annotation", ErrUnchecked)
	}
	last := len(sem.children) - 1
	ann, ok := sem.children[last].(element)
	if !ok || ann.name != "annotation" {
		return element{}, fmt.Errorf("%w: no TeX annotation", ErrUnchecked)
	}
	ann.children = []node{chars(tex)}
	children := append([]node(nil), sem.children...)
	children[last] = ann
	sem.children = children
	root.children = []node{sem}
	return root, nil
}
