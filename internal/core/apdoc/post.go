// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package apdoc

import (
	"html"
	"slices"
	"time"

	"github.com/pisati-platform/pisati/internal/activitypub"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/federation"
)

// TagLink is one of a post's hashtags.
type TagLink struct {
	// Name is the tag as the post wrote it, without the #.
	Name string
	// Href is the blog's page of the tag, as an IRI: https, with any
	// letter outside ASCII percent-encoded.
	Href string
}

// MentionLink is an account a post mentions, found.
type MentionLink struct {
	// Handle is the mention as written, as in @alice@example.org.
	Handle string
	// Actor is the account's actor address, as an IRI, as TagLink.Href is.
	Actor string
}

// PostInput is what a post's object is built from.
type PostInput struct {
	// Addresses are the site's.
	Addresses federation.Addresses
	// Blog is the public ID of the blog the post is sent from.
	Blog account.PublicID
	// Post is the post's public ID.
	Post account.PublicID
	// Number is the post's object number.
	Number federation.ObjectNumber
	// Title is the post's title, as plain text; "" for an untitled post.
	Title string
	// Summary is the post's summary, as plain text; "" for none.
	Summary string
	// ContentHTML is the post's content as its feeds carry it, before
	// Content makes it fit for other servers.
	ContentHTML string
	// URL is the post's page, as an IRI, as TagLink.Href is.
	URL string
	// Lang is the language tag of the post's text; "" for none.
	Lang string
	// Published is when the post became public.
	Published time.Time
	// Updated is when the post's public text last changed. A time not
	// after Published, to the second, is left out.
	Updated time.Time
	// Tags are the post's hashtags.
	Tags []TagLink
	// Mentions are the accounts the post mentions that were found.
	Mentions []MentionLink
}

// check returns an error wrapping ErrInput when in lacks what every post
// has.
func (in PostInput) check() error {
	if in.Blog == (account.PublicID{}) || in.Post == (account.PublicID{}) || in.Number.Int64() < 1 ||
		in.Published.IsZero() {
		return missing("a post's object needs the blog, the post, its number and when it became public")
	}
	return nil
}

// Post returns a post's object. A titled post is an Article, with the
// title as its name, the summary as its summary, and a preview Note of
// the title and summary for servers that show short text. An untitled
// post is a Note. Both carry the content made fit by Content, in
// contentMap too when the language is known, the page's address, the
// hashtags and mentions as tags, and a quote policy that lets the author
// alone quote it (other servers ask before quoting, and Pisati does not
// answer them). It is addressed to everyone, with the blog's followers
// and each mentioned account in copy. It returns ErrInput when the
// blog, the post, the number, the time it became public, a tag's name or
// a mention's handle is empty, and ErrAddress for an address that is not
// an IRI.
func Post(in PostInput) (activitypub.Object, error) {
	if err := in.check(); err != nil {
		return activitypub.Object{}, err
	}
	content, err := Content(in.ContentHTML)
	if err != nil {
		return activitypub.Object{}, err
	}
	a := in.Addresses
	var p iris
	o := activitypub.Object{
		ID:           p.parse("the object", a.Object(in.Blog, in.Post, in.Number)),
		Type:         activitypub.Note,
		AttributedTo: p.parse("the actor", a.Actor(in.Blog)),
		Content:      content,
		URL:          p.parse("the post's page", in.URL),
		Published:    in.Published,
		To:           []activitypub.IRI{p.public()},
		CC:           []activitypub.IRI{p.parse("the followers", a.Followers(in.Blog))},
		Quote:        activitypub.QuoteAuthorOnly,
	}
	if in.Updated.Truncate(time.Second).After(in.Published.Truncate(time.Second)) {
		o.Updated = in.Updated
	}
	if in.Lang != "" {
		o.ContentMap = map[string]string{in.Lang: content}
	}
	for _, t := range in.Tags {
		if t.Name == "" {
			return activitypub.Object{}, missing("a hashtag needs its name")
		}
		o.Tag = append(o.Tag, activitypub.Tag{Type: activitypub.Hashtag, Href: p.parse("a hashtag", t.Href), Name: "#" + t.Name})
	}
	for _, m := range in.Mentions {
		if m.Handle == "" {
			return activitypub.Object{}, missing("a mention needs its handle")
		}
		actor := p.parse("a mentioned account", m.Actor)
		o.Tag = append(o.Tag, activitypub.Tag{Type: activitypub.Mention, Href: actor, Name: m.Handle})
		if !slices.Contains(o.CC, actor) {
			o.CC = append(o.CC, actor)
		}
	}
	if p.err != nil {
		return activitypub.Object{}, p.err
	}
	if in.Title != "" {
		o.Type = activitypub.Article
		o.Name = in.Title
		o.Summary = html.EscapeString(in.Summary)
		preview := "<p><strong>" + html.EscapeString(in.Title) + "</strong></p>"
		if in.Summary != "" {
			preview += "<p>" + o.Summary + "</p>"
		}
		o.Preview = &activitypub.Object{Type: activitypub.Note, Content: preview}
	}
	return o, nil
}
