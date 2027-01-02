// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/pisati-platform/pisati/internal/activitypub"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/federation"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// received is an activity whose signature verified: act, from the
// account whose row is actor, on the server host; known says whether the
// site held the account before the activity came.
type received struct {
	act   activitypub.Activity
	actor int64
	host  string
	known bool
}

// errSenderGone is an activity whose account the site no longer holds: it
// was deleted after the activity's signature was checked.
var errSenderGone = errors.New("the account that sent an activity was deleted while it was received")

// carryOut reads the facts intent names, asks federation's decision, and
// carries it out, all in one write transaction, so that no other activity
// changes the facts between the decision and what it does. It returns
// errSenderGone, and does nothing, when the account is gone: an answer
// would have no inbox to go to.
func (in *Inbox) carryOut(ctx context.Context, rc received, intent federation.Intent) error {
	return inSQLTx(ctx, in.store, func(tx *sql.Tx, q *storedb.Queries, ops *opLog) error {
		if _, err := q.RemoteActorByID(ctx, rc.actor); errors.Is(err, sql.ErrNoRows) {
			return errSenderGone
		} else if err != nil {
			return fmt.Errorf("the account that sent an activity cannot be read from the database: %w", err)
		}
		facts, err := in.facts(ctx, q, rc, intent)
		if err != nil {
			return err
		}
		return in.apply(ctx, tx, q, ops, rc, federation.Decide(intent, facts))
	})
}

// facts reads, through q, what Decide needs to know of the blog, the post
// and the account intent names.
func (in *Inbox) facts(ctx context.Context, q *storedb.Queries, rc received, intent federation.Intent) (federation.Facts, error) {
	f := federation.Facts{Known: rc.known}
	var b account.PublicID
	switch i := intent.(type) {
	case federation.FollowBlog:
		b = i.Blog
	case federation.React:
		p, ok, err := postByPublic(ctx, q, i.Object.Post)
		if err != nil || !ok {
			return f, err
		}
		f.PostBlog, f.Number = p.blog, p.number
		b = p.blog
	case federation.QuoteAsked:
		p, ok, err := postByPublic(ctx, q, i.Object.Post)
		if err != nil || !ok {
			return f, err
		}
		f.PostBlog = p.blog
		b = p.blog
	case federation.FollowSite, federation.Unfollow, federation.Unreact, federation.BlockBlog, federation.AccountGone,
		federation.AccountChanged, federation.Report, federation.NotOurs:
		return f, nil
	default:
		return f, fmt.Errorf("an inbound activity's intent is %T, none of the kinds, %s", i, bug)
	}
	row, ok, err := inboxBlog(ctx, q, b)
	if err != nil || !ok {
		return f, err
	}
	if f.BlogFederates, err = federatesIn(ctx, q, row.Visibility, row.State, row.Standing); err != nil {
		return f, err
	}
	if f.Blocked, err = inboxBlocked(ctx, q, row.ID, rc.act.Actor.String()); err != nil {
		return f, err
	}
	if _, isFollow := intent.(federation.FollowBlog); !isFollow {
		return f, nil
	}
	if f.Followers, err = inboxFollowersBesides(ctx, q, row.ID, rc.actor); err != nil {
		return f, err
	}
	return f, nil
}

// inboxBlocked reports, through q, whether the blog blogID blocked the
// account at actorIRI.
func inboxBlocked(ctx context.Context, q *storedb.Queries, blogID int64, actorIRI string) (bool, error) {
	_, err := q.BlockOfBlog(ctx, storedb.BlockOfBlogParams{BlogID: blogID, ActorIri: actorIRI})
	switch {
	case err == nil:
		return true, nil
	case !errors.Is(err, sql.ErrNoRows):
		return false, fmt.Errorf("a blog's block cannot be read from the database: %w", err)
	}
	return false, nil
}

// inboxFollowersBesides counts, through q, the followers of the blog
// blogID but the remote account actor. An account that follows already is
// not counted against the cap, so that its follow, sent again, is
// accepted again however many others follow.
func inboxFollowersBesides(ctx context.Context, q *storedb.Queries, blogID, actor int64) (int, error) {
	n, err := q.CountFollowersOfBlog(ctx, blogID)
	if err != nil {
		return 0, fmt.Errorf("a blog's followers cannot be counted in the database: %w", err)
	}
	_, err = q.FollowerByActor(ctx, storedb.FollowerByActorParams{BlogID: blogID, ActorID: actor})
	switch {
	case err == nil:
		n--
	case !errors.Is(err, sql.ErrNoRows):
		return 0, fmt.Errorf("a follow cannot be read from the database: %w", err)
	}
	return int(n), nil
}

// inboxPost is what the inbox reads of a post: its row, its blog's row and
// public ID, and its current object number, the zero ObjectNumber when it
// is not public.
type inboxPost struct {
	id     int64
	blogID int64
	blog   account.PublicID
	number federation.ObjectNumber
}

// postByPublic returns the post whose public ID is p, read from the post
// itself, and false when there is none.
func postByPublic(ctx context.Context, q *storedb.Queries, p account.PublicID) (inboxPost, bool, error) {
	row, err := q.PostByPublicID(ctx, p.String())
	if errors.Is(err, sql.ErrNoRows) {
		return inboxPost{}, false, nil
	}
	if err != nil {
		return inboxPost{}, false, fmt.Errorf("a post cannot be read from the database: %w", err)
	}
	b, ok := account.ParsePublicID(row.BlogPublicID)
	if !ok {
		return inboxPost{}, false, errors.New("a blog's public ID in the database is not one this Pisati writes")
	}
	out := inboxPost{id: row.ID, blogID: row.BlogID, blog: b}
	if row.Kind == post.KindPost.String() && row.State == post.StateName(post.Published{}) {
		out.number, _ = federation.ParseObjectNumber(row.ObjectNumber)
	}
	return out, true, nil
}

// inboxBlog returns the blog whose public ID is b, and false when there
// is none.
func inboxBlog(ctx context.Context, q *storedb.Queries, b account.PublicID) (storedb.FederationBlogByPublicIDRow, bool, error) {
	row, err := q.FederationBlogByPublicID(ctx, b.String())
	if errors.Is(err, sql.ErrNoRows) {
		return row, false, nil
	}
	if err != nil {
		return row, false, fmt.Errorf("a blog cannot be read from the database: %w", err)
	}
	return row, true, nil
}

// reactionKind spells k as the database does.
func reactionKind(k federation.ReactionKind) (string, error) {
	switch k {
	case federation.Like:
		return "like", nil
	case federation.Boost:
		return "boost", nil
	}
	return "", errors.New("a reaction's kind is none of the kinds, " + bug)
}

// apply carries out d, about the activity rc, in tx through q. Every
// removal is of the sending account's own rows alone.
func (in *Inbox) apply(ctx context.Context, tx *sql.Tx, q *storedb.Queries, ops *opLog, rc received, d federation.Decision) error {
	now := in.clock()
	switch d := d.(type) {
	case federation.AddFollower:
		return in.addFollower(ctx, tx, q, rc, d, now)
	case federation.RefuseFollower:
		return in.refuseFollower(ctx, tx, q, rc, d, now)
	case federation.RemoveFollower:
		return removeFollower(ctx, q, rc, d, now)
	case federation.AddReaction:
		return in.addReaction(ctx, q, rc, d, now)
	case federation.RemoveReaction:
		return removeReaction(ctx, q, rc, d, now)
	case federation.ForgetAccount:
		return in.forget(ctx, q, rc.act.Actor.String())
	case federation.RefetchAccount:
		if _, err := q.MarkRemoteActorRefetch(ctx, rc.act.Actor.String()); err != nil {
			return fmt.Errorf("a remote account cannot be marked to be fetched again: %w", err)
		}
		return nil
	case federation.StoreReport:
		return in.reports.store(ctx, q, ops, rc.host, d, now)
	case federation.RefuseQuote:
		return in.refuseQuote(ctx, tx, q, rc, d, now)
	case federation.Drop:
		in.dropped(ctx, rc.host, d.Why)
		return nil
	default:
		return fmt.Errorf("an inbound decision is %T, none of the kinds, %s", d, bug)
	}
}

// refuseFollower queues the Reject of the follow d, from the blog it asks
// to follow, or from the site for a follow of the site.
func (in *Inbox) refuseFollower(ctx context.Context, tx *sql.Tx, q *storedb.Queries, rc received,
	d federation.RefuseFollower, now time.Time,
) error {
	var from OutboxActor = FromSite{}
	if d.Blog != (account.PublicID{}) {
		row, ok, err := inboxBlog(ctx, q, d.Blog)
		if err != nil || !ok {
			return err
		}
		from = FromBlog{Blog: blog.ID(row.ID)}
	}
	return in.answer(ctx, tx, q, from, OutboxReject, rc, d.FollowID, now)
}

// refuseQuote queues the Reject of the quote request d, from the blog of
// the post it asks to quote. The Reject embeds the request, the quoted
// object with it, so that no server reads it as the Reject of a follow.
func (in *Inbox) refuseQuote(ctx context.Context, tx *sql.Tx, q *storedb.Queries, rc received,
	d federation.RefuseQuote, now time.Time,
) error {
	p, ok, err := postByPublic(ctx, q, d.Object.Post)
	if err != nil || !ok {
		return err
	}
	_, err = queueOutbox(ctx, tx, q, in.jobs, OutboxEntry{
		Actor: FromBlog{Blog: blog.ID(p.blogID)}, Kind: OutboxQuoteReject, FollowIRI: d.ID,
		FollowerIRI: rc.act.Actor.String(), ObjectIRI: in.addrs.Object(d.Object.Blog, d.Object.Post, d.Object.Number),
		Recipients: OneInbox{Actor: rc.actor}, Made: now,
	})
	return err
}

// addFollower stores the follow d, or the follow's new ID when the
// account follows already, and queues its Accept.
func (in *Inbox) addFollower(ctx context.Context, tx *sql.Tx, q *storedb.Queries, rc received, d federation.AddFollower, now time.Time,
) error {
	row, ok, err := inboxBlog(ctx, q, d.Blog)
	if err != nil || !ok {
		return err
	}
	public, err := newFollowerID(in.rnd)
	if err != nil {
		return err
	}
	if _, err := q.UpsertFollower(ctx, storedb.UpsertFollowerParams{
		PublicID: public.String(), BlogID: row.ID, ActorID: rc.actor, FollowIri: d.FollowID, CreatedAt: now.UnixMilli(),
	}); err != nil {
		return fmt.Errorf("a follower cannot be saved in the database: %w", err)
	}
	return in.answer(ctx, tx, q, FromBlog{Blog: blog.ID(row.ID)}, OutboxAccept, rc, d.FollowID, now)
}

// newFollowerID returns a new follower's public ID, drawn from rnd.
func newFollowerID(rnd io.Reader) (account.PublicID, error) {
	var b [16]byte
	if _, err := io.ReadFull(rnd, b[:]); err != nil {
		return account.PublicID{}, fmt.Errorf("the %d random bytes of a new follower's public ID cannot be read: %w", len(b), err)
	}
	public, err := account.NewPublicID(b)
	if err != nil {
		return account.PublicID{}, fmt.Errorf("a new follower's public ID cannot be made: %w", err)
	}
	return public, nil
}

// answer queues, from the actor from, the Accept or the Reject kind of
// the activity id that rc's account sent, to that account's inbox.
func (in *Inbox) answer(ctx context.Context, tx *sql.Tx, q *storedb.Queries, from OutboxActor, kind OutboxKind, rc received,
	id string, now time.Time,
) error {
	_, err := queueOutbox(ctx, tx, q, in.jobs, OutboxEntry{
		Actor: from, Kind: kind, FollowIRI: id, FollowerIRI: rc.act.Actor.String(), Recipients: OneInbox{Actor: rc.actor},
		Made: now,
	})
	return err
}

// removeFollower removes rc's account's follow that d names: of its blog,
// or by the follow's ID. An undo that names what it undoes by its ID
// alone reads as an unfollow, so an ID that is none of the account's
// follows removes the account's like or boost of that ID instead. A
// follow the account does not hold is no error.
func removeFollower(ctx context.Context, q *storedb.Queries, rc received, d federation.RemoveFollower, now time.Time) error {
	if d.Blog == (account.PublicID{}) {
		n, err := q.DeleteFollowerByFollow(ctx, storedb.DeleteFollowerByFollowParams{ActorID: rc.actor, FollowIri: d.FollowID})
		if err != nil {
			return fmt.Errorf("a follower cannot be removed from the database: %w", err)
		}
		if n != 0 {
			return nil
		}
		return removeReactionByID(ctx, q, rc.actor, d.FollowID, now)
	}
	row, ok, err := inboxBlog(ctx, q, d.Blog)
	if err != nil || !ok {
		return err
	}
	_, err = q.DeleteFollowerOfBlogByActor(ctx, storedb.DeleteFollowerOfBlogByActorParams{BlogID: row.ID, ActorID: rc.actor})
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("a follower cannot be removed from the database: %w", err)
	}
	return nil
}

// addReaction stores rc's account's like or boost d, unless its object
// holds federation.MaxReactions of that kind already, and records that the
// post's counts changed when it is new.
func (in *Inbox) addReaction(ctx context.Context, q *storedb.Queries, rc received, d federation.AddReaction, now time.Time) error {
	kind, err := reactionKind(d.Kind)
	if err != nil {
		return err
	}
	p, ok, err := postByPublic(ctx, q, d.Object.Post)
	if err != nil || !ok {
		return err
	}
	number := d.Object.Number.Int64()
	full, err := q.ReactionsFull(ctx, storedb.ReactionsFullParams{PostID: p.id, Number: number, Kind: kind, Max: federation.MaxReactions})
	if err != nil {
		return fmt.Errorf("a post's reactions cannot be counted in the database: %w", err)
	}
	if full != 0 {
		in.dropped(ctx, rc.host, "the object holds the most reactions of the kind it keeps")
		return nil
	}
	n, err := q.InsertReaction(ctx, storedb.InsertReactionParams{
		PostID: p.id, Number: number, Kind: kind, ActorID: rc.actor, ActivityIri: d.ID, CreatedAt: now.UnixMilli(),
	})
	if err != nil {
		return fmt.Errorf("a reaction cannot be saved in the database: %w", err)
	}
	if n == 0 {
		return nil
	}
	return countsChanged(ctx, q, p.id, now)
}

// removeReaction removes rc's account's like or boost d: by its ID, or by
// its kind and object when the undone activity has none. A reaction the
// account does not hold is no error.
func removeReaction(ctx context.Context, q *storedb.Queries, rc received, d federation.RemoveReaction, now time.Time) error {
	if d.ID != "" {
		return removeReactionByID(ctx, q, rc.actor, d.ID, now)
	}
	kind, err := reactionKind(d.Kind)
	if err != nil {
		return err
	}
	p, ok, err := postByPublic(ctx, q, d.Object.Post)
	if err != nil || !ok {
		return err
	}
	n, err := q.DeleteReactionOfObject(ctx, storedb.DeleteReactionOfObjectParams{
		PostID: p.id, Number: d.Object.Number.Int64(), Kind: kind, ActorID: rc.actor,
	})
	if err != nil {
		return fmt.Errorf("a reaction cannot be removed from the database: %w", err)
	}
	if n == 0 {
		return nil
	}
	return countsChanged(ctx, q, p.id, now)
}

// removeReactionByID removes the like or boost that the account actor
// made with the activity id, and records that its post's counts changed.
// A reaction the account does not hold is no error.
func removeReactionByID(ctx context.Context, q *storedb.Queries, actor int64, id string, now time.Time) error {
	row, err := q.DeleteReactionByActivity(ctx, storedb.DeleteReactionByActivityParams{ActivityIri: id, ActorID: actor})
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("a reaction cannot be removed from the database: %w", err)
	}
	return countsChanged(ctx, q, row.PostID, now)
}

// countsChanged records that the counts of the post id changed at now.
func countsChanged(ctx context.Context, q *storedb.Queries, id int64, now time.Time) error {
	if _, err := q.SetPostCountsChanged(ctx, storedb.SetPostCountsChangedParams{ChangedAt: now.UnixMilli(), ID: id}); err != nil {
		return fmt.Errorf("a post's counts cannot be marked changed in the database: %w", err)
	}
	return nil
}

// forget removes the account whose address is iri, with its follows,
// likes and boosts, recording first that the counts of each post it
// liked or boosted changed.
func (in *Inbox) forget(ctx context.Context, q *storedb.Queries, iri string) error {
	if _, err := q.SetCountsChangedOfActorReactions(ctx, storedb.SetCountsChangedOfActorReactionsParams{
		ChangedAt: in.clock().UnixMilli(), ActorIri: iri,
	}); err != nil {
		return fmt.Errorf("the counts of a remote account's reactions cannot be marked changed in the database: %w", err)
	}
	if _, err := q.DeleteRemoteActorByIRI(ctx, iri); err != nil {
		return fmt.Errorf("a remote account cannot be removed from the database: %w", err)
	}
	return nil
}
