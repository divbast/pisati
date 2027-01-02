// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render_test

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/pisati-platform/pisati/internal/core/render"
)

func TestSlugify(t *testing.T) {
	for _, tc := range []struct {
		name, in, want string
	}{
		{"punctuation", "Hello, World!", "hello-world"},
		{"hyphens at either end", "  --a--  ", "a"},
		{"full width", "Ｆｕｌｌ ｗｉｄｔｈ", "full-width"},
		{"ligature", "ﬁle", "file"},
		{"Greek", "Ελληνικά Νέα", "ελληνικά-νέα"},
		{"Persian", "سلام دنیا", "سلام-دنیا"},
		{"zero-width non-joiner", "می\u200Cخواهم", "می-خواهم"},
		{"bidi override", "a\u202Eb", "a-b"},
		{"zero-width space", "a\u200Bb", "a-b"},
		{"variation selector", "a\uFE0Fb", "a-b"},
		{"ideographic variation selector", "漢\U000E0100字", "漢-字"},
		{"combining grapheme joiner", "a\u034Fb", "a-b"},
		{"Hangul filler", "a\u3164b", "a-b"},
		{"half-width Hangul filler", "a\uFFA0b", "a-b"},
		{"Japanese", "日本語のタイトル", "日本語のタイトル"},
		{"emoji only", "🎉🎉", ""},
		{"dotted capital I", "İstanbul", strings.ToLower("İstanbul")},
		{"digits", "Top 10 of 2026", "top-10-of-2026"},
		{"other numbers", "Ⅻ ½", "xii-1-2"},
		{"not UTF-8", "a\xffb", "a-b"},
		{"not UTF-8 before a compatibility character", "\xf6\u03d2", "\u03c5"},
		{"a mark only a small letter joins", "W\u030A", "\u1E98"},
		{"empty", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := render.Slugify(tc.in, render.MaxSlugRunes)
			if got != tc.want {
				t.Fatalf("Slugify(%q) = %q, want %q", tc.in, got, tc.want)
			}
			if again := render.Slugify(got, render.MaxSlugRunes); again != got {
				t.Fatalf("Slugify(%q) = %q, not %q", got, again, got)
			}
		})
	}
}

func TestSlugifyCuts(t *testing.T) {
	for _, tc := range []struct {
		name, in string
		// atHyphen is whether the cut must fall where a hyphen was.
		atHyphen bool
	}{
		// ﷺ is one character that NFKC spells as 18, three spaces among them.
		{"one long ligature", strings.Repeat("ﷺ", 10), true},
		{"words", strings.Repeat("word ", 40), true},
		{"one long word", strings.Repeat("x", 200), false},
		{"combining marks", "a" + strings.Repeat("\u0301", 200), false},
		{"marks after hyphens", strings.Repeat("a\u0301\u0302 ", 40), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := render.Slugify(tc.in, render.MaxSlugRunes)
			n := utf8.RuneCountInString(got)
			if n == 0 || n > render.MaxSlugRunes {
				t.Fatalf("Slugify(%q) has %d characters, want 1 to %d", tc.in, n, render.MaxSlugRunes)
			}
			whole := render.Slugify(tc.in, 10*utf8.RuneCountInString(tc.in))
			if !strings.HasPrefix(whole, got) {
				t.Fatalf("Slugify(%q) = %q, not a start of %q", tc.in, got, whole)
			}
			if tc.atHyphen && whole[len(got)] != '-' {
				t.Fatalf("Slugify(%q) = %q, cut inside a word of %q", tc.in, got, whole)
			}
			if again := render.Slugify(got, render.MaxSlugRunes); again != got {
				t.Fatalf("Slugify(%q) = %q, not %q", got, again, got)
			}
		})
	}
}

func TestSlugifyNothingFits(t *testing.T) {
	if got := render.Slugify("abc", 0); got != "" {
		t.Fatalf(`Slugify("abc", 0) = %q, want ""`, got)
	}
	if got := render.Slugify("abc def", 5); got != "abc" {
		t.Fatalf(`Slugify("abc def", 5) = %q, want "abc"`, got)
	}
}

func TestTagKey(t *testing.T) {
	for _, tc := range []struct{ a, b string }{
		{"#Straße", "STRASSE"},
		{"ﬁx", "fix"},
		{"Ｔａｇ", "tag"},
		{"#Café", "cafe\u0301"},
		{"می\u200Cخواهم", "میخواهم"},
	} {
		if a, b := render.TagKey(tc.a), render.TagKey(tc.b); a != b || a == "" {
			t.Errorf("TagKey(%q) = %q and TagKey(%q) = %q, want one key", tc.a, a, tc.b, b)
		}
	}
	if a, b := render.TagKey("Tag"), render.TagKey("Tags"); a == b {
		t.Errorf("TagKey gives Tag and Tags one key, %q", a)
	}
}

func TestTagKeyFoldsCherokeeToCapitals(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"\u13A0", "\u13A0"},
		{"\uAB70", "\u13A0"},
		{"\u13F0", "\u13F0"},
		{"\u13F8", "\u13F0"},
		{"\uABBF\u13F5", "\u13EF\u13F5"},
	} {
		if got := render.TagKey(tc.in); got != tc.want {
			t.Errorf("TagKey(%+q) = %+q, want %+q", tc.in, got, tc.want)
		}
	}
}

// TestTagKeyIsItsOwnKey checks every character a hashtag may hold, alone
// and after a letter: the key of a tag's key is that key, so the key a
// post records names its tag page.
func TestTagKeyIsItsOwnKey(t *testing.T) {
	for r := rune(0); r <= unicode.MaxRune; r++ {
		if !unicode.IsLetter(r) && !unicode.IsMark(r) && !unicode.Is(unicode.Nd, r) && r != '_' {
			continue
		}
		for _, s := range []string{string(r), "a" + string(r)} {
			if k := render.TagKey(s); render.TagKey(k) != k {
				t.Errorf("TagKey(%+q) = %+q, whose key is %+q", s, k, render.TagKey(k))
			}
		}
	}
}

func TestBreaksLine(t *testing.T) {
	for _, r := range []rune{'\n', '\r', '\t', 0, 0x7f, 0x85, '\u2028', '\u2029', '\u202A', '\u202E', '\u2066', '\u2069'} {
		if !render.BreaksLine(r) {
			t.Errorf("BreaksLine(%U) = false, want true", r)
		}
	}
	for _, r := range []rune{'a', ' ', '\u200C', '\u200D', '\u200E', '\u200F', '\u2065', '\u206A', 'ش'} {
		if render.BreaksLine(r) {
			t.Errorf("BreaksLine(%U) = true, want false", r)
		}
	}
}

// slugRune is whether r may be in a slug: a letter, a mark, a decimal
// digit or the hyphen.
func slugRune(r rune) bool {
	return r == '-' || unicode.IsLetter(r) || unicode.IsMark(r) || unicode.Is(unicode.Nd, r)
}

func FuzzSlugify(f *testing.F) {
	for _, s := range []string{
		"Hello, World!", "  --a--  ", "ﷺ", "İstanbul", "a\u202Eb", "🎉", "\xff",
		"a" + strings.Repeat("\u0301", 200), "ᴬ", "ß", "ǅ", "ﬀ",
		"\xf6\u03d2", "W\u030A",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got := render.Slugify(s, render.MaxSlugRunes)
		if again := render.Slugify(got, render.MaxSlugRunes); again != got {
			t.Fatalf("Slugify(%q) = %q, but Slugify(%q) = %q", s, got, got, again)
		}
		if n := utf8.RuneCountInString(got); n > render.MaxSlugRunes {
			t.Fatalf("Slugify(%q) = %q, %d characters", s, got, n)
		}
		if strings.HasPrefix(got, "-") || strings.HasSuffix(got, "-") || strings.Contains(got, "--") {
			t.Fatalf("Slugify(%q) = %q, with a stray hyphen", s, got)
		}
		// A slug names a file of the export, so it never names a path
		// outside its folder.
		if strings.ContainsAny(got, `/\.`) {
			t.Fatalf("Slugify(%q) = %q, which could name a path outside its folder", s, got)
		}
		if i := strings.IndexFunc(got, func(r rune) bool { return !slugRune(r) }); i >= 0 {
			t.Fatalf("Slugify(%q) = %q, which holds %q", s, got, got[i:])
		}
		// A short bound makes most inputs cut.
		short := 1 + len(s)%12
		cut := render.Slugify(s, short)
		if again := render.Slugify(cut, short); again != cut || utf8.RuneCountInString(cut) > short {
			t.Fatalf("Slugify(%q, %d) = %q, but Slugify(%q, %d) = %q", s, short, cut, cut, short, again)
		}
		if !strings.HasPrefix(got, cut) {
			t.Fatalf("Slugify(%q, %d) = %q, not a start of %q", s, short, cut, got)
		}
	})
}
