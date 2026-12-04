// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package testtimes filters the output of go test -json. It writes what go
// test would have written: each package's result line, and the output of
// each test that failed, together with whatever explains a package that
// failed. At the end it lists every top-level test that ran for the limit
// or longer, slowest first, so that each can be marked with testtier.Slow,
// or made faster.
//
// It is internal tooling, and imports the standard library alone.
package testtimes

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"time"
)

// The exit codes Run returns.
const (
	exitOK     = 0
	exitFailed = 1
	exitUsage  = 2
)

const (
	// defaultLimit is the time from which a test is listed as slow.
	defaultLimit = time.Second
	// maxLine bounds one line of input: go test cuts no event short.
	maxLine = 16 << 20
	// maxOutput bounds the output kept for one test, or for one package.
	// What goes beyond it is dropped, and the output says so.
	maxOutput = 1 << 20
)

// action is the kind of an event in go test's JSON stream. Only the kinds
// the filter acts on are named; every other kind is ignored.
type action string

const (
	actionOutput      action = "output"
	actionPass        action = "pass"
	actionFail        action = "fail"
	actionSkip        action = "skip"
	actionBuildOutput action = "build-output"
	actionBuildFail   action = "build-fail"
)

// event is one line of go test -json's output, as test2json describes it,
// plus the two actions go test itself adds for a build.
type event struct {
	Action     action  `json:"Action"`
	Package    string  `json:"Package"`
	ImportPath string  `json:"ImportPath"`
	Test       string  `json:"Test"`
	Output     string  `json:"Output"`
	Elapsed    float64 `json:"Elapsed"`
}

// key names a test of a package.
type key struct {
	pkg, test string
}

// slowTest is a top-level test that ran for the limit or longer.
type slowTest struct {
	key
	took time.Duration
}

// buffer holds the output of one test or one package, up to maxOutput.
type buffer struct {
	lines []string
	size  int
	cut   bool
}

func (b *buffer) add(s string) {
	if b.size+len(s) > maxOutput {
		b.cut = true
		return
	}
	b.size += len(s)
	b.lines = append(b.lines, s)
}

// Run filters the go test -json stream in, with the command line args,
// given without the command's name. It writes the filtered output to
// stdout, and what is wrong with its own command line or input to stderr.
//
// It returns the exit code: 0 when no test, package or build failed, and
// slow tests alone never fail it; 1 when one did, or the input could not be
// read or the output not written; and 2 when the command line is wrong.
func Run(ctx context.Context, args []string, in io.Reader, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("testtimes", flag.ContinueOnError)
	flags.SetOutput(stderr)
	limit := flags.Duration("limit", defaultLimit, "list each top-level test that ran for this long or longer")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	if flags.NArg() > 0 {
		say(stderr, fmt.Sprintf("it takes no arguments, but was given %q", flags.Arg(0)))
		flags.Usage()
		return exitUsage
	}
	if *limit <= 0 {
		say(stderr, fmt.Sprintf("-limit must be longer than zero, but is %s", *limit))
		return exitUsage
	}
	f := &filter{
		limit:    *limit,
		out:      &sticky{w: stdout},
		tests:    map[key]*buffer{},
		packages: map[string]*buffer{},
	}
	readErr := f.read(ctx, in)
	f.listSlow()
	if err := errors.Join(readErr, f.out.err); err != nil {
		say(stderr, err.Error())
		return exitFailed
	}
	if f.failed {
		return exitFailed
	}
	return exitOK
}

// say writes line to w, after "testtimes: ".
func say(w io.Writer, line string) {
	io.WriteString(w, "testtimes: "+line+"\n") //nolint:errcheck // w is stderr, and when it fails there is nowhere left to say so
}

// sticky writes to w until a write fails, and remembers that failure.
type sticky struct {
	w   io.Writer
	err error
}

func (s *sticky) write(text string) {
	if s.err != nil {
		return
	}
	_, s.err = io.WriteString(s.w, text)
}

// filter is the state of one run.
type filter struct {
	limit time.Duration
	out   *sticky
	// tests holds the output of the tests that have not ended, and
	// packages that of the packages that have not.
	tests    map[key]*buffer
	packages map[string]*buffer
	slow     []slowTest
	failed   bool
}

// read handles each line of in, until it ends or ctx does.
func (f *filter) read(ctx context.Context, in io.Reader) error {
	sc := bufio.NewScanner(in)
	sc.Buffer(nil, maxLine)
	for sc.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		line := sc.Text()
		var ev event
		if !strings.HasPrefix(line, "{") || json.Unmarshal([]byte(line), &ev) != nil || ev.Action == "" {
			f.out.write(line + "\n")
			continue
		}
		f.handle(ev)
	}
	if err := sc.Err(); err != nil {
		return fmt.Errorf("reading the input: %w", err)
	}
	return nil
}

func (f *filter) handle(ev event) {
	switch ev.Action {
	case actionBuildOutput:
		f.out.write(ev.Output)
	case actionBuildFail:
		f.failed = true
	case actionOutput:
		f.output(ev)
	case actionPass, actionFail, actionSkip:
		if ev.Test == "" {
			f.endPackage(ev)
		} else {
			f.endTest(ev)
		}
	}
}

func (f *filter) output(ev event) {
	if ev.Test == "" {
		b, ok := f.packages[ev.Package]
		if !ok {
			b = &buffer{}
			f.packages[ev.Package] = b
		}
		b.add(ev.Output)
		return
	}
	k := key{ev.Package, ev.Test}
	b, ok := f.tests[k]
	if !ok {
		b = &buffer{}
		f.tests[k] = b
	}
	b.add(ev.Output)
}

func (f *filter) endTest(ev event) {
	k := key{ev.Package, ev.Test}
	b := f.tests[k]
	delete(f.tests, k)
	if ev.Action == actionFail {
		f.failed = true
		f.print(b)
	}
	took := time.Duration(math.Round(ev.Elapsed * float64(time.Second)))
	if ev.Action != actionSkip && !strings.Contains(ev.Test, "/") && took >= f.limit {
		f.slow = append(f.slow, slowTest{k, took})
	}
}

// endPackage writes the package's result line, which go test writes as
// "ok", "FAIL" or "?". A package that failed also gets its other output,
// and that of its tests that never ended, as when a test panics.
func (f *filter) endPackage(ev event) {
	b := f.packages[ev.Package]
	delete(f.packages, ev.Package)
	if ev.Action != actionFail {
		if b != nil {
			for _, line := range b.lines {
				if strings.HasPrefix(line, "ok ") || strings.HasPrefix(line, "? ") {
					f.out.write(line)
				}
			}
		}
		return
	}
	f.failed = true
	var unfinished []key
	for k := range f.tests {
		if k.pkg == ev.Package {
			unfinished = append(unfinished, k)
		}
	}
	slices.SortFunc(unfinished, func(a, b key) int { return cmp.Compare(a.test, b.test) })
	for _, k := range unfinished {
		f.print(f.tests[k])
		delete(f.tests, k)
	}
	f.print(b)
}

func (f *filter) print(b *buffer) {
	if b == nil {
		return
	}
	for _, line := range b.lines {
		f.out.write(line)
	}
	if b.cut {
		f.out.write("testtimes: the rest of this output was left out, as it is longer than the 1 MiB kept\n")
	}
}

// listSlow writes the tests that ran for the limit or longer, slowest
// first, and nothing when there is none.
func (f *filter) listSlow() {
	if len(f.slow) == 0 {
		return
	}
	slices.SortFunc(f.slow, func(a, b slowTest) int {
		return cmp.Or(
			cmp.Compare(b.took, a.took),
			cmp.Compare(a.pkg, b.pkg),
			cmp.Compare(a.test, b.test),
		)
	})
	f.out.write(fmt.Sprintf("These tests took %s or more. Mark each with testtier.Slow, or make it faster:\n", f.limit))
	for _, s := range f.slow {
		f.out.write(fmt.Sprintf("%.2fs\t%s\t%s\n", s.took.Seconds(), s.pkg, s.test))
	}
}
