// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package maths

import "errors"

// The errors [Engine.RenderAll] gives a span, and [Check] a document.
// Each result's error is one of these, or wraps one: test it with
// errors.Is. None of them carries the span's TeX, so a caller may log
// one without logging what a writer wrote.
var (
	// ErrTooLong is a span whose TeX is longer than Options.MaxTeXBytes.
	// Temml is not called.
	ErrTooLong = errors.New("maths: the TeX is longer than the engine allows")
	// ErrTooMany is a span past the first Options.MaxExpressions of one
	// call. Temml is not called.
	ErrTooMany = errors.New("maths: there are more expressions than the engine draws in one call")
	// ErrMathMLTooLong is a span whose MathML is longer than
	// Options.MaxMathMLBytes. It is not served.
	ErrMathMLTooLong = errors.New("maths: the MathML is longer than the engine allows")
	// ErrBudget is a span the call reached after Options.Budget had
	// passed, or whose drawing it stopped.
	ErrBudget = errors.New("maths: the time for all the expressions of one call ran out")
	// ErrTimeout is a span Temml did not finish within
	// Options.CallTimeout.
	ErrTimeout = errors.New("maths: drawing the expression took longer than the engine allows")
	// ErrTooDeep is a span whose drawing went deeper than
	// Options.MaxCallStack calls.
	ErrTooDeep = errors.New("maths: the expression is nested deeper than the engine allows")
	// ErrRefused is a span Temml refused: TeX it does not know, cannot
	// parse or does not trust.
	ErrRefused = errors.New("maths: Temml refused the expression")
	// ErrUnchecked is MathML that holds an element or attribute the
	// allow-list does not admit, or is not well-formed. Its message names
	// the element or attribute, never the text.
	ErrUnchecked = errors.New("maths: the MathML holds markup the allow-list does not admit")
	// ErrStopped is a span the call did not draw because its context
	// ended.
	ErrStopped = errors.New("maths: the call's context ended before the expression was drawn")
	// ErrEmpty is a span whose TeX is empty or only white space, which
	// draws nothing. Temml is not called.
	ErrEmpty = errors.New("maths: the TeX is empty")
	// ErrMode is a span whose Mode is neither ModeInline nor ModeDisplay.
	// Temml is not called.
	ErrMode = errors.New("maths: the span's mode is neither inline nor display")
	// ErrOptions is Options that NewEngine refuses: its message names the
	// field.
	ErrOptions = errors.New("maths: the engine's options are out of range")
	// ErrRuntime is a span the engine could not draw because a fresh
	// runtime, made to replace one, did not start.
	ErrRuntime = errors.New("maths: a fresh runtime did not start")
)
