// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package apdoc_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/activitypub"
	"github.com/pisati-platform/pisati/internal/core/apdoc"
)

// followOf is the follow follower sent to the test blog's actor.
func followOf(t *testing.T, actor string) activitypub.Activity {
	t.Helper()
	return activitypub.Activity{
		ID:     iri(t, "https://gts.example/users/bob/follow/01J"),
		Type:   activitypub.Follow,
		Actor:  iri(t, follower),
		Object: activitypub.Link{IRI: iri(t, actor)},
	}
}

// quoteRequestOf is the request follower sent to quote the object at
// object.
func quoteRequestOf(t *testing.T, object string) activitypub.Activity {
	t.Helper()
	return activitypub.Activity{
		ID:     iri(t, "https://gts.example/users/bob/quote/01J"),
		Type:   activitypub.QuoteRequest,
		Actor:  iri(t, follower),
		Object: activitypub.Link{IRI: iri(t, object)},
	}
}

// fixtures returns the test blog's actor and article.
func fixtures(t *testing.T) (activitypub.Actor, activitypub.Object) {
	t.Helper()
	a, err := apdoc.BlogActor(blogInput(t))
	if err != nil {
		t.Fatal(err)
	}
	o, err := apdoc.Post(postInput(t))
	if err != nil {
		t.Fatal(err)
	}
	return a, o
}

func TestActivitiesGolden(t *testing.T) {
	actor, article := fixtures(t)
	saved := at(t, "2026-12-06T10:00:00.250Z")
	follow := followOf(t, actor.ID.String())
	build := []struct {
		name string
		make func() (activitypub.Document, error)
	}{
		{"create", func() (activitypub.Document, error) { a, err := apdoc.Create(article); return &a, err }},
		{"update", func() (activitypub.Document, error) { a, err := apdoc.Update(article, saved); return &a, err }},
		{"delete", func() (activitypub.Document, error) {
			a, err := apdoc.Delete(actor.ID.String(), article.ID.String())
			return &a, err
		}},
		{"accept", func() (activitypub.Document, error) {
			a, err := apdoc.Accept(actor.ID.String(), follow)
			return &a, err
		}},
		{"reject", func() (activitypub.Document, error) {
			a, err := apdoc.Reject(actor.ID.String(), follow)
			return &a, err
		}},
		{"quote-reject", func() (activitypub.Document, error) {
			a, err := apdoc.RejectQuote(actor.ID.String(), quoteRequestOf(t, article.ID.String()))
			return &a, err
		}},
		{"actor-update", func() (activitypub.Document, error) { a, err := apdoc.ActorUpdate(actor, saved); return &a, err }},
		{"actor-delete", func() (activitypub.Document, error) { a, err := apdoc.ActorDelete(actor.ID.String()); return &a, err }},
		{"followers", func() (activitypub.Document, error) {
			c, err := apdoc.Collection(actor.Followers.String(), 3)
			return &c, err
		}},
	}
	for _, b := range build {
		t.Run(b.name, func(t *testing.T) {
			d, err := b.make()
			if err != nil {
				t.Fatalf("%s: %v", b.name, err)
			}
			golden(t, b.name, d)
		})
	}
}

// TestActivityIDsAndAddressing checks each activity's ID against the
// site's address rules, and whom it is addressed to: a post's activities
// as the post, an Accept or a Reject to the follower alone, and an
// actor's to everyone with its followers in copy.
func TestActivityIDsAndAddressing(t *testing.T) {
	actor, article := fixtures(t)
	a := addresses(t)
	saved := at(t, "2026-12-06T10:00:00.250Z")
	follow := followOf(t, actor.ID.String())
	obj := article.ID.String()
	public := []activitypub.IRI{iri(t, activitypub.Public)}
	followers := []activitypub.IRI{actor.Followers}
	toFollower := []activitypub.IRI{iri(t, follower)}

	create, err := apdoc.Create(article)
	check(t, "create", create, err, a.CreateID(obj), activitypub.Create, article.To, article.CC)
	upd, err := apdoc.Update(article, saved)
	check(t, "update", upd, err, a.UpdateID(obj, saved), activitypub.Update, article.To, article.CC)
	del, err := apdoc.Delete(actor.ID.String(), obj)
	check(t, "delete", del, err, a.DeleteID(obj), activitypub.Delete, public, nil)
	acc, err := apdoc.Accept(actor.ID.String(), follow)
	check(t, "accept", acc, err, a.AcceptID(actor.ID.String(), follow.ID.String()), activitypub.Accept, toFollower, nil)
	rej, err := apdoc.Reject(actor.ID.String(), follow)
	check(t, "reject", rej, err, a.RejectID(actor.ID.String(), follow.ID.String()), activitypub.Reject, toFollower, nil)
	quote := quoteRequestOf(t, obj)
	qr, err := apdoc.RejectQuote(actor.ID.String(), quote)
	check(t, "quote reject", qr, err, a.RejectID(actor.ID.String(), quote.ID.String()), activitypub.Reject, toFollower, nil)
	if e, ok := qr.Object.(activitypub.Embedded); !ok {
		t.Errorf("quote reject object %T, want the request embedded", qr.Object)
	} else if r, ok := e.Doc.(*activitypub.Activity); !ok || r.ID != quote.ID || r.Type != activitypub.QuoteRequest ||
		r.Actor != quote.Actor || r.Object != quote.Object {
		t.Errorf("quote reject object %#v, want the request", e.Doc)
	}
	au, err := apdoc.ActorUpdate(actor, saved)
	check(t, "actor update", au, err, a.ActorUpdateID(actor.ID.String(), saved), activitypub.Update, public, followers)
	ad, err := apdoc.ActorDelete(actor.ID.String())
	check(t, "actor delete", ad, err, a.ActorDeleteID(actor.ID.String()), activitypub.Delete, public, nil)

	if !upd.Published.Equal(saved) {
		t.Errorf("update published %v, want %v", upd.Published, saved)
	}
	note := article
	note.Updated = time.Time{}
	u, err := apdoc.Update(note, saved)
	if err != nil {
		t.Fatal(err)
	}
	if o := embeddedObject(t, u); !o.Updated.Equal(saved) {
		t.Errorf("the update's object is updated at %v, want the update's time", o.Updated)
	}
	tomb, ok := del.Object.(activitypub.Embedded)
	if !ok {
		t.Fatalf("delete object %T", del.Object)
	}
	if o, ok := tomb.Doc.(*activitypub.Object); !ok || o.Type != activitypub.Tombstone || o.ID.String() != obj {
		t.Errorf("delete object %#v, want a Tombstone of the object", tomb.Doc)
	}
	if l, ok := ad.Object.(activitypub.Link); !ok || l.IRI != actor.ID {
		t.Errorf("actor delete object %#v, want the actor", ad.Object)
	}
	for _, x := range []activitypub.Activity{acc, rej} {
		e, ok := x.Object.(activitypub.Embedded)
		if !ok {
			t.Fatalf("%s object %T", x.Type, x.Object)
		}
		if f, ok := e.Doc.(*activitypub.Activity); !ok || f.ID != follow.ID || f.Type != activitypub.Follow {
			t.Errorf("%s object %#v, want the follow", x.Type, e.Doc)
		}
	}
}

// embeddedObject returns the post object a embeds.
func embeddedObject(t *testing.T, a activitypub.Activity) *activitypub.Object {
	t.Helper()
	e, ok := a.Object.(activitypub.Embedded)
	if !ok {
		t.Fatalf("object %T", a.Object)
	}
	o, ok := e.Doc.(*activitypub.Object)
	if !ok {
		t.Fatalf("embedded %T", e.Doc)
	}
	return o
}

// check compares an activity's ID, type, actor and addressing.
func check(
	t *testing.T, name string, a activitypub.Activity, err error, id string, typ activitypub.ActivityType,
	to, cc []activitypub.IRI,
) {
	t.Helper()
	if err != nil {
		t.Errorf("%s: %v", name, err)
		return
	}
	if a.ID.String() != id || a.Type != typ {
		t.Errorf("%s: id %s, type %s; want %s, %s", name, a.ID, a.Type, id, typ)
	}
	if a.Actor.String() != origin+"/users/"+publicID(t, 1).String() {
		t.Errorf("%s: actor %s", name, a.Actor)
	}
	if !slices.Equal(a.To, to) || !slices.Equal(a.CC, cc) {
		t.Errorf("%s: to %v cc %v; want to %v cc %v", name, a.To, a.CC, to, cc)
	}
}

// TestActivitiesCopyTheirObject checks that the object an activity
// embeds is a copy: changing the caller's object after does not reach
// the activity.
func TestActivitiesCopyTheirObject(t *testing.T) {
	actor, article := fixtures(t)
	create, err := apdoc.Create(article)
	if err != nil {
		t.Fatal(err)
	}
	au, err := apdoc.ActorUpdate(actor, at(t, "2026-12-06T10:00:00Z"))
	if err != nil {
		t.Fatal(err)
	}
	article.CC[0] = iri(t, "https://changed.example/x")
	article.Tag[0].Name = "#changed"
	article.ContentMap["en"] = "changed"
	article.Preview.Content = "changed"
	actor.AttributionDomains[0] = "changed.example"
	actor.Attachment[0].Name = "changed"
	o := embeddedObject(t, create)
	if o.CC[0] == article.CC[0] || o.Tag[0].Name == "#changed" || o.ContentMap["en"] == "changed" ||
		o.Preview.Content == "changed" || create.CC[0] == article.CC[0] {
		t.Error("Create shares its object's members with the caller")
	}
	e, ok := au.Object.(activitypub.Embedded)
	if !ok {
		t.Fatalf("object %T", au.Object)
	}
	a, ok := e.Doc.(*activitypub.Actor)
	if !ok {
		t.Fatalf("embedded %T", e.Doc)
	}
	if a.AttributionDomains[0] == "changed.example" || a.Attachment[0].Name == "changed" {
		t.Error("ActorUpdate shares its actor's members with the caller")
	}
}

func TestActivitiesRefuse(t *testing.T) {
	actor, article := fixtures(t)
	follow := followOf(t, actor.ID.String())
	when := at(t, "2026-12-06T10:00:00Z")
	notFollow := follow
	notFollow.Type = activitypub.Like
	noFollower := follow
	noFollower.Actor = activitypub.IRI{}
	noID := follow
	noID.ID = activitypub.IRI{}
	quote := quoteRequestOf(t, article.ID.String())
	noQuoted := quote
	noQuoted.Object = nil
	noRequestID := quote
	noRequestID.ID = activitypub.IRI{}
	tomb := article
	tomb.Type = activitypub.Tombstone
	noAuthor := article
	noAuthor.AttributedTo = activitypub.IRI{}
	noObjectID := article
	noObjectID.ID = activitypub.IRI{}
	noActorID := actor
	noActorID.ID = activitypub.IRI{}
	for _, c := range []struct {
		name string
		err  error
		want error
	}{
		{"create of a tombstone", second(apdoc.Create(tomb)), apdoc.ErrInput},
		{"create without an author", second(apdoc.Create(noAuthor)), apdoc.ErrInput},
		{"create without an id", second(apdoc.Create(noObjectID)), apdoc.ErrInput},
		{"update at no time", second(apdoc.Update(article, time.Time{})), apdoc.ErrInput},
		{"update without an id", second(apdoc.Update(noObjectID, when)), apdoc.ErrInput},
		{"delete of a plain http object", second(apdoc.Delete(actor.ID.String(), "http://secret.example/o")), apdoc.ErrAddress},
		{"delete by a plain http actor", second(apdoc.Delete("http://secret.example/a", article.ID.String())), apdoc.ErrAddress},
		{"accept of a like", second(apdoc.Accept(actor.ID.String(), notFollow)), apdoc.ErrInput},
		{"accept without a follower", second(apdoc.Accept(actor.ID.String(), noFollower)), apdoc.ErrInput},
		{"reject of a follow without an id", second(apdoc.Reject(actor.ID.String(), noID)), apdoc.ErrInput},
		{"accept by a plain http actor", second(apdoc.Accept("http://secret.example/a", follow)), apdoc.ErrAddress},
		{"quote reject of a follow", second(apdoc.RejectQuote(actor.ID.String(), follow)), apdoc.ErrInput},
		{"quote reject of a request with no object", second(apdoc.RejectQuote(actor.ID.String(), noQuoted)), apdoc.ErrInput},
		{"quote reject of a request without an id", second(apdoc.RejectQuote(actor.ID.String(), noRequestID)), apdoc.ErrInput},
		{"quote reject by a plain http actor", second(apdoc.RejectQuote("http://secret.example/a", quote)), apdoc.ErrAddress},
		{"actor update at no time", second(apdoc.ActorUpdate(actor, time.Time{})), apdoc.ErrInput},
		{"actor update without an id", second(apdoc.ActorUpdate(noActorID, when)), apdoc.ErrInput},
		{"actor delete of a plain http actor", second(apdoc.ActorDelete("http://secret.example/a")), apdoc.ErrAddress},
		{"a collection of a plain http address", second(apdoc.Collection("http://secret.example/c", 1)), apdoc.ErrAddress},
		{"a negative count", second(apdoc.Collection(actor.Followers.String(), -1)), apdoc.ErrInput},
	} {
		t.Run(c.name, func(t *testing.T) {
			if !errors.Is(c.err, c.want) {
				t.Fatalf("%v, want %v", c.err, c.want)
			}
			if strings.Contains(c.err.Error(), "secret") {
				t.Errorf("the error %q repeats the input", c.err)
			}
		})
	}
}

// second returns a builder's error.
func second[T any](_ T, err error) error { return err }
