// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package gophersite_test

import (
	"testing"
	"time"
	"unicode/utf8"

	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/gophersite"
	"github.com/pisati-platform/pisati/internal/core/plaintext"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/gopher"
	"github.com/pisati-platform/pisati/internal/gopher/gophertest"
)

// FuzzParseSelector reads any selector in each mode, and checks that
// what parses has a clean selector that reads back as the same place.
func FuzzParseSelector(f *testing.F) {
	for _, s := range []string{
		"", "/", "caps.txt", "/caps.txt", "/mia", "/mia/", "/mia/tag/%E6%B5%B7", "/mia/tag/海/page/2",
		"/mia/tags/page/3", "/blogs/page/2", "/mia/feed/rss", "/read/tag/x", "/mia/a%25b", "/mia/%",
		"/sitemap-3.xml", "URL:https://example.org/a?b=c#d", "URL:http://[::1]:8080/", "/lighthouse-keeper/",
	} {
		f.Add(s, uint8(0))
		f.Add(s, uint8(1))
		f.Add(s, uint8(2))
	}
	mia := miaBlog(f)
	f.Fuzz(func(t *testing.T, s string, how uint8) {
		m, own := site.ModeMulti, blog.Name{}
		switch how % 3 {
		case 1:
			m, own = site.ModeSingle, mia
		case 2:
			m = site.ModeSingle
		}
		p, ok := gophersite.ParseSelector(m, own, s)
		if !ok {
			return
		}
		sel := gophersite.Selector(m, p)
		if !clean(sel) {
			t.Fatalf("ParseSelector(%q) = %#v, whose selector %q holds a control character", s, p, sel)
		}
		back, ok := gophersite.ParseSelector(m, own, sel)
		if !ok || back != p {
			t.Fatalf("ParseSelector(%q) = %#v; its selector %q reads back as %#v, %v", s, p, sel, back, ok)
		}
	})
}

// FuzzBuild builds a menu from any text, abstract and language, and
// checks that the strict reader accepts the menu and every attribute
// list, and that each line is within 69 characters and columns.
func FuzzBuild(f *testing.F) {
	f.Add("The Lighthouse Keeper", "She wrote.\n\nEvery night.", "en-AU", 2049, true)
	f.Add("\x1b[2J\u202E\t\r\n", "\x00\t\r.\n+INFO: x", "zh-Hant-TW", 0, false)
	f.Add("\u200B", "", "", -1, true)
	f.Add("\U0001F468\u200D\U0001F469\u200D\U0001F467"+"日本語のタイトル", "\xff\xfe", "x-y", 1<<40, false)
	mia := miaBlog(f)
	at := gophersite.Web{Address: address.BlogHome{Blog: mia}}
	link := linkTo(f, "https://example.org/mia/")
	f.Fuzz(func(t *testing.T, title, abstract, lang string, size int, dated bool) {
		var date time.Time
		if dated {
			date = day
		}
		menu := gophersite.Menu{At: at, Changed: newest, Untitled: "Untitled"}
		for _, typ := range []gopher.Type{gopher.TypeInfo, gopher.TypeText, gopher.TypeMenu, gopher.TypeSearch, gopher.TypeHTML} {
			var to gophersite.Place = at
			if typ == gopher.TypeHTML {
				to = link
			}
			menu.Entries = append(menu.Entries, gophersite.Entry{
				Type: typ, Text: title, Date: date, To: to, Lang: lang, Abstract: abstract, Size: size,
			})
		}
		ats, err := origin.Build(site.ModeMulti, menu)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		lines := encodeBoth(t, ats)
		for i, l := range lines {
			if utf8.RuneCountInString(l.Display) > gopher.MaxDisplay || plaintext.Columns(l.Display) > gopher.MaxDisplay {
				t.Errorf("line %d: display %q is too long", i+1, l.Display)
			}
			if hasDirection(l.Display) {
				t.Errorf("line %d: display %q holds a direction character", i+1, l.Display)
			}
			if i > 0 && looksBlank(l.Display) {
				t.Errorf("line %d leads somewhere and shows nothing: %q", i+1, l.Display)
			}
		}
		for _, a := range ats {
			if hasDirection(a.Abstract) {
				t.Errorf("abstract %q holds a direction character", a.Abstract)
			}
			one, err := gopher.Encode(gopher.AttributeList{Of: []gopher.Attributes{a}}, gopher.ItemAttributes{})
			if err != nil {
				t.Fatalf("Encode(!): %v", err)
			}
			if _, err := gophertest.ReadAttributes(one); err != nil {
				t.Fatalf("ReadAttributes(!): %v\n%q", err, one)
			}
		}
	})
}
