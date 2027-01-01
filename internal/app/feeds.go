// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"html"
	"net/url"
	"slices"
	"time"

	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/access"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/feed"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// The sizes of the feeds.
const (
	// FeedEntries is how many entries a blog's feed, and a tag's, holds.
	FeedEntries = 20
	// ReaderFeedEntries is how many entries the reader's feed holds.
	ReaderFeedEntries = 50
)

// idPath is where the IDs of feeds and entries sit under the site's base
// URL. Nothing is served there.
const idPath = "/_/id/"

// FeedDoc is a document a feed reader or a crawler reads: its bytes, its
// media type, when what it holds last changed, and what it tells search
// engines.
type FeedDoc struct {
	Body     []byte
	Type     string
	Modified time.Time
	Robots   access.Robots
}

// FeedsDeps is what NewFeeds builds a Feeds from: the reading use cases,
// through which the database and the renderer are reached; the site's
// mode and base URL; and the visitor text the feeds hold, which
// cmd/pisati gives from msg: the name of the link to the rest of an
// excerpt, and the reader's feed's title, of the site's name.
type FeedsDeps struct {
	Reading     *Reading
	Mode        site.Mode
	Base        config.BaseURL
	ReadTheRest string
	ReaderTitle func(siteName string) string
}

// Feeds writes the Atom and RSS feeds: a blog's, a tag's and the
// reader's. Each asks the read rule; none exists on a members-only site.
// It is safe for concurrent use.
type Feeds struct {
	reading     *Reading
	mode        site.Mode
	base        config.BaseURL
	readTheRest string
	readerTitle func(string) string
}

// NewFeeds returns the Feeds d describes, or an error naming each of d's
// fields that is missing or none of its values.
func NewFeeds(d FeedsDeps) (*Feeds, error) {
	var errs []error
	if err := d.Reading.Made(); err != nil {
		errs = append(errs, fmt.Errorf("app.NewFeeds was given no Reading: %w", err))
	}
	if err := modeKnown(d.Mode); err != nil {
		errs = append(errs, fmt.Errorf("app.NewFeeds: %w", err))
	}
	if d.Base == (config.BaseURL{}) {
		errs = append(errs, errors.New("app.NewFeeds was given no base URL (the zero BaseURL), "+bug))
	}
	if d.ReadTheRest == "" {
		errs = append(errs, errors.New("app.NewFeeds was given no text for the link to read the rest, "+bug))
	}
	if d.ReaderTitle == nil {
		errs = append(errs, errors.New("app.NewFeeds was given nothing to title the reader's feed with, "+bug))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &Feeds{
		reading: d.Reading, mode: d.Mode, base: d.Base, readTheRest: d.ReadTheRest, readerTitle: d.ReaderTitle,
	}, nil
}

// Made returns nil for a Feeds that NewFeeds made, and an error for any
// other, the zero Feeds and a nil one among them.
func (fs *Feeds) Made() error {
	if fs == nil || fs.reading == nil {
		return errors.New("app.Feeds was used without app.NewFeeds, " + bug)
	}
	return nil
}

// asStranger is how a feed asks the read rule: as a visitor with no
// session, for a feed reader has none.
func asStranger() Asking { return Asking{Who: access.Stranger{}} }

// Blog returns the feed of the blog named b, in format f: of its posts
// with the tag t, or of every post for the zero TagKey. It is *NotFoundError
// unless access.HasFeeds allows the blog (a missing, password or private
// blog, one whose writer is off, and every blog of a members-only site),
// and for a tag no published post of the blog has. It holds the
// FeedEntries published posts, never pages, that went public last,
// newest first, each render passing Fresh, drawn again first when it
// does not; ErrRenderBusy when that takes longer than StaleRenderLimit.
// An unlisted blog's feed is hidden from search engines.
func (fs *Feeds) Blog(ctx context.Context, b blog.Name, t address.TagKey, f address.FeedFormat) (FeedDoc, error) {
	if err := fs.Made(); err != nil {
		return FeedDoc{}, err
	}
	limit, cancel := context.WithTimeout(ctx, StaleRenderLimit)
	defer cancel()
	var rows []postRead
	fr, err := fs.reading.frameOf(ctx, limit, asStranger(), b, func(q *storedb.Queries, f readerFrame) error {
		if !access.HasFeeds(f.Site, f.Facts) {
			return &NotFoundError{}
		}
		id := f.rb.row.Blog.ID
		var err error
		if t == (address.TagKey{}) {
			rows, err = postsOf(q.FeedPostsOfBlog(ctx, storedb.FeedPostsOfBlogParams{BlogID: id, Most: FeedEntries}))
		} else {
			rows, err = postsOf(q.FeedTaggedPostsOfBlog(ctx, storedb.FeedTaggedPostsOfBlogParams{
				BlogID: id, TagKey: t.String(), Most: FeedEntries,
			}))
		}
		return err
	})
	if err != nil {
		return FeedDoc{}, feedError(err)
	}
	if t != (address.TagKey{}) && len(rows) == 0 {
		return FeedDoc{}, &NotFoundError{}
	}
	posts, err := fs.reading.shown(ctx, limit, &fr, rows)
	if err != nil {
		return FeedDoc{}, err
	}
	bp := fr.Blog
	doc := feed.Feed{
		ID: fs.blogID(bp.Blog), Title: bp.Blog.Settings.Title.String(), Lang: bp.Blog.Settings.Lang.String(),
		Home: fs.abs(address.BlogHome{Blog: b}), Self: fs.abs(address.BlogFeed{Blog: b, Tag: t, Format: f}),
		Updated: fr.Modified,
	}
	if t != (address.TagKey{}) {
		doc.ID += "/tag/" + url.PathEscape(t.String())
		doc.Title += ": #" + writtenOf(posts, t)
		doc.Home = fs.abs(address.Tag{Blog: b, Tag: t})
	}
	for _, p := range posts {
		e, err := fs.entryOf(p, bp, fr.rb.row.WriterUsername)
		if err != nil {
			return FeedDoc{}, err
		}
		doc.Entries = append(doc.Entries, e)
	}
	return fs.write(doc, f, fr.Modified, fr.Allowed.Robots)
}

// feedError returns err, which a blog's frame answered for a stranger, as
// a feed answers it: a blog a stranger is asked to sign in for, or to
// type the password of, has no feed, and is *NotFoundError as a missing one.
func feedError(err error) error {
	if _, locked := errors.AsType[*LockedError](err); locked || errors.Is(err, ErrSignInNeeded) {
		return &NotFoundError{}
	}
	return err
}

// Reader returns the reader's feed, in format f: the ReaderFeedEntries
// published posts, never pages, of the blogs access.Listed allows, that
// went public last, newest first, each following its own blog's choice
// of whole posts or excerpts and naming its blog as its source. It is
// *NotFoundError while the reader is off, in single mode, and on a
// members-only site. It answers ErrRenderBusy as Blog does, and when its
// walk of the posts takes longer than ReaderLimit.
func (fs *Feeds) Reader(ctx context.Context, f address.FeedFormat) (FeedDoc, error) {
	if err := fs.Made(); err != nil {
		return FeedDoc{}, err
	}
	limit, cancel := context.WithTimeout(ctx, StaleRenderLimit)
	defer cancel()
	walk, stop := context.WithTimeoutCause(ctx, ReaderLimit, errReaderSlow)
	defer stop()
	var set site.Settings
	var changed time.Time
	var walked []storedb.ReaderFeedPostsRow
	var listed time.Time
	err := fs.reading.store.InReadTx(walk, func(q *storedb.Queries) error {
		var err error
		if set, changed, err = siteReadingIn(walk, q); err != nil {
			return err
		}
		if _, open := access.ReadSite(set, access.Stranger{}).(access.Allowed); !open || fs.mode == site.ModeSingle ||
			set.Reader != site.On {
			return &NotFoundError{}
		}
		if walked, err = q.ReaderFeedPosts(walk, ReaderFeedEntries); err != nil {
			return fmt.Errorf("the reader's feed's posts cannot be read from the database: %w", err)
		}
		listed, err = listedBlogsChanged(walk, q)
		return err
	})
	if err != nil {
		return FeedDoc{}, walkError(ctx, walk, err)
	}
	modified := latest(fs.reading.started, changed, listed)
	entries, err := fs.readerEntries(ctx, limit, walked, &modified)
	if err != nil {
		return FeedDoc{}, err
	}
	doc := feed.Feed{
		ID: fs.base.String() + idPath + "reader", Title: fs.readerTitle(set.Name.String()),
		Subtitle: set.Description.String(), Home: fs.abs(address.Reader{}), Self: fs.abs(address.ReaderFeed{Format: f}),
		Updated: modified, Entries: entries,
	}
	return fs.write(doc, f, modified, access.RobotsIndex)
}

// rankedEntry is an entry of the reader's feed, and its place in the walk
// that found it, looked up by its post's public ID.
type rankedEntry struct {
	rank  int
	entry feed.Entry
}

// readerEntries returns the entries of the posts walked, in their order,
// each read again through its blog's frame, for a stranger, so that a
// post whose blog the read rule no longer lists, or no longer has feeds,
// is left out, and each render shown passes Fresh. It moves modified on
// to the latest time any blog's frame changed.
func (fs *Feeds) readerEntries(ctx, limit context.Context, walked []storedb.ReaderFeedPostsRow, modified *time.Time,
) ([]feed.Entry, error) {
	rank := make(map[string]int, len(walked))
	var names []string
	byBlog := map[string][]int64{}
	for i, w := range walked {
		rank[w.PublicID] = i
		if _, ok := byBlog[w.BlogName]; !ok {
			names = append(names, w.BlogName)
		}
		byBlog[w.BlogName] = append(byBlog[w.BlogName], w.ID)
	}
	var ranked []rankedEntry
	for _, n := range names {
		name, err := blog.ParseName(n)
		if err != nil {
			return nil, fmt.Errorf("a blog's name in the database: %w", err)
		}
		var rows []postRead
		fr, err := fs.reading.frameOf(ctx, limit, asStranger(), name, func(q *storedb.Queries, f readerFrame) error {
			if !access.Listed(f.Site, f.Facts) || !access.HasFeeds(f.Site, f.Facts) {
				return &NotFoundError{}
			}
			var err error
			rows, err = postsOf(q.FeedPostsByID(ctx, storedb.FeedPostsByIDParams{
				Ids: byBlog[n], BlogID: f.rb.row.Blog.ID,
			}))
			return err
		})
		if _, gone := errors.AsType[*NotFoundError](feedError(err)); gone {
			continue
		}
		if err != nil {
			return nil, err
		}
		posts, err := fs.reading.shown(ctx, limit, &fr, rows)
		if err != nil {
			return nil, err
		}
		bp := fr.Blog
		for _, p := range posts {
			e, err := fs.entryOf(p, bp, fr.rb.row.WriterUsername)
			if err != nil {
				return nil, err
			}
			e.Source, e.SourceURL = bp.Blog.Settings.Title.String(), fs.abs(address.BlogHome{Blog: name})
			e.SourceID, e.SourceUpdated = fs.blogID(bp.Blog), fr.Modified
			r, ok := rank[p.ID.String()]
			if !ok {
				return nil, errors.New("the reader's feed read a post again that its walk did not find, " + bug)
			}
			ranked = append(ranked, rankedEntry{rank: r, entry: e})
		}
		*modified = latest(*modified, fr.Modified)
	}
	slices.SortFunc(ranked, func(a, b rankedEntry) int { return cmp.Compare(a.rank, b.rank) })
	out := make([]feed.Entry, len(ranked))
	for i, r := range ranked {
		out[i] = r.entry
	}
	return out, nil
}

// entryOf returns p, a post of the blog bp written by the account named
// writer, as a feed entry: its ID by its public ID, its display title,
// its absolute address, its language, its writer's date or else its
// first-public time as published, its public revision's save as updated,
// its summary, its tags, its writer by username with the blog's home, and
// its content as the blog chose (feedContent).
func (fs *Feeds) entryOf(p PublicPost, bp BlogPage, writer string) (feed.Entry, error) {
	link := fs.abs(address.Post{Blog: bp.Blog.Name, Slug: p.Slug})
	content, err := feedContent(p, bp, link, fs.readTheRest)
	if err != nil {
		return feed.Entry{}, err
	}
	return feed.Entry{
		ID: fs.base.String() + idPath + p.ID.String(), Title: titleOr(p.Title, p.Render.DisplayTitle), Link: link,
		Lang: p.Lang, Published: p.Date, Updated: p.Changed, Summary: p.Summary, Content: content,
		Tags:   slices.Clone(p.Render.Tags),
		Author: feed.Author{Name: writer, URI: fs.abs(address.BlogHome{Blog: bp.Blog.Name})},
	}, nil
}

// feedContent returns the content of p as its blog bp chose to give it
// in a feed, which other servers get too: the whole post with the blog's
// signature, unless the post hides it; or, for excerpts, the post up to
// its mark and a link to the rest at link, its address, named
// readTheRest, or the whole post, as for whole posts, when it has no
// mark. The HTML is cleaned for XML, then every address in it made
// absolute against link.
func feedContent(p PublicPost, bp BlogPage, link, readTheRest string) (string, error) {
	excerpt := false
	switch bp.Blog.Settings.Feed {
	case blog.FeedFull:
	case blog.FeedExcerpt:
		excerpt = !p.Excerpt.IsZero()
	}
	var body string
	switch {
	case excerpt:
		body = p.Excerpt.String() + `<p><a href="` + html.EscapeString(link) + `">` +
			html.EscapeString(readTheRest) + `</a></p>`
	case p.Render.SignatureHidden:
		body = p.Render.Body.String()
	default:
		body = p.Render.Body.String() + bp.Signature.String()
	}
	page, err := url.Parse(link)
	if err != nil {
		return "", fmt.Errorf("a post's address cannot be read back: %w", err)
	}
	out, err := feed.Absolute(feed.Clean(body), page)
	if err != nil {
		return "", fmt.Errorf("a post's links cannot be made absolute: %w", err)
	}
	return out, nil
}

// blogID returns the ID of b's feed.
func (fs *Feeds) blogID(b blog.Blog) string {
	return fs.base.String() + idPath + b.PublicID.String()
}

// abs returns a's absolute address on the site.
func (fs *Feeds) abs(a address.Address) string {
	return fs.base.String() + address.Path(fs.mode, a)
}

// write writes doc in format f, as a FeedDoc that changed at modified and
// tells search engines robots.
func (fs *Feeds) write(doc feed.Feed, f address.FeedFormat, modified time.Time, robots access.Robots) (FeedDoc,
	error,
) {
	var body []byte
	var typ string
	var err error
	switch f {
	case address.FeedAtom:
		body, err = feed.Atom(doc)
		typ = feed.ContentTypeAtom
	case address.FeedRSS:
		body, err = feed.RSS(doc)
		typ = feed.ContentTypeRSS
	default:
		return FeedDoc{}, errors.New("a feed's format is none of address's formats, " + bug)
	}
	if err != nil {
		return FeedDoc{}, fmt.Errorf("a feed cannot be written: %w", err)
	}
	return FeedDoc{Body: body, Type: typ, Modified: modified, Robots: robots}, nil
}
