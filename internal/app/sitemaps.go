// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/access"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/core/sitemap"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// maxSitemapLoc is the longest address a sitemap lists, in characters
// (sitemaps.org): a longer one is left out, never written broken.
const maxSitemapLoc = 2048

// The media types of the crawlers' documents.
const (
	sitemapType = "application/xml; charset=utf-8"
	robotsType  = "text/plain; charset=utf-8"
)

// SitemapsDeps is what NewSitemaps builds a Sitemaps from: the reading
// use cases, through which the database is reached; the site's mode and
// base URL; how many addresses one file of the sitemap holds, 0 for
// sitemap.MaxURLs; and where it logs the addresses it leaves out.
type SitemapsDeps struct {
	Reading *Reading
	Mode    site.Mode
	Base    config.BaseURL
	PerFile int
	Log     *slog.Logger
}

// Sitemaps writes the sitemap and robots.txt. It is safe for concurrent
// use.
type Sitemaps struct {
	reading *Reading
	mode    site.Mode
	base    config.BaseURL
	perFile int
	log     *slog.Logger
}

// NewSitemaps returns the Sitemaps d describes, or an error naming each
// of d's fields that is missing or none of its values.
func NewSitemaps(d SitemapsDeps) (*Sitemaps, error) {
	var errs []error
	if err := d.Reading.Made(); err != nil {
		errs = append(errs, fmt.Errorf("app.NewSitemaps was given no Reading: %w", err))
	}
	if err := modeKnown(d.Mode); err != nil {
		errs = append(errs, fmt.Errorf("app.NewSitemaps: %w", err))
	}
	if d.Base == (config.BaseURL{}) {
		errs = append(errs, errors.New("app.NewSitemaps was given no base URL (the zero BaseURL), "+bug))
	}
	if d.PerFile < 0 || d.PerFile > sitemap.MaxURLs {
		errs = append(errs, fmt.Errorf("app.NewSitemaps was given %d addresses a file, outside 0 to %d, %s",
			d.PerFile, sitemap.MaxURLs, bug))
	}
	if d.Log == nil {
		errs = append(errs, errors.New("app.NewSitemaps was given no log, "+bug))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	perFile := d.PerFile
	if perFile == 0 {
		perFile = sitemap.MaxURLs
	}
	return &Sitemaps{reading: d.Reading, mode: d.Mode, base: d.Base, perFile: perFile, log: d.Log}, nil
}

// Made returns nil for a Sitemaps that NewSitemaps made, and an error for
// any other, the zero Sitemaps and a nil one among them.
func (s *Sitemaps) Made() error {
	if s == nil || s.reading == nil {
		return errors.New("app.Sitemaps was used without app.NewSitemaps, " + bug)
	}
	return nil
}

// Part returns the sitemap's file n: for the zero SitemapPart, the whole
// sitemap when its addresses fit one file, and otherwise the index of its
// numbered files (sitemap.Parts); for any other, that numbered file. Its
// addresses are each blog access.InSitemap allows: its home, then its
// published posts and pages, each with its last public change. A file
// that does not exist, and every file on a members-only site, is
// *NotFoundError.
func (s *Sitemaps) Part(ctx context.Context, n address.SitemapPart) (FeedDoc, error) {
	if err := s.Made(); err != nil {
		return FeedDoc{}, err
	}
	var doc FeedDoc
	err := s.reading.store.InReadTx(ctx, func(q *storedb.Queries) error {
		set, changed, err := siteReadingIn(ctx, q)
		if err != nil {
			return err
		}
		if _, open := access.ReadSite(set, access.Stranger{}).(access.Allowed); !open {
			return &NotFoundError{}
		}
		total, err := q.SitemapCount(ctx)
		if err != nil {
			return fmt.Errorf("the sitemap's addresses cannot be counted: %w", err)
		}
		parts := sitemap.Parts(int(total), s.perFile)
		doc.Modified = latest(s.reading.started, changed)
		switch {
		case n.Number() == 0 && parts > 0:
			doc.Body, err = s.index(parts)
		case n.Number() == 0:
			doc.Body, err = s.urls(ctx, q, set, 0, &doc.Modified)
		case n.Number() <= parts:
			doc.Body, err = s.urls(ctx, q, set, n.Number()-1, &doc.Modified)
		default:
			return &NotFoundError{}
		}
		return err
	})
	if err != nil {
		return FeedDoc{}, err
	}
	doc.Type, doc.Robots = sitemapType, access.RobotsIndex
	return doc, nil
}

// index writes the index of the sitemap's parts numbered files.
func (s *Sitemaps) index(parts int) ([]byte, error) {
	files := make([]sitemap.URL, 0, parts)
	for k := 1; k <= parts; k++ {
		part, ok := address.SitemapPartOf(k)
		if !ok {
			return nil, fmt.Errorf("the sitemap needs %d files, more than an address can number", parts)
		}
		files = append(files, sitemap.URL{Loc: s.base.String() + address.Path(s.mode, address.Sitemap{Part: part})})
	}
	body, err := sitemap.Index(files)
	if err != nil {
		return nil, fmt.Errorf("the sitemap's index cannot be written: %w", err)
	}
	return body, nil
}

// urls writes the sitemap's file of the addresses after the first
// skipped files, read through q, of a site of set, each blog asked of the
// read rule (access.InSitemap). An address longer than maxSitemapLoc is
// left out, and logged by count. It moves modified on to the latest
// change of any address written.
func (s *Sitemaps) urls(ctx context.Context, q *storedb.Queries, set site.Settings, skipped int,
	modified *time.Time,
) ([]byte, error) {
	rows, err := q.SitemapEntries(ctx, storedb.SitemapEntriesParams{
		Most: int64(s.perFile), Skip: int64(skipped) * int64(s.perFile),
	})
	if err != nil {
		return nil, fmt.Errorf("the sitemap's addresses cannot be read from the database: %w", err)
	}
	urls := make([]sitemap.URL, 0, len(rows))
	long := 0
	for _, row := range rows {
		listed, path, err := s.entryOf(set, row)
		if err != nil {
			return nil, err
		}
		if !listed {
			continue
		}
		loc, ok := sitemapLoc(s.base, path)
		if !ok {
			long++
			continue
		}
		u := sitemap.URL{Loc: loc}
		if row.ChangedAt > 0 {
			u.Modified = millisUTC(row.ChangedAt)
			*modified = latest(*modified, u.Modified)
		}
		urls = append(urls, u)
	}
	if long > 0 {
		s.log.WarnContext(ctx, "addresses longer than a sitemap may hold were left out of it",
			"count", long, "most", maxSitemapLoc)
	}
	body, err := sitemap.URLSet(urls)
	if err != nil {
		return nil, fmt.Errorf("a sitemap's file cannot be written: %w", err)
	}
	return body, nil
}

// entryOf returns whether the read rule lists row's blog in the sitemap
// of a site of set, and row's path: its blog's home for a post_id of 0,
// else its post's or page's.
func (s *Sitemaps) entryOf(set site.Settings, row storedb.SitemapEntriesRow) (bool, string, error) {
	var errs []error
	name, err := blog.ParseName(row.BlogName)
	if err != nil {
		errs = append(errs, fmt.Errorf("its blog's name: %w", err))
	}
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
	var slug post.Slug
	if row.PostID != 0 {
		if slug, err = post.ParseSlug(row.Slug); err != nil {
			errs = append(errs, fmt.Errorf("its slug: %w", err))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return false, "", fmt.Errorf("an address of the sitemap cannot be read: %w", err)
	}
	writer := access.WriterOff
	if state == account.StateActive {
		writer = access.WriterActive
	}
	facts := access.Blog{
		Writer: writer, Standing: standing, Visibility: vis,
	}
	if !access.InSitemap(set, facts) {
		return false, "", nil
	}
	if row.PostID == 0 {
		return true, address.Path(s.mode, address.BlogHome{Blog: name}), nil
	}
	return true, address.Path(s.mode, address.Post{Blog: name, Slug: slug}), nil
}

// sitemapLoc returns the absolute address of path, which address.Path
// wrote percent-encoded, on the site at base, and whether a sitemap may
// list it: false past maxSitemapLoc characters.
func sitemapLoc(base config.BaseURL, path string) (string, bool) {
	loc := base.String() + path
	if len(loc) > maxSitemapLoc {
		return "", false
	}
	return loc, true
}

// Robots returns robots.txt: on a members-only site it asks every
// crawler to stay out of everything, and is hidden; otherwise it asks
// them to leave the approved paths alone and names the sitemap.
func (s *Sitemaps) Robots(ctx context.Context) (FeedDoc, error) {
	if err := s.Made(); err != nil {
		return FeedDoc{}, err
	}
	var set site.Settings
	var changed time.Time
	if err := s.reading.store.InReadTx(ctx, func(q *storedb.Queries) error {
		var err error
		set, changed, err = siteReadingIn(ctx, q)
		return err
	}); err != nil {
		return FeedDoc{}, err
	}
	doc := FeedDoc{Type: robotsType, Modified: latest(s.reading.started, changed)}
	if _, open := access.ReadSite(set, access.Stranger{}).(access.Allowed); !open {
		doc.Body, doc.Robots = sitemap.Robots(sitemap.RobotsInput{All: sitemap.HideAll}), access.RobotsHide
		return doc, nil
	}
	doc.Body = sitemap.Robots(sitemap.RobotsInput{
		Sitemap:  s.base.String() + address.Path(s.mode, address.Sitemap{}),
		Disallow: sitemap.DisallowedPaths(),
	})
	doc.Robots = access.RobotsIndex
	return doc, nil
}
