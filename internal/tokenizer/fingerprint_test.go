// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package tokenizer_test

import (
	"strconv"
	"strings"
	"testing"
	"unicode"

	"github.com/pisati-platform/pisati/internal/tokenizer"
)

// TestFingerprintNamesTheUnicodeTables: the identity an index is made
// under names the tokenizer's version and the version of each Unicode
// table it reads, and the fingerprint recorded for it is neither the
// bare version, which a change of the tables alone would leave as it
// was, nor 0, which a database holds for no index yet; it is the same
// each time.
func TestFingerprintNamesTheUnicodeTables(t *testing.T) {
	id := tokenizer.Identity()
	// The tests may not import norm and cases, so only their names are
	// looked for.
	for _, want := range []string{
		"tokenizer " + strconv.Itoa(tokenizer.Version) + ",", "unicode " + unicode.Version + ",", ", norm ", ", cases ",
	} {
		if !strings.Contains(id, want) {
			t.Errorf("Identity() = %q, which does not name %q", id, want)
		}
	}
	fp := tokenizer.Fingerprint()
	if fp == int64(tokenizer.Version) || fp == 0 {
		t.Errorf("Fingerprint() = %d: the bare version, or none", fp)
	}
	if again := tokenizer.Fingerprint(); again != fp {
		t.Errorf("Fingerprint() = %d, then %d", fp, again)
	}
}
