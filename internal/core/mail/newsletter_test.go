// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mail_test

import (
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/site"
)

// firstPublic is a post going public for the first time.
func firstPublic() mail.PostFacts {
	return mail.PostFacts{Kind: post.KindPost, Public: true, FirstPublic: true}
}

func holdOf(t *testing.T, minutes int) mail.Hold {
	t.Helper()
	h, err := mail.ParseHoldMinutes(minutes)
	if err != nil {
		t.Fatalf("ParseHoldMinutes(%d) = %v", minutes, err)
	}
	return h
}

// TestQueueAtTable: a newsletter is queued only for a post of kind post
// that goes public for the first time on a blog that offers
// subscriptions, at now plus the blog's hold; a skipped post is still
// queued, since the skip is read when the hold ends.
func TestQueueAtTable(t *testing.T) {
	now := time.Date(2026, 12, 10, 9, 30, 0, 0, time.UTC)
	type row struct {
		name   string
		gate   func(g *mail.Gate)
		facts  func(p *mail.PostFacts)
		wantAt time.Time
		wantOK bool
	}
	rows := []row{
		{"a first public post", nil, nil, now.Add(10 * time.Minute), true},
		{"a page", nil, func(p *mail.PostFacts) { p.Kind = post.KindPage }, time.Time{}, false},
		{"a re-publish", nil, func(p *mail.PostFacts) { p.FirstPublic = false }, time.Time{}, false},
		{"not public", nil, func(p *mail.PostFacts) { p.Public, p.FirstPublic = false, false }, time.Time{}, false},
		{"a skipped post", nil, func(p *mail.PostFacts) { p.Skip = true }, now.Add(10 * time.Minute), true},
		{"hold 0", func(g *mail.Gate) { g.Blog.Hold = holdOf(t, 0) }, nil, now, true},
		{"hold 1440", func(g *mail.Gate) { g.Blog.Hold = holdOf(t, 1440) }, nil, now.Add(24 * time.Hour), true},
		{"blog off", func(g *mail.Gate) { g.Blog.On = false }, nil, time.Time{}, false},
		{"no relay", func(g *mail.Gate) { g.Relay = false }, nil, time.Time{}, false},
		{"unlisted blog", func(g *mail.Gate) { g.Visibility = blog.VisibilityUnlisted }, nil, time.Time{}, false},
		{"members-only site", func(g *mail.Gate) { g.MembersOnly = true }, nil, now.Add(10 * time.Minute), true},
	}
	for _, r := range rows {
		g, p := offering(), firstPublic()
		if r.gate != nil {
			r.gate(&g)
		}
		if r.facts != nil {
			r.facts(&p)
		}
		at, ok := mail.QueueAt(g, p, now)
		if ok != r.wantOK || !at.Equal(r.wantAt) {
			t.Errorf("%s: QueueAt = %v, %t; want %v, %t", r.name, at, ok, r.wantAt, r.wantOK)
		}
	}
}

// breakers stops a newsletter for each reason, in the order AtHoldEnd
// reads them.
var breakers = []struct {
	reason mail.DropReason
	apply  func(g *mail.Gate, p *mail.PostFacts)
}{
	{mail.DropMailOff, func(g *mail.Gate, _ *mail.PostFacts) { g.Relay = false }},
	{mail.DropSiteOff, func(g *mail.Gate, _ *mail.PostFacts) { g.Site = site.Off }},
	{mail.DropBlogOff, func(g *mail.Gate, _ *mail.PostFacts) { g.Blog.On = false }},
	{mail.DropNotPublic, func(_ *mail.Gate, p *mail.PostFacts) { p.Public = false }},
	{mail.DropWriterOff, func(g *mail.Gate, _ *mail.PostFacts) { g.Writer = account.StateDisabled }},
	{mail.DropSkipped, func(_ *mail.Gate, p *mail.PostFacts) { p.Skip = true }},
}

// TestAtHoldEndTable: at the hold's end a newsletter goes only when mail,
// the site switch and the blog's switch are on, the post and the blog are
// public, the writer is active and the post is not skipped. When two
// reasons hold, the earlier in the list is given.
func TestAtHoldEndTable(t *testing.T) {
	if got := mail.AtHoldEnd(offering(), firstPublic()); got != (mail.Send{}) {
		t.Errorf("AtHoldEnd(offering, public) = %#v, want Send", got)
	}
	members := offering()
	members.MembersOnly = true
	if got := mail.AtHoldEnd(members, firstPublic()); got != (mail.Send{}) {
		t.Errorf("AtHoldEnd(members-only site) = %#v, want Send", got)
	}
	republished := firstPublic()
	republished.FirstPublic = false
	if got := mail.AtHoldEnd(offering(), republished); got != (mail.Send{}) {
		t.Errorf("AtHoldEnd(public, no longer first) = %#v, want Send: it was queued when first public", got)
	}

	extra := []struct {
		name  string
		apply func(g *mail.Gate, p *mail.PostFacts)
		want  mail.DropReason
	}{
		{"blog unlisted", func(g *mail.Gate, _ *mail.PostFacts) { g.Visibility = blog.VisibilityUnlisted }, mail.DropNotPublic},
		{"blog private", func(g *mail.Gate, _ *mail.PostFacts) { g.Visibility = blog.VisibilityPrivate }, mail.DropNotPublic},
		{"blog with a password", func(g *mail.Gate, _ *mail.PostFacts) { g.Visibility = blog.VisibilityPassword }, mail.DropNotPublic},
		{"writer pending", func(g *mail.Gate, _ *mail.PostFacts) { g.Writer = account.StatePending }, mail.DropWriterOff},
	}
	for _, e := range extra {
		g, p := offering(), firstPublic()
		e.apply(&g, &p)
		if got := mail.AtHoldEnd(g, p); got != (mail.Drop{Reason: e.want}) {
			t.Errorf("%s: AtHoldEnd = %#v, want Drop %v", e.name, got, e.want)
		}
	}

	for i, first := range breakers {
		g, p := offering(), firstPublic()
		first.apply(&g, &p)
		if got := mail.AtHoldEnd(g, p); got != (mail.Drop{Reason: first.reason}) {
			t.Errorf("AtHoldEnd with %v alone = %#v, want Drop %v", first.reason, got, first.reason)
		}
		for _, later := range breakers[i+1:] {
			g, p := offering(), firstPublic()
			first.apply(&g, &p)
			later.apply(&g, &p)
			if got := mail.AtHoldEnd(g, p); got != (mail.Drop{Reason: first.reason}) {
				t.Errorf("AtHoldEnd with %v and %v = %#v, want Drop %v", first.reason, later.reason, got,
					first.reason)
			}
		}
	}
}

// TestDropReasonNames: the reasons are exactly the plan's list, with
// no-smtputf8 added, each read back from its name.
func TestDropReasonNames(t *testing.T) {
	want := []string{
		"mail-off", "site-off", "blog-off", "not-public", "writer-off", "skipped", "relay-failing",
		"no-smtputf8",
	}
	var got []string
	for r := mail.DropReason(1); r.String() != ""; r++ {
		got = append(got, r.String())
		if back, ok := mail.ParseDropReason(r.String()); !ok || back != r {
			t.Errorf("ParseDropReason(%q) = %v, %t; want %v", r.String(), back, ok, r)
		}
	}
	if len(got) != len(want) {
		t.Fatalf("reasons = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("reason %d = %q, want %q", i+1, got[i], want[i])
		}
	}
	named := map[mail.DropReason]string{
		mail.DropMailOff: "mail-off", mail.DropSiteOff: "site-off", mail.DropBlogOff: "blog-off",
		mail.DropNotPublic: "not-public", mail.DropWriterOff: "writer-off", mail.DropSkipped: "skipped",
		mail.DropRelayFailing: "relay-failing", mail.DropNoSMTPUTF8: "no-smtputf8",
	}
	for r, name := range named {
		if r.String() != name {
			t.Errorf("%d.String() = %q, want %q", r, r.String(), name)
		}
	}
	if _, ok := mail.ParseDropReason(""); ok || mail.DropReason(0).String() != "" {
		t.Error("the zero DropReason is spelt or read back, want neither")
	}
}
