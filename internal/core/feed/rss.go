// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package feed

import (
	"encoding/xml"
	"time"
)

// rssDoc is an RSS 2.0 document, with the Atom namespace for its own
// address and the content module for an item's HTML.
type rssDoc struct {
	XMLName   xml.Name   `xml:"rss"`
	Version   string     `xml:"version,attr"`
	NSAtom    string     `xml:"xmlns:atom,attr"`
	NSContent string     `xml:"xmlns:content,attr"`
	Channel   rssChannel `xml:"channel"`
}

// rssChannel is the channel of an rssDoc.
type rssChannel struct {
	Title         escaped     `xml:"title"`
	Link          escaped     `xml:"link"`
	Description   escaped     `xml:"description"`
	Self          rssAtomLink `xml:"atom:link"`
	Language      *escaped    `xml:"language,omitempty"`
	LastBuildDate string      `xml:"lastBuildDate,omitempty"`
	Items         []rssItem   `xml:"item"`
}

// rssAtomLink is the channel's own address, as Atom writes it.
type rssAtomLink struct {
	Href string `xml:"href,attr"`
	Rel  string `xml:"rel,attr"`
	Type string `xml:"type,attr"`
}

// rssItem is one item of an rssChannel. It has no author element: RSS
// names an author by e-mail address.
type rssItem struct {
	Title       escaped    `xml:"title"`
	Link        *escaped   `xml:"link,omitempty"`
	GUID        rssGUID    `xml:"guid"`
	PubDate     string     `xml:"pubDate,omitempty"`
	Categories  []escaped  `xml:"category"`
	Description escaped    `xml:"description"`
	Content     escaped    `xml:"content:encoded"`
	Source      *rssSource `xml:"source,omitempty"`
}

// rssGUID is an item's ID, which is not its address.
type rssGUID struct {
	IsPermaLink string `xml:"isPermaLink,attr"`
	Text        string `xml:",innerxml"`
}

// rssSource names the blog an item of the reader's feed comes from, and
// that blog's home.
type rssSource struct {
	URL  string `xml:"url,attr"`
	Text string `xml:",innerxml"`
}

// RSS writes f as an RSS 2.0 document. Times are RFC 1123 with a numeric
// zone, in UTC; an item's description is its summary, as HTML, and its
// content:encoded its content. It returns ErrIncomplete for a Feed with
// no ID, Title or Self.
func RSS(f Feed) ([]byte, error) {
	f, err := cleaned(f)
	if err != nil {
		return nil, err
	}
	ch := rssChannel{
		Title:       plain(f.Title),
		Link:        plain(f.Home),
		Description: plain(f.Subtitle),
		Self:        rssAtomLink{Href: f.Self, Rel: "self", Type: "application/rss+xml"},
		Items:       make([]rssItem, 0, len(f.Entries)),
	}
	if f.Lang != "" {
		ch.Language = new(plain(f.Lang))
	}
	if !f.Updated.IsZero() {
		ch.LastBuildDate = rssTime(f.Updated)
	}
	for _, e := range f.Entries {
		ch.Items = append(ch.Items, rssItemOf(e))
	}
	return marshal(rssDoc{
		Version:   "2.0",
		NSAtom:    "http://www.w3.org/2005/Atom",
		NSContent: "http://purl.org/rss/1.0/modules/content/",
		Channel:   ch,
	})
}

// rssItemOf maps e, cleaned, to an rssItem.
func rssItemOf(e Entry) rssItem {
	out := rssItem{
		Title:       plain(e.Title),
		GUID:        rssGUID{IsPermaLink: "false", Text: rssPlain(e.ID)},
		Categories:  make([]escaped, 0, len(e.Tags)),
		Description: escaped{Text: xmlText(htmlText(e.Summary))},
		Content:     escaped{Text: xmlText(e.Content)},
	}
	if e.Link != "" {
		out.Link = new(plain(e.Link))
	}
	if !e.Published.IsZero() {
		out.PubDate = rssTime(e.Published)
	}
	for _, t := range e.Tags {
		out.Categories = append(out.Categories, plain(t))
	}
	if e.Source != "" {
		out.Source = &rssSource{URL: e.SourceURL, Text: rssPlain(e.Source)}
	}
	return out
}

// plain is s as the text of an RSS element that holds plain text.
func plain(s string) escaped {
	return escaped{Text: rssPlain(s)}
}

// rssTime writes t as RFC 1123 with a numeric zone, in UTC.
func rssTime(t time.Time) string {
	return t.UTC().Format(time.RFC1123Z)
}
