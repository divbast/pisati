// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package gopher

import (
	"bytes"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Admin is the contents of an item's +ADMIN block.
type Admin struct {
	// Name is the administrator's name, written before Email, or empty.
	Name string
	// Email is the administrator's email address, which Gopher+
	// requires.
	Email string
	// Modified is when the item last changed, which Gopher+ requires. It
	// is written in UTC.
	Modified time.Time
}

// View is one line of an item's +VIEWS block: a form the item can be
// fetched in.
type View struct {
	// Type is a MIME content type, such as "Text/plain".
	Type string
	// Lang is a language, such as "En_AU" or "En", or empty.
	Lang string
	// Size is the item's size in bytes in this view, written in whole
	// kilobytes, rounded up. 0: not stated.
	Size int
}

// Attributes is one item's attribute blocks.
type Attributes struct {
	// Item is the item, written in its +INFO block.
	Item Item
	// Admin is its +ADMIN block.
	Admin Admin
	// Views are its +VIEWS block's lines. None: no +VIEWS block.
	Views []View
	// Abstract is its +ABSTRACT block's text, one or more lines. Empty:
	// no +ABSTRACT block.
	Abstract string
}

// write writes the item's blocks to b in the order the Gopher+ grammar
// gives (AttrBlocks: InfoBlock ViewBlock {AttrBlock}): +INFO, then
// +VIEWS, +ADMIN and +ABSTRACT, those of them in blocks, or every one when
// blocks is empty.
// Each block is checked, whether it is written or not.
func (at Attributes) write(b *bytes.Buffer, blocks []string) error {
	if !at.Item.valid() {
		return refuse("the item was not made by NewItem")
	}
	adm, err := at.Admin.lines()
	if err != nil {
		return err
	}
	views := make([]string, 0, len(at.Views))
	for _, v := range at.Views {
		l, err := v.line()
		if err != nil {
			return err
		}
		views = append(views, l)
	}
	abstract, err := lines(at.Abstract)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(abstract, func(l string) bool { return strings.Contains(l, "\t") }) {
		return refuse("a tab in the abstract")
	}
	want := func(name string) bool {
		return len(blocks) == 0 || slices.Contains(blocks, name)
	}
	b.WriteString("+INFO: " + at.Item.line() + "\r\n")
	if len(views) > 0 && want("+VIEWS") {
		block(b, "+VIEWS", views)
	}
	if want("+ADMIN") {
		block(b, "+ADMIN", adm)
	}
	if len(abstract) > 0 && want("+ABSTRACT") {
		block(b, "+ABSTRACT", abstract)
	}
	return nil
}

// block writes the block name and a colon, as the standard's examples do,
// then each line led by a space. The grammar's Attrblock would add a space
// after the colon; its examples never do, and the University of Minnesota's
// client reads only the examples' form.
func block(b *bytes.Buffer, name string, ls []string) {
	b.WriteString(name + ":\r\n")
	for _, l := range ls {
		b.WriteString(" " + l + "\r\n")
	}
}

// lines is the +ADMIN block's Admin and Mod-Date lines.
func (a Admin) lines() ([]string, error) {
	switch {
	case a.Email == "" || !cleanLine(a.Email) || strings.ContainsAny(a.Email, "<>"):
		return nil, refuse("administrator's email %q", a.Email)
	case !cleanLine(a.Name) || strings.ContainsAny(a.Name, "<>"):
		return nil, refuse("administrator's name %q", a.Name)
	case a.Modified.IsZero():
		return nil, refuse("no modification date")
	}
	when := a.Modified.UTC()
	if y := when.Year(); y < 1 || y > 9999 {
		return nil, refuse("modification date in the year %d", y)
	}
	admin := "Admin: <" + a.Email + ">"
	if a.Name != "" {
		admin = "Admin: " + a.Name + " <" + a.Email + ">"
	}
	return []string{admin, "Mod-Date: <" + when.Format("20060102150405") + ">"}, nil
}

// line is the view's line in a +VIEWS block, without its leading space.
func (v View) line() (string, error) {
	switch {
	case v.Type == "" || !viewWord(v.Type):
		return "", refuse("view type %q", v.Type)
	case !viewWord(v.Lang):
		return "", refuse("view language %q", v.Lang)
	case v.Size < 0:
		return "", refuse("view size %d", v.Size)
	}
	l := v.Type
	if v.Lang != "" {
		l += " " + v.Lang
	}
	l += ": "
	if v.Size > 0 {
		k := v.Size / 1024
		if v.Size%1024 != 0 {
			k++
		}
		l += "<" + strconv.Itoa(k) + "k>"
	}
	return l, nil
}

// viewWord reports whether s may stand as a view's type or language:
// clean, and with none of the characters that separate a view line's
// parts.
func viewWord(s string) bool {
	return cleanLine(s) && !strings.ContainsAny(s, " :<>")
}
