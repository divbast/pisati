// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"net/http"
	"strconv"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// frameView is what a blog's frame shows around a page of it: the
// blog's header, and the area's look.
type frameView struct {
	// home is the address of the blog's home, and title its title, which
	// is the page's h1 when titleHeading is.
	home, title  string
	titleHeading bool
	description  app.StoredHTML
	// menu is the blog's pages; archive and search the addresses of its
	// archive and its search, "" for a page that shows neither.
	menu            []menuItem
	archive, search string
	// query is the text typed into the search, which its box holds on
	// the search's own page, "" elsewhere.
	query string
	// area is the class of the area's width; scheme the blog's default
	// scheme, as the area's data-scheme gives it, "" when the reader chose
	// a theme or it follows the system; lang and dir are the blog's.
	area, scheme, lang, dir string
	// name is the blog's name, which the Follow form posts, and handle its
	// handle on the fediverse, "" for a blog that is not on it, which then
	// shows no handle and no form; follow is the form's state.
	name, handle string
	follow       followView
	// subscribe is the subscribe form its footer shows, none for a page
	// that offers none.
	subscribe subscribeView
}

// followView is the Follow form's state: the text typed back into its
// field, and the problem to say first, "" for none, with whether it is
// the typed text that is the problem, so that its field is marked.
type followView struct {
	typed, problem string
	invalid        bool
}

// frameTitle is how a blog's frame shows the blog's title. The zero
// frameTitle is framePlain.
type frameTitle uint8

// The ways the frame shows the title.
const (
	// framePlain shows it in a paragraph, as every page does whose h1 is
	// its own.
	framePlain frameTitle = iota
	// frameHeading makes it the page's h1, as the blog's home does.
	frameHeading
)

// menuItem is a page in a blog's menu, and tagItem a post's tag: what a
// link shows, and where it goes.
type (
	menuItem struct{ title, href, lang, dir string }
	tagItem  struct{ written, href string }
)

// frameViewOf returns the frame of the blog bp, for the reader of r, its
// title shown as how says.
func (s *Site) frameViewOf(r *http.Request, bp app.BlogPage, how frameTitle) frameView {
	l := msg.English
	b := bp.Blog
	f := frameView{
		home: address.Path(s.mode, address.BlogHome{Blog: b.Name}), title: b.Settings.Title.String(),
		titleHeading: how == frameHeading, description: bp.Description,
		archive: address.Path(s.mode, address.Archive{Blog: b.Name}),
		search:  address.Path(s.mode, address.BlogSearch{Blog: b.Name}),
		area:    render.BlogAreaClass + " width-" + b.Settings.Look.Width.String(),
		lang:    b.Settings.Lang.String(), dir: b.Settings.Dir.String(),
		name: b.Name.String(), handle: bp.Handle, subscribe: subscribeViewOf(bp, subscribeFooterID),
	}
	// A reader's own theme wins: the blog's scheme is only for a reader
	// with no theme cookie.
	if _, noTheme := r.Cookie(themeCookieName); noTheme != nil && b.Settings.Look.Scheme != blog.SchemeSystem {
		f.scheme = b.Settings.Look.Scheme.String()
	}
	for _, m := range bp.Menu {
		f.menu = append(f.menu, titledItem(l, m.Title, m.Lang, m.Dir,
			address.Path(s.mode, address.Post{Blog: b.Name, Slug: m.Slug})))
	}
	return f
}

// titledItem returns the link to href named title, a post's, in the
// post's language lang and direction dir; an untitled post's link is the
// site's word for it, in the page's language, with neither.
func titledItem(l msg.Lang, title, lang string, dir render.Dir, href string) menuItem {
	if title == "" {
		return menuItem{title: msg.Untitled(l), href: href}
	}
	return menuItem{title: title, href: href, lang: lang, dir: dir.String()}
}

// tagItems returns the tags written, of a post in the blog named b, each
// linking to its tag's page. A tag whose key no address holds, which no
// hashtag makes, is left out.
func (s *Site) tagItems(b blog.Name, written []string) []tagItem {
	out := make([]tagItem, 0, len(written))
	for _, t := range written {
		key, ok := address.ParseTagKey(render.TagKey(t))
		if !ok {
			continue
		}
		out = append(out, tagItem{written: "#" + t, href: address.Path(s.mode, address.Tag{Blog: b, Tag: key})})
	}
	return out
}

// postView is what postArticle shows of a post.
type postView struct {
	// place is where the post is shown: on its own page, or in a list.
	place postPlace
	// class, lang and dir are the article's; title its title, which is
	// hidden but for a screen reader when titleHidden, as an untitled
	// post's is; href the post's address.
	class, lang, dir string
	title            string
	titleHidden      bool
	href             string
	// date is the post's date as shown, and datetime as RFC 3339 gives
	// it, "" for none.
	date, datetime string
	// body is the post's HTML; excerpt, in a list, the part before its
	// "Read more" mark, zero for a post shown whole; signature the blog's,
	// where it follows the post. On its own page, a post that marks where
	// the subscribe form goes shows inPost there, between body and after.
	body, excerpt app.StoredHTML
	after         app.StoredHTML
	inPost        subscribeView
	signature     app.StoredHTML
	tags          []tagItem
	// likes and boosts are the post's counts as shown on its own page, ""
	// for a count of none.
	likes, boosts string
}

// postPlace is where a post is shown. The zero postPlace is postOwnPage.
type postPlace uint8

// The places a post is shown.
const (
	// postOwnPage is the post's own page, whose h1 is its title.
	postOwnPage postPlace = iota
	// postInList is a list of posts, where its title is an h2 linking to
	// it.
	postInList
)

// postViewOf returns what postArticle shows of p, a post of the blog of
// f, shown at place.
func (s *Site) postViewOf(f app.Frame, p app.PublicPost, place postPlace) postView {
	l := msg.English
	b := f.Blog.Blog
	v := postView{
		place: place, class: "post font-" + p.Font.String(), lang: p.Lang, dir: p.Dir.String(),
		title: p.Title, titleHidden: p.Title == "", href: address.Path(s.mode, address.Post{Blog: b.Name, Slug: p.Slug}),
		body: p.Render.Body.WithoutSubscribe(), tags: s.tagItems(b.Name, p.Render.Tags),
	}
	if v.titleHidden {
		v.title = displayTitle(p)
	}
	if p.Kind == post.KindPost && b.Settings.Format == blog.FormatBlog && !p.Date.IsZero() {
		v.date, v.datetime = msg.DateTimeIn(l, p.Date), p.Date.Format(time.RFC3339)
	}
	switch place {
	case postInList:
		v.excerpt = p.Excerpt.WithoutSubscribe()
	case postOwnPage:
		// A post's mark shows the form the blog's pages offer, and goes
		// when they offer none.
		if offered := subscribeViewOf(f.Blog, subscribeInPostID); offered.form != subscribeNone {
			if before, after, found := p.Render.Body.SplitSubscribe(); found {
				v.body, v.after, v.inPost = before, after, offered
			}
		}
		if signatureOn(p) {
			v.signature = f.Blog.Signature
		}
		if f.Blog.Handle != "" {
			if p.Likes > 0 {
				v.likes = msg.LikesCount(l, p.Likes)
			}
			if p.Boosts > 0 {
				v.boosts = msg.BoostsCount(l, p.Boosts)
			}
		}
	}
	return v
}

// displayTitle returns the title p is shown by where a title must be:
// its own, else its render's display title, else Untitled.
func displayTitle(p app.PublicPost) string {
	switch {
	case p.Title != "":
		return p.Title
	case p.Render.DisplayTitle != "":
		return p.Render.DisplayTitle
	}
	return msg.Untitled(msg.English)
}

// signatureOn reports whether p's own page shows the blog's signature:
// after a post that does not leave it out, and never after a page.
func signatureOn(p app.PublicPost) bool {
	return p.Kind == post.KindPost && !p.Render.SignatureHidden
}

// postViews returns each of posts, of the blog of f, as a list shows it.
func (s *Site) postViews(f app.Frame, posts []app.PublicPost) []postView {
	out := make([]postView, 0, len(posts))
	for _, p := range posts {
		out = append(out, s.postViewOf(f, p, postInList))
	}
	return out
}

// pagingView is the links from a page of a list to the pages next to it:
// newer, to the page of newer posts, and older, to the page of older
// ones, "" for none; and each one's rel, prev or next, by which page of
// the list it is.
type pagingView struct {
	newer, older       string
	newerRel, olderRel string
}

// pagingOf returns the links from page p of a list, which has a page
// after it when more says so, each page's address given by at. In a
// novel, which lists its oldest posts first, the page after holds newer
// posts; in any other blog, older ones.
func pagingOf(p address.PageNumber, more app.More, f blog.Format, at func(address.PageNumber) string) pagingView {
	var before, after string
	if n := p.Number(); n > 1 {
		prev, _ := address.PageNumberOf(n - 1)
		before = at(prev)
	}
	if more == app.HasMore {
		next, _ := address.PageNumberOf(p.Number() + 1)
		after = at(next)
	}
	if f == blog.FormatNovel {
		return pagingView{newer: after, newerRel: "next", older: before, olderRel: "prev"}
	}
	return pagingView{newer: before, newerRel: "prev", older: after, olderRel: "next"}
}

// postNavView is the links from a post in a novel to the posts before
// and after it, each zero for none.
type postNavView struct {
	previous, next menuItem
}

// archiveYearView is a year of an archive's page, and archiveItemView a
// post in it.
type (
	archiveYearView struct {
		year  string
		items []archiveItemView
	}
	archiveItemView struct {
		menuItem
		date, datetime string
	}
)

// archiveViews returns years, of the blog named b, as the archive shows
// them.
func (s *Site) archiveViews(b blog.Name, years []app.ArchiveYear) []archiveYearView {
	l := msg.English
	out := make([]archiveYearView, 0, len(years))
	for _, y := range years {
		yv := archiveYearView{year: strconv.Itoa(y.Year)}
		for _, i := range y.Items {
			yv.items = append(yv.items, archiveItemView{
				menuItem: titledItem(l, i.Title, i.Lang, i.Dir, address.Path(s.mode, address.Post{Blog: b, Slug: i.Slug})),
				date:     msg.DateTimeIn(l, i.Date), datetime: i.Date.Format(time.RFC3339),
			})
		}
		out = append(out, yv)
	}
	return out
}
