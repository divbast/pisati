// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render

import (
	"strconv"
	"strings"

	"github.com/pisati-platform/pisati/internal/core/account"
)

// BasePath is where a blog's pages sit on the site: / for a blog served
// at the root, or /<name>/ for one served under its name. Hashtag links
// start with it. The zero BasePath is /.
type BasePath struct {
	// name is the blog's name, or "" for /.
	name string
}

// ParseBasePath returns p as a BasePath, or ErrBasePathForm unless p is
// / or a slash, a name ParseUsername takes as it is written (in lower
// case), and a slash. So ParseBasePath of a BasePath's String gives it
// back.
func ParseBasePath(p string) (BasePath, error) {
	if p == "/" {
		return BasePath{}, nil
	}
	name, ok := strings.CutPrefix(p, "/")
	if !ok {
		return BasePath{}, ErrBasePathForm
	}
	name, ok = strings.CutSuffix(name, "/")
	if !ok {
		return BasePath{}, ErrBasePathForm
	}
	u, err := account.ParseUsername(name)
	if err != nil || u.String() != name {
		return BasePath{}, ErrBasePathForm
	}
	return BasePath{name: name}, nil
}

// String returns the path, with a slash at either end: / or /notes/.
func (b BasePath) String() string {
	if b.name == "" {
		return "/"
	}
	return "/" + b.name + "/"
}

// idPrefixRunes is how many characters of a post's public ID its ID
// prefix holds.
const idPrefixRunes = 8

// IDPrefix is what every id attribute in a post's HTML, and every link
// to one inside it, starts with, so that two posts on one page, and the
// page's own elements, never share an ID. The zero IDPrefix is u-, which
// still keeps a post's IDs apart from the page's.
type IDPrefix struct {
	// part is the post's public ID's first characters, or "".
	part string
}

// NewIDPrefix returns the prefix of the post whose public ID is id: u-,
// the ID's first 8 characters, and a hyphen. For the zero PublicID it
// returns the zero IDPrefix.
func NewIDPrefix(id account.PublicID) IDPrefix {
	s := id.String()
	if len(s) < idPrefixRunes {
		return IDPrefix{}
	}
	return IDPrefix{part: s[:idPrefixRunes]}
}

// String returns the prefix, as in u-abcdefgh-.
func (p IDPrefix) String() string {
	if p.part == "" {
		return "u-"
	}
	return "u-" + p.part + "-"
}

// headingIDs hands out the IDs of one text's headings: each its text
// made a slug, or "heading" when that is empty, with -1, -2 and so on
// after a slug already given. Each slug's count goes on from the last
// number it gave, and skips a number a heading titled with it literally
// took, so a text of n headings costs about n steps, not n².
type headingIDs struct {
	used map[string]bool
	last map[string]int
}

// next returns the ID of a heading whose text is plain.
func (h *headingIDs) next(plain string) string {
	if h.used == nil {
		h.used = map[string]bool{}
		h.last = map[string]int{}
	}
	base := Slugify(plain, MaxSlugRunes)
	if base == "" {
		base = "heading"
	}
	id := base
	for n := h.last[base] + 1; h.used[id]; n++ {
		id = base + "-" + strconv.Itoa(n)
		h.last[base] = n
	}
	h.used[id] = true
	return id
}
