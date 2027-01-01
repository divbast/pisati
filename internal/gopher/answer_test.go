// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package gopher_test

import (
	"errors"
	"strconv"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/gopher"
)

// item builds an item the test knows is valid.
func item(t *testing.T, typ gopher.Type, display, selector string) gopher.Item {
	t.Helper()
	it, err := gopher.NewItem(typ, display, selector, "example.org", 70)
	if err != nil {
		t.Fatalf("NewItem(%q, %q, %q): %v", typ, display, selector, err)
	}
	return it
}

// encode returns Encode's answer, failing the test on an error.
func encode(t *testing.T, a gopher.Answer, ask gopher.Ask) string {
	t.Helper()
	b, err := gopher.Encode(a, ask)
	if err != nil {
		t.Fatalf("Encode(%#v, %#v): %v", a, ask, err)
	}
	return string(b)
}

func TestEncodeText(t *testing.T) {
	tests := []struct {
		name string
		body string
		ask  gopher.Ask
		want string
	}{
		{"plain", ".a\nb", gopher.Plain{}, "..a\r\nb\r\n.\r\n"},
		{"fetch", ".a\nb", gopher.Fetch{}, "+7\r\n.a\r\nb\r\n"},
		{"plain, CRLF and a last line end", ".a\r\nb\n", gopher.Plain{}, "..a\r\nb\r\n.\r\n"},
		{"plain, a line that is a dot", "a\n.\nb", gopher.Plain{}, "a\r\n..\r\nb\r\n.\r\n"},
		{"plain, empty", "", gopher.Plain{}, ".\r\n"},
		{"fetch, empty", "", gopher.Fetch{}, "+0\r\n"},
		{"plain, blank lines and a tab", "\n\tcode\n", gopher.Plain{}, "\r\n\tcode\r\n.\r\n"},
		{"fetch, in a view", "é", gopher.Fetch{View: "Text/plain", Lang: "En_AU"}, "+4\r\né\r\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := encode(t, gopher.Text{Body: tt.body}, tt.ask); got != tt.want {
				t.Errorf("Encode(Text{%q}) = %q, want %q", tt.body, got, tt.want)
			}
		})
	}
}

func TestEncodeMenu(t *testing.T) {
	menu := gopher.Menu{Items: []gopher.Item{
		item(t, gopher.TypeInfo, "Mia's Notes", "/mia"),
		item(t, gopher.TypeText, "The Lighthouse Keeper", "/mia/lh"),
		item(t, gopher.TypeSearch, "Search this blog", "/mia/search"),
	}}
	lines := "iMia's Notes\t/mia\texample.org\t70\t+\r\n" +
		"0The Lighthouse Keeper\t/mia/lh\texample.org\t70\t+\r\n" +
		"7Search this blog\t/mia/search\texample.org\t70\t+\r\n"
	if got, want := encode(t, menu, gopher.Plain{}), lines+".\r\n"; got != want {
		t.Errorf("plain menu = %q, want %q", got, want)
	}
	if got, want := encode(t, menu, gopher.Fetch{}), "+"+strconv.Itoa(len(lines))+"\r\n"+lines; got != want {
		t.Errorf("Gopher+ menu = %q, want %q", got, want)
	}
	if got, want := encode(t, gopher.Menu{}, gopher.Plain{}), ".\r\n"; got != want {
		t.Errorf("empty plain menu = %q, want %q", got, want)
	}
}

func TestEncodeDocument(t *testing.T) {
	body := []byte("<p>.\r\n</p>\n")
	if got := encode(t, gopher.Document{Body: body}, gopher.Plain{}); got != string(body) {
		t.Errorf("plain document = %q, want %q", got, body)
	}
	if got, want := encode(t, gopher.Document{Body: body}, gopher.Fetch{}), "+11\r\n"+string(body); got != want {
		t.Errorf("Gopher+ document = %q, want %q", got, want)
	}
}

func TestEncodeFailure(t *testing.T) {
	moved := item(t, gopher.TypeText, "The Lighthouse Keeper", "/mia/keeper")
	tests := []struct {
		name string
		f    gopher.Failure
		ask  gopher.Ask
		want string
	}{
		{
			"not available",
			gopher.Failure{Code: gopher.CodeUnavailable, Contact: "me@example.org", Message: "There is nothing at this address."},
			gopher.Fetch{},
			"--1\r\n1 <me@example.org>\r\nThere is nothing at this address.\r\n.\r\n",
		},
		{
			"try again later, to an attribute request",
			gopher.Failure{Code: gopher.CodeTryLater, Contact: "me@example.org", Message: "The server is busy."},
			gopher.ItemAttributes{},
			"--1\r\n2 <me@example.org>\r\nThe server is busy.\r\n.\r\n",
		},
		{
			"no contact",
			gopher.Failure{Code: gopher.CodeUnavailable, Message: "Gone."},
			gopher.AllAttributes{},
			"--1\r\n1\r\nGone.\r\n.\r\n",
		},
		{
			"moved",
			gopher.Failure{Code: gopher.CodeMoved, Contact: "me@example.org", Message: "This post has moved.", MovedTo: moved},
			gopher.Fetch{},
			"--1\r\n3 0The Lighthouse Keeper\t/mia/keeper\texample.org\t70\t+\r\n<me@example.org>\r\nThis post has moved.\r\n.\r\n",
		},
		{
			"a message of two lines, one led by a dot",
			gopher.Failure{Code: gopher.CodeUnavailable, Message: "One.\n.Two"},
			gopher.Fetch{},
			"--1\r\n1\r\nOne.\r\n..Two\r\n.\r\n",
		},
		{
			"plain",
			gopher.Failure{Code: gopher.CodeUnavailable, Contact: "me@example.org", Message: "There is nothing at this address."},
			gopher.Plain{},
			"3There is nothing at this address.\t\terror.host\t1\t+\r\n.\r\n",
		},
		{
			"plain, moved",
			gopher.Failure{Code: gopher.CodeMoved, Message: "This post has moved.", MovedTo: moved},
			gopher.Plain{},
			"3This post has moved.\t\terror.host\t1\t+\r\n.\r\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := encode(t, tt.f, tt.ask); got != tt.want {
				t.Errorf("Encode = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestEncodeRefuses(t *testing.T) {
	good := item(t, gopher.TypeText, "A", "/a")
	attrs := gopher.AttributeList{Of: []gopher.Attributes{{Item: good, Admin: admin()}}}
	tests := []struct {
		name string
		a    gopher.Answer
		ask  gopher.Ask
	}{
		{"no answer", nil, gopher.Plain{}},
		{"no ask", gopher.Text{Body: "a"}, nil},
		{"text to an attribute request", gopher.Text{Body: "a"}, gopher.ItemAttributes{}},
		{"menu to an attribute request", gopher.Menu{}, gopher.AllAttributes{}},
		{"document to an attribute request", gopher.Document{}, gopher.ItemAttributes{}},
		{"attributes to a plain request", attrs, gopher.Plain{}},
		{"attributes to a fetch", attrs, gopher.Fetch{}},
		{"two items to !", gopher.AttributeList{Of: append(attrs.Of, attrs.Of...)}, gopher.ItemAttributes{}},
		{"no items to !", gopher.AttributeList{}, gopher.ItemAttributes{}},
		{"text with an escape", gopher.Text{Body: "a\x1b[2Jb"}, gopher.Plain{}},
		{"text with a lone CR", gopher.Text{Body: "a\rb"}, gopher.Fetch{}},
		{"text ending in a lone CR", gopher.Text{Body: "a\r"}, gopher.Fetch{}},
		{"text with a C1 control", gopher.Text{Body: "a\u0085b"}, gopher.Plain{}},
		{"text with DEL", gopher.Text{Body: "a\x7fb"}, gopher.Plain{}},
		{"text not UTF-8", gopher.Text{Body: "a\xffb"}, gopher.Plain{}},
		{"menu with a zero item", gopher.Menu{Items: []gopher.Item{{}}}, gopher.Plain{}},
		{"no code", gopher.Failure{Message: "x"}, gopher.Fetch{}},
		{"no message", gopher.Failure{Code: gopher.CodeUnavailable}, gopher.Fetch{}},
		{"no plain message", gopher.Failure{Code: gopher.CodeUnavailable}, gopher.Plain{}},
		{"unknown code", gopher.Failure{Code: 4, Message: "x"}, gopher.Fetch{}},
		{"moved without a place", gopher.Failure{Code: gopher.CodeMoved, Message: "x"}, gopher.Fetch{}},
		{"moved, no contact, a message led by <", gopher.Failure{Code: gopher.CodeMoved, Message: "<a@b>", MovedTo: good}, gopher.Fetch{}},
		{"a place but not moved", gopher.Failure{Code: gopher.CodeUnavailable, Message: "x", MovedTo: good}, gopher.Fetch{}},
		{"contact in brackets", gopher.Failure{Code: gopher.CodeUnavailable, Contact: "<a@b>", Message: "x"}, gopher.Fetch{}},
		{"message with a tab", gopher.Failure{Code: gopher.CodeUnavailable, Message: "a\tb"}, gopher.Fetch{}},
		{"plain message of two lines", gopher.Failure{Code: gopher.CodeUnavailable, Message: "a\nb"}, gopher.Plain{}},
		{"plain message of 70 characters", gopher.Failure{Code: gopher.CodeUnavailable, Message: strings.Repeat("é", 70)}, gopher.Plain{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, err := gopher.Encode(tt.a, tt.ask)
			if !errors.Is(err, gopher.ErrAnswer) {
				t.Fatalf("Encode(%#v, %#v) = %q, %v, want ErrAnswer", tt.a, tt.ask, b, err)
			}
			if b != nil {
				t.Errorf("Encode refused but returned %q", b)
			}
		})
	}
}

func TestNewItem(t *testing.T) {
	tests := []struct {
		name                    string
		typ                     gopher.Type
		display, selector, host string
		port                    int
		err                     error
	}{
		{"text", gopher.TypeText, "A post", "/a", "example.org", 70, nil},
		{"each type: menu", gopher.TypeMenu, "", "", "h", 1, nil},
		{"each type: error", gopher.TypeError, "", "", "h", 65535, nil},
		{"each type: html", gopher.TypeHTML, "", "URL:https://example.org/", "h", 70, nil},
		{"69 characters", gopher.TypeInfo, strings.Repeat("é", 69), "", "h", 70, nil},
		{"70 characters", gopher.TypeInfo, strings.Repeat("é", 70), "", "h", 70, gopher.ErrItem},
		{"unknown type", gopher.Type('9'), "a", "", "h", 70, gopher.ErrItem},
		{"zero type", gopher.Type(0), "a", "", "h", 70, gopher.ErrItem},
		{"no host", gopher.TypeText, "a", "", "", 70, gopher.ErrItem},
		{"port 0", gopher.TypeText, "a", "", "h", 0, gopher.ErrItem},
		{"port 65536", gopher.TypeText, "a", "", "h", 65536, gopher.ErrItem},
		{"tab in display", gopher.TypeText, "a\tb", "", "h", 70, gopher.ErrField},
		{"CR in selector", gopher.TypeText, "a", "/a\r", "h", 70, gopher.ErrField},
		{"LF in host", gopher.TypeText, "a", "", "h\n", 70, gopher.ErrField},
		{"NUL in selector", gopher.TypeText, "a", "\x00", "h", 70, gopher.ErrField},
		{"escape in display", gopher.TypeText, "\x1b[31m", "", "h", 70, gopher.ErrField},
		{"C1 control in display", gopher.TypeText, "a\u009bb", "", "h", 70, gopher.ErrField},
		{"display not UTF-8", gopher.TypeText, "a\xff", "", "h", 70, gopher.ErrField},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := gopher.NewItem(tt.typ, tt.display, tt.selector, tt.host, tt.port)
			if !errors.Is(err, tt.err) || (tt.err == nil && err != nil) {
				t.Errorf("NewItem error = %v, want %v", err, tt.err)
			}
		})
	}
}
