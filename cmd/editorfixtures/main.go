// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Command editorfixtures writes the two editor proofs under
// internal/core/render/testdata/editor again, in the order they depend on
// each other, then reads back in Go what the editor writes. Renovate runs
// it after an update of the editor's packages: it can run a Go command,
// and no recipe. Run it from the repository's root, as
// `just editor-fixtures` does:
//
//	go run ./cmd/editorfixtures
package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strings"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err := run(ctx)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "editorfixtures:", err)
		os.Exit(1)
	}
}

// run runs each command, in order, and stops at the first that fails. The
// editor's own tests write their fixtures when UPDATE_FIXTURES is 1; Go's
// take -update.
func run(ctx context.Context) error {
	examples := exec.CommandContext(ctx, "pnpm", "exec", "vp", "test", "run", "web/ts/rich/proof.test.ts", "-t", "the examples are the specification")
	documents := exec.CommandContext(ctx, "go", "test", "./internal/core/render", "-run", "^TestEditorDocumentsFixture$", "-args", "-update")
	committed := exec.CommandContext(ctx, "pnpm", "exec", "vp", "test", "run", "web/ts/rich/proof.test.ts", "-t", "as committed")
	rewrites := exec.CommandContext(ctx, "go", "test", "./internal/core/render", "-run", "^TestRewriteNeverChangesAPage$", "-args", "-update")
	back := exec.CommandContext(ctx, "go", "test", "./internal/core/render", "-run", "^TestWrittenDocumentsComeBack$")
	for _, cmd := range []*exec.Cmd{examples, documents, committed, rewrites, back} {
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		cmd.Env = append(os.Environ(), "UPDATE_FIXTURES=1")
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("%s: %w", strings.Join(cmd.Args, " "), err)
		}
	}
	return nil
}
