// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package interop_test

import (
	"fmt"
	"strings"
)

// gotosocialExpect is how GoToSocial shows what Pisati sends.
var gotosocialExpect = expect{
	// An article is its full text, behind its summary.
	article: func(s status, _ post) error {
		if !strings.Contains(s.Content, articleLast) {
			return fmt.Errorf("the article's content lacks its full text, %q: %q", articleLast, s.Content)
		}
		if !strings.Contains(s.SpoilerText, articleStart) {
			return fmt.Errorf("the article's summary, %q, does not start %q", s.SpoilerText, articleStart)
		}
		return nil
	},
	// GoToSocial 0.22 acts on a Reject of a follow it still waits on, and
	// keeps one already accepted.
	rejectEndsFollow: false,
	// GoToSocial signs by draft-cavage alone, and takes a 401 to a
	// delivery as final: it never sends it again.
	captures: func(inbox []record) []fixture {
		cavage, ok := firstWith(inbox, func(r record) bool { return !r.rfc9421() })
		if !ok {
			return nil
		}
		return []fixture{{"gotosocial-cavage.txt", "GoToSocial 0.22.3's delivery of a Follow, signed by draft-cavage-12.", cavage}}
	},
	// GoToSocial serves the key, at its own address, without a
	// signature.
	keyDocument: unsignedDocument,
}
