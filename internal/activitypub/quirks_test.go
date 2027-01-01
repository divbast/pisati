// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package activitypub_test

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"reflect"
	"testing"

	"github.com/pisati-platform/pisati/internal/activitypub"
)

// TestFedifyQuirks runs each document of Fedify's list of interoperability
// workarounds (testdata/fedify/quirks.json) through Decode. Each either
// decodes as the workaround's note says a receiver should read it, or is
// refused by a rule of this package, named in the row.
func TestFedifyQuirks(t *testing.T) {
	var list struct {
		Quirks []struct {
			Name     string         `json:"name"`
			Document jsontext.Value `json:"document"`
		} `json:"quirks"`
	}
	if err := json.Unmarshal(read(t, "fedify/quirks.json"), &list); err != nil {
		t.Fatal(err)
	}
	public := iri(t, activitypub.Public)
	want := map[string]struct {
		doc    activitypub.Document
		err    error
		path   string
		reason string
	}{
		"public-audience-curies": {doc: &activitypub.Object{
			ID: iri(t, "https://example.com/notes/1"), Type: activitypub.Note,
			To: []activitypub.IRI{public}, CC: []activitypub.IRI{public, iri(t, "https://example.com/bob")},
		}, reason: "to and cc read both CURIE forms as the public collection; bto, bcc and audience are not read"},
		"public-audience-full-uri": {doc: &activitypub.Object{
			ID: iri(t, "https://example.com/notes/3"), Type: activitypub.Note, To: []activitypub.IRI{public},
		}, reason: "the full URI is the public collection"},
		"public-audience-name-untouched": {doc: &activitypub.Object{
			ID: iri(t, "https://example.com/notes/4"), Type: activitypub.Note, Name: "as:Public", To: []activitypub.IRI{public},
		}, reason: "only addressing reads the CURIE; a name is text"},
		"relay-follow-public": {
			err: activitypub.ErrShape, path: "object",
			reason: "an object must be an https IRI or a document; the public collection is an audience, never an object",
		},
		"pathological-nesting": {
			err:    activitypub.ErrTooDeep,
			reason: "the depth limit refuses the document before any member is read",
		},
		"proto-member": {doc: &activitypub.Object{
			ID: iri(t, "https://example.com/notes/proto-pollution"), Type: activitypub.Note, To: []activitypub.IRI{public},
		}, reason: "an unknown member is ignored, whatever its name"},
		"attachment-singleton": {
			doc:    &activitypub.Unknown{Type: "Collection"},
			reason: "a Collection is not a type this package models; actor attachments are read as a scalar or an array (TestAttachmentScalarOrArray)",
		},
		"activity-without-id": {
			err: activitypub.ErrShape, path: "actor",
			reason: "an http IRI is refused; TestActivityWithoutID reads the same document over https",
		},
		"inline-actor": {
			err: activitypub.ErrShape, path: "id",
			reason: "an http IRI is refused; TestInlineActorIsRefused reads the same document over https",
		},
	}
	if len(list.Quirks) != len(want) {
		t.Errorf("the list holds %d quirks, the table %d", len(list.Quirks), len(want))
	}
	for _, q := range list.Quirks {
		t.Run(q.Name, func(t *testing.T) {
			w, ok := want[q.Name]
			if !ok {
				t.Fatal("no expectation for this quirk")
			}
			got, err := activitypub.Decode(q.Document, activitypub.InboxLimits())
			if w.err != nil {
				if !errors.Is(err, w.err) {
					t.Fatalf("Decode = %#v, %v; want %v (%s)", got, err, w.err, w.reason)
				}
				if w.path != "" {
					se, ok := errors.AsType[*activitypub.ShapeError](err)
					if !ok || se.Path != w.path {
						t.Errorf("Decode: %v; want a shape error at %q (%s)", err, w.path, w.reason)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("Decode: %v (%s)", err, w.reason)
			}
			if !reflect.DeepEqual(got, w.doc) {
				t.Errorf("Decode:\n got %#v\nwant %#v (%s)", got, w.doc, w.reason)
			}
		})
	}
}

// TestActivityWithoutID reads Fedify's id-less Follow over https: the
// activity decodes with no ID, which the caller treats as it chooses.
func TestActivityWithoutID(t *testing.T) {
	got, err := activitypub.Decode([]byte(`{"type":"Follow","actor":"https://example.com/actors/1","object":{"type":"Person","id":"https://example.com/actors/2","name":"Bob","preferredUsername":"bob"}}`), activitypub.InboxLimits())
	if err != nil {
		t.Fatal(err)
	}
	want := &activitypub.Activity{
		Type:  activitypub.Follow,
		Actor: iri(t, "https://example.com/actors/1"),
		Object: activitypub.Embedded{Doc: &activitypub.Actor{
			ID: iri(t, "https://example.com/actors/2"), Type: activitypub.Person, Name: "Bob", PreferredUsername: "bob",
		}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Decode:\n got %#v\nwant %#v", got, want)
	}
}

// TestInlineActorIsRefused reads Fedify's inline-actor Follow over https.
// An activity's actor must be an IRI: the key that signed the request is
// checked against it, and an embedded actor is a claim no one fetched.
func TestInlineActorIsRefused(t *testing.T) {
	_, err := activitypub.Decode([]byte(`{"id":"https://example.com/activities/1","type":"Follow","actor":{"type":"Person","id":"https://example.com/actors/1"},"object":"https://example.com/actors/2"}`), activitypub.InboxLimits())
	se, ok := errors.AsType[*activitypub.ShapeError](err)
	if !ok || se.Path != "actor" {
		t.Errorf("Decode: %v; want a shape error at actor", err)
	}
}

// TestAttachmentScalarOrArray checks that an actor's single profile field
// decodes alike as a scalar and as an array of one, and that entries of
// other types are left out.
func TestAttachmentScalarOrArray(t *testing.T) {
	const head = `"type":"Person","id":"https://a.example/u"`
	const field = `{"type":"PropertyValue","name":"n","value":"v"}`
	want := &activitypub.Actor{
		ID: iri(t, "https://a.example/u"), Type: activitypub.Person,
		Attachment: []activitypub.PropertyValue{{Name: "n", Value: "v"}},
	}
	for _, a := range []string{field, `[` + field + `]`, `[{"type":"Image","url":"https://a.example/i"},` + field + `]`} {
		got, err := activitypub.Decode([]byte(`{`+head+`,"attachment":`+a+`}`), activitypub.InboxLimits())
		if err != nil {
			t.Fatalf("%s: %v", a, err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s:\n got %#v\nwant %#v", a, got, want)
		}
	}
	if _, err := activitypub.Decode([]byte(`{`+head+`,"attachment":[{"type":"PropertyValue","name":1}]}`), activitypub.InboxLimits()); !errors.Is(err, activitypub.ErrShape) {
		t.Errorf("a field whose name is a number: %v, want ErrShape", err)
	}
}
