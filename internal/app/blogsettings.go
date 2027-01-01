// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// The fields the blog use cases name in an InvalidError.
const (
	// FieldBlogName is a blog's name, as it is made, or as it is typed to
	// confirm its deletion.
	FieldBlogName Field = "blog-name"
	// FieldTitle is a blog's title.
	FieldTitle Field = "title"
	// FieldDescription is a blog's description.
	FieldDescription Field = "description"
	// FieldVisibility is who may read a blog.
	FieldVisibility Field = "visibility"
	// FieldBlogPassword is the password a password blog's readers type.
	FieldBlogPassword Field = "blog-password"
	// FieldFormat is how a blog's posts are laid out.
	FieldFormat Field = "format"
	// FieldLang is the language of a blog's new posts.
	FieldLang Field = "lang"
	// FieldDir is the writing direction of a blog's new posts.
	FieldDir Field = "dir"
	// FieldZone is a blog's time zone.
	FieldZone Field = "zone"
	// FieldSignature is a blog's signature.
	FieldSignature Field = "signature"
	// FieldAccent is the hue of a blog's accent colour.
	FieldAccent Field = "accent"
	// FieldWidth is how wide a blog's text runs.
	FieldWidth Field = "width"
	// FieldScheme is the colour scheme a blog's pages start in.
	FieldScheme Field = "scheme"
	// FieldVerification is a blog's verification link.
	FieldVerification Field = "verification"
	// FieldCSS is a blog's custom CSS.
	FieldCSS Field = "css"
	// FieldFeed is what a blog's feeds hold of each post.
	FieldFeed Field = "feed"
)

// SettingsForm is the blog settings form as a request gives it: each
// field as it was typed or chosen, but Maths and Gopher, which the page's
// checkboxes give as on or off. SaveSettings parses each by its rule.
type SettingsForm struct {
	Title, Description, Visibility string
	// Password is the password a password blog's readers type, as it was
	// typed: "" keeps the one set.
	Password                                       string
	Format, Lang, Dir, Zone                        string
	Maths                                          render.MathsSwitch
	Signature, Accent, Width, Scheme, Verification string
	// Feed is what the blog's feeds hold: full or excerpt.
	Feed string
	// Gopher is whether the writer offers the blog over Gopher.
	Gopher blog.GopherSwitch
}

// parsedSettings are a SettingsForm's fields parsed: the settings, and
// the new password, when one was typed for a password blog.
type parsedSettings struct {
	settings    blog.Settings
	password    auth.Password
	newPassword bool
}

// parse parses every field of in, and returns each refusal as an
// *InvalidError of its field, wrapping the core's reason, so that the page
// says every one at once.
func (in SettingsForm) parse(zones Zones) (parsedSettings, []error) {
	var p parsedSettings
	var errs []error
	refuse := func(f Field, r Reason, cause error) {
		errs = append(errs, settingsRefusal(f, r, cause))
	}
	s := &p.settings
	var err error
	if s.Title, err = blog.ParseTitle(in.Title); err != nil {
		refuse(FieldTitle, settingsTitleReason(in.Title, err), err)
	}
	if s.Description, err = blog.ParseDescription(in.Description); err != nil {
		refuse(FieldDescription, TooLong, err)
	}
	var ok bool
	if s.Visibility, ok = blog.ParseVisibility(in.Visibility); !ok {
		refuse(FieldVisibility, Malformed, errors.New("the visibility is not one of the choices"))
	}
	if s.Visibility.NeedsPassword() && in.Password != "" {
		p.password, p.newPassword, err = in.parsePassword()
		if err != nil {
			errs = append(errs, err)
		}
	}
	if s.Format, ok = blog.ParseFormat(in.Format); !ok {
		refuse(FieldFormat, Malformed, errors.New("the format is not one of the choices"))
	}
	if s.Lang, err = render.ParseLang(in.Lang); err != nil {
		refuse(FieldLang, Malformed, err)
	}
	if s.Dir, ok = render.ParseDir(in.Dir); !ok {
		refuse(FieldDir, Malformed, errors.New("the direction is not one of the choices"))
	}
	if s.Zone, err = zoneNamed(zones, in.Zone); err != nil {
		refuse(FieldZone, Malformed, err)
	}
	s.Maths = in.Maths
	if s.Maths.String() == "" {
		errs = append(errs, fmt.Errorf("app.Blogs was given a maths switch that is none, %s", bug))
	}
	if s.Signature, err = blog.ParseSignature(in.Signature); err != nil {
		refuse(FieldSignature, TooLong, err)
	}
	return p, append(errs, in.parseLook(s)...)
}

// settingsRefusal returns an *InvalidError of the field f with the reason r,
// wrapping the core's cause.
func settingsRefusal(f Field, r Reason, cause error) error {
	return fmt.Errorf("%w: %w", &InvalidError{Field: f, Reason: r}, cause)
}

// settingsTitleReason returns the reason for the refusal err of the title
// typed: Required when it is empty, TooLong when it is too long, and
// Malformed otherwise.
func settingsTitleReason(typed string, err error) Reason {
	switch {
	case errors.Is(err, blog.ErrTitleLength) && strings.TrimSpace(typed) == "":
		return Required
	case errors.Is(err, blog.ErrTitleLength):
		return TooLong
	default:
		return Malformed
	}
}

// parsePassword parses the password typed for a password blog, and
// returns it, true when it is a new one to set, and its refusal as an
// *InvalidError of FieldBlogPassword; a refusal app does not know is
// returned as a bug, and is no *InvalidError.
func (in SettingsForm) parsePassword() (auth.Password, bool, error) {
	pw, err := auth.ParsePassword(in.Password)
	switch {
	case errors.Is(err, auth.ErrPasswordTooLong):
		return pw, false, settingsRefusal(FieldBlogPassword, TooLong, err)
	case errors.Is(err, auth.ErrPasswordNotUTF8):
		return pw, false, settingsRefusal(FieldBlogPassword, Malformed, err)
	case errors.Is(err, auth.ErrPasswordTooShort):
		return pw, false, settingsRefusal(FieldBlogPassword, TooShort, err)
	case err != nil:
		return pw, false, fmt.Errorf("auth.ParsePassword refused a password for a reason app does not know, %s: %w",
			bug, err)
	default:
		return pw, true, nil
	}
}

// parseLook parses the look, verification, feed and Gopher fields of in
// into s, and returns each refusal as parse does.
func (in SettingsForm) parseLook(s *blog.Settings) []error {
	var errs []error
	malformed := func(f Field, cause error) {
		errs = append(errs, settingsRefusal(f, Malformed, cause))
	}
	var err error
	var ok bool
	if s.Look.Accent, err = blog.ParseAccentHue(in.Accent); err != nil {
		malformed(FieldAccent, err)
	}
	if s.Look.Width, ok = blog.ParseWidth(in.Width); !ok {
		malformed(FieldWidth, errors.New("the width is not one of the choices"))
	}
	if s.Look.Scheme, ok = blog.ParseScheme(in.Scheme); !ok {
		malformed(FieldScheme, errors.New("the scheme is not one of the choices"))
	}
	if s.Verification, err = blog.ParseVerification(in.Verification); err != nil {
		malformed(FieldVerification, err)
	}
	if s.Feed, ok = blog.ParseFeedContent(in.Feed); !ok {
		malformed(FieldFeed, errors.New("the feed content is not one of the choices"))
	}
	s.Gopher = in.Gopher
	if s.Gopher.String() == "" {
		errs = append(errs, fmt.Errorf("app.Blogs was given a Gopher switch that is none, %s", bug))
	}
	return errs
}

// gopherColumn returns g as the database holds it: 1 for on, 0 for off.
func gopherColumn(g blog.GopherSwitch) int64 {
	if g == blog.GopherOff {
		return 0
	}
	return 1
}

// zoneNamed returns the time zone named name, loaded with zones, or
// blog.ErrZoneUnknown when zones cannot load it, or blog.NewTimeZone
// refuses it.
func zoneNamed(zones Zones, name string) (blog.TimeZone, error) {
	// LoadLocation reads "" as UTC; the form's empty field names no zone.
	if name == "" {
		return blog.TimeZone{}, blog.ErrZoneUnknown
	}
	loc, err := zones(name)
	if err != nil {
		return blog.TimeZone{}, blog.ErrZoneUnknown
	}
	return blog.NewTimeZone(name, loc)
}

// SaveSettings replaces the settings of the blog id of the account of s
// with in, every field parsed by its rule. Every refusal is an *InvalidError
// of its field, joined, and saves nothing:
//   - FieldTitle: Required when empty, TooLong past blog.MaxTitleChars,
//     Malformed for more than one line of plain text;
//   - FieldDescription and FieldSignature: TooLong;
//   - FieldVisibility, FieldFormat, FieldDir, FieldWidth, FieldScheme and
//     FieldFeed: Malformed for a value that is not one of the choices;
//   - FieldBlogPassword, for a password blog: Required when none is typed
//     and none is set, and TooShort, TooLong or Malformed as
//     auth.ParsePassword refuses one typed;
//   - FieldLang, FieldZone, FieldAccent and FieldVerification: Malformed.
//
// A password typed for a password blog is hashed, with the pepper, and
// replaces the one set; none typed keeps it; any other visibility drops
// it. The description and signature are drawn before the write
// transaction, for the writer's trust and the embed hosts then; in the one
// write transaction that saves them, stamped as drawn, with the time of
// the save as when the blog changed, the CSS file is named again when the
// accent hue changes, a new password or another visibility ends every
// unlock of the blog, another visibility or Gopher switch marks the
// site's pages changed, and a change of the maths
// switch, or of the trust or embed hosts since the draw, queues the job
// that draws the blog again (RerenderBlog). A suspended blog is a
// *ConflictError wrapping ErrBlogSuspended, before any field's refusal.
// It returns ownedBlog's errors too.
func (b *Blogs) SaveSettings(ctx context.Context, s Session, id account.PublicID, in SettingsForm) error {
	if err := b.Made(); err != nil {
		return err
	}
	acct, err := writerOf(s)
	if err != nil {
		return err
	}
	p, refused := in.parse(b.zones)
	hash, drawn, err := b.settingsBeforeSave(ctx, s, id, p, refused)
	if err != nil {
		return err
	}
	set := p.settings
	return inSQLTx(ctx, b.store, func(tx *sql.Tx, q *storedb.Queries, _ *opLog) error {
		row, err := ownedBlog(ctx, q, s, id)
		if err != nil {
			return err
		}
		if err := writable(row.Standing); err != nil {
			return err
		}
		if err := settingsRefused(refused, p, in, row); err != nil {
			return err
		}
		readers := settingsReadersHash(p, hash, row)
		role, err := roleOf(ctx, q, acct.ID)
		if err != nil {
			return err
		}
		embeds, err := loadEmbeds(ctx, q)
		if err != nil {
			return err
		}
		fp := b.renderer.fingerprint()
		texts := drawn.texts
		link, _ := set.Verification.URL()
		hue := int64(set.Look.Accent.Degrees())
		now := b.clock()
		if _, err := q.UpdateBlogSettings(ctx, storedb.UpdateBlogSettingsParams{
			Title: set.Title.String(), Description: set.Description.String(), DescriptionHTML: texts.description,
			Visibility: set.Visibility.String(), PasswordHash: readers, Format: set.Format.String(),
			Lang: set.Lang.String(), Dir: set.Dir.String(), TimeZone: set.Zone.Name(), Maths: mathsColumn(set.Maths),
			Signature: set.Signature.String(), SignatureHTML: texts.sig, DescriptionNeedsStyles: texts.descStyles,
			SignatureNeedsStyles: texts.sigStyles, SignatureFrameOrigins: texts.sigFrames,
			SignatureMediaOrigins: texts.sigMedia, AccentHue: hue, Width: set.Look.Width.String(),
			Scheme: set.Look.Scheme.String(), VerificationURL: sql.NullString{String: link, Valid: link != ""},
			RendererVersion: int64(render.CurrentVersion), RendererFingerprint: fp.String(),
			RenderedRole: drawn.role.String(), RenderStamp: drawn.stamp.String(), FeedContent: set.Feed.String(),
			ChangedAt: now.UnixMilli(), GopherOn: gopherColumn(set.Gopher), ID: row.ID,
		}); err != nil {
			return fmt.Errorf("the blog's settings cannot be saved in the database: %w", err)
		}
		if err := b.settingsSavedSpread(ctx, tx, q, row, p, link, now); err != nil {
			return err
		}
		if hue != row.AccentHue {
			if err := renameCSS(ctx, q, row.ID, hue, role, b.clock()); err != nil {
				return err
			}
		}
		return b.settingsSavedRedraw(ctx, tx, q, row, set, BlogTextsStamp(fp, render.TrustOf(role), embeds), drawn.stamp)
	})
}

// settingsBeforeSave does, for SaveSettings, what goes before its write
// transaction when nothing was refused: it hashes a new password, and
// draws the texts of p. The texts are drawn before the write transaction,
// as highlighting may take a second, for the writer's role and the embed
// hosts read first; the transaction keeps them as drawn, stamped so, and
// queues the blog drawn again when either changed between.
func (b *Blogs) settingsBeforeSave(ctx context.Context, s Session, id account.PublicID, p parsedSettings,
	refused []error,
) (auth.Hash, drawnSettingsTexts, error) {
	var hash auth.Hash
	var drawn drawnSettingsTexts
	if len(refused) != 0 {
		return hash, drawn, nil
	}
	var err error
	if p.newPassword {
		if hash, err = b.hasher.Hash(ctx, p.password); err != nil {
			return hash, drawn, err
		}
	}
	if drawn, err = b.drawTexts(ctx, s, id, p.settings); err != nil {
		return hash, drawn, err
	}
	if b.afterDraw != nil {
		b.afterDraw()
	}
	return hash, drawn, nil
}

// settingsRefused returns the refusals of the form in, parsed as p, for
// the blog row, joined: those refused when parsed, and Required for the
// password of a password blog when none is typed and none is set.
func settingsRefused(refused []error, p parsedSettings, in SettingsForm, row storedb.Blog) error {
	errs := slices.Clone(refused)
	if p.settings.Visibility.NeedsPassword() && !p.newPassword && in.Password == "" && !row.PasswordHash.Valid {
		errs = append(errs, &InvalidError{Field: FieldBlogPassword, Reason: Required})
	}
	return errors.Join(errs...)
}

// settingsReadersHash returns the hash readers' passwords are checked
// against: none but for a password blog, whose new one, hash, replaces
// the one row keeps.
func settingsReadersHash(p parsedSettings, hash auth.Hash, row storedb.Blog) sql.NullString {
	switch {
	case !p.settings.Visibility.NeedsPassword():
		return sql.NullString{}
	case p.newPassword:
		return sql.NullString{String: hash.PHC(), Valid: true}
	default:
		return row.PasswordHash
	}
}

// settingsSavedSpread does, through q, what follows from saving the
// settings p over those of row, with the verification link link, at now:
// the blog's actor is sent again, unlocks end, and the site's pages are
// marked changed, each when what it depends on changed.
func (b *Blogs) settingsSavedSpread(ctx context.Context, tx *sql.Tx, q *storedb.Queries, row storedb.Blog,
	p parsedSettings, link string, now time.Time,
) error {
	set := p.settings
	// Its name, description and verification link are what other
	// servers show of the blog's actor: a new one is sent to them.
	if set.Title.String() != row.Title || set.Description.String() != row.Description ||
		(sql.NullString{String: link, Valid: link != ""}) != row.VerificationURL {
		if err := queueActorUpdate(ctx, tx, q, b.jobs, blog.ID(row.ID), now); err != nil {
			return err
		}
	}
	// A new password, or another visibility, ends every unlock: a reader
	// let in under the old ones types the password again.
	if p.newPassword || set.Visibility.String() != row.Visibility {
		if err := endUnlocks(ctx, q, row.ID); err != nil {
			return err
		}
	}
	// Another visibility moves the blog onto or off the reader and the
	// sitemap, and either visibility or the Gopher switch onto or off
	// Gopher's list of blogs, whose posts' times cannot show it.
	if set.Visibility.String() != row.Visibility || gopherColumn(set.Gopher) != row.GopherOn {
		if err := siteChanged(ctx, q, b.clock()); err != nil {
			return err
		}
	}
	return nil
}

// settingsSavedRedraw queues, through tx, the blog of row indexed again
// when the maths switch of set changed, and drawn again when it did or
// current, the stamp its texts would be drawn for now, is not the one,
// drawn, they were drawn for.
func (b *Blogs) settingsSavedRedraw(ctx context.Context, tx *sql.Tx, q *storedb.Queries, row storedb.Blog,
	set blog.Settings, current, drawn Stamp,
) error {
	changed := current != drawn
	if mathsColumn(set.Maths) != row.Maths {
		if err := reindexBlog(ctx, tx, q, b.jobs, row.ID); err != nil {
			return err
		}
	}
	if changed || mathsColumn(set.Maths) != row.Maths {
		return queueRerender(ctx, tx, b.jobs, RerenderArgs{Scope: RerenderBlog, ID: row.ID})
	}
	return nil
}

// drawnSettingsTexts are a blog's texts drawn for a settings save: the
// texts, and the role and stamp they were drawn for.
type drawnSettingsTexts struct {
	texts blogTextsDrawn
	role  account.Role
	stamp Stamp
}

// drawTexts draws the description and signature of set for the blog id
// of the account of s, for the writer's role and the embed hosts read in
// one read transaction, outside any write.
func (b *Blogs) drawTexts(ctx context.Context, s Session, id account.PublicID, set blog.Settings,
) (drawnSettingsTexts, error) {
	var d drawnSettingsTexts
	var name string
	var embeds render.EmbedHosts
	if err := b.store.InReadTx(ctx, func(q *storedb.Queries) error {
		row, err := ownedBlog(ctx, q, s, id)
		if err != nil {
			return err
		}
		name = row.Name
		acct, err := writerOf(s)
		if err != nil {
			return err
		}
		if d.role, err = roleOf(ctx, q, acct.ID); err != nil {
			return err
		}
		embeds, err = loadEmbeds(ctx, q)
		return err
	}); err != nil {
		return drawnSettingsTexts{}, err
	}
	base, err := b.renderer.base(name)
	if err != nil {
		return drawnSettingsTexts{}, err
	}
	trust := render.TrustOf(d.role)
	if d.texts, err = b.renderer.blogTexts(ctx, id, base, set.Description.String(), set.Signature.String(), trust,
		embeds); err != nil {
		return drawnSettingsTexts{}, err
	}
	d.stamp = BlogTextsStamp(b.renderer.fingerprint(), trust, embeds)
	return d, nil
}

// renameCSS stores the CSS file of the blog id again, through q, for the
// accent hue hue, its custom CSS kept, so that its name follows the bytes
// served; a blog with no row yet gets one with no custom CSS, rewritten
// for role at now.
func renameCSS(ctx context.Context, q *storedb.Queries, id, hue int64, role account.Role, now time.Time) error {
	css, err := q.BlogCSS(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return storeCSS(ctx, q, id, cssRow{hue: hue, role: role, saved: now})
	}
	if err != nil {
		return fmt.Errorf("a blog's CSS cannot be read from the database: %w", err)
	}
	stored, err := account.ParseRole(css.RewrittenRole)
	if err != nil {
		return fmt.Errorf("a blog's CSS in the database: %w", err)
	}
	return storeCSS(ctx, q, id, cssRow{
		source: css.Source, rewritten: css.Rewritten, remote: css.RemoteFonts, hue: hue, role: stored,
		saved: time.UnixMilli(css.UpdatedAt),
	})
}

// SaveCSS replaces the custom CSS of the blog id of the account of s with
// src, rewritten for the writer's trust now (render.RewriteCSS), in one
// write transaction, with the blog's CSS file named again for the bytes
// served, and the time of the save as when the blog changed. CSS longer than render.MaxCSSBytes is an *InvalidError of FieldCSS
// with TooLong, and CSS that can't be read one with Malformed and the
// line of the first token that can't be; each saves nothing, as a
// suspended blog does, a *ConflictError wrapping ErrBlogSuspended. It
// returns ownedBlog's errors too.
func (b *Blogs) SaveCSS(ctx context.Context, s Session, id account.PublicID, src string) error {
	if err := b.Made(); err != nil {
		return err
	}
	acct, err := writerOf(s)
	if err != nil {
		return err
	}
	return inTx(ctx, b.store, func(q *storedb.Queries, _ *opLog) error {
		row, err := ownedBlog(ctx, q, s, id)
		if err != nil {
			return err
		}
		if err := writable(row.Standing); err != nil {
			return err
		}
		role, err := roleOf(ctx, q, acct.ID)
		if err != nil {
			return err
		}
		css, err := render.RewriteCSS(src, render.TrustOf(role))
		if errors.Is(err, render.ErrCSSTooLong) {
			return fmt.Errorf("%w: %w", &InvalidError{Field: FieldCSS, Reason: TooLong}, err)
		}
		if syntax, ok := errors.AsType[*render.CSSSyntaxError](err); ok {
			return fmt.Errorf("%w: %w", &InvalidError{Field: FieldCSS, Reason: Malformed, Line: syntax.Line}, err)
		}
		if err != nil {
			return fmt.Errorf("render.RewriteCSS refused CSS for a reason app does not know, %s: %w", bug, err)
		}
		now := b.clock()
		if err := storeCSS(ctx, q, row.ID, cssRow{source: src, hue: row.AccentHue, role: role, saved: now}.
			rewrittenAs(css)); err != nil {
			return err
		}
		// The CSS changes the blog's pages, so it changes when they did.
		if err := q.SetBlogChangedAt(ctx, storedb.SetBlogChangedAtParams{ChangedAt: now.UnixMilli(), ID: row.ID}); err != nil {
			return fmt.Errorf("when the blog changed cannot be saved in the database: %w", err)
		}
		return nil
	})
}
