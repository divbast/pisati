// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// postFields are a published post or page with its public revision, as
// the reading queries return each: the post, the revision's text
// settings, times and render, what made that render, and where the post
// sits in its blog's order.
type postFields = struct {
	ID              int64
	PublicID        string
	Kind            string
	Slug            string
	WriterDate      sql.NullInt64
	FirstPublicAt   sql.NullInt64
	RevisionID      int64
	Title           string
	Font            string
	Lang            string
	Dir             string
	SavedAt         int64
	RenderedAt      int64
	HTML            string
	ExcerptHTML     sql.NullString
	Summary         string
	DisplayTitle    string
	Tags            string
	NeedsMaths      int64
	NeedsStyles     int64
	FrameOrigins    string
	MediaOrigins    string
	SignatureHidden int64
	MathsFailed     int64
	RendererVersion int64
	RenderedRole    string
	RenderStamp     string
	OrderedAt       sql.NullInt64
}

// postRead is a post a reader's page read, to be shown.
type postRead postFields

// postsOf returns rows, which a reading query returned with err, as
// postReads.
func postsOf[R ~postFields](rows []R, err error) ([]postRead, error) {
	if err != nil {
		return nil, fmt.Errorf("a blog's posts cannot be read from the database: %w", err)
	}
	out := make([]postRead, len(rows))
	for i, r := range rows {
		out[i] = postRead(r)
	}
	return out, nil
}

// onePost returns row, which a query of one post returned with err, as a
// postRead: *NotFoundError for no row.
func onePost[R ~postFields](row R, err error) (postRead, error) {
	if errors.Is(err, sql.ErrNoRows) {
		return postRead{}, &NotFoundError{}
	}
	if err != nil {
		return postRead{}, fmt.Errorf("a post cannot be read from the database: %w", err)
	}
	return postRead(row), nil
}

// neighbourOf returns row, which a query of a novel's next post returned
// with err, as a list of it, empty for no row.
func neighbourOf[R ~postFields](row R, err error) ([]postRead, error) {
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("a post next to another cannot be read from the database: %w", err)
	}
	return []postRead{postRead(row)}, nil
}

// archiveFields are a post as the archive's queries return it.
type archiveFields = struct {
	ID              int64
	Slug            string
	WriterDate      sql.NullInt64
	FirstPublicAt   sql.NullInt64
	RevisionID      int64
	Title           string
	DisplayTitle    string
	Lang            string
	Dir             string
	SavedAt         int64
	RenderedAt      int64
	RendererVersion int64
	RenderedRole    string
	RenderStamp     string
}

// archiveRead is a post an archive's page read, to be listed.
type archiveRead archiveFields

// archiveOf returns rows, which an archive's query returned with err, as
// archiveReads.
func archiveOf[R ~archiveFields](rows []R, err error) ([]archiveRead, error) {
	if err != nil {
		return nil, fmt.Errorf("a blog's archive cannot be read from the database: %w", err)
	}
	out := make([]archiveRead, len(rows))
	for i, r := range rows {
		out[i] = archiveRead(r)
	}
	return out, nil
}

// drawnRender is a revision's render drawn again for a reader's page, as
// its row holds it, and when it was drawn.
type drawnRender struct {
	cols renderColumns
	at   time.Time
}

// freshness is what decides whether a render of a post may be shown: the
// fingerprint of the libraries a render made now has, the embed hosts
// now, the role of the post's writer now, and its blog's maths switch.
type freshness struct {
	fp     render.Fingerprint
	embeds render.EmbedHosts
	role   account.Role
	maths  render.MathsSwitch
}

// fresh reports whether a render made by the renderer of version, for a
// writer of role, under stamp, as the database spells them, may be shown:
// Fresh for the writer now.
func (f freshness) fresh(version int64, role, stamp string) bool {
	current := RenderStamp(f.fp, render.TrustOf(f.role), f.maths, f.embeds)
	return freshAs(version, role, stamp, f.role.String(), current)
}

// freshness returns what decides whether a render may be shown on f's
// page.
func (f readerFrame) freshness() freshness {
	return freshness{fp: f.fp, embeds: f.embeds, role: f.rb.role, maths: f.rb.blog.Settings.Maths}
}

// fresh reports whether a render made by the renderer of version, for a
// writer of role, under stamp, as the database spells them, may be shown
// on f's page: Fresh for the blog's writer now.
func (f readerFrame) fresh(version int64, role, stamp string) bool {
	return f.freshness().fresh(version, role, stamp)
}

// shown returns rows as the posts f's page shows, each render fresh: one
// that is not is drawn again first (redraw). It moves f's Modified on to
// the latest time any of them was saved or drawn again.
func (r *Reading) shown(ctx, limit context.Context, f *readerFrame, rows []postRead) ([]PublicPost, error) {
	out := make([]PublicPost, 0, len(rows))
	for _, row := range rows {
		if !f.fresh(row.RendererVersion, row.RenderedRole, row.RenderStamp) {
			d, err := r.redraw(ctx, limit, f.freshness(), row.RevisionID)
			if err != nil {
				return nil, err
			}
			row = row.with(d)
		}
		p, err := publicPostOf(row, f.loc)
		if err != nil {
			return nil, err
		}
		f.Modified = latest(f.Modified, millisUTC(row.SavedAt), millisUTC(row.RenderedAt))
		f.Changed = latest(f.Changed, millisUTC(row.SavedAt), millisUTC(row.RenderedAt))
		out = append(out, p)
	}
	return out, nil
}

// with returns p with the render d in place of the one it read.
func (p postRead) with(d drawnRender) postRead {
	c := d.cols
	p.HTML, p.ExcerptHTML, p.Summary, p.DisplayTitle, p.Tags = c.html, c.excerpt, c.summary, c.title, c.tags
	p.NeedsMaths, p.NeedsStyles, p.FrameOrigins, p.MediaOrigins = c.maths, c.styles, c.frames, c.media
	p.SignatureHidden, p.MathsFailed = c.signatureHidden, c.mathsFailed
	p.RendererVersion, p.RenderedRole, p.RenderStamp = int64(render.CurrentVersion), c.role, c.stamp.String()
	p.RenderedAt = d.at.UnixMilli()
	return p
}

// publicPostOf returns row as a PublicPost, its dates in loc.
func publicPostOf(row postRead, loc *time.Location) (PublicPost, error) {
	var errs []error
	id, ok := account.ParsePublicID(row.PublicID)
	if !ok {
		errs = append(errs, errors.New("its public ID is not one"))
	}
	slug, err := post.ParseSlug(row.Slug)
	if err != nil {
		errs = append(errs, err)
	}
	kind, ok := post.ParseKind(row.Kind)
	if !ok {
		errs = append(errs, errors.New("its kind is not one"))
	}
	font, ok := render.ParseFont(row.Font)
	if !ok {
		errs = append(errs, errors.New("its font is not one"))
	}
	dir, ok := render.ParseDir(row.Dir)
	if !ok {
		errs = append(errs, errors.New("its direction is not one"))
	}
	if !row.FirstPublicAt.Valid {
		errs = append(errs, errors.New("it is published, but has no time it first went public"))
	}
	if row.MathsFailed < 0 {
		errs = append(errs, errors.New("its count of maths not drawn is below 0"))
	}
	var tags []string
	if err := json.Unmarshal([]byte(row.Tags), &tags); err != nil {
		errs = append(errs, fmt.Errorf("its tags cannot be read: %w", err))
	}
	if err := errors.Join(errs...); err != nil {
		return PublicPost{}, fmt.Errorf("a published post in the database cannot be read: %w", err)
	}
	first := millisUTC(row.FirstPublicAt.Int64)
	return PublicPost{
		ID: id, Slug: slug, Kind: kind, Title: row.Title, Font: font, Lang: row.Lang, Dir: dir,
		Date: dateOf(row.WriterDate, first, loc), FirstPublic: first, Changed: millisUTC(row.SavedAt),
		Summary: row.Summary,
		Render: PostRender{
			Body: StoredHTML{s: row.HTML}, Trust: trustOfRole(row.RenderedRole), DisplayTitle: row.DisplayTitle,
			Tags: tags, Maths: row.NeedsMaths == 1, Styles: row.NeedsStyles == 1,
			Frames: strings.Fields(row.FrameOrigins), Media: strings.Fields(row.MediaOrigins),
			SignatureHidden: row.SignatureHidden == 1, MathsFailed: int(row.MathsFailed),
		},
		Excerpt: StoredHTML{s: row.ExcerptHTML.String},
	}, nil
}

// dateOf returns the date a post shows, in loc: the writer's, written,
// else first, when it first went public.
func dateOf(written sql.NullInt64, first time.Time, loc *time.Location) time.Time {
	if written.Valid {
		return millisUTC(written.Int64).In(loc)
	}
	return first.In(loc)
}

// archiveYears returns rows as an archive's years, in their order, each
// post's date in f's blog's time zone. An untitled post's display title is
// its render's, drawn again first when it is not fresh (redraw). It moves
// f's Modified on as shown does.
func (r *Reading) archiveYears(ctx, limit context.Context, f *readerFrame, rows []archiveRead) ([]ArchiveYear, error) {
	var years []ArchiveYear
	for _, row := range rows {
		title := row.Title
		if title == "" {
			if !f.fresh(row.RendererVersion, row.RenderedRole, row.RenderStamp) {
				d, err := r.redraw(ctx, limit, f.freshness(), row.RevisionID)
				if err != nil {
					return nil, err
				}
				row.DisplayTitle, row.RenderedAt = d.cols.title, d.at.UnixMilli()
			}
			title = row.DisplayTitle
		}
		slug, err := post.ParseSlug(row.Slug)
		if err != nil {
			return nil, fmt.Errorf("a post's slug in the database: %w", err)
		}
		if !row.FirstPublicAt.Valid {
			return nil, errors.New("a published post in the database has no time it first went public")
		}
		dir, ok := render.ParseDir(row.Dir)
		if !ok {
			return nil, fmt.Errorf("a post's direction in the database, %q, is not one", row.Dir)
		}
		date := dateOf(row.WriterDate, millisUTC(row.FirstPublicAt.Int64), f.loc)
		if len(years) == 0 || years[len(years)-1].Year != date.Year() {
			years = append(years, ArchiveYear{Year: date.Year()})
		}
		last := &years[len(years)-1]
		last.Items = append(last.Items, ArchiveItem{Title: title, Slug: slug, Lang: row.Lang, Dir: dir, Date: date})
		f.Modified = latest(f.Modified, millisUTC(row.SavedAt), millisUTC(row.RenderedAt))
		f.Changed = latest(f.Changed, millisUTC(row.SavedAt), millisUTC(row.RenderedAt))
	}
	return years, nil
}

// redraw returns the revision rev's render drawn again for a page that
// shows renders fresh by fr, through the gate: the draw running for rev,
// else one started now. It waits until limit ends, which is
// StaleRenderLimit after the request began; past it, it is
// ErrRenderBusy, and the draw goes on for the requests after. A render
// drawn for a trust other than the one fr was read for, as when the
// writer's role changed meanwhile, is never shown: it is ErrRenderBusy
// too, and the next request reads the role again. It is ctx's error when
// the request itself ended.
func (r *Reading) redraw(ctx, limit context.Context, fr freshness, rev int64) (drawnRender, error) {
	if err := ctx.Err(); err != nil {
		return drawnRender{}, err
	}
	if limit.Err() != nil {
		return drawnRender{}, ErrRenderBusy
	}
	// The draw is shared: a request that ends while it draws, as one whose
	// reader went away, leaves it to finish for the others, for at most
	// RerenderTryLimit, as long as a rerender job gives its rows.
	d, err := r.gate.do(limit, rev, func() (drawnRender, error) {
		bound, cancel := context.WithTimeout(context.WithoutCancel(ctx), RerenderTryLimit)
		defer cancel()
		return r.drawRevision(bound, rev)
	})
	if err != nil {
		return drawnRender{}, busyOr(ctx, limit, err)
	}
	if !fr.fresh(int64(render.CurrentVersion), d.cols.role, d.cols.stamp.String()) {
		return drawnRender{}, ErrRenderBusy
	}
	return d, nil
}

// refreshTexts draws the blog id's texts again and stores them, through
// the texts gate, as redraw draws a render: shared with the requests
// asking at the same time, waited for until limit ends, ErrRenderBusy
// past it, and cancelled after RerenderTryLimit.
func (r *Reading) refreshTexts(ctx, limit context.Context, id int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if limit.Err() != nil {
		return ErrRenderBusy
	}
	_, err := r.texts.do(limit, id, func() (struct{}, error) {
		bound, cancel := context.WithTimeout(context.WithoutCancel(ctx), RerenderTryLimit)
		defer cancel()
		return struct{}{}, r.renderer.refreshBlog(bound, id, r.onBlogDraw)
	})
	if err != nil {
		return busyOr(ctx, limit, err)
	}
	return nil
}

// busyOr returns err, which a gate answered, as a request sees it: ctx's
// error when the request ended; ErrRenderBusy when limit ended first, or
// no draw may start as Pisati stops; else err.
func busyOr(ctx, limit context.Context, err error) error {
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, errDrawsClosed), limit.Err() != nil && errors.Is(err, limit.Err()):
		return ErrRenderBusy
	}
	return err
}

// drawRevision draws the revision id again for its writer's role and the
// embed hosts now, outside any transaction, as drawing maths may take
// seconds; then, in one write transaction, stores it when the revision's
// inputs are still what it was drawn for, as the rerender job stores
// one, recording that it changed now. A render whose inputs changed
// meanwhile, or whose maths was left undrawn for a reason that passes, is
// returned to be shown once and not stored, so that the next request
// draws it again.
func (r *Reading) drawRevision(ctx context.Context, id int64) (drawnRender, error) {
	var in revisionInput
	var embeds render.EmbedHosts
	var links mentionLinks
	if err := r.store.InReadTx(ctx, func(q *storedb.Queries) error {
		row, err := q.RevisionInputByID(ctx, id)
		if err != nil {
			return fmt.Errorf("a revision to draw again cannot be read from the database: %w", err)
		}
		in = revisionInput(row)
		if links, err = linksOf(ctx, q, in.PostID); err != nil {
			return err
		}
		embeds, err = loadEmbeds(ctx, q)
		return err
	}); err != nil {
		return drawnRender{}, err
	}
	cols, outcome, err := r.renderer.rerenderRevision(ctx, in, embeds, links.links)
	if err != nil {
		return drawnRender{}, err
	}
	if r.onDraw != nil {
		r.onDraw(ctx)
	}
	d := drawnRender{cols: cols, at: millisUTC(r.renderer.clock().UnixMilli())}
	if outcome == mathsTransient {
		return d, nil
	}
	fp := r.renderer.fingerprint()
	err = inTx(ctx, r.store, func(q *storedb.Queries, _ *opLog) error {
		row, err := q.RevisionInputByID(ctx, id)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("a revision drawn again cannot be read from the database: %w", err)
		}
		now, err := loadEmbeds(ctx, q)
		if err != nil {
			return err
		}
		nowLinks, err := linksOf(ctx, q, row.PostID)
		if err != nil {
			return err
		}
		if revisionInput(row).keyOf(fp, now, nowLinks.key) != in.keyOf(fp, embeds, links.key) {
			return nil
		}
		// What the render was made for, now: a role of the same trust is
		// the one stored.
		cols.role = row.WriterRole
		return setRevisionRender(ctx, q, r.renderer, id, cols, d.at)
	})
	if err != nil {
		return drawnRender{}, err
	}
	d.cols = cols
	return d, nil
}
