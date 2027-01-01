// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package activitypub_test

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/activitypub"
)

// pemOf reads a sample's publicKey.publicKeyPem, below the members named
// by path, with the standard decoder, so the expected key does not depend
// on the code under test.
func pemOf(t *testing.T, data []byte, path ...string) string {
	t.Helper()
	type key struct {
		PEM string `json:"publicKeyPem"`
	}
	type doc struct {
		PublicKey key `json:"publicKey"`
		Object    struct {
			PublicKey key `json:"publicKey"`
		} `json:"object"`
	}
	var d doc
	if err := json.Unmarshal(data, &d); err != nil {
		t.Fatal(err)
	}
	if len(path) > 0 {
		return d.Object.PublicKey.PEM
	}
	return d.PublicKey.PEM
}

func TestDecodeTable(t *testing.T) {
	const (
		alice   = "https://mastodon.example/users/alice"
		turtle  = "https://gts.example/users/1happyturtle"
		blog    = "https://blog.example/users/b1"
		post    = "https://blog.example/users/b1/posts/p1/1"
		note    = "https://mastodon.example/users/alice/statuses/115000000000000001"
		content = `<p><span class="h-card" translate="no"><a href="https://blog.example/b1/" class="u-url mention">@<span>b1</span></a></span> Lovely post :blobcat: <a href="https://mastodon.example/tags/blogs" class="mention hashtag" rel="tag">#<span>blogs</span></a></p>`
	)
	mastodonPerson := read(t, "mastodon/person.json")
	mastodonUpdate := read(t, "mastodon/update-self.json")
	gtsPerson := read(t, "gotosocial/person.json")
	gtsKey := read(t, "gotosocial/main-key.json")

	samples := []struct {
		file string
		want activitypub.Document
	}{
		{"mastodon/person.json", &activitypub.Actor{
			ID:                        iri(t, alice),
			Type:                      activitypub.Person,
			PreferredUsername:         "alice",
			Name:                      "Alice",
			Summary:                   "<p>Reads blogs.</p>",
			Webfinger:                 "alice@mastodon.example",
			URL:                       iri(t, "https://mastodon.example/@alice"),
			Inbox:                     iri(t, alice+"/inbox"),
			Outbox:                    iri(t, alice+"/outbox"),
			Followers:                 iri(t, alice+"/followers"),
			Following:                 iri(t, alice+"/following"),
			SharedInbox:               iri(t, "https://mastodon.example/inbox"),
			PublicKey:                 activitypub.PublicKey{ID: iri(t, alice+"#main-key"), Owner: iri(t, alice), PEM: pemOf(t, mastodonPerson)},
			Published:                 at(t, "2026-03-04T00:00:00Z"),
			Discoverable:              activitypub.True,
			Indexable:                 activitypub.False,
			ManuallyApprovesFollowers: activitypub.False,
			Attachment: []activitypub.PropertyValue{{
				Name:  "Website",
				Value: `<a href="https://alice.example" rel="me nofollow noopener" target="_blank">alice.example</a>`,
			}},
		}},
		{"mastodon/create-note.json", &activitypub.Activity{
			ID:        iri(t, note+"/activity"),
			Type:      activitypub.Create,
			Actor:     iri(t, alice),
			To:        iris(t, activitypub.Public),
			CC:        iris(t, alice+"/followers", blog),
			Published: at(t, "2026-12-05T09:30:12Z"),
			Object: activitypub.Embedded{Doc: &activitypub.Object{
				ID:           iri(t, note),
				Type:         activitypub.Note,
				AttributedTo: iri(t, alice),
				Content:      content,
				ContentMap:   map[string]string{"en": content},
				URL:          iri(t, "https://mastodon.example/@alice/115000000000000001"),
				Published:    at(t, "2026-12-05T09:30:12Z"),
				To:           iris(t, activitypub.Public),
				CC:           iris(t, alice+"/followers", blog),
				Tag: []activitypub.Tag{
					{Type: activitypub.Mention, Href: iri(t, blog), Name: "@b1@blog.example"},
					{Type: activitypub.Hashtag, Href: iri(t, "https://mastodon.example/tags/blogs"), Name: "#blogs"},
				},
			}},
		}},
		{"mastodon/like.json", &activitypub.Activity{
			ID:     iri(t, alice+"#likes/42"),
			Type:   activitypub.Like,
			Actor:  iri(t, alice),
			Object: activitypub.Link{IRI: iri(t, post)},
		}},
		{"mastodon/announce.json", &activitypub.Activity{
			ID:        iri(t, "https://mastodon.example/users/alice/statuses/115000000000000002/activity"),
			Type:      activitypub.Announce,
			Actor:     iri(t, alice),
			Object:    activitypub.Link{IRI: iri(t, post)},
			To:        iris(t, activitypub.Public),
			CC:        iris(t, blog, alice+"/followers"),
			Published: at(t, "2026-12-05T10:00:00Z"),
		}},
		{"mastodon/undo-follow.json", &activitypub.Activity{
			ID:    iri(t, alice+"#follows/7/undo"),
			Type:  activitypub.Undo,
			Actor: iri(t, alice),
			Object: activitypub.Embedded{Doc: &activitypub.Activity{
				ID:     iri(t, "https://mastodon.example/5d2c6e1a-7f40-4f7e-9d0e-0d1f2c3b4a59"),
				Type:   activitypub.Follow,
				Actor:  iri(t, alice),
				Object: activitypub.Link{IRI: iri(t, blog)},
			}},
		}},
		{"mastodon/delete-self.json", &activitypub.Activity{
			ID:     iri(t, alice+"#delete"),
			Type:   activitypub.Delete,
			Actor:  iri(t, alice),
			Object: activitypub.Link{IRI: iri(t, alice)},
			To:     iris(t, activitypub.Public),
		}},
		{"mastodon/update-self.json", &activitypub.Activity{
			ID:    iri(t, alice+"#updates/1765000000"),
			Type:  activitypub.Update,
			Actor: iri(t, alice),
			To:    iris(t, activitypub.Public),
			Object: activitypub.Embedded{Doc: &activitypub.Actor{
				ID:                        iri(t, alice),
				Type:                      activitypub.Person,
				PreferredUsername:         "alice",
				Name:                      "Alice B.",
				Summary:                   "<p>Reads blogs.</p>",
				URL:                       iri(t, "https://mastodon.example/@alice"),
				Inbox:                     iri(t, alice+"/inbox"),
				Outbox:                    iri(t, alice+"/outbox"),
				Followers:                 iri(t, alice+"/followers"),
				Following:                 iri(t, alice+"/following"),
				SharedInbox:               iri(t, "https://mastodon.example/inbox"),
				PublicKey:                 activitypub.PublicKey{ID: iri(t, alice+"#main-key"), Owner: iri(t, alice), PEM: pemOf(t, mastodonUpdate, "object")},
				Published:                 at(t, "2026-03-04T00:00:00Z"),
				Discoverable:              activitypub.True,
				Indexable:                 activitypub.False,
				ManuallyApprovesFollowers: activitypub.False,
			}},
		}},
		{"mastodon/flag.json", &activitypub.Activity{
			ID:      iri(t, "https://mastodon.example/0b8b4f5e-1e4c-4f1a-9a39-4c8b2b5d6e7f"),
			Type:    activitypub.FlagActivity,
			Actor:   iri(t, "https://mastodon.example/actor"),
			Objects: iris(t, blog, post),
			Content: "Report comment",
		}},
		{"mastodon/quote-request.json", &activitypub.Activity{
			ID:     iri(t, "https://mastodon.example/users/alice/quote_requests/9"),
			Type:   activitypub.QuoteRequest,
			Actor:  iri(t, alice),
			Object: activitypub.Link{IRI: iri(t, post)},
		}},
		{"gotosocial/person.json", &activitypub.Actor{
			ID:                        iri(t, turtle),
			Type:                      activitypub.Person,
			PreferredUsername:         "1happyturtle",
			Name:                      "happy little turtle :3",
			Summary:                   "<p>i post about things that concern me</p>",
			URL:                       iri(t, "https://gts.example/@1happyturtle"),
			Inbox:                     iri(t, turtle+"/inbox"),
			Outbox:                    iri(t, turtle+"/outbox"),
			Followers:                 iri(t, turtle+"/followers"),
			Following:                 iri(t, turtle+"/following"),
			PublicKey:                 activitypub.PublicKey{ID: iri(t, turtle+"/main-key"), Owner: iri(t, turtle), PEM: pemOf(t, gtsPerson)},
			Published:                 at(t, "2026-02-10T08:00:00Z"),
			Discoverable:              activitypub.False,
			Indexable:                 activitypub.False,
			ManuallyApprovesFollowers: activitypub.True,
			Attachment: []activitypub.PropertyValue{
				{Name: "should you follow me?", Value: "maybe!"},
				{Name: "age", Value: "120"},
			},
		}},
		{"gotosocial/main-key.json", &activitypub.Actor{
			ID:                iri(t, turtle),
			Type:              activitypub.Person,
			PreferredUsername: "1happyturtle",
			PublicKey:         activitypub.PublicKey{ID: iri(t, turtle+"/main-key"), Owner: iri(t, turtle), PEM: pemOf(t, gtsKey)},
		}},
		{"gotosocial/follow.json", &activitypub.Activity{
			ID:     iri(t, turtle+"/follow/01JEXAMPLEFOLLOW0000000000"),
			Type:   activitypub.Follow,
			Actor:  iri(t, turtle),
			Object: activitypub.Link{IRI: iri(t, blog)},
			To:     iris(t, blog),
		}},
		{"gotosocial/like.json", &activitypub.Activity{
			ID:     iri(t, turtle+"/liked/01JEXAMPLELIKE00000000000000"),
			Type:   activitypub.Like,
			Actor:  iri(t, turtle),
			Object: activitypub.Link{IRI: iri(t, post)},
			To:     iris(t, blog),
		}},
		{"gotosocial/flag.json", &activitypub.Activity{
			ID:      iri(t, "https://gts.example/reports/01JEXAMPLEREPORT00000000000"),
			Type:    activitypub.FlagActivity,
			Actor:   iri(t, "https://gts.example/users/gts.example"),
			Objects: iris(t, blog, post),
			Content: "Spam links in every post",
		}},
		{"gotosocial/undo.json", &activitypub.Activity{
			ID:    iri(t, turtle+"/follow/01JEXAMPLEFOLLOW0000000000/undo"),
			Type:  activitypub.Undo,
			Actor: iri(t, turtle),
			To:    iris(t, blog),
			Object: activitypub.Embedded{Doc: &activitypub.Activity{
				ID:     iri(t, turtle+"/follow/01JEXAMPLEFOLLOW0000000000"),
				Type:   activitypub.Follow,
				Actor:  iri(t, turtle),
				Object: activitypub.Link{IRI: iri(t, blog)},
				To:     iris(t, blog),
			}},
		}},
		{"shapes/emoji-react.json", &activitypub.Unknown{
			Type: "EmojiReact",
			ID:   iri(t, "https://misskey.example/likes/9xyz"),
		}},
		{"shapes/public-short-forms.json", &activitypub.Activity{
			ID:     iri(t, "https://a.example/announces/1"),
			Type:   activitypub.Announce,
			Actor:  iri(t, "https://a.example/users/u"),
			Object: activitypub.Link{IRI: iri(t, post)},
			To:     iris(t, activitypub.Public, activitypub.Public),
			CC:     iris(t, activitypub.Public, "https://a.example/users/u/followers"),
		}},
		{"shapes/tag-emoji.json", &activitypub.Object{
			ID:           iri(t, "https://a.example/notes/1"),
			Type:         activitypub.Note,
			AttributedTo: iri(t, "https://a.example/users/u"),
			Content:      "<p>:blobcat: #blogs</p>",
			Tag: []activitypub.Tag{
				{Type: activitypub.Hashtag, Href: iri(t, "https://a.example/tags/blogs"), Name: "#blogs"},
			},
		}},
		{"shapes/unknown-with-create.json", &activitypub.Unknown{
			Type: "Bite",
			ID:   iri(t, "https://a.example/things/1"),
		}},
	}
	for _, s := range samples {
		t.Run(s.file, func(t *testing.T) {
			got, err := activitypub.Decode(read(t, s.file), activitypub.InboxLimits())
			if err != nil {
				t.Fatalf("Decode: %v", err)
			}
			if !reflect.DeepEqual(got, s.want) {
				t.Errorf("Decode:\n got %#v\nwant %#v", got, s.want)
			}
		})
	}

	refusals := []struct {
		name string
		data []byte
		err  error
		path string // for ErrShape: the path the *ShapeError names
	}{
		{"257 KiB", padded(257 << 10), activitypub.ErrTooLarge, ""},
		{"256 KiB and 1 byte", padded(256<<10 + 1), activitypub.ErrTooLarge, ""},
		{"33 levels", nested(33), activitypub.ErrTooDeep, ""},
		{"10,000 levels", []byte(strings.Repeat("[", 10000)), activitypub.ErrTooDeep, ""},
		{"1,001 items", items(1001), activitypub.ErrTooMany, ""},
		{"100,000 items", items(100000), activitypub.ErrTooMany, ""},
		{"duplicate id", read(t, "shapes/duplicate-id.json"), activitypub.ErrDuplicate, ""},
		{"duplicate id in object", read(t, "shapes/duplicate-id-in-object.json"), activitypub.ErrDuplicate, ""},
		{"type as an object", read(t, "shapes/type-as-object.json"), activitypub.ErrShape, "type"},
		{"object as an array of 2 on a Like", read(t, "shapes/object-two.json"), activitypub.ErrShape, "object"},
		{"actor as a number", read(t, "shapes/actor-number.json"), activitypub.ErrShape, "actor"},
		{"@id for id", read(t, "shapes/at-id.json"), activitypub.ErrShape, "@id"},
		{"http inbox", read(t, "shapes/http-inbox.json"), activitypub.ErrShape, "inbox"},
		{"number past int64", read(t, "shapes/number-past-int64.json"), activitypub.ErrShape, "totalItems"},
		{"negative count", []byte(`{"type":"OrderedCollection","totalItems":-1}`), activitypub.ErrShape, "totalItems"},
		{"fractional count", []byte(`{"type":"OrderedCollection","totalItems":1.5}`), activitypub.ErrShape, "totalItems"},
		{"trailing data", read(t, "shapes/trailing.raw"), activitypub.ErrNotJSON, ""},
		{"invalid UTF-8", read(t, "shapes/invalid-utf8.raw"), activitypub.ErrNotJSON, ""},
		{"empty", nil, activitypub.ErrNotJSON, ""},
		{"Flag object as a number", []byte(`{"type":"Flag","actor":"https://a.example/actor","object":[1]}`), activitypub.ErrShape, "object[0]"},
		{"Flag object as an http IRI", []byte(`{"type":"Flag","actor":"https://a.example/actor","object":["http://blog.example/users/b1"]}`), activitypub.ErrShape, "object[0]"},
		{"not an object", []byte(`["Like"]`), activitypub.ErrShape, ""},
		{"no type", []byte(`{"id":"https://a.example/1"}`), activitypub.ErrShape, "type"},
	}
	for _, r := range refusals {
		t.Run(r.name, func(t *testing.T) {
			got, err := activitypub.Decode(r.data, activitypub.InboxLimits())
			if !errors.Is(err, r.err) {
				t.Fatalf("Decode = %#v, %v; want %v", got, err, r.err)
			}
			if got != nil {
				t.Errorf("Decode returned %#v with its error", got)
			}
			if !errors.Is(r.err, activitypub.ErrShape) {
				return
			}
			se, ok := errors.AsType[*activitypub.ShapeError](err)
			if !ok {
				t.Fatalf("error %v is not a *ShapeError", err)
			}
			if se.Path != r.path {
				t.Errorf("ShapeError.Path = %q, want %q", se.Path, r.path)
			}
		})
	}
}

// TestDecodeLimitsAreInclusive checks that a document exactly at each limit
// decodes, so the refusals above are of the first byte, level and item past
// it.
func TestDecodeLimitsAreInclusive(t *testing.T) {
	l := activitypub.InboxLimits()
	for name, data := range map[string][]byte{
		"256 KiB":     padded(256 << 10),
		"32 levels":   nested(32),
		"1,000 items": items(1000),
	} {
		t.Run(name, func(t *testing.T) {
			got, err := activitypub.Decode(data, l)
			if err != nil {
				t.Fatalf("Decode: %v", err)
			}
			if _, ok := got.(*activitypub.Unknown); !ok {
				t.Errorf("Decode = %#v, want an *Unknown", got)
			}
		})
	}
}

// TestDecodeZeroLimitsAdmitNothing checks the designed zero value of Limits.
func TestDecodeZeroLimitsAdmitNothing(t *testing.T) {
	if _, err := activitypub.Decode(read(t, "mastodon/like.json"), activitypub.Limits{}); err == nil {
		t.Fatal("Decode with zero Limits accepted a document")
	}
}

// unknownOf is a document of an unknown type whose member x holds raw.
func unknownOf(raw string) []byte {
	return []byte(`{"type":"Bite","id":"https://a.example/1","x":` + raw + `}`)
}

// padded is an unknown document of exactly n bytes.
func padded(n int) []byte {
	head := unknownOf(`"`)
	pad := n - len(head) - len(`"}`)
	var b bytes.Buffer
	b.Write(head)
	b.WriteString(strings.Repeat("a", pad))
	b.WriteString(`"}`)
	return b.Bytes()
}

// nested is an unknown document whose levels, its own object included,
// number n.
func nested(n int) []byte {
	return unknownOf(strings.Repeat("[", n-1) + strings.Repeat("]", n-1))
}

// items is an unknown document with an array of n items.
func items(n int) []byte {
	return unknownOf("[" + strings.TrimSuffix(strings.Repeat("0,", n), ",") + "]")
}

func TestTypeAsArrayAndAsString(t *testing.T) {
	const person = `"id":"https://a.example/u","preferredUsername":"u"`
	asString, err := activitypub.Decode([]byte(`{"type":"Person",`+person+`}`), activitypub.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	asArray, err := activitypub.Decode([]byte(`{"type":["Person"],`+person+`}`), activitypub.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(asString, asArray) {
		t.Errorf("type as a string gives %#v, as an array %#v", asString, asArray)
	}

	const like = `"type":"Like","id":"https://a.example/l","actor":"https://a.example/u","object":"https://b.example/p"`
	toString, err := activitypub.Decode([]byte(`{`+like+`,"to":"https://b.example/u","cc":"https://a.example/f"}`), activitypub.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	toArray, err := activitypub.Decode([]byte(`{`+like+`,"to":["https://b.example/u"],"cc":["https://a.example/f"]}`), activitypub.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(toString, toArray) {
		t.Errorf("to as a string gives %#v, as an array %#v", toString, toArray)
	}
	a, ok := toString.(*activitypub.Activity)
	if !ok || len(a.To) != 1 || a.To[0].String() != "https://b.example/u" {
		t.Errorf("to as a string decodes to %#v", toString)
	}

	if _, err := activitypub.Decode([]byte(`{"type":["Person","Service"],`+person+`}`), activitypub.DefaultLimits()); !errors.Is(err, activitypub.ErrShape) {
		t.Errorf("type as an array of two: %v, want ErrShape", err)
	}
}

func TestUnknownMembersAreIgnored(t *testing.T) {
	const like = `"type":"Like","id":"https://a.example/l","actor":"https://a.example/u","object":"https://b.example/p"`
	plain, err := activitypub.Decode([]byte(`{`+like+`}`), activitypub.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	extra, err := activitypub.Decode([]byte(`{`+like+`,"inbox":5,"preferredUsername":[],"x":{"y":[1,2,{"z":null}]},"ID":"no","Type":"Note"}`), activitypub.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(plain, extra) {
		t.Errorf("unknown members changed the result:\n%#v\n%#v", plain, extra)
	}
}

func TestPublicAddressingForms(t *testing.T) {
	got, err := activitypub.Decode([]byte(`{"type":"Note","id":"https://a.example/n","to":["as:Public","Public"],"cc":"https://www.w3.org/ns/activitystreams#Public"}`), activitypub.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	o, ok := got.(*activitypub.Object)
	if !ok {
		t.Fatalf("Decode = %#v", got)
	}
	for _, i := range append(o.To, o.CC...) {
		if i.String() != activitypub.Public {
			t.Errorf("address %q, want %q", i, activitypub.Public)
		}
	}
	if len(o.To) != 2 || len(o.CC) != 1 {
		t.Errorf("To %v, CC %v", o.To, o.CC)
	}
}

func TestQuotePolicyDecodes(t *testing.T) {
	const head = `"type":"Note","id":"https://a.example/n","attributedTo":"https://a.example/u"`
	for _, c := range []struct {
		policy string
		want   activitypub.QuotePolicy
	}{
		{`{"canQuote":{"automaticApproval":["https://a.example/u"]}}`, activitypub.QuoteAuthorOnly},
		{`{"canQuote":{"automaticApproval":"https://a.example/u"}}`, activitypub.QuoteAuthorOnly},
		{`{"canQuote":{"automaticApproval":["https://www.w3.org/ns/activitystreams#Public"]}}`, activitypub.QuoteUnset},
		{`{"canQuote":{"automaticApproval":["https://a.example/u"],"manualApproval":["https://www.w3.org/ns/activitystreams#Public"]}}`, activitypub.QuoteUnset},
		{`{"canLike":{"automaticApproval":["https://a.example/u"]}}`, activitypub.QuoteUnset},
	} {
		got, err := activitypub.Decode([]byte(`{`+head+`,"interactionPolicy":`+c.policy+`}`), activitypub.DefaultLimits())
		if err != nil {
			t.Fatalf("%s: %v", c.policy, err)
		}
		if o, ok := got.(*activitypub.Object); !ok || o.Quote != c.want {
			t.Errorf("%s: %#v, want Quote %v", c.policy, got, c.want)
		}
	}
	if _, err := activitypub.Decode([]byte(`{`+head+`,"interactionPolicy":{"canQuote":"x"}}`), activitypub.DefaultLimits()); !errors.Is(err, activitypub.ErrShape) {
		t.Errorf("canQuote as a string: %v, want ErrShape", err)
	}
}

// TestCheckJSON checks the bounded first pass on its own: each limit and
// each refusal Decode makes before it reads a member.
func TestCheckJSON(t *testing.T) {
	l := activitypub.InboxLimits()
	for _, c := range []struct {
		name string
		data []byte
		err  error
	}{
		{"an object", []byte(`{"a":[1,{"b":null}]}`), nil},
		{"an array", []byte(`[1,2]`), nil},
		{"a string", []byte(`"x"`), nil},
		{"257 KiB", padded(257 << 10), activitypub.ErrTooLarge},
		{"33 levels", nested(33), activitypub.ErrTooDeep},
		{"1,001 items", items(1001), activitypub.ErrTooMany},
		{"a duplicate at depth", []byte(`{"a":[{"b":1,"b":2}]}`), activitypub.ErrDuplicate},
		{"two values", []byte(`{} {}`), activitypub.ErrNotJSON},
		{"nothing", []byte(" "), activitypub.ErrNotJSON},
		{"invalid UTF-8", []byte("\"\xff\""), activitypub.ErrNotJSON},
		{"unterminated", []byte(`{"a":`), activitypub.ErrNotJSON},
	} {
		if err := activitypub.CheckJSON(c.data, l); !errors.Is(err, c.err) || (c.err == nil) != (err == nil) {
			t.Errorf("%s: CheckJSON = %v, want %v", c.name, err, c.err)
		}
	}
}
