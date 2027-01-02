// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/pisati-platform/pisati/internal/activitypub"
	"github.com/pisati-platform/pisati/internal/activitypub/webfinger"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/apdoc"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/federation"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// NodeInfoCache is how long a NodeInfo document is kept before it is
// worked out again.
const NodeInfoCache = 30 * time.Minute

// GoneError is an address of an actor that has departed. It is not an Error:
// the sealed set has no empty 410 to answer it with, so the route that
// serves the address answers it itself.
type GoneError struct{}

// Error says the actor departed, naming none of it.
func (*GoneError) Error() string { return "the actor has departed" }

// ErrNothingToSend is an activity whose body cannot be built any more,
// because what it is about is no longer there to send: a post that is not
// public, or no longer at the object number the row names, a blog that
// does not federate, or an actor that departed. The fan-out drops the
// activity.
var ErrNothingToSend = errors.New("the activity has nothing to send any more")

// errAbsent is a post or a blog that is not there to serve, inside
// FedDocs: each public method answers it as its caller must.
var errAbsent = errors.New("what the document is about is not there")

// OutboxKind is the kind of an outbox row, as the schema spells it.
type OutboxKind string

// The kinds of outbox row.
const (
	OutboxCreate      OutboxKind = "create"
	OutboxUpdate      OutboxKind = "update"
	OutboxDelete      OutboxKind = "delete"
	OutboxAccept      OutboxKind = "accept"
	OutboxReject      OutboxKind = "reject"
	OutboxQuoteReject OutboxKind = "quote-reject"
	OutboxActorUpdate OutboxKind = "actor-update"
	OutboxActorDelete OutboxKind = "actor-delete"
)

// FedDocsDeps is what NewFedDocs builds FedDocs from, each required: the
// store; Federation, whose public keys and settings the documents hold;
// Reading, which gives a blog's and a post's texts as readers see them;
// Base and Mode, the site's address and mode; Clock; Version, the
// software's version, which NodeInfo names; and ReadTheRest, the text of
// the link to the rest of an excerpt, which cmd/pisati gives from msg.
type FedDocsDeps struct {
	Store       *store.Store
	Federation  *Federation
	Reading     *Reading
	Base        config.BaseURL
	Mode        site.Mode
	Clock       func() time.Time
	Version     string
	ReadTheRest string
}

// FedDocs builds the documents Pisati serves and sends: actors, posts,
// collections, WebFinger, NodeInfo and the bodies of the activities that
// wait in the outbox. Every method that serves a document answers a
// blog that is hidden, missing, private, disabled or not on the
// fediverse, and every address while federation is off, with the same
// *NotFoundError, by the same path: one read of the blog, then the same
// answer. It is safe for concurrent use.
type FedDocs struct {
	store       *store.Store
	fed         *Federation
	reading     *Reading
	base        config.BaseURL
	mode        site.Mode
	clock       func() time.Time
	version     string
	readTheRest string

	nodeMu   sync.Mutex
	nodeAt   time.Time
	nodeBody []byte
	// nodeUsage is the usage switch nodeBody was worked out under.
	nodeUsage site.Switch
}

// NewFedDocs returns the FedDocs d describes, or an error naming each of
// d's fields that is missing.
func NewFedDocs(d FedDocsDeps) (*FedDocs, error) {
	var errs []error
	if d.Store.DB() == nil {
		errs = append(errs, errors.New("app.NewFedDocs was given a store that store.Open did not return, "+bug))
	}
	if err := d.Federation.Made(); err != nil {
		errs = append(errs, fmt.Errorf("app.NewFedDocs was given no Federation: %w", err))
	}
	if err := d.Reading.Made(); err != nil {
		errs = append(errs, fmt.Errorf("app.NewFedDocs was given no Reading: %w", err))
	}
	if d.Base == (config.BaseURL{}) {
		errs = append(errs, errors.New("app.NewFedDocs was given no base URL, "+bug))
	}
	if err := modeKnown(d.Mode); err != nil {
		errs = append(errs, fmt.Errorf("app.NewFedDocs: %w", err))
	}
	if d.Clock == nil {
		errs = append(errs, errors.New("app.NewFedDocs was given no clock, "+bug))
	}
	if d.Version == "" {
		errs = append(errs, errors.New("app.NewFedDocs was given no version, "+bug))
	}
	if d.ReadTheRest == "" {
		errs = append(errs, errors.New("app.NewFedDocs was given no text for the link to read the rest, "+bug))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &FedDocs{
		store: d.Store, fed: d.Federation, reading: d.Reading, base: d.Base, mode: d.Mode, clock: d.Clock,
		version: d.Version, readTheRest: d.ReadTheRest,
	}, nil
}

// Made returns nil for a FedDocs that NewFedDocs made, and an error for
// any other.
func (d *FedDocs) Made() error {
	if d == nil || d.store == nil {
		return errors.New("app.FedDocs was used without app.NewFedDocs, " + bug)
	}
	return nil
}

// addrs returns the site's addresses, or why it has none.
func (d *FedDocs) addrs() (federation.Addresses, error) {
	if d.fed.addrsErr != nil {
		return federation.Addresses{}, fmt.Errorf("the site has no address its actors can be at: %w", d.fed.addrsErr)
	}
	return d.fed.addrs, nil
}

// abs returns a's absolute address on the site.
func (d *FedDocs) abs(a address.Address) string {
	return d.base.String() + address.Path(d.mode, a)
}

// fedBlog is a blog that is on the fediverse now.
type fedBlog struct {
	ID     blog.ID
	Public account.PublicID
	Name   blog.Name
}

// blogRow is what decides whether a blog is on the fediverse.
type blogRow = storedb.FederationBlogByIDRow

// blogWhere returns the blog find reads, when federation is on and the
// blog is on the fediverse, and *NotFoundError otherwise, whatever the reason:
// the same reads, then the same answer. A departedID that names an actor
// that departed is *GoneError, while federation is on; "" asks for none.
func (d *FedDocs) blogWhere(ctx context.Context, departedID string, find func(*storedb.Queries) (blogRow, error)) (fedBlog, error) {
	if err := d.Made(); err != nil {
		return fedBlog{}, err
	}
	var row blogRow
	var found, on, gone bool
	err := d.store.InReadTx(ctx, func(q *storedb.Queries) error {
		set, err := federationIn(ctx, q)
		if err != nil {
			return err
		}
		own, err := siteSettingsIn(ctx, q)
		if err != nil {
			return err
		}
		row, err = find(q)
		switch {
		case err == nil:
			found = true
		case !errors.Is(err, sql.ErrNoRows):
			return fmt.Errorf("a blog cannot be read from the database: %w", err)
		}
		if found {
			if on, err = federatesBy(set, own, row.Visibility, row.State, row.Standing); err != nil {
				return err
			}
		}
		gone, err = departedWhileFederating(ctx, q, departedID, set)
		return err
	})
	if err != nil {
		return fedBlog{}, err
	}
	if gone {
		return fedBlog{}, &GoneError{}
	}
	if !on {
		return fedBlog{}, &NotFoundError{}
	}
	public, ok := account.ParsePublicID(row.PublicID)
	if !ok {
		return fedBlog{}, errors.New("a blog's public ID in the database is not one this Pisati writes, " + bug)
	}
	name, err := blog.ParseName(row.Name)
	if err != nil {
		return fedBlog{}, fmt.Errorf("a blog's name in the database: %w", err)
	}
	return fedBlog{ID: blog.ID(row.ID), Public: public, Name: name}, nil
}

// departedWhileFederating reports, through q, whether departedID names a
// local actor that departed, while federation is on by set; "" asks for
// none, and is false.
func departedWhileFederating(ctx context.Context, q *storedb.Queries, departedID string, set federation.Settings,
) (bool, error) {
	if departedID == "" {
		return false, nil
	}
	a, err := q.LocalActorByPublicID(ctx, departedID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, fmt.Errorf("an actor cannot be read from the database: %w", err)
	}
	return err == nil && a.DepartedAt.Valid && set.Federation == site.On, nil
}

// byPublicID reads the blog whose public ID is id.
func byPublicID(ctx context.Context, id account.PublicID) func(*storedb.Queries) (blogRow, error) {
	return func(q *storedb.Queries) (blogRow, error) {
		r, err := q.FederationBlogByPublicID(ctx, id.String())
		return blogRow(r), err
	}
}

// blogOf is blogWhere for the blog whose public ID is id.
func (d *FedDocs) blogOf(ctx context.Context, id account.PublicID) (fedBlog, error) {
	return d.blogWhere(ctx, "", byPublicID(ctx, id))
}

// actorOf is blogOf, and *GoneError for an actor that departed.
func (d *FedDocs) actorOf(ctx context.Context, id account.PublicID) (fedBlog, error) {
	return d.blogWhere(ctx, id.String(), byPublicID(ctx, id))
}

// federating returns the settings when federation is on, and *NotFoundError
// when it is off.
func (d *FedDocs) federating(ctx context.Context) (federation.Settings, error) {
	if err := d.Made(); err != nil {
		return federation.Settings{}, err
	}
	set, err := d.fed.Settings(ctx)
	if err != nil {
		return federation.Settings{}, err
	}
	if set.Federation != site.On {
		return federation.Settings{}, &NotFoundError{}
	}
	return set, nil
}

// absent reports whether err says a blog or a post is not there to
// serve, in any of the ways a reader's frame says it.
func absent(err error) bool {
	if errors.Is(err, errAbsent) || errors.Is(err, ErrSignInNeeded) {
		return true
	}
	if _, ok := errors.AsType[*NotFoundError](err); ok {
		return true
	}
	_, locked := errors.AsType[*LockedError](err)
	return locked
}

// servedAs returns err as a served document answers it: an absent blog
// or post is *NotFoundError.
func servedAs(err error) error {
	if absent(err) {
		return &NotFoundError{}
	}
	return err
}

// SiteActor returns the site's own actor, which is served with no
// signature. It is *NotFoundError while federation is off.
func (d *FedDocs) SiteActor(ctx context.Context) ([]byte, error) {
	if _, err := d.federating(ctx); err != nil {
		return nil, err
	}
	addrs, err := d.addrs()
	if err != nil {
		return nil, err
	}
	key, err := d.fed.SitePublicKey(ctx)
	if err != nil {
		return nil, err
	}
	actor, err := apdoc.SiteActor(addrs, d.base.Hostname(), key.PEM)
	if err != nil {
		return nil, fmt.Errorf("the site's actor cannot be built: %w", err)
	}
	return activitypub.Encode(&actor)
}

// BlogActor returns the actor of the blog b. It is *NotFoundError for any blog
// that is not on the fediverse, and *GoneError for one that departed.
func (d *FedDocs) BlogActor(ctx context.Context, b account.PublicID) ([]byte, error) {
	fb, err := d.actorOf(ctx, b)
	if err != nil {
		return nil, err
	}
	actor, err := d.blogActor(ctx, fb)
	if err != nil {
		return nil, servedAs(err)
	}
	return activitypub.Encode(&actor)
}

// blogActor builds the actor of fb.
func (d *FedDocs) blogActor(ctx context.Context, fb fedBlog) (activitypub.Actor, error) {
	addrs, err := d.addrs()
	if err != nil {
		return activitypub.Actor{}, err
	}
	key, err := d.fed.BlogPublicKey(ctx, fb.ID)
	if errors.Is(err, ErrNotOnFediverse) {
		return activitypub.Actor{}, errAbsent
	}
	if err != nil {
		return activitypub.Actor{}, err
	}
	limit, cancel := context.WithTimeout(ctx, StaleRenderLimit)
	defer cancel()
	fr, err := d.reading.frameOf(ctx, limit, asStranger(), fb.Name, nil)
	if err != nil {
		return activitypub.Actor{}, err
	}
	bp := fr.Blog
	desc, err := apdoc.Content(bp.Description.String())
	if err != nil {
		return activitypub.Actor{}, fmt.Errorf("a blog's description cannot be made fit for other servers: %w", err)
	}
	verification, _ := bp.Blog.Settings.Verification.URL()
	made := millisUTC(fr.rb.row.Blog.CreatedAt)
	actor, err := apdoc.BlogActor(apdoc.BlogActorInput{
		Addresses: addrs, Blog: fb.Public, Name: fb.Name.String(), Title: bp.Blog.Settings.Title.String(),
		DescriptionHTML: desc, Home: d.abs(address.BlogHome{Blog: fb.Name}), Verification: verification,
		Host: d.base.Hostname(), KeyPEM: key.PEM, Published: made,
	})
	if err != nil {
		return activitypub.Actor{}, fmt.Errorf("a blog's actor cannot be built: %w", err)
	}
	return actor, nil
}

// collection serves the collection of the blog b that at names, with n
// items, which read counts.
func (d *FedDocs) collection(ctx context.Context, b account.PublicID, at func(federation.Addresses, account.PublicID) string,
	count func(context.Context, *storedb.Queries, blog.ID) (int64, error),
) ([]byte, error) {
	fb, err := d.actorOf(ctx, b)
	if err != nil {
		return nil, err
	}
	addrs, err := d.addrs()
	if err != nil {
		return nil, err
	}
	n, err := count(ctx, d.store.Queries(), fb.ID)
	if err != nil {
		return nil, err
	}
	c, err := apdoc.Collection(at(addrs, fb.Public), int(n))
	if err != nil {
		return nil, fmt.Errorf("a collection cannot be built: %w", err)
	}
	return activitypub.Encode(&c)
}

// Outbox returns the outbox of the blog b: the number of its published
// posts, never a list of them.
func (d *FedDocs) Outbox(ctx context.Context, b account.PublicID) ([]byte, error) {
	return d.collection(ctx, b, federation.Addresses.Outbox,
		func(ctx context.Context, q *storedb.Queries, id blog.ID) (int64, error) {
			n, err := q.CountPublicPostsOfBlog(ctx, int64(id))
			if err != nil {
				return 0, fmt.Errorf("a blog's posts cannot be counted: %w", err)
			}
			return n, nil
		})
}

// Followers returns the followers of the blog b: their number, never a
// list of them.
func (d *FedDocs) Followers(ctx context.Context, b account.PublicID) ([]byte, error) {
	return d.collection(ctx, b, federation.Addresses.Followers,
		func(ctx context.Context, q *storedb.Queries, id blog.ID) (int64, error) {
			n, err := q.CountFollowersOfBlog(ctx, int64(id))
			if err != nil {
				return 0, fmt.Errorf("a blog's followers cannot be counted: %w", err)
			}
			return n, nil
		})
}

// Following returns the accounts the blog b follows, which is none.
func (d *FedDocs) Following(ctx context.Context, b account.PublicID) ([]byte, error) {
	return d.collection(ctx, b, federation.Addresses.Following,
		func(context.Context, *storedb.Queries, blog.ID) (int64, error) { return 0, nil })
}

// BlogPage returns the address of the page of the blog b, and true, when
// the blog is on the fediverse; a browser that asked for its actor is
// sent there. A blog that is not gets no page, and no error; one whose
// actor departed is *GoneError, as every address of its actor answers.
func (d *FedDocs) BlogPage(ctx context.Context, b account.PublicID) (string, bool, error) {
	fb, err := d.actorOf(ctx, b)
	if _, missing := errors.AsType[*NotFoundError](err); missing {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return d.abs(address.BlogHome{Blog: fb.Name}), true, nil
}

// mentionsAddressed returns, by actor address, whether each remote account
// of mentions may be named in the post, read through q: the blog did not
// block it, and the site's lists admit its server.
func mentionsAddressed(ctx context.Context, q *storedb.Queries, mentions []storedb.PostMentionTargetsRow) (map[string]bool,
	error,
) {
	out := map[string]bool{}
	if !slices.ContainsFunc(mentions, func(m storedb.PostMentionTargetsRow) bool { return m.ActorIri.Valid }) {
		return out, nil
	}
	set, err := federationIn(ctx, q)
	if err != nil {
		return nil, err
	}
	blocked, err := domainsOf(ctx, q, listBlock)
	if err != nil {
		return nil, err
	}
	allowed, err := domainsOf(ctx, q, listAllow)
	if err != nil {
		return nil, err
	}
	lists := federation.NewLists(blocked, allowed)
	for _, m := range mentions {
		if m.ActorIri.Valid {
			out[m.ActorIri.String] = m.ActorBlocked == 0 && lists.Admit(m.ActorHost.String, set.Mode) == federation.Admitted
		}
	}
	return out, nil
}

// postFacts is what decides whether a post is the object an address
// names.
type postFacts struct {
	ID, BlogID, Number int64
	BlogPublic         string
	Kind, State        string
	Published          sql.NullInt64
}

// publicObject is a post's current object, as other servers get it, and
// where its page is.
type publicObject struct {
	obj  activitypub.Object
	page string
}

// postObject reads, through the reader's frame of the blog fb, the post
// read finds, and returns its object, when it is a published post, not a
// page, of that blog, at the object number number. It returns errAbsent
// for any other.
func (d *FedDocs) postObject(ctx context.Context, fb fedBlog, number int64, read func(*storedb.Queries) (postFacts, error),
) (publicObject, error) {
	addrs, err := d.addrs()
	if err != nil {
		return publicObject{}, err
	}
	limit, cancel := context.WithTimeout(ctx, StaleRenderLimit)
	defer cancel()
	got := postObjectFound{onFediverse: map[string]bool{}}
	fr, err := d.reading.frameOf(ctx, limit, asStranger(), fb.Name, func(q *storedb.Queries, f readerFrame) error {
		return d.postObjectFind(ctx, q, f, fb, number, read, &got)
	})
	if err != nil {
		return publicObject{}, err
	}
	posts, err := d.reading.shown(ctx, limit, &fr, []postRead{got.shown})
	if err != nil {
		return publicObject{}, err
	}
	p := posts[0]
	link := d.abs(address.Post{Blog: fb.Name, Slug: p.Slug})
	content, err := feedContent(p, fr.Blog, link, d.readTheRest)
	if err != nil {
		return publicObject{}, err
	}
	num, ok := federation.ParseObjectNumber(got.facts.Number)
	if !ok {
		return publicObject{}, errors.New("a post's object number in the database is below 1, " + bug)
	}
	in := apdoc.PostInput{
		Addresses: addrs, Blog: fb.Public, Post: p.ID, Number: num, Title: p.Title, Summary: p.Summary,
		ContentHTML: content, URL: link, Lang: p.Lang, Published: p.FirstPublic, Updated: p.Changed,
	}
	if got.facts.Published.Valid {
		in.Published = millisUTC(got.facts.Published.Int64)
	}
	in.Tags = d.postObjectTags(fb.Name, p.Render.Tags)
	if in.Mentions, err = postObjectMentionLinks(addrs, got); err != nil {
		return publicObject{}, err
	}
	obj, err := apdoc.Post(in)
	if err != nil {
		return publicObject{}, fmt.Errorf("a post's object cannot be built: %w", err)
	}
	return publicObject{obj: obj, page: link}, nil
}

// postObjectFound is what postObject reads of a post in the reader's
// frame: its facts, the post as shown, the mentions its text still holds,
// and of those, by the public ID of each blog mentioned, whether that blog
// is on the fediverse now, and by the actor address of each remote
// account mentioned, whether the post may name it: not when the blog
// blocked it, or its server is not admitted, as its server would then
// show it the post on the strength of the mention alone.
type postObjectFound struct {
	facts       postFacts
	shown       postRead
	mentions    []storedb.PostMentionTargetsRow
	onFediverse map[string]bool
	addressed   map[string]bool
}

// postObjectFind reads, through q in the reader's frame f of the blog fb,
// the post read finds into got, for postObject; errAbsent unless it is a
// published post, not a page, of that blog, at the object number number.
func (d *FedDocs) postObjectFind(ctx context.Context, q *storedb.Queries, f readerFrame, fb fedBlog, number int64,
	read func(*storedb.Queries) (postFacts, error), got *postObjectFound,
) error {
	var err error
	if got.facts, err = read(q); errors.Is(err, sql.ErrNoRows) {
		return errAbsent
	} else if err != nil {
		return fmt.Errorf("a post cannot be read from the database: %w", err)
	}
	if !postObjectServed(got.facts, f, fb, number) {
		return errAbsent
	}
	if got.shown, err = onePost(q.PublicPostByID(ctx, got.facts.ID)); err != nil {
		return err
	}
	return d.postObjectMentions(ctx, q, got)
}

// postObjectServed reports whether the post of facts is a published post,
// not a page, of the blog fb, read in its frame f, at the object number
// number.
func postObjectServed(facts postFacts, f readerFrame, fb fedBlog, number int64) bool {
	return facts.BlogID == f.rb.row.Blog.ID && facts.BlogPublic == fb.Public.String() &&
		facts.Kind == post.KindPost.String() && facts.State == post.StateName(post.Published{}) &&
		facts.Number == number
}

// postObjectMentions reads, through q, the mentions of the post got found
// that its text still holds, and whether each may be named, into got,
// whose onFediverse map postObject made.
func (d *FedDocs) postObjectMentions(ctx context.Context, q *storedb.Queries, got *postObjectFound) error {
	stored, err := q.PostMentionTargets(ctx, got.facts.ID)
	if err != nil {
		return fmt.Errorf("a post's mentions cannot be read from the database: %w", err)
	}
	// Of the mentions found, those the post's text still holds: an
	// edit may have taken one out since.
	now, err := publicMentions(ctx, q, d.reading.renderer.core, got.shown.RevisionID)
	if err != nil {
		return err
	}
	held := mentionsHeld(now)
	for _, m := range stored {
		if held[strings.ToLower(m.Written)] {
			got.mentions = append(got.mentions, m)
		}
	}
	if got.addressed, err = mentionsAddressed(ctx, q, got.mentions); err != nil {
		return err
	}
	for _, m := range got.mentions {
		if !m.BlogPublicID.Valid {
			continue
		}
		if got.onFediverse[m.BlogPublicID.String], err = federatesIn(ctx, q, m.BlogVisibility.String, m.BlogState.String,
			m.BlogStanding.String); err != nil {
			return err
		}
	}
	return nil
}

// postObjectTags returns the links of the tags of a post of the blog
// named blogName, those that are tags an address can name.
func (d *FedDocs) postObjectTags(blogName blog.Name, tags []string) []apdoc.TagLink {
	var links []apdoc.TagLink
	for _, t := range tags {
		key, ok := address.ParseTagKey(render.TagKey(t))
		if !ok {
			continue
		}
		links = append(links, apdoc.TagLink{Name: t, Href: d.abs(address.Tag{Blog: blogName, Tag: key})})
	}
	return links
}

// postObjectMentionLinks returns the links of the mentions got found that
// the post may name: a remote account addressed, or a blog of this site
// on the fediverse, its actor at addrs.
func postObjectMentionLinks(addrs federation.Addresses, got postObjectFound) ([]apdoc.MentionLink, error) {
	var links []apdoc.MentionLink
	for _, m := range got.mentions {
		switch {
		case m.ActorIri.Valid && got.addressed[m.ActorIri.String]:
			links = append(links, apdoc.MentionLink{Handle: m.Written, Actor: m.ActorIri.String})
		case m.BlogPublicID.Valid && got.onFediverse[m.BlogPublicID.String]:
			id, ok := account.ParsePublicID(m.BlogPublicID.String)
			if !ok {
				return nil, errors.New("a mentioned blog's public ID in the database is not one this Pisati writes, " + bug)
			}
			links = append(links, apdoc.MentionLink{Handle: m.Written, Actor: addrs.Actor(id)})
		}
	}
	return links, nil
}

// objectOf returns the object ref names, or *NotFoundError.
func (d *FedDocs) objectOf(ctx context.Context, ref federation.ObjectRef) (publicObject, error) {
	fb, err := d.blogOf(ctx, ref.Blog)
	if err != nil {
		return publicObject{}, err
	}
	o, err := d.postObject(ctx, fb, ref.Number.Int64(), func(q *storedb.Queries) (postFacts, error) {
		r, err := q.PostByPublicID(ctx, ref.Post.String())
		return postFacts{
			ID: r.ID, BlogID: r.BlogID, Number: r.ObjectNumber, BlogPublic: r.BlogPublicID, Kind: r.Kind, State: r.State,
			Published: r.ObjectPublishedAt,
		}, err
	})
	if err != nil {
		return publicObject{}, servedAs(err)
	}
	return o, nil
}

// Object returns the object of a post at the address ref names. It is
// *NotFoundError unless the post is a published post, not a page, whose
// current object number is ref's, in a blog that is on the fediverse.
func (d *FedDocs) Object(ctx context.Context, ref federation.ObjectRef) ([]byte, error) {
	o, err := d.objectOf(ctx, ref)
	if err != nil {
		return nil, err
	}
	return activitypub.Encode(&o.obj)
}

// PostPage returns the address of the page of the post ref names, and
// true, when its object is served; a browser that asked for the object is
// sent there. Any other gets no page, and no error.
func (d *FedDocs) PostPage(ctx context.Context, ref federation.ObjectRef) (string, bool, error) {
	o, err := d.objectOf(ctx, ref)
	if _, missing := errors.AsType[*NotFoundError](err); missing {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return o.page, true, nil
}

// WebFinger answers the lookup of r: the blog named by its handle, its
// page or its actor, and the site by its own handle or its actor. It is
// *NotFoundError for any other, and for a blog that is not on the fediverse.
// An address of the site that no actor can be at is the server's fault
// while federation is on.
func (d *FedDocs) WebFinger(ctx context.Context, r webfinger.Resource) ([]byte, error) {
	if err := d.Made(); err != nil {
		return nil, err
	}
	addrs, err := d.addrs()
	if err != nil {
		if _, off := d.federating(ctx); off != nil {
			return nil, off
		}
		return nil, err
	}
	host := d.base.Hostname()
	var find func(*storedb.Queries) (blogRow, error)
	isSite := false
	none := func(*storedb.Queries) (blogRow, error) { return blogRow{}, sql.ErrNoRows }
	switch r := r.(type) {
	case webfinger.Account:
		switch {
		case r.Handle.Host() != host:
			find = none
		case r.Handle.User() == host:
			isSite = true
		default:
			name, err := blog.ParseName(r.Handle.User())
			if err != nil {
				find = none
			} else {
				find = func(q *storedb.Queries) (blogRow, error) {
					row, err := q.FederationBlogByName(ctx, name.String())
					return blogRow(row), err
				}
			}
		}
	case webfinger.Address:
		isSite, find, err = d.addressTarget(ctx, addrs, r)
		if err != nil {
			return nil, err
		}
	default:
		return nil, errors.New("a WebFinger resource is neither of its two kinds, " + bug)
	}
	var jrd webfinger.JRD
	if isSite {
		if _, err := d.federating(ctx); err != nil {
			return nil, err
		}
		jrd = webfinger.JRD{
			Subject: "acct:" + host + "@" + host,
			Links:   []webfinger.Link{{Rel: webfinger.RelSelf, Type: activitypub.ContentType, Href: addrs.SiteActor()}},
		}
	} else {
		fb, err := d.blogWhere(ctx, "", find)
		if err != nil {
			return nil, err
		}
		actor, page := addrs.Actor(fb.Public), d.abs(address.BlogHome{Blog: fb.Name})
		jrd = webfinger.JRD{
			Subject: "acct:" + fb.Name.String() + "@" + host,
			Aliases: []string{page, actor},
			Links: []webfinger.Link{
				{Rel: webfinger.RelSelf, Type: activitypub.ContentType, Href: actor},
				{Rel: webfinger.RelProfile, Type: "text/html", Href: page},
			},
		}
	}
	return webfinger.Encode(jrd)
}

// addressTarget says what an address resource names: the site's actor, or
// the way to read the blog it names, which is none that reads for an
// address that names no blog.
func (d *FedDocs) addressTarget(ctx context.Context, addrs federation.Addresses, r webfinger.Address) (bool, func(*storedb.Queries) (blogRow, error), error) {
	none := func(*storedb.Queries) (blogRow, error) { return blogRow{}, sql.ErrNoRows }
	u := r.URL
	whole := u.String()
	if u.Scheme+"://"+u.Host != d.base.String() || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return false, none, nil
	}
	if addrs.IsSiteActor(whole) {
		return true, nil, nil
	}
	if id, ok := addrs.ParseActor(whole); ok {
		return false, byPublicID(ctx, id), nil
	}
	var own blog.Name
	if d.mode == site.ModeSingle {
		var found bool
		var err error
		if own, found, err = d.addressOwnersBlog(ctx); err != nil {
			return false, nil, err
		} else if !found {
			return false, none, nil
		}
	}
	a, ok := address.Parse(d.mode, own, u.EscapedPath())
	if !ok {
		return false, none, nil
	}
	name := addressBlogNamed(a, own)
	if name == (blog.Name{}) {
		return false, none, nil
	}
	return false, func(q *storedb.Queries) (blogRow, error) {
		row, err := q.FederationBlogByName(ctx, name.String())
		return blogRow(row), err
	}, nil
}

// addressOwnersBlog returns the name of the site owner's blog, which a
// site in single mode serves at its root, and false while there is none.
func (d *FedDocs) addressOwnersBlog(ctx context.Context) (blog.Name, bool, error) {
	raw, err := d.store.Queries().OwnersBlog(ctx)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return blog.Name{}, false, nil
	case err != nil:
		return blog.Name{}, false, fmt.Errorf("the owner's blog cannot be read from the database: %w", err)
	}
	own, err := blog.ParseName(raw)
	if err != nil {
		return blog.Name{}, false, fmt.Errorf("the owner's blog in the database: %w", err)
	}
	return own, true, nil
}

// addressBlogNamed returns the blog whose actor the address a names, read
// through a redirect: the blog whose first page it is, or own for the
// root; and the zero Name for any other.
func addressBlogNamed(a address.Address, own blog.Name) blog.Name {
	if red, ok := a.(address.Redirect); ok {
		a = red.To
	}
	if home, ok := a.(address.BlogHome); ok && home.Page == (address.PageNumber{}) {
		return home.Blog
	} else if _, root := a.(address.Root); root {
		return own
	}
	return blog.Name{}
}

// actorAddress returns the address of the local actor row, the site's or
// a blog's.
func (d *FedDocs) actorAddress(row storedb.LocalActor) (string, error) {
	addrs, err := d.addrs()
	if err != nil {
		return "", err
	}
	if row.PublicID == siteActorID {
		return addrs.SiteActor(), nil
	}
	id, ok := account.ParsePublicID(row.PublicID)
	if !ok {
		return "", errors.New("a local actor's public ID in the database is not one this Pisati writes, " + bug)
	}
	return addrs.Actor(id), nil
}

// Body builds the body of the activity the outbox row holds, as of at,
// for the fan-out, from what the row names alone:
//   - a create and an update, from the post and the object number;
//   - a delete, from the actor and the object's address, so that it is
//     built after the post is gone or has moved to another blog;
//   - an accept and a reject, from the follow and the account that
//     followed, which the follow embeds;
//   - an actor's update and deletion, from the actor's row, which may
//     have departed.
//
// It returns ErrNothingToSend for a create or an update whose post is not
// public at the row's number, and for an update of an actor that departed
// or whose blog is not on the fediverse any more.
func (d *FedDocs) Body(ctx context.Context, row storedb.Outbox, at time.Time) ([]byte, error) {
	if err := d.Made(); err != nil {
		return nil, err
	}
	actor, err := d.store.Queries().LocalActorByID(ctx, row.ActorID)
	if err != nil {
		return nil, fmt.Errorf("an outbox row's actor cannot be read from the database: %w", err)
	}
	from, err := d.actorAddress(actor)
	if err != nil {
		return nil, err
	}
	var act activitypub.Activity
	switch OutboxKind(row.Kind) {
	case OutboxCreate, OutboxUpdate:
		act, err = d.postActivity(ctx, row, at)
	case OutboxDelete:
		act, err = d.deleteActivity(row, from)
	case OutboxAccept, OutboxReject:
		act, err = d.answer(row, from)
	case OutboxQuoteReject:
		act, err = d.quoteReject(row, from)
	case OutboxActorUpdate:
		act, err = d.actorUpdate(ctx, actor, at)
	case OutboxActorDelete:
		if act, err = apdoc.ActorDelete(from); err != nil {
			err = fmt.Errorf("an actor's deletion cannot be built: %w", err)
		}
	default:
		return nil, errors.New("an outbox row's kind is none of the kinds, " + bug)
	}
	if err != nil {
		return nil, err
	}
	return activitypub.Encode(&act)
}

// deleteActivity builds the Delete the outbox row holds, from its actor's
// address from and the object's address, so that it is built after the
// post is gone or has moved to another blog.
func (d *FedDocs) deleteActivity(row storedb.Outbox, from string) (activitypub.Activity, error) {
	if row.PostID.Valid || !row.ObjectIri.Valid {
		return activitypub.Activity{}, errors.New("a delete in the outbox names a post or no object, " + bug)
	}
	addrs, err := d.addrs()
	if err != nil {
		return activitypub.Activity{}, err
	}
	ref, ok := addrs.ParseObject(row.ObjectIri.String)
	if !ok || addrs.Actor(ref.Blog) != from {
		return activitypub.Activity{}, errors.New("a delete in the outbox names an object that is not one of its actor's, " + bug)
	}
	act, err := apdoc.Delete(from, row.ObjectIri.String)
	if err != nil {
		return activitypub.Activity{}, fmt.Errorf("a delete cannot be built: %w", err)
	}
	return act, nil
}

// postActivity builds the Create or the Update of the post a row names.
func (d *FedDocs) postActivity(ctx context.Context, row storedb.Outbox, at time.Time) (activitypub.Activity, error) {
	if !row.PostID.Valid || !row.Number.Valid {
		return activitypub.Activity{}, errors.New("a create or an update in the outbox names no post or number, " + bug)
	}
	q := d.store.Queries()
	p, err := q.PostObject(ctx, row.PostID.Int64)
	if errors.Is(err, sql.ErrNoRows) {
		return activitypub.Activity{}, ErrNothingToSend
	}
	if err != nil {
		return activitypub.Activity{}, fmt.Errorf("a post cannot be read from the database: %w", err)
	}
	fb, err := d.blogWhere(ctx, "", func(q *storedb.Queries) (blogRow, error) {
		r, err := q.FederationBlogByID(ctx, p.BlogID)
		return r, err
	})
	if _, missing := errors.AsType[*NotFoundError](err); missing {
		return activitypub.Activity{}, ErrNothingToSend
	}
	if err != nil {
		return activitypub.Activity{}, err
	}
	// The facts are read again in the transaction its text is read in: the
	// post may have changed since, or moved to another blog.
	o, err := d.postObject(ctx, fb, row.Number.Int64, func(q *storedb.Queries) (postFacts, error) {
		p, err := q.PostObject(ctx, row.PostID.Int64)
		return postFacts{
			ID: p.ID, BlogID: p.BlogID, Number: p.ObjectNumber, BlogPublic: p.BlogPublicID, Kind: p.Kind, State: p.State,
			Published: p.ObjectPublishedAt,
		}, err
	})
	if absent(err) {
		return activitypub.Activity{}, ErrNothingToSend
	}
	if err != nil {
		return activitypub.Activity{}, err
	}
	var act activitypub.Activity
	if OutboxKind(row.Kind) == OutboxCreate {
		act, err = apdoc.Create(o.obj)
	} else {
		act, err = apdoc.Update(o.obj, at)
	}
	if err != nil {
		return activitypub.Activity{}, fmt.Errorf("a post's activity cannot be built: %w", err)
	}
	return act, nil
}

// answer builds the Accept or the Reject of the follow a row names.
func (d *FedDocs) answer(row storedb.Outbox, from string) (activitypub.Activity, error) {
	if !row.FollowIri.Valid || !row.FollowerIri.Valid {
		return activitypub.Activity{}, errors.New("an accept or a reject in the outbox names no follow or follower, " + bug)
	}
	var p struct{ err error }
	parse := func(s string) activitypub.IRI {
		i, err := activitypub.ParseIRI(s)
		if err != nil && p.err == nil {
			p.err = fmt.Errorf("a follow's address cannot be read back: %w", err)
		}
		return i
	}
	follow := activitypub.Activity{
		ID: parse(row.FollowIri.String), Type: activitypub.Follow, Actor: parse(row.FollowerIri.String),
		Object: activitypub.Link{IRI: parse(from)},
	}
	if p.err != nil {
		return activitypub.Activity{}, p.err
	}
	build := apdoc.Accept
	if OutboxKind(row.Kind) == OutboxReject {
		build = apdoc.Reject
	}
	act, err := build(from, follow)
	if err != nil {
		return activitypub.Activity{}, fmt.Errorf("an answer to a follow cannot be built: %w", err)
	}
	return act, nil
}

// quoteReject builds the Reject of the quote request a row names: its ID
// in follow_iri, its account in follower_iri, and the quoted object in
// object_iri.
func (d *FedDocs) quoteReject(row storedb.Outbox, from string) (activitypub.Activity, error) {
	if !row.FollowIri.Valid || !row.FollowerIri.Valid || !row.ObjectIri.Valid {
		return activitypub.Activity{}, errors.New("a quote's reject in the outbox names no request, account or object, " + bug)
	}
	var errs []error
	parse := func(s string) activitypub.IRI {
		i, err := activitypub.ParseIRI(s)
		if err != nil {
			errs = append(errs, err)
		}
		return i
	}
	request := activitypub.Activity{
		ID: parse(row.FollowIri.String), Type: activitypub.QuoteRequest, Actor: parse(row.FollowerIri.String),
		Object: activitypub.Link{IRI: parse(row.ObjectIri.String)},
	}
	if err := errors.Join(errs...); err != nil {
		return activitypub.Activity{}, fmt.Errorf("a quote request's address cannot be read back: %w", err)
	}
	act, err := apdoc.RejectQuote(from, request)
	if err != nil {
		return activitypub.Activity{}, fmt.Errorf("the reject of a quote request cannot be built: %w", err)
	}
	return act, nil
}

// actorUpdate builds the Update of the blog actor row, as of at.
func (d *FedDocs) actorUpdate(ctx context.Context, row storedb.LocalActor, at time.Time) (activitypub.Activity, error) {
	if !row.BlogID.Valid || row.DepartedAt.Valid {
		return activitypub.Activity{}, ErrNothingToSend
	}
	fb, err := d.blogWhere(ctx, "", func(q *storedb.Queries) (blogRow, error) {
		r, err := q.FederationBlogByID(ctx, row.BlogID.Int64)
		return r, err
	})
	if _, missing := errors.AsType[*NotFoundError](err); missing {
		return activitypub.Activity{}, ErrNothingToSend
	}
	if err != nil {
		return activitypub.Activity{}, err
	}
	actor, err := d.blogActor(ctx, fb)
	if absent(err) {
		return activitypub.Activity{}, ErrNothingToSend
	}
	if err != nil {
		return activitypub.Activity{}, err
	}
	act, err := apdoc.ActorUpdate(actor, at)
	if err != nil {
		return activitypub.Activity{}, fmt.Errorf("an actor's update cannot be built: %w", err)
	}
	return act, nil
}
