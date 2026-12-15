// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package plaintext_test

import (
	"errors"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/divbast/pisati/internal/core/plaintext"
)

// width is the text's width in columns.
const width = 70

// reMarker is a word that leads a line before its text: a quotation's
// mark, a list item's bullet or number, or a link's number.
var reMarker = regexp.MustCompile(`^(>|\*|-?[0-9]+\.|\[[0-9]+\])$`)

// reCode is HTML that may hold code or display maths, whose lines are
// never wrapped.
var reCode = regexp.MustCompile(`(?i)<(pre|math)`)

// checkText fails t unless text, laid out from the HTML h, holds the
// layout's promises: valid UTF-8 with no control character but LF and
// TAB, no trailing spaces, one LF at the end, and every line at most 70
// columns, or code, or one word that cannot be broken after its markers.
func checkText(t *testing.T, h, text string) {
	t.Helper()
	if !utf8.ValidString(text) {
		t.Fatalf("text is not UTF-8: %q", text)
	}
	if !strings.HasSuffix(text, "\n") || (text != "\n" && strings.HasSuffix(text, "\n\n")) {
		t.Errorf("text does not end in one line break: %q", text)
	}
	code := reCode.MatchString(h)
	for line := range strings.SplitSeq(strings.TrimSuffix(text, "\n"), "\n") {
		for _, r := range line {
			if unicode.IsControl(r) && r != '\t' {
				t.Errorf("line holds control character %U: %q", r, line)
			}
		}
		if strings.TrimRight(line, " \t") != line {
			t.Errorf("line ends in a space: %q", line)
		}
		if plaintext.Columns(line) <= width {
			continue
		}
		rest := line
		for strings.HasPrefix(rest, ">") {
			rest = strings.TrimPrefix(strings.TrimPrefix(rest, ">"), " ")
		}
		if code && strings.HasPrefix(rest, " ") {
			continue
		}
		// The layout separates words with spaces alone: a no-break
		// space is inside a word.
		fields := strings.FieldsFunc(line, func(r rune) bool { return r == ' ' })
		for _, f := range fields[:len(fields)-1] {
			if !reMarker.MatchString(f) {
				t.Errorf("line is %d columns wide, and not one word: %q", plaintext.Columns(line), line)
				break
			}
		}
	}
}

// FuzzLayout: Layout never panics, and its text keeps every promise
// checkText checks, whatever the HTML.
func FuzzLayout(f *testing.F) {
	data := os.DirFS("testdata")
	golden, err := fs.Glob(data, "*.html.in")
	if err != nil {
		f.Fatal(err)
	}
	for _, name := range golden {
		h, err := fs.ReadFile(data, name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add("A title", string(h), "")
	}
	f.Add("", "<ol start=\"99999999999999999999\"><li>x</li></ol>", "<p>sig</p>")
	f.Add("t", strings.Repeat("<blockquote><ul><li>", 60)+strings.Repeat("word ", 40), "")
	f.Add("t", "<table><tr><td>"+strings.Repeat("cell ", 30)+"<td>b</table>", "")
	f.Add("\x1b[31m", "a\x1b[2Jb\u009b31mc<pre>\tx\x00</pre>", "\xff")
	f.Add("t", "<a href=\"#x\">a</a><a href=\"%zz\">b</a><img><video></video><math><mi>x</mi></math>", "")
	f.Fuzz(func(t *testing.T, title, body, sig string) {
		d := plaintext.Document{
			Title:     title,
			Body:      plaintext.Part{HTML: body, Page: page},
			Signature: plaintext.Part{HTML: sig, Page: page},
		}
		got, err := plaintext.Layout(d, labels)
		if errors.Is(err, plaintext.ErrTooDeep) {
			return
		}
		if err != nil {
			t.Fatalf("Layout: %v", err)
		}
		checkText(t, body+sig, got)
	})
}
