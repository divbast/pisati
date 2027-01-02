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
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/apdoc"
	"github.com/pisati-platform/pisati/internal/core/federation"
)

// postInput is a titled post with a summary, a hashtag and a mention.
func postInput(t *testing.T) apdoc.PostInput {
	t.Helper()
	return apdoc.PostInput{
		Addresses: addresses(t),
		Blog:      publicID(t, 1),
		Post:      publicID(t, 2),
		Number:    number(t, 3),
		Title:     "Tea <and> toast",
		Summary:   "On a <b> & what follows.",
		ContentHTML: `<p>Long text, with <a href="` + origin + `/notes/tag/tea" class="hashtag">#tea</a> and ` +
			`<a href="https://mastodon.example/@alice" class="u-url mention">@alice@mastodon.example</a>.</p>` +
			`<script>alert(1)</script>`,
		URL:       origin + "/notes/tea-and-toast",
		Lang:      "en",
		Published: at(t, "2026-12-05T09:30:12Z"),
		Updated:   at(t, "2026-12-06T10:00:00Z"),
		Tags:      []apdoc.TagLink{{Name: "tea", Href: origin + "/notes/tag/tea"}},
		Mentions:  []apdoc.MentionLink{{Handle: "@alice@mastodon.example", Actor: alice}},
	}
}

// objectAddress is the address of postInput's object.
func objectAddress(t *testing.T, in apdoc.PostInput) string {
	t.Helper()
	return origin + "/users/" + in.Blog.String() + "/posts/" + in.Post.String() + "/3"
}

const wantContent = `<p>Long text, with <a href="` + origin + `/notes/tag/tea" class="hashtag">#tea</a> and ` +
	`<a href="https://mastodon.example/@alice" class="u-url mention">@alice@mastodon.example</a>.</p>`

// TestTitledPostIsAnArticle checks the members of a titled post that
// Mastodon reads (name, summary and url, with tag for hashtags and
// mentions) and those GoToSocial reads (content, with summary as its
// content warning), and the golden file.
func TestTitledPostIsAnArticle(t *testing.T) {
	in := postInput(t)
	o, err := apdoc.Post(in)
	if err != nil {
		t.Fatalf("Post: %v", err)
	}
	golden(t, "article", &o)
	actor := origin + "/users/" + in.Blog.String()
	for _, c := range []struct{ name, got, want string }{
		{"id", o.ID.String(), objectAddress(t, in)},
		{"type", string(o.Type), "Article"},
		{"attributedTo", o.AttributedTo.String(), actor},
		{"name", o.Name, "Tea <and> toast"},
		{"summary", o.Summary, "On a &lt;b&gt; &amp; what follows."},
		{"content", o.Content, wantContent},
		{"contentMap.en", o.ContentMap["en"], wantContent},
		{"url", o.URL.String(), origin + "/notes/tea-and-toast"},
	} {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", c.name, c.got, c.want)
		}
	}
	if len(o.ContentMap) != 1 {
		t.Errorf("contentMap %q, want one language", o.ContentMap)
	}
	if !o.Published.Equal(in.Published) || !o.Updated.Equal(in.Updated) {
		t.Errorf("published %v, updated %v", o.Published, o.Updated)
	}
	if o.Preview == nil {
		t.Fatal("no preview")
	}
	if o.Preview.Type != activitypub.Note ||
		o.Preview.Content != "<p><strong>Tea &lt;and&gt; toast</strong></p><p>On a &lt;b&gt; &amp; what follows.</p>" {
		t.Errorf("preview %s %q", o.Preview.Type, o.Preview.Content)
	}
	wantTags := []activitypub.Tag{
		{Type: activitypub.Hashtag, Href: iri(t, origin+"/notes/tag/tea"), Name: "#tea"},
		{Type: activitypub.Mention, Href: iri(t, alice), Name: "@alice@mastodon.example"},
	}
	if !slices.Equal(o.Tag, wantTags) {
		t.Errorf("tag %v, want %v", o.Tag, wantTags)
	}
	if o.Quote != activitypub.QuoteAuthorOnly {
		t.Errorf("quote policy %v, want author only", o.Quote)
	}
	m := members(t, &o)
	for _, absent := range []string{"sensitive", "attachment"} {
		if _, ok := m[absent]; ok {
			t.Errorf("the article has %s", absent)
		}
	}
}

func TestArticleWithoutSummary(t *testing.T) {
	in := postInput(t)
	in.Summary = ""
	o, err := apdoc.Post(in)
	if err != nil {
		t.Fatal(err)
	}
	if o.Summary != "" || o.Preview == nil || o.Preview.Content != "<p><strong>Tea &lt;and&gt; toast</strong></p>" {
		t.Errorf("summary %q, preview %+v", o.Summary, o.Preview)
	}
}

// TestUntitledPostIsANote checks the members of an untitled post that
// both servers read (content and url, with tag), and the golden file.
func TestUntitledPostIsANote(t *testing.T) {
	in := postInput(t)
	in.Title = ""
	in.Lang = "fa"
	in.Updated = in.Published
	o, err := apdoc.Post(in)
	if err != nil {
		t.Fatalf("Post: %v", err)
	}
	golden(t, "note", &o)
	if o.Type != activitypub.Note || o.Content != wantContent || o.URL.String() != in.URL {
		t.Errorf("type %s, content %q, url %s", o.Type, o.Content, o.URL)
	}
	if o.ContentMap["fa"] != wantContent || len(o.ContentMap) != 1 {
		t.Errorf("contentMap %q", o.ContentMap)
	}
	if o.Name != "" || o.Summary != "" || o.Preview != nil {
		t.Errorf("a note with name %q, summary %q, preview %v", o.Name, o.Summary, o.Preview)
	}
	if !o.Updated.IsZero() {
		t.Errorf("updated %v for a post not changed after it was published", o.Updated)
	}
	if len(o.Tag) != 2 || o.Quote != activitypub.QuoteAuthorOnly {
		t.Errorf("tag %v, quote %v", o.Tag, o.Quote)
	}
}

func TestPostWithoutLanguage(t *testing.T) {
	in := postInput(t)
	in.Lang = ""
	o, err := apdoc.Post(in)
	if err != nil {
		t.Fatal(err)
	}
	if o.ContentMap != nil {
		t.Errorf("contentMap %q without a language", o.ContentMap)
	}
}

func TestPostAddressing(t *testing.T) {
	in := postInput(t)
	in.Mentions = append(in.Mentions,
		apdoc.MentionLink{Handle: "@bob@gts.example", Actor: follower},
		apdoc.MentionLink{Handle: "@Alice@mastodon.example", Actor: alice})
	o, err := apdoc.Post(in)
	if err != nil {
		t.Fatal(err)
	}
	actor := origin + "/users/" + in.Blog.String()
	to := []activitypub.IRI{iri(t, activitypub.Public)}
	cc := []activitypub.IRI{iri(t, actor+"/followers"), iri(t, alice), iri(t, follower)}
	if !slices.Equal(o.To, to) {
		t.Errorf("to %v, want %v", o.To, to)
	}
	if !slices.Equal(o.CC, cc) {
		t.Errorf("cc %v, want %v", o.CC, cc)
	}
	if n := len(o.Tag); n != 4 {
		t.Errorf("%d tags, want the hashtag and three mentions", n)
	}
}

func TestPostRefuses(t *testing.T) {
	for _, c := range []struct {
		name string
		edit func(*apdoc.PostInput)
		want error
	}{
		{"no blog", func(in *apdoc.PostInput) { in.Blog = account.PublicID{} }, apdoc.ErrInput},
		{"no post", func(in *apdoc.PostInput) { in.Post = account.PublicID{} }, apdoc.ErrInput},
		{"no number", func(in *apdoc.PostInput) { in.Number = federation.ObjectNumber{} }, apdoc.ErrInput},
		{"no time it became public", func(in *apdoc.PostInput) { in.Published = time.Time{} }, apdoc.ErrInput},
		{"a tag without a name", func(in *apdoc.PostInput) { in.Tags[0].Name = "" }, apdoc.ErrInput},
		{"a mention without a handle", func(in *apdoc.PostInput) { in.Mentions[0].Handle = "" }, apdoc.ErrInput},
		{"content nested too deep", func(in *apdoc.PostInput) {
			in.ContentHTML = strings.Repeat("<blockquote>", 600) + "secret"
		}, apdoc.ErrTooDeep},
		{"no addresses", func(in *apdoc.PostInput) { in.Addresses = federation.Addresses{} }, apdoc.ErrAddress},
		{"a plain http url", func(in *apdoc.PostInput) { in.URL = "http://secret.example/p" }, apdoc.ErrAddress},
		{"a tag's plain http link", func(in *apdoc.PostInput) { in.Tags[0].Href = "http://secret.example/t" }, apdoc.ErrAddress},
		{"a mention's plain http actor", func(in *apdoc.PostInput) {
			in.Mentions[0].Actor = "http://secret.example/u"
		}, apdoc.ErrAddress},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := postInput(t)
			c.edit(&in)
			o, err := apdoc.Post(in)
			if !errors.Is(err, c.want) {
				t.Fatalf("Post: %v, want %v", err, c.want)
			}
			if !o.ID.IsZero() {
				t.Error("Post returned an object with its error")
			}
			if strings.Contains(err.Error(), "secret") {
				t.Errorf("the error %q repeats the input", err)
			}
		})
	}
}
