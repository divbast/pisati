// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package feed

import (
	"encoding/xml"
	"fmt"
	"time"
)

// atomFeed is an Atom 1.0 feed document (RFC 4287).
type atomFeed struct {
	XMLName  xml.Name    `xml:"http://www.w3.org/2005/Atom feed"`
	Lang     string      `xml:"http://www.w3.org/XML/1998/namespace lang,attr,omitempty"`
	ID       escaped     `xml:"id"`
	Title    escaped     `xml:"title"`
	Subtitle *escaped    `xml:"subtitle,omitempty"`
	Updated  string      `xml:"updated"`
	Links    []atomLink  `xml:"link"`
	Entries  []atomEntry `xml:"entry"`
}

// atomEntry is one entry of an atomFeed.
type atomEntry struct {
	Lang       string         `xml:"http://www.w3.org/XML/1998/namespace lang,attr,omitempty"`
	ID         escaped        `xml:"id"`
	Title      escaped        `xml:"title"`
	Link       *atomLink      `xml:"link,omitempty"`
	Published  string         `xml:"published,omitempty"`
	Updated    string         `xml:"updated"`
	Author     *atomAuthor    `xml:"author,omitempty"`
	Categories []atomCategory `xml:"category"`
	Summary    *escaped       `xml:"summary,omitempty"`
	Content    *escaped       `xml:"content,omitempty"`
	Source     *atomSource    `xml:"source,omitempty"`
}

// atomLink is a link of a feed or an entry.
type atomLink struct {
	Rel  string `xml:"rel,attr"`
	Type string `xml:"type,attr"`
	Href string `xml:"href,attr"`
}

// atomAuthor names an entry's writer, with no e-mail address.
type atomAuthor struct {
	Name escaped  `xml:"name"`
	URI  *escaped `xml:"uri,omitempty"`
}

// atomCategory is one of an entry's tags.
type atomCategory struct {
	Term string `xml:"term,attr"`
}

// atomSource names the blog an entry of the reader's feed comes from:
// its feed's ID, its title, its home and when its feed last changed.
type atomSource struct {
	ID      escaped  `xml:"id"`
	Title   escaped  `xml:"title"`
	Link    atomLink `xml:"link"`
	Updated string   `xml:"updated"`
}

// escaped is an element's text, escaped already by xmlText or rssPlain,
// with an optional type attribute.
type escaped struct {
	Type string `xml:"type,attr,omitempty"`
	Text string `xml:",innerxml"`
}

// Atom writes f as an Atom 1.0 document. Times are RFC 3339 in UTC; an
// entry's summary is text and its content HTML. It returns
// ErrIncomplete for a Feed with no ID, Title or Self.
func Atom(f Feed) ([]byte, error) {
	f, err := cleaned(f)
	if err != nil {
		return nil, err
	}
	doc := atomFeed{
		Lang:    f.Lang,
		ID:      text(f.ID),
		Title:   text(f.Title),
		Updated: atomTime(f.Updated),
		Links:   []atomLink{{Rel: "self", Type: "application/atom+xml", Href: f.Self}},
		Entries: make([]atomEntry, 0, len(f.Entries)),
	}
	if f.Subtitle != "" {
		doc.Subtitle = new(text(f.Subtitle))
	}
	if f.Home != "" {
		doc.Links = append(doc.Links, atomLink{Rel: "alternate", Type: "text/html", Href: f.Home})
	}
	for _, e := range f.Entries {
		doc.Entries = append(doc.Entries, atomEntryOf(e))
	}
	return marshal(doc)
}

// atomEntryOf maps e, cleaned, to an atomEntry.
func atomEntryOf(e Entry) atomEntry {
	out := atomEntry{
		Lang:       e.Lang,
		ID:         text(e.ID),
		Title:      text(e.Title),
		Updated:    atomTime(e.Updated),
		Categories: make([]atomCategory, 0, len(e.Tags)),
		Summary:    &escaped{Type: "text", Text: xmlText(e.Summary)},
		Content:    &escaped{Type: "html", Text: xmlText(e.Content)},
	}
	if e.Link != "" {
		out.Link = &atomLink{Rel: "alternate", Type: "text/html", Href: e.Link}
	}
	if !e.Published.IsZero() {
		out.Published = atomTime(e.Published)
	}
	if e.Author.Name != "" {
		out.Author = &atomAuthor{Name: text(e.Author.Name)}
		if e.Author.URI != "" {
			out.Author.URI = new(text(e.Author.URI))
		}
	}
	for _, t := range e.Tags {
		out.Categories = append(out.Categories, atomCategory{Term: t})
	}
	if e.Source != "" {
		out.Source = &atomSource{
			ID:      text(e.SourceID),
			Title:   text(e.Source),
			Link:    atomLink{Rel: "alternate", Type: "text/html", Href: e.SourceURL},
			Updated: atomTime(e.SourceUpdated),
		}
	}
	return out
}

// text is s as an element's text, with no type.
func text(s string) escaped {
	return escaped{Text: xmlText(s)}
}

// atomTime writes t as RFC 3339 in UTC.
func atomTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}

// marshal writes doc, indented, after the XML declaration.
func marshal(doc any) ([]byte, error) {
	body, err := xml.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("feed: write the document: %w", err)
	}
	out := make([]byte, 0, len(xml.Header)+len(body)+1)
	out = append(out, xml.Header...)
	out = append(out, body...)
	return append(out, '\n'), nil
}
