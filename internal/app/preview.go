// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/auth"
	"github.com/divbast/pisati/internal/core/blog"
	"github.com/divbast/pisati/internal/core/post"
	"github.com/divbast/pisati/internal/core/render"
	"github.com/divbast/pisati/internal/store/storedb"
)

// previewTries is how many times a preview reads its post again when
// what it read changed while it drew the render, before it serves its
// last draw without keeping it: a change each time it draws means the
// writer is busy elsewhere.
const previewTries = 3

// PreviewMode is whose preview a Preview is, which the bar above it says.
// The zero PreviewMode is none, which no Preview has.
type PreviewMode uint8

// The modes.
const (
	// PreviewDraft is the writer's preview of a post its readers do not
	// see: a draft, or a scheduled post before its time.
	PreviewDraft PreviewMode = iota + 1
	// PreviewChanges is the writer's preview of a published post's
	// working copy, while its readers still see its public revision.
	PreviewChanges
	// PreviewShared is a draft shown through its share link.
	PreviewShared
)

// Preview is a post's working copy as its page in its blog's layout shows
// it: the blog, the post, the render of its working copy, whose preview
// it is, and the date it shows: its writer's, else when it first went
// public, in its blog's time zone; the zero time for neither.
type Preview struct {
	Blog   BlogPage
	Post   PostView
	Render PostRender
	Mode   PreviewMode
	Date   time.Time
}

// BlogPage is what a blog's pages show of it around a post: the blog;
// its description and signature as they are drawn for its writer now,
// and what each needs of the page, as PostRender's Styles, Frames and
// Media are (a description is one line, which holds no frame or media);
// the name of its CSS file, as rewritten for its writer's trust now, and
// whether that file loads remote fonts; and its menu.
type BlogPage struct {
	Blog                               blog.Blog
	Description, Signature             StoredHTML
	DescriptionStyles, SignatureStyles bool
	SignatureFrames, SignatureMedia    []string
	CSS                                string
	RemoteFonts                        bool
	Menu                               []MenuPage
}

// MenuPage is a published page as its blog's menu shows it: its title,
// its own or else its display title, "" for neither, and its slug.
type MenuPage struct {
	Title string
	Slug  post.Slug
}

// PostRender is the render of a post as its page shows it: its HTML;
// the trust it was drawn for; its display title; its tags, as written, in order; what the page needs
// for it: the maths stylesheet, style attributes, and the origins its
// frames and its media load from, each once, sorted, in the form
// render.Origin writes; whether the blog's signature is left out; and how
// many of its maths expressions could not be drawn.
type PostRender struct {
	Body            StoredHTML
	Trust           render.Trust
	DisplayTitle    string
	Tags            []string
	Maths, Styles   bool
	Frames, Media   []string
	SignatureHidden bool
	MathsFailed     int
}

// Preview returns the working copy of the post id of the account of s in
// its blog's layout: PreviewChanges for a published post, PreviewDraft
// for any other. The render of the working copy is the one kept for it
// when it was made for the copy's version and passes Fresh for the
// writer's role now; else it is drawn, kept, and served once kept. The
// blog's description, signature and CSS pass the same check, and are
// drawn again, and stored, when they fail it. It returns ownedPost's
// errors.
func (p *Posts) Preview(ctx context.Context, s Session, id account.PublicID) (Preview, error) {
	if err := p.Made(); err != nil {
		return Preview{}, err
	}
	if _, err := writerOf(s); err != nil {
		return Preview{}, err
	}
	return p.preview(ctx, func(q *storedb.Queries) (storedb.OwnedPostRow, error) {
		return ownedPost(ctx, q, s, id)
	}, func(state post.State) PreviewMode {
		if _, ok := state.(post.Published); ok {
			return PreviewChanges
		}
		return PreviewDraft
	})
}

// SharedPreview returns the draft the share link t shows, as Preview
// does, as PreviewShared, found as Shares.View finds it, in the same read
// transaction as the post: *NotFound for a link that does not work, as
// View says.
func (p *Posts) SharedPreview(ctx context.Context, t auth.Token) (Preview, error) {
	if err := p.Made(); err != nil {
		return Preview{}, err
	}
	if err := p.shares.Made(); err != nil {
		return Preview{}, err
	}
	// The link is read with the post in each transaction, the one that
	// keeps a render among them, so that a link withdrawn or ended
	// meanwhile shows nothing.
	return p.preview(ctx, func(q *storedb.Queries) (storedb.OwnedPostRow, error) {
		shared, err := p.shares.viewIn(ctx, q, t)
		if err != nil {
			return storedb.OwnedPostRow{}, err
		}
		return sharedPost(ctx, q, shared)
	}, func(post.State) PreviewMode { return PreviewShared })
}

// sharedPost returns, through q, the row of the post shared shows, with
// its blog: the post of that ID, in a blog of the writer's. *NotFound
// when there is none, as when it was deleted or moved since.
func sharedPost(ctx context.Context, q *storedb.Queries, shared SharedPost) (storedb.OwnedPostRow, error) {
	row, err := q.OwnedPost(ctx, storedb.OwnedPostParams{PublicID: shared.PublicID.String(), UserID: int64(shared.Writer)})
	if errors.Is(err, sql.ErrNoRows) {
		return storedb.OwnedPostRow{}, &NotFound{}
	}
	if err != nil {
		return storedb.OwnedPostRow{}, fmt.Errorf("a shared post cannot be read from the database: %w", err)
	}
	if row.ID != int64(shared.Post) {
		return storedb.OwnedPostRow{}, &NotFound{}
	}
	return row, nil
}

// previewRead is what one read of a preview finds: the post and its
// blog, the writer's role and the embed hosts now, the blog's CSS, the
// render kept of the post's working copy, if any, and the blog's
// published pages.
type previewRead struct {
	row        storedb.OwnedPostRow
	blogRow    storedb.Blog
	role       account.Role
	embeds     render.EmbedHosts
	css        storedb.BlogCSSRow
	hasCSS     bool
	working    storedb.WorkingRenderRow
	hasWorking bool
	menu       []storedb.PublishedPagesOfBlogRow
	// fp is the fingerprint of the libraries a render made now has.
	fp render.Fingerprint
}

// trust returns the trust of the writer's role now.
func (r previewRead) trust() render.Trust { return render.TrustOf(r.role) }

// stamp returns the stamp a render of the post made now would have.
func (r previewRead) stamp() Stamp {
	return RenderStamp(r.fp, r.trust(), mathsOf(r.row.BlogMaths), r.embeds)
}

// preview is Preview and SharedPreview: it reads the post with read, and
// its mode with mode, and serves only what passes the serve-time checks,
// drawing and storing first what does not, on at most previewTries reads.
// A draw that is kept is served at once, made for the copy and the role
// its read found, whatever changes after the keep, as is one whose maths
// was left undrawn for a reason that passes, which is not kept. When the
// post changes while its copy is drawn on each read, the last draw is
// served, made for that read's copy and role, and not kept. A blog whose
// texts change while they are drawn on every read is an error.
func (p *Posts) preview(ctx context.Context, read func(*storedb.Queries) (storedb.OwnedPostRow, error),
	mode func(post.State) PreviewMode,
) (Preview, error) {
	for try := 1; try <= previewTries; try++ {
		r, err := p.readPreview(ctx, read)
		if err != nil {
			return Preview{}, err
		}
		if !blogFreshFor(r) {
			if try == previewTries {
				return Preview{}, fmt.Errorf("a blog changed each of the %d times its texts were drawn", previewTries)
			}
			if err := p.refreshBlog(ctx, r.blogRow.ID); err != nil {
				return Preview{}, err
			}
			continue
		}
		if workingFresh(r) {
			return p.previewOf(r, mode)
		}
		drawn, kept, err := p.drawWorking(ctx, read, r)
		if err != nil {
			return Preview{}, err
		}
		if kept || try == previewTries {
			r.working, r.hasWorking = drawn, true
			return p.previewOf(r, mode)
		}
	}
	return Preview{}, fmt.Errorf("a preview read its post %d times and served none, %s", previewTries, bug)
}

// readPreview reads what a preview shows, in one read transaction.
func (p *Posts) readPreview(ctx context.Context, read func(*storedb.Queries) (storedb.OwnedPostRow, error),
) (previewRead, error) {
	r := previewRead{fp: p.renderer.fingerprint()}
	err := p.store.InReadTx(ctx, func(q *storedb.Queries) error {
		var err error
		if r.row, err = read(q); err != nil {
			return err
		}
		if r.blogRow, err = q.BlogByID(ctx, r.row.BlogID); err != nil {
			return fmt.Errorf("a post's blog cannot be read from the database: %w", err)
		}
		if r.role, err = roleOf(ctx, q, auth.UserID(r.blogRow.UserID)); err != nil {
			return err
		}
		if r.embeds, err = loadEmbeds(ctx, q); err != nil {
			return err
		}
		r.css, err = q.BlogCSS(ctx, r.blogRow.ID)
		switch {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return fmt.Errorf("a blog's CSS cannot be read from the database: %w", err)
		default:
			r.hasCSS = true
		}
		r.working, err = q.WorkingRender(ctx, r.row.ID)
		switch {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return fmt.Errorf("a post's kept render cannot be read from the database: %w", err)
		default:
			r.hasWorking = true
		}
		if r.menu, err = q.PublishedPagesOfBlog(ctx, storedb.PublishedPagesOfBlogParams{
			BlogID: r.blogRow.ID, Most: post.MaxPages,
		}); err != nil {
			return fmt.Errorf("a blog's pages cannot be read from the database: %w", err)
		}
		return nil
	})
	return r, err
}

// blogFreshFor reports whether the blog's texts r read pass
// FreshBlogTexts for the writer now, and it has a CSS file, rewritten for
// the writer's trust now: neither may be served otherwise.
func blogFreshFor(r previewRead) bool {
	if !r.hasCSS || trustOfRole(r.css.RewrittenRole) != r.trust() {
		return false
	}
	role, err := account.ParseRole(r.blogRow.RenderedRole)
	if err != nil {
		return false
	}
	version, ok := storedVersion(r.blogRow.RendererVersion)
	if !ok {
		return false
	}
	stored := StoredBlogTexts{
		Description: StoredHTML{s: r.blogRow.DescriptionHtml}, Signature: StoredHTML{s: r.blogRow.SignatureHtml},
		Version: version, Role: role, Stamp: Stamp{s: r.blogRow.RenderStamp},
	}
	return FreshBlogTexts(stored, r.role, BlogTextsStamp(r.fp, r.trust(), r.embeds))
}

// storedVersion returns n, a renderer's version as the database holds
// it, as a render.Version, and false for a value no version has.
func storedVersion(n int64) (render.Version, bool) {
	if n < 0 || n > math.MaxUint32 {
		return 0, false
	}
	return render.Version(n), true
}

// refreshBlog draws the texts of the blog id again for its writer's role
// and the embed hosts now, outside any transaction, as highlighting may
// take a second; then, in one write transaction, keeps them when the
// blog's inputs are still what they were drawn for, rewriting its CSS
// when it was rewritten for another trust, or making its CSS file when it
// has none. When an input changed between, it keeps nothing, and the
// preview's next read draws them again.
func (p *Posts) refreshBlog(ctx context.Context, id int64) error {
	var in blogInput
	var embeds render.EmbedHosts
	if err := p.store.InReadTx(ctx, func(q *storedb.Queries) error {
		row, err := q.BlogInputByID(ctx, id)
		if err != nil {
			return fmt.Errorf("a blog cannot be read from the database: %w", err)
		}
		in = blogInput(row)
		embeds, err = loadEmbeds(ctx, q)
		return err
	}); err != nil {
		return err
	}
	drawn, err := p.renderer.rerenderBlog(ctx, in, embeds)
	if err != nil {
		return err
	}
	if p.afterBlogDraw != nil {
		p.afterBlogDraw()
	}
	fp := p.renderer.fingerprint()
	return inTx(ctx, p.store, func(q *storedb.Queries, _ *opLog) error {
		row, err := q.BlogInputByID(ctx, id)
		if err != nil {
			return fmt.Errorf("a blog cannot be read from the database: %w", err)
		}
		now, err := loadEmbeds(ctx, q)
		if err != nil {
			return err
		}
		if blogInput(row).keyOf(fp, now) != in.keyOf(fp, embeds) {
			return nil
		}
		if err := setBlogRender(ctx, q, drawn, BlogTextsStamp(fp, trustOfRole(in.WriterRole), embeds), p.clock()); err != nil {
			return err
		}
		if in.CssSource.Valid {
			return nil
		}
		// Every blog has a CSS file, made with the blog; one that has
		// none is given its file, with no custom CSS.
		role, err := account.ParseRole(in.WriterRole)
		if err != nil {
			return fmt.Errorf("a writer's role in the database: %w", err)
		}
		return storeCSS(ctx, q, id, cssRow{hue: in.AccentHue, role: role, saved: p.clock()})
	})
}

// workingFresh reports whether the render r read of the post's working
// copy may be served: made for the copy's version, and passing Fresh for
// the writer now.
func workingFresh(r previewRead) bool {
	if !r.hasWorking || r.working.Version != r.row.Version {
		return false
	}
	role, err := account.ParseRole(r.working.RenderedRole)
	if err != nil {
		return false
	}
	version, ok := storedVersion(r.working.RendererVersion)
	if !ok {
		return false
	}
	stored := StoredRender{
		Body: StoredHTML{s: r.working.Html}, Version: version, Role: role, Stamp: Stamp{s: r.working.Stamp},
	}
	return Fresh(stored, r.role, r.stamp())
}

// drawWorking draws the working copy r read, outside any transaction, as
// drawing maths may take seconds, then keeps the render in a write
// transaction when the post, its writer's role, the blog's maths switch
// and the embed hosts are still what it was drawn for; otherwise it keeps
// nothing, and the next read finds what changed. A render whose maths
// was left undrawn for a reason that passes is never kept, so the next
// preview draws it again, and is returned as kept, to be served at once.
// It returns the render as its row would hold it, and whether it may be
// served as it is.
func (p *Posts) drawWorking(ctx context.Context, read func(*storedb.Queries) (storedb.OwnedPostRow, error),
	r previewRead,
) (storedb.WorkingRenderRow, bool, error) {
	public, ok := account.ParsePublicID(r.row.PublicID)
	if !ok {
		return storedb.WorkingRenderRow{}, false, errors.New("a post's public ID in the database is not one")
	}
	_, c, err := postOf(r.row)
	if err != nil {
		return storedb.WorkingRenderRow{}, false, err
	}
	base, err := p.renderer.base(r.row.BlogName)
	if err != nil {
		return storedb.WorkingRenderRow{}, false, err
	}
	stamp := r.stamp()
	out, outcome, err := p.renderer.draw(ctx, public, render.Input{
		Text: c.Text.String(), Font: c.Font, Lang: c.Lang, Dir: c.Dir, Base: base, Maths: mathsOf(r.row.BlogMaths),
		Trust: r.trust(), IDs: render.NewIDPrefix(public), Embeds: r.embeds,
	})
	if err != nil {
		return storedb.WorkingRenderRow{}, false, fmt.Errorf("the working copy of the post %s cannot be drawn: %w",
			public, err)
	}
	cols, err := columnsOf(out, r.role, stamp)
	if err != nil {
		return storedb.WorkingRenderRow{}, false, err
	}
	drawn := storedb.WorkingRenderRow{
		Version: r.row.Version, Stamp: stamp.String(), Html: cols.html, ExcerptHtml: cols.excerpt,
		Summary: cols.summary, DisplayTitle: cols.title, Tags: cols.tags, NeedsMaths: cols.maths, NeedsCode: cols.code,
		NeedsStyles: cols.styles, FrameOrigins: cols.frames, MediaOrigins: cols.media,
		SignatureHidden: cols.signatureHidden, MathsFailed: cols.mathsFailed,
		RendererVersion: int64(render.CurrentVersion), RenderedRole: r.role.String(),
	}
	if p.afterDraw != nil {
		p.afterDraw()
	}
	if outcome == mathsTransient {
		return drawn, true, nil
	}
	kept := false
	err = inTx(ctx, p.store, func(q *storedb.Queries, _ *opLog) error {
		now, err := read(q)
		if err != nil {
			return err
		}
		role, err := roleOf(ctx, q, auth.UserID(r.blogRow.UserID))
		if err != nil {
			return err
		}
		embeds, err := loadEmbeds(ctx, q)
		if err != nil {
			return err
		}
		if now.Version != r.row.Version || now.BlogID != r.row.BlogID ||
			RenderStamp(r.fp, render.TrustOf(role), mathsOf(now.BlogMaths), embeds) != stamp ||
			render.TrustOf(role) != r.trust() {
			return nil
		}
		if err := q.SetWorkingRender(ctx, storedb.SetWorkingRenderParams{
			PostID: now.ID, Version: now.Version, Stamp: stamp.String(), Html: cols.html, ExcerptHtml: cols.excerpt,
			Summary: cols.summary, DisplayTitle: cols.title, Tags: cols.tags, NeedsMaths: cols.maths,
			NeedsCode: cols.code, NeedsStyles: cols.styles, FrameOrigins: cols.frames, MediaOrigins: cols.media,
			SignatureHidden: cols.signatureHidden, MathsFailed: cols.mathsFailed,
			RendererVersion: int64(render.CurrentVersion), RenderedRole: role.String(),
		}); err != nil {
			return fmt.Errorf("a post's working copy drawn cannot be kept in the database: %w", err)
		}
		kept = true
		return nil
	})
	if err == nil && kept && p.afterKeep != nil {
		p.afterKeep()
	}
	return drawn, kept, err
}

// previewOf returns r as a Preview, every render in it fresh, of the mode
// mode gives the post's state.
func (p *Posts) previewOf(r previewRead, mode func(post.State) PreviewMode) (Preview, error) {
	b, err := blogOf(r.blogRow, p.zones)
	if err != nil {
		return Preview{}, err
	}
	was, held, err := postOf(r.row)
	if err != nil {
		return Preview{}, err
	}
	loc, err := p.zones(r.row.BlogTimeZone)
	if err != nil {
		return Preview{}, fmt.Errorf("a blog's time zone in the database, %q, cannot be loaded: %w", r.row.BlogTimeZone, err)
	}
	var tags []string
	if err := json.Unmarshal([]byte(r.working.Tags), &tags); err != nil {
		return Preview{}, fmt.Errorf("a kept render's tags in the database cannot be read: %w", err)
	}
	if r.working.MathsFailed < 0 {
		return Preview{}, errors.New("a kept render's count of maths not drawn in the database is below 0")
	}
	var date time.Time
	if d, ok := was.Date.Time(); ok {
		date = d.In(loc)
	} else if f, ok := was.FirstPublic.Time(); ok {
		date = f.In(loc)
	}
	menu := make([]MenuPage, 0, len(r.menu))
	for _, m := range r.menu {
		slug, err := post.ParseSlug(m.Slug)
		if err != nil {
			return Preview{}, fmt.Errorf("a page's slug in the database: %w", err)
		}
		title := m.Title
		if title == "" {
			title = m.DisplayTitle
		}
		menu = append(menu, MenuPage{Title: title, Slug: slug})
	}
	return Preview{
		Blog: BlogPage{
			Blog: b, Description: StoredHTML{s: r.blogRow.DescriptionHtml}, Signature: StoredHTML{s: r.blogRow.SignatureHtml},
			DescriptionStyles: r.blogRow.DescriptionNeedsStyles == 1, SignatureStyles: r.blogRow.SignatureNeedsStyles == 1,
			SignatureFrames: strings.Fields(r.blogRow.SignatureFrameOrigins),
			SignatureMedia:  strings.Fields(r.blogRow.SignatureMediaOrigins),
			CSS:             r.css.Hash, RemoteFonts: r.css.RemoteFonts == 1, Menu: menu,
		},
		Post: PostView{
			Post: was, Copy: workingCopyOf(r.row, was, held, loc), Zone: b.Settings.Zone,
		},
		Render: PostRender{
			Body: StoredHTML{s: r.working.Html}, Trust: trustOfRole(r.working.RenderedRole),
			DisplayTitle: r.working.DisplayTitle, Tags: tags,
			Maths: r.working.NeedsMaths == 1, Styles: r.working.NeedsStyles == 1,
			Frames: strings.Fields(r.working.FrameOrigins), Media: strings.Fields(r.working.MediaOrigins),
			SignatureHidden: r.working.SignatureHidden == 1, MathsFailed: int(r.working.MathsFailed),
		},
		Mode: mode(was.State),
		Date: date,
	}, nil
}
