// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package address holds every reading address of the site as a typed
// Address: Parse reads one from a request's path, Path writes one back,
// and Pattern names the fixed route each answers to. Pages, feeds, the
// sitemap and redirects all build their links here, so they can never
// disagree.
//
// In multi mode a blog's addresses start with /<blog name>; in single
// mode the one blog sits at the site's root, and the reader's addresses
// do not exist.
package address

import (
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/core/site"
)

// The bounds of the numbers in an address.
const (
	// MaxPage is the highest page number an address may hold.
	MaxPage = 999_999
	// MaxSitemapPart is the highest numbered sitemap file an address may
	// name.
	MaxSitemapPart = 99_999
	// MaxTagKeyRunes is the longest TagKey an address may hold: the
	// longest key render.TagKey makes of a hashtag of render.MaxTagRunes
	// characters, so every hashtag's link names its tag page.
	MaxTagKeyRunes = render.MaxTagRunes * maxTagKeyGrowth
	// maxTagKeyGrowth is the most characters render.TagKey makes of one
	// character a hashtag may hold: the 18 of U+FDFA, whose NFKC form is
	// a phrase of four words.
	maxTagKeyGrowth = 18
)

// Address is one reading address: Root, BlogHome, Post, Tag, Archive,
// BlogFeed, BlogSearch, Unlock, Reader, ReaderFeed, ReaderSearch,
// Sitemap, Robots or Redirect.
//
//sumtype:decl
type Address interface {
	// Pattern returns the fixed route pattern the address answers to in
	// mode m, as the access log and the metrics name it. It never holds a
	// blog's name, a slug, a tag or a number.
	Pattern(m site.Mode) string
	address()
}

// Root is the site's own front page, in multi mode alone.
type Root struct{}

// BlogHome is a page of a blog's newest posts.
type BlogHome struct {
	Blog blog.Name
	Page PageNumber
}

// Post is a post or a page of a blog.
type Post struct {
	Blog blog.Name
	Slug post.Slug
}

// Tag is a page of a blog's posts with one tag. A Tag with the zero
// TagKey has the address of its blog's home page.
type Tag struct {
	Blog blog.Name
	Tag  TagKey
	Page PageNumber
}

// Archive is a page of a blog's archive.
type Archive struct {
	Blog blog.Name
	Page PageNumber
}

// BlogFeed is a blog's feed, or with a Tag, the feed of its posts with
// that tag.
type BlogFeed struct {
	Blog   blog.Name
	Tag    TagKey
	Format FeedFormat
}

// BlogSearch is a blog's search page.
type BlogSearch struct {
	Blog blog.Name
}

// Unlock is a password blog's unlock form.
type Unlock struct {
	Blog blog.Name
}

// Reader is a page of the reader, every listed blog's newest posts, or
// with a Tag, those with that tag. It exists in multi mode alone.
type Reader struct {
	Tag  TagKey
	Page PageNumber
}

// ReaderFeed is the reader's feed, in multi mode alone.
type ReaderFeed struct {
	Format FeedFormat
}

// ReaderSearch is the site-wide search page, in multi mode alone.
type ReaderSearch struct{}

// Sitemap is the sitemap, or one numbered file of it.
type Sitemap struct {
	Part SitemapPart
}

// Robots is the site's robots.txt.
type Robots struct{}

// Redirect is a path that is not the one form of the address To: it
// answers with a redirect to Path of To. To is never a Redirect.
type Redirect struct {
	To Address
}

func (Root) address()         {}
func (BlogHome) address()     {}
func (Post) address()         {}
func (Tag) address()          {}
func (Archive) address()      {}
func (BlogFeed) address()     {}
func (BlogSearch) address()   {}
func (Unlock) address()       {}
func (Reader) address()       {}
func (ReaderFeed) address()   {}
func (ReaderSearch) address() {}
func (Sitemap) address()      {}
func (Robots) address()       {}
func (Redirect) address()     {}

// PageNumber is the number of a page of a list. The zero PageNumber is
// the first page, which has no number in its address.
type PageNumber struct {
	// n is 0 for the first page, and 2 to MaxPage for the others.
	n int
}

// Number returns the page's number, from 1.
func (p PageNumber) Number() int {
	return max(p.n, 1)
}

// first reports whether p is the first page.
func (p PageNumber) first() bool {
	return p.n == 0
}

// SitemapPart is the number of a sitemap's file. The zero SitemapPart is
// the sitemap itself, /sitemap.xml: the whole of it, or its index.
type SitemapPart struct {
	// n is 0 for the sitemap itself, and 1 to MaxSitemapPart for a file.
	n int
}

// Number returns the file's number: 0 for the sitemap itself.
func (s SitemapPart) Number() int {
	return s.n
}

// FeedFormat is the format a feed is written in. The zero FeedFormat is
// FeedAtom.
type FeedFormat uint8

// The feed formats.
const (
	// FeedAtom is an Atom feed, the default.
	FeedAtom FeedFormat = iota
	// FeedRSS is an RSS 2.0 feed.
	FeedRSS
)

// String returns f as its address spells it, atom or rss; "" for any
// value that is not one of the constants.
func (f FeedFormat) String() string {
	switch f {
	case FeedAtom:
		return "atom"
	case FeedRSS:
		return "rss"
	}
	return ""
}
