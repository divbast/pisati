// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package address

import (
	"net/url"
	"strconv"

	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/site"
)

// Path returns the one path of a in mode m, each segment escaped as
// url.PathEscape escapes it, so that Parse in m, with a's blog as the
// single blog, reads a back. A Redirect's path is its target's. Root and
// the reader's addresses have their multi-mode path in single mode, where
// Parse reads none of them. Single mode ignores a's blog.
//
// An address Parse never gives is a bug in its caller, and Path panics on
// it: a nil Address, the zero blog Name in multi mode, a Post with the
// zero Slug, and a FeedFormat that is not one of the constants.
func Path(m site.Mode, a Address) string {
	switch a := a.(type) {
	case Root:
		return "/"
	case BlogHome:
		return blogPath(m, a.Blog, "/"+pageSegments(a.Page))
	case Post:
		return postPath(m, a)
	case Tag:
		return tagPath(m, a)
	case Archive:
		return blogPath(m, a.Blog, "/"+wordArchive+pageSuffix(a.Page))
	case BlogFeed:
		return blogPath(m, a.Blog, tagSegments(a.Tag)+feedSuffix(a.Format))
	case BlogSearch:
		return blogPath(m, a.Blog, "/"+wordSearch)
	case Unlock:
		return blogPath(m, a.Blog, "/"+wordUnlock)
	case Reader:
		return "/" + wordRead + tagSegments(a.Tag) + pageSuffix(a.Page)
	case ReaderFeed:
		return "/" + wordRead + feedSuffix(a.Format)
	case ReaderSearch:
		return "/" + wordRead + "/" + wordSearch
	case Sitemap:
		return sitemapPath(a)
	case Robots:
		return "/" + robotsFile
	case Redirect:
		return Path(m, a.To)
	}
	panic("address: the Address is nil or not one of address's addresses, which is a bug in Pisati")
}

// postPath returns post a's path in mode m. It panics on a Post with the
// zero Slug.
func postPath(m site.Mode, a Post) string {
	if a.Slug == (post.Slug{}) {
		panic("address: a Post has no slug, which is a bug in Pisati")
	}
	return blogPath(m, a.Blog, "/"+url.PathEscape(a.Slug.String()))
}

// tagPath returns tag address a's path in mode m. A Tag with the zero key
// is its blog's home page.
func tagPath(m site.Mode, a Tag) string {
	if a.Tag == (TagKey{}) {
		return Path(m, BlogHome{Blog: a.Blog, Page: a.Page})
	}
	return blogPath(m, a.Blog, tagSegments(a.Tag)+pageSuffix(a.Page))
}

// sitemapPath returns sitemap address a's path: the index, or one part.
func sitemapPath(a Sitemap) string {
	if a.Part == (SitemapPart{}) {
		return "/" + sitemapFile
	}
	return "/" + sitemapStart + strconv.Itoa(a.Part.n) + sitemapEnd
}

// blogPath returns rest, the part of a blog's address after its name,
// under blog b: after /<b> in multi mode, and as it is in single mode.
func blogPath(m site.Mode, b blog.Name, rest string) string {
	if m == site.ModeSingle {
		return rest
	}
	if b == (blog.Name{}) {
		panic("address: a blog's address in multi mode has no blog name, which is a bug in Pisati")
	}
	return "/" + url.PathEscape(b.String()) + rest
}

// pageSegments returns page p's segments, page/<n>, or "" for the first
// page.
func pageSegments(p PageNumber) string {
	if p.first() {
		return ""
	}
	return wordPage + "/" + strconv.Itoa(p.n)
}

// pageSuffix returns /page/<n> for page p, or "" for the first page.
func pageSuffix(p PageNumber) string {
	if p.first() {
		return ""
	}
	return "/" + pageSegments(p)
}

// tagSegments returns /tag/<k>, or "" for no tag.
func tagSegments(k TagKey) string {
	if k == (TagKey{}) {
		return ""
	}
	return "/" + wordTag + "/" + url.PathEscape(k.key)
}

// feedSuffix returns /feed/<f>.
func feedSuffix(f FeedFormat) string {
	name := f.String()
	if name == "" {
		panic("address: a feed's FeedFormat is not one of address's constants, which is a bug in Pisati")
	}
	return "/" + wordFeed + "/" + name
}

// The patterns' parts.
const (
	blogPattern = "/{blog}"
	pagePattern = "/page/{n}"
	tagPattern  = "/tag/{tag}"
	feedPattern = "/feed/{format}"
	// rootPattern is the site's root and nothing under it.
	rootPattern = "/{$}"
)

// Pattern implements Address.
func (Root) Pattern(site.Mode) string { return rootPattern }

// Pattern implements Address.
func (a BlogHome) Pattern(m site.Mode) string {
	if a.Page.first() {
		if m == site.ModeSingle {
			return rootPattern
		}
		return blogPattern + "/"
	}
	return inBlogPattern(m, pagePattern)
}

// Pattern implements Address.
func (Post) Pattern(m site.Mode) string { return inBlogPattern(m, "/{slug}") }

// Pattern implements Address. A Tag with no tag has its blog home's.
func (a Tag) Pattern(m site.Mode) string {
	if a.Tag == (TagKey{}) {
		return BlogHome{Blog: a.Blog, Page: a.Page}.Pattern(m)
	}
	return inBlogPattern(m, tagPattern+pagePatternOf(a.Page))
}

// Pattern implements Address.
func (a Archive) Pattern(m site.Mode) string {
	return inBlogPattern(m, "/"+wordArchive+pagePatternOf(a.Page))
}

// Pattern implements Address.
func (a BlogFeed) Pattern(m site.Mode) string {
	return inBlogPattern(m, tagPatternOf(a.Tag)+feedPattern)
}

// Pattern implements Address.
func (BlogSearch) Pattern(m site.Mode) string { return inBlogPattern(m, "/"+wordSearch) }

// Pattern implements Address.
func (Unlock) Pattern(m site.Mode) string { return inBlogPattern(m, "/"+wordUnlock) }

// Pattern implements Address.
func (a Reader) Pattern(site.Mode) string {
	return "/" + wordRead + tagPatternOf(a.Tag) + pagePatternOf(a.Page)
}

// Pattern implements Address.
func (ReaderFeed) Pattern(site.Mode) string { return "/" + wordRead + feedPattern }

// Pattern implements Address.
func (ReaderSearch) Pattern(site.Mode) string { return "/" + wordRead + "/" + wordSearch }

// Pattern implements Address.
func (a Sitemap) Pattern(site.Mode) string {
	if a.Part == (SitemapPart{}) {
		return "/" + sitemapFile
	}
	return "/" + sitemapStart + "{n}" + sitemapEnd
}

// Pattern implements Address.
func (Robots) Pattern(site.Mode) string { return "/" + robotsFile }

// Pattern implements Address: every redirect answers to the site's
// catch-all.
func (Redirect) Pattern(site.Mode) string { return "/" }

// inBlogPattern returns rest under /{blog} in multi mode, and as it is in
// single mode.
func inBlogPattern(m site.Mode, rest string) string {
	if m == site.ModeSingle {
		return rest
	}
	return blogPattern + rest
}

// pagePatternOf returns /page/{n}, or "" for the first page.
func pagePatternOf(p PageNumber) string {
	if p.first() {
		return ""
	}
	return pagePattern
}

// tagPatternOf returns /tag/{tag}, or "" for no tag.
func tagPatternOf(k TagKey) string {
	if k == (TagKey{}) {
		return ""
	}
	return tagPattern
}
