// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package feed_test

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/pisati-platform/pisati/internal/core/feed"
)

// tehran is a zone away from UTC, so a test sees whether times are
// written in UTC.
var tehran = time.FixedZone("Tehran", 3*3600+30*60)

// at is a fixed time in tehran, minute m of 2026-11-30 09:00.
func at(m int) time.Time {
	return time.Date(2026, 11, 30, 9, m, 7, 123_000_000, tehran)
}

// blogFeed is a blog's feed of three entries: one with maths as MathML,
// one whose title is markup, and one in Persian, written right to left.
func blogFeed() feed.Feed {
	ann := feed.Author{Name: "ann", URI: "https://site.example/ann/"}
	return feed.Feed{
		ID:       "https://site.example/_/id/b-7f3a9c",
		Title:    "Ann's notes",
		Subtitle: "Notes on maths & Go",
		Lang:     "en",
		Home:     "https://site.example/ann/",
		Self:     "https://site.example/ann/feed/atom",
		Updated:  at(40),
		Entries: []feed.Entry{
			{
				ID:        "https://site.example/_/id/p-1111",
				Title:     "Euler's identity",
				Link:      "https://site.example/ann/euler",
				Lang:      "en",
				Published: at(1),
				Updated:   at(30),
				Summary:   "Why e to the i pi is minus one.",
				Content: `<p>It holds that <math xmlns="http://www.w3.org/1998/Math/MathML">` +
					`<msup><mi>e</mi><mrow><mi>i</mi><mi>π</mi></mrow></msup><mo>=</mo><mo>−</mo><mn>1</mn></math>.</p>` + "\n" +
					`<p><a href="https://site.example/ann/tag/maths">#maths</a></p>`,
				Tags:   []string{"maths", "Go"},
				Author: ann,
			},
			{
				ID:        "https://site.example/_/id/p-2222",
				Title:     `<b>&"`,
				Link:      "https://site.example/ann/markup",
				Lang:      "en",
				Published: at(2),
				Updated:   at(2),
				Summary:   `A title of <b>&" stays text & so does <i>this</i>.`,
				Content:   `<p>Fish &amp; chips &lt;b&gt; ]]&gt; <img src="https://site.example/ann/a.png" alt="A &quot;dish&quot;"></p>`,
				Author:    ann,
			},
			{
				ID:        "https://site.example/_/id/p-3333",
				Title:     "سلام دنیا",
				Link:      "https://site.example/ann/%D8%B3%D9%84%D8%A7%D9%85",
				Lang:      "fa",
				Published: at(3),
				Updated:   at(20),
				Summary:   "متنی به فارسی.",
				Content:   `<p dir="rtl">متنی به فارسی.</p>`,
				Tags:      []string{"فارسی"},
				Author:    ann,
			},
		},
	}
}

// readerFeed is the reader's feed: the blog's entries, each naming its
// blog.
func readerFeed() feed.Feed {
	f := blogFeed()
	f.ID = "https://site.example/_/id/reader"
	f.Title = "Pisati: new posts"
	f.Subtitle = ""
	f.Home = "https://site.example/read"
	f.Self = "https://site.example/read/feed/rss"
	for i := range f.Entries {
		f.Entries[i].Source = "Ann's notes"
		f.Entries[i].SourceURL = "https://site.example/ann/"
		f.Entries[i].SourceID = "https://site.example/_/id/b-7f3a9c"
		f.Entries[i].SourceUpdated = at(40)
	}
	return f
}

// writer names one of the two writers, for tests that run on both.
type writer struct {
	name  string
	write func(feed.Feed) ([]byte, error)
}

// writers are Atom and RSS.
func writers() []writer {
	return []writer{{"atom", feed.Atom}, {"rss", feed.RSS}}
}

// decodeAll reads doc to its end with encoding/xml's strict decoder and
// fails the test at the first error, or on a document that is not UTF-8
// holds a code point XML forbids, or holds no element.
func decodeAll(t *testing.T, doc []byte) {
	t.Helper()
	if !utf8.Valid(doc) {
		t.Fatalf("the document is not UTF-8:\n%q", doc)
	}
	for i, r := range string(doc) {
		if !xmlAllows(r) {
			t.Fatalf("the document holds U+%04X at byte %d:\n%q", r, i, doc)
		}
	}
	d := xml.NewDecoder(bytes.NewReader(doc))
	elements := 0
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("the document is not well-formed: %v\n%s", err, doc)
		}
		if _, ok := tok.(xml.StartElement); ok {
			elements++
		}
	}
	if elements == 0 {
		t.Fatalf("the document holds no element:\n%q", doc)
	}
}

// xmlAllows reports whether XML 1.0's Char production holds r.
func xmlAllows(r rune) bool {
	return r == 0x9 || r == 0xA || r == 0xD ||
		(r >= 0x20 && r <= 0xD7FF) ||
		(r >= 0xE000 && r <= 0xFFFD) ||
		(r >= 0x10000 && r <= 0x10FFFF)
}

// texts returns the character data of every element named local in doc,
// in order, with any namespace.
func texts(t *testing.T, doc []byte, local string) []string {
	t.Helper()
	var out []string
	d := xml.NewDecoder(bytes.NewReader(doc))
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatalf("decode: %v", err)
		}
		if s, ok := tok.(xml.StartElement); ok && s.Name.Local == local {
			var text string
			if err := d.DecodeElement(&text, &s); err != nil {
				t.Fatalf("decode %s: %v", local, err)
			}
			out = append(out, text)
		}
	}
}
