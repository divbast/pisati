// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"fmt"
	"math"
	"strconv"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/apitoken"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// The sizes of a page of a list the API reads.
const (
	// ListDefault is how many items a page holds when the caller asks
	// for no number.
	ListDefault = 50
	// ListMax is the most items a page holds.
	ListMax = 100
	// ListMaxText is how many bytes of text a page of posts holds
	// before it stops: at the post that takes it past this, so a page
	// holds at least one post, and may hold fewer than its limit.
	ListMaxText = 1 << 20
	// postsAtOnce is how many posts a page reads from the database at
	// once: as many of the longest as take it past ListMaxText.
	postsAtOnce = ListMaxText/post.MaxTextBytes + 1
)

// The inputs of a list the API reads, as the API names them.
const (
	// FieldCursor is the cursor of the page a list starts at.
	FieldCursor Field = "cursor"
	// FieldLimit is how many items a page holds at most.
	FieldLimit Field = "limit"
)

// blogsList is the name of the list of an account's blogs, in its cursors.
const blogsList = "blogs"

// ListPage is a page of a list: its items, in the list's order, and Next,
// the cursor of the page after it, "" on the last page.
type ListPage[T any] struct {
	Items []T
	Next  string
}

// KindFilter is which kind of post a list keeps: every kind, the zero
// KindFilter, or one, from OnlyKind.
type KindFilter struct {
	kind post.Kind
	only bool
}

// OnlyKind returns the KindFilter that keeps the posts of kind k alone.
func OnlyKind(k post.Kind) KindFilter {
	return KindFilter{kind: k, only: true}
}

// PostFilter is which of a blog's posts a list keeps: those of a kind,
// any for the zero KindFilter, and in a state, any for nil. A Scheduled
// or a Published keeps every post in that state, whatever its time.
type PostFilter struct {
	Kind  KindFilter
	State post.State
}

// ListFor returns a page of the blogs of the account of c, the oldest
// made first: limit of them at most, from the start or after cursor, the
// Next of the page before. A token of chosen blogs lists those alone,
// each page full but the last. Each item is what Get returns for it. It
// returns writerAs's errors for apitoken.ActRead, and *InvalidError for a
// limit outside 1 to ListMax and for a cursor this list did not give.
func (b *Blogs) ListFor(ctx context.Context, c Caller, cursor string, limit int) (ListPage[BlogView], error) {
	if err := b.Made(); err != nil {
		return ListPage[BlogView]{}, err
	}
	acct, err := writerAs(c, apitoken.ActRead)
	if err != nil {
		return ListPage[BlogView]{}, err
	}
	token, chosen, err := chosenBlogsOf(c)
	if err != nil {
		return ListPage[BlogView]{}, err
	}
	after, given, err := pageStart(cursor, blogsList, limit)
	if err != nil {
		return ListPage[BlogView]{}, err
	}
	if !given {
		after = 0
	}
	all := int64(1)
	if chosen {
		all = 0
	}
	var page ListPage[BlogView]
	err = b.store.InReadTx(ctx, func(q *storedb.Queries) error {
		rows, err := q.BlogsPage(ctx, storedb.BlogsPageParams{
			UserID: int64(acct.ID), After: after, AllBlogs: all, TokenID: token, Most: int64(limit) + 1,
		})
		if err != nil {
			return fmt.Errorf("a page of an account's blogs cannot be read from the database: %w", err)
		}
		view, err := b.blogViews(ctx, q, acct)
		if err != nil {
			return err
		}
		page, err = cutPage(rows, limit, blogsList, func(r storedb.Blog) int64 { return r.ID }, view)
		return err
	})
	if err != nil {
		return ListPage[BlogView]{}, err
	}
	return page, nil
}

// ListFor returns a page of the posts and pages, drafts among them, of
// the blog blogID of the account of c that f keeps, the newest made
// first: limit of them at most, and none after the one whose text takes
// the page past ListMaxText, from the start or after cursor, the Next of
// the page before with the same blog and f. Each item is what Get
// returns for it. It returns ownedBlogAs's errors for apitoken.ActRead,
// and *InvalidError for a limit outside 1 to ListMax and for a cursor
// this list, of this blog and f, did not give.
func (p *Posts) ListFor(ctx context.Context, c Caller, blogID account.PublicID, f PostFilter, cursor string,
	limit int,
) (ListPage[PostView], error) {
	if err := p.Made(); err != nil {
		return ListPage[PostView]{}, err
	}
	kind := "any"
	if f.Kind.only {
		if kind = f.Kind.kind.String(); kind == "" {
			return ListPage[PostView]{}, fmt.Errorf("app was given the post kind %d, which is none, %s", f.Kind.kind,
				bug)
		}
	}
	state := "any"
	if f.State != nil {
		state = post.StateName(f.State)
	}
	now := p.clock()
	var page ListPage[PostView]
	err := p.store.InReadTx(ctx, func(q *storedb.Queries) error {
		b, err := ownedBlogAs(ctx, q, c, apitoken.ActRead, blogID)
		if err != nil {
			return err
		}
		// The blog and the filter are in the list's name, so that a
		// cursor carried to another blog or filter is refused.
		list := "posts:" + strconv.FormatInt(b.ID, 10) + ":" + kind + ":" + state
		before, given, err := pageStart(cursor, list, limit)
		if err != nil {
			return err
		}
		if !given {
			before = math.MaxInt64
		}
		args := storedb.PostsPageParams{BlogID: b.ID, Before: before}
		if f.Kind.only {
			args.Kind = kind
		}
		if f.State != nil {
			args.State = state
		}
		rows, err := postRows(ctx, q, args, limit)
		if err != nil {
			return err
		}
		view, err := p.postViews(ctx, q, b.ID, now)
		if err != nil {
			return err
		}
		page, err = cutPage(rows, textCut(rows, limit), list, func(r storedb.PostsPageRow) int64 { return r.ID },
			func(r storedb.PostsPageRow) (PostView, error) { return view(storedb.OwnedPostRow(r)) })
		return err
	})
	if err != nil {
		return ListPage[PostView]{}, err
	}
	return page, nil
}

// chosenBlogsOf returns, for a token of chosen blogs, its row ID and
// true; for a session and a token of every blog, 0 and false.
func chosenBlogsOf(c Caller) (int64, bool, error) {
	switch c := c.(type) {
	case Session:
		return 0, false, nil
	case TokenCaller:
		if c.grant.Reach.All() {
			return 0, false, nil
		}
		return c.id, true, nil
	}
	return 0, false, fmt.Errorf("app was given the caller %T, which is none, %s", c, bug)
}

// pageStart returns the row ID the page of the list named list starts
// after, read from cursor, and true; 0 and false for "", the first page.
// It is *InvalidError for a limit outside 1 to ListMax and for a cursor
// of another list.
func pageStart(cursor, list string, limit int) (int64, bool, error) {
	if limit < 1 || limit > ListMax {
		return 0, false, &InvalidError{Field: FieldLimit, Reason: NotAllowed}
	}
	if cursor == "" {
		return 0, false, nil
	}
	c, err := address.ParseCursor(cursor, list)
	if err != nil {
		return 0, false, &InvalidError{Field: FieldCursor, Reason: Malformed}
	}
	return c.After(), true, nil
}

// postRows reads, through q, the rows of a page of at most limit posts, as
// args names it, and one after them when there is one: postsAtOnce at a
// time, until the page is full or its text is past ListMaxText, so that a
// page of the longest posts reads few that it does not hold.
func postRows(ctx context.Context, q *storedb.Queries, args storedb.PostsPageParams, limit int,
) ([]storedb.PostsPageRow, error) {
	var rows []storedb.PostsPageRow
	for {
		most := min(postsAtOnce, textCut(rows, limit)+1-len(rows))
		args.Most = int64(most)
		more, err := q.PostsPage(ctx, args)
		if err != nil {
			return nil, fmt.Errorf("a page of a blog's posts cannot be read from the database: %w", err)
		}
		rows = append(rows, more...)
		if len(more) < most || len(rows) > textCut(rows, limit) {
			return rows, nil
		}
		args.Before = rows[len(rows)-1].ID
	}
}

// textCut returns how many of rows, read by postRows, a page of posts
// holds: limit at most, and none after the one whose text takes the page
// past ListMaxText, so that one call never encodes a hundred of the longest
// posts at once.
func textCut(rows []storedb.PostsPageRow, limit int) int {
	text := 0
	for i, r := range rows[:min(limit, len(rows))] {
		if text += len(r.Body); text > ListMaxText {
			return i + 1
		}
	}
	return limit
}

// cutPage returns the first limit of rows, read with one more than limit
// asked for, as a page of the list named list: each item read by view,
// and, when a row follows them, the cursor after the last, whose row ID
// id gives.
func cutPage[R, T any](rows []R, limit int, list string, id func(R) int64, view func(R) (T, error),
) (ListPage[T], error) {
	var page ListPage[T]
	if len(rows) > limit {
		rows = rows[:limit]
		page.Next = address.NewCursor(list, id(rows[limit-1])).String()
	}
	page.Items = make([]T, 0, len(rows))
	for _, r := range rows {
		v, err := view(r)
		if err != nil {
			return ListPage[T]{}, err
		}
		page.Items = append(page.Items, v)
	}
	return page, nil
}
