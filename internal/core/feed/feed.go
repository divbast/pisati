// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package feed writes Atom 1.0 and RSS 2.0 documents from values. Every
// string a Feed holds passes Clean on its way in, and every text is
// written as escaped character data, never as CDATA, so a document is
// well-formed XML whatever a writer put in a post. No e-mail address is
// written: an Author has none.
package feed

import (
	"errors"
	"strings"
	"time"

	"github.com/pisati-platform/pisati/internal/core/render"
)

// The media types of the two documents.
const (
	// ContentTypeAtom is the media type of what Atom writes.
	ContentTypeAtom = "application/atom+xml; charset=utf-8"
	// ContentTypeRSS is the media type of what RSS writes.
	ContentTypeRSS = "application/rss+xml; charset=utf-8"
)

// ErrIncomplete is the error Atom and RSS return for a Feed with no ID,
// Title or Self, after Clean.
var ErrIncomplete = errors.New("feed: a feed needs an ID, a title and its own address")

// ErrSourceIncomplete is the error Atom and RSS return for an entry
// whose Source is set but whose SourceURL or SourceID is empty, after
// Clean.
var ErrSourceIncomplete = errors.New("feed: an entry that names its blog needs that blog's address and feed ID")

// Feed is one feed: a blog's, a tag's or the reader's. Home and Self are
// absolute addresses: the page the feed follows and the feed itself.
// Subtitle, Lang and Home may be empty.
type Feed struct {
	ID, Title, Subtitle, Lang string
	Home, Self                string
	Updated                   time.Time
	Entries                   []Entry
}

// Entry is one post in a feed. Content is cleaned HTML whose addresses
// are absolute (see Absolute); Summary is plain text. In the reader's
// feed the Source fields name the entry's blog: its title, its home's
// absolute address, its feed's ID and when that feed last changed; they
// are empty elsewhere, and SourceURL and SourceID must be set whenever
// Source is. Every other field but ID may be empty; a zero Published is
// left out. A feed leaves the subscribe placeholder out of Content
// (render.RemoveSubscribe).
type Entry struct {
	ID, Title, Link, Lang string
	Published, Updated    time.Time
	Summary, Content      string
	Tags                  []string
	Author                Author
	Source, SourceURL     string
	SourceID              string
	SourceUpdated         time.Time
}

// Author names an entry's writer, and the address of their blog. It has
// no e-mail address, so none can reach a feed. An Author with no Name is
// left out.
type Author struct{ Name, URI string }

// cleaned returns f with every string passed through Clean, or
// ErrIncomplete when its ID, Title or Self is then empty.
func cleaned(f Feed) (Feed, error) {
	out := Feed{
		ID:       Clean(f.ID),
		Title:    Clean(f.Title),
		Subtitle: Clean(f.Subtitle),
		Lang:     Clean(f.Lang),
		Home:     Clean(f.Home),
		Self:     Clean(f.Self),
		Updated:  f.Updated,
		Entries:  make([]Entry, 0, len(f.Entries)),
	}
	if out.ID == "" || out.Title == "" || out.Self == "" {
		return Feed{}, ErrIncomplete
	}
	for _, e := range f.Entries {
		e, err := cleanedEntry(e)
		if err != nil {
			return Feed{}, err
		}
		out.Entries = append(out.Entries, e)
	}
	return out, nil
}

// cleanedEntry returns e with every string passed through Clean, or
// ErrSourceIncomplete when it then names a Source with no SourceURL or
// SourceID.
func cleanedEntry(e Entry) (Entry, error) {
	tags := make([]string, 0, len(e.Tags))
	for _, t := range e.Tags {
		if t = Clean(t); t != "" {
			tags = append(tags, t)
		}
	}
	out := Entry{
		ID:            Clean(e.ID),
		Title:         Clean(e.Title),
		Link:          Clean(e.Link),
		Lang:          Clean(e.Lang),
		Published:     e.Published,
		Updated:       e.Updated,
		Summary:       Clean(e.Summary),
		Content:       Clean(render.RemoveSubscribe(e.Content)),
		Tags:          tags,
		Author:        Author{Name: Clean(e.Author.Name), URI: Clean(e.Author.URI)},
		Source:        Clean(e.Source),
		SourceURL:     Clean(e.SourceURL),
		SourceID:      Clean(e.SourceID),
		SourceUpdated: e.SourceUpdated,
	}
	if out.Source != "" && (out.SourceURL == "" || out.SourceID == "") {
		return Entry{}, ErrSourceIncomplete
	}
	return out, nil
}

// xmlText escapes Clean's output as XML character data: the three
// characters markup reads, and a carriage return, which a parser would
// otherwise turn into a line feed.
func xmlText(s string) string {
	return escape(s, "&amp;", "&lt;", "&gt;", "&#xD;")
}

// rssPlain escapes Clean's output for an RSS element that holds plain
// text, with the RSS Best Practices Profile's hexadecimal references,
// which the widest range of feed readers shows as the characters
// themselves.
func rssPlain(s string) string {
	return escape(s, "&#x26;", "&#x3C;", "&#x3E;", "&#xD;")
}

// htmlText escapes plain text as HTML, for an RSS description, which
// feed readers show as HTML.
func htmlText(s string) string {
	return escape(s, "&amp;", "&lt;", "&gt;", "\r")
}

// escape returns s with each &, <, > and carriage return replaced by
// amp, lt, gt and cr.
func escape(s, amp, lt, gt, cr string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := range len(s) {
		switch c := s[i]; c {
		case '&':
			b.WriteString(amp)
		case '<':
			b.WriteString(lt)
		case '>':
			b.WriteString(gt)
		case '\r':
			b.WriteString(cr)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}
