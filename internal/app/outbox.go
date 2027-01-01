// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/federation"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// OutboxActor is the local actor an activity is sent from: a blog's,
// whose row is made, with no key, when it has none yet; the site's own,
// made the same way; or a row that exists, such as a departed blog's,
// which has no blog any more.
//
//sumtype:decl
type OutboxActor interface{ outboxActor() }

// FromBlog is the actor of the blog Blog.
type FromBlog struct{ Blog blog.ID }

// FromSite is the site's own actor.
type FromSite struct{}

// FromRow is the local actor whose row is ID.
type FromRow struct{ ID int64 }

func (FromBlog) outboxActor() {}
func (FromSite) outboxActor() {}
func (FromRow) outboxActor()  {}

// Recipients are whom an activity is sent to, worked out in SQL in the
// transaction that queues it, one inbox for each server that offers a
// shared inbox:
//
//	PostAudience: the followers of the blog, the remote accounts the post
//	  mentions, and those that liked or boosted the object, but any the
//	  blog blocked;
//	Followers: the followers of the blog, as an actor's update or deletion
//	  reaches them;
//	OneInbox: one remote account, as an Accept or a Reject goes to it alone.
//
//sumtype:decl
type Recipients interface{ recipients() }

// PostAudience is everyone an activity about the post Post of the blog
// Blog reaches, at the entry's object number. Of the accounts the post
// mentions, it reaches those whose mention, as written, its case aside,
// is one of Mentions, the mentions the post's text holds now: an account
// an edit no longer mentions is not sent the post again. With
// EveryMention it reaches each account a mention was found for, as a
// Delete does, since each of them may hold a copy.
type PostAudience struct {
	Post         post.ID
	Blog         blog.ID
	Mentions     []string
	EveryMention bool
}

// Followers are the followers of the blog Blog.
type Followers struct{ Blog blog.ID }

// OneInbox is the remote account whose row is Actor.
type OneInbox struct{ Actor int64 }

func (PostAudience) recipients() {}
func (Followers) recipients()    {}
func (OneInbox) recipients()     {}

// OutboxEntry is an activity to send, as queueOutbox stores it:
//   - Actor sends it, and Kind is what it is;
//   - a create and an update name Post and its object's Number; a delete
//     names the object by ObjectIRI alone, so that it outlives the post,
//     and Number, whose likers it reaches; an accept and a reject name
//     FollowIRI, the follow they answer, and FollowerIRI, its account; a
//     quote's reject names FollowIRI, the quote request it answers,
//     FollowerIRI, its account, and ObjectIRI, the object it asked to
//     quote;
//   - Recipients are whom it reaches, as its kind says: a post's
//     audience for a create, an update and a delete; the blog's
//     followers for an actor's update or deletion; one account for an
//     accept, a reject and a quote's reject;
//   - Made is when the change that causes it was made: the time an
//     update's ID carries;
//   - FanOutAt is when its fan-out runs: the zero time for at once; a
//     fan-out held to a time is queued as held, apart from one queued at
//     once, which a held one does not hold back.
type OutboxEntry struct {
	Actor                             OutboxActor
	Kind                              OutboxKind
	Post                              post.ID
	Number                            federation.ObjectNumber
	ObjectIRI, FollowIRI, FollowerIRI string
	Recipients                        Recipients
	Made                              time.Time
	FanOutAt                          time.Time
}

// errBadEntry is an OutboxEntry that breaks its rules, which is a bug in
// the caller.
var errBadEntry = errors.New("an outbox entry breaks its rules, " + bug)

// check returns errBadEntry, with what is wrong, for an entry that breaks
// its rules.
func (e OutboxEntry) check() error {
	var errs []error
	bad := func(what string) { errs = append(errs, fmt.Errorf("%w: %s", errBadEntry, what)) }
	if e.Actor == nil {
		bad("it names no actor")
	}
	if e.Recipients == nil {
		bad("it names no recipients")
	}
	if e.Made.IsZero() {
		bad("it has no time it was made")
	}
	if e.Recipients != nil && recipientsOf(e.Kind) != recipientsKind(e.Recipients) {
		bad("its recipients are not those its kind reaches")
	}
	if what := e.kindBroken(); what != "" {
		bad(what)
	}
	return errors.Join(errs...)
}

// kindBroken returns what is wrong with the fields of an entry for its
// kind, or "" when they keep its kind's rules.
func (e OutboxEntry) kindBroken() string {
	switch e.Kind {
	case OutboxCreate, OutboxUpdate:
		if e.Post <= 0 || e.Number.Int64() == 0 {
			return "a create or an update names no post or no number"
		}
	case OutboxDelete:
		if e.Post != 0 || e.ObjectIRI == "" {
			return "a delete names a post, or no object"
		}
	case OutboxAccept, OutboxReject:
		if e.answersNoFollow() {
			return "an accept or a reject names no follow or no follower"
		}
	case OutboxQuoteReject:
		if e.Post != 0 || e.answersNoFollow() || e.ObjectIRI == "" {
			return "a quote's reject names a post, or no request, account or object"
		}
	case OutboxActorUpdate, OutboxActorDelete:
	default:
		return "its kind is none of the kinds"
	}
	return ""
}

// answersNoFollow reports whether an entry that answers an activity of
// another server names no such activity, or no account that sent it.
func (e OutboxEntry) answersNoFollow() bool {
	return e.FollowIRI == "" || e.FollowerIRI == ""
}

// recipientKind is which variant of Recipients an activity reaches.
type recipientKind int

// The variants of Recipients; noRecipients is an unknown one.
const (
	noRecipients recipientKind = iota
	toPostAudience
	toFollowers
	toOneInbox
)

// recipientsOf returns the variant of Recipients an activity of kind k
// reaches, and noRecipients for a kind that is none.
func recipientsOf(k OutboxKind) recipientKind {
	switch k {
	case OutboxCreate, OutboxUpdate, OutboxDelete:
		return toPostAudience
	case OutboxActorUpdate, OutboxActorDelete:
		return toFollowers
	case OutboxAccept, OutboxReject, OutboxQuoteReject:
		return toOneInbox
	default:
		return noRecipients
	}
}

// recipientsKind returns the variant r is, and noRecipients for one that
// is none of them.
func recipientsKind(r Recipients) recipientKind {
	switch r.(type) {
	case PostAudience:
		return toPostAudience
	case Followers:
		return toFollowers
	case OneInbox:
		return toOneInbox
	default:
		return noRecipients
	}
}

// queueOutbox stores the activity e in tx, the transaction of the change
// that causes it, through q, with the inboxes of its recipients copied as
// they are now, and queues its fan-out through j: at e.FanOutAt, or at
// once. It returns the activity's ID. The actor's row is made, with no
// key, when it is not there yet: the key is made at the first signature,
// outside any write transaction. An entry that breaks its rules is an
// error, and stores nothing.
func queueOutbox(ctx context.Context, tx *sql.Tx, q *storedb.Queries, j Jobs, e OutboxEntry) (int64, error) {
	if err := e.check(); err != nil {
		return 0, err
	}
	actor, err := outboxActorIn(ctx, q, e.Actor, e.Made)
	if err != nil {
		return 0, err
	}
	nullString := func(s string) sql.NullString { return sql.NullString{String: s, Valid: s != ""} }
	params := storedb.InsertOutboxParams{
		ActorID: actor, Kind: string(e.Kind), ObjectIri: nullString(e.ObjectIRI), FollowIri: nullString(e.FollowIRI),
		FollowerIri: nullString(e.FollowerIRI), CreatedAt: e.Made.UnixMilli(),
		Number: sql.NullInt64{Int64: e.Number.Int64(), Valid: e.Number.Int64() != 0},
	}
	if e.Post != 0 {
		params.PostID = sql.NullInt64{Int64: int64(e.Post), Valid: true}
	}
	id, err := q.InsertOutbox(ctx, params)
	if err != nil {
		return 0, fmt.Errorf("an activity cannot be saved in the outbox: %w", err)
	}
	switch r := e.Recipients.(type) {
	case PostAudience:
		mentions := make([]string, 0, len(r.Mentions))
		for _, m := range r.Mentions {
			mentions = append(mentions, strings.ToLower(m))
		}
		held, jerr := json.Marshal(mentions)
		if jerr != nil {
			return 0, fmt.Errorf("the mentions of a post cannot be written as JSON: %w", jerr)
		}
		every := int64(0)
		if r.EveryMention {
			every = 1
		}
		_, err = q.InsertPostRecipients(ctx, storedb.InsertPostRecipientsParams{
			OutboxID: id, BlogID: int64(r.Blog), PostID: int64(r.Post), Number: e.Number.Int64(),
			EveryMention: every, Mentions: string(held),
		})
	case Followers:
		_, err = q.InsertDepartureRecipients(ctx, storedb.InsertDepartureRecipientsParams{OutboxID: id, BlogID: int64(r.Blog)})
	case OneInbox:
		_, err = q.InsertFollowerInbox(ctx, storedb.InsertFollowerInboxParams{OutboxID: id, ActorID: r.Actor})
	default:
		return 0, fmt.Errorf("an outbox entry's recipients are %T, none of the kinds, %s", r, bug)
	}
	if err != nil {
		return 0, fmt.Errorf("the inboxes of an activity cannot be saved in the outbox: %w", err)
	}
	if e.FanOutAt.IsZero() {
		_, err = j.InsertTx(ctx, tx, FederateArgs{Outbox: id})
	} else {
		_, err = j.InsertTxAt(ctx, tx, FederateArgs{Outbox: id, Held: true}, e.FanOutAt)
	}
	if err != nil {
		return 0, err
	}
	return id, nil
}

// outboxActorIn returns the row ID of the actor a names, through q, making
// a blog's or the site's row, with no key, at now when it is not there.
func outboxActorIn(ctx context.Context, q *storedb.Queries, a OutboxActor, now time.Time) (int64, error) {
	var finder actorFinder
	switch a := a.(type) {
	case FromBlog:
		finder = blogActorFinder(a.Blog)
	case FromSite:
		finder = siteActorFinder()
	case FromRow:
		finder = rowActorFinder(a.ID)
	default:
		return 0, fmt.Errorf("an outbox entry's actor is %T, none of the kinds, %s", a, bug)
	}
	row, err := ensureActorRow(ctx, q, finder, now)
	if err != nil {
		return 0, err
	}
	return row.ID, nil
}
