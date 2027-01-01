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
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// RevisionNumber is a revision's number within its post: its first is 1,
// and each kept after is one more. The zero RevisionNumber names none.
type RevisionNumber int64

// RevisionItem is a revision as a post's history lists it: its number,
// its role and when it was kept.
type RevisionItem struct {
	Number RevisionNumber
	Role   post.RevisionRole
	Saved  time.Time
}

// History is a post's history: its title, "" for none; its working
// copy's version; and its revisions, the newest first.
type History struct {
	Title     string
	Version   post.Version
	Revisions []RevisionItem
}

// revisionView is one revision of a post: as its history lists it, and
// its copy.
type revisionView struct {
	RevisionItem
	Copy post.Copy
}

// RevisionComparison is how a post's working copy differs from one of
// its revisions: the revision; the working copy's version, language and
// direction; and the comparison of the revision's text, the old, with the
// working copy's.
type RevisionComparison struct {
	Revision   RevisionItem
	Version    post.Version
	Lang       render.Lang
	Dir        render.Dir
	Comparison Comparison
}

// History returns the history of the post id of the account of s: its
// title, its own or else its newest revision's display title; its
// working copy's version; and its revisions, the newest first, read with
// one query. It returns ownedPost's errors.
func (p *Posts) History(ctx context.Context, s Session, id account.PublicID) (History, error) {
	if err := p.Made(); err != nil {
		return History{}, err
	}
	var h History
	err := p.store.InReadTx(ctx, func(q *storedb.Queries) error {
		row, err := ownedPost(ctx, q, s, id)
		if err != nil {
			return err
		}
		var ok bool
		if h.Version, ok = versionOf(row.Version); !ok {
			return errors.New("a post in the database cannot be read: its version is not one")
		}
		rows, err := q.RevisionsOfPost(ctx, row.ID)
		if err != nil {
			return fmt.Errorf("a post's revisions cannot be read from the database: %w", err)
		}
		h.Title = row.Title
		if h.Title == "" && len(rows) > 0 {
			h.Title = rows[0].DisplayTitle
		}
		h.Revisions = make([]RevisionItem, 0, len(rows))
		for _, r := range rows {
			item, err := revisionItem(r.Number, r.Role, r.SavedAt)
			if err != nil {
				return err
			}
			h.Revisions = append(h.Revisions, item)
		}
		return nil
	})
	if err != nil {
		return History{}, err
	}
	return h, nil
}

// revisionItem returns a revision's number, role and saved columns as a
// RevisionItem. A column that holds what this Pisati never writes is an
// error.
func revisionItem(number int64, role string, saved int64) (RevisionItem, error) {
	r, ok := post.ParseRevisionRole(role)
	if !ok || number < 1 {
		return RevisionItem{}, errors.New("a revision in the database cannot be read: its role or number is not one")
	}
	return RevisionItem{Number: RevisionNumber(number), Role: r, Saved: time.UnixMilli(saved).UTC()}, nil
}

// revisionOf returns, through q, the revision rev of the post id, with
// its copy: *NotFoundError when it has none of that number.
func revisionOf(ctx context.Context, q *storedb.Queries, id int64, rev RevisionNumber) (revisionView, error) {
	if rev < 1 {
		return revisionView{}, &NotFoundError{}
	}
	r, err := q.RevisionByNumber(ctx, storedb.RevisionByNumberParams{PostID: id, Number: int64(rev)})
	if errors.Is(err, sql.ErrNoRows) {
		return revisionView{}, &NotFoundError{}
	}
	if err != nil {
		return revisionView{}, fmt.Errorf("a post's revision cannot be read from the database: %w", err)
	}
	item, err := revisionItem(r.Number, r.Role, r.SavedAt)
	if err != nil {
		return revisionView{}, err
	}
	c, err := copyOf(r.Title, r.Body, r.Font, r.Lang, r.Dir)
	if err != nil {
		return revisionView{}, fmt.Errorf("a revision in the database cannot be read: %w", err)
	}
	return revisionView{RevisionItem: item, Copy: c}, nil
}

// Compare returns how the working copy of the post id of the account of
// s differs from its revision rev, the old text, as Compare compares
// them, with the post's clock; the revision; the working copy's version,
// on which a restore of it is based; and the working copy's language and
// direction, which a page marks both texts with. It reads both in one
// transaction, and compares them after it. A number the post has no
// revision of is the same *NotFoundError as another account's post. It
// returns ownedPost's errors.
func (p *Posts) Compare(ctx context.Context, s Session, id account.PublicID, rev RevisionNumber,
) (RevisionComparison, error) {
	if err := p.Made(); err != nil {
		return RevisionComparison{}, err
	}
	var c RevisionComparison
	var old, now string
	err := p.store.InReadTx(ctx, func(q *storedb.Queries) error {
		row, err := ownedPost(ctx, q, s, id)
		if err != nil {
			return err
		}
		was, held, err := postOf(row)
		if err != nil {
			return err
		}
		v, err := revisionOf(ctx, q, row.ID, rev)
		if err != nil {
			return err
		}
		c.Revision, c.Version, c.Lang, c.Dir = v.RevisionItem, was.Version, held.Lang, held.Dir
		old, now = v.Copy.Text.String(), held.Text.String()
		return nil
	})
	if err != nil {
		return RevisionComparison{}, err
	}
	c.Comparison = Compare(old, now, p.clock)
	return c, nil
}

// Restore writes the copy of the revision rev of the post id of the
// account of s to the post's working copy, on the version base it was
// based on, as an autosave writes one: its title, text, font, language
// and direction, one version on. It keeps no revision, and changes
// nothing else of the post: its state, its public revision and its slug
// stay as they are until the writer saves or publishes. A base that is
// not the post's version is *Stale with the server's copy, unless the
// server holds the revision's copy already, the same restore sent twice,
// which is *Saved at the current version; either changes nothing. It
// returns the revision's copy too, as it read it, so that a stale
// restore can be shown beside the server's copy without reading the
// revision again, which a prune may have deleted meanwhile. A number the
// post has no revision of is the same *NotFoundError as another account's
// post. It returns ownedPost's errors.
func (p *Posts) Restore(ctx context.Context, s Session, id account.PublicID, rev RevisionNumber, base post.Version,
) (SaveResult, post.Copy, error) {
	if err := p.Made(); err != nil {
		return nil, post.Copy{}, err
	}
	var e Edit
	var kept post.Copy
	err := p.store.InReadTx(ctx, func(q *storedb.Queries) error {
		row, err := ownedPost(ctx, q, s, id)
		if err != nil {
			return err
		}
		kind, ok := post.ParseKind(row.Kind)
		if !ok {
			return errors.New("a post in the database cannot be read: its kind is not one")
		}
		v, err := revisionOf(ctx, q, row.ID, rev)
		if err != nil {
			return err
		}
		c := v.Copy
		kept = c
		e = Edit{
			Title: c.Title.String(), Text: c.Text.String(), Lang: c.Lang.String(), Font: c.Font, Dir: c.Dir, Kind: kind,
			Date: post.NoDate{},
		}
		return nil
	})
	if err != nil {
		return nil, post.Copy{}, err
	}
	res, err := p.Save(ctx, s, id, base, e, HowAutosave)
	if err != nil {
		return nil, post.Copy{}, err
	}
	return res, kept, nil
}
