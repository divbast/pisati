// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package post holds a blog's posts and pages as values and the rules
// that move them between states: drafting, scheduling, publishing and
// unpublishing, their addresses, their writers' dates, the revisions
// kept of them and the links that share a draft. Each rule is a pure
// function that returns the post it leaves and the effects the shell
// carries out, as data. It reads no clock and does no I/O: the shell
// passes the time, and the zone a writer's date is read in.
//
// Its closed sets are defined types spelt by String as the database
// holds them and read back by a Parse function that returns false for
// anything else.
package post

import (
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/closed"
)

// ID names a post or a page in the database. IDs are positive; the zero
// ID names none. Pages and URLs show a post's PublicID instead.
type ID int64

// Version counts the changes to a post's working copy, so that a save
// based on an older copy can be told from one based on the current.
type Version uint64

// Kind is whether a post is in its blog's stream or is a page, outside
// it in the blog's menu. The zero Kind is KindPost.
type Kind uint8

// The kinds.
const (
	// KindPost is the default: a post in the blog's stream.
	KindPost Kind = iota
	// KindPage is a page, shown in the blog's menu at its MenuPlace.
	KindPage
)

// String returns k as the database spells it, as in page; "" for any
// value that is not one of the constants.
func (k Kind) String() string {
	switch k {
	case KindPost:
		return "post"
	case KindPage:
		return "page"
	}
	return ""
}

// ParseKind returns the Kind that String spells as s and true, or
// KindPost and false for any other s.
func ParseKind(s string) (Kind, bool) {
	return closed.Parse(s, KindPost)
}

// Post is a post or a page: which blog it is in, its kind and state, the
// date its writer gave it, when it first went public, its address, its
// place in the menu (a page's) and its working copy's version. The zero
// Post is a draft.
type Post struct {
	ID       ID
	PublicID account.PublicID
	Blog     blog.ID
	Kind     Kind
	// State is a Draft, a Scheduled or a Published; nil is a Draft.
	State State
	// Date is the writer's: the date shown and the one posts are ordered
	// by. None is the time the post first went public.
	Date WriterDate
	// FirstPublic is when the post first went public, kept in every state
	// once it has, so that unpublishing and publishing again keeps it.
	FirstPublic FirstPublic
	Slug        Slug
	Menu        MenuPlace
	Version     Version
}
