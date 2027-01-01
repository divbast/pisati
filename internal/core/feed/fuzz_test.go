// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package feed_test

import (
	"testing"

	"github.com/pisati-platform/pisati/internal/core/feed"
)

// FuzzFeedWellFormed holds that for any text in any of a feed's strings,
// its ID, title, subtitle, language, home and self, and each entry's ID,
// title, link, language, summary, content, tags, author and source, Atom
// and RSS each give a document encoding/xml reads to its end, with no
// code point XML forbids. The fields that must not be empty get a letter
// before the fuzzed text.
func FuzzFeedWellFormed(f *testing.F) {
	f.Add("t", "s", "<p>c</p>", "ann", "en")
	f.Add(hostile, hostile, hostile, hostile, hostile)
	f.Add("<b>&\"", "]]>", "<![CDATA[x]]>", "a&b<c>", "en\"-x")
	f.Add("\xED\xA0\x80", "\uFFFE", "\x00", "\x01", "\x1b")
	f.Add("\r\n\r", "&amp;", "&#x0;&#0;", "]]>", "<")
	f.Fuzz(func(t *testing.T, title, summary, content, name, lang string) {
		fd := blogFeed()
		fd.ID = "i" + name
		fd.Title = "T" + title
		fd.Subtitle = summary
		fd.Lang = lang
		fd.Home = content
		fd.Self = "s" + name
		for i := range fd.Entries {
			fd.Entries[i].ID = "e" + name
			fd.Entries[i].Title = title
			fd.Entries[i].Lang = lang
			fd.Entries[i].Summary = summary
			fd.Entries[i].Content = content
			fd.Entries[i].Tags = []string{title, summary, name}
			fd.Entries[i].Author = feed.Author{Name: name, URI: lang}
			fd.Entries[i].Source = name
			fd.Entries[i].SourceURL = "u" + content
			fd.Entries[i].SourceID = "i" + title
			fd.Entries[i].Link = content
		}
		for _, w := range writers() {
			doc, err := w.write(fd)
			if err != nil {
				t.Fatalf("%s: %v", w.name, err)
			}
			decodeAll(t, doc)
		}
	})
}

// FuzzAbsolute holds that Absolute never panics, and that what it gives
// is already absolute: a second pass changes nothing.
func FuzzAbsolute(f *testing.F) {
	for _, s := range []string{
		`<a href="/notes/tag/go">x</a>`, `<a href="#h">x</a>`, `<img srcset="a.png 1x, /b.png 2x">`,
		`<img srcset=",,a, b c(d,e) 2x,">`, `<a href="//cdn.example/../x">`, `<a href=" ?q#f ">`,
		`<a href="mailto:a@b">`, `<a href="%zz">`, `<a href=x:y>`, `<p title="/x">/y</p>`,
		`<svg><a href="/s"/></svg>`, `<a href="/a b/%2F/../c">`, `<<a href=/x>`, `<a href="\x00">`,
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, content string) {
		p := page(t)
		once, err := feed.Absolute(content, p)
		if err != nil {
			t.Fatalf("Absolute(%q): %v", content, err)
		}
		twice, err := feed.Absolute(once, p)
		if err != nil {
			t.Fatalf("Absolute(%q): %v", once, err)
		}
		if once != twice {
			t.Fatalf("Absolute is not idempotent on %q:\n once %q\ntwice %q", content, once, twice)
		}
	})
}
