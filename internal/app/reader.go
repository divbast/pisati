// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/pisati-platform/pisati/internal/core/access"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// The reader's sizes, and how long its walk may take.
const (
	// ReaderPageSize is how many entries a page of the reader shows.
	ReaderPageSize = 20
	// ReaderDepth is how many pages back the reader goes.
	ReaderDepth = 50
	// ReaderLimit is how long a reader's page, or the reader's feed, may
	// walk the published posts for the listed ones, before it answers
	// ErrRenderBusy.
	ReaderLimit = 2 * time.Second
)

// errReaderSlow is the cause of a reader's walk that did not end within
// ReaderLimit.
var errReaderSlow = errors.New("the reader's walk did not end in time")

// ReaderEntry is a post as the reader lists it: its blog's name and
// title, its writer, its slug, its title (its own, else its display
// title), its language and direction, when it first went public, and its
// plain-text summary. It holds no writer HTML, so the reader keeps
// Pisati's own policy.
type ReaderEntry struct {
	Blog        blog.Name
	BlogTitle   string
	Writer      account.Username
	Slug        post.Slug
	Title       string
	Lang        string
	Dir         render.Dir
	FirstPublic time.Time
	Summary     string
}

// ReaderPage is a page of the reader: the site's settings; the read
// rule's answer for the asker; the tag, the zero TagKey for every post,
// and the tag as an entry shown writes it; the entries, those that went
// public last first; this page's number; whether an older page follows;
// and when any of it last changed.
type ReaderPage struct {
	Site     site.Settings
	Allowed  access.Allowed
	Tag      address.TagKey
	Written  string
	Entries  []ReaderEntry
	Page     address.PageNumber
	Older    More
	Modified time.Time
}

// ReaderDeps is what NewReader builds a Reader from: the reading use
// cases, through which the database and the renderer are reached, and
// the site's mode.
type ReaderDeps struct {
	Reading *Reading
	Mode    site.Mode
}

// Reader reads the reader: the published posts of every listed blog,
// those that went public last first. It is safe for concurrent use.
type Reader struct {
	reading *Reading
	mode    site.Mode
}

// NewReader returns the Reader d describes, or an error naming each of
// d's fields that is missing or none of its values.
func NewReader(d ReaderDeps) (*Reader, error) {
	var errs []error
	if err := d.Reading.Made(); err != nil {
		errs = append(errs, fmt.Errorf("app.NewReader was given no Reading: %w", err))
	}
	if err := modeKnown(d.Mode); err != nil {
		errs = append(errs, fmt.Errorf("app.NewReader: %w", err))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &Reader{reading: d.Reading, mode: d.Mode}, nil
}

// modeKnown returns nil for one of the site's modes, and an error for
// any other.
func modeKnown(m site.Mode) error {
	switch m {
	case site.ModeMulti, site.ModeSingle:
		return nil
	}
	return errors.New("the site mode is none of site's modes, " + bug)
}

// Made returns nil for a Reader that NewReader made, and an error for any
// other, the zero Reader and a nil one among them.
func (r *Reader) Made() error {
	if r == nil || r.reading == nil {
		return errors.New("app.Reader was used without app.NewReader, " + bug)
	}
	return nil
}

// readerRow is a post as the reader's queries return it.
type readerRow = storedb.ReaderPostsRow

// Page returns the reader's page p for who, of the posts with the tag t,
// or of every post for the zero TagKey. It asks the read rule
// (access.ReadSite) first: ErrSignInNeeded for a Stranger on a
// members-only site. It is *NotFoundError while the reader is off, in single
// mode, past page ReaderDepth, for a tag no listed post has, and for an
// empty page past the first. Each entry is a published post, never a
// page, of a blog access.Listed allows, and its summary and display title
// come from a render that passes Fresh, drawn again first when its own
// does not. It answers ErrRenderBusy when its walk takes longer than
// ReaderLimit, or a stale render is not drawn within StaleRenderLimit.
func (r *Reader) Page(ctx context.Context, who access.Asker, t address.TagKey, p address.PageNumber) (ReaderPage,
	error,
) {
	if err := r.Made(); err != nil {
		return ReaderPage{}, err
	}
	if who == nil {
		return ReaderPage{}, errors.New("a reader's page names no asker, " + bug)
	}
	limit, cancel := context.WithTimeout(ctx, StaleRenderLimit)
	defer cancel()
	walk, stop := context.WithTimeoutCause(ctx, ReaderLimit, errReaderSlow)
	defer stop()
	var page ReaderPage
	var rows []readerRow
	var fresh freshness
	err := r.reading.store.InReadTx(walk, func(q *storedb.Queries) error {
		set, changed, err := siteReadingIn(walk, q)
		if err != nil {
			return err
		}
		allowed, err := r.readSite(set, who)
		if err != nil {
			return err
		}
		if p.Number() > ReaderDepth {
			return &NotFoundError{}
		}
		listed, err := listedBlogsChanged(walk, q)
		if err != nil {
			return err
		}
		page = ReaderPage{
			Site: set, Allowed: allowed, Tag: t, Page: p, Modified: latest(r.reading.started, changed, listed),
		}
		if fresh.embeds, err = loadEmbeds(walk, q); err != nil {
			return err
		}
		fresh.fp = r.reading.renderer.fingerprint()
		rows, err = readerPageRows(walk, q, t, p)
		return err
	})
	if err != nil {
		return ReaderPage{}, walkError(ctx, walk, err)
	}
	rows, page.Older = moreOf(rows, ReaderPageSize)
	if p.Number() == ReaderDepth {
		page.Older = NoMore
	}
	if len(rows) == 0 && (t != (address.TagKey{}) || p.Number() > 1) {
		return ReaderPage{}, &NotFoundError{}
	}
	if page.Entries, err = r.entries(ctx, limit, &page, fresh, rows); err != nil {
		return ReaderPage{}, err
	}
	return page, nil
}

// readerPageRows reads, through q, the rows of the reader's page p, of
// the posts with the tag t, or of every post for the zero TagKey.
func readerPageRows(ctx context.Context, q *storedb.Queries, t address.TagKey, p address.PageNumber) ([]readerRow, error) {
	most, skip := pageQuery(p, ReaderPageSize)
	var rows []readerRow
	var err error
	if t == (address.TagKey{}) {
		rows, err = q.ReaderPosts(ctx, storedb.ReaderPostsParams{Most: most, Skip: skip})
	} else {
		var tagged []storedb.ReaderTaggedPostsRow
		tagged, err = q.ReaderTaggedPosts(ctx, storedb.ReaderTaggedPostsParams{
			TagKey: t.String(), Most: most, Skip: skip,
		})
		rows = make([]readerRow, len(tagged))
		for i, row := range tagged {
			rows[i] = readerRow(row)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("the reader's posts cannot be read from the database: %w", err)
	}
	return rows, nil
}

// readSite returns the read rule's answer for who on a site of set: the
// Allowed, ErrSignInNeeded for a Stranger on a members-only site, and
// *NotFoundError when the reader is off or the site is in single mode, which
// the rule answers first.
func (r *Reader) readSite(set site.Settings, who access.Asker) (access.Allowed, error) {
	var allowed access.Allowed
	switch d := access.ReadSite(set, who).(type) {
	case access.SignIn:
		return access.Allowed{}, ErrSignInNeeded
	case access.Allowed:
		allowed = d
	case access.Missing, access.Password:
		return access.Allowed{}, errors.New("access.ReadSite answered neither SignIn nor Allowed, " + bug)
	}
	if r.mode == site.ModeSingle || set.Reader != site.On {
		return access.Allowed{}, &NotFoundError{}
	}
	return allowed, nil
}

// walkError returns err, which a read under walk, made from the request's
// ctx, ended with, as the reader answers it: the request's own end when
// it ended first, ErrRenderBusy when walk's time ran out, and err
// otherwise.
func walkError(ctx, walk context.Context, err error) error {
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	if errors.Is(context.Cause(walk), errReaderSlow) {
		return ErrRenderBusy
	}
	return err
}

// entries returns rows as page's entries, each of a blog access.Listed
// allows on page's site, each summary and display title from a render
// fresh by fr for its writer and blog, drawn again first when its own is
// not. It moves page's Modified on to the latest time any was saved or
// drawn again, and sets its Written from the first row that writes its
// tag.
func (r *Reader) entries(ctx, limit context.Context, page *ReaderPage, fr freshness, rows []readerRow) (
	[]ReaderEntry, error,
) {
	out := make([]ReaderEntry, 0, len(rows))
	for _, row := range rows {
		facts, role, maths, err := readerFacts(row)
		if err != nil {
			return nil, err
		}
		if !access.Listed(page.Site, facts) {
			continue
		}
		fr.role, fr.maths = role, maths
		if !fr.fresh(row.RendererVersion, row.RenderedRole, row.RenderStamp) {
			d, err := r.reading.redraw(ctx, limit, fr, row.RevisionID)
			if err != nil {
				return nil, err
			}
			row.Summary, row.DisplayTitle, row.RenderedAt = d.cols.summary, d.cols.title, d.at.UnixMilli()
		}
		e, err := readerEntryOf(row)
		if err != nil {
			return nil, err
		}
		if page.Written == "" {
			page.Written = row.Written
		}
		page.Modified = latest(page.Modified, millisUTC(row.SavedAt), millisUTC(row.RenderedAt))
		out = append(out, e)
	}
	if page.Tag != (address.TagKey{}) && page.Written == "" {
		page.Written = page.Tag.String()
	}
	return out, nil
}

// readerFacts returns what the read rule needs of row's blog, and its
// writer's role and the blog's maths switch, which decide whether its
// render is fresh.
func readerFacts(row readerRow) (access.Blog, account.Role, render.MathsSwitch, error) {
	var errs []error
	vis, ok := blog.ParseVisibility(row.Visibility)
	if !ok {
		errs = append(errs, errors.New("its blog's visibility is not one"))
	}
	standing, ok := blog.ParseStanding(row.Standing)
	if !ok {
		errs = append(errs, errors.New("its blog's standing is not one"))
	}
	state, err := account.ParseState(row.WriterState)
	if err != nil {
		errs = append(errs, fmt.Errorf("its writer's state: %w", err))
	}
	role, err := account.ParseRole(row.WriterRole)
	if err != nil {
		errs = append(errs, fmt.Errorf("its writer's role: %w", err))
	}
	if err := errors.Join(errs...); err != nil {
		return access.Blog{}, 0, 0, fmt.Errorf("a post the reader read cannot be read: %w", err)
	}
	writer := access.WriterOff
	if state == account.StateActive {
		writer = access.WriterActive
	}
	facts := access.Blog{
		Owner: auth.UserID(row.UserID), Writer: writer, Standing: standing, Visibility: vis,
	}
	return facts, role, mathsOf(row.Maths), nil
}

// readerEntryOf returns row as a ReaderEntry.
func readerEntryOf(row readerRow) (ReaderEntry, error) {
	var errs []error
	name, err := blog.ParseName(row.BlogName)
	if err != nil {
		errs = append(errs, fmt.Errorf("its blog's name: %w", err))
	}
	writer, err := account.ParseUsername(row.Username)
	if err != nil {
		errs = append(errs, fmt.Errorf("its writer's username: %w", err))
	}
	slug, err := post.ParseSlug(row.Slug)
	if err != nil {
		errs = append(errs, fmt.Errorf("its slug: %w", err))
	}
	dir, ok := render.ParseDir(row.Dir)
	if !ok {
		errs = append(errs, errors.New("its direction is not one"))
	}
	if !row.FirstPublicAt.Valid {
		errs = append(errs, errors.New("it is published, but has no time it first went public"))
	}
	if err := errors.Join(errs...); err != nil {
		return ReaderEntry{}, fmt.Errorf("a post the reader read cannot be read: %w", err)
	}
	return ReaderEntry{
		Blog: name, BlogTitle: row.BlogTitle, Writer: writer, Slug: slug, Title: titleOr(row.Title, row.DisplayTitle),
		Lang: row.Lang, Dir: dir, FirstPublic: millisUTC(row.FirstPublicAt.Int64), Summary: row.Summary,
	}, nil
}

// listedBlogsChanged returns, through q, when what readers see of any blog
// the reader lists last changed: a post leaving the reader, as one
// unpublished or deleted, moves its blog's time, which no post the reader
// still lists may show.
func listedBlogsChanged(ctx context.Context, q *storedb.Queries) (time.Time, error) {
	at, err := q.ListedBlogsChangedAt(ctx)
	if err != nil {
		return time.Time{}, fmt.Errorf("when the reader's blogs last changed cannot be read from the database: %w", err)
	}
	return millisUTC(at), nil
}
