// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package plaintext_test

import (
	"errors"
	"flag"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/plaintext"
)

// update rewrites the golden files from what Layout gives now:
// go test ./internal/core/plaintext -run TestLayoutGolden -args -update.
var update = flag.Bool("update", false, "rewrite the golden files from what Layout gives now")

// labels are the words every test lays out pictures, sound, film and
// frames with.
var labels = plaintext.Labels{
	Image:   "Image",
	ImageOf: "Image: %s",
	Video:   "Video",
	Audio:   "Audio",
	Embed:   "Embedded page",
}

// page is the post every test's relative links resolve against.
var page = &url.URL{Scheme: "https", Host: "blog.example", Path: "/mia/the-coast"}

// heads are the title and date of the golden cases that have them.
var heads = map[string][2]string{
	"lighthouse": {"The Lighthouse Keeper", "14 December 2026"},
	"headings":   {"The Coast", "1 December 2026"},
}

// TestLayoutGolden lays out each testdata/NAME.html.in, with
// testdata/NAME.sig.html.in as its signature when there is one, and
// compares the text with testdata/NAME.txt byte for byte.
func TestLayoutGolden(t *testing.T) {
	data := os.DirFS("testdata")
	sources, err := fs.Glob(data, "*.html.in")
	if err != nil {
		t.Fatal(err)
	}
	cases := 0
	for _, src := range sources {
		if strings.HasSuffix(src, ".sig.html.in") {
			continue
		}
		cases++
		name := strings.TrimSuffix(src, ".html.in")
		t.Run(name, func(t *testing.T) {
			body, err := fs.ReadFile(data, src)
			if err != nil {
				t.Fatal(err)
			}
			sig, err := fs.ReadFile(data, name+".sig.html.in")
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				t.Fatal(err)
			}
			d := plaintext.Document{
				Title:     heads[name][0],
				Date:      heads[name][1],
				Body:      plaintext.Part{HTML: string(body), Page: page},
				Signature: plaintext.Part{HTML: string(sig), Page: page},
			}
			got, err := plaintext.Layout(d, labels)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join("testdata", name+".txt")
			if *update {
				if err := os.WriteFile(path, []byte(got), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			want, err := fs.ReadFile(data, name+".txt")
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Errorf("Layout differs from %s:\n got:\n%s\nwant:\n%s", path, got, want)
			}
			checkText(t, got, string(body), string(sig))
		})
	}
	if cases == 0 {
		t.Fatal("no golden cases")
	}
}

// TestOneNumberPerAddress: an address linked three times, once
// relatively, has one number, and is listed once.
func TestOneNumberPerAddress(t *testing.T) {
	body := `<p><a href="https://blog.example/mia/">one</a>, <a href="/mia/">two</a> and <a href="https://blog.example/mia/">three</a>.</p>`
	got, err := plaintext.Layout(plaintext.Document{Body: plaintext.Part{HTML: body, Page: page}}, labels)
	if err != nil {
		t.Fatal(err)
	}
	want := "one [1], two [1] and three [1].\n\n[1] https://blog.example/mia/\n"
	if got != want {
		t.Errorf("Layout = %q, want %q", got, want)
	}
}

// TestLinkEndsInsideWord: a link's number goes after the whole word its
// link ends in, or after the link in a script written without spaces.
func TestLinkEndsInsideWord(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"inside", `foo<a href="https://e.org/">bar</a>baz qux`, "foobarbaz [1] qux"},
		{"plural", `two <a href="https://e.org/">cat</a>s.`, "two cats [1]."},
		{"possessive", `<a href="https://e.org/">Mia</a>’s and <a href="https://e.org/">Bo</a>'s`, "Mia’s [1] and Bo's [1]"},
		{"closing quote", `'<a href="https://e.org/">Mia</a>' said`, "'Mia [1]' said"},
		{"two links in one word", `<a href="https://e.org/">foo</a><a href="https://e.net/">bar</a>!`, "foobar [1] [2]!"},
		{"Korean", `<a href="https://e.org/">서울</a>에서 왔다`, "서울에서 [1] 왔다"},
		{"no spaces between words", `<a href="https://e.org/">港</a>の手紙`, "港 [1]の手紙"},
		{"no spaces, then digits", `<a href="https://e.org/">東京</a>2027年の春`, "東京 [1]2027年の春"},
		{"a long vowel mark, then digits", `<a href="https://e.org/">サーバー</a>2台`, "サーバー [1]2台"},
		{"a vowel sign of Thai, then digits", `<a href="https://e.org/">ที่</a>2027`, "ที่ [1]2027"},
		{"no text", `a <a href="https://e.org/"></a> b`, "a [1] b"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := plaintext.Layout(plaintext.Document{Body: plaintext.Part{HTML: "<p>" + tc.body + "</p>", Page: page}}, labels)
			if err != nil {
				t.Fatal(err)
			}
			if line, _, _ := strings.Cut(got, "\n"); line != tc.want {
				t.Errorf("Layout starts %q, want %q", line, tc.want)
			}
		})
	}
}

// TestLayoutDropsControls: no control character from a writer reaches
// the text but a tab inside code; text that is not UTF-8 is replaced.
func TestLayoutDropsControls(t *testing.T) {
	tests := []struct {
		name string
		d    plaintext.Document
		want string
	}{
		{
			name: "escape and C1 sequences",
			d:    plaintext.Document{Body: plaintext.Part{HTML: "a\x1b[2Jb\u009b31mc"}},
			want: "a[2Jb31mc\n",
		},
		{
			name: "character references",
			d:    plaintext.Document{Body: plaintext.Part{HTML: "a&#x1b;[2Jb&#x7f;c&#8;d"}},
			want: "a[2Jbcd\n",
		},
		{
			name: "delete, carriage return and form feed",
			d:    plaintext.Document{Body: plaintext.Part{HTML: "a\x7fb\rc\fd"}},
			want: "ab c d\n",
		},
		{
			name: "not UTF-8",
			d:    plaintext.Document{Body: plaintext.Part{HTML: "a\xffb"}},
			want: "a\ufffdb\n",
		},
		{
			name: "title and date",
			d:    plaintext.Document{Title: "T\x1b]0;x\x07itle", Date: "1\u0085May\x00"},
			want: "T]0;xitle\n1 May\n",
		},
		{
			name: "code keeps its tabs",
			d:    plaintext.Document{Body: plaintext.Part{HTML: "<pre>\ta\x1b[31m\u009bb\r\n</pre>"}},
			want: "    \ta[31mb\n",
		},
		{
			name: "addresses",
			d: plaintext.Document{Body: plaintext.Part{
				HTML: "<a href=\"https://e.org/?q=a\u009bb c\">x</a>",
			}},
			want: "x [1]\n\n[1] https://e.org/?q=a%C2%9Bb%20c\n",
		},
		{
			name: "format characters in addresses",
			d: plaintext.Document{Body: plaintext.Part{
				HTML: `<a href="https://e.org/?q=a&#x202e;gpj.exe">x</a> <a href="mailto:a&#x2066;b@e.org">y</a>`,
			}},
			want: "x [1] y [2]\n\n[1] https://e.org/?q=a%E2%80%AEgpj.exe\n[2] mailto:a%E2%81%A6b@e.org\n",
		},
		{
			name: "directional marks stay",
			d:    plaintext.Document{Body: plaintext.Part{HTML: "a\u202eb\u2066c\u2069"}},
			want: "a\u202eb\u2066c\u2069\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := plaintext.Layout(tt.d, labels)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("Layout = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestLayoutEmpty: a document with nothing in it is one line break, and
// a title alone is its line.
func TestLayoutEmpty(t *testing.T) {
	tests := []struct {
		name string
		d    plaintext.Document
		want string
	}{
		{name: "nothing", d: plaintext.Document{}, want: "\n"},
		{name: "spaces and empty blocks", d: plaintext.Document{
			Title: " \t", Body: plaintext.Part{HTML: "<p> </p><ul><li></li></ul><div><br></div>"},
		}, want: "*\n"},
		{name: "a comment and the subscribe form", d: plaintext.Document{
			Body: plaintext.Part{HTML: `<!-- x --><div data-pisati="subscribe"></div>`},
		}, want: "\n"},
		{name: "title alone", d: plaintext.Document{Title: "Storm season"}, want: "Storm season\n"},
		{name: "date alone", d: plaintext.Document{Date: "2 December 2026"}, want: "2 December 2026\n"},
		{name: "signature alone", d: plaintext.Document{
			Signature: plaintext.Part{HTML: "<p>Mia</p>"},
		}, want: "Mia\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := plaintext.Layout(tt.d, labels)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("Layout = %q, want %q", got, tt.want)
			}
		})
	}
}

// TestLayoutTooDeep: HTML nested deeper than the parser allows is
// refused with ErrTooDeep, in the body or the signature.
func TestLayoutTooDeep(t *testing.T) {
	deep := strings.Repeat("<div>", 600)
	for _, d := range []plaintext.Document{
		{Body: plaintext.Part{HTML: deep}},
		{Signature: plaintext.Part{HTML: deep}},
	} {
		if _, err := plaintext.Layout(d, labels); !errors.Is(err, plaintext.ErrTooDeep) {
			t.Errorf("Layout of 600 nested divs = %v, want ErrTooDeep", err)
		}
	}
}

// TestListNumbers: an ordered list counts from its start, or from an
// item's value, only when the number has at most six digits, as the
// cleaning policy keeps them; a larger one is ignored, so the count
// never overflows.
func TestListNumbers(t *testing.T) {
	tests := []struct {
		name, body, want string
	}{
		{"six digits", `<ol start="999999"><li>a</li><li>b</li></ol>`, "999999. a\n1000000. b\n"},
		{"too large a start", `<ol start="9223372036854775807"><li>a</li><li>b</li></ol>`, "1. a\n2. b\n"},
		{"too large a value", `<ol><li value="1000000">a</li><li>b</li></ol>`, "1. a\n2. b\n"},
		{"negative", `<ol start="-3"><li>a</li></ol>`, "1. a\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := plaintext.Layout(plaintext.Document{Body: plaintext.Part{HTML: tt.body}}, labels)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("Layout = %q, want %q", got, tt.want)
			}
		})
	}
}
