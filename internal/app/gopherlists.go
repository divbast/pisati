// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/pisati-platform/pisati/internal/core/access"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// The sizes of Gopher's own lists, which the web does not have.
const (
	// GopherBlogsPageSize is how many blogs a page of Gopher's list of
	// the site's blogs holds.
	GopherBlogsPageSize = 100
	// GopherTagsPageSize is how many tags a page of a blog's tags holds.
	GopherTagsPageSize = 500
)

// BlogEntry is a blog as Gopher's list of blogs shows it: its name, its
// title, its description as plain text, "" for none, its language, and
// when what its readers see last changed: the blog itself, or the
// newest public revision of its posts saved.
type BlogEntry struct {
	Name                         blog.Name
	Title, DescriptionText, Lang string
	Changed                      time.Time
}

// BlogList is a page of Gopher's list of the site's blogs: the site's
// settings; its blogs, A to Z by title ignoring case, none while the
// reader is off; this page's number; whether an older page follows; and
// when any of it last changed: the site's settings or a blog it shows.
type BlogList struct {
	Site    site.Settings
	Blogs   []BlogEntry
	Page    address.PageNumber
	Older   More
	Changed time.Time
}

// TagEntry is a tag as a blog's list of tags shows it: its key; the tag
// as written by the post whose public revision changed last; how many
// published posts have it; and when the newest of their public revisions
// was saved or its render last drawn again.
type TagEntry struct {
	Key     address.TagKey
	Written string
	Posts   int
	Changed time.Time
}

// TagList is a page of a blog's tags: the blog's frame, whose Modified
// and Changed count the tags' times too; the tags of its published posts,
// not pages, by key; this page's number; and whether an older page
// follows.
type TagList struct {
	Frame
	Tags  []TagEntry
	Page  address.PageNumber
	Older More
}

// GopherListsDeps is what NewGopherLists builds GopherLists from: the
// reading use cases, which read a blog's frame through the read rule,
// and through which the database and the renderer are reached.
type GopherListsDeps struct {
	Reading *Reading
}

// GopherLists reads the two lists Gopher has and the web does not: the
// site's blogs, and a blog's tags. It is safe for concurrent use.
type GopherLists struct {
	reading *Reading
}

// NewGopherLists returns the GopherLists d describes, or an error when
// d's Reading is missing.
func NewGopherLists(d GopherListsDeps) (*GopherLists, error) {
	if err := d.Reading.Made(); err != nil {
		return nil, fmt.Errorf("app.NewGopherLists was given no Reading: %w", err)
	}
	return &GopherLists{reading: d.Reading}, nil
}

// Made returns nil for GopherLists that NewGopherLists made, and an error
// for any other, the zero GopherLists and a nil one among them.
func (l *GopherLists) Made() error {
	if l == nil || l.reading == nil {
		return errors.New("app.GopherLists was used without app.NewGopherLists, " + bug)
	}
	return nil
}

// Blogs returns the page p of Gopher's list of the site's blogs, as a
// stranger may read it: each public blog in normal standing of an active
// account whose Gopher switch is on, GopherBlogsPageSize to a page. It
// answers ErrSignInNeeded on a members-only site; while the reader is
// off, the site's settings and no blogs. A page past the first that holds
// no blog is *NotFoundError.
func (l *GopherLists) Blogs(ctx context.Context, p address.PageNumber) (BlogList, error) {
	if err := l.Made(); err != nil {
		return BlogList{}, err
	}
	var rows []storedb.GopherBlogsRow
	var list BlogList
	err := l.reading.store.InReadSQLTx(ctx, func(_ *sql.Tx, q *storedb.Queries) error {
		set, changed, err := siteReadingIn(ctx, q)
		if err != nil {
			return err
		}
		switch access.ReadSite(set, access.Stranger{}).(type) {
		case access.SignIn:
			return ErrSignInNeeded
		case access.Allowed:
		case access.Missing, access.Password:
			return errors.New("access.ReadSite answered neither SignIn nor Allowed, " + bug)
		}
		list = BlogList{Site: set, Page: p, Changed: changed}
		if set.Reader != site.On {
			return nil
		}
		most, skip := pageQuery(p, GopherBlogsPageSize)
		if rows, err = q.GopherBlogs(ctx, storedb.GopherBlogsParams{Most: most, Skip: skip}); err != nil {
			return fmt.Errorf("the list of blogs Gopher shows cannot be read from the database: %w", err)
		}
		return nil
	})
	if err != nil {
		return BlogList{}, err
	}
	rows, list.Older = moreOf(rows, GopherBlogsPageSize)
	if len(rows) == 0 && p.Number() > 1 {
		return BlogList{}, &NotFoundError{}
	}
	list.Blogs = make([]BlogEntry, 0, len(rows))
	for _, r := range rows {
		e, err := l.blogEntryOf(r)
		if err != nil {
			return BlogList{}, err
		}
		list.Blogs = append(list.Blogs, e)
		list.Changed = latest(list.Changed, e.Changed)
	}
	return list, nil
}

// blogEntryOf returns the row r of Gopher's list of blogs as a
// BlogEntry, or an error for a name or description this Pisati never
// writes.
func (l *GopherLists) blogEntryOf(r storedb.GopherBlogsRow) (BlogEntry, error) {
	name, err := blog.ParseName(r.Name)
	if err != nil {
		return BlogEntry{}, fmt.Errorf("a blog Gopher lists has a name in the database that is not one: %w", err)
	}
	text, err := l.reading.renderer.core.LineText(r.Description)
	if err != nil {
		return BlogEntry{}, fmt.Errorf("a blog's description cannot be read as plain text: %w", err)
	}
	return BlogEntry{Name: name, Title: r.Title, DescriptionText: text, Lang: r.Lang, Changed: millisUTC(r.ChangedAt)},
		nil
}

// Tags returns the page p of the tags of the blog named b's published
// posts, not pages, by key, GopherTagsPageSize to a page, as a stranger
// may read it over Gopher. It answers first as the blog's pages do over
// Gopher, through Reading's frame and access.ReadGopher. A page past the
// first that holds no tag is *NotFoundError.
func (l *GopherLists) Tags(ctx context.Context, b blog.Name, p address.PageNumber) (TagList, error) {
	if err := l.Made(); err != nil {
		return TagList{}, err
	}
	limit, cancel := context.WithTimeout(ctx, StaleRenderLimit)
	defer cancel()
	var rows []storedb.GopherTagsRow
	f, err := l.reading.frameOf(ctx, limit, Asking{Via: SurfaceGopher}, b, func(q *storedb.Queries, f readerFrame) error {
		most, skip := pageQuery(p, GopherTagsPageSize)
		var err error
		rows, err = q.GopherTags(ctx, storedb.GopherTagsParams{BlogID: f.rb.row.Blog.ID, Most: most, Skip: skip})
		if err != nil {
			return fmt.Errorf("a blog's tags cannot be read from the database: %w", err)
		}
		return nil
	})
	if err != nil {
		return TagList{}, err
	}
	rows, older := moreOf(rows, GopherTagsPageSize)
	if len(rows) == 0 && p.Number() > 1 {
		return TagList{}, &NotFoundError{}
	}
	list := TagList{Frame: f.Frame, Tags: make([]TagEntry, 0, len(rows)), Page: p, Older: older}
	for _, r := range rows {
		key, ok := address.ParseTagKey(r.TagKey)
		if !ok {
			return TagList{}, errors.New("a post's tag in the database has a key that is not one")
		}
		at := millisUTC(r.ChangedAt)
		list.Tags = append(list.Tags, TagEntry{Key: key, Written: r.Written, Posts: int(r.Posts), Changed: at})
		list.Modified, list.Changed = latest(list.Modified, at), latest(list.Changed, at)
	}
	return list, nil
}
