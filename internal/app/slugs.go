// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// slugChoice is what a post's slug is chosen from: the post's ID and
// public ID, the blog it is to be in, its current slug (none for a new
// post), whether it moves there, whether it has ever been public, the
// slug the writer typed (none: make one), and the base, its title and
// its drawn summary, to make one from.
type slugChoice struct {
	post      int64
	public    string
	blog      int64
	current   post.Slug
	moving    bool
	wasPublic bool
	typed     post.Slug
	base      post.Slug
	title     post.Title
	summary   string
}

// chooseSlug returns the slug c's post is to have, through q. A typed
// slug is the post's when no other post in the blog has it, current or
// old; one another has is an *InvalidError of FieldSlug with Taken, but a
// moving post's current slug, which gets -2 and on in its new blog. With
// none typed, a post that has ever been public keeps its slug, readers'
// links to it, with -2 and on only when it moves to a blog where another
// post has it; any other post's slug is made from one source: c's base,
// else its title, else its drawn summary's first words, else its public
// ID, -2 and on when taken. A slug whose
// post.MaxSlugTries forms are all taken is an *InvalidError of FieldSlug with
// Taken, wrapping post.ErrSlugsExhausted.
func chooseSlug(ctx context.Context, q *storedb.Queries, c slugChoice) (post.Slug, error) {
	taken := func(s post.Slug) (bool, error) {
		n, err := q.SlugTaken(ctx, storedb.SlugTakenParams{BlogID: c.blog, Slug: s.String(), PostID: c.post})
		if err != nil {
			return false, fmt.Errorf("whether a slug is taken cannot be read from the database: %w", err)
		}
		return n != 0, nil
	}
	base := c.typed
	switch {
	case base != (post.Slug{}):
		if base == c.current && !c.moving {
			return base, nil
		}
		used, err := taken(base)
		switch {
		case err != nil:
			return post.Slug{}, err
		case !used:
			return base, nil
		case base != c.current:
			return post.Slug{}, &InvalidError{Field: FieldSlug, Reason: Taken}
		}
	case c.wasPublic && c.current != (post.Slug{}):
		if !c.moving {
			return c.current, nil
		}
		base = c.current
	default:
		var err error
		if base, err = c.source(); err != nil {
			return post.Slug{}, err
		}
	}
	s, err := post.UniqueSlug(base, taken)
	if errors.Is(err, post.ErrSlugsExhausted) {
		return post.Slug{}, fmt.Errorf("%w: %w", &InvalidError{Field: FieldSlug, Reason: Taken}, err)
	}
	if err != nil {
		return post.Slug{}, err
	}
	return s, nil
}

// source returns what the slug of c's post is made from when none is
// typed and it keeps none: c's base, else its title's slug, else the
// first words of its drawn summary, else its public ID's.
func (c slugChoice) source() (post.Slug, error) {
	if c.base != (post.Slug{}) {
		return c.base, nil
	}
	if s, ok := post.SlugFrom(c.title, c.summary); ok {
		return s, nil
	}
	public, ok := account.ParsePublicID(c.public)
	if !ok {
		return post.Slug{}, errors.New("a post's public ID in the database is not one")
	}
	return post.FallbackSlug(public), nil
}

// slugWrite is a post's slug changing: the post, by its row's ID and its
// public ID, which errors name it by, the blog it was in and
// the one it is to be in, its old and new slugs, whether it keeps the old
// one as an old slug, and when.
type slugWrite struct {
	post     int64
	public   string
	from, to int64
	old, new post.Slug
	keepOld  bool
	now      time.Time
}

// writeSlug gives w's post its new slug, through q, in post_slugs and in
// posts together, and nothing when neither the slug nor the blog changes.
// The old slug is kept as an old one when w says, and is otherwise
// dropped; a draft moving to another blog drops all its slugs, which no
// reader has seen. A post that takes back one of its own old slugs takes
// that row. The post keeps post.MaxOldSlugs old slugs, the newest.
func writeSlug(ctx context.Context, q *storedb.Queries, w slugWrite) error {
	moving := w.from != w.to
	if !moving && w.old == w.new {
		return nil
	}
	var err error
	switch {
	case w.old == (post.Slug{}):
	case w.keepOld:
		_, err = q.RetireCurrentSlug(ctx, w.post)
	case moving:
		_, err = q.DeleteSlugsOfPost(ctx, w.post)
	default:
		_, err = q.DeleteSlug(ctx, storedb.DeleteSlugParams{BlogID: w.from, Slug: w.old.String()})
	}
	if err != nil {
		return fmt.Errorf("a post's old slug cannot be changed in the database: %w", err)
	}
	// The new slug is no other post's, as chooseSlug found: a row that
	// holds it is one of the post's own old slugs, which it takes back.
	if _, err := q.DeleteSlug(ctx, storedb.DeleteSlugParams{BlogID: w.to, Slug: w.new.String()}); err != nil {
		return fmt.Errorf("a post's old slug cannot be taken back in the database: %w", err)
	}
	if err := q.InsertSlug(ctx, storedb.InsertSlugParams{
		BlogID: w.to, Slug: w.new.String(), PostID: w.post, Current: 1, MadeAt: w.now.UnixMilli(),
	}); err != nil {
		return fmt.Errorf("a post's slug cannot be stored in the database: %w", err)
	}
	if err := trimOldSlugs(ctx, q, w.post); err != nil {
		return err
	}
	var n int64
	if moving {
		n, err = q.MovePost(ctx, storedb.MovePostParams{BlogID: w.to, Slug: w.new.String(), UpdatedAt: w.now.UnixMilli(), ID: w.post})
	} else {
		n, err = q.SetPostSlug(ctx, storedb.SetPostSlugParams{Slug: w.new.String(), UpdatedAt: w.now.UnixMilli(), ID: w.post})
	}
	switch {
	case err != nil:
		return fmt.Errorf("a post's slug cannot be saved in the database: %w", err)
	case n != 1:
		return fmt.Errorf("saving the slug of the post %s, which the transaction read, changed %d rows, not 1, %s",
			w.public, n, bug)
	}
	return nil
}

// trimOldSlugs deletes, through q, the oldest old slugs of the post id
// beyond post.MaxOldSlugs.
func trimOldSlugs(ctx context.Context, q *storedb.Queries, id int64) error {
	old, err := q.OldSlugsOfPost(ctx, id)
	if err != nil {
		return fmt.Errorf("a post's old slugs cannot be read from the database: %w", err)
	}
	for _, s := range old[:max(0, len(old)-post.MaxOldSlugs)] {
		if _, err := q.DeleteSlug(ctx, storedb.DeleteSlugParams{BlogID: s.BlogID, Slug: s.Slug}); err != nil {
			return fmt.Errorf("a post's oldest slug cannot be deleted from the database: %w", err)
		}
	}
	return nil
}
