// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package maths

import (
	"errors"
	"fmt"

	"github.com/dop251/goja"
)

// scriptName is the name goja gives Temml's script in a stack trace.
const scriptName = "temml.cjs"

// compile compiles Temml's script, then the wrapper, into one program
// whose value is the wrapper's render function. A program can run in
// many runtimes at once.
func compile() (*goja.Program, error) {
	p, err := goja.Compile(scriptName, TemmlSource()+"\n;\n"+wrapper, false)
	if err != nil {
		return nil, fmt.Errorf("maths: compile Temml: %w", err)
	}
	return p, nil
}

// runtime is a goja runtime with Temml loaded, and its render function.
// One goroutine uses it at a time: the one that took it from the pool.
type runtime struct {
	vm     *goja.Runtime
	render goja.Callable
}

// newRuntime returns a fresh runtime that has run p, with module and
// exports set first as CommonJS sets them, and a call stack of at most
// maxCallStack calls.
func newRuntime(p *goja.Program, maxCallStack int) (*runtime, error) {
	vm := goja.New()
	vm.SetMaxCallStackSize(maxCallStack)
	module := vm.NewObject()
	exports := vm.NewObject()
	if err := module.Set("exports", exports); err != nil {
		return nil, fmt.Errorf("maths: set module.exports: %w", err)
	}
	if err := vm.Set("module", module); err != nil {
		return nil, fmt.Errorf("maths: set module: %w", err)
	}
	if err := vm.Set("exports", exports); err != nil {
		return nil, fmt.Errorf("maths: set exports: %w", err)
	}
	v, err := vm.RunProgram(p)
	if err != nil {
		return nil, fmt.Errorf("maths: load Temml: %w", err)
	}
	render, ok := goja.AssertFunction(v)
	if !ok {
		return nil, errors.New("maths: load Temml: the wrapper gave no function")
	}
	return &runtime{vm: vm, render: render}, nil
}
