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
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/apitoken"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// IDAt resolves a current or historical slug for act. A caller must own
// and reach both the addressed blog and the blog where the post is now.
func (p *Posts) IDAt(ctx context.Context, c Caller, act apitoken.Action, b blog.Name, s post.Slug) (account.PublicID, error) {
	if err := p.Made(); err != nil {
		return account.PublicID{}, err
	}
	acct, err := writerAs(c, act)
	if err != nil {
		return account.PublicID{}, err
	}
	row, err := p.store.Queries().OwnedPostBySlug(ctx, storedb.OwnedPostBySlugParams{Name: b.String(), Slug: s.String(), UserID: int64(acct.ID)})
	if errors.Is(err, sql.ErrNoRows) {
		return account.PublicID{}, &NotFoundError{}
	}
	if err != nil {
		return account.PublicID{}, fmt.Errorf("a post cannot be read by its slug: %w", err)
	}
	if err := reaches(c, act, row.AddressBlog); err != nil {
		return account.PublicID{}, err
	}
	if err := reaches(c, act, row.PostBlog); err != nil {
		return account.PublicID{}, err
	}
	return parsePublicID(row.PublicID)
}

// Get returns the post id of the account of c, as the pad shows it. It
// returns ownedPostAs's errors for apitoken.ActRead.
func (p *Posts) Get(ctx context.Context, c Caller, id account.PublicID) (PostView, error) {
	return p.GetAfter(ctx, c, apitoken.ActRead, id)
}

// GetAfter returns the post id of the account of c as Get does, for the
// answer to a call of c that did act on it, so that a token that made or
// saved a post is answered with the post, though it may not read posts.
// It returns ownedPostAs's errors for act.
func (p *Posts) GetAfter(ctx context.Context, c Caller, act apitoken.Action, id account.PublicID) (PostView, error) {
	if err := p.Made(); err != nil {
		return PostView{}, err
	}
	now := p.clock()
	var v PostView
	err := p.store.InReadTx(ctx, func(q *storedb.Queries) error {
		row, err := ownedPostAs(ctx, q, c, act, id)
		if err != nil {
			return err
		}
		view, err := p.postViews(ctx, q, row.BlogID, now)
		if err != nil {
			return err
		}
		v, err = view(row)
		return err
	})
	if err != nil {
		return PostView{}, err
	}
	return v, nil
}

// postViews returns, through q, what reads a post of the blog whose row
// ID is blogID, from its row, as Get shows it at now: what says whether
// the pad links to a post's email page is read once, for every post it
// reads.
func (p *Posts) postViews(ctx context.Context, q *storedb.Queries, blogID int64, now time.Time,
) (func(storedb.OwnedPostRow) (PostView, error), error) {
	emailed, err := p.emailLinks(ctx, q, storedb.Blog{ID: blogID})
	if err != nil {
		return nil, err
	}
	return func(row storedb.OwnedPostRow) (PostView, error) {
		var v PostView
		was, held, err := postOf(row)
		if err != nil {
			return PostView{}, err
		}
		loc, err := p.zones(row.BlogTimeZone)
		if err != nil {
			return PostView{}, fmt.Errorf("a blog's time zone in the database, %q, cannot be loaded: %w",
				row.BlogTimeZone, err)
		}
		if v.Zone, err = blog.NewTimeZone(row.BlogTimeZone, loc); err != nil {
			return PostView{}, fmt.Errorf("a blog's time zone in the database: %w", err)
		}
		if v.Changed, err = changed(ctx, q, row.ID, was.State, held); err != nil {
			return PostView{}, err
		}
		if v.BlogName, err = blog.ParseName(row.BlogName); err != nil {
			return PostView{}, fmt.Errorf("a blog's name in the database is not one: %w", err)
		}
		v.Post, v.Copy, v.Overdue = was, workingCopyOf(row, was, held, loc), post.Overdue(was, now)
		date, dated := was.Date.Time()
		v.Future = dated && date.After(now)
		if v.MathsFailed, v.DisplayTitle, err = drawnOf(ctx, q, row.ID, was.Version); err != nil {
			return PostView{}, err
		}
		v.Email = emailed(listRow{PublicID: row.PublicID, Kind: row.Kind})
		return v, nil
	}, nil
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

// ListBlog returns a page of each group of the posts and pages of the
// blog blogID of the account of s, as the list of its posts shows them:
// the page of each group that pages names, PostsListPageSize posts at
// most, each group read with one query over the posts in it alone. It
// returns ownedBlog's errors, and *NotFoundError for a page past the first of
// a group that holds nothing there.
func (p *Posts) ListBlog(ctx context.Context, s Session, blogID account.PublicID, pages GroupPages) (BlogPosts,
	error,
) {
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
		emailed, err := p.emailLinks(ctx, q, b)
		if err != nil {
			return err
		}
		for _, g := range []struct {
			to   *PostGroup
			page address.PageNumber
			read func(listArgs) ([]listRow, error)
		}{
			{&list.Drafts, pages.Drafts, func(a listArgs) ([]listRow, error) { return q.DraftsOfBlog(ctx, a) }},
			{&list.Scheduled, pages.Scheduled, func(a listArgs) ([]listRow, error) {
				rows, err := q.ScheduledOfBlog(ctx, storedb.ScheduledOfBlogParams(a))
				return listRows(rows, func(r storedb.ScheduledOfBlogRow) listRow { return listRow(r) }), err
			}},
			{&list.Published, pages.Published, func(a listArgs) ([]listRow, error) {
				rows, err := q.PublishedOfBlog(ctx, storedb.PublishedOfBlogParams(a))
				return listRows(rows, func(r storedb.PublishedOfBlogRow) listRow { return listRow(r) }), err
			}},
			{&list.Pages, pages.Pages, func(a listArgs) ([]listRow, error) {
				rows, err := q.PagesOfBlog(ctx, storedb.PagesOfBlogParams(a))
				return listRows(rows, func(r storedb.PagesOfBlogRow) listRow { return listRow(r) }), err
			}},
		} {
			if *g.to, err = groupOf(b.ID, g.page, now, emailed, g.read); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return BlogPosts{}, err
	}
	return list, nil
}

// listRow is a post as the queries of a blog's groups of posts read it:
// each of them returns the columns of DraftsOfBlog's rows. listArgs are
// their arguments, each the same.
type (
	listRow  = storedb.DraftsOfBlogRow
	listArgs = storedb.DraftsOfBlogParams
)

// listRows returns rows, the rows of one group's query, as listRows,
// through as, which converts one.
func listRows[R any](rows []R, as func(R) listRow) []listRow {
	out := make([]listRow, len(rows))
	for i, r := range rows {
		out[i] = as(r)
	}
	return out
}

// groupOf returns the page p of a group of the blog blogID, at now,
// through read, which reads at most its most rows past the first skip:
// one more than the page shows, which says whether an older page
// follows. A page past the first that holds nothing is *NotFoundError. Each
// post's Email is what emailed says of its row.
func groupOf(blogID int64, p address.PageNumber, now time.Time, emailed func(listRow) bool,
	read func(listArgs) ([]listRow, error),
) (PostGroup, error) {
	rows, err := read(listArgs{
		BlogID: blogID, Most: PostsListPageSize + 1, Skip: int64(p.Number()-1) * PostsListPageSize,
	})
	if err != nil {
		return PostGroup{}, fmt.Errorf("a blog's posts cannot be read from the database: %w", err)
	}
	if len(rows) == 0 && p.Number() > 1 {
		return PostGroup{}, &NotFoundError{}
	}
	g := PostGroup{Older: NoMore}
	if len(rows) > PostsListPageSize {
		rows, g.Older = rows[:PostsListPageSize], HasMore
	}
	g.Posts = make([]PostItem, 0, len(rows))
	for _, r := range rows {
		item, err := listItem(r, now)
		if err != nil {
			return PostGroup{}, err
		}
		item.Email = emailed(r)
		g.Posts = append(g.Posts, item)
	}
	return g, nil
}

// listItem returns the post r as the list shows it at now. A column that
// holds what this Pisati never writes is an error.
func listItem(r listRow, now time.Time) (PostItem, error) {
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
	// The date shown: the writer's, else when it first went public.
	if d, ok := was.Date.Time(); ok {
		item.Date = d
	} else if f, ok := was.FirstPublic.Time(); ok {
		item.Date = f
	}
	return item, nil
}

// emailLinks returns, through q, what says whether the email page of a
// post of the blog b is linked to: with mail on, it is for a post, not a
// page, of a blog that offers subscriptions now, and for a post that has a
// newsletter already, whatever its blog does. b need hold its ID alone to
// find the blog.
func (p *Posts) emailLinks(ctx context.Context, q *storedb.Queries, b storedb.Blog) (func(listRow) bool, error) {
	if !p.send.mailOn {
		return func(listRow) bool { return false }, nil
	}
	row, err := q.BlogByID(ctx, b.ID)
	if err != nil {
		return nil, fmt.Errorf("a blog cannot be read from the database: %w", err)
	}
	offers, err := offersMail(ctx, q, row)
	if err != nil {
		return nil, err
	}
	have, err := q.MailingPostsOfBlog(ctx, sql.NullInt64{Int64: row.ID, Valid: true})
	if err != nil {
		return nil, fmt.Errorf("a blog's newsletters cannot be read from the database: %w", err)
	}
	mailed := make(map[string]bool, len(have))
	for _, id := range have {
		mailed[id] = true
	}
	return func(r listRow) bool { return r.Kind == post.KindPost.String() && (offers || mailed[r.PublicID]) }, nil
}
