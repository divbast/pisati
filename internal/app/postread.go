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
		return nil
	})
	if err != nil {
		return PostView{}, err
	}
	return v, nil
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
// of s, as the list of its posts shows them. It returns ownedBlog's
// errors.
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
		for _, state := range []post.State{post.Draft{}, post.Scheduled{}, post.Published{}} {
			rows, err := q.PostsOfBlog(ctx, storedb.PostsOfBlogParams{
				BlogID: b.ID, State: post.StateName(state), Most: post.MaxPosts,
			})
			if err != nil {
				return fmt.Errorf("a blog's posts cannot be read from the database: %w", err)
			}
			for _, r := range rows {
				item, err := listItem(ctx, q, s, r, now)
				if err != nil {
					return err
				}
				list.add(item)
			}
		}
		return nil
	})
	if err != nil {
		return BlogPosts{}, err
	}
	list.sort()
	return list, nil
}

// listItem returns the post r, through q, as the list shows it at now.
func listItem(ctx context.Context, q *storedb.Queries, s Session, r storedb.PostsOfBlogRow, now time.Time,
) (PostItem, error) {
	public, ok := account.ParsePublicID(r.PublicID)
	if !ok {
		return PostItem{}, errors.New("a post's public ID in the database is not one")
	}
	row, err := ownedPost(ctx, q, s, public)
	if err != nil {
		return PostItem{}, err
	}
	was, held, err := postOf(row)
	if err != nil {
		return PostItem{}, err
	}
	item := PostItem{
		PublicID: public, Kind: was.Kind, State: was.State, Title: held.Title.String(), Menu: was.Menu,
		Saved: time.UnixMilli(row.UpdatedAt).UTC(), Overdue: post.Overdue(was, now),
	}
	if item.Changed, err = changed(ctx, q, row.ID, was.State, held); err != nil {
		return PostItem{}, err
	}
	// The date shown and sorted by: the writer's, else when it first went
	// public.
	if d, ok := was.Date.Time(); ok {
		item.Date = d
	} else if f, ok := was.FirstPublic.Time(); ok {
		item.Date = f
	}
	if item.Title == "" {
		newest, err := q.NewestRevision(ctx, row.ID)
		switch {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return PostItem{}, fmt.Errorf("a post's newest revision cannot be read from the database: %w", err)
		default:
			item.Title = newest.DisplayTitle
		}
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
