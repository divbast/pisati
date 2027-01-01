// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package feed_test

import (
	"bytes"
	"errors"
	"flag"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/core/feed"
	"github.com/pisati-platform/pisati/internal/core/render"
)

// update rewrites the golden files from what Atom and RSS give now:
// go test ./internal/core/feed -run 'Golden' -args -update.
var update = flag.Bool("update", false, "rewrite the golden files from what Atom and RSS give now")

// golden compares doc with testdata/name, or rewrites the file under
// -update.
func golden(t *testing.T, name string, doc []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(path, doc, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := fs.ReadFile(os.DirFS("testdata"), name)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(doc, want) {
		t.Errorf("%s differs from what the writer gives:\n%s", name, doc)
	}
	decodeAll(t, doc)
}

func TestAtomGolden(t *testing.T) {
	for _, c := range []struct {
		name string
		f    feed.Feed
	}{{"blog.atom.golden.xml", blogFeed()}, {"reader.atom.golden.xml", readerFeed()}} {
		t.Run(c.name, func(t *testing.T) {
			doc, err := feed.Atom(c.f)
			if err != nil {
				t.Fatalf("Atom: %v", err)
			}
			golden(t, c.name, doc)
		})
	}
}

func TestRSSGolden(t *testing.T) {
	for _, c := range []struct {
		name string
		f    feed.Feed
	}{{"blog.rss.golden.xml", blogFeed()}, {"reader.rss.golden.xml", readerFeed()}} {
		t.Run(c.name, func(t *testing.T) {
			doc, err := feed.RSS(c.f)
			if err != nil {
				t.Fatalf("RSS: %v", err)
			}
			golden(t, c.name, doc)
		})
	}
}

// hostile holds every kind of text XML forbids or a CDATA section
// would break on.
const hostile = "a\x00b\x0Bc\x1Fd\uFFFEe\uFFFFf]]>g\xED\xA0\x80h<b>&\"'\r\n"

func TestFeedDropsWhatXMLForbids(t *testing.T) {
	f := blogFeed()
	f.Title = "T" + hostile
	f.Subtitle = hostile
	for i := range f.Entries {
		f.Entries[i].Title = hostile
		f.Entries[i].Summary = hostile
		f.Entries[i].Content = "<p>" + hostile + "</p>"
		f.Entries[i].Tags = []string{hostile}
		f.Entries[i].Author.Name = hostile
		f.Entries[i].Source = hostile
		f.Entries[i].SourceURL = "https://site.example/ann/" + hostile
		f.Entries[i].SourceID = hostile
	}
	for _, w := range writers() {
		t.Run(w.name, func(t *testing.T) {
			doc, err := w.write(f)
			if err != nil {
				t.Fatalf("%s: %v", w.name, err)
			}
			decodeAll(t, doc)
			titles := texts(t, doc, "title")
			want := feed.Clean(hostile)
			if len(titles) == 0 {
				t.Fatal("the document holds no title")
			}
			if got := titles[len(titles)-1]; got != want {
				t.Errorf("the last title reads %q, want %q", got, want)
			}
		})
	}
}

func TestClean(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"", ""},
		{"plain text", "plain text"},
		{"tab\tline\nreturn\r", "tab\tline\nreturn\r"},
		{"a\x00b\x01c\x08d\x0Be\x0Cf\x1Fg", "abcdefg"},
		{"\x7F\u0085\u00A0", "\x7F\u0085\u00A0"},
		{"\uD7FF\uE000\uFFFD", "\uD7FF\uE000\uFFFD"},
		{"a\uFFFEb\uFFFFc", "abc"},
		{"\U00010000\U0010FFFF", "\U00010000\U0010FFFF"},
		{"a\xED\xA0\x80b", "ab"},
		{"a\xffb\xc3", "ab"},
		{"]]>", "]]>"},
		{"سلام", "سلام"},
	} {
		if got := feed.Clean(c.in); got != c.want {
			t.Errorf("Clean(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestContentIsNeverDoubleEscaped(t *testing.T) {
	html := "<p>Fish &amp; chips &lt;b&gt; ]]&gt; \"q\" 'a'</p>\r\n<p>\tnext</p>"
	f := blogFeed()
	f.Entries = f.Entries[:1]
	f.Entries[0].Content = html
	for _, c := range []struct {
		w       writer
		element string
	}{{writers()[0], "content"}, {writers()[1], "encoded"}} {
		t.Run(c.w.name, func(t *testing.T) {
			doc, err := c.w.write(f)
			if err != nil {
				t.Fatal(err)
			}
			got := texts(t, doc, c.element)
			if len(got) != 1 || got[0] != html {
				t.Errorf("%s decodes to %q, want %q", c.element, got, html)
			}
		})
	}
}

// TestSummaryIsShownAsText holds that a reader shows a summary's text
// as text: Atom says it is text, and RSS's description is HTML, so the
// text is escaped as HTML inside it.
func TestSummaryIsShownAsText(t *testing.T) {
	summary := `<b>&"`
	f := blogFeed()
	f.Entries = f.Entries[:1]
	f.Entries[0].Summary = summary
	atom, err := feed.Atom(f)
	if err != nil {
		t.Fatal(err)
	}
	if got := texts(t, atom, "summary"); len(got) != 1 || got[0] != summary {
		t.Errorf("Atom's summary decodes to %q, want %q", got, summary)
	}
	if !bytes.Contains(atom, []byte(`<summary type="text">`)) {
		t.Errorf("Atom's summary is not marked as text:\n%s", atom)
	}
	rss, err := feed.RSS(f)
	if err != nil {
		t.Fatal(err)
	}
	want := `&lt;b&gt;&amp;"`
	if got := texts(t, rss, "description"); len(got) != 2 || got[1] != want {
		t.Errorf("RSS's descriptions decode to %q, want the item's as %q", got, want)
	}
}

func TestNoEmailAnywhere(t *testing.T) {
	for _, f := range []feed.Feed{blogFeed(), readerFeed()} {
		for _, w := range writers() {
			doc, err := w.write(f)
			if err != nil {
				t.Fatal(err)
			}
			for _, s := range []string{"@", "email", "managingEditor", "webMaster", "<author>", "creator"} {
				if w.name == "atom" && s == "<author>" {
					continue
				}
				if bytes.Contains(doc, []byte(s)) {
					t.Errorf("%s holds %q:\n%s", w.name, s, doc)
				}
			}
		}
	}
}

func TestTimesAreUTC(t *testing.T) {
	f := blogFeed()
	atom, err := feed.Atom(f)
	if err != nil {
		t.Fatal(err)
	}
	for _, el := range []string{"updated", "published"} {
		for _, s := range texts(t, atom, el) {
			if _, err := time.Parse(time.RFC3339, s); err != nil || !strings.HasSuffix(s, "Z") {
				t.Errorf("Atom's %s %q is not RFC 3339 in UTC: %v", el, s, err)
			}
		}
	}
	if got := texts(t, atom, "updated"); len(got) == 0 || got[0] != "2026-11-30T06:10:07Z" {
		t.Errorf("Atom's updated times = %q, want the feed's as 2026-11-30T06:10:07Z", got)
	}
	rss, err := feed.RSS(f)
	if err != nil {
		t.Fatal(err)
	}
	for _, el := range []string{"lastBuildDate", "pubDate"} {
		for _, s := range texts(t, rss, el) {
			if _, err := time.Parse(time.RFC1123Z, s); err != nil || !strings.HasSuffix(s, " +0000") {
				t.Errorf("RSS's %s %q is not RFC 1123 in UTC: %v", el, s, err)
			}
		}
	}
	if got := texts(t, rss, "lastBuildDate"); len(got) != 1 || got[0] != "Mon, 30 Nov 2026 06:10:07 +0000" {
		t.Errorf("RSS's lastBuildDate = %q, want Mon, 30 Nov 2026 06:10:07 +0000", got)
	}
}

func TestEmptyFeedIsWellFormed(t *testing.T) {
	f := feed.Feed{ID: "https://site.example/_/id/b-1", Title: "Empty", Self: "https://site.example/e/feed/atom"}
	for _, w := range writers() {
		t.Run(w.name, func(t *testing.T) {
			doc, err := w.write(f)
			if err != nil {
				t.Fatal(err)
			}
			decodeAll(t, doc)
		})
	}
}

func TestFeedNeedsIDTitleAndSelf(t *testing.T) {
	whole := feed.Feed{ID: "i", Title: "t", Self: "s"}
	noID, noTitle, noSelf, onlyNUL := whole, whole, whole, whole
	noID.ID = ""
	noTitle.Title = ""
	noSelf.Self = ""
	onlyNUL.Title = "\x00\x01"
	for _, w := range writers() {
		for name, f := range map[string]feed.Feed{"no ID": noID, "no title": noTitle, "no self": noSelf, "title of NULs": onlyNUL} {
			doc, err := w.write(f)
			if !errors.Is(err, feed.ErrIncomplete) || doc != nil {
				t.Errorf("%s, %s: got %q, %v; want ErrIncomplete", w.name, name, doc, err)
			}
		}
	}
}

func TestEntryPartsAreOptional(t *testing.T) {
	f := feed.Feed{ID: "i", Title: "t", Self: "https://s.example/f", Entries: []feed.Entry{{ID: "e"}}}
	for _, w := range writers() {
		doc, err := w.write(f)
		if err != nil {
			t.Fatal(err)
		}
		decodeAll(t, doc)
		for _, s := range []string{"<author>", "<category", "<source", "<published>", "<pubDate>", "xml:lang", "<language>"} {
			if bytes.Contains(doc, []byte(s)) {
				t.Errorf("%s writes %s for an entry with none:\n%s", w.name, s, doc)
			}
		}
	}
}

func TestContentTypes(t *testing.T) {
	if feed.ContentTypeAtom != "application/atom+xml; charset=utf-8" {
		t.Errorf("ContentTypeAtom = %q", feed.ContentTypeAtom)
	}
	if feed.ContentTypeRSS != "application/rss+xml; charset=utf-8" {
		t.Errorf("ContentTypeRSS = %q", feed.ContentTypeRSS)
	}
}

func TestSourceNeedsItsAddressAndID(t *testing.T) {
	for name, change := range map[string]func(*feed.Entry){
		"no SourceURL":         func(e *feed.Entry) { e.SourceURL = "" },
		"no SourceID":          func(e *feed.Entry) { e.SourceID = "" },
		"SourceID of controls": func(e *feed.Entry) { e.SourceID = "\x00" },
	} {
		f := readerFeed()
		change(&f.Entries[1])
		for _, w := range writers() {
			doc, err := w.write(f)
			if !errors.Is(err, feed.ErrSourceIncomplete) || doc != nil {
				t.Errorf("%s, %s: got %q, %v; want ErrSourceIncomplete", w.name, name, doc, err)
			}
		}
	}
}

func TestAtomSourceNamesItsFeed(t *testing.T) {
	doc, err := feed.Atom(readerFeed())
	if err != nil {
		t.Fatal(err)
	}
	want := `<source>
      <id>https://site.example/_/id/b-7f3a9c</id>
      <title>Ann&#39;s notes</title>
      <link rel="alternate" type="text/html" href="https://site.example/ann/"></link>
      <updated>2026-11-30T06:10:07Z</updated>
    </source>`
	want = strings.ReplaceAll(want, "&#39;", "'")
	if got := strings.Count(string(doc), want); got != len(readerFeed().Entries) {
		t.Errorf("Atom writes the source as wanted %d times, want %d:\n%s", got, len(readerFeed().Entries), doc)
	}
}

// TestFeedDropsSubscribe: the subscribe placeholder a post's HTML holds
// never reaches a feed, in either format.
func TestFeedDropsSubscribe(t *testing.T) {
	f := blogFeed()
	f.Entries = f.Entries[:1]
	f.Entries[0].Content = "<p>a</p>" + render.SubscribePlaceholder + "<p>b</p>"
	for _, c := range []struct {
		w       writer
		element string
	}{{writers()[0], "content"}, {writers()[1], "encoded"}} {
		t.Run(c.w.name, func(t *testing.T) {
			doc, err := c.w.write(f)
			if err != nil {
				t.Fatal(err)
			}
			got := texts(t, doc, c.element)
			if len(got) != 1 || got[0] != "<p>a</p><p>b</p>" {
				t.Errorf("%s decodes to %q, want the post without the placeholder", c.element, got)
			}
		})
	}
}
