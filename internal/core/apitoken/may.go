// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package apitoken

import "fmt"

// Action is something a token asks to do through the API. The zero
// Action is unspecified, and May panics on it.
type Action uint8

// The actions.
const (
	// ActSelf is reading the token's own name, scopes, blogs and end. It
	// needs no scope and is done on no blog: On is AnyBlog.
	ActSelf Action = iota + 1
	// ActRead is listing blogs, posts and pages, and reading one, drafts
	// included. It needs ScopeRead.
	ActRead
	// ActCreate is making a post or page published or scheduled. It needs
	// ScopeCreate. Making a draft is ActDraft.
	ActCreate
	// ActUpdate is saving a post or page, and publishing, scheduling or
	// unpublishing it. It needs ScopeUpdate.
	ActUpdate
	// ActDelete is deleting a post or page. It needs ScopeDelete.
	ActDelete
	// ActDraft is making a draft post or page. It needs ScopeCreate or ScopeDraft.
	ActDraft
)

// On is what an Action is done on: AnyBlog, or one Blog.
//
//sumtype:decl
type On interface {
	on()
}

// AnyBlog is no one blog: a list, which cuts its rows to the grant's
// reach itself, and ActSelf.
type AnyBlog struct{}

// Blog is one blog of the token's writer, by its row ID.
type Blog struct {
	// ID is the blog's row ID.
	ID int64
}

func (AnyBlog) on() {}
func (Blog) on()    {}

// Verdict is May's answer. The zero Verdict is unspecified; May never
// returns it.
type Verdict uint8

// The verdicts.
const (
	// Allowed is a grant that allows the action on what it is done on.
	Allowed Verdict = iota + 1
	// NoScope is a grant without the scope the action needs. It is
	// given without looking at what the action is done on, so it tells
	// nothing about any blog.
	NoScope
	// OutOfReach is a grant with the scope that does not reach the blog.
	OutOfReach
)

// May reports whether g allows act on on. The scope is checked first,
// from g and act alone: a grant without the scope act needs is told
// NoScope, whatever on is. ActSelf needs no scope. Then a Blog the
// grant does not reach is OutOfReach. AnyBlog is never OutOfReach: a
// list cuts its rows to the reach itself.
//
// It panics when act is not one of the constants, when ActSelf is given
// a Blog, and when on is nil once the scope is held: each is a bug in
// the caller.
func May(g Grant, act Action, on On) Verdict {
	if need := act.scope(); need.bits != 0 && g.Scopes.bits&need.bits == 0 {
		return NoScope
	}
	switch o := on.(type) {
	case AnyBlog:
		return Allowed
	case Blog:
		if act == ActSelf {
			panic(fmt.Sprintf("apitoken: action %d is done on no blog, not blog %d", act, o.ID))
		}
		if !g.Reach.reaches(o.ID) {
			return OutOfReach
		}
		return Allowed
	}
	panic(fmt.Sprintf("apitoken: May on %T", on))
}

// scope returns the scopes that can authorize a, or none for ActSelf, which
// needs none. It panics when a is not one of the constants.
func (a Action) scope() Scopes {
	switch a {
	case ActSelf:
		return Scopes{}
	case ActRead:
		return Scopes{bits: 1 << ScopeRead}
	case ActCreate:
		return Scopes{bits: 1 << ScopeCreate}
	case ActUpdate:
		return Scopes{bits: 1 << ScopeUpdate}
	case ActDraft:
		return Scopes{bits: 1<<ScopeCreate | 1<<ScopeDraft}
	case ActDelete:
		return Scopes{bits: 1 << ScopeDelete}
	}
	panic(fmt.Sprintf("apitoken: action %d is not one of the actions", a))
}
