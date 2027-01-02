// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package activitypub_test

import (
	"bytes"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/activitypub"
)

var update = flag.Bool("update", false, "rewrite the golden files from what Encode gives now")

const (
	goldenBlog = "https://blog.example/users/b1"
	goldenPost = "https://blog.example/users/b1/posts/p1/1"
	goldenKey  = "-----BEGIN PUBLIC KEY-----\nMIIBojANBgkqhkiG9w0BAQEFAAOCAY8AMIIBigKCAYEAexample\n-----END PUBLIC KEY-----\n"
)

// goldens are the documents TestEncodeGolden writes, each beside the name
// of its golden file under testdata/golden.
func goldens(t *testing.T) []struct {
	name string
	doc  activitypub.Document
} {
	t.Helper()
	content := `<p>The first paragraph, with <a href="https://blog.example/b1/tag/go" class="hashtag">#go</a> and <a href="https://mastodon.example/@alice" class="u-url mention">@alice@mastodon.example</a>.</p>`
	published := at(t, "2026-12-05T09:30:12Z")
	return []struct {
		name string
		doc  activitypub.Document
	}{
		{"actor", &activitypub.Actor{
			ID:                        iri(t, goldenBlog),
			Type:                      activitypub.Person,
			PreferredUsername:         "b1",
			Name:                      "A blog",
			Summary:                   "<p>What the blog is about.</p>",
			Webfinger:                 "b1@blog.example",
			URL:                       iri(t, "https://blog.example/b1/"),
			Inbox:                     iri(t, goldenBlog+"/inbox"),
			Outbox:                    iri(t, goldenBlog+"/outbox"),
			Followers:                 iri(t, goldenBlog+"/followers"),
			Following:                 iri(t, goldenBlog+"/following"),
			SharedInbox:               iri(t, "https://blog.example/inbox"),
			PublicKey:                 activitypub.PublicKey{ID: iri(t, goldenBlog+"#main-key"), Owner: iri(t, goldenBlog), PEM: goldenKey},
			Published:                 at(t, "2026-01-02T03:04:05Z"),
			Discoverable:              activitypub.True,
			Indexable:                 activitypub.True,
			ManuallyApprovesFollowers: activitypub.False,
			AttributionDomains:        []string{"blog.example"},
			Attachment: []activitypub.PropertyValue{{
				Name:  "Website",
				Value: `<a href="https://writer.example" rel="me">writer.example</a>`,
			}},
		}},
		{"create-article", &activitypub.Activity{
			ID:        iri(t, goldenPost+"#create"),
			Type:      activitypub.Create,
			Actor:     iri(t, goldenBlog),
			To:        iris(t, activitypub.Public),
			CC:        iris(t, goldenBlog+"/followers", "https://mastodon.example/users/alice"),
			Published: published,
			Object: activitypub.Embedded{Doc: &activitypub.Object{
				ID:           iri(t, goldenPost),
				Type:         activitypub.Article,
				AttributedTo: iri(t, goldenBlog),
				Name:         "A title",
				Summary:      "What the post says, in short.",
				Content:      content,
				ContentMap:   map[string]string{"en": content},
				URL:          iri(t, "https://blog.example/b1/a-title"),
				Published:    published,
				Updated:      at(t, "2026-12-06T10:00:00Z"),
				To:           iris(t, activitypub.Public),
				CC:           iris(t, goldenBlog+"/followers", "https://mastodon.example/users/alice"),
				Tag: []activitypub.Tag{
					{Type: activitypub.Hashtag, Href: iri(t, "https://blog.example/b1/tag/go"), Name: "#go"},
					{Type: activitypub.Mention, Href: iri(t, "https://mastodon.example/users/alice"), Name: "@alice@mastodon.example"},
				},
				Preview: &activitypub.Object{
					Type:    activitypub.Note,
					Content: "<p><strong>A title</strong></p><p>What the post says, in short.</p>",
				},
				Quote: activitypub.QuoteAuthorOnly,
			}},
		}},
		{"note", &activitypub.Object{
			ID:           iri(t, "https://blog.example/users/b1/posts/p2/3"),
			Type:         activitypub.Note,
			AttributedTo: iri(t, goldenBlog),
			Content:      "<p>A short post.</p>",
			ContentMap:   map[string]string{"fa": "<p>A short post.</p>"},
			URL:          iri(t, "https://blog.example/b1/p2"),
			Published:    published,
			To:           iris(t, activitypub.Public),
			CC:           iris(t, goldenBlog+"/followers"),
			Quote:        activitypub.QuoteAuthorOnly,
		}},
		{"delete-tombstone", &activitypub.Activity{
			ID:    iri(t, goldenPost+"#delete"),
			Type:  activitypub.Delete,
			Actor: iri(t, goldenBlog),
			To:    iris(t, activitypub.Public),
			CC:    iris(t, goldenBlog+"/followers"),
			Object: activitypub.Embedded{Doc: &activitypub.Object{
				ID:         iri(t, goldenPost),
				Type:       activitypub.Tombstone,
				FormerType: activitypub.Article,
			}},
		}},
		{"accept", &activitypub.Activity{
			ID:    iri(t, goldenBlog+"#accept-00112233445566778899aabbccddeeff"),
			Type:  activitypub.Accept,
			Actor: iri(t, goldenBlog),
			To:    iris(t, "https://mastodon.example/users/alice"),
			Object: activitypub.Embedded{Doc: &activitypub.Activity{
				ID:     iri(t, "https://mastodon.example/5d2c6e1a-7f40-4f7e-9d0e-0d1f2c3b4a59"),
				Type:   activitypub.Follow,
				Actor:  iri(t, "https://mastodon.example/users/alice"),
				Object: activitypub.Link{IRI: iri(t, goldenBlog)},
			}},
		}},
		{"followers", &activitypub.Collection{
			ID:         iri(t, goldenBlog+"/followers"),
			Type:       activitypub.OrderedCollection,
			TotalItems: 3,
		}},
		{"following", &activitypub.Collection{
			ID:   iri(t, goldenBlog+"/following"),
			Type: activitypub.OrderedCollection,
		}},
	}
}

func TestEncodeGolden(t *testing.T) {
	for _, g := range goldens(t) {
		t.Run(g.name, func(t *testing.T) {
			out, err := activitypub.Encode(g.doc)
			if err != nil {
				t.Fatalf("Encode: %v", err)
			}
			if !jsontext.Value(out).IsValid() {
				t.Fatalf("Encode wrote invalid JSON: %s", out)
			}
			pretty := jsontext.Value(bytes.Clone(out))
			if err := pretty.Indent(jsontext.WithIndent("  ")); err != nil {
				t.Fatal(err)
			}
			pretty = append(pretty, '\n')
			path := filepath.Join("golden", g.name+".json.golden")
			if *update {
				root, err := os.OpenRoot("testdata")
				if err != nil {
					t.Fatal(err)
				}
				err = root.WriteFile(path, pretty, 0o600)
				if cerr := root.Close(); err == nil {
					err = cerr
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			want := read(t, path)
			if !bytes.Equal(pretty, want) {
				t.Errorf("Encode:\n%s\nwant:\n%s", pretty, want)
			}
		})
	}
}

func TestEncodeThenDecodeAgrees(t *testing.T) {
	for _, g := range goldens(t) {
		t.Run(g.name, func(t *testing.T) {
			got, err := activitypub.Decode(read(t, filepath.Join("golden", g.name+".json.golden")), activitypub.DefaultLimits())
			if err != nil {
				t.Fatalf("Decode: %v", err)
			}
			if !reflect.DeepEqual(got, g.doc) {
				t.Errorf("Decode:\n got %#v\nwant %#v", got, g.doc)
			}
		})
	}
}

// TestEncodeContext checks the @context Encode writes against the plan's
// list, and that it is written on the outermost document alone.
func TestEncodeContext(t *testing.T) {
	const want = `["https://www.w3.org/ns/activitystreams","https://w3id.org/security/v1",{` +
		`"toot":"http://joinmastodon.org/ns#",` +
		`"discoverable":"toot:discoverable",` +
		`"indexable":"toot:indexable",` +
		`"attributionDomains":{"@id":"toot:attributionDomains","@container":"@set"},` +
		`"schema":"http://schema.org#",` +
		`"PropertyValue":"schema:PropertyValue",` +
		`"value":"schema:value",` +
		`"manuallyApprovesFollowers":"as:manuallyApprovesFollowers",` +
		`"Hashtag":"as:Hashtag",` +
		`"sensitive":"as:sensitive",` +
		`"gts":"https://gotosocial.org/ns#",` +
		`"interactionPolicy":{"@id":"gts:interactionPolicy","@type":"@id"},` +
		`"canQuote":{"@id":"gts:canQuote","@type":"@id"},` +
		`"automaticApproval":{"@id":"gts:automaticApproval","@type":"@id"},` +
		`"manualApproval":{"@id":"gts:manualApproval","@type":"@id"},` +
		`"QuoteRequest":"https://w3id.org/fep/044f#QuoteRequest",` +
		`"webfinger":"https://purl.archive.org/socialweb/webfinger#webfinger"}]`
	for _, g := range goldens(t) {
		out, err := activitypub.Encode(g.doc)
		if err != nil {
			t.Fatal(err)
		}
		var top struct {
			Context jsontext.Value `json:"@context"`
			Object  struct {
				Context jsontext.Value `json:"@context"`
				Preview struct {
					Context jsontext.Value `json:"@context"`
				} `json:"preview"`
			} `json:"object"`
		}
		if err := json.Unmarshal(out, &top); err != nil {
			t.Fatal(err)
		}
		if string(top.Context) != want {
			t.Errorf("%s: @context = %s", g.name, top.Context)
		}
		if top.Object.Context != nil || top.Object.Preview.Context != nil {
			t.Errorf("%s: an embedded document carries an @context", g.name)
		}
		if !bytes.HasPrefix(out, []byte(`{"@context":`)) {
			t.Errorf("%s: @context is not the first member", g.name)
		}
	}
}

// TestEncodeTimes checks that times are written in RFC 3339, in UTC,
// whatever zone they carry: to the whole second, and an object's updated
// to the millisecond.
func TestEncodeTimes(t *testing.T) {
	zone := time.FixedZone("plus-3:30", 3*3600+1800)
	o := &activitypub.Object{
		Type:      activitypub.Note,
		Published: time.Date(2026, 12, 5, 13, 0, 12, 999_999_999, zone),
		Updated:   time.Date(2026, 12, 6, 13, 30, 0, 250_999_999, zone),
	}
	out, err := activitypub.Encode(o)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(out, []byte(`"published":"2026-12-05T09:30:12Z"`)) {
		t.Errorf("Encode = %s", out)
	}
	if !bytes.Contains(out, []byte(`"updated":"2026-12-06T10:00:00.25Z"`)) {
		t.Errorf("Encode = %s, want updated to the millisecond", out)
	}
}

func TestEncodeRefuses(t *testing.T) {
	for name, d := range map[string]activitypub.Document{
		"nil":                            nil,
		"nil actor":                      (*activitypub.Actor)(nil),
		"nil activity":                   (*activitypub.Activity)(nil),
		"nil object":                     (*activitypub.Object)(nil),
		"nil collection":                 (*activitypub.Collection)(nil),
		"nil unknown":                    (*activitypub.Unknown)(nil),
		"actor without a type":           &activitypub.Actor{},
		"actor of another type":          &activitypub.Actor{Type: "Robot"},
		"activity without a type":        &activitypub.Activity{},
		"object without a type":          &activitypub.Object{},
		"collection without a type":      &activitypub.Collection{},
		"unknown without a type":         &activitypub.Unknown{},
		"negative count":                 &activitypub.Collection{Type: activitypub.OrderedCollection, TotalItems: -1},
		"embedded nil":                   &activitypub.Activity{Type: activitypub.Like, Object: activitypub.Embedded{}},
		"tag without a type":             &activitypub.Object{Type: activitypub.Note, Tag: []activitypub.Tag{{Name: "#x"}}},
		"quote policy without an author": &activitypub.Object{Type: activitypub.Note, Quote: activitypub.QuoteAuthorOnly},
		"unknown quote policy":           &activitypub.Object{Type: activitypub.Note, Quote: 7},
		"unknown flag":                   &activitypub.Actor{Type: activitypub.Person, Indexable: 9},
		"former type unknown":            &activitypub.Object{Type: activitypub.Tombstone, FormerType: "Page"},
		"a year past 9999":               &activitypub.Object{Type: activitypub.Note, Published: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)},
		"a year before 0000":             &activitypub.Actor{Type: activitypub.Person, Published: time.Date(-1, 1, 1, 0, 0, 0, 0, time.UTC)},
		"invalid UTF-8":                  &activitypub.Object{Type: activitypub.Note, Content: "\xff"},
		"objects on a Like":              &activitypub.Activity{Type: activitypub.Like, Objects: []activitypub.IRI{{}}},
		"content on a Like":              &activitypub.Activity{Type: activitypub.Like, Content: "x"},
		"Flag with one object":           &activitypub.Activity{Type: activitypub.FlagActivity, Object: activitypub.Link{}},
		"preview of another kind":        &activitypub.Object{Type: activitypub.Note, Preview: &activitypub.Object{}},
	} {
		out, err := activitypub.Encode(d)
		if err == nil || out != nil {
			t.Errorf("%s: Encode = %q, %v; want an error", name, out, err)
		}
	}
}

// TestEncodeLeavesOutEmptyMembers checks that a document with nothing but
// its type is written as its context and its type.
func TestEncodeLeavesOutEmptyMembers(t *testing.T) {
	for _, d := range []activitypub.Document{
		&activitypub.Actor{Type: activitypub.Service},
		&activitypub.Activity{Type: activitypub.Follow},
		&activitypub.Object{Type: activitypub.Note},
		&activitypub.Unknown{Type: "Bite"},
	} {
		out, err := activitypub.Encode(d)
		if err != nil {
			t.Fatal(err)
		}
		var members map[string]jsontext.Value
		if err := json.Unmarshal(out, &members); err != nil {
			t.Fatal(err)
		}
		if len(members) != 2 || members["type"] == nil || members["@context"] == nil {
			keys := make([]string, 0, len(members))
			for k := range members {
				keys = append(keys, k)
			}
			t.Errorf("Encode(%#v) has members %s", d, strings.Join(keys, ", "))
		}
	}
}

// TestFlagObjectsRoundTrip checks that a Flag's list of objects is written
// as an array, and read back the same, also when it holds one IRI.
func TestFlagObjectsRoundTrip(t *testing.T) {
	for _, objects := range [][]activitypub.IRI{
		iris(t, goldenBlog),
		iris(t, goldenBlog, goldenPost),
	} {
		f := &activitypub.Activity{
			ID:      iri(t, "https://mastodon.example/flags/1"),
			Type:    activitypub.FlagActivity,
			Actor:   iri(t, "https://mastodon.example/actor"),
			Objects: objects,
			Content: "a comment",
		}
		out, err := activitypub.Encode(f)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(out, []byte(`"object":["`)) {
			t.Errorf("Encode = %s, want the objects as an array", out)
		}
		got, err := activitypub.Decode(out, activitypub.InboxLimits())
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, activitypub.Document(f)) {
			t.Errorf("round trip:\n got %#v\nwant %#v", got, f)
		}
	}
	single, err := activitypub.Decode([]byte(`{"type":"Flag","actor":"https://a.example/actor","object":"`+goldenBlog+`"}`), activitypub.InboxLimits())
	if err != nil {
		t.Fatal(err)
	}
	if a, ok := single.(*activitypub.Activity); !ok || len(a.Objects) != 1 || a.Object != nil {
		t.Errorf("a Flag of one IRI decodes to %#v", single)
	}
}
