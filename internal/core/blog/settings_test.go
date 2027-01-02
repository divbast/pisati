// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package blog_test

import (
	"errors"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/render"
)

// TestTitleDescriptionSignatureLengths holds each text to its bounds,
// counted in characters, not bytes: é is two bytes.
func TestTitleDescriptionSignatureLengths(t *testing.T) {
	title := func(s string) error { _, err := blog.ParseTitle(s); return err }
	description := func(s string) error { _, err := blog.ParseDescription(s); return err }
	signature := func(s string) error { _, err := blog.ParseSignature(s); return err }
	for _, c := range []struct {
		what  string
		parse func(string) error
		in    string
		err   error
	}{
		{what: "title", parse: title, in: "\u00E9"},
		{what: "title", parse: title, in: strings.Repeat("\u00E9", 100)},
		{what: "title", parse: title, in: strings.Repeat("\u00E9", 101), err: blog.ErrTitleLength},
		{what: "title", parse: title, in: "", err: blog.ErrTitleLength},
		{what: "title", parse: title, in: " \t ", err: blog.ErrTitleLength},
		{what: "title", parse: title, in: "  " + strings.Repeat("\u00E9", 100) + "  "},
		{what: "description", parse: description, in: ""},
		{what: "description", parse: description, in: strings.Repeat("\u00E9", 300)},
		{what: "description", parse: description, in: strings.Repeat("\u00E9", 301), err: blog.ErrDescriptionLength},
		{what: "signature", parse: signature, in: ""},
		{what: "signature", parse: signature, in: strings.Repeat("\u00E9", 2000)},
		{what: "signature", parse: signature, in: strings.Repeat("\u00E9", 2001), err: blog.ErrSignatureLength},
		// A browser sends a line break as two characters; it counts as one.
		{what: "signature", parse: signature, in: strings.Repeat("\u00E9\r\n", 1000)},
	} {
		if err := c.parse(c.in); !errors.Is(err, c.err) || (c.err == nil) != (err == nil) {
			t.Errorf("parsing the %s %q (%d characters) = %v, want %v", c.what, c.in, utf8.RuneCountInString(c.in), err, c.err)
		}
	}
	if blog.MaxTitleChars != 100 || blog.MaxDescriptionChars != 300 || blog.MaxSignatureChars != 2000 {
		t.Errorf("the bounds are %d, %d and %d; the plan says 100, 300 and 2,000",
			blog.MaxTitleChars, blog.MaxDescriptionChars, blog.MaxSignatureChars)
	}
}

func TestParseTitle(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{in: "My blog", want: "My blog"},
		{in: "  My blog \n", want: "My blog"},
		{in: "\u0645\u06CC\u200C\u062E\u0648\u0627\u0647\u0645", want: "\u0645\u06CC\u200C\u062E\u0648\u0627\u0647\u0645"}, // Persian, with a zero-width non-joiner
		{in: "a\u200Db\u200Ec\u200Fd", want: "a\u200Db\u200Ec\u200Fd"},                                                     // a zero-width joiner and the two direction marks
	} {
		got, err := blog.ParseTitle(c.in)
		if err != nil || got.String() != c.want {
			t.Errorf("ParseTitle(%q) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
	for _, in := range []string{
		"a\nb", "a\rb", "a\tb", "a\x00b", "a\x7fb", "a\u0085b", "a\u2028b", "a\u2029b", "a\xffb",
		"a\u202Ab", "a\u202Bb", "a\u202Cb", "a\u202Db", "a\u202Eb", "a\u2066b", "a\u2067b", "a\u2068b", "a\u2069b", // bidi embeddings, overrides and isolates
	} {
		got, err := blog.ParseTitle(in)
		if !errors.Is(err, blog.ErrTitleForm) || got != (blog.Title{}) {
			t.Errorf("ParseTitle(%q) = %q, %v; want no title and ErrTitleForm", in, got, err)
		}
	}
}

func TestParseDescription(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{in: "A *short* blog.", want: "A *short* blog."},
		{in: "one\ntwo", want: "one two"},
		{in: "one\r\ntwo", want: "one two"},
		{in: "one\rtwo", want: "one two"},
		{in: "one\u2028two\u2029three", want: "one two three"},
		{in: "\u202Eevil\u202C and \u2066isolated\u2069", want: "evil  and  isolated"},
		{in: "a\u200Cb\u200Fc", want: "a\u200Cb\u200Fc"},
		{in: "one\ttwo\x00", want: "one two"},
		{in: " \n spaced \n ", want: "spaced"},
		{in: "\n\n", want: ""},
		{in: "bad \xff byte", want: "bad \uFFFD byte"},
	} {
		got, err := blog.ParseDescription(c.in)
		if err != nil || got.String() != c.want {
			t.Errorf("ParseDescription(%q) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
}

func TestParseSignature(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{in: "Thanks for *reading*.", want: "Thanks for *reading*."},
		{in: "one\r\ntwo\rthree\n", want: "one\ntwo\nthree\n"},
		{in: "    indented code", want: "    indented code"},
		{in: "bad \xff byte", want: "bad \uFFFD byte"},
		{in: "one\x00two\x1bthree\x7ffour\u0085five\tsix\n", want: "one two three four five\tsix\n"},
	} {
		got, err := blog.ParseSignature(c.in)
		if err != nil || got.String() != c.want {
			t.Errorf("ParseSignature(%q) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
}

func TestDefaultSettings(t *testing.T) {
	n, err := blog.ParseName("alice")
	if err != nil {
		t.Fatal(err)
	}
	s := blog.DefaultSettings(n, blog.VisibilityPrivate)
	want := blog.Settings{
		Title:      mustTitle(t, "alice"),
		Visibility: blog.VisibilityPrivate,
		Look:       blog.Look{Accent: blog.DefaultAccentHue()},
	}
	if s != want {
		t.Errorf("DefaultSettings(alice, private) = %+v, want %+v", s, want)
	}
	if s.Zone.Name() != "UTC" || s.Zone != (blog.TimeZone{}) || s.Maths != render.MathsOff ||
		s.Lang != render.DefaultLang() || s.Dir != render.DirAuto || s.Format != blog.FormatBlog ||
		s.Look.Accent.Degrees() != 250 || s.Look.Width != blog.WidthMedium || s.Look.Scheme != blog.SchemeSystem ||
		s.Gopher != blog.GopherOn {
		t.Errorf("DefaultSettings(alice, private) = %+v; want UTC, maths off, en, auto, blog, 250, medium, system, "+
			"Gopher on", s)
	}
	if _, ok := s.Verification.URL(); ok || s.Description.String() != "" || s.Signature.String() != "" {
		t.Errorf("DefaultSettings(alice, private) = %+v; want no description, signature or link", s)
	}
	// A visibility that is not one of the constants starts the blog
	// unlisted, as the site's default does.
	for _, v := range []blog.Visibility{0, blog.Visibility(9)} {
		if got := blog.DefaultSettings(n, v).Visibility; got != blog.VisibilityUnlisted {
			t.Errorf("DefaultSettings(alice, %d).Visibility = %q, want unlisted", v, got)
		}
	}
}

func mustTitle(t *testing.T, s string) blog.Title {
	t.Helper()
	title, err := blog.ParseTitle(s)
	if err != nil {
		t.Fatalf("ParseTitle(%q): %v", s, err)
	}
	return title
}

// FuzzParseTitle checks that a title ParseTitle takes is trimmed, of 1
// to 100 characters, holds no control character or line break, and
// parses again to itself; and that each refusal is the one its rule
// gives.
func FuzzParseTitle(f *testing.F) {
	for _, s := range []string{"My blog", " x ", "", "a\nb", "a\xffb", "a\u202Eb", "a\u2067b", "a\u200Cb", strings.Repeat("\u00E9", 101)} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		title, err := blog.ParseTitle(s)
		trimmed := strings.TrimSpace(s)
		n := utf8.RuneCountInString(trimmed)
		switch {
		case err == nil:
			got := title.String()
			if got != trimmed || n < 1 || n > 100 || !utf8.ValidString(got) || strings.ContainsFunc(got, breaksLine) {
				t.Fatalf("ParseTitle(%q) = %q, which breaks a rule", s, got)
			}
			if again, err := blog.ParseTitle(got); err != nil || again != title {
				t.Fatalf("ParseTitle(%q) = %q, %v; want it to parse to itself", got, again, err)
			}
		case title != (blog.Title{}):
			t.Fatalf("ParseTitle(%q) refused it with %v, but gave %q", s, err, title)
		case errors.Is(err, blog.ErrTitleLength):
			if n >= 1 && n <= 100 {
				t.Fatalf("ParseTitle(%q), of %d characters trimmed: ErrTitleLength", s, n)
			}
		case errors.Is(err, blog.ErrTitleForm):
			if utf8.ValidString(trimmed) && !strings.ContainsFunc(trimmed, breaksLine) {
				t.Fatalf("ParseTitle(%q): ErrTitleForm", s)
			}
		default:
			t.Fatalf("ParseTitle(%q) = %v, which is none of its errors", s, err)
		}
	})
}

// breaksLine reports whether r is a control character, a line or
// paragraph separator, or a bidi embedding, override or isolate: what one
// line of plain text never holds.
func breaksLine(r rune) bool {
	return unicode.IsControl(r) || r == '\u2028' || r == '\u2029' ||
		(r >= '\u202A' && r <= '\u202E') || (r >= '\u2066' && r <= '\u2069')
}

// FuzzParseDescription checks that a description ParseDescription takes
// is one trimmed line of valid UTF-8, of 300 characters at most, that
// parses again to itself; and that it refuses only for length.
func FuzzParseDescription(f *testing.F) {
	for _, s := range []string{"A blog.", "one\r\ntwo", "a\u202Eb", "a\u2069b", " \n ", "\xff", strings.Repeat("\u00E9", 301)} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		d, err := blog.ParseDescription(s)
		if err != nil {
			if !errors.Is(err, blog.ErrDescriptionLength) || d != (blog.Description{}) {
				t.Fatalf("ParseDescription(%q) = %q, %v; want none and ErrDescriptionLength", s, d, err)
			}
			return
		}
		got := d.String()
		if utf8.RuneCountInString(got) > 300 || !utf8.ValidString(got) || strings.ContainsFunc(got, breaksLine) ||
			got != strings.TrimSpace(got) {
			t.Fatalf("ParseDescription(%q) = %q, which breaks a rule", s, got)
		}
		if again, err := blog.ParseDescription(got); err != nil || again != d {
			t.Fatalf("ParseDescription(%q) = %q, %v; want it to parse to itself", got, again, err)
		}
	})
}

// FuzzParseSignature checks that a signature ParseSignature takes is
// valid UTF-8 with no carriage return, of 2,000 characters at most, that
// parses again to itself; and that it refuses only for length.
func FuzzParseSignature(f *testing.F) {
	for _, s := range []string{"Thanks.", "a\r\nb", "\r", "\xff", strings.Repeat("\u00E9", 2001)} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		sig, err := blog.ParseSignature(s)
		if err != nil {
			if !errors.Is(err, blog.ErrSignatureLength) || sig != (blog.Signature{}) {
				t.Fatalf("ParseSignature(%q) = %q, %v; want none and ErrSignatureLength", s, sig, err)
			}
			return
		}
		got := sig.String()
		if utf8.RuneCountInString(got) > 2000 || !utf8.ValidString(got) || strings.Contains(got, "\r") {
			t.Fatalf("ParseSignature(%q) = %q, which breaks a rule", s, got)
		}
		if again, err := blog.ParseSignature(got); err != nil || again != sig {
			t.Fatalf("ParseSignature(%q) = %q, %v; want it to parse to itself", got, again, err)
		}
	})
}
