// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package gopherview

import (
	"fmt"
	"strings"

	"github.com/pisati-platform/pisati/internal/core/gophersite"
	"github.com/pisati-platform/pisati/internal/gopher"
)

// shown is a menu ready to answer any ask: its lines, and the line that
// leads to it, whose attributes are the menu's own.
type shown struct {
	menu gophersite.Menu
	self gophersite.Entry
}

// menuAnswer answers ask with s: its lines, plain or as Gopher+; its
// own attributes for "!"; and its every line's attributes for "$". A
// menu lists no view, so a Gopher+ request naming one is refused.
func (h *Handler) menuAnswer(ask gopher.Ask, s shown) (gopher.Answer, error) {
	switch ask := ask.(type) {
	case gopher.Plain:
		return h.lines(s.menu)
	case gopher.Fetch:
		if ask.View != "" {
			return nil, errUnknownView
		}
		return h.lines(s.menu)
	case gopher.ItemAttributes:
		return h.selfAttributes(s)
	case gopher.AllAttributes:
		all, err := h.origin.Build(h.mode, s.menu)
		if err != nil {
			return nil, err
		}
		return gopher.AttributeList{Of: all}, nil
	}
	return nil, fmt.Errorf("a request asks for %T, which gopherview does not know, %s", ask, bug)
}

// lines returns m as a menu.
func (h *Handler) lines(m gophersite.Menu) (gopher.Answer, error) {
	all, err := h.origin.Build(h.mode, m)
	if err != nil {
		return nil, err
	}
	items := make([]gopher.Item, len(all))
	for i, a := range all {
		items[i] = a.Item
	}
	return gopher.Menu{Items: items}, nil
}

// selfAttributes returns the attributes of the line that leads to s.
func (h *Handler) selfAttributes(s shown) (gopher.Answer, error) {
	one, err := h.entryAttributes(s.menu, s.self)
	if err != nil {
		return nil, err
	}
	return gopher.AttributeList{Of: []gopher.Attributes{one}}, nil
}

// entryAttributes returns the attributes of e, a line leading somewhere
// from the menu m, whose place and last change its info lines take.
func (h *Handler) entryAttributes(m gophersite.Menu, e gophersite.Entry) (gopher.Attributes, error) {
	all, err := h.origin.Build(h.mode, gophersite.Menu{
		At: m.At, Changed: m.Changed, Entries: []gophersite.Entry{e}, Untitled: m.Untitled,
	})
	if err != nil {
		return gopher.Attributes{}, err
	}
	return all[0], nil
}

// viewServed reports whether f names no view, or one of views: its type
// ignoring case, and its language ignoring case, or no language.
func viewServed(f gopher.Fetch, views []gopher.View) bool {
	if f.View == "" {
		return true
	}
	for _, v := range views {
		if strings.EqualFold(f.View, v.Type) && (f.Lang == "" || strings.EqualFold(f.Lang, v.Lang)) {
			return true
		}
	}
	return false
}

// fileAnswer answers ask with file, a file no menu lists, which has no
// attributes and lists no view: caps.txt, or a web link's page.
func fileAnswer(ask gopher.Ask, file gopher.Answer) (gopher.Answer, error) {
	switch ask := ask.(type) {
	case gopher.Plain:
		return file, nil
	case gopher.Fetch:
		if ask.View != "" {
			return nil, errUnknownView
		}
		return file, nil
	case gopher.ItemAttributes, gopher.AllAttributes:
		return nil, errNoAttributes
	}
	return nil, fmt.Errorf("a request asks for %T, which gopherview does not know, %s", ask, bug)
}
