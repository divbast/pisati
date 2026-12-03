// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package maths

import (
	"fmt"
	"math"
	"time"
)

// The engine's bounds, the defaults [DefaultOptions] gives.
const (
	// defaultRuntimes is the most runtimes the defaults keep: each holds
	// about 4 MiB once Temml is loaded.
	defaultRuntimes = 4
	// defaultMaxTeXBytes caps one span's TeX: goja has no memory limit,
	// and holds about 5 KiB for each byte of input.
	defaultMaxTeXBytes = 4096
	// defaultMaxCallStack caps the calls one drawing may nest.
	defaultMaxCallStack = 1000
	// defaultMaxExpressions caps the spans one call draws.
	defaultMaxExpressions = 500
	// defaultMaxExpand is Temml's own default cap on macro expansions.
	defaultMaxExpand = 1000
	// defaultCallTimeout caps one span's drawing.
	defaultCallTimeout = time.Second
	// defaultBudget caps all the spans of one call together.
	defaultBudget = 5 * time.Second
	// defaultMaxSize is Temml's cap on a size, such as a rule's or a
	// space's, in em: a larger one is drawn at the cap.
	defaultMaxSize = 20
	// defaultMaxSizePt is the same cap in points.
	defaultMaxSizePt = 200
	// defaultMaxMathMLBytes caps one span's MathML, 256 KiB: TeX within
	// MaxTeXBytes can make MathML far longer (a matrix of 4 KiB makes
	// about 114 KB), which every page showing it would carry.
	defaultMaxMathMLBytes = 256 << 10
)

// Options are the engine's bounds. Every field must be above zero; the
// zero value is refused, and [DefaultOptions] gives the defaults.
type Options struct {
	// Runtimes is how many goja runtimes run Temml at once.
	Runtimes int
	// MaxTeXBytes caps one span's TeX, in bytes.
	MaxTeXBytes int
	// MaxCallStack caps the calls one drawing may nest, through goja's
	// SetMaxCallStackSize.
	MaxCallStack int
	// MaxExpressions caps the spans one RenderAll call draws.
	MaxExpressions int
	// MaxExpand is Temml's maxExpand: the macro expansions one span may
	// make.
	MaxExpand int
	// CallTimeout caps one span's drawing.
	CallTimeout time.Duration
	// Budget caps one RenderAll call, the wait for a runtime included.
	Budget time.Duration
	// MaxSize is Temml's cap on a size in em; with MaxSizePt it is
	// Temml's maxSize, [MaxSize, MaxSizePt]. Temml draws a larger size
	// at the cap.
	MaxSize float64
	// MaxSizePt is Temml's cap on a size in points.
	MaxSizePt float64
	// MaxMathMLBytes caps one span's MathML, in bytes: longer MathML is
	// refused, and the span shown as its TeX.
	MaxMathMLBytes int
}

// DefaultOptions returns the default bounds for a program that runs on
// procs processors (GOMAXPROCS): min(procs, 4) runtimes, at least one;
// 4,096 bytes of TeX a span; 1,000 nested calls; 500 spans a call;
// 1,000 macro expansions; 1 s a span; 5 s a call; sizes capped at 20 em
// and 200 pt; and 256 KiB of MathML a span.
func DefaultOptions(procs int) Options {
	return Options{
		Runtimes:       max(1, min(procs, defaultRuntimes)),
		MaxTeXBytes:    defaultMaxTeXBytes,
		MaxCallStack:   defaultMaxCallStack,
		MaxExpressions: defaultMaxExpressions,
		MaxExpand:      defaultMaxExpand,
		CallTimeout:    defaultCallTimeout,
		Budget:         defaultBudget,
		MaxSize:        defaultMaxSize,
		MaxSizePt:      defaultMaxSizePt,
		MaxMathMLBytes: defaultMaxMathMLBytes,
	}
}

// validate returns an error, wrapping [ErrOptions] and naming the field,
// for the first field that is not above zero, or not a finite number.
func (o Options) validate() error {
	ints := []struct {
		name  string
		value int
	}{
		{"Runtimes", o.Runtimes},
		{"MaxTeXBytes", o.MaxTeXBytes},
		{"MaxCallStack", o.MaxCallStack},
		{"MaxExpressions", o.MaxExpressions},
		{"MaxExpand", o.MaxExpand},
		{"MaxMathMLBytes", o.MaxMathMLBytes},
		{"CallTimeout", int(min(o.CallTimeout, 1))},
		{"Budget", int(min(o.Budget, 1))},
	}
	for _, f := range ints {
		if f.value <= 0 {
			return fmt.Errorf("%w: %s must be above zero", ErrOptions, f.name)
		}
	}
	floats := []struct {
		name  string
		value float64
	}{
		{"MaxSize", o.MaxSize},
		{"MaxSizePt", o.MaxSizePt},
	}
	for _, f := range floats {
		if !(f.value > 0) || math.IsInf(f.value, 1) {
			return fmt.Errorf("%w: %s must be a number above zero", ErrOptions, f.name)
		}
	}
	return nil
}
