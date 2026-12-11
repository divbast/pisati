// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mail_test

import (
	"fmt"
	"testing"

	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/blog"
	"github.com/divbast/pisati/internal/core/mail"
	"github.com/divbast/pisati/internal/core/site"
)

var (
	visibilities = []blog.Visibility{
		blog.VisibilityPublic, blog.VisibilityUnlisted, blog.VisibilityPrivate, blog.VisibilityPassword,
	}
	states = []account.State{account.StatePending, account.StateActive, account.StateDisabled}
)

// gates calls f with every combination of the gate's inputs.
func gates(f func(g mail.Gate)) {
	for _, relay := range []bool{false, true} {
		for _, sw := range []site.Switch{site.Off, site.On} {
			for _, members := range []bool{false, true} {
				for _, on := range []bool{false, true} {
					for _, v := range visibilities {
						for _, w := range states {
							settings := mail.DefaultSettings()
							settings.On = on
							f(mail.Gate{
								Relay: relay, Site: sw, MembersOnly: members, Blog: settings,
								Visibility: v, Writer: w,
							})
						}
					}
				}
			}
		}
	}
}

// offering is a gate that offers subscriptions by address.
func offering() mail.Gate {
	settings := mail.DefaultSettings()
	settings.On = true
	return mail.Gate{
		Relay: true, Site: site.On, Blog: settings, Visibility: blog.VisibilityPublic,
		Writer: account.StateActive,
	}
}

func describe(g mail.Gate) string {
	return fmt.Sprintf("relay %t, site %s, members-only %t, blog on %t, %s, writer %s",
		g.Relay, g.Site, g.MembersOnly, g.Blog.On, g.Visibility, g.Writer)
}

// TestOffersTable: a blog offers subscriptions only when the relay, the
// site switch and the blog's own switch are all on, the blog is public
// and its writer is active; on a members-only site it offers them to
// members, and only otherwise by address.
func TestOffersTable(t *testing.T) {
	count := 0
	gates(func(g mail.Gate) {
		count++
		all := g.Relay && g.Site == site.On && g.Blog.On && g.Visibility == blog.VisibilityPublic &&
			g.Writer == account.StateActive
		want := mail.OfferNone
		switch {
		case all && g.MembersOnly:
			want = mail.OfferToMembers
		case all:
			want = mail.OfferByAddress
		}
		if got := mail.Offers(g); got != want {
			t.Errorf("Offers(%s) = %v, want %v", describe(g), got, want)
		}
		if got := mail.ReachesAddresses(g); got != (want == mail.OfferByAddress) {
			t.Errorf("ReachesAddresses(%s) = %t, want %t", describe(g), got, want == mail.OfferByAddress)
		}
	})
	if count != 2*2*2*2*4*3 {
		t.Fatalf("walked %d gates, want every combination", count)
	}
	if mail.Offers(mail.Gate{}) != mail.OfferNone {
		t.Error("the zero Gate offers subscriptions, want OfferNone")
	}
}

// TestPausedTable: a blog that does not offer subscriptions while the
// relay is on is paused, for the first of its site switch, its
// visibility, its own switch and its writer that stops it; an offering
// blog, a members-only one included, and any blog with no relay are not
// paused.
func TestPausedTable(t *testing.T) {
	gates(func(g mail.Gate) {
		var want mail.PauseReason
		switch {
		case !g.Relay || mail.Offers(g) != mail.OfferNone:
		case g.Site != site.On:
			want = mail.PausedSite
		case g.Visibility != blog.VisibilityPublic:
			want = mail.PausedVisibility
		case !g.Blog.On:
			want = mail.PausedOff
		case g.Writer != account.StateActive:
			want = mail.PausedWriter
		}
		got, ok := mail.Paused(g)
		if ok != (want != 0) || got != want {
			t.Errorf("Paused(%s) = %v, %t; want %v, %t", describe(g), got, ok, want, want != 0)
		}
	})
	g := offering()
	g.Site, g.Visibility, g.Blog.On, g.Writer = site.Off, blog.VisibilityPrivate, false, account.StateDisabled
	if got, _ := mail.Paused(g); got != mail.PausedSite {
		t.Errorf("Paused with every reason = %v, want PausedSite first", got)
	}
}
