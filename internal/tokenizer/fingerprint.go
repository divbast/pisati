// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package tokenizer

import (
	"crypto/sha256"
	"encoding/binary"
	"strconv"
	"unicode"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

// Identity names in one line everything that decides which tokens a
// text gives: Version, and the versions of the Unicode tables the
// tokenizer reads through unicode, norm and cases, which a new Go or
// golang.org/x/text can change with no change to Version.
func Identity() string {
	return "tokenizer " + strconv.Itoa(Version) + ", unicode " + unicode.Version + ", norm " + norm.Version +
		", cases " + cases.UnicodeVersion
}

// Fingerprint is Identity as one number, for a database to record what
// made its index: the first 63 bits of Identity's SHA-256. An index made
// under another Fingerprint must be built again. It is never the bare
// Version, nor, but by a chance of one in 2^63, 0.
func Fingerprint() int64 {
	sum := sha256.Sum256([]byte(Identity()))
	return int64(binary.BigEndian.Uint64(sum[:8]) >> 1)
}
