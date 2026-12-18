// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package activitypub

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"strconv"
	"time"
)

// wireDoc holds, as raw JSON, every member Decode reads of any document
// type. A member's shape is checked only when its document's type reads
// it; the rest are ignored, as unknown members are.
type wireDoc struct {
	AtID   jsontext.Value `json:"@id"`
	AtType jsontext.Value `json:"@type"`
	ID     jsontext.Value `json:"id"`
	Type   jsontext.Value `json:"type"`

	PreferredUsername         jsontext.Value `json:"preferredUsername"`
	Name                      jsontext.Value `json:"name"`
	Summary                   jsontext.Value `json:"summary"`
	Webfinger                 jsontext.Value `json:"webfinger"`
	URL                       jsontext.Value `json:"url"`
	Inbox                     jsontext.Value `json:"inbox"`
	Outbox                    jsontext.Value `json:"outbox"`
	Followers                 jsontext.Value `json:"followers"`
	Following                 jsontext.Value `json:"following"`
	Endpoints                 jsontext.Value `json:"endpoints"`
	PublicKey                 jsontext.Value `json:"publicKey"`
	Published                 jsontext.Value `json:"published"`
	Discoverable              jsontext.Value `json:"discoverable"`
	Indexable                 jsontext.Value `json:"indexable"`
	ManuallyApprovesFollowers jsontext.Value `json:"manuallyApprovesFollowers"`
	AttributionDomains        jsontext.Value `json:"attributionDomains"`
	Attachment                jsontext.Value `json:"attachment"`

	Actor  jsontext.Value `json:"actor"`
	Object jsontext.Value `json:"object"`
	To     jsontext.Value `json:"to"`
	CC     jsontext.Value `json:"cc"`

	AttributedTo      jsontext.Value `json:"attributedTo"`
	Content           jsontext.Value `json:"content"`
	ContentMap        jsontext.Value `json:"contentMap"`
	Updated           jsontext.Value `json:"updated"`
	Tag               jsontext.Value `json:"tag"`
	Preview           jsontext.Value `json:"preview"`
	InteractionPolicy jsontext.Value `json:"interactionPolicy"`
	FormerType        jsontext.Value `json:"formerType"`

	TotalItems jsontext.Value `json:"totalItems"`
}

// wireKey is an actor's publicKey.
type wireKey struct {
	AtID  jsontext.Value `json:"@id"`
	ID    jsontext.Value `json:"id"`
	Owner jsontext.Value `json:"owner"`
	PEM   jsontext.Value `json:"publicKeyPem"`
}

// wireEndpoints is an actor's endpoints.
type wireEndpoints struct {
	SharedInbox jsontext.Value `json:"sharedInbox"`
}

// wireEntry is an entry of a tag or an attachment list.
type wireEntry struct {
	AtType jsontext.Value `json:"@type"`
	Type   jsontext.Value `json:"type"`
	Href   jsontext.Value `json:"href"`
	Name   jsontext.Value `json:"name"`
	Value  jsontext.Value `json:"value"`
}

// wirePolicy is an object's interactionPolicy, of which canQuote is read.
type wirePolicy struct {
	CanQuote jsontext.Value `json:"canQuote"`
}

// wireApproval is one sub-policy of an interactionPolicy.
type wireApproval struct {
	Automatic jsontext.Value `json:"automaticApproval"`
	Manual    jsontext.Value `json:"manualApproval"`
}

// shape is a *ShapeError at path p. Of its cause it keeps only ErrIRI:
// the errors of the JSON and time parsers quote the document's text.
func shape(p string, cause error) error {
	if errors.Is(cause, ErrIRI) {
		return &ShapeError{Path: p, err: ErrIRI}
	}
	return &ShapeError{Path: p}
}

// member is the path of member name below p.
func member(p, name string) string {
	if p == "" {
		return name
	}
	return p + "." + name
}

// index is the path of entry i of the array at p.
func index(p string, i int) string {
	return p + "[" + strconv.Itoa(i) + "]"
}

// present reports whether a member is there and not null; Decode reads a
// null member as an absent one.
func present(v jsontext.Value) bool {
	return len(v) > 0 && v.Kind() != 'n'
}

// object unmarshals the JSON object v at p into dst.
func object[T any](p string, v jsontext.Value, dst *T) error {
	if v.Kind() != '{' {
		return shape(p, nil)
	}
	if err := json.Unmarshal(v, dst); err != nil {
		return shape(p, err)
	}
	return nil
}

// array returns the entries of v at p: those of an array, or v itself
// when it is not one.
func array(p string, v jsontext.Value) ([]jsontext.Value, error) {
	if v.Kind() != '[' {
		return []jsontext.Value{v}, nil
	}
	var out []jsontext.Value
	if err := json.Unmarshal(v, &out); err != nil {
		return nil, shape(p, err)
	}
	return out, nil
}

// one returns v, or the single entry of v when v is an array of one.
func one(p string, v jsontext.Value) (jsontext.Value, string, error) {
	if v.Kind() != '[' {
		return v, p, nil
	}
	vs, err := array(p, v)
	if err != nil {
		return nil, "", err
	}
	if len(vs) != 1 {
		return nil, "", shape(p, nil)
	}
	return vs[0], index(p, 0), nil
}

// str reads an optional string member.
func str(p string, v jsontext.Value) (string, error) {
	if !present(v) {
		return "", nil
	}
	if v.Kind() != '"' {
		return "", shape(p, nil)
	}
	var s string
	if err := json.Unmarshal(v, &s); err != nil {
		return "", shape(p, err)
	}
	return s, nil
}

// iriOf reads an optional IRI member, a string.
func iriOf(p string, v jsontext.Value) (IRI, error) {
	return iriWith(p, v, ParseIRI)
}

// iriWith reads an optional IRI member with parse.
func iriWith(p string, v jsontext.Value, parse func(string) (IRI, error)) (IRI, error) {
	s, err := str(p, v)
	if err != nil || s == "" && !present(v) {
		return IRI{}, err
	}
	i, err := parse(s)
	if err != nil {
		return IRI{}, shape(p, err)
	}
	return i, nil
}

// iriList reads an optional list of IRIs: a string or an array of strings.
// An empty list is nil.
func iriList(p string, v jsontext.Value, parse func(string) (IRI, error)) ([]IRI, error) {
	if !present(v) {
		return nil, nil
	}
	vs, err := array(p, v)
	if err != nil {
		return nil, err
	}
	var out []IRI
	for n, e := range vs {
		ep := p
		if v.Kind() == '[' {
			ep = index(p, n)
		}
		if !present(e) {
			return nil, shape(ep, nil)
		}
		i, err := iriWith(ep, e, parse)
		if err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, nil
}

// timeOf reads an optional RFC 3339 time, in UTC to the whole second,
// whose year in UTC is from 0000 to 9999.
func timeOf(p string, v jsontext.Value) (time.Time, error) {
	s, err := str(p, v)
	if err != nil || s == "" && !present(v) {
		return time.Time{}, err
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, shape(p, err)
	}
	t = t.UTC().Truncate(time.Second)
	// RFC 3339 writes only the years 0000 to 9999; a time that leaves them
	// in UTC could not be written back.
	if y := t.Year(); y < 0 || y > 9999 {
		return time.Time{}, shape(p, nil)
	}
	return t, nil
}

// flagOf reads an optional boolean.
func flagOf(p string, v jsontext.Value) (Flag, error) {
	switch {
	case !present(v):
		return Unset, nil
	case v.Kind() == 't':
		return True, nil
	case v.Kind() == 'f':
		return False, nil
	default:
		return Unset, shape(p, nil)
	}
}

// typeOf reads a document's or an entry's type: a non-empty string, or an
// array of one.
func typeOf(p string, v jsontext.Value) (string, error) {
	if !present(v) {
		return "", shape(p, nil)
	}
	e, ep, err := one(p, v)
	if err != nil {
		return "", err
	}
	s, err := str(ep, e)
	if err != nil {
		return "", err
	}
	if s == "" {
		return "", shape(ep, nil)
	}
	return s, nil
}

// decodeDocument decodes the document v at p by its type.
func decodeDocument(p string, v jsontext.Value) (Document, error) {
	var w wireDoc
	if err := object(p, v, &w); err != nil {
		return nil, err
	}
	if len(w.AtID) > 0 {
		return nil, shape(member(p, "@id"), nil)
	}
	if len(w.AtType) > 0 {
		return nil, shape(member(p, "@type"), nil)
	}
	typ, err := typeOf(member(p, "type"), w.Type)
	if err != nil {
		return nil, err
	}
	id, err := iriOf(member(p, "id"), w.ID)
	if err != nil {
		return nil, err
	}
	switch {
	case actorType(typ):
		return decodeActor(p, &w, id, ActorType(typ))
	case activityType(typ):
		return decodeActivity(p, &w, id, ActivityType(typ))
	case objectType(typ):
		return decodeObject(p, &w, id, ObjectType(typ))
	case CollectionType(typ) == OrderedCollection:
		return decodeCollection(p, &w, id)
	default:
		return &Unknown{Type: typ, ID: id}, nil
	}
}

// decodeActor reads an actor's members.
func decodeActor(p string, w *wireDoc, id IRI, typ ActorType) (*Actor, error) {
	a := &Actor{ID: id, Type: typ}
	var err error
	for _, s := range []struct {
		name string
		v    jsontext.Value
		dst  *string
	}{
		{"preferredUsername", w.PreferredUsername, &a.PreferredUsername},
		{"name", w.Name, &a.Name},
		{"summary", w.Summary, &a.Summary},
		{"webfinger", w.Webfinger, &a.Webfinger},
	} {
		if *s.dst, err = str(member(p, s.name), s.v); err != nil {
			return nil, err
		}
	}
	for _, s := range []struct {
		name string
		v    jsontext.Value
		dst  *IRI
	}{
		{"url", w.URL, &a.URL},
		{"inbox", w.Inbox, &a.Inbox},
		{"outbox", w.Outbox, &a.Outbox},
		{"followers", w.Followers, &a.Followers},
		{"following", w.Following, &a.Following},
	} {
		if *s.dst, err = iriOf(member(p, s.name), s.v); err != nil {
			return nil, err
		}
	}
	for _, s := range []struct {
		name string
		v    jsontext.Value
		dst  *Flag
	}{
		{"discoverable", w.Discoverable, &a.Discoverable},
		{"indexable", w.Indexable, &a.Indexable},
		{"manuallyApprovesFollowers", w.ManuallyApprovesFollowers, &a.ManuallyApprovesFollowers},
	} {
		if *s.dst, err = flagOf(member(p, s.name), s.v); err != nil {
			return nil, err
		}
	}
	if a.Published, err = timeOf(member(p, "published"), w.Published); err != nil {
		return nil, err
	}
	if present(w.Endpoints) {
		var e wireEndpoints
		if err := object(member(p, "endpoints"), w.Endpoints, &e); err != nil {
			return nil, err
		}
		if a.SharedInbox, err = iriOf(member(p, "endpoints.sharedInbox"), e.SharedInbox); err != nil {
			return nil, err
		}
	}
	if a.PublicKey, err = decodeKey(member(p, "publicKey"), w.PublicKey); err != nil {
		return nil, err
	}
	if a.AttributionDomains, err = strList(member(p, "attributionDomains"), w.AttributionDomains); err != nil {
		return nil, err
	}
	if a.Attachment, err = decodeAttachment(member(p, "attachment"), w.Attachment); err != nil {
		return nil, err
	}
	return a, nil
}

// decodeKey reads an actor's publicKey, an object.
func decodeKey(p string, v jsontext.Value) (PublicKey, error) {
	if !present(v) {
		return PublicKey{}, nil
	}
	var w wireKey
	if err := object(p, v, &w); err != nil {
		return PublicKey{}, err
	}
	if len(w.AtID) > 0 {
		return PublicKey{}, shape(member(p, "@id"), nil)
	}
	var k PublicKey
	var err error
	if k.ID, err = iriOf(member(p, "id"), w.ID); err != nil {
		return PublicKey{}, err
	}
	if k.Owner, err = iriOf(member(p, "owner"), w.Owner); err != nil {
		return PublicKey{}, err
	}
	if k.PEM, err = str(member(p, "publicKeyPem"), w.PEM); err != nil {
		return PublicKey{}, err
	}
	return k, nil
}

// strList reads an optional list of strings: a string or an array of
// them. An empty list is nil.
func strList(p string, v jsontext.Value) ([]string, error) {
	if !present(v) {
		return nil, nil
	}
	vs, err := array(p, v)
	if err != nil {
		return nil, err
	}
	var out []string
	for n, e := range vs {
		ep := p
		if v.Kind() == '[' {
			ep = index(p, n)
		}
		if !present(e) {
			return nil, shape(ep, nil)
		}
		s, err := str(ep, e)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

// entries reads an optional list of objects, an object or an array of
// them, and returns each with its path and its type. An empty list is nil.
func entries(p string, v jsontext.Value) ([]wireEntry, []string, []string, error) {
	if !present(v) {
		return nil, nil, nil, nil
	}
	vs, err := array(p, v)
	if err != nil {
		return nil, nil, nil, err
	}
	var ws []wireEntry
	var paths, types []string
	for n, e := range vs {
		ep := p
		if v.Kind() == '[' {
			ep = index(p, n)
		}
		var w wireEntry
		if err := object(ep, e, &w); err != nil {
			return nil, nil, nil, err
		}
		if len(w.AtType) > 0 {
			return nil, nil, nil, shape(member(ep, "@type"), nil)
		}
		typ, err := typeOf(member(ep, "type"), w.Type)
		if err != nil {
			return nil, nil, nil, err
		}
		ws = append(ws, w)
		paths = append(paths, ep)
		types = append(types, typ)
	}
	return ws, paths, types, nil
}

// decodeAttachment reads an actor's profile fields. Entries of other types
// than PropertyValue are left out.
func decodeAttachment(p string, v jsontext.Value) ([]PropertyValue, error) {
	ws, paths, types, err := entries(p, v)
	if err != nil {
		return nil, err
	}
	var out []PropertyValue
	for n, w := range ws {
		if types[n] != "PropertyValue" {
			continue
		}
		var f PropertyValue
		if f.Name, err = str(member(paths[n], "name"), w.Name); err != nil {
			return nil, err
		}
		if f.Value, err = str(member(paths[n], "value"), w.Value); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, nil
}

// decodeTags reads an object's hashtags and mentions. Entries of other
// types, such as Mastodon's Emoji, are left out.
func decodeTags(p string, v jsontext.Value) ([]Tag, error) {
	ws, paths, types, err := entries(p, v)
	if err != nil {
		return nil, err
	}
	var out []Tag
	for n, w := range ws {
		typ := TagType(types[n])
		if typ != Hashtag && typ != Mention {
			continue
		}
		t := Tag{Type: typ}
		if t.Href, err = iriOf(member(paths[n], "href"), w.Href); err != nil {
			return nil, err
		}
		if t.Name, err = str(member(paths[n], "name"), w.Name); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, nil
}

// decodeActivity reads an activity's members.
func decodeActivity(p string, w *wireDoc, id IRI, typ ActivityType) (*Activity, error) {
	a := &Activity{ID: id, Type: typ}
	var err error
	if a.Actor, err = iriOf(member(p, "actor"), w.Actor); err != nil {
		return nil, err
	}
	if a.To, err = iriList(member(p, "to"), w.To, addressee); err != nil {
		return nil, err
	}
	if a.CC, err = iriList(member(p, "cc"), w.CC, addressee); err != nil {
		return nil, err
	}
	if a.Published, err = timeOf(member(p, "published"), w.Published); err != nil {
		return nil, err
	}
	op := member(p, "object")
	if typ == FlagActivity {
		if a.Objects, err = iriList(op, w.Object, ParseIRI); err != nil {
			return nil, err
		}
		if a.Content, err = str(member(p, "content"), w.Content); err != nil {
			return nil, err
		}
		return a, nil
	}
	if !present(w.Object) {
		return a, nil
	}
	v, vp, err := one(op, w.Object)
	if err != nil {
		return nil, err
	}
	if v.Kind() == '{' {
		d, err := decodeDocument(vp, v)
		if err != nil {
			return nil, err
		}
		a.Object = Embedded{Doc: d}
		return a, nil
	}
	if !present(v) {
		return nil, shape(vp, nil)
	}
	i, err := iriOf(vp, v)
	if err != nil {
		return nil, err
	}
	a.Object = Link{IRI: i}
	return a, nil
}

// decodeObject reads a post's members.
func decodeObject(p string, w *wireDoc, id IRI, typ ObjectType) (*Object, error) {
	o := &Object{ID: id, Type: typ}
	var err error
	if o.AttributedTo, err = decodeAttributedTo(p, w); err != nil {
		return nil, err
	}
	for _, s := range []struct {
		name string
		v    jsontext.Value
		dst  *string
	}{
		{"name", w.Name, &o.Name},
		{"summary", w.Summary, &o.Summary},
		{"content", w.Content, &o.Content},
	} {
		if *s.dst, err = str(member(p, s.name), s.v); err != nil {
			return nil, err
		}
	}
	if err = readContentMap(p, w, o); err != nil {
		return nil, err
	}
	if o.URL, err = iriOf(member(p, "url"), w.URL); err != nil {
		return nil, err
	}
	if o.Published, err = timeOf(member(p, "published"), w.Published); err != nil {
		return nil, err
	}
	if o.Updated, err = timeOf(member(p, "updated"), w.Updated); err != nil {
		return nil, err
	}
	if o.To, err = iriList(member(p, "to"), w.To, addressee); err != nil {
		return nil, err
	}
	if o.CC, err = iriList(member(p, "cc"), w.CC, addressee); err != nil {
		return nil, err
	}
	if o.Tag, err = decodeTags(member(p, "tag"), w.Tag); err != nil {
		return nil, err
	}
	if err = readPreview(p, w, o); err != nil {
		return nil, err
	}
	if o.Quote, err = decodeQuote(member(p, "interactionPolicy"), w.InteractionPolicy, o.AttributedTo); err != nil {
		return nil, err
	}
	former, err := str(member(p, "formerType"), w.FormerType)
	if err != nil {
		return nil, err
	}
	if objectType(former) {
		o.FormerType = ObjectType(former)
	}
	return o, nil
}

// decodeAttributedTo reads a post's attributedTo, which is one IRI when
// present, and the zero IRI when absent.
func decodeAttributedTo(p string, w *wireDoc) (IRI, error) {
	if !present(w.AttributedTo) {
		return IRI{}, nil
	}
	v, vp, err := one(member(p, "attributedTo"), w.AttributedTo)
	if err != nil {
		return IRI{}, err
	}
	if !present(v) {
		return IRI{}, shape(vp, nil)
	}
	return iriOf(vp, v)
}

// readContentMap sets o's contentMap from w, and leaves it nil when w has
// none or an empty one.
func readContentMap(p string, w *wireDoc, o *Object) error {
	if !present(w.ContentMap) {
		return nil
	}
	if err := object(member(p, "contentMap"), w.ContentMap, &o.ContentMap); err != nil {
		return err
	}
	if len(o.ContentMap) == 0 {
		o.ContentMap = nil
	}
	return nil
}

// readPreview sets o's preview from w, which is itself a post, and leaves
// it nil when w has none.
func readPreview(p string, w *wireDoc, o *Object) error {
	if !present(w.Preview) {
		return nil
	}
	pp := member(p, "preview")
	if w.Preview.Kind() != '{' {
		return shape(pp, nil)
	}
	d, err := decodeDocument(pp, w.Preview)
	if err != nil {
		return err
	}
	prev, ok := d.(*Object)
	if !ok {
		return shape(member(pp, "type"), nil)
	}
	o.Preview = prev
	return nil
}

// decodeQuote reads an interactionPolicy's canQuote: QuoteAuthorOnly when
// its automatic approval names the author alone and it approves no one by
// hand, QuoteUnset otherwise.
func decodeQuote(p string, v jsontext.Value, author IRI) (QuotePolicy, error) {
	if !present(v) {
		return QuoteUnset, nil
	}
	var w wirePolicy
	if err := object(p, v, &w); err != nil {
		return QuoteUnset, err
	}
	if !present(w.CanQuote) {
		return QuoteUnset, nil
	}
	cp := member(p, "canQuote")
	var a wireApproval
	if err := object(cp, w.CanQuote, &a); err != nil {
		return QuoteUnset, err
	}
	auto, err := iriList(member(cp, "automaticApproval"), a.Automatic, addressee)
	if err != nil {
		return QuoteUnset, err
	}
	manual, err := iriList(member(cp, "manualApproval"), a.Manual, addressee)
	if err != nil {
		return QuoteUnset, err
	}
	if !author.IsZero() && len(auto) == 1 && auto[0] == author && len(manual) == 0 {
		return QuoteAuthorOnly, nil
	}
	return QuoteUnset, nil
}

// decodeCollection reads a collection's count, a non-negative integer.
func decodeCollection(p string, w *wireDoc, id IRI) (*Collection, error) {
	c := &Collection{ID: id, Type: OrderedCollection}
	if !present(w.TotalItems) {
		return c, nil
	}
	tp := member(p, "totalItems")
	if w.TotalItems.Kind() != '0' {
		return nil, shape(tp, nil)
	}
	n, err := strconv.ParseInt(string(w.TotalItems), 10, 0)
	if err != nil || n < 0 {
		return nil, shape(tp, err)
	}
	c.TotalItems = int(n)
	return c, nil
}

// actorType reports whether s names an ActorType.
func actorType(s string) bool {
	switch ActorType(s) {
	case Person, Service, Application, Group, Organization:
		return true
	}
	return false
}

// activityType reports whether s names an ActivityType.
func activityType(s string) bool {
	switch ActivityType(s) {
	case Create, Update, Delete, Follow, Accept, Reject, Undo, Like, Announce, Block, FlagActivity, QuoteRequest:
		return true
	}
	return false
}

// objectType reports whether s names an ObjectType.
func objectType(s string) bool {
	switch ObjectType(s) {
	case Note, Article, Tombstone:
		return true
	}
	return false
}
