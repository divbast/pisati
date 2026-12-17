// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package federation

import (
	"slices"
	"strings"
	"unicode"

	"golang.org/x/net/html"

	"github.com/divbast/pisati/internal/activitypub"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/admin"
)

// MaxFollowers is the most followers one blog keeps: a follow past it is
// refused, which bounds a publication's recipients.
const MaxFollowers = 50000

// MaxReactions is the most likes, and the most boosts, one object keeps;
// more are not counted.
const MaxReactions = 100000

// ReactionKind is a like or a boost. The zero ReactionKind is none:
// Classify never returns it.
type ReactionKind uint8

// The reactions.
const (
	// Like is an ActivityPub Like.
	Like ReactionKind = iota + 1
	// Boost is an ActivityPub Announce.
	Boost
)

// Intent is what an inbound activity means for this site, worked out from
// the activity alone: whom it is about, or that it is about nothing of
// ours.
//
//sumtype:decl
type Intent interface {
	isIntent()
}

// FollowBlog is a follow of a blog. FollowID is the Follow's ID.
type FollowBlog struct {
	Blog     account.PublicID
	FollowID string
}

// FollowSite is a follow of the site's own actor, which no one may
// follow.
type FollowSite struct {
	FollowID string
}

// Unfollow undoes the follow FollowID. Blog is the followed blog, or the
// zero PublicID when the Undo names the follow by its ID alone.
type Unfollow struct {
	Blog     account.PublicID
	FollowID string
}

// React is a like or a boost of a post's object. ID is the activity's ID.
type React struct {
	Kind   ReactionKind
	Object ObjectRef
	ID     string
}

// Unreact undoes a like or a boost. ID is the undone activity's ID, or ""
// when the Undo gives it none.
type Unreact struct {
	Kind   ReactionKind
	Object ObjectRef
	ID     string
}

// BlockBlog is an account blocking a blog.
type BlockBlog struct {
	Blog account.PublicID
}

// AccountGone is an account deleting itself.
type AccountGone struct{}

// AccountChanged is an account changing itself: its key or its inboxes
// may have changed.
type AccountChanged struct{}

// Report is a report naming Blogs: each blog of this site the report
// names, or names a post of, once, in the report's order. Posts are the
// posts of this site it names, each once, in its order, at most
// admin.MaxReportPosts; the rest are left out. Comment is the comment it
// came with, as plain text: HTML is reduced to its text; line breaks,
// tabs and runs of spaces are one space; control characters, and format
// characters but the zero width joiner and non-joiner, are removed; and
// it is cut to admin.MaxComment characters, never inside one.
type Report struct {
	Blogs   []account.PublicID
	Posts   []ObjectRef
	Comment string
}

// QuoteAsked is a request to quote a post's object. ID is the request's
// ID.
type QuoteAsked struct {
	Object ObjectRef
	ID     string
}

// NotOurs is an activity that is about nothing of this site, or that its
// actor may not send. Why is a fixed reason for the operator's log, never
// text from the activity.
type NotOurs struct {
	Why string
}

func (FollowBlog) isIntent()     {}
func (FollowSite) isIntent()     {}
func (Unfollow) isIntent()       {}
func (React) isIntent()          {}
func (Unreact) isIntent()        {}
func (BlockBlog) isIntent()      {}
func (AccountGone) isIntent()    {}
func (AccountChanged) isIntent() {}
func (Report) isIntent()         {}
func (QuoteAsked) isIntent()     {}
func (NotOurs) isIntent()        {}

// Facts are what the shell reads for the blog, the object and the account
// an Intent names. Its zero value is a blog that does not federate, an
// account that is not known and not blocked, and an object that is not
// public.
type Facts struct {
	// BlogFederates is whether the blog named federates.
	BlogFederates bool
	// Blocked is whether the blog blocked the activity's account.
	Blocked bool
	// Known is whether the site holds the activity's account.
	Known bool
	// PostBlog is the blog the named post belongs to now, read from the
	// post itself, never from the object's address; the zero PublicID
	// when there is no such post. A reaction or a quote request whose
	// address names another blog is dropped, so an address that puts a
	// hidden blog's post under a blog that federates reaches nothing.
	PostBlog account.PublicID
	// Number is the named post's current object number; the zero
	// ObjectNumber when the post is not public.
	Number ObjectNumber
	// Followers is how many followers the blog has.
	Followers int
}

// Decision is what the site does about an inbound activity, in one
// transaction.
//
//sumtype:decl
type Decision interface {
	isDecision()
}

// AddFollower stores the follow FollowID of Blog and sends an Accept.
type AddFollower struct {
	Blog     account.PublicID
	FollowID string
}

// RefuseFollower sends a Reject of the follow FollowID. Blog is the blog
// that refuses, or the zero PublicID for the site's own actor.
type RefuseFollower struct {
	Blog     account.PublicID
	FollowID string
}

// RemoveFollower removes the account's follow of Blog, or, when Blog is
// the zero PublicID, its follow FollowID.
type RemoveFollower struct {
	Blog     account.PublicID
	FollowID string
}

// AddReaction stores the account's like or boost ID of Object.
type AddReaction struct {
	Kind   ReactionKind
	Object ObjectRef
	ID     string
}

// RemoveReaction removes the account's like or boost ID, or, when ID is
// "", its reaction of Kind to Object.
type RemoveReaction struct {
	Kind   ReactionKind
	Object ObjectRef
	ID     string
}

// ForgetAccount removes the account, with its follows, likes and boosts.
type ForgetAccount struct{}

// RefetchAccount marks the account's key and inboxes to be fetched again
// when next needed.
type RefetchAccount struct{}

// StoreReport stores, for each of Blogs, one report from the sending
// server, with those of Posts that are of that blog, and Comment, as far
// as the server's limit on open reports allows. Nothing is sent back.
type StoreReport struct {
	Blogs   []account.PublicID
	Posts   []ObjectRef
	Comment string
}

// RefuseQuote sends a Reject of the quote request ID, from the blog of
// Object.
type RefuseQuote struct {
	Object ObjectRef
	ID     string
}

// Drop does nothing. Why is a fixed reason for the operator's log, never
// text from the activity.
type Drop struct {
	Why string
}

func (AddFollower) isDecision()    {}
func (RefuseFollower) isDecision() {}
func (RemoveFollower) isDecision() {}
func (AddReaction) isDecision()    {}
func (RemoveReaction) isDecision() {}
func (ForgetAccount) isDecision()  {}
func (RefetchAccount) isDecision() {}
func (StoreReport) isDecision()    {}
func (RefuseQuote) isDecision()    {}
func (Drop) isDecision()           {}

// The reasons an activity is not ours, or is dropped. Each is fixed text:
// none holds anything from the activity.
const (
	whyOrigin       = "the activity's id is not on its actor's origin"
	whyOwnOrigin    = "the activity's actor is on this site's origin"
	whyType         = "the activity's type is not one acted on"
	whyObject       = "the activity's object is not one of this site's"
	whyNotSelf      = "the account may delete or update only itself"
	whyEmbedded     = "the undone activity is not the actor's own"
	whyUndone       = "the undone activity is not one acted on"
	whyReport       = "the report names no blog of this site"
	whyHidden       = "the blog does not federate"
	whyOldNumber    = "the object is not the post's current one"
	whyBlocked      = "the blog blocked the account"
	whyOtherBlog    = "the object's address names a blog the post is not in"
	whyUnknown      = "the account is not one this site holds"
	whyUnknownInput = "the intent is none of the known ones"
)

// Classify returns what the activity a, verified to come from its actor,
// means for the site at addrs. It holds FEP-fe34's origin rules: an
// activity whose id is not on its actor's origin, a Delete or an Update
// whose object is not the actor itself, and an undone activity whose
// actor is not the activity's actor or whose id is on another origin are
// NotOurs, as is anything that names no blog or post of the site, or
// whose type the site does not act on.
func Classify(a activitypub.Activity, addrs Addresses) Intent {
	if !a.ID.SameOrigin(a.Actor) {
		return NotOurs{Why: whyOrigin}
	}
	// The site never delivers to itself, so an activity whose actor is on
	// its own origin did not come from that actor.
	if a.Actor.Origin() == addrs.origin {
		return NotOurs{Why: whyOwnOrigin}
	}
	switch a.Type {
	case activitypub.Follow:
		return classifyFollow(a, addrs)
	case activitypub.Undo:
		return classifyUndo(a, addrs)
	case activitypub.Like:
		return classifyReact(a, addrs, Like)
	case activitypub.Announce:
		return classifyReact(a, addrs, Boost)
	case activitypub.Block:
		return classifyBlock(a, addrs)
	case activitypub.Delete:
		return classifyDelete(a)
	case activitypub.Update:
		return classifyUpdate(a)
	case activitypub.FlagActivity:
		return classifyReport(a, addrs)
	case activitypub.QuoteRequest:
		return classifyQuoteRequest(a, addrs)
	case activitypub.Create, activitypub.Accept, activitypub.Reject:
	}
	return NotOurs{Why: whyType}
}

// classifyBlock reads a Block of a blog.
func classifyBlock(a activitypub.Activity, addrs Addresses) Intent {
	if b, ok := addrs.ParseActor(linked(a.Object)); ok {
		return BlockBlog{Blog: b}
	}
	return NotOurs{Why: whyObject}
}

// classifyDelete reads a Delete of the actor's own account.
func classifyDelete(a activitypub.Activity) Intent {
	if deletesSelf(a) {
		return AccountGone{}
	}
	return NotOurs{Why: whyNotSelf}
}

// classifyUpdate reads an Update of the actor's own account.
func classifyUpdate(a activitypub.Activity) Intent {
	if updatesSelf(a) {
		return AccountChanged{}
	}
	return NotOurs{Why: whyNotSelf}
}

// classifyQuoteRequest reads a QuoteRequest of a post's object.
func classifyQuoteRequest(a activitypub.Activity, addrs Addresses) Intent {
	if o, ok := addrs.ParseObject(linked(a.Object)); ok {
		return QuoteAsked{Object: o, ID: a.ID.String()}
	}
	return NotOurs{Why: whyObject}
}

// classifyFollow reads a Follow of a blog or of the site's actor.
func classifyFollow(a activitypub.Activity, addrs Addresses) Intent {
	object := linked(a.Object)
	if addrs.IsSiteActor(object) {
		return FollowSite{FollowID: a.ID.String()}
	}
	if b, ok := addrs.ParseActor(object); ok {
		return FollowBlog{Blog: b, FollowID: a.ID.String()}
	}
	return NotOurs{Why: whyObject}
}

// classifyReact reads a Like or an Announce of a post's object.
func classifyReact(a activitypub.Activity, addrs Addresses, k ReactionKind) Intent {
	if o, ok := addrs.ParseObject(linked(a.Object)); ok {
		return React{Kind: k, Object: o, ID: a.ID.String()}
	}
	return NotOurs{Why: whyObject}
}

// classifyUndo reads an Undo: of a follow named by its ID alone, or of an
// embedded Follow, Like or Announce that is the actor's own.
func classifyUndo(a activitypub.Activity, addrs Addresses) Intent {
	switch o := a.Object.(type) {
	case activitypub.Link:
		if !o.IRI.SameOrigin(a.Actor) {
			return NotOurs{Why: whyEmbedded}
		}
		return Unfollow{FollowID: o.IRI.String()}
	case activitypub.Embedded:
		in, ok := o.Doc.(*activitypub.Activity)
		if !ok || in == nil {
			return NotOurs{Why: whyUndone}
		}
		// An undone activity may have no id; one that has must be on the
		// actor's origin, as the activity's own.
		if in.Actor != a.Actor || (!in.ID.IsZero() && !in.ID.SameOrigin(a.Actor)) {
			return NotOurs{Why: whyEmbedded}
		}
		return classifyUndone(*in, addrs)
	case nil:
	}
	return NotOurs{Why: whyObject}
}

// classifyUndone reads the activity an Undo embeds.
func classifyUndone(in activitypub.Activity, addrs Addresses) Intent {
	var kind ReactionKind
	switch in.Type {
	case activitypub.Follow:
		if b, ok := addrs.ParseActor(linked(in.Object)); ok {
			return Unfollow{Blog: b, FollowID: in.ID.String()}
		}
		return NotOurs{Why: whyObject}
	case activitypub.Like:
		kind = Like
	case activitypub.Announce:
		kind = Boost
	case activitypub.Create, activitypub.Update, activitypub.Delete, activitypub.Accept, activitypub.Reject,
		activitypub.Undo, activitypub.Block, activitypub.FlagActivity, activitypub.QuoteRequest:
	}
	if kind == 0 {
		return NotOurs{Why: whyUndone}
	}
	if o, ok := addrs.ParseObject(linked(in.Object)); ok {
		return Unreact{Kind: kind, Object: o, ID: in.ID.String()}
	}
	return NotOurs{Why: whyObject}
}

// classifyReport reads a Flag: the blogs of this site it names, or names
// a post of, once each, in its order; the posts it names, once each, in
// its order, up to admin.MaxReportPosts; and its comment.
func classifyReport(a activitypub.Activity, addrs Addresses) Intent {
	var blogs []account.PublicID
	var posts []ObjectRef
	for _, o := range a.Objects {
		b, ok := addrs.ParseActor(o.String())
		if !ok {
			var ref ObjectRef
			ref, ok = addrs.ParseObject(o.String())
			b = ref.Blog
			if ok && len(posts) < admin.MaxReportPosts && !slices.ContainsFunc(posts, samePost(ref)) {
				posts = append(posts, ref)
			}
		}
		if ok && !slices.Contains(blogs, b) {
			blogs = append(blogs, b)
		}
	}
	if len(blogs) == 0 {
		return NotOurs{Why: whyReport}
	}
	return Report{Blogs: blogs, Posts: posts, Comment: reportComment(a.Content)}
}

// samePost returns whether an ObjectRef names the post ref names, at
// any number.
func samePost(ref ObjectRef) func(ObjectRef) bool {
	return func(o ObjectRef) bool { return o.Blog == ref.Blog && o.Post == ref.Post }
}

// reportComment returns s, a report's comment, as Report's Comment holds
// it. It reads s once, and stops once it holds admin.MaxComment
// characters.
func reportComment(s string) string {
	var c commentText
	z := html.NewTokenizer(strings.NewReader(s))
	// skip is the name of the element whose text is being left out, ""
	// for none.
	skip := ""
	for !c.full {
		switch z.Next() {
		case html.ErrorToken:
			return c.b.String()
		case html.TextToken:
			if skip == "" {
				c.write(string(z.Text()))
			}
		case html.StartTagToken:
			name := tagName(z)
			if commentDropped(name) {
				skip = name
			}
			c.gap(name)
		case html.EndTagToken:
			name := tagName(z)
			if name == skip {
				skip = ""
			}
			c.gap(name)
		case html.SelfClosingTagToken:
			c.gap(tagName(z))
		case html.CommentToken, html.DoctypeToken:
		}
	}
	return c.b.String()
}

// tagName returns the name of the tag z read last.
func tagName(z *html.Tokenizer) string {
	name, _ := z.TagName()
	return string(name)
}

// commentDropped reports whether the text of an element of this name is
// left out of a report's comment: it is code or styling, never words.
func commentDropped(name string) bool {
	switch name {
	case "script", "style", "template", "noscript", "iframe", "noembed", "noframes", "title", "textarea", "xmp":
		return true
	}
	return false
}

// commentText is a report's comment as reportComment writes it: b, of n
// characters; space, whether a space is due before the next character;
// and full, once it holds admin.MaxComment characters, or cannot take a
// space and one more.
type commentText struct {
	b     strings.Builder
	n     int
	space bool
	full  bool
}

// gap marks the place of a tag of this name: a space is due there unless
// the element sits within a line of text.
func (c *commentText) gap(name string) {
	switch name {
	case "a", "abbr", "b", "bdi", "bdo", "cite", "code", "del", "em", "i", "ins", "kbd", "mark", "q", "s", "samp",
		"small", "span", "strong", "sub", "sup", "u", "var", "wbr":
		return
	}
	c.space = true
}

// write adds the text s, each line break, tab and run of spaces as one
// space, without control characters or format characters but the zero
// width joiner and non-joiner, until c is full.
func (c *commentText) write(s string) {
	for _, r := range s {
		switch {
		case unicode.IsSpace(r), unicode.In(r, unicode.Zl, unicode.Zp):
			c.space = true
			continue
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r) && r != '\u200c' && r != '\u200d':
			continue
		}
		if c.space && c.n > 0 {
			if c.n+2 > admin.MaxComment {
				c.full = true
				return
			}
			c.b.WriteByte(' ')
			c.n++
		}
		c.space = false
		c.b.WriteRune(r)
		c.n++
		if c.n == admin.MaxComment {
			c.full = true
			return
		}
	}
}

// linked returns the IRI r links to; "" for an embedded or a
// missing object. An object of this site that comes embedded is another
// origin's copy of it, which FEP-fe34 says not to trust.
func linked(r activitypub.Ref) string {
	if l, ok := r.(activitypub.Link); ok {
		return l.IRI.String()
	}
	return ""
}

// objectID returns the id of what r names, when it may be an account:
// a link, an embedded actor, or the tombstone a Delete may leave in an
// account's place, with tombstone true. Anything else is the zero IRI.
func objectID(r activitypub.Ref) (id activitypub.IRI, tombstone bool) {
	switch o := r.(type) {
	case activitypub.Link:
		return o.IRI, false
	case activitypub.Embedded:
		switch d := o.Doc.(type) {
		case *activitypub.Actor:
			if d != nil {
				return d.ID, false
			}
		case *activitypub.Object:
			if d != nil && d.Type == activitypub.Tombstone {
				return d.ID, true
			}
		case *activitypub.Activity, *activitypub.Collection, *activitypub.Unknown, nil:
		}
	case nil:
	}
	return activitypub.IRI{}, false
}

// deletesSelf reports whether a's object is its own actor, as a Delete
// of an account names it.
func deletesSelf(a activitypub.Activity) bool {
	id, _ := objectID(a.Object)
	return !id.IsZero() && id == a.Actor
}

// updatesSelf reports whether a's object is its own actor, as an Update
// of an account names it: never a tombstone.
func updatesSelf(a activitypub.Activity) bool {
	id, tombstone := objectID(a.Object)
	return !tombstone && !id.IsZero() && id == a.Actor
}

// Decide returns what the site does about in, given the facts f the
// shell read for it. A reaction or a quote request is acted on only when
// f.PostBlog is the blog its object's address names. Joining (a follow, a like, a boost) and a quote's
// refusal need the blog to federate, since anything sent from a blog that
// does not would show it; leaving (an unfollow, a block, an undo, an
// account's deletion) never does, so a reader who left is not sent posts
// when the blog federates again.
func Decide(in Intent, f Facts) Decision {
	switch in := in.(type) {
	case FollowBlog:
		return decideFollowBlog(in, f)
	case FollowSite:
		return RefuseFollower{FollowID: in.FollowID}
	case Unfollow:
		return RemoveFollower(in)
	case BlockBlog:
		return RemoveFollower{Blog: in.Blog}
	case React:
		return decideReact(in, f)
	case Unreact:
		return RemoveReaction(in)
	case AccountGone:
		return decideKnownAccount(f, ForgetAccount{})
	case AccountChanged:
		return decideKnownAccount(f, RefetchAccount{})
	case Report:
		return StoreReport{Blogs: slices.Clone(in.Blogs), Posts: slices.Clone(in.Posts), Comment: in.Comment}
	case QuoteAsked:
		return decideQuoteAsked(in, f)
	case NotOurs:
		return Drop(in)
	case nil:
	}
	return Drop{Why: whyUnknownInput}
}

// decideFollowBlog decides a follow of a blog: it is dropped when the blog
// does not federate, and refused for a blocked actor or a full list.
func decideFollowBlog(in FollowBlog, f Facts) Decision {
	switch {
	case !f.BlogFederates:
		return Drop{Why: whyHidden}
	case f.Blocked || f.Followers >= MaxFollowers:
		return RefuseFollower(in)
	}
	return AddFollower(in)
}

// decideReact decides a like or a boost of a post's object.
func decideReact(in React, f Facts) Decision {
	switch {
	case in.Object.Blog != f.PostBlog:
		return Drop{Why: whyOtherBlog}
	case !f.BlogFederates:
		return Drop{Why: whyHidden}
	case in.Object.Number != f.Number:
		return Drop{Why: whyOldNumber}
	case f.Blocked:
		return Drop{Why: whyBlocked}
	}
	return AddReaction(in)
}

// decideQuoteAsked decides a quote request of a post's object.
func decideQuoteAsked(in QuoteAsked, f Facts) Decision {
	switch {
	case in.Object.Blog != f.PostBlog:
		return Drop{Why: whyOtherBlog}
	case !f.BlogFederates:
		return Drop{Why: whyHidden}
	}
	return RefuseQuote(in)
}

// decideKnownAccount returns d when the site holds the account, and a
// Drop when it does not.
func decideKnownAccount(f Facts, d Decision) Decision {
	if !f.Known {
		return Drop{Why: whyUnknown}
	}
	return d
}

// DropsWithoutFetch reports whether a can be dropped before its key is
// fetched: a Delete or an Update an account sends about itself, when the
// site does not hold the account (known is false). A large server sends
// such a Delete to every server it knows.
func DropsWithoutFetch(a activitypub.Activity, known bool) bool {
	return !known && (a.Type == activitypub.Delete && deletesSelf(a) || a.Type == activitypub.Update && updatesSelf(a))
}
