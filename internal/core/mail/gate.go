// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mail

import (
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/blog"
	"github.com/divbast/pisati/internal/core/site"
)

// Gate is everything that decides whether a blog offers subscriptions,
// read at one moment. The zero Gate offers nothing.
type Gate struct {
	// Relay is whether the site has a mail relay set up: mail is on.
	Relay bool
	// Site is the admins' site-wide switch for subscriptions.
	Site site.Switch
	// MembersOnly is whether the site is readable by its members alone.
	MembersOnly bool
	// Blog is the blog's newsletter settings, its owner's switch among
	// them.
	Blog Settings
	// Visibility is who may read the blog.
	Visibility blog.Visibility
	// Writer is the state of the blog's owner's account.
	Writer account.State
	// Standing is what the site's admins decided of the blog. A suspended
	// blog, and one of the zero Standing, offers and sends nothing.
	Standing blog.Standing
}

// Offer is how a blog offers subscriptions. The zero Offer is OfferNone.
type Offer uint8

// The offers.
const (
	// OfferNone is a blog that offers no subscriptions.
	OfferNone Offer = iota
	// OfferByAddress is a blog anyone may subscribe to with an address.
	OfferByAddress
	// OfferToMembers is a blog on a members-only site, which only the
	// site's members may subscribe to, each with their own account's
	// confirmed address.
	OfferToMembers
)

// PauseReason is why a blog that would offer subscriptions does not. The
// zero PauseReason is none.
type PauseReason uint8

// The reasons a blog's subscriptions are paused, in the order Paused reads
// them.
const (
	// PausedSite is the site's switch for subscriptions being off.
	PausedSite PauseReason = iota + 1
	// PausedSuspended is the blog being suspended by the site's admins.
	PausedSuspended
	// PausedVisibility is the blog not being public.
	PausedVisibility
	// PausedOff is the blog's own switch being off.
	PausedOff
	// PausedWriter is the blog's owner's account not being active.
	PausedWriter
)

// Offers says how a blog offers subscriptions under g. It offers them
// only when the relay, the site's switch and the blog's own switch are
// all on, the blog is public and not suspended, and its owner's account
// is active; then to members on a members-only site, and by address on
// any other.
func Offers(g Gate) Offer {
	if !g.Relay || g.Site != site.On || !g.Blog.On || g.Visibility != blog.VisibilityPublic ||
		g.Writer != account.StateActive || !sends(g.Standing) {
		return OfferNone
	}
	if g.MembersOnly {
		return OfferToMembers
	}
	return OfferByAddress
}

// ReachesAddresses reports whether a newsletter sent under g goes to the
// subscribers who subscribed by address: true only when Offers(g) is
// OfferByAddress. On a members-only site they are kept, but get nothing.
func ReachesAddresses(g Gate) bool {
	return Offers(g) == OfferByAddress
}

// Paused returns why a blog's subscriptions are paused under g, and true;
// or false when the blog offers them, a members-only site's blog
// included, or when there is no relay, since with mail off nothing about
// mail is shown. Of several reasons it gives the first of PausedSite,
// PausedSuspended, PausedVisibility, PausedOff and PausedWriter.
func Paused(g Gate) (PauseReason, bool) {
	switch {
	case !g.Relay || Offers(g) != OfferNone:
		return 0, false
	case g.Site != site.On:
		return PausedSite, true
	case !sends(g.Standing):
		return PausedSuspended, true
	case g.Visibility != blog.VisibilityPublic:
		return PausedVisibility, true
	case !g.Blog.On:
		return PausedOff, true
	default:
		// Offers says the writer is the one rule left unmet.
		return PausedWriter, true
	}
}

// sends reports whether a blog of standing s may send newsletters: a
// normal or hidden one. A suspended blog may not, nor one of the zero
// Standing, so a standing never read never sends.
func sends(s blog.Standing) bool {
	switch s {
	case blog.StandingNormal, blog.StandingHidden:
		return true
	case blog.StandingSuspended:
	}
	return false
}
