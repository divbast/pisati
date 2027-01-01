// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package apdoc_test

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"maps"
	"slices"
	"testing"

	"github.com/pisati-platform/pisati/internal/activitypub"
	"github.com/pisati-platform/pisati/internal/core/apdoc"
)

// coreTerms are the members the documents use that the ActivityStreams
// and security vocabularies define, so the @context's extension object
// need not name them.
func coreTerms() []string {
	return []string{
		"@context", "id", "type", "actor", "object", "to", "cc", "published", "updated", "name", "summary",
		"content", "contentMap", "url", "attributedTo", "tag", "href", "preview", "formerType", "totalItems",
		"preferredUsername", "inbox", "outbox", "followers", "following", "endpoints", "sharedInbox",
		"attachment", "publicKey", "owner", "publicKeyPem",
	}
}

// planTerms are the plan's extension terms, each with the definition
// the plan gives it: a namespace, or the term it stands for.
func planTerms() map[string]string {
	return map[string]string{
		"toot":                      "http://joinmastodon.org/ns#",
		"discoverable":              "toot:discoverable",
		"indexable":                 "toot:indexable",
		"attributionDomains":        "toot:attributionDomains",
		"schema":                    "http://schema.org#",
		"PropertyValue":             "schema:PropertyValue",
		"value":                     "schema:value",
		"manuallyApprovesFollowers": "as:manuallyApprovesFollowers",
		"Hashtag":                   "as:Hashtag",
		"sensitive":                 "as:sensitive",
		"gts":                       "https://gotosocial.org/ns#",
		"interactionPolicy":         "gts:interactionPolicy",
		"canQuote":                  "gts:canQuote",
		"automaticApproval":         "gts:automaticApproval",
		"manualApproval":            "gts:manualApproval",
		"QuoteRequest":              "https://w3id.org/fep/044f#QuoteRequest",
		"webfinger":                 "https://purl.archive.org/socialweb/webfinger#webfinger",
	}
}

// TestContextTermsMatchThePlan checks that every document the package
// builds carries the plan's @context, and that each member a document
// uses is either an ActivityStreams or security term or one the
// context's extension object names.
func TestContextTermsMatchThePlan(t *testing.T) {
	actor, article := fixtures(t)
	site, err := apdoc.SiteActor(addresses(t), host, testKey)
	if err != nil {
		t.Fatal(err)
	}
	in := postInput(t)
	in.Title = ""
	note, err := apdoc.Post(in)
	if err != nil {
		t.Fatal(err)
	}
	create, err := apdoc.Create(article)
	if err != nil {
		t.Fatal(err)
	}
	au, err := apdoc.ActorUpdate(actor, at(t, "2026-12-06T10:00:00Z"))
	if err != nil {
		t.Fatal(err)
	}
	accept, err := apdoc.Accept(actor.ID.String(), followOf(t, actor.ID.String()))
	if err != nil {
		t.Fatal(err)
	}
	del, err := apdoc.Delete(actor.ID.String(), article.ID.String())
	if err != nil {
		t.Fatal(err)
	}
	coll, err := apdoc.Collection(actor.Followers.String(), 1)
	if err != nil {
		t.Fatal(err)
	}
	quote, err := apdoc.RejectQuote(actor.ID.String(), quoteRequestOf(t, article.ID.String()))
	if err != nil {
		t.Fatal(err)
	}
	used := map[string]bool{}
	for _, d := range []activitypub.Document{&actor, &site, &article, &note, &create, &au, &accept, &del, &coll, &quote} {
		var top struct {
			Context []jsontext.Value `json:"@context"`
		}
		out := encode(t, d)
		if err := json.Unmarshal(out, &top); err != nil {
			t.Fatal(err)
		}
		if len(top.Context) != 3 || string(top.Context[0]) != `"https://www.w3.org/ns/activitystreams"` ||
			string(top.Context[1]) != `"https://w3id.org/security/v1"` {
			t.Fatalf("@context %s", top.Context)
		}
		var ext map[string]jsontext.Value
		if err := json.Unmarshal(top.Context[2], &ext); err != nil {
			t.Fatal(err)
		}
		if got, want := slices.Sorted(maps.Keys(ext)), slices.Sorted(maps.Keys(planTerms())); !slices.Equal(got, want) {
			t.Errorf("the extension terms %q, want %q", got, want)
		}
		for term, def := range planTerms() {
			if !defines(ext[term], def) {
				t.Errorf("%s is defined as %s, want %s", term, ext[term], def)
			}
		}
		collect(t, out, used)
	}
	for _, c := range coreTerms() {
		delete(used, c)
	}
	for term := range used {
		if _, ok := planTerms()[term]; !ok {
			t.Errorf("the documents use %q, which neither the vocabularies nor the context's extension object define", term)
		}
	}
}

// defines reports whether a context entry gives term the definition def,
// as a string or as an object's @id.
func defines(v jsontext.Value, def string) bool {
	var s string
	if json.Unmarshal(v, &s) == nil {
		return s == def
	}
	var o struct {
		ID string `json:"@id"`
	}
	return json.Unmarshal(v, &o) == nil && o.ID == def
}

// collect adds to used every member name in the JSON value data, at any
// depth, but inside @context.
func collect(t *testing.T, data []byte, used map[string]bool) {
	t.Helper()
	var obj map[string]jsontext.Value
	if json.Unmarshal(data, &obj) == nil {
		for k, v := range obj {
			used[k] = true
			// @context defines terms, and contentMap's members are
			// language tags.
			if k != "@context" && k != "contentMap" {
				collect(t, v, used)
			}
		}
		return
	}
	var arr []jsontext.Value
	if json.Unmarshal(data, &arr) == nil {
		for _, v := range arr {
			collect(t, v, used)
		}
	}
}
