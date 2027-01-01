// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package gophersite

import (
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/site"
)

// The fixed parts of selectors that have no web address.
const (
	// capsFile is caps.txt's selector, also asked for with a slash before
	// it.
	capsFile = "caps.txt"
	// webLinkPrefix starts the selector of a web link.
	webLinkPrefix = "URL:"
	// wordBlogs starts the selector of a later page of the top menu.
	wordBlogs = "blogs"
	// wordTags names a blog's tags menu.
	wordTags = "tags"
	// wordPage comes before a page's number.
	wordPage = "page"
	// maxSegments is the most segments a selector of a web address or a
	// tags menu has, as in /<blog>/tag/<tag>/page/<n>.
	maxSegments = 5
)

// Place is what a selector names: Top, Web, Tags, CapsFile or WebLink.
//
//sumtype:decl
type Place interface {
	place()
}

// Top is a page of the top menu of a multi-user site, which lists its
// blogs. In single mode it is the site before its blog exists.
type Top struct {
	Page address.PageNumber
}

// Web is a place that has a web address: a blog, a post, a tag, an
// archive, a search, and the addresses the web alone serves, such as
// feeds, which the caller answers as not found. It is never a
// Redirect, nor in multi mode the site's Root, which is Top.
type Web struct {
	Address address.Address
}

// Tags is a page of a blog's tags menu, which the web does not have.
// Single mode ignores its blog.
type Tags struct {
	Blog blog.Name
	Page address.PageNumber
}

// CapsFile is caps.txt, which tells a client how the server's selectors
// are built.
type CapsFile struct{}

func (Top) place()      {}
func (Web) place()      {}
func (Tags) place()     {}
func (CapsFile) place() {}
func (WebLink) place()  {}

// ParseSelector returns the place selector s names in mode m, and true.
// own is the blog at the site's root in single mode, or the zero Name
// while there is none; multi mode ignores it.
//
// caps.txt, with or without a slash before it, and a URL: selector are
// read first, so no blog can take their place. The empty selector is
// "/". Another spelling of a web address, which the web redirects, is
// the place itself. ParseSelector returns nil and false for every
// selector that names nothing: a web address address.Parse refuses, a
// URL: selector WebLinkTo refuses, a page number out of range, and a
// segment that is not UTF-8 or holds a control character once decoded.
func ParseSelector(m site.Mode, own blog.Name, s string) (Place, bool) {
	switch {
	case s == capsFile || s == "/"+capsFile:
		return CapsFile{}, true
	case strings.HasPrefix(s, webLinkPrefix):
		l, ok := parseWebLink(strings.TrimPrefix(s, webLinkPrefix))
		if !ok {
			return nil, false
		}
		return l, true
	case m != site.ModeMulti && m != site.ModeSingle:
		return nil, false
	case s == "":
		s = "/"
	}
	segs, ok := decodeSegments(s)
	if !ok {
		return nil, false
	}
	if p, ok, fixed := fixedPlace(m, own, segs); fixed {
		return p, ok
	}
	return webPlace(m, own, segs)
}

// webPlace reads segs, which are no fixed place, as a web address of the
// site: the top menu for the root, a Web for any other. With no blog at the
// root in single mode, only the root is a place.
func webPlace(m site.Mode, own blog.Name, segs []string) (Place, bool) {
	if m == site.ModeSingle && own == (blog.Name{}) {
		if len(segs) == 1 && segs[0] == "" {
			return Top{}, true
		}
		return nil, false
	}
	a, ok := address.Parse(m, own, escapedPath(segs))
	if !ok {
		return nil, false
	}
	if r, isRedirect := a.(address.Redirect); isRedirect {
		a = r.To
	}
	if _, isRoot := a.(address.Root); isRoot {
		return Top{}, true
	}
	return Web{Address: a}, true
}

// Selector returns the one selector of p in mode m, which ParseSelector
// reads back as p. Top's first page is "/".
//
// A place ParseSelector never gives is a bug in its caller, and Selector
// panics on it: a nil Place, the zero WebLink, Tags with the zero blog
// Name in multi mode, and a Web whose address address.Path panics on.
func Selector(m site.Mode, p Place) string {
	switch p := p.(type) {
	case Top:
		if p.Page == (address.PageNumber{}) {
			return "/"
		}
		return "/" + wordBlogs + "/" + wordPage + "/" + strconv.Itoa(p.Page.Number())
	case Web:
		return plainPath(address.Path(m, p.Address))
	case Tags:
		return tagsSelector(m, p)
	case CapsFile:
		return capsFile
	case WebLink:
		if !p.valid() {
			panic("gophersite: the WebLink was not made by WebLinkTo, which is a bug in Pisati")
		}
		return webLinkPrefix + p.u.String()
	}
	panic("gophersite: the Place is nil or not one of gophersite's places, which is a bug in Pisati")
}

// tagsSelector returns the selector of a page of a blog's tags menu.
func tagsSelector(m site.Mode, p Tags) string {
	s := "/" + wordTags
	if m != site.ModeSingle {
		if p.Blog == (blog.Name{}) {
			panic("gophersite: a tags menu in multi mode has no blog name, which is a bug in Pisati")
		}
		s = "/" + encodeSegment(p.Blog.String()) + s
	}
	if p.Page != (address.PageNumber{}) {
		s += "/" + wordPage + "/" + strconv.Itoa(p.Page.Number())
	}
	return s
}

// fixedPlace reads the places that have no web address: a later page of
// the top menu, in multi mode, and a blog's tags menu. fixed is whether
// segs has the form of one, whether or not it names one.
func fixedPlace(m site.Mode, own blog.Name, segs []string) (p Place, ok, fixed bool) {
	if m == site.ModeMulti && segs[0] == wordBlogs {
		p, ok = topMenuPage(segs)
		return p, ok, true
	}
	b, rest := own, segs
	if m == site.ModeMulti {
		if len(segs) < 2 {
			return nil, false, false
		}
		n, err := blog.ParseName(segs[0])
		if err != nil || n.String() != segs[0] {
			return nil, false, false
		}
		b, rest = n, segs[1:]
	}
	if rest[0] != wordTags {
		return nil, false, false
	}
	p, ok = tagsMenuPlace(b, rest)
	return p, ok, true
}

// topMenuPage reads segs, which start with the top menu's word, as a later
// page of the top menu.
func topMenuPage(segs []string) (Place, bool) {
	if len(segs) != 3 || segs[1] != wordPage {
		return nil, false
	}
	n, ok := address.ParsePageNumber(segs[2])
	if !ok {
		return nil, false
	}
	return Top{Page: n}, true
}

// tagsMenuPlace reads rest, which starts with the tags word, as a page of
// blog b's tags menu.
func tagsMenuPlace(b blog.Name, rest []string) (Place, bool) {
	switch {
	case b == (blog.Name{}):
		return nil, false
	case len(rest) == 1:
		return Tags{Blog: b}, true
	case len(rest) != 3 || rest[1] != wordPage:
		return nil, false
	}
	n, ok := address.ParsePageNumber(rest[2])
	if !ok {
		return nil, false
	}
	return Tags{Blog: b, Page: n}, true
}

// decodeSegments returns the segments of s after its leading slash, each
// decoded, and true; or false when s has no leading slash, has more than
// maxSegments segments, or holds a segment that is not UTF-8 or holds a
// control character once decoded.
func decodeSegments(s string) ([]string, bool) {
	rest, ok := strings.CutPrefix(s, "/")
	if !ok {
		return nil, false
	}
	segs := strings.SplitN(rest, "/", maxSegments+1)
	if len(segs) > maxSegments {
		return nil, false
	}
	for i, seg := range segs {
		d := decodeSegment(seg)
		if !utf8.ValidString(d) || strings.ContainsFunc(d, unicode.IsControl) {
			return nil, false
		}
		segs[i] = d
	}
	return segs, true
}

// decodeSegment decodes each valid %XX in seg; a "%" that is not
// followed by two hexadecimal digits stands for itself.
func decodeSegment(seg string) string {
	if !strings.Contains(seg, "%") {
		return seg
	}
	var b strings.Builder
	for i := 0; i < len(seg); i++ {
		if seg[i] == '%' && i+2 < len(seg) && isHex(seg[i+1]) && isHex(seg[i+2]) {
			b.WriteByte(unhex(seg[i+1])<<4 | unhex(seg[i+2]))
			i += 2
			continue
		}
		b.WriteByte(seg[i])
	}
	return b.String()
}

// isHex reports whether c is a hexadecimal digit.
func isHex(c byte) bool {
	return ('0' <= c && c <= '9') || ('a' <= c && c <= 'f') || ('A' <= c && c <= 'F')
}

// unhex returns the value of the hexadecimal digit c.
func unhex(c byte) byte {
	switch {
	case c <= '9':
		return c - '0'
	case c <= 'F':
		return c - 'A' + 10
	}
	return c - 'a' + 10
}

// escapedPath returns segs as a path escaped as address.Parse reads it.
func escapedPath(segs []string) string {
	escaped := make([]string, len(segs))
	for i, s := range segs {
		escaped[i] = url.PathEscape(s)
	}
	return "/" + strings.Join(escaped, "/")
}

// plainPath returns path, escaped as address.Path writes it, as a
// selector: each segment decoded and written with encodeSegment.
func plainPath(path string) string {
	segs := strings.Split(path, "/")
	for i, s := range segs {
		u, err := url.PathUnescape(s)
		if err != nil {
			panic("gophersite: address.Path wrote a segment that does not unescape, which is a bug in Pisati")
		}
		segs[i] = encodeSegment(u)
	}
	return strings.Join(segs, "/")
}

// encodeSegment writes a segment's text as a selector holds it: "%" as
// "%25" and "/" as "%2F", and every other character as it is.
func encodeSegment(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "%", "%25"), "/", "%2F")
}
