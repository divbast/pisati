// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package maths

// Restyle runs the output pass alone on mathml, for TestRestyle: it
// parses it, restyles it and writes it again, without the allow-list.
func Restyle(mathml string) (string, error) {
	root, err := parse(mathml)
	if err != nil {
		return "", err
	}
	return restyle(root).String(), nil
}

// Runtime is the engine's runtime, for tests that compare which ones
// the pool holds.
type Runtime = runtime

// PooledRuntimes returns the runtimes e's pool holds, in its order; nil
// is a slot whose runtime is yet to be made. It takes every slot and puts
// each back, so it must not run beside RenderAll.
func PooledRuntimes(e *Engine) []*Runtime {
	rts := make([]*Runtime, 0, cap(e.pool))
	for range cap(e.pool) {
		rts = append(rts, <-e.pool)
	}
	for _, rt := range rts {
		e.pool <- rt
	}
	return rts
}

// SetMaxCallStack sets the call stack e gives each runtime it makes from
// now on, so a test can make that fail.
func SetMaxCallStack(e *Engine, n int) { e.o.MaxCallStack = n }

// LimitPooledCallStacks sets the call stack of each runtime e's pool
// holds now to n calls, so a test can make one overflow at once.
func LimitPooledCallStacks(e *Engine, n int) {
	for _, rt := range PooledRuntimes(e) {
		if rt != nil {
			rt.vm.SetMaxCallStackSize(n)
		}
	}
}
