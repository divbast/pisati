// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package address

import (
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/closed"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/core/site"
)

// maxSegments is the most segments a reading address has, as in
// /<blog>/tag/<tag>/page/<n>.
const maxSegments = 5

// The fixed words of the addresses.
const (
	wordArchive = "archive"
	wordFeed    = "feed"
	wordPage    = "page"
	wordRead    = "read"
	wordSearch  = "search"
	wordTag     = "tag"
	wordUnlock  = "unlock"
	robotsFile  = "robots.txt"
	sitemapFile = "sitemap.xml"
	// A numbered sitemap file is sitemapStart, its number, then
	// sitemapEnd.
	sitemapStart = "sitemap-"
	sitemapEnd   = ".xml"
)

// TagKey is a tag as its addresses name it: the key render.TagKey gives
// every spelling of the tag, of 1 to MaxTagKeyRunes characters. The
// zero TagKey is no tag.
type TagKey struct {
	key string
}

// ParseTagKey returns s as a TagKey and true when s is a key a hashtag
// may have: 1 to MaxTagKeyRunes characters that render.TagKey leaves
// as they are, each a letter, a mark, a decimal digit or an underscore, as
// a hashtag's are, or a middle dot or a space, which NFKC makes of some
// letters, as in the keys of #ŀ and #ﷺ; with no space at the end and
// none after another. It returns no tag and false for any other s, so no
// control, format or bidi character and no slash can name a tag.
func ParseTagKey(s string) (TagKey, bool) {
	if s == "" || utf8.RuneCountInString(s) > MaxTagKeyRunes || !keyText(s) || render.TagKey(s) != s {
		return TagKey{}, false
	}
	return TagKey{key: s}, true
}

// keyText reports whether s, which is not empty, holds only the
// characters of a hashtag's key, with no space at its end and none after
// another.
func keyText(s string) bool {
	if !utf8.ValidString(s) || strings.HasSuffix(s, " ") || strings.Contains(s, "  ") {
		return false
	}
	for _, r := range s {
		if !unicode.IsLetter(r) && !unicode.IsMark(r) && !unicode.Is(unicode.Nd, r) && !strings.ContainsRune(keyExtras, r) {
			return false
		}
	}
	return true
}

// keyExtras are the characters a hashtag's key may hold beyond a
// hashtag's own: the underscore, and the middle dot and space NFKC
// makes of some letters.
const keyExtras = "_\u00B7 "

// String returns the key; "" for no tag.
func (k TagKey) String() string {
	return k.key
}

// ParseFeedFormat returns the FeedFormat that String spells as s and
// true, or FeedAtom and false for any other s, "" included.
func ParseFeedFormat(s string) (FeedFormat, bool) {
	return closed.Parse(s, FeedAtom)
}

// PageNumberOf returns page n and true for n from 1 to MaxPage, and the
// first page and false for any other n.
func PageNumberOf(n int) (PageNumber, bool) {
	switch {
	case n == 1:
		return PageNumber{}, true
	case n < 1 || n > MaxPage:
		return PageNumber{}, false
	}
	return PageNumber{n: n}, true
}

// ParsePageNumber returns the page s names and true: 1 for the first
// page, or 2 to MaxPage, in plain decimal digits with no leading zero. It
// returns the first page and false for any other s. It reads the page of
// an address, and of a query's page parameter.
func ParsePageNumber(s string) (PageNumber, bool) {
	n, ok := plainNumber(s, MaxPage)
	if !ok {
		return PageNumber{}, false
	}
	return PageNumberOf(n)
}

// SitemapPartOf returns file n and true for n from 1 to MaxSitemapPart,
// and the sitemap itself and false for any other n.
func SitemapPartOf(n int) (SitemapPart, bool) {
	if n < 1 || n > MaxSitemapPart {
		return SitemapPart{}, false
	}
	return SitemapPart{n: n}, true
}

// Parse returns the reading address path names in mode m, and true. path
// is a request's path as it came, escaped, as url.URL's EscapedPath gives
// it: Parse splits it on / and unescapes each segment itself, so an
// escaped slash never splits one. own is the blog at the site's root in
// single mode, and the zero Name while there is none, when no blog's
// address parses; multi mode ignores it.
//
// A path that is another form of an address gives a Redirect to it: a
// blog's name with no slash after it in multi mode, a post's slug with
// one, a first page that names its number 1, and a tag spelt otherwise
// than as its key. Parse returns nil and false for every other path: one
// with a blog name blog.ParseName refuses or spells otherwise, a slug
// post.ParseSlug refuses or spells otherwise, a page that is not 1 to
// MaxPage or a sitemap file that is not 1 to MaxSitemapPart in plain
// digits, a segment that does not unescape or that holds a slash, a
// byte that is not UTF-8 or a control character, and anything else.
func Parse(m site.Mode, own blog.Name, path string) (Address, bool) {
	segs, ok := segments(path)
	if !ok {
		return nil, false
	}
	if len(segs) == 1 {
		if a, ok := siteFile(segs[0]); ok {
			return a, true
		}
	}
	var r reading
	switch m {
	case site.ModeMulti:
		r = multi(segs)
	case site.ModeSingle:
		if own == (blog.Name{}) {
			return nil, false
		}
		r = inBlog(own, segs)
	default:
		return nil, false
	}
	switch {
	case !r.ok:
		return nil, false
	case r.redirect:
		return Redirect{To: r.a}, true
	}
	return r.a, true
}

// reading is what a path names: an address in its one form, and whether
// the path was another form of it, which redirects there; or, with ok
// false, nothing.
type reading struct {
	a        Address
	redirect bool
	ok       bool
}

// found returns a reading of a.
func found(a Address) reading {
	return reading{a: a, ok: true}
}

// segments returns path's segments after its leading slash, unescaped,
// and true; or false when path does not start with a slash, has more than
// maxSegments segments, or holds a segment that does not unescape, holds
// a slash once unescaped, or is not text.
func segments(path string) ([]string, bool) {
	rest, ok := strings.CutPrefix(path, "/")
	if !ok {
		return nil, false
	}
	// One past the most, so that a longer path is seen and refused without
	// splitting all of it.
	segs := strings.SplitN(rest, "/", maxSegments+1)
	if len(segs) > maxSegments {
		return nil, false
	}
	for i, s := range segs {
		u, err := url.PathUnescape(s)
		if err != nil || strings.Contains(u, "/") || !segmentText(u) {
			return nil, false
		}
		segs[i] = u
	}
	return segs, true
}

// segmentText reports whether s is UTF-8 with no control character.
func segmentText(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsFunc(s, unicode.IsControl)
}

// siteFile returns the address of the site's file named name: the
// robots.txt or a sitemap file.
func siteFile(name string) (Address, bool) {
	switch name {
	case robotsFile:
		return Robots{}, true
	case sitemapFile:
		return Sitemap{}, true
	}
	digits, ok := strings.CutPrefix(name, sitemapStart)
	if !ok {
		return nil, false
	}
	if digits, ok = strings.CutSuffix(digits, sitemapEnd); !ok {
		return nil, false
	}
	n, ok := plainNumber(digits, MaxSitemapPart)
	if !ok {
		return nil, false
	}
	part, ok := SitemapPartOf(n)
	return Sitemap{Part: part}, ok
}

// multi reads segs in multi mode: the site's front page, the reader's
// addresses, or a blog's under its name.
func multi(segs []string) reading {
	switch {
	case len(segs) == 1 && segs[0] == "":
		return found(Root{})
	case segs[0] == wordRead:
		return readerAddress(segs[1:])
	}
	b, ok := name(segs[0])
	if !ok {
		return reading{}
	}
	if len(segs) == 1 {
		return reading{a: BlogHome{Blog: b}, redirect: true, ok: true}
	}
	return inBlog(b, segs[1:])
}

// readerAddress reads segs, those after /read.
func readerAddress(segs []string) reading {
	switch {
	case len(segs) == 0:
		return found(Reader{})
	case len(segs) == 1 && segs[0] == wordSearch:
		return found(ReaderSearch{})
	case len(segs) == 2 && segs[0] == wordFeed:
		f, ok := ParseFeedFormat(segs[1])
		return reading{a: ReaderFeed{Format: f}, ok: ok}
	}
	l, ok := listOf(segs)
	if !ok || l.feed {
		return reading{}
	}
	return reading{a: Reader{Tag: l.tag, Page: l.page}, redirect: l.redirect, ok: true}
}

// inBlog reads segs, the segments of an address in blog b after its
// name, or all of them in single mode.
func inBlog(b blog.Name, segs []string) reading {
	if len(segs) == 1 {
		switch segs[0] {
		case "":
			return found(BlogHome{Blog: b})
		case wordArchive:
			return found(Archive{Blog: b})
		case wordSearch:
			return found(BlogSearch{Blog: b})
		case wordUnlock:
			return found(Unlock{Blog: b})
		}
		s, ok := slug(segs[0])
		return reading{a: Post{Blog: b, Slug: s}, ok: ok}
	}
	if len(segs) == 2 && segs[1] == "" {
		s, ok := slug(segs[0])
		return reading{a: Post{Blog: b, Slug: s}, redirect: true, ok: ok}
	}
	if segs[0] == wordArchive {
		if len(segs) != 3 || segs[1] != wordPage {
			return reading{}
		}
		p, redirect, ok := page(segs[2])
		return reading{a: Archive{Blog: b, Page: p}, redirect: redirect, ok: ok}
	}
	l, ok := listOf(segs)
	switch {
	case !ok:
		return reading{}
	case l.feed:
		return reading{a: BlogFeed{Blog: b, Tag: l.tag, Format: l.format}, redirect: l.redirect, ok: true}
	case l.tag == TagKey{}:
		return reading{a: BlogHome{Blog: b, Page: l.page}, redirect: l.redirect, ok: true}
	}
	return reading{a: Tag{Blog: b, Tag: l.tag, Page: l.page}, redirect: l.redirect, ok: true}
}

// list is a list of posts, with or without a tag, as a page of it or as
// its feed.
type list struct {
	tag      TagKey
	page     PageNumber
	feed     bool
	format   FeedFormat
	redirect bool
}

// listOf reads segs as a list, with the tag first when there is one:
// [tag <t>], then [page <n>] or [feed <f>] or nothing. With no tag, it
// needs one of the others.
func listOf(segs []string) (list, bool) {
	var l list
	if len(segs) >= 2 && segs[0] == wordTag {
		t, redirect, ok := tag(segs[1])
		if !ok {
			return list{}, false
		}
		l.tag, l.redirect = t, redirect
		segs = segs[2:]
		if len(segs) == 0 {
			return l, true
		}
	}
	if len(segs) != 2 {
		return list{}, false
	}
	switch segs[0] {
	case wordPage:
		p, redirect, ok := page(segs[1])
		l.page, l.redirect = p, l.redirect || redirect
		return l, ok
	case wordFeed:
		f, ok := ParseFeedFormat(segs[1])
		l.feed, l.format = true, f
		return l, ok
	}
	return list{}, false
}

// name returns s as a blog's name, when it is one spelt as ParseName
// spells it.
func name(s string) (blog.Name, bool) {
	n, err := blog.ParseName(s)
	if err != nil || n.String() != s {
		return blog.Name{}, false
	}
	return n, true
}

// slug returns s as a post's slug, when it is one spelt as ParseSlug
// spells it.
func slug(s string) (post.Slug, bool) {
	sl, err := post.ParseSlug(s)
	if err != nil || sl.String() != s {
		return post.Slug{}, false
	}
	return sl, true
}

// page returns the page s names, and whether s is 1, whose one form has
// no number.
func page(s string) (PageNumber, bool, bool) {
	p, ok := ParsePageNumber(s)
	return p, ok && p.first(), ok
}

// tag returns the tag s names, and whether s is not its key, whose one
// form is.
func tag(s string) (TagKey, bool, bool) {
	if k, ok := ParseTagKey(s); ok {
		return k, false, true
	}
	k, ok := ParseTagKey(render.TagKey(s))
	return k, ok, ok
}

// plainNumber returns s as a number and true when it is 1 to most in
// plain decimal digits with no leading zero, and false otherwise.
func plainNumber(s string, most int) (int, bool) {
	// Checking the length first keeps Atoi from reading a long run.
	if s == "" || len(s) > len(strconv.Itoa(most)) || s[0] == '0' {
		return 0, false
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil || n > most {
		return 0, false
	}
	return n, true
}
