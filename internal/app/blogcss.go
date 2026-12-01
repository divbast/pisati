// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
)

// cssFile returns the CSS file a blog's pages load: the rule that sets
// its look's accent hue, hue degrees, on the blog's area, where Pisati's
// colours are drawn from it again, then its custom CSS as RewriteCSS left
// it, rewritten. Every blog has one, so the look needs no inline style,
// and its bytes change with either part.
func cssFile(hue int64, rewritten string) string {
	return ".blog-area{--accent-hue:" + strconv.FormatInt(hue, 10) + "}" + rewritten
}

// cssHash returns the name of the CSS file whose bytes are file: their
// SHA-256, in lower-case hex.
func cssHash(file string) string {
	sum := sha256.Sum256([]byte(file))
	return hex.EncodeToString(sum[:])
}
