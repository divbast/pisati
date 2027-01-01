// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package apdoc

import (
	"maps"
	"slices"
	"time"

	"github.com/pisati-platform/pisati/internal/activitypub"
	"github.com/pisati-platform/pisati/internal/core/federation"
)

// Create returns the Create of a post's object, made by its author and
// addressed as the object is, with the object embedded. Its ID is the
// object's with #create, so a second delivery carries the same one. It
// returns ErrInput for an object that is not a Note or an Article, or has
// no ID or author.
func Create(obj activitypub.Object) (activitypub.Activity, error) {
	if err := checkPost(obj); err != nil {
		return activitypub.Activity{}, err
	}
	return postActivity(activitypub.Create, ids().CreateID(obj.ID.String()), obj, obj.Published)
}

// Update returns the Update of a post's object whose public revision was
// saved at at, made by its author and addressed as the object is, with
// the object embedded and updated at at, since Mastodon applies an edit
// only with a newer updated. Its ID carries at, to the millisecond. It
// returns ErrInput for a zero at, and for an object Create refuses.
func Update(obj activitypub.Object, at time.Time) (activitypub.Activity, error) {
	if err := checkPost(obj); err != nil {
		return activitypub.Activity{}, err
	}
	if at.IsZero() {
		return activitypub.Activity{}, missing("an update needs its time")
	}
	obj.Updated = at
	return postActivity(activitypub.Update, ids().UpdateID(obj.ID.String(), at), obj, at)
}

// checkPost returns ErrInput unless obj is a post's object with its ID
// and author.
func checkPost(obj activitypub.Object) error {
	if obj.Type != activitypub.Note && obj.Type != activitypub.Article {
		return missing("only a Note or an Article is created or updated")
	}
	if obj.ID.IsZero() || obj.AttributedTo.IsZero() {
		return missing("a post's object needs its ID and author")
	}
	return nil
}

// postActivity returns an activity of typ about obj, by its author and
// addressed as it is.
func postActivity(typ activitypub.ActivityType, id string, obj activitypub.Object, at time.Time) (activitypub.Activity, error) {
	var p iris
	act := activitypub.Activity{
		ID:        p.parse("the activity", id),
		Type:      typ,
		Actor:     obj.AttributedTo,
		Object:    activitypub.Embedded{Doc: copyObject(obj)},
		To:        slices.Clone(obj.To),
		CC:        slices.Clone(obj.CC),
		Published: at,
	}
	if p.err != nil {
		return activitypub.Activity{}, p.err
	}
	return act, nil
}

// ids gives the activities' IDs. They are made from the address of what
// they are about alone, so its ID methods read nothing of the site, and
// the zero Addresses serves.
func ids() federation.Addresses {
	return federation.Addresses{}
}

// copyObject returns a copy of obj that shares nothing with it.
func copyObject(obj activitypub.Object) *activitypub.Object {
	c := obj
	c.ContentMap = maps.Clone(obj.ContentMap)
	c.To = slices.Clone(obj.To)
	c.CC = slices.Clone(obj.CC)
	c.Tag = slices.Clone(obj.Tag)
	if obj.Preview != nil {
		c.Preview = copyObject(*obj.Preview)
	}
	return &c
}

// Delete returns the Delete of the post object at object by actor, with
// a Tombstone of it, addressed to everyone. It needs nothing but the two
// addresses, so it is built after the post is gone. Its ID is the
// object's with #delete. It returns ErrAddress for an address that is
// not an IRI.
func Delete(actor, object string) (activitypub.Activity, error) {
	var p iris
	obj := p.parse("the object", object)
	act := activitypub.Activity{
		ID:     p.parse("the activity", ids().DeleteID(object)),
		Type:   activitypub.Delete,
		Actor:  p.parse("the actor", actor),
		Object: activitypub.Embedded{Doc: &activitypub.Object{ID: obj, Type: activitypub.Tombstone}},
		To:     []activitypub.IRI{p.public()},
	}
	if p.err != nil {
		return activitypub.Activity{}, p.err
	}
	return act, nil
}

// Accept returns actor's Accept of follow, with the follow embedded,
// addressed to the follower alone. Its ID is made from the follow's, so
// a second answer to the same follow carries the same one. It returns
// ErrInput for an activity that is not a Follow, or has no ID or actor,
// and ErrAddress for an actor that is not an IRI.
func Accept(actor string, follow activitypub.Activity) (activitypub.Activity, error) {
	return answer(activitypub.Accept, ids().AcceptID(actor, follow.ID.String()), actor, follow)
}

// Reject returns actor's Reject of follow, as Accept does its Accept.
func Reject(actor string, follow activitypub.Activity) (activitypub.Activity, error) {
	return answer(activitypub.Reject, ids().RejectID(actor, follow.ID.String()), actor, follow)
}

// RejectQuote returns actor's Reject of request, a QuoteRequest of one of
// its posts, with the request embedded, so that the receiver reads it as
// the refusal of a quote and never of a follow, addressed to the
// requester alone. Its ID is made from the request's, as Reject's is from
// the follow's. It returns ErrInput for an activity that is not a
// QuoteRequest, or has no ID, actor or object, and ErrAddress for an actor
// that is not an IRI.
func RejectQuote(actor string, request activitypub.Activity) (activitypub.Activity, error) {
	if request.Type != activitypub.QuoteRequest || request.Object == nil {
		return activitypub.Activity{}, missing("only a QuoteRequest with its ID, actor and object is rejected")
	}
	return embedAnswer(activitypub.Reject, ids().RejectID(actor, request.ID.String()), actor, request)
}

// answer returns the Accept or the Reject of follow.
func answer(typ activitypub.ActivityType, id, actor string, follow activitypub.Activity) (activitypub.Activity, error) {
	if follow.Type != activitypub.Follow {
		return activitypub.Activity{}, missing("only a Follow with its ID and actor is answered")
	}
	return embedAnswer(typ, id, actor, follow)
}

// embedAnswer returns actor's answer typ, with the ID id, to the activity
// asked, which it embeds, addressed to asked's actor alone.
func embedAnswer(typ activitypub.ActivityType, id, actor string, asked activitypub.Activity) (activitypub.Activity, error) {
	if asked.ID.IsZero() || asked.Actor.IsZero() {
		return activitypub.Activity{}, missing("only an activity with its ID and actor is answered")
	}
	embedded := asked
	embedded.To = slices.Clone(asked.To)
	embedded.CC = slices.Clone(asked.CC)
	embedded.Objects = slices.Clone(asked.Objects)
	var p iris
	act := activitypub.Activity{
		ID:     p.parse("the activity", id),
		Type:   typ,
		Actor:  p.parse("the actor", actor),
		Object: activitypub.Embedded{Doc: &embedded},
		To:     []activitypub.IRI{asked.Actor},
	}
	if p.err != nil {
		return activitypub.Activity{}, p.err
	}
	return act, nil
}

// ActorUpdate returns the Update of actor made at at, a change to the
// blog or its key's rotation, with the actor embedded, addressed to
// everyone with the actor's followers in copy. Its ID carries at, to the
// millisecond. It returns ErrInput for an actor without an ID or a zero
// at.
func ActorUpdate(actor activitypub.Actor, at time.Time) (activitypub.Activity, error) {
	if actor.ID.IsZero() || at.IsZero() {
		return activitypub.Activity{}, missing("an actor's update needs the actor's ID and the time")
	}
	c := actor
	c.AttributionDomains = slices.Clone(actor.AttributionDomains)
	c.Attachment = slices.Clone(actor.Attachment)
	var p iris
	act := activitypub.Activity{
		ID:        p.parse("the activity", ids().ActorUpdateID(actor.ID.String(), at)),
		Type:      activitypub.Update,
		Actor:     actor.ID,
		Object:    activitypub.Embedded{Doc: &c},
		To:        []activitypub.IRI{p.public()},
		Published: at,
	}
	if !actor.Followers.IsZero() {
		act.CC = []activitypub.IRI{actor.Followers}
	}
	if p.err != nil {
		return activitypub.Activity{}, p.err
	}
	return act, nil
}

// ActorDelete returns the Delete of the actor at actor, by itself,
// addressed to everyone. Its ID is the actor's with #delete. It returns
// ErrAddress for an actor that is not an IRI.
func ActorDelete(actor string) (activitypub.Activity, error) {
	var p iris
	id := p.parse("the actor", actor)
	act := activitypub.Activity{
		ID:     p.parse("the activity", ids().ActorDeleteID(actor)),
		Type:   activitypub.Delete,
		Actor:  id,
		Object: activitypub.Link{IRI: id},
		To:     []activitypub.IRI{p.public()},
	}
	if p.err != nil {
		return activitypub.Activity{}, p.err
	}
	return act, nil
}

// Collection returns the collection at id read for its count, total. It
// returns ErrInput for a negative total and ErrAddress for an id that is
// not an IRI.
func Collection(id string, total int) (activitypub.Collection, error) {
	if total < 0 {
		return activitypub.Collection{}, missing("a collection's count is never negative")
	}
	var p iris
	c := activitypub.Collection{ID: p.parse("the collection", id), Type: activitypub.OrderedCollection, TotalItems: total}
	if p.err != nil {
		return activitypub.Collection{}, p.err
	}
	return c, nil
}
