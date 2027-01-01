// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Command testtimes reads the output of go test -json on its standard
// input, and writes what go test would: each package's result line, and
// the output of each test that failed. At the end it lists every top-level
// test that ran for the limit or longer, slowest first, so that each can
// be marked with testtier.Slow, or made faster. Run it as
//
//	go test -short -json ./... | go run ./cmd/testtimes
//
// Exit codes:
//
//	0  no test, package or build failed; slow tests alone never fail it
//	1  a test, a package or a build failed, or the input could not be read
//	2  the command line is wrong
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/pisati-platform/pisati/cmd/testtimes/internal/testtimes"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := testtimes.Run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
