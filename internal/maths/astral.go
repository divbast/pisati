// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package maths

import (
	"fmt"
	"strings"
)

// rewriteAstral returns tex with every character above U+FFFF written
// as {\char"XXXXX}, in upper-case hex. goja's regular expressions without
// the u flag see such a character as two halves, and Temml's lexer reads
// it with one of those, so it would refuse the character. The braces
// keep letters after it from being read as more hex digits.
func rewriteAstral(tex string) string {
	var b strings.Builder
	b.Grow(len(tex))
	for _, r := range tex {
		if r > 0xFFFF {
			fmt.Fprintf(&b, `{\char"%X}`, r)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
