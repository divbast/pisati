// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package gopher_test

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/gopher"
	"github.com/pisati-platform/pisati/internal/gopher/gophertest"
)

var fuzzTypes = []gopher.Type{
	gopher.TypeText, gopher.TypeMenu, gopher.TypeError, gopher.TypeSearch, gopher.TypeHTML, gopher.TypeInfo,
}

// fuzzItem is an item made of the fuzzer's strings, or a fixed valid one
// when NewItem refuses them.
func fuzzItem(n uint8, display, selector, host string, port int) gopher.Item {
	it, err := gopher.NewItem(fuzzTypes[int(n)%len(fuzzTypes)], display, selector, host, port)
	if err != nil {
		it, err = gopher.NewItem(gopher.TypeText, "A", "/a", "example.org", 70)
		if err != nil {
			panic(err)
		}
	}
	return it
}

// textLines is what a text reader gives back for body: its lines, each
// ended by LF.
func textLines(body string) string {
	if body == "" {
		return ""
	}
	return strings.TrimSuffix(strings.ReplaceAll(body, "\r\n", "\n"), "\n") + "\n"
}

func FuzzEncode(f *testing.F) {
	f.Add(uint8(0), uint8(0), ".a\nb", "", "", int64(0), 0)
	f.Add(uint8(0), uint8(1), "x\r\n.\r\n", "", "", int64(0), 0)
	f.Add(uint8(1), uint8(0), "Mia's Notes", "/mia", "example.org", int64(0), 70)
	f.Add(uint8(1), uint8(1), "é", "/a b", "h", int64(0), 7070)
	f.Add(uint8(2), uint8(1), "<p>.\r\n</p>", "", "", int64(0), 0)
	f.Add(uint8(3), uint8(2), "An abstract.\n\nMore.", "Mia", "me@example.org", int64(1797243300), 700)
	f.Add(uint8(3), uint8(3), "", "+VIEWS +ADMIN", "me@example.org", int64(1797243300), 0)
	f.Add(uint8(4), uint8(1), "There is nothing at this address.", "me@example.org", "", int64(0), 1)
	f.Add(uint8(4), uint8(0), "This post has moved.", "", "", int64(0), 3)
	f.Add(uint8(4), uint8(0), "<a@b>", "", "", int64(0), 3)
	f.Add(uint8(4), uint8(1), "<a@b>", "", "", int64(0), 3)
	f.Fuzz(func(t *testing.T, kind, ask uint8, s1, s2, s3 string, secs int64, n int) {
		asks := []gopher.Ask{gopher.Plain{}, gopher.Fetch{}, gopher.ItemAttributes{}, gopher.AllAttributes{}}
		q := asks[int(ask)%len(asks)]
		var a gopher.Answer
		switch kind % 5 {
		case 0:
			a = gopher.Text{Body: s1}
		case 1:
			a = gopher.Menu{Items: []gopher.Item{fuzzItem(kind+ask, s1, s2, s3, n), fuzzItem(kind, s3, s1, "example.org", 70)}}
		case 2:
			a = gopher.Document{Body: []byte(s1)}
		case 3:
			at := gopher.Attributes{
				Item:     fuzzItem(kind, s2, s3, "example.org", 70),
				Admin:    gopher.Admin{Name: s2, Email: s3, Modified: time.Unix(secs, 0)},
				Views:    []gopher.View{{Type: s3, Lang: s2, Size: n}, {Type: "Text/plain"}},
				Abstract: s1,
			}
			a = gopher.AttributeList{Of: []gopher.Attributes{at}}
			switch q.(type) {
			case gopher.ItemAttributes:
				q = gopher.ItemAttributes{Blocks: strings.Fields(s2)}
			case gopher.AllAttributes:
				q = gopher.AllAttributes{Blocks: strings.Fields(s2)}
				a = gopher.AttributeList{Of: []gopher.Attributes{at, at}}
			case gopher.Plain, gopher.Fetch:
			}
		default:
			a = gopher.Failure{
				Code: gopher.Code(n % 4), Contact: s2, Message: s1,
				MovedTo: fuzzItem(kind, s3, "/b", "example.org", 70),
			}
		}
		b, err := gopher.Encode(a, q)
		if err != nil {
			return
		}
		check(t, a, q, b)
	})
}

// check fails the test unless the strict reader accepts b, the encoding
// of a for q, and finds in it what a holds.
func check(t *testing.T, a gopher.Answer, q gopher.Ask, b []byte) {
	t.Helper()
	_, plain := q.(gopher.Plain)
	switch a := a.(type) {
	case gopher.Text:
		var got string
		var err error
		if plain {
			got, err = gophertest.ReadText(b)
		} else {
			got, err = plusOf(t, b).Text()
		}
		if err != nil || got != textLines(a.Body) {
			t.Fatalf("text %q encoded as %q read as %q, %v", a.Body, b, got, err)
		}
	case gopher.Menu:
		var lines []gophertest.Line
		var err error
		if plain {
			lines, err = gophertest.ReadMenu(b)
		} else {
			lines, err = plusOf(t, b).Menu()
		}
		if err != nil || len(lines) != len(a.Items) {
			t.Fatalf("menu encoded as %q read as %v, %v", b, lines, err)
		}
	case gopher.Document:
		got := b
		if !plain {
			got = plusOf(t, b).Data
		}
		if !bytes.Equal(got, a.Body) {
			t.Fatalf("document %q encoded as %q", a.Body, b)
		}
	case gopher.AttributeList:
		sets, err := plusOf(t, b).Attributes()
		if err != nil || len(sets) != len(a.Of) {
			t.Fatalf("attributes encoded as %q read as %v, %v", b, sets, err)
		}
		if named(q) == 0 {
			if _, err := gophertest.ReadAttributes(b); err != nil {
				t.Fatalf("every attribute encoded as %q refused: %v", b, err)
			}
		}
	case gopher.Failure:
		if plain {
			lines, err := gophertest.ReadMenu(b)
			if err != nil || len(lines) != 1 || lines[0].Type != '3' {
				t.Fatalf("plain failure encoded as %q read as %v, %v", b, lines, err)
			}
			return
		}
		p := plusOf(t, b)
		if !p.Failed || p.Failure.Code != int(a.Code) {
			t.Fatalf("failure encoded as %q read as %+v", b, p)
		}
	default:
		t.Fatalf("unknown answer %#v", a)
	}
}

// named is how many blocks q asks for by name.
func named(q gopher.Ask) int {
	switch q := q.(type) {
	case gopher.ItemAttributes:
		return len(q.Blocks)
	case gopher.AllAttributes:
		return len(q.Blocks)
	case gopher.Plain, gopher.Fetch:
		return 0
	}
	return 0
}

// plusOf is the Gopher+ answer b, failing the test when the reader
// refuses it.
func plusOf(t *testing.T, b []byte) gophertest.Plus {
	t.Helper()
	p, err := gophertest.ReadPlus(b)
	if err != nil {
		t.Fatalf("ReadPlus(%q): %v", b, err)
	}
	return p
}
