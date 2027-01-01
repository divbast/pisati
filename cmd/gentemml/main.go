// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Command gentemml copies Temml's script, stylesheet, script font and
// \cancelto arrow from the temml package pnpm installs into
// internal/maths, by package temmlgen. Run it from the repository's root,
// as `just generate` does:
//
//	go run ./cmd/gentemml
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"

	"github.com/pisati-platform/pisati/cmd/gentemml/internal/temmlgen"
)

const (
	// temmlDir is where pnpm installs temml, from the repository's root.
	temmlDir = "node_modules/temml"
	// manifest is the repository's package.json, which pins temml.
	manifest = "package.json"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err := run(ctx)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "gentemml:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) (err error) {
	data, err := os.ReadFile(manifest)
	if err != nil {
		return err
	}
	pinned, err := temmlgen.Pinned(data)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(".")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	return temmlgen.Generate(ctx, temmlgen.Package{Dir: temmlDir, Files: os.DirFS(temmlDir)}, pinned, root)
}
