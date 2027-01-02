// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package activitypub

import (
	"bytes"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"encoding/pem"
	"errors"
	"fmt"
	"time"
)

// ErrKey is returned by PublicKey.RSA for a key it does not accept.
var ErrKey = errors.New("activitypub: not an accepted public key")

// RSA returns the key's RSA public key when its PEM holds exactly one
// public key block (PKIX "PUBLIC KEY" or PKCS #1 "RSA PUBLIC KEY", without
// headers) of an RSA key from minBits to maxBits bits. Anything else is an
// error wrapping ErrKey, which does not repeat the PEM.
func (k PublicKey) RSA(minBits, maxBits int) (*rsa.PublicKey, error) {
	if minBits > maxBits {
		return nil, fmt.Errorf("%w: no size allowed", ErrKey)
	}
	block, rest := pem.Decode([]byte(k.PEM))
	if block == nil || len(bytes.TrimSpace(rest)) > 0 || len(block.Headers) > 0 {
		return nil, fmt.Errorf("%w: not one PEM block", ErrKey)
	}
	var pub *rsa.PublicKey
	switch block.Type {
	case "PUBLIC KEY":
		key, err := x509.ParsePKIXPublicKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("%w: not a PKIX public key", ErrKey)
		}
		r, ok := key.(*rsa.PublicKey)
		if !ok {
			return nil, fmt.Errorf("%w: not an RSA key", ErrKey)
		}
		pub = r
	case "RSA PUBLIC KEY":
		r, err := x509.ParsePKCS1PublicKey(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("%w: not a PKCS #1 public key", ErrKey)
		}
		pub = r
	default:
		return nil, fmt.Errorf("%w: not a public key block", ErrKey)
	}
	if bits := pub.N.BitLen(); bits < minBits || bits > maxBits {
		return nil, fmt.Errorf("%w: %d bits", ErrKey, bits)
	}
	return pub, nil
}

// errEncode is wrapped by the errors Encode returns for a document it
// cannot write.
var errEncode = errors.New("activitypub: cannot encode")

// The shapes Encode writes, in the order of their members.
type (
	outActor struct {
		Context                   jsontext.Value `json:"@context,omitzero"`
		ID                        string         `json:"id,omitempty"`
		Type                      string         `json:"type"`
		PreferredUsername         string         `json:"preferredUsername,omitempty"`
		Webfinger                 string         `json:"webfinger,omitempty"`
		Name                      string         `json:"name,omitempty"`
		Summary                   string         `json:"summary,omitempty"`
		URL                       string         `json:"url,omitempty"`
		Inbox                     string         `json:"inbox,omitempty"`
		Outbox                    string         `json:"outbox,omitempty"`
		Followers                 string         `json:"followers,omitempty"`
		Following                 string         `json:"following,omitempty"`
		Endpoints                 *outEndpoints  `json:"endpoints,omitzero"`
		PublicKey                 *outKey        `json:"publicKey,omitzero"`
		Published                 time.Time      `json:"published,omitzero"`
		Discoverable              *bool          `json:"discoverable,omitzero"`
		Indexable                 *bool          `json:"indexable,omitzero"`
		ManuallyApprovesFollowers *bool          `json:"manuallyApprovesFollowers,omitzero"`
		AttributionDomains        []string       `json:"attributionDomains,omitempty"`
		Attachment                []outField     `json:"attachment,omitempty"`
	}
	outEndpoints struct {
		SharedInbox string `json:"sharedInbox"`
	}
	outKey struct {
		ID    string `json:"id,omitempty"`
		Owner string `json:"owner,omitempty"`
		PEM   string `json:"publicKeyPem,omitempty"`
	}
	outField struct {
		Type  string `json:"type"`
		Name  string `json:"name"`
		Value string `json:"value"`
	}
	outActivity struct {
		Context   jsontext.Value `json:"@context,omitzero"`
		ID        string         `json:"id,omitempty"`
		Type      string         `json:"type"`
		Actor     string         `json:"actor,omitempty"`
		Object    jsontext.Value `json:"object,omitzero"`
		Content   string         `json:"content,omitempty"`
		To        []string       `json:"to,omitempty"`
		CC        []string       `json:"cc,omitempty"`
		Published time.Time      `json:"published,omitzero"`
	}
	outObject struct {
		Context           jsontext.Value    `json:"@context,omitzero"`
		ID                string            `json:"id,omitempty"`
		Type              string            `json:"type"`
		FormerType        string            `json:"formerType,omitempty"`
		AttributedTo      string            `json:"attributedTo,omitempty"`
		Name              string            `json:"name,omitempty"`
		Summary           string            `json:"summary,omitempty"`
		Content           string            `json:"content,omitempty"`
		ContentMap        map[string]string `json:"contentMap,omitempty"`
		URL               string            `json:"url,omitempty"`
		Published         time.Time         `json:"published,omitzero"`
		Updated           time.Time         `json:"updated,omitzero"`
		To                []string          `json:"to,omitempty"`
		CC                []string          `json:"cc,omitempty"`
		Tag               []outTag          `json:"tag,omitempty"`
		Preview           jsontext.Value    `json:"preview,omitzero"`
		InteractionPolicy *outPolicy        `json:"interactionPolicy,omitzero"`
	}
	outTag struct {
		Type string `json:"type"`
		Href string `json:"href,omitempty"`
		Name string `json:"name,omitempty"`
	}
	outPolicy struct {
		CanQuote outApproval `json:"canQuote"`
	}
	outApproval struct {
		AutomaticApproval []string `json:"automaticApproval"`
	}
	outCollection struct {
		Context    jsontext.Value `json:"@context,omitzero"`
		ID         string         `json:"id,omitempty"`
		Type       string         `json:"type"`
		TotalItems int            `json:"totalItems"`
	}
	outUnknown struct {
		Context jsontext.Value `json:"@context,omitzero"`
		ID      string         `json:"id,omitempty"`
		Type    string         `json:"type"`
	}
)

// Encode writes d as JSON: its members in a fixed order, empty ones left
// out but a collection's count, the package's @context on the outermost
// document alone, and times in RFC 3339, in UTC, to the whole second. It
// refuses, with an error, a nil document, a type outside its kind's
// constants, a QuoteAuthorOnly without an author, a Flag's Object, Objects
// on another type, a time whose year in UTC is not from 0000 to 9999, and
// text that is not valid UTF-8.
func Encode(d Document) ([]byte, error) {
	return encodeDocument(d, jsontext.Value(documentContext))
}

// encodeDocument writes d with ctx as its @context; an embedded document
// gets none.
func encodeDocument(d Document, ctx jsontext.Value) ([]byte, error) {
	var v any
	var err error
	switch d := d.(type) {
	case *Actor:
		v, err = actorOut(d, ctx)
	case *Activity:
		v, err = activityOut(d, ctx)
	case *Object:
		v, err = objectOut(d, ctx)
	case *Collection:
		v, err = collectionOut(d, ctx)
	case *Unknown:
		v, err = unknownOut(d, ctx)
	case nil:
		err = fmt.Errorf("%w: no document", errEncode)
	default:
		err = fmt.Errorf("%w: a document of type %T", errEncode, d)
	}
	if err != nil {
		return nil, err
	}
	out, err := json.Marshal(v, json.Deterministic(true))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errEncode, err)
	}
	return out, nil
}

// errNil is the error for a nil document of a known kind.
func errNil(kind string) error {
	return fmt.Errorf("%w: a nil %s", errEncode, kind)
}

// errType is the error for a type outside its kind's constants.
func errType(kind, typ string) error {
	return fmt.Errorf("%w: %s type %q", errEncode, kind, typ)
}

// stamp returns t as documents carry every other time: in UTC, to the
// whole second.
func stamp(t time.Time) time.Time { return t.UTC().Truncate(time.Second) }

// stampMillis returns t as an object's updated carries it: in UTC, to the
// millisecond. Mastodon ignores an edit whose updated is not later than
// the last one's, and two edits can be saved within one second.
func stampMillis(t time.Time) time.Time { return t.UTC().Truncate(time.Millisecond) }

// strs writes a list of IRIs.
func strs(is []IRI) []string {
	if len(is) == 0 {
		return nil
	}
	out := make([]string, len(is))
	for n, i := range is {
		out[n] = i.String()
	}
	return out
}

// flagOut writes a Flag: nil for Unset.
func flagOut(f Flag) (*bool, error) {
	switch f {
	case Unset:
		return nil, nil //nolint:nilnil // nil is Unset: the member is left out, and no error happened
	case True:
		t := true
		return &t, nil
	case False:
		f := false
		return &f, nil
	default:
		return nil, fmt.Errorf("%w: flag %d", errEncode, f)
	}
}

func actorOut(a *Actor, ctx jsontext.Value) (*outActor, error) {
	if a == nil {
		return nil, errNil("actor")
	}
	if !actorType(string(a.Type)) {
		return nil, errType("actor", string(a.Type))
	}
	o := &outActor{
		Context:            ctx,
		ID:                 a.ID.String(),
		Type:               string(a.Type),
		PreferredUsername:  a.PreferredUsername,
		Webfinger:          a.Webfinger,
		Name:               a.Name,
		Summary:            a.Summary,
		URL:                a.URL.String(),
		Inbox:              a.Inbox.String(),
		Outbox:             a.Outbox.String(),
		Followers:          a.Followers.String(),
		Following:          a.Following.String(),
		Published:          stamp(a.Published),
		AttributionDomains: a.AttributionDomains,
	}
	if !a.SharedInbox.IsZero() {
		o.Endpoints = &outEndpoints{SharedInbox: a.SharedInbox.String()}
	}
	if k := a.PublicKey; !k.ID.IsZero() || !k.Owner.IsZero() || k.PEM != "" {
		o.PublicKey = &outKey{ID: k.ID.String(), Owner: k.Owner.String(), PEM: k.PEM}
	}
	var err error
	for _, f := range []struct {
		v   Flag
		dst **bool
	}{
		{a.Discoverable, &o.Discoverable},
		{a.Indexable, &o.Indexable},
		{a.ManuallyApprovesFollowers, &o.ManuallyApprovesFollowers},
	} {
		if *f.dst, err = flagOut(f.v); err != nil {
			return nil, err
		}
	}
	for _, f := range a.Attachment {
		o.Attachment = append(o.Attachment, outField{Type: "PropertyValue", Name: f.Name, Value: f.Value})
	}
	return o, nil
}

func activityOut(a *Activity, ctx jsontext.Value) (*outActivity, error) {
	if a == nil {
		return nil, errNil("activity")
	}
	if !activityType(string(a.Type)) {
		return nil, errType("activity", string(a.Type))
	}
	o := &outActivity{
		Context:   ctx,
		ID:        a.ID.String(),
		Type:      string(a.Type),
		Actor:     a.Actor.String(),
		To:        strs(a.To),
		CC:        strs(a.CC),
		Published: stamp(a.Published),
	}
	if a.Type == FlagActivity {
		if a.Object != nil {
			return nil, fmt.Errorf("%w: a Flag's objects are in Objects", errEncode)
		}
		if len(a.Objects) > 0 {
			b, err := json.Marshal(strs(a.Objects))
			if err != nil {
				return nil, fmt.Errorf("%w: %w", errEncode, err)
			}
			o.Object = b
		}
		o.Content = a.Content
		return o, nil
	}
	if len(a.Objects) > 0 || a.Content != "" {
		return nil, fmt.Errorf("%w: Objects or Content on a %s", errEncode, a.Type)
	}
	switch r := a.Object.(type) {
	case Link:
		b, err := json.Marshal(r.IRI.String())
		if err != nil {
			return nil, fmt.Errorf("%w: %w", errEncode, err)
		}
		o.Object = b
	case Embedded:
		b, err := encodeDocument(r.Doc, nil)
		if err != nil {
			return nil, err
		}
		o.Object = b
	case nil:
	}
	return o, nil
}

func objectOut(ob *Object, ctx jsontext.Value) (*outObject, error) {
	if ob == nil {
		return nil, errNil("object")
	}
	if !objectType(string(ob.Type)) {
		return nil, errType("object", string(ob.Type))
	}
	if ob.FormerType != "" && !objectType(string(ob.FormerType)) {
		return nil, errType("former", string(ob.FormerType))
	}
	o := &outObject{
		Context:      ctx,
		ID:           ob.ID.String(),
		Type:         string(ob.Type),
		FormerType:   string(ob.FormerType),
		AttributedTo: ob.AttributedTo.String(),
		Name:         ob.Name,
		Summary:      ob.Summary,
		Content:      ob.Content,
		ContentMap:   ob.ContentMap,
		URL:          ob.URL.String(),
		Published:    stamp(ob.Published),
		Updated:      stampMillis(ob.Updated),
		To:           strs(ob.To),
		CC:           strs(ob.CC),
	}
	for _, t := range ob.Tag {
		if t.Type != Hashtag && t.Type != Mention {
			return nil, errType("tag", string(t.Type))
		}
		o.Tag = append(o.Tag, outTag{Type: string(t.Type), Href: t.Href.String(), Name: t.Name})
	}
	if ob.Preview != nil {
		b, err := encodeDocument(ob.Preview, nil)
		if err != nil {
			return nil, err
		}
		o.Preview = b
	}
	switch ob.Quote {
	case QuoteUnset:
	case QuoteAuthorOnly:
		if ob.AttributedTo.IsZero() {
			return nil, fmt.Errorf("%w: a quote policy without an author", errEncode)
		}
		o.InteractionPolicy = &outPolicy{CanQuote: outApproval{AutomaticApproval: []string{ob.AttributedTo.String()}}}
	default:
		return nil, fmt.Errorf("%w: quote policy %d", errEncode, ob.Quote)
	}
	return o, nil
}

func collectionOut(c *Collection, ctx jsontext.Value) (*outCollection, error) {
	if c == nil {
		return nil, errNil("collection")
	}
	if c.Type != OrderedCollection {
		return nil, errType("collection", string(c.Type))
	}
	if c.TotalItems < 0 {
		return nil, fmt.Errorf("%w: a negative count", errEncode)
	}
	return &outCollection{Context: ctx, ID: c.ID.String(), Type: string(c.Type), TotalItems: c.TotalItems}, nil
}

func unknownOut(u *Unknown, ctx jsontext.Value) (*outUnknown, error) {
	if u == nil {
		return nil, errNil("unknown document")
	}
	if u.Type == "" {
		return nil, errType("unknown", "")
	}
	return &outUnknown{Context: ctx, ID: u.ID.String(), Type: u.Type}, nil
}
