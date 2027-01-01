// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// Usernames and blog names share one namespace: a name is taken while an
// account has it as its username, a blog has it as its name, or a
// tombstone keeps it, that of a deleted account or blog. Each is checked
// in the write transaction that takes the name, which SQLite runs alone,
// so that two takers never both find a name free.

// nameFree reports whether n is free for a new account, through q: no
// account, blog or tombstone holds it.
func nameFree(ctx context.Context, q *storedb.Queries, n blog.Name) (bool, error) {
	return nameFreeFor(ctx, q, n, 0)
}

// nameFreeFor reports whether n is free for a blog of the account owner,
// through q: no blog or tombstone holds it, and no account but owner has
// it as its username, so that the account's first blog takes its name.
func nameFreeFor(ctx context.Context, q *storedb.Queries, n blog.Name, owner auth.UserID) (bool, error) {
	if n == (blog.Name{}) {
		return false, nil
	}
	taken, err := q.NameTaken(ctx, storedb.NameTakenParams{Name: n.String(), UserID: int64(owner)})
	if err != nil {
		return false, fmt.Errorf("whether the name is taken cannot be read from the database: %w", err)
	}
	return taken == 0, nil
}

// giveFirstBlog makes the first blog of acct, through q, in the
// transaction that first leaves acct both active and enrolled: a blog
// named after its username, with the default settings and the site's
// default visibility, made at now, its public ID drawn from rnd. An
// account that has a blog already gets none, so that the step that calls
// it may run again, and one that is not active gets none either.
func giveFirstBlog(ctx context.Context, q *storedb.Queries, rnd io.Reader, acct account.Account, now time.Time) error {
	if acct.State != account.StateActive {
		return nil
	}
	have, err := q.CountBlogsOfUser(ctx, int64(acct.ID))
	if err != nil {
		return fmt.Errorf("the account's blogs cannot be counted in the database: %w", err)
	}
	if have > 0 {
		return nil
	}
	name := blog.NameOf(acct.Username)
	switch free, err := nameFreeFor(ctx, q, name, acct.ID); {
	case err != nil:
		return err
	case !free:
		return fmt.Errorf("the account %s cannot have its blog, as another account's blog or a tombstone holds its "+
			"username, %s", acct.PublicID, bug)
	}
	site, err := blogSettingsIn(ctx, q)
	if err != nil {
		return err
	}
	// The services that activate an account hold no renderer, so the
	// blog's texts, which are empty, are stamped with no fingerprint: the
	// first preview, or the next start's stale job, stamps them again.
	_, err = insertBlog(ctx, q, rnd, newBlog{
		owner: acct.ID, role: acct.Role, name: name,
		settings: blog.DefaultSettings(name, site.StartVisibility()), now: now,
	})
	return err
}

// newBlog is a blog to store: its owner and the owner's role, which its
// texts and CSS are made for, its name and settings, when it is made, and
// the fingerprint of the libraries its texts are stamped as made with.
type newBlog struct {
	owner       auth.UserID
	role        account.Role
	name        blog.Name
	settings    blog.Settings
	now         time.Time
	fingerprint render.Fingerprint
}

// insertBlog stores n through q, with a public ID drawn from rnd, and its
// CSS file, which every blog has: Pisati's rule for its accent hue, and
// no custom CSS. A new blog's description and signature are empty, so
// their renders are too, stamped as fresh for the owner's trust and the
// embed hosts now. It returns the blog as stored.
func insertBlog(ctx context.Context, q *storedb.Queries, rnd io.Reader, n newBlog) (blog.Blog, error) {
	var b [16]byte
	if _, err := io.ReadFull(rnd, b[:]); err != nil {
		return blog.Blog{}, fmt.Errorf("the %d random bytes of a new blog's public ID cannot be read: %w", len(b), err)
	}
	public, err := account.NewPublicID(b)
	if err != nil {
		return blog.Blog{}, fmt.Errorf("a new blog's public ID cannot be made: %w", err)
	}
	embeds, err := loadEmbeds(ctx, q)
	if err != nil {
		return blog.Blog{}, err
	}
	s := n.settings
	if s.Description.String() != "" || s.Signature.String() != "" || s.Visibility.NeedsPassword() {
		return blog.Blog{}, fmt.Errorf("a new blog starts with no description, signature or password, %s", bug)
	}
	trust := render.TrustOf(n.role)
	verification, _ := s.Verification.URL()
	id, err := q.InsertBlog(ctx, storedb.InsertBlogParams{
		PublicID: public.String(), UserID: int64(n.owner), Name: n.name.String(), Title: s.Title.String(),
		Visibility: s.Visibility.String(), Format: s.Format.String(), Lang: s.Lang.String(), Dir: s.Dir.String(),
		TimeZone: s.Zone.Name(), Maths: mathsColumn(s.Maths), AccentHue: int64(s.Look.Accent.Degrees()),
		Width: s.Look.Width.String(), Scheme: s.Look.Scheme.String(),
		VerificationURL: sql.NullString{String: verification, Valid: verification != ""},
		RendererVersion: int64(render.CurrentVersion), RendererFingerprint: n.fingerprint.String(),
		RenderedRole: n.role.String(), RenderStamp: BlogTextsStamp(n.fingerprint, trust, embeds).String(),
		CreatedAt: n.now.UnixMilli(),
	})
	if err != nil {
		return blog.Blog{}, fmt.Errorf("the new blog cannot be saved in the database: %w", err)
	}
	if err := storeCSS(ctx, q, id, cssRow{hue: int64(s.Look.Accent.Degrees()), role: n.role, saved: n.now}); err != nil {
		return blog.Blog{}, err
	}
	return blog.Blog{ID: blog.ID(id), PublicID: public, Owner: n.owner, Name: n.name, Settings: s}, nil
}

// cssRow is a blog's CSS file as blog_css holds it: the CSS its writer
// wrote, source, and what the rewriter made of it for a writer of role,
// rewritten, which loads remote fonts when remote is 1, with the accent
// hue whose rule comes first, and when the writer saved it.
type cssRow struct {
	source, rewritten string
	remote            int64
	hue               int64
	role              account.Role
	saved             time.Time
}

// rewrittenAs returns c with css, the rewriter's work, as its rewritten
// CSS.
func (c cssRow) rewrittenAs(css render.BlogCSS) cssRow {
	c.rewritten, c.remote = css.Text(), 0
	if css.RemoteFonts() {
		c.remote = 1
	}
	return c
}

// storeCSS stores c as the CSS file of the blog id, through q, named by
// the hash of the bytes served.
func storeCSS(ctx context.Context, q *storedb.Queries, id int64, c cssRow) error {
	if err := q.SetBlogCSS(ctx, storedb.SetBlogCSSParams{
		BlogID: id, Source: c.source, Rewritten: c.rewritten, Hash: cssHash(cssFile(c.hue, c.rewritten)),
		RemoteFonts: c.remote, RewrittenRole: c.role.String(), UpdatedAt: c.saved.UnixMilli(),
	}); err != nil {
		return fmt.Errorf("a blog's CSS cannot be saved in the database: %w", err)
	}
	return nil
}

// mathsColumn returns m as the database holds it: 1 for on, 0 for off.
func mathsColumn(m render.MathsSwitch) int64 {
	if m == render.MathsOn {
		return 1
	}
	return 0
}
