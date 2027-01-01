// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package post

import (
	"errors"

	"github.com/pisati-platform/pisati/internal/core/render"
)

// The bounds on posts and their parts.
const (
	// MaxSlugRunes is the most characters a slug has: render's, which
	// heading IDs share.
	MaxSlugRunes = render.MaxSlugRunes
	// SlugWords is how many words of a post's text its slug starts from
	// when it has no title.
	SlugWords = 8
	// MaxSlugTries is how many slugs UniqueSlug tries.
	MaxSlugTries = 1000
	// MaxOldSlugs is the most old slugs a post keeps; the oldest goes
	// first.
	MaxOldSlugs = 20
	// MaxTitleChars is the most characters a post's title has.
	MaxTitleChars = 200
	// MaxTextBytes is the most bytes a post's text has: render's.
	MaxTextBytes = render.MaxTextBytes
	// MaxPages is the most pages a blog has.
	MaxPages = 50
	// MaxPosts is the most posts and pages, together, a blog has.
	MaxPosts = 10_000
	// MinMenuPlace is the first place in a blog's menu.
	MinMenuPlace = 1
	// MaxMenuPlace is the last place in a blog's menu.
	MaxMenuPlace = 50
)

// The ways CanAdd refuses. Each is returned as it is, so its message is
// fixed.
var (
	// ErrPostLimit is a blog that has MaxPosts posts and pages already.
	ErrPostLimit = errors.New("a blog can have at most 10,000 posts and pages")
	// ErrPageLimit is a blog that has MaxPages pages already.
	ErrPageLimit = errors.New("a blog can have at most 50 pages")
)

// CanAdd returns nil when a blog that has posts posts and pages pages may
// have one more of kind k. It returns ErrPostLimit when posts and pages
// together are MaxPosts or more, and otherwise ErrPageLimit for a page
// when pages are MaxPages or more.
func CanAdd(k Kind, posts, pages int) error {
	switch {
	case posts+pages >= MaxPosts:
		return ErrPostLimit
	case k == KindPage && pages >= MaxPages:
		return ErrPageLimit
	}
	return nil
}
