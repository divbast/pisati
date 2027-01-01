// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package post

import (
	"errors"
	"strconv"
	"strings"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/render"
)

// The ways a slug is refused. Each is returned as it is, so its message
// is fixed and never holds the slug.
var (
	// ErrSlugEmpty is a slug with no letters or digits.
	ErrSlugEmpty = errors.New("the address has no letters or digits")
	// ErrSlugReserved is a slug that one of the blog's own pages, or one
	// of the site's own addresses, uses.
	ErrSlugReserved = errors.New("the blog itself uses that address")
	// ErrSlugsExhausted is a slug whose MaxSlugTries forms UniqueSlug
	// tried were all taken.
	ErrSlugsExhausted = errors.New("too many posts in this blog use that address")
)

// Slug is the end of a post's address, unique within its blog: 1 to
// MaxSlugRunes characters as render.Slugify spells them, so Slugify of a
// Slug is the Slug. The zero Slug is none.
type Slug struct {
	text string
}

// ParseSlug returns the slug a writer typed as s, as render.Slugify
// spells it. It returns ErrSlugEmpty when nothing is left, and
// ErrSlugReserved when what is left is one of ReservedRoutes or
// RootRoutes.
func ParseSlug(s string) (Slug, error) {
	t := render.Slugify(s, MaxSlugRunes)
	switch {
	case t == "":
		return Slug{}, ErrSlugEmpty
	case reserved(t):
		return Slug{}, ErrSlugReserved
	}
	return Slug{text: t}, nil
}

// SlugFrom returns the slug a post with no slug of its own starts from:
// its title's, or, when that has no letters or digits, the slug of the
// first SlugWords words of summary, the start of its text. It returns
// false when neither has any. The slug may be one of ReservedRoutes or
// RootRoutes: UniqueSlug then gives the post another.
func SlugFrom(title Title, summary string) (Slug, bool) {
	if t := render.Slugify(title.String(), MaxSlugRunes); t != "" {
		return Slug{text: t}, true
	}
	words := strings.Fields(summary)
	words = words[:min(len(words), SlugWords)]
	if t := render.Slugify(strings.Join(words, " "), MaxSlugRunes); t != "" {
		return Slug{text: t}, true
	}
	return Slug{}, false
}

// FallbackSlug returns the slug of a post whose title and text give
// none: the first 8 characters of its public ID, letters and digits. It
// returns no slug for the zero PublicID.
func FallbackSlug(id account.PublicID) Slug {
	s := id.String()
	return Slug{text: s[:min(len(s), 8)]}
}

// UniqueSlug returns the first of base, base-2, base-3 and so on, up to
// MaxSlugTries of them, that is not one of ReservedRoutes or RootRoutes
// and that taken says is free. To keep each within MaxSlugRunes
// characters, base is cut as render.Slugify cuts it, before the suffix.
// It returns the error taken returns, as it is; ErrSlugsExhausted when
// every one tried is taken; and ErrSlugEmpty for no base.
func UniqueSlug(base Slug, taken func(Slug) (bool, error)) (Slug, error) {
	if base.text == "" {
		return Slug{}, ErrSlugEmpty
	}
	for n := 1; n <= MaxSlugTries; n++ {
		s := base
		if n > 1 {
			// Slugify never leaves the cut empty here: it cuts between
			// NFKC's segments, each a character and at most 30 marks on it,
			// and the suffix leaves at least 75.
			suffix := "-" + strconv.Itoa(n)
			s = Slug{text: render.Slugify(base.text, MaxSlugRunes-len(suffix)) + suffix}
		}
		if reserved(s.text) {
			continue
		}
		used, err := taken(s)
		if err != nil {
			return Slug{}, err
		}
		if !used {
			return s, nil
		}
	}
	return Slug{}, ErrSlugsExhausted
}

// String returns the slug; "" for none.
func (s Slug) String() string {
	return s.text
}
