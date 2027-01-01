// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package address_test

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/render"
)

func TestParsePageNumber(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want int
	}{
		{"1", 1},
		{"2", 2},
		{"10", 10},
		{"999999", 999_999},
	} {
		p, ok := address.ParsePageNumber(tc.in)
		if !ok || p.Number() != tc.want {
			t.Errorf("ParsePageNumber(%q) = %d, %t; want %d", tc.in, p.Number(), ok, tc.want)
		}
	}
	if p, _ := address.ParsePageNumber("1"); p != (address.PageNumber{}) {
		t.Errorf("ParsePageNumber(1) = %v, not the zero PageNumber", p)
	}
	for _, in := range []string{"", "0", "01", "002", "1000000", "9999999", "-2", "+2", " 2", "2 ", "1e3", "2.0", "٢", "２"} {
		if p, ok := address.ParsePageNumber(in); ok || p != (address.PageNumber{}) {
			t.Errorf("ParsePageNumber(%q) = %v, %t; want it refused", in, p, ok)
		}
	}
}

func TestPageNumberOf(t *testing.T) {
	if p := (address.PageNumber{}); p.Number() != 1 {
		t.Errorf("the zero PageNumber is page %d, want 1", p.Number())
	}
	for _, n := range []int{1, 2, address.MaxPage} {
		if p, ok := address.PageNumberOf(n); !ok || p.Number() != n {
			t.Errorf("PageNumberOf(%d) = %d, %t", n, p.Number(), ok)
		}
	}
	for _, n := range []int{0, -1, address.MaxPage + 1} {
		if p, ok := address.PageNumberOf(n); ok || p != (address.PageNumber{}) {
			t.Errorf("PageNumberOf(%d) = %v, %t; want it refused", n, p, ok)
		}
	}
}

func TestSitemapPartOf(t *testing.T) {
	if p := (address.SitemapPart{}); p.Number() != 0 {
		t.Errorf("the zero SitemapPart is %d, want 0", p.Number())
	}
	for _, n := range []int{1, 2, address.MaxSitemapPart} {
		if p, ok := address.SitemapPartOf(n); !ok || p.Number() != n {
			t.Errorf("SitemapPartOf(%d) = %d, %t", n, p.Number(), ok)
		}
	}
	for _, n := range []int{0, -1, address.MaxSitemapPart + 1} {
		if p, ok := address.SitemapPartOf(n); ok || p != (address.SitemapPart{}) {
			t.Errorf("SitemapPartOf(%d) = %v, %t; want it refused", n, p, ok)
		}
	}
}

func TestParseTagKey(t *testing.T) {
	long := strings.Repeat("é", address.MaxTagKeyRunes)
	// The keys of #ŀa, #ͺ and #ﷺ: what NFKC makes of a letter may hold a
	// middle dot or a space, even a leading one.
	for _, in := range []string{
		"go", "foo bar", "strasse", "日本語", "c_sharp", long, "l\u00B7a", " \u03B9", "\u13A0",
		"\u0635\u0644\u0649 \u0627\u0644\u0644\u0647 \u0639\u0644\u064A\u0647 \u0648\u0633\u0644\u0645",
	} {
		k, ok := address.ParseTagKey(in)
		if !ok || k.String() != in {
			t.Errorf("ParseTagKey(%q) = %q, %t; want it kept", in, k, ok)
		}
	}
	for _, in := range []string{
		"", "Go", "#go", "Straße", "ﬁ", long + "é", "a/b", "a\x00b", "a\nb", "\x7f", "\xff",
		" ", "a ", "a  b", "\u202E", "a\u202Eb", "a\u200Db", "a\u00ADb", "a-b", "a.b", "\uAB70",
	} {
		if k, ok := address.ParseTagKey(in); ok || k != (address.TagKey{}) {
			t.Errorf("ParseTagKey(%q) = %q, %t; want it refused", in, k, ok)
		}
	}
	if (address.TagKey{}).String() != "" {
		t.Error("the zero TagKey is not empty")
	}
}

// TestMaxTagKeyRunesHoldsEveryHashtagsKey sweeps every character a
// hashtag may hold for the longest key one character makes, and checks
// that MaxTagKeyRunes is the hashtag cap times that.
func TestMaxTagKeyRunesHoldsEveryHashtagsKey(t *testing.T) {
	most, worst := 0, rune(0)
	for r := rune(0); r <= unicode.MaxRune; r++ {
		if !unicode.IsLetter(r) && !unicode.IsMark(r) && !unicode.Is(unicode.Nd, r) && r != '_' {
			continue
		}
		if n := utf8.RuneCountInString(render.TagKey(string(r))); n > most {
			most, worst = n, r
		}
	}
	if want := render.MaxTagRunes * most; address.MaxTagKeyRunes != want {
		t.Fatalf("MaxTagKeyRunes = %d, want %d: %d characters times %+q's key of %d",
			address.MaxTagKeyRunes, want, render.MaxTagRunes, worst, most)
	}
}

func TestTheKeyOfTheLongestHashtagIsATag(t *testing.T) {
	for _, r := range []string{"ß", "\uFDFA", "\u0390"} {
		written := strings.Repeat(r, render.MaxTagRunes)
		key := render.TagKey(written)
		if k, ok := address.ParseTagKey(key); !ok || k.String() != key {
			t.Errorf("ParseTagKey(TagKey(%d × %+q)) = %q, %t; want the key, of %d characters",
				render.MaxTagRunes, r, k, ok, utf8.RuneCountInString(key))
		}
	}
}

func TestFeedFormat(t *testing.T) {
	for _, tc := range []struct {
		f    address.FeedFormat
		name string
	}{
		{address.FeedAtom, "atom"},
		{address.FeedRSS, "rss"},
	} {
		if tc.f.String() != tc.name {
			t.Errorf("%d.String() = %q, want %q", tc.f, tc.f.String(), tc.name)
		}
		if f, ok := address.ParseFeedFormat(tc.name); !ok || f != tc.f {
			t.Errorf("ParseFeedFormat(%q) = %v, %t", tc.name, f, ok)
		}
	}
	if address.FeedFormat(0) != address.FeedAtom {
		t.Error("the zero FeedFormat is not FeedAtom")
	}
	for _, in := range []string{"", "Atom", "json", "atom "} {
		if f, ok := address.ParseFeedFormat(in); ok {
			t.Errorf("ParseFeedFormat(%q) = %v, true", in, f)
		}
	}
	if s := address.FeedFormat(9).String(); s != "" {
		t.Errorf("FeedFormat(9).String() = %q", s)
	}
}
