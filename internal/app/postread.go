// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/blog"
	"github.com/divbast/pisati/internal/core/post"
	"github.com/divbast/pisati/internal/store/storedb"
)

// Get returns the post id of the account of s, as the pad shows it. It
// returns ownedPost's errors.
func (p *Posts) Get(ctx context.Context, s Session, id account.PublicID) (PostView, error) {
	if err := p.Made(); err != nil {
		return PostView{}, err
	}
	now := p.clock()
	var v PostView
	err := p.store.InReadTx(ctx, func(q *storedb.Queries) error {
		row, err := ownedPost(ctx, q, s, id)
		if err != nil {
			return err
		}
		was, held, err := postOf(row)
		if err != nil {
			return err
		}
		loc, err := p.zones(row.BlogTimeZone)
		if err != nil {
			return fmt.Errorf("a blog's time zone in the database, %q, cannot be loaded: %w", row.BlogTimeZone, err)
		}
		if v.Zone, err = blog.NewTimeZone(row.BlogTimeZone, loc); err != nil {
			return fmt.Errorf("a blog's time zone in the database: %w", err)
		}
		if v.Changed, err = changed(ctx, q, row.ID, was.State, held); err != nil {
			return err
		}
		v.Post, v.Copy, v.Overdue = was, workingCopyOf(row, was, held, loc), post.Overdue(was, now)
		date, dated := was.Date.Time()
		v.Future = dated && date.After(now)
		v.MathsFailed, v.DisplayTitle, err = drawnOf(ctx, q, row.ID, was.Version)
		return err
	})
	if err != nil {
		return PostView{}, err
	}
	return v, nil
}

// drawnOf returns, through q, how many maths expressions the render of
// the post id could not draw, and its display title: the kept render's
// of its working copy while that is of version, the copy's, and
// otherwise its newest revision's; 0 and "" when it has neither. It
// draws nothing.
func drawnOf(ctx context.Context, q *storedb.Queries, id int64, version post.Version) (int, string, error) {
	kept, err := q.WorkingRender(ctx, id)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return 0, "", fmt.Errorf("the render of a post's working copy cannot be read from the database: %w", err)
	default:
		if v, ok := versionOf(kept.Version); ok && v == version {
			return int(kept.MathsFailed), kept.DisplayTitle, nil
		}
	}
	r, err := q.NewestRevision(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", nil
	}
	if err != nil {
		return 0, "", fmt.Errorf("a post's newest revision cannot be read from the database: %w", err)
	}
	return int(r.MathsFailed), r.DisplayTitle, nil
}

// changed reports whether the working copy held differs from the copy
// the readers of a post in state see, its public revision's, or, for a
// scheduled post, will see, its scheduled revision's, through q: false
// for a draft, whose readers see nothing.
func changed(ctx context.Context, q *storedb.Queries, id int64, state post.State, held post.Copy) (bool, error) {
	var role post.RevisionRole
	switch state.(type) {
	case post.Published:
		role = post.RolePublic
	case post.Scheduled:
		role = post.RoleScheduled
	case post.Draft, nil:
		return false, nil
	}
	same, err := sameAsRole(ctx, q, id, role, held)
	return !same, err
}

// ListBlog returns the posts and pages of the blog blogID of the account
// of s, as the list of its posts shows them, read with one query. It
// returns ownedBlog's errors.
func (p *Posts) ListBlog(ctx context.Context, s Session, blogID account.PublicID) (BlogPosts, error) {
	if err := p.Made(); err != nil {
		return BlogPosts{}, err
	}
	now := p.clock()
	var list BlogPosts
	err := p.store.InReadTx(ctx, func(q *storedb.Queries) error {
		b, err := ownedBlog(ctx, q, s, blogID)
		if err != nil {
			return err
		}
		rows, err := q.PostListOfBlog(ctx, storedb.PostListOfBlogParams{BlogID: b.ID, Most: post.MaxPosts})
		if err != nil {
			return fmt.Errorf("a blog's posts cannot be read from the database: %w", err)
		}
		for _, r := range rows {
			item, err := listItem(r, now)
			if err != nil {
				return err
			}
			list.add(item)
		}
		return nil
	})
	if err != nil {
		return BlogPosts{}, err
	}
	list.sort()
	return list, nil
}

// listItem returns the post r as the list shows it at now. A column that
// holds what this Pisati never writes is an error.
func listItem(r storedb.PostListOfBlogRow, now time.Time) (PostItem, error) {
	was, errs := settingsOf(postColumns{
		publicID: r.PublicID, kind: r.Kind, state: r.State, date: r.WriterDate, scheduled: r.ScheduledAt,
		first: r.FirstPublicAt, menu: r.MenuPlace,
	})
	if err := errors.Join(errs...); err != nil {
		return PostItem{}, fmt.Errorf("a post in the database cannot be read: %w", err)
	}
	item := PostItem{
		PublicID: was.PublicID, Kind: was.Kind, State: was.State, Title: r.Title, Menu: was.Menu,
		Saved: time.UnixMilli(r.UpdatedAt).UTC(), Overdue: post.Overdue(was, now), Changed: r.Changed != 0,
	}
	if item.Title == "" {
		item.Title = r.NewestDisplayTitle
	}
	// The date shown and sorted by: the writer's, else when it first went
	// public.
	if d, ok := was.Date.Time(); ok {
		item.Date = d
	} else if f, ok := was.FirstPublic.Time(); ok {
		item.Date = f
	}
	return item, nil
}

// add puts item in its part of l.
func (l *BlogPosts) add(item PostItem) {
	if item.Kind == post.KindPage {
		l.Pages = append(l.Pages, item)
		return
	}
	switch item.State.(type) {
	case post.Scheduled:
		l.Scheduled = append(l.Scheduled, item)
	case post.Published:
		l.Published = append(l.Published, item)
	case post.Draft, nil:
		l.Drafts = append(l.Drafts, item)
	}
}

// sort puts each part of l in its order.
func (l *BlogPosts) sort() {
	slices.SortStableFunc(l.Drafts, func(a, b PostItem) int { return b.Saved.Compare(a.Saved) })
	slices.SortStableFunc(l.Scheduled, func(a, b PostItem) int { return scheduledAt(a).Compare(scheduledAt(b)) })
	slices.SortStableFunc(l.Published, func(a, b PostItem) int { return b.Date.Compare(a.Date) })
	slices.SortStableFunc(l.Pages, func(a, b PostItem) int {
		an, _ := a.Menu.Number()
		bn, _ := b.Menu.Number()
		return cmp.Compare(an, bn)
	})
}

// scheduledAt returns when the scheduled post item publishes.
func scheduledAt(item PostItem) time.Time {
	s, ok := item.State.(post.Scheduled)
	if !ok {
		return time.Time{}
	}
	return s.At
}
