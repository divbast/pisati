// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// SaveResult is what a save of a post comes to, when it comes to no
// error: *Saved or *Stale, which a transport answers each in its own
// way, with a switch over both. Each is a pointer type, so a value of the
// struct alone is no SaveResult.
//
//sumtype:decl
type SaveResult interface {
	saveResult()
}

// Saved is a save done, or one the server holds already, as the second
// of the same submit sent twice finds it: the working copy is at Version,
// saved at At, and the post is in State.
type Saved struct {
	Version post.Version
	At      time.Time
	State   post.State
}

// Stale is a save based on a version that is no longer the post's, whose
// copy is not what the server holds: nothing of it is written. Theirs is
// the copy the server holds, so the writer sees both and chooses.
type Stale struct {
	Theirs WorkingCopy
}

// WorkingCopy is a post's working copy as the server holds it: its Edit,
// its date a post.At or post.NoDate; the time zone of its blog, which the
// pad shows its date in; its version; and when it was saved.
type WorkingCopy struct {
	Edit
	Zone    *time.Location
	Version post.Version
	Saved   time.Time
}

func (*Saved) saveResult() {}
func (*Stale) saveResult() {}

// Each variant is a SaveResult as a pointer, and only as one.
var (
	_ SaveResult = (*Saved)(nil)
	_ SaveResult = (*Stale)(nil)
)

// notSaved answers a save, through q, whose working copy was not written
// because the post row is at another version than its base: *Saved, at
// the version the post is at, when e and h are what the server holds
// already, the same submit sent twice; *Stale with the server's copy
// otherwise. It changes nothing.
func (p *Posts) notSaved(ctx context.Context, q *storedb.Queries, row storedb.OwnedPostRow, e parsedEdit, h How,
) (SaveResult, error) {
	was, held, err := postOf(row)
	if err != nil {
		return nil, err
	}
	same, err := sameSubmit(ctx, q, row, was, held, e, h)
	if err != nil {
		return nil, err
	}
	if same {
		return &Saved{Version: was.Version, At: time.UnixMilli(row.UpdatedAt).UTC(), State: was.State}, nil
	}
	return p.staleOf(row, was, held)
}

// theirs answers a submit that is not the post row's as *Stale, with
// the post as the server holds it.
func (p *Posts) theirs(row storedb.OwnedPostRow) (SaveResult, error) {
	was, held, err := postOf(row)
	if err != nil {
		return nil, err
	}
	return p.staleOf(row, was, held)
}

// staleOf returns the *Stale of the post row, which was, with the working
// copy held.
func (p *Posts) staleOf(row storedb.OwnedPostRow, was post.Post, held post.Copy) (SaveResult, error) {
	loc, err := p.zones(row.BlogTimeZone)
	if err != nil {
		return nil, fmt.Errorf("a blog's time zone in the database, %q, cannot be loaded: %w", row.BlogTimeZone, err)
	}
	return &Stale{Theirs: workingCopyOf(row, was, held, loc)}, nil
}

// sameSubmit reports whether e, saved as h, is what the server holds of
// the post row, which was, with the working copy held: the same copy;
// for any save but an autosave, the same settings, a slug left to be
// made matching any; and what h does done: the newest revision the copy
// for a save, the copy its readers see, or will see, for a publish, and
// a draft for an unpublish.
func sameSubmit(ctx context.Context, q *storedb.Queries, row storedb.OwnedPostRow, was post.Post, held post.Copy,
	e parsedEdit, h How,
) (bool, error) {
	if !held.Same(e.copy) {
		return false, nil
	}
	if h == HowAutosave {
		return true, nil
	}
	if !sameSettings(row, was, e) {
		return false, nil
	}
	switch h {
	case HowSave:
		return sameAsNewest(ctx, q, row.ID, e.copy)
	case HowPublish:
		var role post.RevisionRole
		switch was.State.(type) {
		case post.Published:
			role = post.RolePublic
		case post.Scheduled:
			role = post.RoleScheduled
		case post.Draft, nil:
			return false, nil
		}
		return sameAsRole(ctx, q, row.ID, role, e.copy)
	case HowUnpublish:
		_, draft := was.State.(post.Draft)
		return draft || was.State == nil, nil
	case HowAutosave:
	}
	return true, nil
}

// sameSettings reports whether e holds the settings of the post row,
// which was: its date, kind, menu place, slug and blog, a slug or blog
// left out matching any.
func sameSettings(row storedb.OwnedPostRow, was post.Post, e parsedEdit) bool {
	return sameDate(was.Date, e.date) && was.Kind == e.kind && was.Menu == e.menu &&
		(e.slug == post.Slug{} || e.slug == was.Slug) &&
		(e.blog == account.PublicID{} || e.blog.String() == row.BlogPublicID)
}

// sameDate reports whether a and b are the same instant, or both none.
func sameDate(a, b post.WriterDate) bool {
	at, aSet := a.Time()
	bt, bSet := b.Time()
	return aSet == bSet && at.Equal(bt)
}

// workingCopyOf returns the working copy of the post row, which was,
// holding held, in a blog of the zone loc.
func workingCopyOf(row storedb.OwnedPostRow, was post.Post, held post.Copy, loc *time.Location) WorkingCopy {
	blogID, _ := account.ParsePublicID(row.BlogPublicID)
	var date post.DateGiven = post.NoDate{}
	if at, ok := was.Date.Time(); ok {
		date = post.NewAt(at)
	}
	return WorkingCopy{
		Title: held.Title.String(), Text: held.Text.String(), Slug: was.Slug.String(), Date: date,
		Lang: held.Lang.String(), Menu: was.Menu.String(), Font: held.Font, Dir: held.Dir, Kind: was.Kind,
		Blog: blogID, Rich: row.Rich == 1,
		Zone: loc, Version: was.Version, Saved: time.UnixMilli(row.UpdatedAt).UTC(),
	}
}

// postOf returns the post row as a post.Post and its working copy. A
// column that holds what this Pisati never writes is an error.
func postOf(row storedb.OwnedPostRow) (post.Post, post.Copy, error) {
	p, errs := settingsOf(postColumns{
		publicID: row.PublicID, kind: row.Kind, state: row.State, slug: row.Slug, date: row.WriterDate,
		scheduled: row.ScheduledAt, first: row.FirstPublicAt, menu: row.MenuPlace,
	})
	p.ID, p.Blog = post.ID(row.ID), blog.ID(row.BlogID)
	var ok bool
	if p.Version, ok = versionOf(row.Version); !ok {
		errs = append(errs, errors.New("its version is not one"))
	}
	c, err := copyOf(row.Title, row.Body, row.Font, row.Lang, row.Dir)
	if err != nil {
		errs = append(errs, err)
	}
	if err := errors.Join(errs...); err != nil {
		return post.Post{}, post.Copy{}, fmt.Errorf("a post in the database cannot be read: %w", err)
	}
	return p, c, nil
}

// postColumns are the columns of a post's row that say where it stands:
// its public ID, kind, state, slug, dates and place in the menu.
type postColumns struct {
	publicID, kind, state, slug string
	date, scheduled, first      sql.NullInt64
	menu                        sql.NullInt64
}

// settingsOf returns c as a post.Post, with no ID, blog or version, and
// an error for each column that holds what this Pisati never writes.
func settingsOf(c postColumns) (post.Post, []error) {
	var errs []error
	note := func(err error) {
		if err != nil {
			errs = append(errs, err)
		}
	}
	var p post.Post
	var ok bool
	if p.PublicID, ok = account.ParsePublicID(c.publicID); !ok {
		note(errors.New("its public ID is not one"))
	}
	if p.Kind, ok = post.ParseKind(c.kind); !ok {
		note(errors.New("its kind is not one"))
	}
	millis := func(n sql.NullInt64) time.Time {
		if !n.Valid {
			return time.Time{}
		}
		return time.UnixMilli(n.Int64).UTC()
	}
	p.Date = post.NewWriterDate(millis(c.date))
	p.FirstPublic = post.NewFirstPublic(millis(c.first))
	switch c.state {
	case post.StateName(post.Draft{}):
		p.State = post.Draft{}
	case post.StateName(post.Scheduled{}):
		p.State = post.Scheduled{At: millis(c.scheduled)}
	case post.StateName(post.Published{}):
		p.State = post.Published{First: millis(c.first)}
	default:
		note(errors.New("its state is not one"))
	}
	if c.slug != "" {
		var err error
		p.Slug, err = post.ParseSlug(c.slug)
		note(err)
	}
	if c.menu.Valid {
		var err error
		p.Menu, err = post.NewMenuPlace(int(c.menu.Int64))
		note(err)
	}
	return p, errs
}

// copyOf returns the columns of a working copy or a revision as a
// post.Copy.
func copyOf(title, body, font, lang, dir string) (post.Copy, error) {
	var errs []error
	var c post.Copy
	var err error
	if c.Title, err = post.ParseTitle(title); err != nil {
		errs = append(errs, err)
	}
	if c.Text, err = post.ParseText(body); err != nil {
		errs = append(errs, err)
	}
	if c.Lang, err = render.ParseLang(lang); err != nil {
		errs = append(errs, err)
	}
	var ok bool
	if c.Font, ok = render.ParseFont(font); !ok {
		errs = append(errs, errors.New("its font is not one"))
	}
	if c.Dir, ok = render.ParseDir(dir); !ok {
		errs = append(errs, errors.New("its direction is not one"))
	}
	if err := errors.Join(errs...); err != nil {
		return post.Copy{}, err
	}
	return c, nil
}

// sameAsNewest reports whether the newest revision of the post id holds
// c, through q: false when it has none.
func sameAsNewest(ctx context.Context, q *storedb.Queries, id int64, c post.Copy) (bool, error) {
	r, err := q.NewestRevision(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("a post's newest revision cannot be read from the database: %w", err)
	}
	return sameColumns(c, r.Title, r.Body, r.Font, r.Lang, r.Dir)
}

// sameAsRole reports whether the revision of role of the post id holds c,
// through q: false when it has none.
func sameAsRole(ctx context.Context, q *storedb.Queries, id int64, role post.RevisionRole, c post.Copy) (bool, error) {
	r, err := q.RevisionOfRole(ctx, storedb.RevisionOfRoleParams{PostID: id, Role: role.String()})
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("a post's %s revision cannot be read from the database: %w", role, err)
	}
	return sameColumns(c, r.Title, r.Body, r.Font, r.Lang, r.Dir)
}

// sameColumns reports whether a revision's copy columns hold c.
func sameColumns(c post.Copy, title, body, font, lang, dir string) (bool, error) {
	kept, err := copyOf(title, body, font, lang, dir)
	if err != nil {
		return false, fmt.Errorf("a revision in the database cannot be read: %w", err)
	}
	return kept.Same(c), nil
}
