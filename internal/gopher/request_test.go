// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package gopher_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/gopher"
)

func TestParseRequest(t *testing.T) {
	tests := []struct {
		name string
		line string
		want gopher.Request
		err  error
	}{
		// What the Minnesota client sends.
		{"root, empty line", "", gopher.Request{Ask: gopher.Plain{}}, nil},
		{"root, all attributes", "\t$", gopher.Request{Ask: gopher.AllAttributes{}}, nil},
		{"menu", "/mia/tags\t$", gopher.Request{Selector: "/mia/tags", Ask: gopher.AllAttributes{}}, nil},
		{"post attributes", "/mia/lh\t!", gopher.Request{Selector: "/mia/lh", Ask: gopher.ItemAttributes{}}, nil},
		{
			"post in a view", "/mia/lh\t+Text/plain En_AU",
			gopher.Request{Selector: "/mia/lh", Ask: gopher.Fetch{View: "Text/plain", Lang: "En_AU"}},
			nil,
		},
		{
			"search", "/mia/search\tkeeper\t$",
			gopher.Request{Selector: "/mia/search", Words: "keeper", Ask: gopher.AllAttributes{}},
			nil,
		},
		// Plain requests.
		{"selector", "/a", gopher.Request{Selector: "/a", Ask: gopher.Plain{}}, nil},
		{"search words", "/a\twords", gopher.Request{Selector: "/a", Words: "words", Ask: gopher.Plain{}}, nil},
		{"words starting with $", "/a\t$100", gopher.Request{Selector: "/a", Words: "$100", Ask: gopher.Plain{}}, nil},
		{"words starting with !", "/a\t!important", gopher.Request{Selector: "/a", Words: "!important", Ask: gopher.Plain{}}, nil},
		{"words starting with +", "/a\t+a b c", gopher.Request{Selector: "/a", Words: "+a b c", Ask: gopher.Plain{}}, nil},
		{"line end CRLF", "/a\r\n", gopher.Request{Selector: "/a", Ask: gopher.Plain{}}, nil},
		{"line end LF", "/a\n", gopher.Request{Selector: "/a", Ask: gopher.Plain{}}, nil},
		// Gopher+ requests.
		{"default view", "/a\t+", gopher.Request{Selector: "/a", Ask: gopher.Fetch{}}, nil},
		{"view without a language", "/a\t+Text/plain", gopher.Request{Selector: "/a", Ask: gopher.Fetch{View: "Text/plain"}}, nil},
		{"no data", "/a\t+\t0", gopher.Request{Selector: "/a", Ask: gopher.Fetch{}}, nil},
		{"search with no data", "/a\tw\t+\t0", gopher.Request{Selector: "/a", Words: "w", Ask: gopher.Fetch{}}, nil},
		{"search item's attributes", "/a\t\t!", gopher.Request{Selector: "/a", Ask: gopher.ItemAttributes{}}, nil},
		{
			"named blocks", "/a\t!+INFO+ADMIN",
			gopher.Request{Selector: "/a", Ask: gopher.ItemAttributes{Blocks: []string{"+INFO", "+ADMIN"}}},
			nil,
		},
		{
			"named blocks, spaced", "/a\t!+INFO +ADMIN",
			gopher.Request{Selector: "/a", Ask: gopher.ItemAttributes{Blocks: []string{"+INFO", "+ADMIN"}}},
			nil,
		},
		{
			"menu's named blocks", "/a\t$+VIEWS+ABSTRACT",
			gopher.Request{Selector: "/a", Ask: gopher.AllAttributes{Blocks: []string{"+VIEWS", "+ABSTRACT"}}},
			nil,
		},
		// Refused.
		{"data sent", "/a\t+\t1", gopher.Request{}, gopher.ErrData},
		{"search with data sent", "/a\tw\t+\t1", gopher.Request{}, gopher.ErrData},
		{"four fields", "/a\tb\tc\td", gopher.Request{}, gopher.ErrMalformed},
		{"five fields", "/a\tb\t+\t0\te", gopher.Request{}, gopher.ErrMalformed},
		{"invalid UTF-8", "/a\xff", gopher.Request{}, gopher.ErrMalformed},
		{"CR inside", "/a\rb", gopher.Request{}, gopher.ErrMalformed},
		{"LF inside", "/a\nb", gopher.Request{}, gopher.ErrMalformed},
		{"NUL", "/a\x00", gopher.Request{}, gopher.ErrMalformed},
		{"third field not Gopher+", "/a\tb\tc", gopher.Request{}, gopher.ErrMalformed},
		{"unknown data flag", "/a\t+\t2", gopher.Request{}, gopher.ErrMalformed},
		{"data flag after !", "/a\t!\t0", gopher.Request{}, gopher.ErrMalformed},
		{"view with a blank name", "/a\tw\t+ En_AU", gopher.Request{}, gopher.ErrMalformed},
		{"view with three words", "/a\tw\t+Text/plain En_AU x", gopher.Request{}, gopher.ErrMalformed},
		{"block without a plus", "/a\tw\t!INFO", gopher.Request{}, gopher.ErrMalformed},
		{"empty block name", "/a\tw\t!+INFO+", gopher.Request{}, gopher.ErrMalformed},
		{"two spaces between blocks", "/a\tw\t!+INFO  +ADMIN", gopher.Request{}, gopher.ErrMalformed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := gopher.ParseRequest(tt.line)
			if !errors.Is(err, tt.err) || (tt.err == nil && err != nil) {
				t.Fatalf("ParseRequest(%q) error = %v, want %v", tt.line, err, tt.err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ParseRequest(%q) = %#v, want %#v", tt.line, got, tt.want)
			}
		})
	}
}

func FuzzParseRequest(f *testing.F) {
	for _, s := range []string{
		"", "\t$", "/mia/tags\t$", "/mia/lh\t!", "/mia/lh\t+Text/plain En_AU",
		"/mia/search\tkeeper\t$", "/a\t+\t1", "/a\t!+INFO +ADMIN", "/a\tw\t+\t0", "/a\r\n",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, line string) {
		r, err := gopher.ParseRequest(line)
		if err != nil {
			if r.Ask != nil {
				t.Fatalf("ParseRequest(%q) refused with %v but has an ask", line, err)
			}
			return
		}
		fields := []string{r.Selector, r.Words}
		switch a := r.Ask.(type) {
		case gopher.Plain:
		case gopher.Fetch:
			fields = append(fields, a.View, a.Lang)
		case gopher.ItemAttributes:
			fields = append(fields, a.Blocks...)
		case gopher.AllAttributes:
			fields = append(fields, a.Blocks...)
		default:
			t.Fatalf("ParseRequest(%q) gave ask %#v", line, r.Ask)
		}
		for _, s := range fields {
			if strings.ContainsAny(s, "\r\n\t") {
				t.Fatalf("ParseRequest(%q) gave a field %q holding CR, LF or TAB", line, s)
			}
		}
	})
}
