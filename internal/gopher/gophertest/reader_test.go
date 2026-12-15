// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package gophertest_test

import (
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/divbast/pisati/internal/gopher/gophertest"
)

// plus frames data as a Gopher+ answer of its exact length.
func plus(data string) string {
	return "+" + strconv.Itoa(len(data)) + "\r\n" + data
}

const (
	info  = "+INFO: 0The Keeper\t/mia/lh\texample.org\t70\t+\r\n"
	adm   = "+ADMIN: \r\n Admin: Mia <me@example.org>\r\n Mod-Date: Sun Dec 14 <20261214101500>\r\n"
	views = "+VIEWS: \r\n Text/plain En_AU: <1k>\r\n application/gopher-menu: \r\n"
	abs   = "+ABSTRACT: \r\n A keeper.\r\n \r\n"
)

func TestReadText(t *testing.T) {
	got, err := gophertest.ReadText([]byte("..a\r\n\tb\r\n\r\nc é\r\n.\r\n"))
	if want := ".a\n\tb\n\nc é\n"; err != nil || got != want {
		t.Errorf("ReadText = %q, %v, want %q", got, err, want)
	}
	if got, err := gophertest.ReadText([]byte(".\r\n")); err != nil || got != "" {
		t.Errorf("ReadText(empty) = %q, %v", got, err)
	}
}

func TestReadMenu(t *testing.T) {
	got, err := gophertest.ReadMenu([]byte("0The Keeper\t/mia/lh\texample.org\t70\t+\r\n" +
		"i\t\terror.host\t1\t+\r\n.\r\n"))
	want := []gophertest.Line{
		{Type: '0', Display: "The Keeper", Selector: "/mia/lh", Host: "example.org", Port: 70},
		{Type: 'i', Host: "error.host", Port: 1},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("ReadMenu = %+v, %v, want %+v", got, err, want)
	}
}

func TestReadPlus(t *testing.T) {
	p, err := gophertest.ReadPlus([]byte("+7\r\n.a\r\nb\r\n"))
	if err != nil || p.Failed || string(p.Data) != ".a\r\nb\r\n" {
		t.Fatalf("ReadPlus = %+v, %v", p, err)
	}
	if text, err := p.Text(); err != nil || text != ".a\nb\n" {
		t.Errorf("Text = %q, %v", text, err)
	}
	m, err := gophertest.ReadPlus([]byte(plus("1Tags\t/t\th\t70\t+\r\n")))
	if err != nil {
		t.Fatal(err)
	}
	if lines, err := m.Menu(); err != nil || len(lines) != 1 || lines[0].Selector != "/t" {
		t.Errorf("Menu = %+v, %v", lines, err)
	}
	empty, err := gophertest.ReadPlus([]byte("+0\r\n"))
	if err != nil || len(empty.Data) != 0 {
		t.Errorf("ReadPlus(+0) = %+v, %v", empty, err)
	}
}

func TestReadFailure(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want gophertest.Failure
	}{
		{
			"not available", "--1\r\n1 <me@example.org>\r\nThere is nothing.\r\n.\r\n",
			gophertest.Failure{Code: 1, Contact: "me@example.org", Message: []string{"There is nothing."}},
		},
		{"no contact, two lines, one stuffed", "--1\r\n2\r\nBusy.\r\n..x\r\n.\r\n", gophertest.Failure{Code: 2, Message: []string{"Busy.", ".x"}}},
		{
			"moved", "--1\r\n3 0K\t/k\th\t70\t+\r\n<me@example.org>\r\nMoved.\r\n.\r\n",
			gophertest.Failure{
				Code: 3, Contact: "me@example.org", Message: []string{"Moved."},
				MovedTo: gophertest.Line{Type: '0', Display: "K", Selector: "/k", Host: "h", Port: 70},
			},
		},
		{
			"moved, no contact", "--1\r\n3 0K\t/k\th\t70\t+\r\nMoved.\r\n.\r\n",
			gophertest.Failure{
				Code: 3, Message: []string{"Moved."},
				MovedTo: gophertest.Line{Type: '0', Display: "K", Selector: "/k", Host: "h", Port: 70},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := gophertest.ReadPlus([]byte(tt.in))
			if err != nil || !p.Failed || !reflect.DeepEqual(p.Failure, tt.want) {
				t.Errorf("ReadPlus = %+v, %v, want %+v", p, err, tt.want)
			}
		})
	}
}

func TestReadAttributes(t *testing.T) {
	sets, err := gophertest.ReadAttributes([]byte(plus(info + views + adm + abs + info + adm)))
	if err != nil || len(sets) != 2 {
		t.Fatalf("ReadAttributes = %+v, %v", sets, err)
	}
	want := gophertest.Set{
		Info: gophertest.Line{Type: '0', Display: "The Keeper", Selector: "/mia/lh", Host: "example.org", Port: 70},
		Blocks: []gophertest.Block{
			{Name: "+VIEWS", Lines: []string{"Text/plain En_AU: <1k>", "application/gopher-menu: "}},
			{Name: "+ADMIN", Lines: []string{"Admin: Mia <me@example.org>", "Mod-Date: Sun Dec 14 <20261214101500>"}},
			{Name: "+ABSTRACT", Lines: []string{"A keeper.", ""}},
		},
	}
	if !reflect.DeepEqual(sets[0], want) {
		t.Errorf("first set = %+v, want %+v", sets[0], want)
	}
	if b, ok := sets[0].Block("+VIEWS"); !ok || len(b.Lines) != 2 {
		t.Errorf("Block(+VIEWS) = %+v, %v", b, ok)
	}
	if _, ok := sets[1].Block("+VIEWS"); ok {
		t.Error("Block(+VIEWS) found in a set without one")
	}
	p, err := gophertest.ReadPlus([]byte(plus(info + abs)))
	if err != nil {
		t.Fatal(err)
	}
	if named, err := p.Attributes(); err != nil || len(named) != 1 {
		t.Errorf("Attributes of named blocks = %+v, %v", named, err)
	}
	if sets, err := gophertest.ReadAttributes([]byte("+0\r\n")); err != nil || len(sets) != 0 {
		t.Errorf("ReadAttributes(+0) = %+v, %v", sets, err)
	}
}

func TestReaderRefuses(t *testing.T) {
	long := strings.Repeat("é", 70)
	tests := []struct {
		name string
		read func([]byte) error
		in   string
	}{
		// Plain text.
		{"text: a bare LF", readText, "a\nb\r\n.\r\n"},
		{"text: a bare LF before the final dot", readText, "a\n.\r\n"},
		{"text: a bare CR", readText, "a\rb\r\n.\r\n"},
		{"text: a missing final dot", readText, "a\r\n"},
		{"text: nothing at all", readText, ""},
		{"text: an unstuffed dot", readText, ".a\r\n.\r\n"},
		{"text: bytes after the final dot", readText, "a\r\n.\r\nb"},
		{"text: a last line without CRLF", readText, "a\r\n."},
		{"text: an escape", readText, "a\x1b[2J\r\n.\r\n"},
		{"text: a C1 control", readText, "a\u0085\r\n.\r\n"},
		{"text: not UTF-8", readText, "a\xff\r\n.\r\n"},
		// Plain menus.
		{"menu: a line without the fifth + field", readMenu, "0A\t/a\th\t70\r\n.\r\n"},
		{"menu: a fifth field of ?", readMenu, "0A\t/a\th\t70\t?\r\n.\r\n"},
		{"menu: a sixth field", readMenu, "0A\t/a\th\t70\t+\tx\r\n.\r\n"},
		{"menu: a display of 70 characters", readMenu, "0" + long + "\t/a\th\t70\t+\r\n.\r\n"},
		{"menu: a port that is not a number", readMenu, "0A\t/a\th\tx\t+\r\n.\r\n"},
		{"menu: a signed port", readMenu, "0A\t/a\th\t+70\t+\r\n.\r\n"},
		{"menu: port 65536", readMenu, "0A\t/a\th\t65536\t+\r\n.\r\n"},
		{"menu: no host", readMenu, "0A\t/a\t\t70\t+\r\n.\r\n"},
		{"menu: an empty line", readMenu, "\r\n.\r\n"},
		{"menu: an unknown type", readMenu, "XA\t/a\th\t70\t+\r\n.\r\n"},
		{"menu: an escape in a display", readMenu, "0\x1b[31m\t/a\th\t70\t+\r\n.\r\n"},
		{"menu: a bare LF", readMenu, "0A\t/a\th\t70\t+\n.\r\n"},
		{"menu: a missing final dot", readMenu, "0A\t/a\th\t70\t+\r\n"},
		{"menu: not UTF-8", readMenu, "0A\xff\t/a\th\t70\t+\r\n.\r\n"},
		// Gopher+ framing.
		{"plus: a wrong length", readPlus, "+8\r\n.a\r\nb\r\n"},
		{"plus: a short length", readPlus, "+1\r\nab"},
		{"plus: a period-ended answer", readPlus, "+-1\r\na\r\n.\r\n"},
		{"plus: an answer ended by closing", readPlus, "+-2\r\na"},
		{"plus: no header", readPlus, "a\r\n"},
		{"plus: nothing at all", readPlus, ""},
		{"plus: a header without a length", readPlus, "+\r\n"},
		{"plus: a header ended by a bare LF", readPlus, "+1\na"},
		{"plus: a failure of another length", readPlus, "-5\r\nabcde"},
		{"plus: a failure without a final dot", readPlus, "--1\r\n1\r\nGone.\r\n"},
		{"plus: a failure with bytes after the dot", readPlus, "--1\r\n1\r\nGone.\r\n.\r\nx"},
		{"plus: a failure without a code", readPlus, "--1\r\nGone.\r\n.\r\n"},
		{"plus: an unknown failure code", readPlus, "--1\r\n4\r\nGone.\r\n.\r\n"},
		{"plus: a contact out of brackets", readPlus, "--1\r\n1 me@example.org\r\nGone.\r\n.\r\n"},
		{"plus: a move without a place", readPlus, "--1\r\n3\r\nMoved.\r\n.\r\n"},
		{"plus: a move to a plain item", readPlus, "--1\r\n3 0K\t/k\th\t70\r\n.\r\n"},
		{"plus: a failure with no message", readPlus, "--1\r\n1 <me@example.org>\r\n.\r\n"},
		{"plus: a failure line with an escape", readPlus, "--1\r\n1\r\na\x1b\r\n.\r\n"},
		{"plus: a failure line unstuffed", readPlus, "--1\r\n1\r\n.a\r\n.\r\n"},
		{"plus text: a bare LF", readPlusText, plus("a\nb\r\n")},
		{"plus text: a last line without CRLF", readPlusText, plus("a\r\nb")},
		{"plus text: an escape", readPlusText, plus("a\x1b\r\n")},
		{"plus text: a failure", readPlusText, "--1\r\n1\r\nGone.\r\n.\r\n"},
		{"plus menu: a line without the fifth field", readPlusMenu, plus("0A\t/a\th\t70\r\n")},
		{"plus menu: a final dot", readPlusMenu, plus("0A\t/a\th\t70\t+\r\n.\r\n")},
		{"plus menu: a failure", readPlusMenu, "--1\r\n1\r\nGone.\r\n.\r\n"},
		// Attributes.
		{"attributes: a missing +ADMIN", readAttributes, plus(info + views)},
		{"attributes: a missing Mod-Date", readAttributes, plus(info + "+ADMIN: \r\n Admin: <me@example.org>\r\n")},
		{"attributes: a missing Admin", readAttributes, plus(info + "+ADMIN: \r\n Mod-Date: <20261214101500>\r\n")},
		{"attributes: an Admin without brackets", readAttributes, plus(info + "+ADMIN: \r\n Admin: me@example.org\r\n Mod-Date: <20261214101500>\r\n")},
		{"attributes: a short date", readAttributes, plus(info + "+ADMIN: \r\n Admin: <a@b>\r\n Mod-Date: <2026121410150>\r\n")},
		{"attributes: a date that is no date", readAttributes, plus(info + "+ADMIN: \r\n Admin: <a@b>\r\n Mod-Date: <20261314101500>\r\n")},
		{"attributes: a failure", readAttributes, "--1\r\n1\r\nGone.\r\n.\r\n"},
		{"attributes: a wrong length", readAttributes, "+9\r\n" + info},
		{"attributes: +INFO not first", readPlusAttributes, plus(adm + info)},
		{"attributes: +INFO of a plain item", readPlusAttributes, plus("+INFO: 0A\t/a\th\t70\r\n")},
		{"attributes: +INFO with no item", readPlusAttributes, plus("+INFO:\r\n")},
		{"attributes: a line not led by a space", readPlusAttributes, plus(info + "+ABSTRACT: \r\nA keeper.\r\n")},
		{"attributes: a block twice", readPlusAttributes, plus(info + abs + abs)},
		{"attributes: a block name without a colon", readPlusAttributes, plus(info + "+ABSTRACT\r\n A keeper.\r\n")},
		{"attributes: a block name with a plus", readPlusAttributes, plus(info + "+AB+STRACT:\r\n A keeper.\r\n")},
		{"attributes: an empty block name", readPlusAttributes, plus(info + "+:\r\n A keeper.\r\n")},
		{"attributes: a block header with text", readPlusAttributes, plus(info + "+ABSTRACT: words\r\n")},
		{"attributes: a bare LF", readPlusAttributes, plus(info + "+ABSTRACT:\n A keeper.\r\n")},
		{"attributes: a tab in a line", readPlusAttributes, plus(info + "+ABSTRACT: \r\n A\tkeeper.\r\n")},
		{"attributes: an escape in a line", readPlusAttributes, plus(info + "+ABSTRACT: \r\n A\x1bkeeper.\r\n")},
		{"attributes: a view without a colon", readPlusAttributes, plus(info + "+VIEWS: \r\n Text/plain <1k>\r\n")},
		{"attributes: a size without k", readPlusAttributes, plus(info + "+VIEWS: \r\n Text/plain: <1>\r\n")},
		{"attributes: a view of three words", readPlusAttributes, plus(info + "+VIEWS: \r\n Text/plain En AU: <1k>\r\n")},
		{"attributes: a view with text after the size", readPlusAttributes, plus(info + "+VIEWS: \r\n Text/plain: <1k> x\r\n")},
		{"attributes: an empty view", readPlusAttributes, plus(info + "+VIEWS: \r\n : <1k>\r\n")},
		{"attributes: a header without its space", readPlusAttributes, plus(info + "+ABSTRACT:\r\n A keeper.\r\n")},
		{"attributes: +VIEWS after +ADMIN", readPlusAttributes, plus(info + adm + views)},
		{"attributes: +ADMIN after +ABSTRACT", readPlusAttributes, plus(info + abs + adm)},
		{"attributes: an unknown block", readPlusAttributes, plus(info + "+SMELL: \r\n Pine.\r\n")},
		{"attributes: a header naming an item", readPlusAttributes, plus(info + "+ABSTRACT: 0K\t/k\th\t70\t+\r\n")},
		{"attributes: a last line without CRLF", readPlusAttributes, plus(info + "+ABSTRACT: \r\n A")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.read([]byte(tt.in)); err == nil {
				t.Errorf("the reader accepted %q", tt.in)
			}
		})
	}
}

func readText(b []byte) error {
	_, err := gophertest.ReadText(b)
	return err
}

func readMenu(b []byte) error {
	_, err := gophertest.ReadMenu(b)
	return err
}

func readPlus(b []byte) error {
	_, err := gophertest.ReadPlus(b)
	return err
}

func readAttributes(b []byte) error {
	_, err := gophertest.ReadAttributes(b)
	return err
}

func readPlusText(b []byte) error {
	p, err := gophertest.ReadPlus(b)
	if err == nil {
		_, err = p.Text()
	}
	return err
}

func readPlusMenu(b []byte) error {
	p, err := gophertest.ReadPlus(b)
	if err == nil {
		_, err = p.Menu()
	}
	return err
}

func readPlusAttributes(b []byte) error {
	p, err := gophertest.ReadPlus(b)
	if err == nil {
		_, err = p.Attributes()
	}
	return err
}
