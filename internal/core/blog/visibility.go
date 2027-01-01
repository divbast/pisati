// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package blog

import "github.com/pisati-platform/pisati/internal/core/closed"

// Visibility is who may read a blog. The zero Visibility is unspecified:
// String spells it "", and ParseVisibility never returns it.
type Visibility uint8

// The visibilities.
const (
	// VisibilityPublic is listed in the site's reader, and federated.
	VisibilityPublic Visibility = iota + 1
	// VisibilityUnlisted is readable by anyone with the address, and not
	// listed.
	VisibilityUnlisted
	// VisibilityPrivate is readable only by its writer, signed in.
	VisibilityPrivate
	// VisibilityPassword is readable by those who type the blog's shared
	// password.
	VisibilityPassword
)

// String returns v as the database spells it, as in unlisted; "" for
// the zero Visibility and for any value that is not one of the
// constants.
func (v Visibility) String() string {
	switch v {
	case VisibilityPublic:
		return "public"
	case VisibilityUnlisted:
		return "unlisted"
	case VisibilityPrivate:
		return "private"
	case VisibilityPassword:
		return "password"
	}
	return ""
}

// ParseVisibility returns the Visibility that String spells as s and
// true, or the zero Visibility and false for any other s, "" included.
func ParseVisibility(s string) (Visibility, bool) {
	return closed.Parse(s, VisibilityPublic)
}

// NeedsPassword reports whether a blog of visibility v needs a password:
// true for VisibilityPassword alone.
func (v Visibility) NeedsPassword() bool {
	return v == VisibilityPassword
}

// orUnlisted returns v, or VisibilityUnlisted when v is not one of the
// constants: what the site's default is when none is set.
func (v Visibility) orUnlisted() Visibility {
	if v.String() == "" {
		return VisibilityUnlisted
	}
	return v
}

// Format is how a blog's posts are laid out to readers. The zero Format
// is FormatBlog.
type Format uint8

// The formats.
const (
	// FormatBlog is the default: the newest post first.
	FormatBlog Format = iota
	// FormatNovel is the oldest post first, read as chapters.
	FormatNovel
	// FormatNotebook is the newest post first, without dates.
	FormatNotebook
)

// String returns f as the database spells it, as in novel; "" for any
// value that is not one of the constants.
func (f Format) String() string {
	switch f {
	case FormatBlog:
		return "blog"
	case FormatNovel:
		return "novel"
	case FormatNotebook:
		return "notebook"
	}
	return ""
}

// ParseFormat returns the Format that String spells as s and true, or
// FormatBlog and false for any other s.
func ParseFormat(s string) (Format, bool) {
	return closed.Parse(s, FormatBlog)
}
