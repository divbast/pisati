// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package activitypub

import "time"

// Document is one decoded ActivityPub document: an *Actor, an *Activity, an
// *Object, a *Collection, or an *Unknown for a type this package does not
// model.
//
//sumtype:decl
type Document interface {
	isDocument()
}

func (*Actor) isDocument()      {}
func (*Activity) isDocument()   {}
func (*Object) isDocument()     {}
func (*Collection) isDocument() {}
func (*Unknown) isDocument()    {}

// Ref is what an activity's object names: a Link to it by its IRI, or the
// document Embedded in the activity.
//
//sumtype:decl
type Ref interface {
	isRef()
}

// Link names an activity's object by its IRI alone.
type Link struct {
	IRI IRI
}

// Embedded holds an activity's object as a whole document.
type Embedded struct {
	Doc Document
}

func (Link) isRef()     {}
func (Embedded) isRef() {}

// Flag is a yes-or-no member a document may leave out. Its zero value,
// Unset, means the member was absent or null.
type Flag int

// The values of a Flag.
const (
	Unset Flag = iota
	True
	False
)

// ActorType is the type of an actor. Its zero value is no type.
type ActorType string

// The actor types this package reads.
const (
	Person       ActorType = "Person"
	Service      ActorType = "Service"
	Application  ActorType = "Application"
	Group        ActorType = "Group"
	Organization ActorType = "Organization"
)

// ActivityType is the type of an activity. Its zero value is no type.
type ActivityType string

// The activity types this package reads. FlagActivity is the type named
// Flag, a report: the Go name differs only because Flag names the
// yes-or-no type above.
const (
	Create       ActivityType = "Create"
	Update       ActivityType = "Update"
	Delete       ActivityType = "Delete"
	Follow       ActivityType = "Follow"
	Accept       ActivityType = "Accept"
	Reject       ActivityType = "Reject"
	Undo         ActivityType = "Undo"
	Like         ActivityType = "Like"
	Announce     ActivityType = "Announce"
	Block        ActivityType = "Block"
	FlagActivity ActivityType = "Flag"
	QuoteRequest ActivityType = "QuoteRequest"
)

// ObjectType is the type of a post-like object. Its zero value is no type.
type ObjectType string

// The object types this package reads.
const (
	Note      ObjectType = "Note"
	Article   ObjectType = "Article"
	Tombstone ObjectType = "Tombstone"
)

// CollectionType is the type of a collection. Its zero value is no type.
type CollectionType string

// OrderedCollection is the one collection type this package reads.
const OrderedCollection CollectionType = "OrderedCollection"

// TagType is the type of an entry of an object's tag list. Its zero value
// is no type.
type TagType string

// The tag types this package reads. Entries of other types, such as
// Mastodon's custom emoji, are left out of Object.Tag.
const (
	Hashtag TagType = "Hashtag"
	Mention TagType = "Mention"
)

// QuotePolicy says who may quote an object, as GoToSocial's and Mastodon's
// interactionPolicy.canQuote does.
type QuotePolicy int

// The quote policies. QuoteUnset, the zero value, means the document says
// nothing this package models: no policy, or one that lets others quote.
// QuoteAuthorOnly is written as interactionPolicy.canQuote.automaticApproval
// naming the object's author alone.
const (
	QuoteUnset QuotePolicy = iota
	QuoteAuthorOnly
)

// Actor is an account: a person, a service, an application, a group or an
// organization. Every member but Type may be empty, ID among them, so a
// caller checks the members it needs: a key's stub actor, as GoToSocial
// serves at its key's address, holds little else.
type Actor struct {
	ID                        IRI
	Type                      ActorType
	PreferredUsername         string
	Name                      string
	Summary                   string
	Webfinger                 string
	URL                       IRI
	Inbox                     IRI
	Outbox                    IRI
	Followers                 IRI
	Following                 IRI
	SharedInbox               IRI
	PublicKey                 PublicKey
	Published                 time.Time
	Discoverable              Flag
	Indexable                 Flag
	ManuallyApprovesFollowers Flag
	AttributionDomains        []string
	Attachment                []PropertyValue
}

// PublicKey is an actor's key, as its publicKey member holds it.
type PublicKey struct {
	ID    IRI
	Owner IRI
	PEM   string
}

// PropertyValue is one of an actor's profile fields: a name and a value,
// the value as HTML.
type PropertyValue struct {
	Name  string
	Value string
}

// Activity is something an actor did to an object.
//
// A Flag, a report, names a list of objects: Mastodon and GoToSocial send
// the reported account first, then the reported posts. Its list is in
// Objects, and its Object is nil; its Content is the comment the report
// was sent with, as the sender wrote it, "" for none. Every other type
// names one object, in Object, and has no Objects and no Content.
type Activity struct {
	ID        IRI
	Type      ActivityType
	Actor     IRI
	Object    Ref
	Objects   []IRI
	Content   string
	To        []IRI
	CC        []IRI
	Published time.Time
}

// Object is a post: a Note, an Article, or the Tombstone left by a deleted
// one, whose FormerType says what it was.
type Object struct {
	ID           IRI
	Type         ObjectType
	AttributedTo IRI
	Name         string
	Summary      string
	Content      string
	ContentMap   map[string]string
	URL          IRI
	Published    time.Time
	Updated      time.Time
	To           []IRI
	CC           []IRI
	Tag          []Tag
	Preview      *Object
	Quote        QuotePolicy
	FormerType   ObjectType
}

// Tag is a hashtag or a mention in an object's tag list.
type Tag struct {
	Type TagType
	Href IRI
	Name string
}

// Collection is a collection read for its count alone.
type Collection struct {
	ID         IRI
	Type       CollectionType
	TotalItems int
}

// Unknown is a document of a type this package does not model, kept with
// its type and ID so that a caller drops it knowingly.
type Unknown struct {
	Type string
	ID   IRI
}
