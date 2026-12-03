// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Command genchroma writes web/css/code.css: the colours of highlighted
// code, from chroma's github and github-dark styles, by package
// chromagen. Run it from the repository's root, as `just generate` does:
//
//	go run ./cmd/genchroma
package main

import (
	"fmt"
	"os"

	"github.com/divbast/pisati/cmd/genchroma/internal/chromagen"
)

// outFile is the file genchroma writes, from the repository's root.
const outFile = "web/css/code.css"

func main() {
	css, err := chromagen.Generate()
	if err == nil {
		err = os.WriteFile(outFile, css, 0o600)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "genchroma:", err)
		os.Exit(1)
	}
}
