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
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/core/search"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// The sizes of a search's results, and how long a search may take.
const (
	// SearchPageSize is how many hits a page of results shows.
	SearchPageSize = 20
	// SearchDepth is how many hits a search works out at most, best
	// first: its results have SearchDepth / SearchPageSize pages at most.
	SearchDepth = 200
	// SearchLimit is how long a search may take, the read rule's
	// decision included, before it answers ErrSearchSlow.
	SearchLimit = 2 * time.Second
)

// searchPages is how many pages a search's results have at most.
const searchPages = SearchDepth / SearchPageSize

// ErrSearchSlow is a search that did not end within SearchLimit. Nothing
// of it is shown: the searcher may ask again, or narrow the search.
var ErrSearchSlow = errors.New("the search did not end in time")

// Hit is a post a search found, as a page of results shows it: its
// public ID; its blog's name and title; its slug, kind and state; the
// language and direction of what its document was written from, which
// its title and snippet are in: its public revision's for a reader's
// search, its working copy's for the writer's; its
// title, its search document's own, which for a reader's search is its
// public revision's title or else that revision's display title, "" for
// none, and for the writer's is the working copy's title or else, as the
// writer's list of posts shows it, its newest revision's display title,
// "" for none; the page shows "" as Untitled; its date, the writer's or else when
// it first went public, in its blog's time zone, the zero time for
// neither; a snippet of its plain text, the matched words marked; and,
// for a reader's search, its public revision's summary and when that was
// saved or its render last drawn again, "" and the zero time for the
// writer's.
type Hit struct {
	Post      account.PublicID
	Blog      blog.Name
	BlogTitle string
	Slug      post.Slug
	Kind      post.Kind
	State     post.State
	Lang      string
	Dir       render.Dir
	Title     string
	Date      time.Time
	Snippet   []search.Segment
	Summary   string
	Changed   time.Time
}

// Results are a page of a search's results: the blog's frame, for a
// blog's search, and the zero Frame otherwise; the query; the hits of
// this page, best first; its number; and whether an older page follows.
// A blog's frame is kept by no shared cache and hidden from search
// engines, as every page of results is.
type Results struct {
	Frame Frame
	Query search.Query
	Hits  []Hit
	Page  address.PageNumber
	Older More
}

// SearchDeps is what NewSearch builds a Search from: the reading use
// cases, which read a blog's frame through the read rule, and through
// which the database, the unlocks of password blogs and how a blog's
// time zone is loaded are reached; and the site's mode.
type SearchDeps struct {
	Reading *Reading
	Mode    site.Mode
}

// Search searches a blog's published posts and pages for its readers,
// those of every listed blog for the reader's searchers, and a writer's
// working copies, each over the full-text indexes, by Call 16 of the
// plan: whole words by rank, then, when every term is three characters
// or more, parts of words not already listed, SearchDepth hits at most.
// Each asks the read rule before it reads a document, and ends within
// SearchLimit. It is safe for concurrent use.
type Search struct {
	reading *Reading
	mode    site.Mode
}

// NewSearch returns the Search d describes, or an error naming each of
// d's fields that is missing or none of its values.
func NewSearch(d SearchDeps) (*Search, error) {
	var errs []error
	if err := d.Reading.Made(); err != nil {
		errs = append(errs, fmt.Errorf("app.NewSearch was given no Reading: %w", err))
	}
	switch d.Mode {
	case site.ModeMulti, site.ModeSingle:
	default:
		errs = append(errs, errors.New("app.NewSearch was given a site mode that is none of site's modes, "+bug))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &Search{reading: d.Reading, mode: d.Mode}, nil
}

// Made returns nil for a Search that NewSearch made, and an error for
// any other, the zero Search and a nil one among them.
func (s *Search) Made() error {
	if s == nil || s.reading == nil {
		return errors.New("app.Search was used without app.NewSearch, " + bug)
	}
	return nil
}

// InBlog returns the page p of the results of q in the blog named b, for
// a: its published posts' and pages' public versions. It answers first
// as the blog's pages do, through Reading's frame: *NotFoundError for a
// missing or private blog, or one whose writer is off; ErrSignInNeeded
// for a stranger on a members-only site; and *LockedError for a password blog
// a has not unlocked. A page past the tenth, and an empty one past the
// first, is *NotFoundError; the zero Query finds nothing, and reads no index.
// It answers ErrSearchSlow past SearchLimit.
func (s *Search) InBlog(ctx context.Context, a Asking, b blog.Name, q search.Query, p address.PageNumber) (Results,
	error,
) {
	if err := s.Made(); err != nil {
		return Results{}, err
	}
	limit, cancel := context.WithTimeoutCause(ctx, SearchLimit, ErrSearchSlow)
	defer cancel()
	res, err := s.inBlog(limit, a, b, q, s.page(p))
	if err != nil {
		return Results{}, searchError(ctx, limit, err)
	}
	return res, nil
}

// BestInBlog returns the best most results of q in the blog named b, for
// a, with Older HasMore when there are more: InBlog's results in one
// list, the page Gopher shows. It answers as InBlog does, through
// Reading's frame, whose read rule Via SurfaceGopher is
// access.ReadGopher. A most below 1 or above SearchDepth is a bug, and
// gets an error.
func (s *Search) BestInBlog(ctx context.Context, a Asking, b blog.Name, q search.Query, most int) (Results, error) {
	if err := s.Made(); err != nil {
		return Results{}, err
	}
	pick, err := s.best(most)
	if err != nil {
		return Results{}, err
	}
	limit, cancel := context.WithTimeoutCause(ctx, SearchLimit, ErrSearchSlow)
	defer cancel()
	res, err := s.inBlog(limit, a, b, q, pick)
	if err != nil {
		return Results{}, searchError(ctx, limit, err)
	}
	return res, nil
}

// picker returns the hits of q a search shows, of those its two passes
// find, and records in res whether more follow and which page it is.
type picker func(ctx context.Context, q search.Query, res *Results, words, parts searchPass) ([]store.SearchHit,
	error)

// page is the picker of the page p of a search's results.
func (s *Search) page(p address.PageNumber) picker {
	return func(ctx context.Context, q search.Query, res *Results, words, parts searchPass) ([]store.SearchHit, error) {
		res.Page = p
		return s.found(ctx, q, p, res, words, parts)
	}
}

// best is the picker of the best most hits of a search, or an error for
// a most below 1 or above SearchDepth, which is a bug. The zero Query
// finds nothing, and reads no index.
func (s *Search) best(most int) (picker, error) {
	if most < 1 || most > SearchDepth {
		return nil, fmt.Errorf("a search was asked for its best %d hits, which is a bug in Pisati: it needs 1 to %d",
			most, SearchDepth)
	}
	return func(ctx context.Context, q search.Query, res *Results, words, parts searchPass) ([]store.SearchHit, error) {
		if q.Words() == "" {
			return nil, nil
		}
		hits, err := ranked(ctx, q, most+1, words, parts)
		if err != nil {
			return nil, err
		}
		hits, res.Older = moreOf(hits, most)
		return hits, nil
	}, nil
}

// inBlog is InBlog under its limit, ctx, its hits those pick picks. The
// read decision, both passes over the indexes and the read of the hits
// see one snapshot, so that a blog made private meanwhile shows nothing
// of what it held.
func (s *Search) inBlog(ctx context.Context, a Asking, b blog.Name, q search.Query, pick picker) (Results, error) {
	var res Results
	_, err := s.reading.frameOfTx(ctx, ctx, a, b, func(tx *sql.Tx, dbq *storedb.Queries, f readerFrame) error {
		// The frame's answer is ReadBlog's; a search of the blog is
		// SearchBlog's, which no shared cache keeps.
		who, err := a.asker()
		if err != nil {
			return err
		}
		allowed, ok := access.SearchBlog(f.Site, f.Facts, who).(access.Allowed)
		if !ok {
			return errors.New("the read rule lets a reader read a blog it does not let them search, " + bug)
		}
		f.Allowed = allowed
		res = Results{Frame: f.Frame, Query: q}
		id := f.rb.row.Blog.ID
		searches := store.SearchesIn(tx)
		hits, err := pick(ctx, q, &res,
			func(ctx context.Context, q search.Query, most int) ([]store.SearchHit, error) {
				return searches.SearchWordsInBlog(ctx, q, id, most)
			},
			func(ctx context.Context, q search.Query, most int) ([]store.SearchHit, error) {
				return searches.SearchSubstringsInBlog(ctx, q, id, most)
			})
		if err != nil {
			return err
		}
		res.Hits, err = s.hitsOf(ctx, dbq, searches, q, audiencePublic, hits)
		return err
	})
	if err != nil {
		return Results{}, err
	}
	return res, nil
}

// Site returns the page p of the results of q across the site, for who:
// the published posts' and pages' public versions of every public blog
// in normal standing of an active account. It asks the read rule first:
// ErrSignInNeeded for a stranger on a members-only site. It is
// *NotFoundError while the reader is off and in single mode, and answers
// pages and the zero Query as InBlog does.
func (s *Search) Site(ctx context.Context, who access.Asker, q search.Query, p address.PageNumber) (Results, error) {
	if err := s.Made(); err != nil {
		return Results{}, err
	}
	if who == nil {
		return Results{}, errors.New("a site-wide search names no asker, " + bug)
	}
	limit, cancel := context.WithTimeoutCause(ctx, SearchLimit, ErrSearchSlow)
	defer cancel()
	res, err := s.site(limit, who, q, listedPasses, s.page(p))
	if err != nil {
		return Results{}, searchError(ctx, limit, err)
	}
	return res, nil
}

// BestInSite returns the best most results of q across the site, for a,
// which must ask Via SurfaceGopher, with Older HasMore when there are
// more: those of Site, but of only the blogs whose Gopher switch is on,
// left out in the searches themselves, so that a blog switched off never
// uses up most. It answers as Site does, for a Stranger, whoever a names.
// A most below 1 or above SearchDepth, and a asking from another surface,
// are bugs, and get an error.
func (s *Search) BestInSite(ctx context.Context, a Asking, q search.Query, most int) (Results, error) {
	if err := s.Made(); err != nil {
		return Results{}, err
	}
	if a.Via != SurfaceGopher {
		return Results{}, fmt.Errorf("a site-wide search for Gopher was asked from surface %d, %s", a.Via, bug)
	}
	pick, err := s.best(most)
	if err != nil {
		return Results{}, err
	}
	limit, cancel := context.WithTimeoutCause(ctx, SearchLimit, ErrSearchSlow)
	defer cancel()
	res, err := s.site(limit, access.Stranger{}, q, gopherPasses, pick)
	if err != nil {
		return Results{}, searchError(ctx, limit, err)
	}
	return res, nil
}

// sitePasses returns the two passes of a site-wide search, run through
// searches.
type sitePasses func(searches store.Searches) (words, parts searchPass)

// listedPasses are the web's site-wide search's: every listed blog.
func listedPasses(searches store.Searches) (words, parts searchPass) {
	return searches.SearchWordsListed, searches.SearchSubstringsListed
}

// gopherPasses are Gopher's: every listed blog whose switch is on.
func gopherPasses(searches store.Searches) (words, parts searchPass) {
	return searches.SearchWordsGopher, searches.SearchSubstringsGopher
}

// site is Site under its limit, ctx, for who, over the passes passes,
// its hits those pick picks, in one snapshot, as inBlog is.
func (s *Search) site(ctx context.Context, who access.Asker, q search.Query, passes sitePasses, pick picker) (Results,
	error,
) {
	var res Results
	err := s.reading.store.InReadSQLTx(ctx, func(tx *sql.Tx, dbq *storedb.Queries) error {
		set, _, err := siteReadingIn(ctx, dbq)
		if err != nil {
			return err
		}
		switch access.ReadSite(set, who).(type) {
		case access.SignIn:
			return ErrSignInNeeded
		case access.Allowed:
		case access.Missing, access.Password:
			return errors.New("access.ReadSite answered neither SignIn nor Allowed, " + bug)
		}
		if s.mode == site.ModeSingle || set.Reader != site.On {
			return &NotFoundError{}
		}
		res = Results{Query: q}
		searches := store.SearchesIn(tx)
		words, parts := passes(searches)
		hits, err := pick(ctx, q, &res, words, parts)
		if err != nil {
			return err
		}
		res.Hits, err = s.hitsOf(ctx, dbq, searches, q, audiencePublic, hits)
		return err
	})
	if err != nil {
		return Results{}, err
	}
	return res, nil
}

// Own returns the page p of the results of q in the working copies of
// every post and page, in any state, of every blog of the account of
// sess, each hit with its kind and state. It answers *UnauthenticatedError
// with no session, and *ForbiddenError for one that may not write, as every
// writer's page does, and pages and the zero Query as InBlog does.
func (s *Search) Own(ctx context.Context, sess Session, q search.Query, p address.PageNumber) (Results, error) {
	if err := s.Made(); err != nil {
		return Results{}, err
	}
	acct, err := writerOf(sess)
	if err != nil {
		return Results{}, err
	}
	limit, cancel := context.WithTimeoutCause(ctx, SearchLimit, ErrSearchSlow)
	defer cancel()
	user := int64(acct.ID)
	res := Results{Query: q}
	pick := s.page(p)
	err = s.reading.store.InReadSQLTx(limit, func(tx *sql.Tx, dbq *storedb.Queries) error {
		searches := store.SearchesIn(tx)
		hits, err := pick(limit, q, &res,
			func(ctx context.Context, q search.Query, most int) ([]store.SearchHit, error) {
				return searches.SearchWordsOwn(ctx, q, user, most)
			},
			func(ctx context.Context, q search.Query, most int) ([]store.SearchHit, error) {
				return searches.SearchSubstringsOwn(ctx, q, user, most)
			})
		if err != nil {
			return err
		}
		res.Hits, err = s.hitsOf(limit, dbq, searches, q, audienceWriter, hits)
		return err
	})
	if err != nil {
		return Results{}, searchError(ctx, limit, err)
	}
	return res, nil
}

// searchError returns err, which a search under limit, made from the
// request's ctx, ended with, as the search answers it: the request's own
// end when it ended first, ErrSearchSlow when limit did, and err
// otherwise.
func searchError(ctx, limit context.Context, err error) error {
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	if errors.Is(context.Cause(limit), ErrSearchSlow) {
		return ErrSearchSlow
	}
	return err
}

// searchPass is one pass of a search over one of the indexes, returning
// up to most hits, best first.
type searchPass func(ctx context.Context, q search.Query, most int) ([]store.SearchHit, error)

// found returns the hits of q that the page p shows, and records in res
// whether an older page follows: *NotFoundError for a page past the last a
// search may have, read before any index, and for an empty page past the
// first. The zero Query finds nothing, and reads no index.
func (s *Search) found(ctx context.Context, q search.Query, p address.PageNumber, res *Results,
	words, parts searchPass,
) ([]store.SearchHit, error) {
	if p.Number() > searchPages {
		return nil, &NotFoundError{}
	}
	if q.Words() == "" {
		return nil, nil
	}
	hits, err := ranked(ctx, q, SearchDepth, words, parts)
	if err != nil {
		return nil, err
	}
	start := (p.Number() - 1) * SearchPageSize
	if start >= len(hits) {
		if p.Number() > 1 {
			return nil, &NotFoundError{}
		}
		return nil, nil
	}
	end := min(start+SearchPageSize, len(hits))
	if len(hits) > end {
		res.Older = HasMore
	}
	return hits[start:end], nil
}

// ranked returns q's hits, depth at most: words' hits, best first,
// then those of parts that words did not find. parts runs only when every
// term of q is long enough for the trigram index: one shorter term would
// drop out of parts' MATCH, which would then find posts without it,
// though every term must match. An index's error quotes nothing of q:
// the store turns SQLite's into a *store.IndexError, which holds its
// code alone. The context's own error is returned as it is.
func ranked(ctx context.Context, q search.Query, depth int, words, parts searchPass) ([]store.SearchHit, error) {
	hits, err := words(ctx, q, depth)
	if err != nil {
		return nil, indexError(ctx, err)
	}
	// Substrings writes the terms as Words does, leaving out each too
	// short for the trigram index, so the two differ exactly when q holds
	// one.
	sub, ok := q.Substrings()
	if !ok || sub != q.Words() || len(hits) >= depth {
		return hits, nil
	}
	more, err := parts(ctx, q, depth)
	if err != nil {
		return nil, indexError(ctx, err)
	}
	listed := make(map[int64]bool, len(hits))
	for _, h := range hits {
		listed[h.PostID] = true
	}
	for _, h := range more {
		if len(hits) == depth {
			break
		}
		if !listed[h.PostID] {
			listed[h.PostID] = true
			hits = append(hits, h)
		}
	}
	return hits, nil
}

// indexError returns err, an index's, which quotes nothing, unless ctx
// ended, whose end answers it instead.
func indexError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return context.Cause(ctx)
	}
	return fmt.Errorf("a search cannot be run: %w", err)
}

// hitsOf returns found, hits of q among the search documents for aud,
// as the page shows them, read through dbq in one query, in found's
// order, from the snapshot the search read, each with its snippet drawn
// through searches: only the hits a page shows have one drawn. A hit
// with no row is left out.
func (s *Search) hitsOf(ctx context.Context, dbq *storedb.Queries, searches store.Searches, q search.Query,
	aud audience, found []store.SearchHit,
) ([]Hit, error) {
	if len(found) == 0 {
		return nil, nil
	}
	ids := make([]int64, len(found))
	for i, h := range found {
		ids[i] = h.PostID
	}
	rows, err := dbq.SearchHitsOf(ctx, storedb.SearchHitsOfParams{Audience: string(aud), Ids: ids})
	if err != nil {
		return nil, fmt.Errorf("the posts a search found cannot be read from the database: %w", err)
	}
	byID := make(map[int64]storedb.SearchHitsOfRow, len(rows))
	for _, r := range rows {
		byID[r.ID] = r
	}
	hits := make([]Hit, 0, len(found))
	for _, h := range found {
		r, ok := byID[h.PostID]
		if !ok {
			continue
		}
		snippet, err := searches.Snippet(ctx, q, h)
		if err != nil {
			return nil, indexError(ctx, err)
		}
		hit, err := s.hitOf(aud, r, snippet)
		if err != nil {
			return nil, err
		}
		hits = append(hits, hit)
	}
	return hits, nil
}

// hitOf returns the post r, with the snippet a search of aud's documents
// gave it, as a Hit. Its title is the document's own; only the writer's,
// which may be untitled, falls back to the newest revision's display
// title, which a reader may never have been shown. A column that holds
// what this Pisati never writes is an error.
func (s *Search) hitOf(aud audience, r storedb.SearchHitsOfRow, snippet string) (Hit, error) {
	p, errs := settingsOf(postColumns{
		publicID: r.PublicID, kind: r.Kind, state: r.State, slug: r.Slug, date: r.WriterDate,
		scheduled: r.ScheduledAt, first: r.FirstPublicAt,
	})
	name, err := blog.ParseName(r.BlogName)
	if err != nil {
		errs = append(errs, fmt.Errorf("its blog's name: %w", err))
	}
	dir, ok := render.ParseDir(r.Dir)
	if !ok {
		errs = append(errs, fmt.Errorf("its direction, %q, is not one", r.Dir))
	}
	loc, err := s.reading.zones(r.TimeZone)
	if err != nil {
		errs = append(errs, fmt.Errorf("its blog's time zone, %q, cannot be loaded: %w", r.TimeZone, err))
	}
	if err := errors.Join(errs...); err != nil {
		return Hit{}, fmt.Errorf("a post a search found cannot be read: %w", err)
	}
	hit := Hit{
		Post: p.PublicID, Blog: name, BlogTitle: r.BlogTitle, Slug: p.Slug, Kind: p.Kind, State: p.State,
		Lang: r.Lang, Dir: dir, Title: r.Title, Snippet: search.Segments(snippet), Summary: r.Summary,
	}
	if r.PublicChangedAt != 0 {
		hit.Changed = millisUTC(r.PublicChangedAt)
	}
	if aud == audienceWriter {
		hit.Title = titleOr(r.Title, r.NewestDisplayTitle)
	}
	if d, ok := p.Date.Time(); ok {
		hit.Date = d.In(loc)
	} else if f, ok := p.FirstPublic.Time(); ok {
		hit.Date = f.In(loc)
	}
	return hit, nil
}
