// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"math"
	"time"

	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/federation"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// sender queues, in the transaction of a change, what the change sends to
// other servers: jobs queues each activity's fan-out, addrs names a
// post's object, and core finds a post's mentions. A site whose address
// no actor can be at, one not at an https host name, has no addresses (ok
// is false): no blog of it is on the fediverse, so nothing is sent from
// it.
type sender struct {
	jobs  Jobs
	addrs federation.Addresses
	core  *render.Renderer
	ok    bool
	// mailOn is whether the site sends mail, which a post's newsletter
	// needs; rnd makes the public ID of each mailing queued.
	mailOn bool
	rnd    io.Reader
}

// newSender returns the sender that queues through j for the site at
// base, finding mentions with r's core. With mailOn, it queues each new
// public post's newsletter too, making the mailing's public ID from rnd.
func newSender(j Jobs, base config.BaseURL, r *Renderer, mailOn bool, rnd io.Reader) sender {
	addrs, err := federation.NewAddresses(base.String())
	return sender{jobs: j, addrs: addrs, core: r.core, ok: err == nil, mailOn: mailOn, rnd: rnd}
}

// postFed is a post as federation sees it at one moment: its state, as
// federation.PostChange takes it, with the row of its blog and its own
// public ID, which an activity about it names.
type postFed struct {
	state  federation.PostState
	blog   blog.ID
	public account.PublicID
	// visibility is its blog's visibility, as the database spells it.
	visibility string
}

// postState reads, through q, the post id as federation sees it now: the
// zero postFed for a post that is not there. A page is never public, as
// pages are not sent; nor is a post that is not published. Its blog
// federates by federation's rule, and only on a site with addresses.
func (s sender) postState(ctx context.Context, q *storedb.Queries, id post.ID) (postFed, error) {
	row, err := q.PostFederationState(ctx, int64(id))
	if errors.Is(err, sql.ErrNoRows) {
		return postFed{}, nil
	}
	if err != nil {
		return postFed{}, fmt.Errorf("a post cannot be read from the database for federation: %w", err)
	}
	public, okP := account.ParsePublicID(row.PublicID)
	blogPublic, okB := account.ParsePublicID(row.BlogPublicID)
	if !okP || !okB {
		return postFed{}, errors.New("a post's or its blog's public ID in the database is not one this Pisati writes")
	}
	st := federation.PostState{
		Public: row.Kind == post.KindPost.String() && row.State == post.StateName(post.Published{}),
		Blog:   blogPublic, Revision: row.PublicRevision, Slug: row.Slug,
	}
	if n, ok := federation.ParseObjectNumber(row.ObjectNumber); ok {
		st.Number = n
	}
	if s.ok {
		if st.Federating, err = federatesIn(ctx, q, row.Visibility, row.WriterState, row.Standing); err != nil {
			return postFed{}, err
		}
	}
	return postFed{state: st, blog: blog.ID(row.BlogID), public: public, visibility: row.Visibility}, nil
}

// federatePost carries out, through q, in tx, what the change at now of
// the post id, which was before, sends: it reads the post as it is now;
// a post that becomes public, or moves to another blog while public,
// starts a new object, its number one up and public from now; a public
// post that stops being so, or starts a new object, loses its Create and
// Update that wait, so that no copy of what it was is sent, and the likes
// and boosts of what it was; and the activities federation.PostChange
// returns are queued, the Delete of the old object before the likes go,
// so that it reaches those who liked it. Every transaction that changes
// a post's public state calls it, after the change.
func (s sender) federatePost(ctx context.Context, tx *sql.Tx, q *storedb.Queries, id post.ID, before postFed,
	now time.Time,
) error {
	after, err := s.postState(ctx, q, id)
	if err != nil {
		return err
	}
	was, is := before.state, after.state
	newObject := is.Public && (!was.Public || was.Blog != is.Blog)
	withdrawn := was.Public && (!is.Public || newObject)
	if withdrawn {
		if _, err := q.DeleteOutboxOfPost(ctx, sql.NullInt64{Int64: int64(id), Valid: true}); err != nil {
			return fmt.Errorf("a post's activities that wait cannot be deleted from the outbox: %w", err)
		}
	}
	if newObject {
		n, err := q.NewPostObject(ctx, storedb.NewPostObjectParams{
			ObjectPublishedAt: sql.NullInt64{Int64: now.UnixMilli(), Valid: true}, ID: int64(id),
		})
		if err != nil {
			return fmt.Errorf("a post's new object cannot be saved in the database: %w", err)
		}
		number, ok := federation.ParseObjectNumber(n)
		if !ok {
			return fmt.Errorf("a post's new object number %d is not one, %s", n, bug)
		}
		after.state.Number = number
	}
	if err := s.send(ctx, tx, q, id, before, after, now); err != nil {
		return err
	}
	if !withdrawn {
		return nil
	}
	if _, err := q.DeleteReactionsOfPostUpTo(ctx, storedb.DeleteReactionsOfPostUpToParams{
		PostID: int64(id), Number: was.Number.Int64(),
	}); err != nil {
		return fmt.Errorf("the likes and boosts of a post's old object cannot be deleted from the database: %w", err)
	}
	return nil
}

// withdraw queues, through q, in tx, at now, what deleting the post id,
// about to be deleted, sends: the Delete of its object while it is on the
// fediverse, its inboxes copied now: a goodbye, so a blog that a
// suspension or a turned-off writer alone keeps from federating sends it
// too (federation.WouldFederate). Its Create and Update that wait go
// first, so that none is sent after it.
func (s sender) withdraw(ctx context.Context, tx *sql.Tx, q *storedb.Queries, id post.ID, now time.Time) error {
	before, err := s.postState(ctx, q, id)
	if err != nil {
		return err
	}
	if !before.state.Public {
		return nil
	}
	if _, err := q.DeleteOutboxOfPost(ctx, sql.NullInt64{Int64: int64(id), Valid: true}); err != nil {
		return fmt.Errorf("a post's activities that wait cannot be deleted from the outbox: %w", err)
	}
	if s.ok {
		if before.state.Federating, err = wouldFederateIn(ctx, q, before.visibility); err != nil {
			return err
		}
	}
	return s.send(ctx, tx, q, id, before, postFed{}, now)
}

// send queues, through q, in tx, at now, each activity that changing the
// post id from before to after sends, as federation.PostChange returns
// them: a Create or an Update to the post's audience in its blog, and a
// Delete of the old object, named by its address, to its audience in the
// blog it was in. A Create of a post with mentions, and an Update of an
// edit that added one, is held mentionWait, beside the job that looks
// them up, which sends it as soon as they are found.
func (s sender) send(ctx context.Context, tx *sql.Tx, q *storedb.Queries, id post.ID, before, after postFed,
	now time.Time,
) error {
	for _, change := range federation.PostChange(before.state, after.state) {
		var e OutboxEntry
		switch c := change.(type) {
		case federation.SendCreate:
			mentions, err := publicMentions(ctx, q, s.core, after.state.Revision)
			if err != nil {
				return err
			}
			e = OutboxEntry{
				Kind: OutboxCreate, Actor: FromBlog{Blog: after.blog}, Post: id, Number: c.Number,
				Recipients: PostAudience{Post: id, Blog: after.blog, Mentions: mentionsWritten(mentions)},
			}
			if len(mentions) > 0 {
				if err := s.holdForLookups(ctx, tx, &e, now); err != nil {
					return err
				}
			}
		case federation.SendUpdate:
			mentions, err := publicMentions(ctx, q, s.core, after.state.Revision)
			if err != nil {
				return err
			}
			e = OutboxEntry{
				Kind: OutboxUpdate, Actor: FromBlog{Blog: after.blog}, Post: id, Number: c.Number,
				Recipients: PostAudience{Post: id, Blog: after.blog, Mentions: mentionsWritten(mentions)},
			}
			added, err := mentionsAdded(ctx, q, s.core, before.state.Revision, mentions)
			if err != nil {
				return err
			}
			if added {
				if err := s.holdForLookups(ctx, tx, &e, now); err != nil {
					return err
				}
			}
		case federation.SendDelete:
			e = OutboxEntry{
				Kind: OutboxDelete, Actor: FromBlog{Blog: before.blog}, Number: c.Number,
				ObjectIRI:  s.addrs.Object(c.Blog, before.public, c.Number),
				Recipients: PostAudience{Post: id, Blog: before.blog, EveryMention: true},
			}
		default:
			return fmt.Errorf("a post's change sends %T, none of the kinds, %s", c, bug)
		}
		e.Made = now
		if _, err := queueOutbox(ctx, tx, q, s.jobs, e); err != nil {
			return err
		}
	}
	return nil
}

// holdForLookups holds the fan-out of e, the Create or Update of the
// post e.Post, mentionWait from now, and queues in tx the job that looks
// up the post's mentions, which sends e as soon as they are found.
func (s sender) holdForLookups(ctx context.Context, tx *sql.Tx, e *OutboxEntry, now time.Time) error {
	e.FanOutAt = now.Add(mentionWait)
	_, err := s.jobs.InsertTx(ctx, tx, ResolveMentionsArgs{Post: e.Post})
	return err
}

// queueActorUpdate queues, through q, in tx, through j, the Update of the
// actor of the blog b, made at now, to its followers: only while the blog
// is on the fediverse, and only when it has a follower, so that a blog no
// one follows gets no actor for it.
func queueActorUpdate(ctx context.Context, tx *sql.Tx, q *storedb.Queries, j Jobs, b blog.ID, now time.Time) error {
	row, err := q.FederationBlogByID(ctx, int64(b))
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("the blog cannot be read from the database: %w", err)
	}
	on, err := federatesIn(ctx, q, row.Visibility, row.State, row.Standing)
	if err != nil || !on {
		return err
	}
	n, err := q.CountFollowersOfBlog(ctx, int64(b))
	if err != nil {
		return fmt.Errorf("a blog's followers cannot be counted in the database: %w", err)
	}
	if n == 0 {
		return nil
	}
	_, err = queueOutbox(ctx, tx, q, j, OutboxEntry{
		Actor: FromBlog{Blog: b}, Kind: OutboxActorUpdate, Recipients: Followers{Blog: b}, Made: now,
	})
	return err
}

// departBlog departs, through q, in tx, at now, the actor of the blog b,
// about to be deleted, if it has one, as depart does.
func departBlog(ctx context.Context, tx *sql.Tx, q *storedb.Queries, j Jobs, b blog.ID, now time.Time) error {
	a, err := q.LocalActorOfBlog(ctx, sql.NullInt64{Int64: int64(b), Valid: true})
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("a blog's actor cannot be read from the database: %w", err)
	}
	return depart(ctx, tx, q, j, departing{actor: a.ID, blog: b, hasKey: a.PublicKey.Valid}, now)
}

// departAccount departs, through q, in tx, at now, the actor of each blog
// of the account user, about to be deleted, as depart does.
func departAccount(ctx context.Context, tx *sql.Tx, q *storedb.Queries, j Jobs, user int64, now time.Time) error {
	actors, err := q.LocalActorsOfUser(ctx, user)
	if err != nil {
		return fmt.Errorf("an account's actors cannot be read from the database: %w", err)
	}
	for _, a := range actors {
		if !a.BlogID.Valid {
			return fmt.Errorf("an actor of a blog of the account has no blog, %s", bug)
		}
		if err := depart(ctx, tx, q, j, departing{actor: a.ID, blog: blog.ID(a.BlogID.Int64), hasKey: a.HasKey == 1},
			now); err != nil {
			return err
		}
	}
	return nil
}

// eraseOrphans deletes, through q, every account of another server that no
// follow, like, boost or mention names, now that the blog or account that
// named some is deleted: by the sweep's own query, with no age, a batch of
// removeBatch at a time. It covers the accounts the deleted rows named and
// those no row named already, as a follower the blog blocked or removed.
func eraseOrphans(ctx context.Context, q *storedb.Queries) error {
	for {
		n, err := q.DeleteUnusedRemoteActors(ctx, storedb.DeleteUnusedRemoteActorsParams{
			UsedBefore: math.MaxInt64, Max: removeBatch,
		})
		if err != nil {
			return fmt.Errorf("the accounts of other servers that no row names cannot be deleted: %w", err)
		}
		if n < removeBatch {
			return nil
		}
	}
}

// eraseOnlyNamedBy deletes, through q, every account of another server
// that the post id, about to be deleted, alone names, by a like, a boost
// or a mention: one no follow, and no reaction to or mention in another
// post, names. It runs after the post's Delete has copied their inboxes,
// and a batch of removeBatch at a time, as eraseOrphans does.
func eraseOnlyNamedBy(ctx context.Context, q *storedb.Queries, id post.ID) error {
	for {
		n, err := q.DeleteRemoteActorsOnlyPostNames(ctx, storedb.DeleteRemoteActorsOnlyPostNamesParams{
			PostID: int64(id), Max: removeBatch,
		})
		if err != nil {
			return fmt.Errorf("the accounts of other servers that only a deleted post names cannot be deleted: %w", err)
		}
		if n < removeBatch {
			return nil
		}
	}
}

// departing is the actor of a blog about to be deleted: its row, its
// blog, and whether it holds a key.
type departing struct {
	actor  int64
	blog   blog.ID
	hasKey bool
}

// depart carries out, through q, in tx, at now, the departure of the
// actor a, before its blog is deleted, while the blog's followers are
// still there:
//   - an actor that never signed is deleted, and leaves nothing;
//   - one whose blog is on the fediverse keeps its address and its key,
//     and its Delete is queued through j to the blog's followers, their
//     inboxes copied now; the key is erased once that is sent. A blog
//     that only a suspension, or its writer being turned off, kept from
//     the fediverse says goodbye too (federation.WouldFederate);
//   - one whose blog never was keeps its address alone, its key erased now,
//     and sends nothing.
//
// Its address answers as gone from then on.
func depart(ctx context.Context, tx *sql.Tx, q *storedb.Queries, j Jobs, a departing, now time.Time) error {
	// No follower is left untold: a server fetches the actor before it
	// follows it, and the key is made when the actor is first served.
	if !a.hasKey {
		if _, err := q.DeleteLocalActor(ctx, a.actor); err != nil {
			return fmt.Errorf("an actor that never signed cannot be deleted from the database: %w", err)
		}
		return nil
	}
	row, err := q.FederationBlogByID(ctx, int64(a.blog))
	if err != nil {
		return fmt.Errorf("the blog cannot be read from the database: %w", err)
	}
	on, err := wouldFederateIn(ctx, q, row.Visibility)
	if err != nil {
		return err
	}
	left := sql.NullInt64{Int64: now.UnixMilli(), Valid: true}
	if !on {
		unsigned := storedb.DepartLocalActorUnsignedParams{DepartedAt: left, ID: a.actor}
		if _, err := q.DepartLocalActorUnsigned(ctx, unsigned); err != nil {
			return fmt.Errorf("a departing actor cannot be saved in the database: %w", err)
		}
		return nil
	}
	if j == nil {
		return fmt.Errorf("a blog on the fediverse was deleted with no Jobs to send its departure, %s", bug)
	}
	if _, err := q.DepartLocalActor(ctx, storedb.DepartLocalActorParams{DepartedAt: left, ID: a.actor}); err != nil {
		return fmt.Errorf("a departing actor cannot be saved in the database: %w", err)
	}
	_, err = queueOutbox(ctx, tx, q, j, OutboxEntry{
		Actor: FromRow{ID: a.actor}, Kind: OutboxActorDelete, Recipients: Followers{Blog: a.blog}, Made: now,
	})
	return err
}
