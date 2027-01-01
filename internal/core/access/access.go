// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package access is the one read rule: who may read the site's own
// pages, a blog and a post, and on which surfaces a blog appears. Every
// reading surface asks it, so pages, feeds, the sitemap, search and the
// reader can never disagree.
package access

import (
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/blog"
)

// Asker is who asks to read: a Stranger or a Member.
//
//sumtype:decl
type Asker interface {
	asker()
}

// Stranger is a visitor with no session, or with a session that is not a
// full one of an active account.
type Stranger struct{}

// Member is a visitor signed in with a full session of the active
// account User.
type Member struct {
	User auth.UserID
}

func (Stranger) asker() {}
func (Member) asker()   {}

// Writer is whether a blog's writer's account is active. The zero Writer
// is unspecified: the rule refuses it as a bug.
type Writer uint8

// The writer's states.
const (
	// WriterActive is an account that may sign in.
	WriterActive Writer = iota + 1
	// WriterOff is a disabled account: its blogs answer as missing on
	// every surface.
	WriterOff
)

// Lock is whether the asker has unlocked a password blog. The zero Lock
// is Locked. It counts only for a password blog.
type Lock uint8

// The lock's states.
const (
	// Locked is the default: the asker has not typed the blog's password.
	Locked Lock = iota
	// Unlocked is an asker who has typed the blog's password.
	Unlocked
)

// Blog is what the rule needs to know of a blog.
type Blog struct {
	// Owner is the blog's writer.
	Owner auth.UserID
	// Writer is whether Owner's account is active.
	Writer Writer
	// Standing is what the site's admins decided of the blog. The zero
	// Standing is unspecified: the rule refuses it as a bug.
	Standing blog.Standing
	// Visibility is who the writer lets read the blog.
	Visibility blog.Visibility
	// Lock is whether the asker has unlocked the blog, for a password
	// blog.
	Lock Lock
	// Gopher is the writer's Gopher switch, which only ReadGopher reads.
	Gopher blog.GopherSwitch
}

// Decision is the rule's answer: Allowed, Missing, SignIn or Password.
//
//sumtype:decl
type Decision interface {
	decision()
}

// Cache is who may keep an allowed page. The zero Cache is CachePrivate.
type Cache uint8

// The cache policies.
const (
	// CachePrivate is the default: no shared cache may keep the page.
	CachePrivate Cache = iota
	// CacheShared lets a shared cache keep the page, by the site's cache
	// policy.
	CacheShared
)

// Robots is what an allowed page tells search engines. The zero Robots
// is RobotsHide.
type Robots uint8

// The answers to search engines.
const (
	// RobotsHide is the default: search engines are told not to index the
	// page.
	RobotsHide Robots = iota
	// RobotsIndex lets search engines index the page.
	RobotsIndex
)

// Allowed is a page the asker may read, with who may keep it and what it
// tells search engines.
type Allowed struct {
	Cache  Cache
	Robots Robots
}

// Missing is answered exactly as a page that does not exist.
type Missing struct{}

// SignIn sends a visitor with no session to sign in.
type SignIn struct{}

// Password asks for the blog's password.
type Password struct{}

func (Allowed) decision()  {}
func (Missing) decision()  {}
func (SignIn) decision()   {}
func (Password) decision() {}
