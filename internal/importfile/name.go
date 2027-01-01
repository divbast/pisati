// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package importfile

import (
	"strings"

	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
)

// nameSlug returns the slug the file named name is given when its front
// matter names none: its last part after any / or \, without its ending,
// cleaned as a slug, and "" when nothing is left. Its ending, in any
// case, is .md, .markdown or .txt; a name with another is refused, and so
// is one of the export's copies of a text that differs from the working
// copy, named .published.md or .scheduled.md.
func nameSlug(name string) (string, error) {
	base := name[strings.LastIndexAny(name, `/\`)+1:]
	for _, e := range [...]string{".published.md", ".scheduled.md"} {
		if hasEnding(base, e) {
			return "", &RefusedError{Why: RefusedExtraCopy}
		}
	}
	for _, e := range [...]string{".md", ".markdown", ".txt"} {
		if hasEnding(base, e) {
			return render.Slugify(base[:len(base)-len(e)], post.MaxSlugRunes), nil
		}
	}
	return "", &RefusedError{Why: RefusedEnding}
}

// hasEnding reports whether name ends with ending, which is ASCII, in any
// case of its letters. A character of more than one byte that folds to an
// ASCII letter, as the Kelvin sign does to k, leaves the tail fewer
// characters than ending, so it never matches.
func hasEnding(name, ending string) bool {
	return len(name) >= len(ending) && strings.EqualFold(name[len(name)-len(ending):], ending)
}
