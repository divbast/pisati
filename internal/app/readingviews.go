// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"errors"
	"time"

	"github.com/pisati-platform/pisati/internal/core/access"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/core/site"
)

// The sizes of a blog's lists, and how long a reader's request waits for
// the posts it shows to be drawn again.
const (
	// HomePageSize is how many posts a page of a blog's home or of a tag
	// shows.
	HomePageSize = 10
	// ArchivePageSize is how many posts a page of a blog's archive lists.
	ArchivePageSize = 500
	// StaleRenderLimit is how long a reader's request waits for the
	// stale renders its page shows to be drawn again, before it answers
	// ErrRenderBusy.
	StaleRenderLimit = 5 * time.Second
)

// ErrRenderBusy is a reader's request whose page shows a render being
// drawn again, which did not end within StaleRenderLimit. The draw goes
// on, and the page is served once it ends: the reader asks again later.
var ErrRenderBusy = errors.New("the page's posts are being drawn again, and were not ready in time")

// Surface is where a reader asks from. The zero Surface is SurfaceWeb.
type Surface uint8

// The surfaces.
const (
	// SurfaceWeb is the website, whose read rule is access.ReadBlog.
	SurfaceWeb Surface = iota
	// SurfaceGopher is the Gopher server, whose read rule is
	// access.ReadGopher: nobody is more than a stranger there, and
	// nothing is unlocked.
	SurfaceGopher
)

// Asking is who asks to read a blog: Who, the unlock token their browser
// holds for that blog, the zero Token for none, and Via, where they ask
// from. Via SurfaceGopher, Who and Unlock are not read, and Who may be
// nil.
type Asking struct {
	Who    access.Asker
	Unlock auth.Token
	Via    Surface
}

// LockedError is a page of a password blog the asker has not unlocked: they
// type its password at its unlock form first. It names the blog and
// nothing else of it.
type LockedError struct {
	Blog blog.Name
}

// Error says the blog asks for its password, naming none of it.
func (*LockedError) Error() string { return "the blog asks for its password" }

// MovedError is a page that is now at the address To: a post's old address,
// sent on to where the post is now, or an unlock form whose blog the
// asker may read already, sent on to its home.
type MovedError struct {
	To address.Address
}

// Error says the page moved, naming neither address.
func (*MovedError) Error() string { return "the page is at another address now" }

// Frame is what every page of a blog shows around its posts, and how it
// may be served: the blog as its pages show it, its facts as the read
// rule saw them, the site's settings, the rule's answer, and when any of
// it last changed: the newest of the blog's settings, the site's, the
// pages in its menu, what the page shows, and when this Pisati started.
// Changed is Modified without when this Pisati started: when what the
// page shows last changed.
type Frame struct {
	Blog     BlogPage
	Facts    access.Blog
	Site     site.Settings
	Allowed  access.Allowed
	Modified time.Time
	Changed  time.Time
}

// SubscribeOffer is how a blog's pages offer subscriptions to the reader
// who asks. The zero SubscribeOffer is SubscribeNone.
type SubscribeOffer uint8

// The offers.
const (
	// SubscribeNone offers nothing: the blog does not offer subscriptions,
	// or, on a members-only site, the asker is no member.
	SubscribeNone SubscribeOffer = iota
	// SubscribeByAddress offers the form that takes an address.
	SubscribeByAddress
	// SubscribeAsMember offers a member of a members-only site to
	// subscribe with their account's confirmed address.
	SubscribeAsMember
	// SubscribeAddAddress tells a member of a members-only site whose
	// account has no confirmed address to add one first.
	SubscribeAddAddress
)

// Subscribing is how a blog's pages offer subscriptions: Offer, and Owner,
// the username of the blog's owner, who sees the addresses that
// subscribe; "" with SubscribeNone.
type Subscribing struct {
	Offer SubscribeOffer
	Owner string
}

// More is whether a list has an older page. The zero More is NoMore.
type More uint8

// The two answers.
const (
	// NoMore is a list's last page.
	NoMore More = iota
	// HasMore is a list with an older page after this one.
	HasMore
)

// PublicPost is a published post, or a page, as its readers see it: its
// public revision. Date is the writer's date or, with none, FirstPublic,
// in the blog's time zone; Changed is when the public revision was saved;
// Excerpt is the render up to its <!--more--> mark, and zero for a post
// with none.
type PublicPost struct {
	ID                         account.PublicID
	Slug                       post.Slug
	Kind                       post.Kind
	Title                      string
	Font                       render.Font
	Lang                       string
	Dir                        render.Dir
	Date, FirstPublic, Changed time.Time
	Summary                    string
	Render                     PostRender
	Excerpt                    StoredHTML
	// Likes and Boosts are how many accounts of the fediverse liked and
	// boosted the post's current object, and Counted is when either last
	// changed. They are read for a post's own page alone, and for a blog
	// on the fediverse; elsewhere they are zero.
	Likes, Boosts int
	Counted       time.Time
	// Object is the address of the post's current ActivityPub object, read
	// on the same terms; "" for none.
	Object string
}

// HomePage is a page of a blog's home: its posts in the blog's order,
// this page's number, and whether an older page follows.
type HomePage struct {
	Frame
	Posts []PublicPost
	Page  address.PageNumber
	Older More
}

// TagPage is a page of a blog's posts with one tag: the tag's key and the
// tag as a post shown writes it, the posts in the blog's order, this
// page's number, and whether an older page follows.
type TagPage struct {
	Frame
	Tag     address.TagKey
	Written string
	Posts   []PublicPost
	Page    address.PageNumber
	Older   More
}

// PostPage is a post's or a page's own page: the post and, in a novel,
// the posts before and after it.
type PostPage struct {
	Frame
	Post           PublicPost
	Previous, Next Neighbour
}

// Neighbour is the post before or after another in a novel: its title,
// its own or else its display title, its slug, and the language and
// direction of its public revision, which its title is written in. The
// zero Neighbour is none.
type Neighbour struct {
	Title string
	Slug  post.Slug
	Lang  string
	Dir   render.Dir
}

// ArchivePage is a page of a blog's archive: its posts by year, in the
// blog's order, this page's number, and whether an older page follows.
type ArchivePage struct {
	Frame
	Years []ArchiveYear
	Page  address.PageNumber
	Older More
}

// ArchiveYear is the posts of one year of an archive's page, in the
// blog's time zone.
type ArchiveYear struct {
	Year  int
	Items []ArchiveItem
}

// ArchiveItem is a post as an archive lists it: its title, its own or else
// its display title, its slug, the language and direction of its public
// revision, which its title is written in, and its date, the writer's or
// else when it first went public, in the blog's time zone.
type ArchiveItem struct {
	Title string
	Slug  post.Slug
	Lang  string
	Dir   render.Dir
	Date  time.Time
}
