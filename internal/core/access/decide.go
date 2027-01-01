// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package access

import (
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/site"
)

// ReadSite decides who may read the site's own reading pages: the
// landing page, the reader and site-wide search. On a members-only site a
// Stranger is sent to sign in, and a Member's page is kept by no shared
// cache and hidden from search engines; any other site lets anyone read, indexed,
// and shared only when the asker is a Stranger.
func ReadSite(s site.Settings, a Asker) Decision {
	stranger := isStranger(a)
	if membersOnly(s) {
		if stranger {
			return SignIn{}
		}
		return Allowed{Cache: CachePrivate, Robots: RobotsHide}
	}
	return Allowed{Cache: cacheFor(a), Robots: RobotsIndex}
}

// ReadBlog decides who may read b's pages. In this order:
//  1. on a members-only site, a Stranger is sent to sign in, whatever
//     b is, so the answer says nothing about what exists;
//  2. a blog whose writer is off, or that is suspended, is Missing, to
//     its owner too;
//  3. the owner reads it, kept by no shared cache, and indexed only when
//     b is public on a site that is not members-only;
//  4. a private blog is Missing to everyone else;
//  5. a password blog asks for its password until the asker unlocks it;
//  6. an unlocked password blog is kept by no shared cache and hidden;
//  7. an unlisted blog is hidden and a public one indexed, each kept by
//     a shared cache only for a Stranger; on a members-only site both
//     are kept by no shared cache and hidden.
//
// A hidden blog is read as a normal one, but is always hidden from
// search engines. It takes no role: an admin reads exactly as any other
// Member. Any value outside its closed set, such as the zero Writer,
// Standing or Visibility, is a bug in the caller, and ReadBlog panics.
func ReadBlog(s site.Settings, b Blog, a Asker) Decision {
	hidden := known(b.Standing) == blog.StandingHidden
	d := readBlog(s, b, a)
	if allowed, ok := d.(Allowed); ok && hidden {
		allowed.Robots = RobotsHide
		return allowed
	}
	return d
}

// readBlog is ReadBlog's answer for a blog of any standing but hidden,
// and for a hidden blog before it is hidden from search engines.
func readBlog(s site.Settings, b Blog, a Asker) Decision {
	mo := membersOnly(s)
	stranger := isStranger(a)
	gone := !isActive(b.Writer) || known(b.Standing) == blog.StandingSuspended
	locked := isLocked(b.Lock)
	public := isPublic(b.Visibility)
	switch {
	case mo && stranger:
		return SignIn{}
	case gone:
		return Missing{}
	case owns(a, b.Owner):
		if public && !mo {
			return Allowed{Cache: CachePrivate, Robots: RobotsIndex}
		}
		return Allowed{Cache: CachePrivate, Robots: RobotsHide}
	}
	switch b.Visibility {
	case blog.VisibilityPrivate:
		return Missing{}
	case blog.VisibilityPassword:
		if locked {
			return Password{}
		}
		return Allowed{Cache: CachePrivate, Robots: RobotsHide}
	case blog.VisibilityUnlisted:
		if mo {
			return Allowed{Cache: CachePrivate, Robots: RobotsHide}
		}
		return Allowed{Cache: cacheFor(a), Robots: RobotsHide}
	case blog.VisibilityPublic:
		if mo {
			return Allowed{Cache: CachePrivate, Robots: RobotsHide}
		}
		return Allowed{Cache: cacheFor(a), Robots: RobotsIndex}
	}
	// Unreachable: isPublic refused any other Visibility above. Kept so that
	// a later change that drops that check panics rather than guess.
	panic("access: a blog's Visibility is not one of blog's constants, which is a bug in Pisati")
}

// ReadPost decides who may read a post of state st in b: ReadBlog's
// answer, but Missing wherever that is Allowed and st is not
// post.Published, to the owner too, who has the preview instead. A nil st
// is a bug in the caller, and ReadPost panics.
func ReadPost(s site.Settings, b Blog, st post.State, a Asker) Decision {
	return ofState(ReadBlog(s, b, a), st)
}

// ofState returns d, the answer for a post's blog, as the answer for the
// post itself in state st: Missing wherever d is Allowed and st is not
// post.Published. A nil st panics.
func ofState(d Decision, st post.State) Decision {
	switch st.(type) {
	case post.Published:
		return d
	case post.Draft, post.Scheduled:
		if _, ok := d.(Allowed); ok {
			return Missing{}
		}
		return d
	}
	panic("access: a post's State is nil or not one of post's states, which is a bug in Pisati")
}

// AdminReads reports whether a site's admin may read, in the panel, a
// post of state st in b: true only for a published post of a blog that
// is not private, whatever b's standing or its writer's state, so that
// an admin can check a blog they hid or suspended. It never reads b's
// Writer, Lock or Gopher switch. A zero or unknown Standing or
// Visibility, or a nil st, is a bug in the caller, and AdminReads panics.
func AdminReads(b Blog, st post.State) bool {
	known(b.Standing)
	var open bool
	switch b.Visibility {
	case blog.VisibilityPublic, blog.VisibilityUnlisted, blog.VisibilityPassword:
		open = true
	case blog.VisibilityPrivate:
		open = false
	default:
		panic("access: a blog's Visibility is not one of blog's constants, which is a bug in Pisati")
	}
	switch st.(type) {
	case post.Published:
		return open
	case post.Draft, post.Scheduled:
		return false
	}
	panic("access: a post's State is nil or not one of post's states, which is a bug in Pisati")
}

// ReadGopher decides what Gopher may serve of b. Nobody is more than a
// Stranger over Gopher, and nothing is ever unlocked, so b.Lock is not
// read. In this order:
//  1. on a members-only site, it is SignIn, whatever b is, so the answer
//     says nothing about what exists;
//  2. a blog whose writer turned the switch off is Missing;
//  3. otherwise it is ReadBlog's answer for a Stranger to b locked, with
//     Password read as Missing, since Gopher offers no unlock.
//
// So Gopher never allows what the web refuses a Stranger. Any value
// outside its closed set, the switch's included, is a bug in the
// caller, and ReadGopher panics.
func ReadGopher(s site.Settings, b Blog) Decision {
	on := gopherOn(b.Gopher)
	b.Lock = Locked
	switch d := ReadBlog(s, b, Stranger{}).(type) {
	case SignIn:
		return d
	case Allowed:
		if on {
			return d
		}
		return Missing{}
	case Missing, Password:
		return Missing{}
	}
	panic("access: ReadBlog answered none of its decisions, which is a bug in Pisati")
}

// ReadGopherPost decides what Gopher may serve of a post of state st in
// b: ReadGopher's answer, but Missing wherever that is Allowed and st is
// not post.Published, as ReadPost decides on the web. A nil st is a bug
// in the caller, and ReadGopherPost panics.
func ReadGopherPost(s site.Settings, b Blog, st post.State) Decision {
	return ofState(ReadGopher(s, b), st)
}

// SearchBlog decides who may search b: ReadBlog's answer, but kept by no
// shared cache and hidden from search engines, as all search results are.
func SearchBlog(s site.Settings, b Blog, a Asker) Decision {
	d := ReadBlog(s, b, a)
	if allowed, ok := d.(Allowed); ok {
		allowed.Cache = CachePrivate
		allowed.Robots = RobotsHide
		return allowed
	}
	return d
}

// HasFeeds reports whether b has feeds: the site is not members-only,
// the writer is active, b is not suspended, and b is public or unlisted.
func HasFeeds(s site.Settings, b Blog) bool {
	mo := membersOnly(s)
	suspended := known(b.Standing) == blog.StandingSuspended
	active := isActive(b.Writer) && !suspended
	var open bool
	switch b.Visibility {
	case blog.VisibilityPublic, blog.VisibilityUnlisted:
		open = true
	case blog.VisibilityPassword, blog.VisibilityPrivate:
		open = false
	default:
		panic("access: a blog's Visibility is not one of blog's constants, which is a bug in Pisati")
	}
	return !mo && active && open
}

// Listed reports whether b's posts appear in the reader, its feed and
// site-wide search: the writer is active, b's standing is normal and b is
// public. The reader and site-wide search ask ReadSite first, so on a
// members-only site only Members see them; such a site has no feeds, the
// reader's included.
func Listed(_ site.Settings, b Blog) bool {
	active := isActive(b.Writer)
	normal := known(b.Standing) == blog.StandingNormal
	return isPublic(b.Visibility) && active && normal
}

// InSitemap reports whether b's pages are in the sitemap: b is Listed
// and the site is not members-only.
func InSitemap(s site.Settings, b Blog) bool {
	mo := membersOnly(s)
	return Listed(s, b) && !mo
}

// membersOnly reports whether s asks for a sign-in to read anything.
func membersOnly(s site.Settings) bool {
	switch s.MembersOnly {
	case site.On:
		return true
	case site.Off:
		return false
	}
	panic("access: the site's MembersOnly is not one of site's Switch constants, which is a bug in Pisati")
}

// isStranger reports whether a is a Stranger.
func isStranger(a Asker) bool {
	switch a.(type) {
	case Stranger:
		return true
	case Member:
		return false
	}
	panic("access: the Asker is nil or not one of access's askers, which is a bug in Pisati")
}

// cacheFor returns CacheShared for a Stranger and CachePrivate for a Member:
// no shared cache keeps an answer to a signed-in person.
func cacheFor(a Asker) Cache {
	if isStranger(a) {
		return CacheShared
	}
	return CachePrivate
}

// owns reports whether a is b's owner, signed in.
func owns(a Asker, owner auth.UserID) bool {
	m, ok := a.(Member)
	return ok && m.User == owner
}

// gopherOn reports whether g is blog.GopherOn.
func gopherOn(g blog.GopherSwitch) bool {
	switch g {
	case blog.GopherOn:
		return true
	case blog.GopherOff:
		return false
	}
	panic("access: a blog's Gopher switch is not one of blog's constants, which is a bug in Pisati")
}

// isActive reports whether w is WriterActive.
func isActive(w Writer) bool {
	switch w {
	case WriterActive:
		return true
	case WriterOff:
		return false
	}
	panic("access: a blog's Writer is not one of access's Writer constants, which is a bug in Pisati")
}

// known returns s, and panics unless s is one of blog's Standing
// constants: a standing never read is never taken as any of them.
func known(s blog.Standing) blog.Standing {
	switch s {
	case blog.StandingNormal, blog.StandingHidden, blog.StandingSuspended:
		return s
	}
	panic("access: a blog's Standing is not one of blog's constants, which is a bug in Pisati")
}

// isLocked reports whether l is Locked.
func isLocked(l Lock) bool {
	switch l {
	case Locked:
		return true
	case Unlocked:
		return false
	}
	panic("access: a blog's Lock is not one of access's Lock constants, which is a bug in Pisati")
}

// isPublic reports whether v is public.
func isPublic(v blog.Visibility) bool {
	switch v {
	case blog.VisibilityPublic:
		return true
	case blog.VisibilityUnlisted, blog.VisibilityPassword, blog.VisibilityPrivate:
		return false
	}
	panic("access: a blog's Visibility is not one of blog's constants, which is a bug in Pisati")
}
