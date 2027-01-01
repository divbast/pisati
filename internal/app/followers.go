// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/federation"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// The bounds of a blog's followers page.
const (
	// FollowersPerPage is how many followers one page of the followers
	// page lists.
	FollowersPerPage = 100
	// MaxBlocks is how many accounts one blog blocks: a writer's own list.
	MaxBlocks = 1000
)

// ErrBlocksFull is a block refused because the blog blocks MaxBlocks
// accounts already.
var ErrBlocksFull = errors.New("the blog already blocks as many accounts as it may")

// Log messages of the followers page: each names the blog by its public
// ID and a remote account by its server alone.
const (
	followerRemoved = "a follower was removed from a blog"
	followerBlocked = "an account was blocked by a blog"
	blockLifted     = "a blog's block of an account was lifted"
)

// FediverseState says whether a blog is on the fediverse, and if not,
// why. The zero FediverseState is none, which no blog has.
type FediverseState uint8

// The states of a blog on the fediverse.
const (
	// FediverseOn is a blog that is on the fediverse: federation is on, the
	// site is not members-only, the blog is public and not suspended, and
	// its writer's account is active.
	FediverseOn FediverseState = iota + 1
	// FediverseOffSite is a blog the site keeps off the fediverse:
	// federation is off, or the site is for members only.
	FediverseOffSite
	// FediverseOffVisibility is a blog on a site that federates that is
	// not on the fediverse itself, as it is not public.
	FediverseOffVisibility
	// FediverseOffSuspended is a blog the site's admins suspended: the
	// first reason given, whatever else keeps it off.
	FediverseOffSuspended
)

// fediverseOf returns the state of a blog of visibility v and standing
// standing, written by an account in state writer, under the site's
// settings set and own. It agrees with federation.Federates.
func fediverseOf(set federation.Settings, own site.Settings, v blog.Visibility, standing blog.Standing,
	writer account.State,
) FediverseState {
	switch {
	case !standing.Reaches():
		return FediverseOffSuspended
	case federation.Federates(set, own, v, writer, standing):
		return FediverseOn
	case set.Federation != site.On || own.MembersOnly == site.On:
		return FediverseOffSite
	default:
		return FediverseOffVisibility
	}
}

// fediverseIn returns, under the settings read through q, the state of a
// blog of visibility v and of the standing the database spells standing,
// written by an account in state writer.
func fediverseIn(ctx context.Context, q *storedb.Queries, v blog.Visibility, standing string, writer account.State,
) (FediverseState, error) {
	set, own, err := fediverseSettings(ctx, q)
	if err != nil {
		return 0, err
	}
	s, err := standingIn(standing)
	if err != nil {
		return 0, err
	}
	return fediverseOf(set, own, v, s, writer), nil
}

// fediverseSettings reads, through q, the settings that decide which
// blogs are on the fediverse.
func fediverseSettings(ctx context.Context, q *storedb.Queries) (federation.Settings, site.Settings, error) {
	set, err := federationIn(ctx, q)
	if err != nil {
		return federation.Settings{}, site.Settings{}, err
	}
	own, err := siteSettingsIn(ctx, q)
	if err != nil {
		return federation.Settings{}, site.Settings{}, err
	}
	return set, own, nil
}

// Follower is one account that follows a blog: its public ID, which
// names it in the page's forms, its handle, as @name@server, and its
// server.
type Follower struct {
	ID           account.PublicID
	Handle, Host string
}

// Blocked is one account a blog blocks: the block's public ID, which names
// it in the page's forms, and the account's handle, as @name@server.
type Blocked struct {
	ID     account.PublicID
	Handle string
}

// FollowersPage is a blog's followers page: the blog; whether it is on the
// fediverse, and why not; how many accounts
// follow it in all; a page of its followers, FollowersPerPage at most;
// every account it blocks; and whether the page has older and newer
// pages. A blog off the fediverse keeps its followers.
type FollowersPage struct {
	Blog         blog.Blog
	Fediverse    FediverseState
	Count        int
	Followers    []Follower
	Blocked      []Blocked
	Older, Newer bool
}

// FollowerControlsDeps is what NewFollowerControls builds FollowerControls
// from, each required: the store its transactions run in; Federation,
// which gives a blog its handle; Jobs, which queues the fan-out of the
// Reject a removal sends; Zones, which loads a blog's time zone; Clock and
// Rand, which must be safe for concurrent use, as crypto/rand's Reader is,
// and give the times and the public IDs of new blocks; and Log, the
// operator's log.
type FollowerControlsDeps struct {
	Store      *store.Store
	Federation *Federation
	Jobs       Jobs
	Zones      Zones
	Clock      func() time.Time
	Rand       io.Reader
	Log        *slog.Logger
}

// FollowerControls lists the accounts that follow a writer's blog and the
// accounts it blocks, and removes, blocks and unblocks them, each change
// in one write transaction. Every method that names a blog by its public
// ID finds it through ownedBlog, so a blog of another account and no blog
// at all are the same *NotFoundError, as are a follower or a block of another
// blog. Its methods are safe for concurrent use. The zero FollowerControls
// has no database: its methods return an error.
type FollowerControls struct {
	store *store.Store
	fed   *Federation
	jobs  Jobs
	zones Zones
	clock func() time.Time
	rnd   io.Reader
	log   *slog.Logger
}

// NewFollowerControls returns the FollowerControls d describes, or an
// error naming each of d's fields that is missing.
func NewFollowerControls(d FollowerControlsDeps) (*FollowerControls, error) {
	var errs []error
	missing := func(what string) {
		errs = append(errs, fmt.Errorf("app.NewFollowerControls was given no %s, %s", what, bug))
	}
	if d.Store.DB() == nil {
		errs = append(errs, errors.New("app.NewFollowerControls was given a store that store.Open did not return, "+bug))
	}
	if d.Federation.Made() != nil {
		errs = append(errs, errors.New("app.NewFollowerControls was given a Federation that app.NewFederation did not make, "+bug))
	}
	if d.Jobs == nil {
		missing("Jobs")
	}
	if d.Zones == nil {
		missing("Zones")
	}
	if d.Clock == nil {
		missing("clock")
	}
	if d.Rand == nil {
		missing("random source")
	}
	if d.Log == nil {
		missing("logger")
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &FollowerControls{store: d.Store, fed: d.Federation, jobs: d.Jobs, zones: d.Zones, clock: d.Clock, rnd: d.Rand, log: d.Log}, nil
}

// Made returns nil for FollowerControls that NewFollowerControls made, and
// an error for any other, the zero FollowerControls and a nil one among
// them.
func (f *FollowerControls) Made() error {
	if f == nil || f.store == nil {
		return errors.New("app.FollowerControls was used without app.NewFollowerControls, " + bug)
	}
	return nil
}

// atHandle returns the handle h as people write it, with its "@" in
// front, whether it was stored with one or not.
func atHandle(h string) string { return "@" + strings.TrimPrefix(h, "@") }

// hostOfIRI returns the host of the address iri, "" for one that has none.
func hostOfIRI(iri string) string {
	u, err := url.Parse(iri)
	if err != nil {
		return ""
	}
	return u.Hostname()
}

// ExistingPage returns page, or, when the blog's followers no longer reach
// it, the last page they do: the page a browser can be sent back to after
// a follower is removed or blocked. Page itself still refuses a page that
// is past the last. It returns *NotFoundError for a blog of another account or
// none, and ownedBlog's errors.
func (f *FollowerControls) ExistingPage(ctx context.Context, s Session, b account.PublicID, page address.PageNumber) (address.PageNumber, error) {
	if err := f.Made(); err != nil {
		return page, err
	}
	var count int64
	err := f.store.InReadTx(ctx, func(q *storedb.Queries) error {
		row, err := ownedBlog(ctx, q, s, b)
		if err != nil {
			return err
		}
		if count, err = q.CountFollowersOfBlog(ctx, row.ID); err != nil {
			return fmt.Errorf("a blog's followers cannot be counted in the database: %w", err)
		}
		return nil
	})
	if err != nil {
		return page, err
	}
	last := max(1, (int(count)+FollowersPerPage-1)/FollowersPerPage)
	if page.Number() <= last {
		return page, nil
	}
	n, _ := address.PageNumberOf(last)
	return n, nil
}

// Page returns page of the followers page of the blog b of the account of
// s: *NotFoundError for a blog of another account, for none, and for a page
// past the last. It returns ownedBlog's errors.
func (f *FollowerControls) Page(ctx context.Context, s Session, b account.PublicID, page address.PageNumber) (FollowersPage, error) {
	if err := f.Made(); err != nil {
		return FollowersPage{}, err
	}
	var out FollowersPage
	err := f.store.InReadTx(ctx, func(q *storedb.Queries) error {
		row, err := ownedBlog(ctx, q, s, b)
		if err != nil {
			return err
		}
		if out.Blog, err = blogOf(row, f.zones); err != nil {
			return err
		}
		if out.Fediverse, err = fediverseIn(ctx, q, out.Blog.Settings.Visibility, row.Standing, s.Account().State); err != nil {
			return err
		}
		n, err := q.CountFollowersOfBlog(ctx, row.ID)
		if err != nil {
			return fmt.Errorf("a blog's followers cannot be counted in the database: %w", err)
		}
		out.Count = int(n)
		skip := (page.Number() - 1) * FollowersPerPage
		if skip > 0 && skip >= out.Count {
			return &NotFoundError{}
		}
		out.Newer, out.Older = page.Number() > 1, out.Count > skip+FollowersPerPage
		rows, err := q.FollowersOfBlogPage(ctx, storedb.FollowersOfBlogPageParams{
			BlogID: row.ID, Skip: int64(skip), Max: FollowersPerPage,
		})
		if err != nil {
			return fmt.Errorf("a blog's followers cannot be read from the database: %w", err)
		}
		out.Followers = make([]Follower, 0, len(rows))
		for _, r := range rows {
			id, ok := account.ParsePublicID(r.PublicID)
			if !ok {
				return errors.New("a follower's public ID in the database is not one this Pisati writes")
			}
			out.Followers = append(out.Followers, Follower{ID: id, Handle: atHandle(r.Handle), Host: r.Host})
		}
		blocks, err := q.BlocksOfBlog(ctx, storedb.BlocksOfBlogParams{BlogID: row.ID, Max: MaxBlocks})
		if err != nil {
			return fmt.Errorf("a blog's blocks cannot be read from the database: %w", err)
		}
		out.Blocked = make([]Blocked, 0, len(blocks))
		for _, r := range blocks {
			id, ok := account.ParsePublicID(r.PublicID)
			if !ok {
				return errors.New("a block's public ID in the database is not one this Pisati writes")
			}
			out.Blocked = append(out.Blocked, Blocked{ID: id, Handle: atHandle(r.Handle)})
		}
		return nil
	})
	if err != nil {
		return FollowersPage{}, err
	}
	return out, nil
}

// reject queues, in tx, a Reject of the follow row names, to the account
// it names alone, from the blog row.ID, when the blog is on the fediverse
// now: a blog that is not has no actor to send from, and its follower is
// gone from its list all the same.
func (f *FollowerControls) reject(ctx context.Context, tx *sql.Tx, q *storedb.Queries, blogID int64, to storedb.FollowerOfBlogByPublicIDRow,
	now time.Time,
) error {
	fb, err := q.FederationBlogByID(ctx, blogID)
	if err != nil {
		return fmt.Errorf("a blog cannot be read from the database: %w", err)
	}
	on, err := federatesIn(ctx, q, fb.Visibility, fb.State, fb.Standing)
	if err != nil || !on {
		return err
	}
	_, err = queueOutbox(ctx, tx, q, f.jobs, OutboxEntry{
		Actor: FromBlog{Blog: blog.ID(blogID)}, Kind: OutboxReject, FollowIRI: to.FollowIri, FollowerIRI: to.Iri,
		Recipients: OneInbox{Actor: to.ActorID}, Made: now,
	})
	return err
}

// followerOf returns the follower of the blog row whose public ID is id,
// *NotFoundError for one of another blog, or none.
func followerOf(ctx context.Context, q *storedb.Queries, blogID int64, id account.PublicID) (storedb.FollowerOfBlogByPublicIDRow, error) {
	row, err := q.FollowerOfBlogByPublicID(ctx, storedb.FollowerOfBlogByPublicIDParams{PublicID: id.String(), BlogID: blogID})
	if errors.Is(err, sql.ErrNoRows) {
		return row, &NotFoundError{}
	}
	if err != nil {
		return row, fmt.Errorf("a follower cannot be read from the database: %w", err)
	}
	return row, nil
}

// dropFollower deletes the follower id of the blog blogID, *NotFoundError when
// the blog has none by it.
func dropFollower(ctx context.Context, q *storedb.Queries, blogID int64, id account.PublicID) error {
	_, err := q.DeleteFollowerOfBlog(ctx, storedb.DeleteFollowerOfBlogParams{PublicID: id.String(), BlogID: blogID})
	if errors.Is(err, sql.ErrNoRows) {
		return &NotFoundError{}
	}
	if err != nil {
		return fmt.Errorf("a follower cannot be removed from the database: %w", err)
	}
	return nil
}

// Remove removes the follower whose public ID is follower from the blog b
// of the account of s, and, while the blog is on the fediverse, queues a
// Reject of its follow, to that account alone: the account may follow
// again. It returns the account's handle, as @name@server, for the page's
// notice; ownedBlog's errors; and *NotFoundError for a follower of another
// blog, or none.
func (f *FollowerControls) Remove(ctx context.Context, s Session, b, follower account.PublicID) (string, error) {
	if err := f.Made(); err != nil {
		return "", err
	}
	var handle string
	err := inSQLTx(ctx, f.store, func(tx *sql.Tx, q *storedb.Queries, ops *opLog) error {
		row, err := ownedBlog(ctx, q, s, b)
		if err != nil {
			return err
		}
		fol, err := followerOf(ctx, q, row.ID, follower)
		if err != nil {
			return err
		}
		if err := dropFollower(ctx, q, row.ID, follower); err != nil {
			return err
		}
		if err := f.reject(ctx, tx, q, row.ID, fol, f.clock()); err != nil {
			return err
		}
		handle = atHandle(fol.Handle)
		log, public, host := f.log, row.PublicID, fol.Host
		ops.add(func(ctx context.Context) { log.InfoContext(ctx, followerRemoved, "blog", public, "host", host) })
		return nil
	})
	if err != nil {
		return "", err
	}
	return handle, nil
}

// Block blocks the account of the follower whose public ID is follower
// for the blog b of the account of s: the follow goes, as Remove has it,
// with a Reject, the account's likes and boosts on the blog's posts go,
// and each such post's counts are marked changed, and the account's later
// follows are refused. It returns the account's handle, as @name@server,
// for the page's notice; ownedBlog's errors; *NotFoundError for a follower of
// another blog, or none; and ErrBlocksFull, changing nothing, when the
// blog blocks MaxBlocks accounts.
func (f *FollowerControls) Block(ctx context.Context, s Session, b, follower account.PublicID) (string, error) {
	if err := f.Made(); err != nil {
		return "", err
	}
	var handle string
	err := inSQLTx(ctx, f.store, func(tx *sql.Tx, q *storedb.Queries, ops *opLog) error {
		row, err := ownedBlog(ctx, q, s, b)
		if err != nil {
			return err
		}
		fol, err := followerOf(ctx, q, row.ID, follower)
		if err != nil {
			return err
		}
		now := f.clock()
		if err := f.addBlock(ctx, q, row.ID, fol, now); err != nil {
			return err
		}
		if err := dropFollower(ctx, q, row.ID, follower); err != nil {
			return err
		}
		if err := f.reject(ctx, tx, q, row.ID, fol, now); err != nil {
			return err
		}
		handle = atHandle(fol.Handle)
		log, public, host := f.log, row.PublicID, fol.Host
		ops.add(func(ctx context.Context) { log.InfoContext(ctx, followerBlocked, "blog", public, "host", host) })
		return nil
	})
	if err != nil {
		return "", err
	}
	return handle, nil
}

// addBlock blocks the account fol for the blog blogID in q's transaction,
// and removes its likes and boosts on the blog's posts, marking the counts
// of each post they were on as changed first, so that a reader's page
// shows the new counts. An account blocked already is not blocked twice,
// nor counted against the most.
func (f *FollowerControls) addBlock(ctx context.Context, q *storedb.Queries, blogID int64, fol storedb.FollowerOfBlogByPublicIDRow,
	now time.Time,
) error {
	_, err := q.BlockOfBlog(ctx, storedb.BlockOfBlogParams{BlogID: blogID, ActorIri: fol.Iri})
	switch {
	case err == nil:
	case errors.Is(err, sql.ErrNoRows):
		n, err := q.CountBlocksOfBlog(ctx, blogID)
		if err != nil {
			return fmt.Errorf("a blog's blocks cannot be counted in the database: %w", err)
		}
		if n >= MaxBlocks {
			return ErrBlocksFull
		}
		public, err := newFollowerID(f.rnd)
		if err != nil {
			return err
		}
		if _, err := q.InsertBlogBlock(ctx, storedb.InsertBlogBlockParams{
			PublicID: public.String(), BlogID: blogID, ActorIri: fol.Iri, Handle: fol.Handle, CreatedAt: now.UnixMilli(),
		}); err != nil {
			return fmt.Errorf("a block cannot be saved in the database: %w", err)
		}
	default:
		return fmt.Errorf("a blog's block cannot be read from the database: %w", err)
	}
	if _, err := q.SetCountsChangedOfActorReactionsInBlog(ctx, storedb.SetCountsChangedOfActorReactionsInBlogParams{
		ChangedAt: now.UnixMilli(), BlogID: blogID, ActorIri: fol.Iri,
	}); err != nil {
		return fmt.Errorf("the counts of a blocked account's reactions cannot be marked changed in the database: %w", err)
	}
	if _, err := q.DeleteReactionsOfActorInBlog(ctx, storedb.DeleteReactionsOfActorInBlogParams{ActorIri: fol.Iri, BlogID: blogID}); err != nil {
		return fmt.Errorf("a blocked account's reactions cannot be removed from the database: %w", err)
	}
	return nil
}

// Unblock lifts the block whose public ID is block from the blog b of the
// account of s, so that the account may follow again. It returns the
// account's handle, as @name@server, for the page's notice; ownedBlog's
// errors; and *NotFoundError for a block of another blog, or none.
func (f *FollowerControls) Unblock(ctx context.Context, s Session, b, block account.PublicID) (string, error) {
	if err := f.Made(); err != nil {
		return "", err
	}
	var handle string
	err := inSQLTx(ctx, f.store, func(_ *sql.Tx, q *storedb.Queries, ops *opLog) error {
		row, err := ownedBlog(ctx, q, s, b)
		if err != nil {
			return err
		}
		blk, err := q.BlockOfBlogByPublicID(ctx, storedb.BlockOfBlogByPublicIDParams{PublicID: block.String(), BlogID: row.ID})
		if errors.Is(err, sql.ErrNoRows) {
			return &NotFoundError{}
		}
		if err != nil {
			return fmt.Errorf("a block cannot be read from the database: %w", err)
		}
		switch n, err := q.DeleteBlogBlock(ctx, storedb.DeleteBlogBlockParams{PublicID: block.String(), BlogID: row.ID}); {
		case err != nil:
			return fmt.Errorf("a block cannot be lifted in the database: %w", err)
		case n != 1:
			return &NotFoundError{}
		}
		handle = atHandle(blk.Handle)
		log, public, host := f.log, row.PublicID, hostOfIRI(blk.ActorIri)
		ops.add(func(ctx context.Context) { log.InfoContext(ctx, blockLifted, "blog", public, "host", host) })
		return nil
	})
	if err != nil {
		return "", err
	}
	return handle, nil
}
