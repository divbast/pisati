// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package apitoken

import (
	"errors"
	"fmt"

	"github.com/divbast/pisati/internal/core/closed"
)

// Scope is one thing a token may do. The zero Scope is unspecified, and
// no set holds it.
type Scope uint8

// The scopes, in the order the token pages list them.
const (
	// ScopeRead is listing and reading blogs, posts and pages, drafts
	// included.
	ScopeRead Scope = iota + 1
	// ScopeCreate is making posts and pages, published or not.
	ScopeCreate
	// ScopeUpdate is changing, publishing and unpublishing posts and
	// pages.
	ScopeUpdate
	// ScopeDelete is deleting posts and pages.
	ScopeDelete
	// ScopeDraft is making draft posts and pages.
	ScopeDraft
)

// String spells s as the token pages and the database do: "read",
// "create", "update", "delete" or "draft"; "" for any other value.
func (s Scope) String() string {
	switch s {
	case ScopeRead:
		return "read"
	case ScopeCreate:
		return "create"
	case ScopeUpdate:
		return "update"
	case ScopeDraft:
		return "draft"
	case ScopeDelete:
		return "delete"
	}
	return ""
}

// ParseScope returns the Scope that String spells as s, and true; or the
// zero Scope and false when none does.
func ParseScope(s string) (Scope, bool) {
	return closed.Parse(s, ScopeRead)
}

// ErrNoScope is a set of scopes with none in it: a token may always do
// at least one thing.
var ErrNoScope = errors.New("a token needs at least one scope")

// Scopes is the set of scopes a token holds. NewScopes makes one, which
// holds at least one scope. The zero Scopes holds none, and allows
// nothing that needs a scope.
type Scopes struct {
	bits uint8
}

// NewScopes returns the set of the scopes given, each held once however
// often it is given. It returns ErrNoScope when none is given, and an
// error when one is not one of the constants.
func NewScopes(s ...Scope) (Scopes, error) {
	if len(s) == 0 {
		return Scopes{}, ErrNoScope
	}
	var set Scopes
	for _, sc := range s {
		if sc.String() == "" {
			return Scopes{}, fmt.Errorf("apitoken: scope %d is not one of the scopes", sc)
		}
		set.bits |= 1 << sc
	}
	return set, nil
}

// Has reports whether the set holds sc.
func (s Scopes) Has(sc Scope) bool {
	return sc.String() != "" && s.bits&(1<<sc) != 0
}

// List returns the scopes the set holds, in the order of the constants.
// The slice is new on each call, so a caller may change it.
func (s Scopes) List() []Scope {
	var out []Scope
	for sc := ScopeRead; sc.String() != ""; sc++ {
		if s.Has(sc) {
			out = append(out, sc)
		}
	}
	return out
}

// Reach is which blogs a token reaches: all of its writer's blogs, now
// and later, or only the ones chosen, by their row IDs. The zero Reach,
// like OnlyBlogs with none, reaches nothing.
type Reach struct {
	all bool
	ids map[int64]struct{}
}

// AllBlogs returns the Reach of every blog of the token's writer,
// including ones made later.
func AllBlogs() Reach {
	return Reach{all: true}
}

// OnlyBlogs returns the Reach of the blogs whose row IDs are given, and
// of no other; a blog made later is not among them. With none given it
// reaches nothing, as a token does whose chosen blogs were all deleted.
func OnlyBlogs(ids ...int64) Reach {
	set := make(map[int64]struct{}, len(ids))
	for _, id := range ids {
		set[id] = struct{}{}
	}
	return Reach{ids: set}
}

// All reports whether r reaches every blog of the writer's.
func (r Reach) All() bool {
	return r.all
}

// One returns the chosen blog ID when r reaches exactly one chosen blog.
func (r Reach) One() (int64, bool) {
	if len(r.ids) == 1 {
		for id := range r.ids {
			return id, true
		}
	}
	return 0, false
}

// reaches reports whether r reaches the blog whose row ID is id.
func (r Reach) reaches(id int64) bool {
	if r.all {
		return true
	}
	_, ok := r.ids[id]
	return ok
}

// Grant is what a token may do, and where: its scopes and its blogs.
type Grant struct {
	// Scopes is what the token may do.
	Scopes Scopes
	// Reach is which of its writer's blogs it may do it on.
	Reach Reach
}
