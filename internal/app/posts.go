// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/store"
)

// The fields the post use cases name in an InvalidError, beside FieldLang,
// which a post's language shares with a blog's.
const (
	// FieldPostTitle is a post's own title.
	FieldPostTitle Field = "post-title"
	// FieldText is a post's text, its Markdown.
	FieldText Field = "text"
	// FieldSlug is the end of a post's address.
	FieldSlug Field = "slug"
	// FieldDate is the date a writer gives a post.
	FieldDate Field = "date"
	// FieldMenu is a page's place in its blog's menu.
	FieldMenu Field = "menu"
	// FieldBlog is the blog a post is in, or moves to.
	FieldBlog Field = "blog"
)

// Edit is a post as a writer saves it: the title, text, slug, language
// and menu place as typed, each parsed here by its rule; the date as
// given; and the font, direction, kind and blog as chosen. Slug "" makes
// one from SlugBase, else from the title, and Lang "" puts the post in
// the language of the blog it is in. SlugBase, which an import gives as
// the slug of a file's name, is cleaned as a slug, and gets -2 and on
// when another post in the blog has it, or the blog's own pages use it,
// as a slug made from the title does; "" is none. Date is post.NoDate for none; a post.WallTime, read
// in the time zone of the blog the post is in when it is saved, as
// FormDate reads a form's; or a post.At. A nil Date is a bug. Menu is
// read for a page alone. Blog is the blog the post is in; the zero
// PublicID keeps it where it is, and any other blog of the writer's
// moves it there.
type Edit struct {
	Title, Text, Slug, Lang, Menu string
	SlugBase                      string
	Date                          post.DateGiven
	Font                          render.Font
	Dir                           render.Dir
	Kind                          post.Kind
	Blog                          account.PublicID
	Rich                          bool // The rich editor wrote Text. Ignored for token callers.
}

// FormDate returns the date a pad's form gives as s: post.NoDate for "",
// and otherwise a post.WallTime, s being a date and time as an HTML
// datetime-local field sends it. Any other s is an *InvalidError of
// FieldDate, Malformed, wrapping post.ErrTimeForm.
func FormDate(s string) (post.DateGiven, error) {
	if s == "" {
		return post.NoDate{}, nil
	}
	w, err := post.ParseWallTime(s)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", &InvalidError{Field: FieldDate, Reason: Malformed}, err)
	}
	return w, nil
}

// How is what a save does beside writing the working copy. The zero How
// is unspecified, which a save refuses as a bug.
type How uint8

// The ways to save.
const (
	// HowAutosave writes the working copy alone, keeping the previous
	// copy on the first rich edit as Save describes.
	HowAutosave How = iota + 1
	// HowSave writes the working copy and the post's settings, and keeps
	// the copy as a saved revision unless it is the newest revision's.
	HowSave
	// HowPublish saves as HowSave does, then publishes the post, or
	// schedules it for a future date, or updates it when published.
	HowPublish
	// HowUnpublish makes a published or scheduled post a draft, saving
	// its settings and working copy without keeping the new copy as a revision.
	HowUnpublish
)

// String returns h as a log names it: autosave, save, publish or
// unpublish; "" for any other.
func (h How) String() string {
	switch h {
	case HowAutosave:
		return "autosave"
	case HowSave:
		return "save"
	case HowPublish:
		return "publish"
	case HowUnpublish:
		return "unpublish"
	}
	return ""
}

// CreateKey is the key a pad page for a new post holds, 128 random bits,
// so that the same form sent twice makes one post. The zero CreateKey is
// none: each create without one makes a post of its own.
type CreateKey [16]byte

// CreateKeyOf returns the CreateKey of a key a program sends with a new
// post through the API, with the token whose public ID is token: the
// first 16 bytes of the SHA-256 of "api", a zero byte, token, a zero byte
// and clientKey. The prefix keeps it apart from any key a pad page draws,
// and the token keeps one program's keys apart from another's, so that
// no token finds a post another made by sending its key. The form that
// makes a token uses it too, with its account's public ID as token and
// the key the form holds.
func CreateKeyOf(token account.PublicID, clientKey string) CreateKey {
	sum := sha256.Sum256([]byte("api\x00" + token.String() + "\x00" + clientKey))
	return CreateKey(sum[:16])
}

// Created is what Posts.Create answers: the post's public ID; what a save
// of it answers; and Again, true when a post had been made under the key
// in the blog before, whatever Result holds, so that the post was not
// made by this call.
type Created struct {
	ID     account.PublicID
	Result SaveResult
	Again  bool
}

// PublishArgs are the arguments of the job that publishes a scheduled
// post at its time: the post's ID alone, never its text or title. A
// post scheduled again gets a job of its own, whatever waits: the job
// queued for an earlier time finds the post due later, and does nothing.
type PublishArgs struct {
	Post post.ID `json:"post"`
}

// Kind returns publish-post, the kind River runs the publishing worker
// for.
func (PublishArgs) Kind() string { return "publish-post" }

// PostsDeps is what NewPosts builds Posts from, each required: the store
// its transactions run in; Renderer, which draws each revision kept;
// Blogs, whose time zones a writer's dates are read in; Shares, through
// which a share link's preview finds its draft; Jobs, which
// queues a scheduled post's publishing, the job that draws a post
// again and the job that indexes its working copy; and Clock and Rand,
// which must be safe for concurrent use, as crypto/rand's Reader is,
// and give the times of saves and the public IDs of new posts; and Base,
// the site's address, which names the objects a change sends to other
// servers. MailOn is whether the site sends mail: a post first made
// public then has its newsletter queued, as Newsletter's settings say.
type PostsDeps struct {
	Store    *store.Store
	Renderer *Renderer
	Blogs    *Blogs
	Shares   *Shares
	Jobs     Jobs
	Clock    func() time.Time
	Rand     io.Reader
	Base     config.BaseURL
	MailOn   bool
}

// Posts writes, saves, publishes, moves, reads and deletes a writer's
// posts and pages, each change in one write transaction. Every method
// that names a post finds it through ownedPost, and every blog through
// ownedBlog, so a post or blog of another account and none at all are
// the same *NotFoundError. Its methods are safe for concurrent use. The zero
// Posts has no database: its methods return an error.
type Posts struct {
	store    *store.Store
	renderer *Renderer
	zones    Zones
	shares   *Shares
	jobs     Jobs
	clock    func() time.Time
	rnd      io.Reader
	// send queues what a change of a post sends to other servers.
	send sender
	// beforeWrite, nil but in tests, runs once a save has read and drawn
	// what it needs, just before its write transaction begins.
	beforeWrite func()
	// afterDraw, nil but in tests, runs each time a preview has drawn a
	// working copy, before it keeps the render: where a change made
	// meanwhile lands.
	afterDraw func()
	// afterKeep, nil but in tests, runs each time a preview has kept a
	// working copy's render, once its write has committed.
	afterKeep func()
	// afterBlogDraw, nil but in tests, runs each time a preview has drawn
	// its blog's texts again, before the write that keeps them.
	afterBlogDraw func()
}

// NewPosts returns the Posts d describes, or an error naming each of d's
// fields that is missing.
func NewPosts(d PostsDeps) (*Posts, error) {
	var errs []error
	if d.Store.DB() == nil {
		errs = append(errs, errors.New("app.NewPosts was given a store that store.Open did not return, "+bug))
	}
	missing := func(what string) {
		errs = append(errs, fmt.Errorf("app.NewPosts was given no %s, %s", what, bug))
	}
	if d.Renderer == nil {
		missing("Renderer")
	}
	if d.Blogs.Made() != nil {
		missing("Blogs")
	}
	if d.Shares.Made() != nil {
		missing("Shares")
	}
	if d.Jobs == nil {
		missing("Jobs")
	}
	if d.Clock == nil {
		missing("clock")
	}
	if d.Rand == nil {
		missing("random source")
	}
	if d.Base == (config.BaseURL{}) {
		missing("base URL")
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &Posts{
		store: d.Store, renderer: d.Renderer, zones: d.Blogs.zones, shares: d.Shares, jobs: d.Jobs, clock: d.Clock,
		rnd: d.Rand, send: newSender(d.Jobs, d.Base, d.Renderer, d.MailOn, d.Rand),
	}, nil
}

// Made returns nil for Posts that NewPosts made, and an error for any
// other, the zero Posts and a nil one among them.
func (p *Posts) Made() error {
	if p == nil || p.store == nil {
		return errors.New("app.Posts was used without app.NewPosts, " + bug)
	}
	return nil
}

// PostView is a post as the pad shows it: the post; its working copy, as
// a WorkingCopy, with its date in its blog's zone; the zone; whether it
// is overdue, scheduled for a time that has passed; whether its working
// copy differs from the copy its readers see, or, scheduled, will see;
// and whether its date is after now, so that publishing it schedules it.
// Email is whether the pad links to the post's email page. BlogName is
// the name of the blog the post is in, which its public address holds.
// MathsFailed and DisplayTitle are what a render drew of it: how many
// maths expressions it could not draw, and its display title, "" for
// none. They come from the render kept of its working copy while that is
// of the copy's version, and otherwise from its newest revision; 0 and ""
// when it has neither. Reading a PostView draws nothing.
type PostView struct {
	Post         post.Post
	Copy         WorkingCopy
	Zone         blog.TimeZone
	Overdue      bool
	Changed      bool
	Future       bool
	Email        bool
	BlogName     blog.Name
	MathsFailed  int
	DisplayTitle string
}

// PostItem is a post as the list of a blog's posts shows it: its public
// ID, kind and state; its title, its own or its newest revision's
// display title, "" for none, which the list shows as Untitled; its date,
// the writer's or, when it has none, when it first went public, the zero
// time for none; when its working copy was last saved; its place in the
// menu, a page's; whether it is overdue; and whether its working copy
// differs from the copy its readers see, or, scheduled, will see; and
// whether the list links to its email page.
type PostItem struct {
	PublicID account.PublicID
	Kind     post.Kind
	State    post.State
	Title    string
	Date     time.Time
	Saved    time.Time
	Menu     post.MenuPlace
	Overdue  bool
	Changed  bool
	Email    bool
}

// BlogPosts are a page of each group of a blog's posts and pages, as its
// list shows them: its draft posts, the last saved first; its scheduled
// posts, the soonest first; its published posts, by date, the latest
// first; and its pages, in any state, by their place in the menu.
type BlogPosts struct {
	Drafts, Scheduled, Published, Pages PostGroup
}

// PostGroup is a page of one group of a blog's posts: PostsListPageSize
// posts at most, in the group's order, and whether a page after it
// holds more.
type PostGroup struct {
	Posts []PostItem
	Older More
}

// GroupPages are the page of each group of a blog's posts that its list
// shows. The zero GroupPages shows the first page of each.
type GroupPages struct {
	Drafts, Scheduled, Published, Pages address.PageNumber
}

// PostsListPageSize is how many posts a page of each group of a blog's
// list of posts shows.
const PostsListPageSize = 50
