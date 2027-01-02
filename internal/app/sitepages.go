// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/admin"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// SitePage is one of the site's two pages, About and Privacy. The zero
// SitePage is none.
type SitePage uint8

// The site's pages.
const (
	// PageAbout is the About page, at /about.
	PageAbout SitePage = iota + 1
	// PagePrivacy is the Privacy page, at /privacy.
	PagePrivacy
)

// allSitePages returns the site's pages, in the order the footer lists
// them.
func allSitePages() [2]SitePage { return [2]SitePage{PageAbout, PagePrivacy} }

// String returns p as the database and its address spell it, about or
// privacy; "" for the zero SitePage and for any value that is not one of
// the constants.
func (p SitePage) String() string {
	switch p {
	case PageAbout:
		return "about"
	case PagePrivacy:
		return "privacy"
	}
	return ""
}

// SitePageText is a page's Markdown, as the panel edits it, and its
// version: 0 for a page that does not exist, then 1, and one more with
// each save.
type SitePageText struct {
	Markdown string
	Version  int64
}

// RenderedPage is a page drawn for its readers, as a user's post is: its
// HTML; whether it needs style attributes; the origins its frames and its
// media load from, each in the form render.Origin writes; and when it was
// saved.
type RenderedPage struct {
	HTML                       StoredHTML
	NeedsStyles                bool
	FrameOrigins, MediaOrigins []string
	Updated                    time.Time
}

// SitePageStaleError is a save of a page based on a version that is not
// the page's now: Theirs is the page as it is, so that the admin sees both
// texts. It is a *ConflictError too, as errors.As finds it.
type SitePageStaleError struct {
	Theirs SitePageText
}

func (*SitePageStaleError) Error() string {
	return "the page was saved by someone else since it was opened, so the save changes nothing"
}

// Unwrap returns a *ConflictError, which a transport answers as it does
// every refusal by what is stored already.
func (*SitePageStaleError) Unwrap() error { return &ConflictError{} }

// SitePagesDeps is what NewSitePages builds SitePages from, each
// required: the store the pages are kept in; Clock; Renderer, which draws
// them as it draws a post; Settings, whose changes to the embed hosts
// then draw the pages again, in their own transaction; Logger, the
// operator's log; and Mode, the site's mode, config.Site.Mode.
type SitePagesDeps struct {
	Store    *store.Store
	Clock    func() time.Time
	Renderer *Renderer
	Settings *Settings
	Logger   *slog.Logger
	Mode     site.Mode
}

// SitePages keeps the site's About and Privacy pages: the Markdown an
// admin writes in the panel and its render, which is a user's post's:
// the same renderer, the safe set of HTML, and frames and media from the
// embed hosts alone. A page exists while it has text (an emptied page keeps its version), and only on a site
// with many accounts. Its methods are safe for concurrent use. The zero
// SitePages has no database: its methods return an error.
type SitePages struct {
	store    *store.Store
	clock    func() time.Time
	renderer *Renderer
	history  *AdminHistory
	logger   *slog.Logger
	mode     site.Mode
}

// NewSitePages returns the SitePages d describes, and has d.Settings draw
// its pages again whenever the embed hosts change, or an error naming each
// of d's fields that is missing. Call it while wiring up, before the
// settings are used.
func NewSitePages(d SitePagesDeps) (*SitePages, error) {
	if err := missingDeps("app.NewSitePages", "SitePagesDeps",
		depNeed{"Store", "a store that store.Open returned", d.Store.DB() == nil},
		depNeed{"Clock", "a clock", d.Clock == nil},
		depNeed{"Renderer", "a renderer that NewRenderer returned", d.Renderer == nil},
		depNeed{"Settings", "settings that NewSettings returned", d.Settings.Made() != nil},
		depNeed{"Logger", "the operator's log", d.Logger == nil},
		depNeed{"Mode", "a site mode", d.Mode.String() == ""},
	); err != nil {
		return nil, err
	}
	p := &SitePages{
		store: d.Store, clock: d.Clock, renderer: d.Renderer, history: newAdminHistory(d.Store, d.Clock, d.Logger),
		logger: d.Logger, mode: d.Mode,
	}
	d.Settings.pages = p
	return p, nil
}

// Made returns nil for SitePages that NewSitePages made, and an error for
// any other, the zero SitePages and a nil one among them.
func (p *SitePages) Made() error {
	if p == nil || p.store == nil {
		return errors.New("app.SitePages was used without app.NewSitePages, " + bug)
	}
	return nil
}

// checkPage returns an error, a bug, for a page that is none of the
// constants.
func checkPage(which SitePage) error {
	if which.String() == "" {
		return fmt.Errorf("app.SitePages was given the page %d, which is none, %s", which, bug)
	}
	return nil
}

// textOf returns the page which as q holds it: the zero SitePageText for a
// page that does not exist.
func textOf(ctx context.Context, q *storedb.Queries, which SitePage) (SitePageText, bool, error) {
	row, err := q.SitePage(ctx, which.String())
	if errors.Is(err, sql.ErrNoRows) {
		return SitePageText{}, false, nil
	}
	if err != nil {
		return SitePageText{}, false, fmt.Errorf("a site page cannot be read from the database: %w", err)
	}
	return SitePageText{Markdown: row.Markdown, Version: row.Version}, true, nil
}

// Edit returns the text of the page which, as the admin of s edits it: the
// zero SitePageText for a page that does not exist. It returns
// panelAdmin's refusals of s, and a *NotFoundError on a site with one
// account, which has no such pages.
func (p *SitePages) Edit(ctx context.Context, s Session, which SitePage) (SitePageText, error) {
	if err := p.Made(); err != nil {
		return SitePageText{}, err
	}
	if err := checkPage(which); err != nil {
		return SitePageText{}, err
	}
	var text SitePageText
	err := p.store.InReadTx(ctx, func(q *storedb.Queries) error {
		if _, _, err := panelAdmin(ctx, q, s, p.clock()); err != nil {
			return err
		}
		if p.mode == site.ModeSingle {
			return &NotFoundError{}
		}
		var err error
		text, _, err = textOf(ctx, q, which)
		return err
	})
	if err != nil {
		return SitePageText{}, err
	}
	return text, nil
}

// Save saves text as the page which, drawn as a user's post is, by by, as
// admin.ActSettings on the site, when the page is at version basedOn: 0
// for a page that does not exist. It leaves one entry in the history,
// whose old and new values are the versions, "" for a page that did not
// exist. A text with no characters but white space empties the page: it
// keeps its row, with no text, at the next version, so that a save based
// on an older one is still stale. A text the page holds already, or none
// for a page with none, changes nothing, and leaves no entry.
//
// A page at another version is a *SitePageStaleError, which is a
// *ConflictError and holds the page as it is. A text of more than
// post.MaxTextBytes, or one that is not UTF-8, is an *InvalidError of
// FieldText, TooLong or Malformed; so is one that nests too deep to show.
// A site with one account has no such pages: a *NotFoundError. Each
// refusal changes nothing, as do ByAdmin's.
func (p *SitePages) Save(ctx context.Context, by Changer, which SitePage, text string, basedOn int64) error {
	if err := p.Made(); err != nil {
		return err
	}
	if err := checkPage(which); err != nil {
		return err
	}
	return inTx(ctx, p.store, func(q *storedb.Queries, ops *opLog) error {
		who, err := begin(ctx, q, by, p.clock(), admin.ActSettings, admin.Site{})
		if err != nil {
			return err
		}
		if p.mode == site.ModeSingle {
			return &NotFoundError{}
		}
		kept, _, err := textOf(ctx, q, which)
		if err != nil {
			return err
		}
		if kept.Version != basedOn {
			return &SitePageStaleError{Theirs: kept}
		}
		parsed, err := parseSitePageText(text)
		if err != nil {
			return err
		}
		// Text with nothing in it empties the page, which keeps its row and
		// takes the next version, so that a save based on an older one is
		// still stale: the page is missing, but never at a version it had.
		if parsed == kept.Markdown {
			return nil
		}
		next := kept.Version + 1
		if err := p.write(ctx, q, who, which, parsed, next); err != nil {
			return err
		}
		entry := Entry{
			Kind: admin.KindPageSaved, Target: EntryTarget{Kind: TargetPage, Name: which.String()},
			Old: versionName(kept.Version), New: versionName(next),
		}
		return p.history.record(ctx, q, ops, who, entry)
	})
}

// write draws text as the page which, through q, and stores it at
// version, saved by who.
func (p *SitePages) write(ctx context.Context, q *storedb.Queries, who changeBy, which SitePage, text string,
	version int64,
) error {
	embeds, err := loadEmbeds(ctx, q)
	if err != nil {
		return err
	}
	cols, err := p.draw(ctx, text, embeds)
	if err != nil {
		return err
	}
	if err := q.SaveSitePage(ctx, storedb.SaveSitePageParams{
		Which: which.String(), Markdown: text, Version: version, Stamp: cols.stamp.String(), HTML: cols.html,
		ExcerptHTML: cols.excerpt, Summary: cols.summary, DisplayTitle: cols.title, Tags: cols.tags,
		NeedsMaths: cols.maths, NeedsCode: cols.code, NeedsStyles: cols.styles, FrameOrigins: cols.frames,
		MediaOrigins: cols.media, SignatureHidden: cols.signatureHidden, MathsFailed: cols.mathsFailed,
		RendererVersion: int64(render.CurrentVersion), RenderedRole: cols.role, UpdatedAt: who.at.UnixMilli(),
		UpdatedBy: sql.NullInt64{Int64: int64(who.user), Valid: who.user > 0},
	}); err != nil {
		return fmt.Errorf("a site page cannot be saved in the database: %w", err)
	}
	return nil
}

// versionName returns v as an entry of the history holds it: "" for 0.
func versionName(v int64) string {
	if v == 0 {
		return ""
	}
	return strconv.FormatInt(v, 10)
}

// parseSitePageText returns text as a page holds it: "" for one with
// nothing but white space, else the text with its line breaks as post.ParseText
// reads them, which refuses what a post's text is refused for.
func parseSitePageText(text string) (string, error) {
	if strings.TrimSpace(text) == "" {
		return "", nil
	}
	t, err := post.ParseText(text)
	if err != nil {
		reason := Malformed
		if errors.Is(err, post.ErrTextLength) {
			reason = TooLong
		}
		return "", fmt.Errorf("%w: %w", &InvalidError{Field: FieldText, Reason: reason}, err)
	}
	return t.String(), nil
}

// draw draws text as a user's post is drawn, under the embed hosts embeds:
// on the site's root, with maths off. A text that nests too deep to show
// is an *InvalidError of FieldText with Malformed, wrapping render.ErrTooDeep.
func (p *SitePages) draw(ctx context.Context, text string, embeds render.EmbedHosts) (renderColumns, error) {
	trust := render.TrustOf(account.RoleUser)
	out, _, err := p.renderer.draw(ctx, account.PublicID{}, render.Input{
		Text: text, Maths: render.MathsOff, Trust: trust, Embeds: embeds,
	})
	if errors.Is(err, render.ErrTooDeep) {
		return renderColumns{}, fmt.Errorf("%w: %w", &InvalidError{Field: FieldText, Reason: Malformed}, err)
	}
	if err != nil {
		return renderColumns{}, fmt.Errorf("a site page cannot be drawn: %w", err)
	}
	return columnsOf(out, account.RoleUser, p.stamp(embeds))
}

// stamp returns the stamp of a page drawn now under the embed hosts
// embeds.
func (p *SitePages) stamp(embeds render.EmbedHosts) Stamp {
	return RenderStamp(p.renderer.fingerprint(), render.TrustOf(account.RoleUser), render.MathsOff, embeds)
}

// redrawIn draws each page again, through q, under the embed hosts embeds,
// in the write transaction of the change to them that caused it. A text
// that was drawn before draws again.
func (p *SitePages) redrawIn(ctx context.Context, q *storedb.Queries, embeds render.EmbedHosts) error {
	for _, which := range allSitePages() {
		kept, found, err := textOf(ctx, q, which)
		if err != nil {
			return err
		}
		if !found || kept.Markdown == "" {
			continue
		}
		cols, err := p.draw(ctx, kept.Markdown, embeds)
		if err != nil {
			return err
		}
		if err := storeRender(ctx, q, which, cols); err != nil {
			return err
		}
	}
	return nil
}

// storeRender stores cols, a render of the page which drawn again,
// through q.
func storeRender(ctx context.Context, q *storedb.Queries, which SitePage, cols renderColumns) error {
	if _, err := q.SetSitePageRender(ctx, storedb.SetSitePageRenderParams{
		Which: which.String(), Stamp: cols.stamp.String(), HTML: cols.html, ExcerptHTML: cols.excerpt,
		Summary: cols.summary, DisplayTitle: cols.title, Tags: cols.tags, NeedsMaths: cols.maths,
		NeedsCode: cols.code, NeedsStyles: cols.styles, FrameOrigins: cols.frames, MediaOrigins: cols.media,
		SignatureHidden: cols.signatureHidden, MathsFailed: cols.mathsFailed,
		RendererVersion: int64(render.CurrentVersion), RenderedRole: cols.role,
	}); err != nil {
		return fmt.Errorf("a site page drawn again cannot be stored in the database: %w", err)
	}
	return nil
}

// keepRender stores cols, which a reader of the page which had drawn from
// its text at version, so that the next reader finds it. It stores nothing
// when the page or the embed hosts changed meanwhile. The reader has the
// page already, so a failure is logged alone.
func (p *SitePages) keepRender(ctx context.Context, which SitePage, version int64, cols renderColumns) {
	err := inTx(ctx, p.store, func(q *storedb.Queries, _ *opLog) error {
		now, _, err := textOf(ctx, q, which)
		if err != nil {
			return err
		}
		embeds, err := loadEmbeds(ctx, q)
		if err != nil || now.Version != version || cols.stamp != p.stamp(embeds) {
			return err
		}
		return storeRender(ctx, q, which, cols)
	})
	if err != nil && !errors.Is(err, context.Canceled) {
		p.logger.WarnContext(ctx, "a page of the site was drawn again but could not be saved, so the next visit draws it again",
			"page", which.String(), "error", err)
	}
}

// Public returns the page which as its readers see it, and true; or false
// when it has no text, and on a site with one account, which has no such
// pages. It is readable by anyone, a members-only site's visitors with no
// session too. The render kept is served while it is fresh, by Fresh's rule,
// for the renderer and the embed hosts now; any other is drawn again from
// the page's text, and stored, so a page never shows a host that has left
// the list.
func (p *SitePages) Public(ctx context.Context, which SitePage) (RenderedPage, bool, error) {
	if err := p.Made(); err != nil {
		return RenderedPage{}, false, err
	}
	if err := checkPage(which); err != nil {
		return RenderedPage{}, false, err
	}
	if p.mode == site.ModeSingle {
		return RenderedPage{}, false, nil
	}
	var (
		row    storedb.SitePageRow
		embeds render.EmbedHosts
	)
	err := p.store.InReadTx(ctx, func(q *storedb.Queries) error {
		var err error
		if row, err = q.SitePage(ctx, which.String()); err != nil {
			return err
		}
		embeds, err = loadEmbeds(ctx, q)
		return err
	})
	if errors.Is(err, sql.ErrNoRows) {
		return RenderedPage{}, false, nil
	}
	if err != nil {
		return RenderedPage{}, false, fmt.Errorf("a site page cannot be read from the database: %w", err)
	}
	if row.Markdown == "" {
		return RenderedPage{}, false, nil
	}
	out := RenderedPage{Updated: time.UnixMilli(row.UpdatedAt).UTC()}
	if freshAs(row.RendererVersion, row.RenderedRole, row.Stamp, account.RoleUser.String(), p.stamp(embeds)) {
		out.HTML, out.NeedsStyles = StoredHTML{s: row.HTML}, row.NeedsStyles == 1
		out.FrameOrigins, out.MediaOrigins = strings.Fields(row.FrameOrigins), strings.Fields(row.MediaOrigins)
		return out, true, nil
	}
	cols, err := p.draw(ctx, row.Markdown, embeds)
	if err != nil {
		return RenderedPage{}, false, err
	}
	p.keepRender(ctx, which, row.Version, cols)
	out.HTML, out.NeedsStyles = StoredHTML{s: cols.html}, cols.styles == 1
	out.FrameOrigins, out.MediaOrigins = strings.Fields(cols.frames), strings.Fields(cols.media)
	return out, true, nil
}

// Linked says whether the About page, and the Privacy page, exist, which
// the footer of the site's own pages links to: neither on a site with one
// account.
func (p *SitePages) Linked(ctx context.Context) (about, privacy bool, err error) {
	if err := p.Made(); err != nil {
		return false, false, err
	}
	if p.mode == site.ModeSingle {
		return false, false, nil
	}
	var have [2]bool
	err = p.store.InReadTx(ctx, func(q *storedb.Queries) error {
		for i, which := range allSitePages() {
			var err error
			if have[i], err = q.SitePageExists(ctx, which.String()); err != nil {
				return fmt.Errorf("a site page cannot be looked up in the database: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return false, false, err
	}
	return have[0], have[1], nil
}
