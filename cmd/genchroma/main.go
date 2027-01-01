// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Command genchroma writes web/css/code.css: the colours of highlighted
// code, from chroma's github and github-dark styles, by package
// chromagen; and the same colours for HTML mail, in
// internal/mailview/code-light.css and code-dark.css. Run it from the
// repository's root, as `just generate` does:
//
//	go run ./cmd/genchroma
package main

import (
	"fmt"
	"os"

	"github.com/pisati-platform/pisati/cmd/genchroma/internal/chromagen"
)

// The files genchroma writes, from the repository's root.
const (
	outFile       = "web/css/code.css"
	mailLightFile = "internal/mailview/code-light.css"
	mailDarkFile  = "internal/mailview/code-dark.css"
)

func main() {
	css, err := chromagen.Generate()
	if err == nil {
		err = os.WriteFile(outFile, css, 0o600)
	}
	var light, dark []byte
	if err == nil {
		light, dark, err = chromagen.GenerateMail()
	}
	if err == nil {
		err = os.WriteFile(mailLightFile, light, 0o600)
	}
	if err == nil {
		err = os.WriteFile(mailDarkFile, dark, 0o600)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "genchroma:", err)
		os.Exit(1)
	}
}
