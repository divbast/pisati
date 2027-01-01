// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mailkit_test

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/pisati-platform/pisati/internal/mailkit"
)

// update rewrites the golden files from what EncodeFlowed gives now:
// go test ./internal/mailkit -run 'Golden' -args -update.
var update = flag.Bool("update", false, "rewrite the golden files from what EncodeFlowed gives now")

// maxLine is the longest line RFC 5322 section 2.1.1 recommends, which
// no encoded line passes unless it holds one word.
const maxLine = 78

// TestEncodeFlowedGolden encodes each testdata/flowed/NAME.txt and
// compares the result byte for byte with NAME.golden.
func TestEncodeFlowedGolden(t *testing.T) {
	dir, err := os.OpenRoot(filepath.Join("testdata", "flowed"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := dir.Close(); err != nil {
			t.Error(err)
		}
	})
	for _, name := range []string{"paragraphs", "long-word", "from", "quoted", "signature", "cjk"} {
		t.Run(name, func(t *testing.T) {
			in, err := dir.ReadFile(name + ".txt")
			if err != nil {
				t.Fatal(err)
			}
			got := mailkit.EncodeFlowed(string(in), mailkit.FlowedWidth)
			if *update {
				if err := dir.WriteFile(name+".golden", []byte(got), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			want, err := dir.ReadFile(name + ".golden")
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Errorf("EncodeFlowed(%s.txt) differs from %s.golden:\n got: %q\nwant: %q", name, name, got, want)
			}
			if back := mailkit.DecodeFlowed(got); back != string(in) {
				t.Errorf("DecodeFlowed(EncodeFlowed(%s.txt)) = %q, want the input back", name, back)
			}
		})
	}
}

// TestEncodeFlowedTable checks the wire form of the cases the golden
// files do not show.
func TestEncodeFlowedTable(t *testing.T) {
	cases := []struct {
		name, in string
		width    int
		want     string
	}{
		{"empty", "", 72, ""},
		{"short", "hello", 72, "hello"},
		{"break at the width", "aaaa bbbb cccc", 10, "aaaa bbbb \ncccc"},
		{"trailing space counts", "aaaa bbbb cccc dd", 9, "aaaa \nbbbb \ncccc dd"},
		{"leading space stuffed", " indented", 72, "  indented"},
		{"continuation starting with a space stuffed", "aaaa  bbbb", 5, "aaaa \n  \nbbbb"},
		{"continuation starting with > stuffed", "aaaa >bbb", 5, "aaaa \n >bbb"},
		{"continuation starting From stuffed", "aaaa From x", 6, "aaaa \n From \nx"},
		{"quote depth kept on every piece", "> aaaa bbbb", 7, "> aaaa \n> bbbb"},
		{"nested quote kept on every piece", ">> aaaa bbbb", 8, ">> aaaa \n>> bbbb"},
		{"quote without a space", ">aaaa bbbb", 6, ">aaaa \n>bbbb"},
		{"quote without a space, continuation with a space", ">aaaa  bbbb", 6, ">aaaa \n>  \n>bbbb"},
		{"quote without a space, continuation with >", ">aaaa >bbb", 6, ">aaaa \n> >bbb"},
		{"quoted From is not stuffed again", "> From x", 72, "> From x"},
		{"empty quote line", ">", 72, ">"},
		{"trailing spaces dropped", "abc  \n>  ", 72, "abc\n>"},
		{"signature kept", "-- ", 72, "-- "},
		{"quoted signature kept", "> -- ", 72, "> -- "},
		{"no break leaves a lone signature mark", "-- word", 3, "-- word"},
		{"a signature mark stays with the next word", "-- word more", 3, "-- word \nmore"},
		{"lines stay apart", "a\nb\n", 72, "a\nb\n"},
		{"width below one puts each word alone", "aa bb", 0, "aa \nbb"},
	}
	for _, c := range cases {
		if got := mailkit.EncodeFlowed(c.in, c.width); got != c.want {
			t.Errorf("%s: EncodeFlowed(%q, %d) = %q, want %q", c.name, c.in, c.width, got, c.want)
		}
	}
}

// TestDecodeFlowedTable checks how DecodeFlowed reads lines that
// EncodeFlowed never writes.
func TestDecodeFlowedTable(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"flowed lines join", "a \nb", "a b"},
		{"stuffing removed", " From x", "From x"},
		{"quote depth change ends the paragraph", "> a \nb", "> a \nb"},
		{"last line flowed", "a ", "a "},
		{"signature is never flowed", "a\n-- \nb", "a\n-- \nb"},
		{"a flowed line ends at a signature", "a \n-- \nb", "a \n-- \nb"},
		{"quoted flowed lines join", "> a \n> b", "> a b"},
	}
	for _, c := range cases {
		if got := mailkit.DecodeFlowed(c.in); got != c.want {
			t.Errorf("%s: DecodeFlowed(%q) = %q, want %q", c.name, c.in, got, c.want)
		}
	}
}

// TestFlowedRoundTrip holds DecodeFlowed(EncodeFlowed(t)) == t for texts
// with no CR and no trailing spaces, at several widths.
func TestFlowedRoundTrip(t *testing.T) {
	texts := []string{
		"",
		"\n",
		"one line",
		"a\n\nb\n",
		strings.Repeat("word ", 40) + "end",
		"From the start\nFrom again",
		" leading\n  two leading",
		"> quoted " + strings.Repeat("text ", 30) + "end",
		">> nested " + strings.Repeat("deep ", 30) + "end",
		">no space " + strings.Repeat("x ", 50) + "y",
		">>>",
		"a >b >c >d >e",
		"a  b   c    d",
		"-- \nsig",
		"> -- \n> quoted sig",
		"-- word -- word -- end",
		"x -- y",
		"From From From From From From",
		strings.Repeat("長", 200),
		"mixed 日本語 text with " + strings.Repeat("ü", 90) + " words",
	}
	for _, width := range []int{0, 1, 5, 10, 40, mailkit.FlowedWidth} {
		for _, text := range texts {
			enc := mailkit.EncodeFlowed(text, width)
			if got := mailkit.DecodeFlowed(enc); got != text {
				t.Errorf("width %d: DecodeFlowed(EncodeFlowed(%q)) = %q (encoded %q)", width, text, got, enc)
			}
		}
	}
}

// longLine is a paragraph of 1 MiB on one line, words of five letters
// and a space, as a long text pasted with no paragraph breaks gives.
func longLine() string {
	return strings.Repeat("words ", 1<<20/6)
}

// longLineBound is how long EncodeFlowed may take on longLine: a layout
// that rescans the rest of the line for each piece takes seconds on it,
// while one that reads each rune a bounded number of times takes a few
// milliseconds, even under the race detector on a slow machine.
const longLineBound = time.Second

// TestEncodeFlowedLongLineIsLinear lays out a 1 MiB line within
// longLineBound, and every piece but the last is soft-broken.
func TestEncodeFlowedLongLineIsLinear(t *testing.T) {
	text := longLine()
	start := time.Now()
	got := mailkit.EncodeFlowed(text, mailkit.FlowedWidth)
	if took := time.Since(start); took > longLineBound {
		t.Errorf("EncodeFlowed of a %d-byte line took %v, want at most %v", len(text), took, longLineBound)
	}
	lines := strings.Split(got, "\n")
	for i, line := range lines[:len(lines)-1] {
		if !strings.HasSuffix(line, " ") || utf8.RuneCountInString(line) > mailkit.FlowedWidth {
			t.Fatalf("piece %d is %q, want a soft-broken piece of at most %d characters", i, line, mailkit.FlowedWidth)
		}
	}
}

// BenchmarkEncodeFlowedLongLine lays out longLine.
func BenchmarkEncodeFlowedLongLine(b *testing.B) {
	text := longLine()
	b.SetBytes(int64(len(text)))
	for b.Loop() {
		mailkit.EncodeFlowed(text, mailkit.FlowedWidth)
	}
}

// oneWord reports whether an encoded line, less its quote marks, one
// stuffing space and its trailing space, holds no space. A leading "-- "
// does not count: the encoder keeps it with the next word, since alone
// it would read as a signature mark.
func oneWord(line string) bool {
	content := strings.TrimLeft(line, ">")
	content = strings.TrimPrefix(content, " ")
	content = strings.TrimSuffix(content, " ")
	content = strings.TrimPrefix(content, "-- ")
	return !strings.Contains(content, " ")
}

// FuzzEncodeFlowed holds EncodeFlowed's promises: decoding gives the
// text back when it has no CR and no line ending in a space, and no line
// passes 78 characters unless it holds one word.
func FuzzEncodeFlowed(f *testing.F) {
	for _, s := range []string{"", "a b c", "> quoted text", "From x", "-- \nsig", " x", "a >b", "-- x y"} {
		f.Add(s, mailkit.FlowedWidth)
	}
	f.Add(strings.Repeat("word ", 30)+"end", 10)
	f.Fuzz(func(t *testing.T, text string, width int) {
		width = min(max(width, -1), 200)
		enc := mailkit.EncodeFlowed(text, width)
		for line := range strings.SplitSeq(enc, "\n") {
			if utf8.RuneCountInString(line) > max(maxLine, width) && !oneWord(line) {
				t.Fatalf("EncodeFlowed(%q, %d) wrote the line %q of %d characters with more than one word",
					text, width, line, utf8.RuneCountInString(line))
			}
		}
		if strings.Contains(text, "\r") {
			return
		}
		for line := range strings.SplitSeq(text, "\n") {
			if strings.HasSuffix(line, " ") {
				return
			}
		}
		if got := mailkit.DecodeFlowed(enc); got != text {
			t.Fatalf("DecodeFlowed(EncodeFlowed(%q, %d)) = %q (encoded %q)", text, width, got, enc)
		}
	})
}

// FuzzDecodeFlowed holds that DecodeFlowed reads any text without
// panicking and never makes it longer.
func FuzzDecodeFlowed(f *testing.F) {
	for _, s := range []string{"", "a \nb", "> a \n> b", "> a \nb", " From x", "-- \n", ">>> \n>> x"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, text string) {
		if got := mailkit.DecodeFlowed(text); len(got) > len(text) {
			t.Fatalf("DecodeFlowed(%q) = %q, longer than its input", text, got)
		}
	})
}
