// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mail

import (
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/closed"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/site"
)

// PostFacts are what the newsletter rules read of a post.
type PostFacts struct {
	// Kind is whether it is a post or a page.
	Kind post.Kind
	// Public is whether it is public now.
	Public bool
	// FirstPublic is whether it is going public for the first time, in
	// the transaction that asks.
	FirstPublic bool
	// Skip is its writer's "Don't email this post".
	Skip bool
}

// QueueAt returns when a newsletter for p is due, and true, when p is a
// post (not a page) going public for the first time on a blog that offers
// subscriptions under g: now plus the blog's hold. It returns false for
// any other post. A skipped post is still queued: the skip is read when
// the hold ends, so that its writer may change their mind until then.
func QueueAt(g Gate, p PostFacts, now time.Time) (time.Time, bool) {
	if Offers(g) == OfferNone || p.Kind != post.KindPost || !p.Public || !p.FirstPublic {
		return time.Time{}, false
	}
	return now.Add(g.Blog.Hold.Duration()), true
}

// Decision is what happens to a newsletter when its hold ends.
//
//sumtype:decl
type Decision interface {
	decision()
}

// Send sends the newsletter.
type Send struct{}

// Drop drops the newsletter, for Reason.
type Drop struct {
	Reason DropReason
}

func (Send) decision() {}
func (Drop) decision() {}

// DropReason is why a newsletter was not sent, or not to everyone. The
// zero DropReason is unspecified: String spells it "", and
// ParseDropReason never returns it.
type DropReason uint8

// The reasons, the first six in the order AtHoldEnd reads them.
const (
	// DropMailOff is mail being off when the hold ended.
	DropMailOff DropReason = iota + 1
	// DropSiteOff is the site's switch for subscriptions being off when
	// the hold ended; also given for the subscribers by address a
	// members-only site leaves out.
	DropSiteOff
	// DropBlogOff is the blog's own switch being off when the hold ended.
	DropBlogOff
	// DropNotPublic is the post or the blog not being public when the
	// hold ended, a suspended blog among them.
	DropNotPublic
	// DropWriterOff is the blog's owner's account not being active when
	// the hold ended.
	DropWriterOff
	// DropSkipped is the post's writer having chosen not to email it.
	DropSkipped
	// DropRelayFailing is the relay failing until the newsletter's
	// cut-off. The sender sets it; AtHoldEnd never returns it.
	DropRelayFailing
	// DropNoSMTPUTF8 is a recipient whose address needs SMTPUTF8, on a
	// relay that does not offer it. The sender sets it; AtHoldEnd never
	// returns it.
	DropNoSMTPUTF8
)

// String returns r as the database spells it, as in not-public; "" for
// the zero DropReason and for any value that is not one of the constants.
func (r DropReason) String() string {
	switch r {
	case DropMailOff:
		return "mail-off"
	case DropSiteOff:
		return "site-off"
	case DropBlogOff:
		return "blog-off"
	case DropNotPublic:
		return "not-public"
	case DropWriterOff:
		return "writer-off"
	case DropSkipped:
		return "skipped"
	case DropRelayFailing:
		return "relay-failing"
	case DropNoSMTPUTF8:
		return "no-smtputf8"
	}
	return ""
}

// ParseDropReason returns the DropReason that String spells as s and
// true, or the zero DropReason and false for any other s, "" included.
func ParseDropReason(s string) (DropReason, bool) {
	return closed.Parse(s, DropMailOff)
}

// AtHoldEnd decides, from the state when a newsletter's hold ends, whether
// it goes. It is sent only when mail, the site's switch and the blog's
// switch are on, the post and the blog are public, the blog is not
// suspended, the blog's owner's account is active and the post is not
// skipped; a members-only site's blog sends too. Otherwise it is
// dropped, for the first of DropMailOff, DropSiteOff, DropBlogOff,
// DropNotPublic, DropWriterOff and DropSkipped that holds. A suspended
// blog's is DropNotPublic, which is true for every reader.
func AtHoldEnd(g Gate, p PostFacts) Decision {
	switch {
	case !g.Relay:
		return Drop{Reason: DropMailOff}
	case g.Site != site.On:
		return Drop{Reason: DropSiteOff}
	case !g.Blog.On:
		return Drop{Reason: DropBlogOff}
	case !p.Public || g.Visibility != blog.VisibilityPublic || !g.Standing.Reaches():
		return Drop{Reason: DropNotPublic}
	case g.Writer != account.StateActive:
		return Drop{Reason: DropWriterOff}
	case p.Skip:
		return Drop{Reason: DropSkipped}
	default:
		return Send{}
	}
}
