// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package sitemap_test

import (
	"bytes"
	"encoding/xml"
	"errors"
	"flag"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/core/sitemap"
)

// update rewrites the golden files from what the package writes now:
// go test ./internal/core/sitemap -run 'Golden' -args -update.
var update = flag.Bool("update", false, "rewrite the golden files from what the package writes now")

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
		t.Errorf("%s differs from what the package writes:\n%s", name, doc)
	}
}

// tehran is a zone away from UTC, so a test sees whether times are
// written in UTC.
var tehran = time.FixedZone("Tehran", 3*3600+30*60)

func TestURLSetGolden(t *testing.T) {
	doc, err := sitemap.URLSet([]sitemap.URL{
		{Loc: "https://site.example/ann/", Modified: time.Date(2026, 11, 30, 9, 5, 7, 123_000_000, tehran)},
		{Loc: "https://site.example/ann/euler"},
		{Loc: "https://site.example/ann/tag/maths&go"},
	})
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "urlset.golden.xml", doc)
}

func TestIndexGolden(t *testing.T) {
	doc, err := sitemap.Index([]sitemap.URL{
		{Loc: "https://site.example/sitemap-1.xml", Modified: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)},
		{Loc: "https://site.example/sitemap-2.xml"},
	})
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "index.golden.xml", doc)
}

func TestEmptyDocumentsAreWellFormed(t *testing.T) {
	for name, write := range map[string]func([]sitemap.URL) ([]byte, error){
		"urlset": sitemap.URLSet, "index": sitemap.Index,
	} {
		doc, err := write(nil)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		wellFormed(t, doc)
	}
}

func TestURLSetRefusesTooMany(t *testing.T) {
	urls := make([]sitemap.URL, sitemap.MaxURLs+1)
	for i := range urls {
		urls[i].Loc = "https://site.example/a"
	}
	if _, err := sitemap.URLSet(urls); !errors.Is(err, sitemap.ErrTooMany) {
		t.Errorf("URLSet(%d) error = %v, want ErrTooMany", len(urls), err)
	}
	if _, err := sitemap.Index(urls); !errors.Is(err, sitemap.ErrTooMany) {
		t.Errorf("Index(%d) error = %v, want ErrTooMany", len(urls), err)
	}
	if _, err := sitemap.URLSet(urls[:sitemap.MaxURLs]); err != nil {
		t.Errorf("URLSet(%d) error = %v, want none", sitemap.MaxURLs, err)
	}
}

func TestParts(t *testing.T) {
	for _, c := range []struct {
		name           string
		total, perFile int
		want           int
	}{
		{"none", 0, sitemap.MaxURLs, 0},
		{"negative", -3, sitemap.MaxURLs, 0},
		{"one full file", 50_000, sitemap.MaxURLs, 0},
		{"just past one", 50_001, sitemap.MaxURLs, 2},
		{"three full files", 150_000, sitemap.MaxURLs, 3},
		{"small files", 7, 3, 3},
		{"exactly small", 3, 3, 0},
		{"no size means the limit", 50_001, 0, 2},
		{"a size past the limit is cut to it", 50_001, 90_000, 2},
	} {
		if got := sitemap.Parts(c.total, c.perFile); got != c.want {
			t.Errorf("%s: Parts(%d, %d) = %d, want %d", c.name, c.total, c.perFile, got, c.want)
		}
	}
}

func TestLocIsEscaped(t *testing.T) {
	const loc = "https://site.example/ann/q?a=1&b=<2>“東京é"
	doc, err := sitemap.URLSet([]sitemap.URL{{Loc: loc}})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(doc, []byte("a=1&amp;b=&lt;2&gt;")) {
		t.Errorf("address is not escaped:\n%s", doc)
	}
	var back struct {
		URLs []struct {
			Loc string `xml:"loc"`
		} `xml:"url"`
	}
	if err := xml.Unmarshal(doc, &back); err != nil {
		t.Fatal(err)
	}
	if len(back.URLs) != 1 || back.URLs[0].Loc != loc {
		t.Errorf("address reads back as %+v, want %q", back.URLs, loc)
	}
}

func TestLocDropsWhatXMLForbids(t *testing.T) {
	doc, err := sitemap.URLSet([]sitemap.URL{{Loc: "https://site.example/a\x00b\x0bc\xffd"}})
	if err != nil {
		t.Fatal(err)
	}
	wellFormed(t, doc)
	if !bytes.Contains(doc, []byte("<loc>https://site.example/abcd</loc>")) {
		t.Errorf("forbidden characters stay:\n%s", doc)
	}
}

func TestModifiedIsInUTC(t *testing.T) {
	doc, err := sitemap.URLSet([]sitemap.URL{{Loc: "https://site.example/", Modified: time.Date(2026, 11, 30, 2, 0, 0, 0, tehran)}})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(doc, []byte("<lastmod>2026-11-29T22:30:00Z</lastmod>")) {
		t.Errorf("lastmod is not UTC:\n%s", doc)
	}
}

// wellFormed fails the test unless doc is XML all the way through.
func wellFormed(t *testing.T, doc []byte) {
	t.Helper()
	d := xml.NewDecoder(bytes.NewReader(doc))
	for {
		if _, err := d.Token(); err != nil {
			if err.Error() != "EOF" {
				t.Fatalf("not well-formed: %v\n%s", err, doc)
			}
			return
		}
	}
}

func TestNoLineBreaksInTheWayOfXML(t *testing.T) {
	doc, err := sitemap.URLSet([]sitemap.URL{{Loc: "https://site.example/a"}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(doc), "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n") || !bytes.HasSuffix(doc, []byte("</urlset>\n")) {
		t.Errorf("document has the wrong frame:\n%s", doc)
	}
}
