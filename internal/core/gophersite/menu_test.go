// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package gophersite_test

import (
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/gophersite"
	"github.com/pisati-platform/pisati/internal/core/plaintext"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/gopher"
	"github.com/pisati-platform/pisati/internal/gopher/gophertest"
)

// origin is the server every menu test builds for.
var origin = gophersite.Origin{Host: "example.org", Port: 7070, Contact: "me@example.org"}

// The times menus are built with.
var (
	day     = time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	changed = time.Date(2026, 12, 15, 10, 30, 0, 0, time.UTC)
	newest  = time.Date(2026, 12, 16, 8, 0, 0, 0, time.UTC)
)

// encodeBoth writes ats as a plain menu and as a $ answer, and reads each
// back with the strict reader, failing t when it refuses either.
func encodeBoth(t testing.TB, ats []gopher.Attributes) []gophertest.Line {
	t.Helper()
	items := make([]gopher.Item, len(ats))
	for i, at := range ats {
		items[i] = at.Item
	}
	plain, err := gopher.Encode(gopher.Menu{Items: items}, gopher.Plain{})
	if err != nil {
		t.Fatalf("Encode(menu): %v", err)
	}
	lines, err := gophertest.ReadMenu(plain)
	if err != nil {
		t.Fatalf("ReadMenu: %v\n%q", err, plain)
	}
	all, err := gopher.Encode(gopher.AttributeList{Of: ats}, gopher.AllAttributes{})
	if err != nil {
		t.Fatalf("Encode(attributes): %v", err)
	}
	sets, err := gophertest.ReadAttributes(all)
	if err != nil {
		t.Fatalf("ReadAttributes: %v\n%q", err, all)
	}
	if len(sets) != len(lines) {
		t.Fatalf("%d attribute sets for %d menu lines", len(sets), len(lines))
	}
	for i := range lines {
		if sets[i].Info != lines[i] {
			t.Errorf("line %d: +INFO %#v differs from the menu line %#v", i+1, sets[i].Info, lines[i])
		}
	}
	return lines
}

// TestMenuTitles builds lines from titles that hold what a menu must
// not show, and checks each is a visible line of at most 69 characters
// and columns, date included, that the strict reader accepts.
func TestMenuTitles(t *testing.T) {
	mia := miaBlog(t)
	post := gophersite.Web{Address: address.Post{Blog: mia, Slug: slugOf(t, "keeper")}}
	tests := []struct {
		name, title, want string
	}{
		{"tab", "The\tKeeper", "The Keeper"},
		{"carriage return", "The\rKeeper", "The Keeper"},
		{"line feed", "The\nKeeper\n.\n", "The Keeper ."},
		{"escape", "\x1b[31mRed\x1b[0m", "[31mRed[0m"},
		{"C1", "a\u0085b\u009bc", "a b" + "c"},
		{"right-to-left override", "abc\u202Edef", "abcdef"},
		{"only a zero-width space", "\u200B", "Untitled"},
		{"only directions", "\u202E\u2066\u200F", "Untitled"},
		{"only a combining mark", "\u0301", "Untitled"},
		{"empty", "", "Untitled"},
		{"only Hangul fillers", "\u3164\u115F\u1160\uFFA0", "Untitled"},
		{"only a Braille blank", "\u2800", "Untitled"},
		{"blank characters and spaces", "\u3164 \u2800\u00A0\u3000\u2800", "Untitled"},
		{"only ignorable characters", "\u034F\uFE0F\u180E\u2060\U000E0020", "Untitled"},
		{"a filler beside a letter", "\u3164A", "\u3164A"},
		{"200 emoji", strings.Repeat("\U0001F600", 200), strings.Repeat("\U0001F600", 28) + "…"},
		{"long", strings.Repeat("a", 100), strings.Repeat("a", 56) + "…"},
		{"not UTF-8", "a\xffb", "a\uFFFDb"},
	}
	for _, tt := range tests {
		menu := gophersite.Menu{
			At:       gophersite.Web{Address: address.BlogHome{Blog: mia}},
			Changed:  newest,
			Untitled: "Untitled",
			Entries:  []gophersite.Entry{{Type: gopher.TypeText, Text: tt.title, Date: day, To: post}},
		}
		ats, err := origin.Build(site.ModeMulti, menu)
		if err != nil {
			t.Errorf("%s: Build: %v", tt.name, err)
			continue
		}
		lines := encodeBoth(t, ats)
		got := lines[0].Display
		if want := "2026-12-14  " + tt.want; got != want {
			t.Errorf("%s: display %q, want %q", tt.name, got, want)
		}
		if n := utf8.RuneCountInString(got); n > gopher.MaxDisplay {
			t.Errorf("%s: display of %d characters", tt.name, n)
		}
		if c := plaintext.Columns(got); c > gopher.MaxDisplay {
			t.Errorf("%s: display of %d columns", tt.name, c)
		}
		if hasDirection(got) || !clean(got) {
			t.Errorf("%s: display %q holds a control or direction character", tt.name, got)
		}
	}
}

// TestBuild builds a blog's menu and checks each line's item and
// attributes.
func TestBuild(t *testing.T) {
	mia := miaBlog(t)
	at := gophersite.Web{Address: address.BlogHome{Blog: mia}}
	keeper := gophersite.Web{Address: address.Post{Blog: mia, Slug: slugOf(t, "lighthouse-keeper")}}
	menu := gophersite.Menu{
		At:       at,
		Changed:  newest,
		Untitled: "Untitled",
		Entries: []gophersite.Entry{
			{Type: gopher.TypeInfo, Text: "Mia's Notes", To: keeper, Changed: changed, Abstract: "ignored"},
			{Type: gopher.TypeInfo},
			{
				Type: gopher.TypeText, Text: "The Lighthouse Keeper", Date: day, To: keeper, Changed: changed,
				Lang: "en-AU", Abstract: "\nShe\twrote\x1b to the \u202Eharbour.\u2066  \r\n\r\nEvery\u200F night.\u061C\n\n", Size: 2049,
			},
			{Type: gopher.TypeText, Text: "About", To: gophersite.Web{Address: address.Post{Blog: mia, Slug: slugOf(t, "about")}}, Size: -3},
			{Type: gopher.TypeMenu, Text: "Tags", To: gophersite.Tags{Blog: mia}},
			{Type: gopher.TypeSearch, Text: "Search this blog", To: gophersite.Web{Address: address.BlogSearch{Blog: mia}}},
			{Type: gopher.TypeHTML, Text: "Read this blog on the web", To: linkTo(t, "https://example.org/mia/")},
		},
	}
	ats, err := origin.Build(site.ModeMulti, menu)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	lines := encodeBoth(t, ats)
	want := []gophertest.Line{
		{Type: 'i', Display: "Mia's Notes", Selector: "/mia/"},
		{Type: 'i', Display: "", Selector: "/mia/"},
		{Type: '0', Display: "2026-12-14  The Lighthouse Keeper", Selector: "/mia/lighthouse-keeper"},
		{Type: '0', Display: "About", Selector: "/mia/about"},
		{Type: '1', Display: "Tags", Selector: "/mia/tags"},
		{Type: '7', Display: "Search this blog", Selector: "/mia/search"},
		{Type: 'h', Display: "Read this blog on the web", Selector: "URL:https://example.org/mia/"},
	}
	for i := range want {
		want[i].Host, want[i].Port = "example.org", 7070
		if lines[i] != want[i] {
			t.Errorf("line %d = %#v, want %#v", i+1, lines[i], want[i])
		}
	}
	tests := []struct {
		i        int
		modified time.Time
		views    []gopher.View
		abstract string
	}{
		{0, newest, nil, ""},
		{1, newest, nil, ""},
		{2, changed, []gopher.View{{Type: "Text/plain", Lang: "En_AU", Size: 2049}}, "She wrote to the harbour.\n\nEvery night."},
		{3, newest, []gopher.View{{Type: "Text/plain"}}, ""},
		{4, newest, nil, ""},
		{5, newest, nil, ""},
		{6, newest, nil, ""},
	}
	for _, tt := range tests {
		a := ats[tt.i]
		if a.Admin != (gopher.Admin{Email: "me@example.org", Modified: tt.modified}) {
			t.Errorf("line %d: Admin = %#v", tt.i+1, a.Admin)
		}
		if !equalViews(a.Views, tt.views) {
			t.Errorf("line %d: Views = %#v, want %#v", tt.i+1, a.Views, tt.views)
		}
		if a.Abstract != tt.abstract {
			t.Errorf("line %d: Abstract = %q, want %q", tt.i+1, a.Abstract, tt.abstract)
		}
	}
}

// equalViews reports whether a and b hold the same views.
func equalViews(a, b []gopher.View) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// TestBuildRefuses returns ErrMenu for a menu whose lines cannot be
// written.
func TestBuildRefuses(t *testing.T) {
	mia := miaBlog(t)
	at := gophersite.Web{Address: address.BlogHome{Blog: mia}}
	text := gophersite.Entry{Type: gopher.TypeText, Text: "Keeper", To: at}
	tests := []struct {
		name string
		o    gophersite.Origin
		menu gophersite.Menu
	}{
		{"no place", origin, gophersite.Menu{Changed: newest, Entries: []gophersite.Entry{text}}},
		{"no date", origin, gophersite.Menu{At: at, Entries: []gophersite.Entry{text}}},
		{"no date for an info line", origin, gophersite.Menu{At: at, Entries: []gophersite.Entry{{Type: gopher.TypeInfo, Changed: newest}}}},
		{"leads nowhere", origin, gophersite.Menu{At: at, Changed: newest, Entries: []gophersite.Entry{{Type: gopher.TypeText, Text: "x"}}}},
		{"no Untitled", origin, gophersite.Menu{At: at, Changed: newest, Untitled: "\u200B", Entries: []gophersite.Entry{{Type: gopher.TypeText, To: at}}}},
		{"no host", gophersite.Origin{Port: 70, Contact: "me@example.org"}, gophersite.Menu{At: at, Changed: newest, Entries: []gophersite.Entry{text}}},
		{"no type", origin, gophersite.Menu{At: at, Changed: newest, Entries: []gophersite.Entry{{Text: "x", To: at}}}},
	}
	for _, tt := range tests {
		if _, err := tt.o.Build(site.ModeMulti, tt.menu); !errors.Is(err, gophersite.ErrMenu) {
			t.Errorf("%s: Build error %v, want ErrMenu", tt.name, err)
		}
	}
}

// TestOriginURL writes gopher:// addresses as RFC 4266 does.
func TestOriginURL(t *testing.T) {
	std := gophersite.Origin{Host: "example.org", Port: 70}
	tests := []struct {
		o        gophersite.Origin
		t        gopher.Type
		selector string
		want     string
	}{
		{std, gopher.TypeText, "/mia/lh", "gopher://example.org/0/mia/lh"},
		{origin, gopher.TypeText, "/mia/lh", "gopher://example.org:7070/0/mia/lh"},
		{std, gopher.TypeMenu, "/mia/tag/海", "gopher://example.org/1/mia/tag/%E6%B5%B7"},
		{std, gopher.TypeMenu, "", "gopher://example.org/1"},
		{std, gopher.TypeText, "/a%25b c?d#e", "gopher://example.org/0/a%2525b%20c%3Fd%23e"},
		{std, gopher.TypeHTML, "URL:https://x.example/", "gopher://example.org/hURL:https://x.example/"},
		{gophersite.Origin{Host: "::1", Port: 7070}, gopher.TypeMenu, "/", "gopher://[::1]:7070/1/"},
	}
	for _, tt := range tests {
		if got := tt.o.URL(tt.t, tt.selector); got != tt.want {
			t.Errorf("URL(%q, %q) = %q, want %q", tt.t, tt.selector, got, tt.want)
		}
	}
}

// TestLangCode writes a post's language as a Gopher+ view does.
func TestLangCode(t *testing.T) {
	tests := []struct{ tag, want string }{
		{"en-AU", "En_AU"},
		{"zh-Hant-TW", "Zh_TW"},
		{"en", "En"},
		{"EN_au", "En_AU"},
		{"fa-IR", "Fa_IR"},
		{"ast", "Ast"},
		{"es-419", "Es"},
		{"de-x-ch", "De"},
		{"sr-Latn", "Sr"},
		{"", ""},
		{"und", ""},
		{"x-private", ""},
		{"e", ""},
		{"engl", ""},
		{"e1", ""},
		{"en US", ""},
	}
	for _, tt := range tests {
		if got := gophersite.LangCode(tt.tag); got != tt.want {
			t.Errorf("LangCode(%q) = %q, want %q", tt.tag, got, tt.want)
		}
	}
}
