// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package post

import (
	"errors"
	"time"

	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/blog"
	"github.com/divbast/pisati/internal/core/closed"
)

// The ways a decision refuses. Each is returned as it is, so its message
// is fixed.
var (
	// ErrPageScheduled is a page given a future date: pages are never
	// scheduled.
	ErrPageScheduled = errors.New("a page can't be scheduled")
	// ErrIsDraft is a draft that Unpublish was asked to unpublish.
	ErrIsDraft = errors.New("the post is a draft already")
)

// RevisionRole is what a kept revision is to its post. The zero
// RevisionRole is RoleSaved.
type RevisionRole uint8

// The roles. A post has at most one revision of each role but RoleSaved.
const (
	// RoleSaved is the default: a revision the writer saved, or one that
	// no longer has another role.
	RoleSaved RevisionRole = iota
	// RoleScheduled is the copy a scheduled post publishes at its time,
	// whatever the writer saves after.
	RoleScheduled
	// RolePublic is the copy the post's readers see.
	RolePublic
)

// String returns r as the database spells it, as in public; "" for any
// value that is not one of the constants.
func (r RevisionRole) String() string {
	switch r {
	case RoleSaved:
		return "saved"
	case RoleScheduled:
		return "scheduled"
	case RolePublic:
		return "public"
	}
	return ""
}

// ParseRevisionRole returns the RevisionRole that String spells as s and
// true, or RoleSaved and false for any other s.
func ParseRevisionRole(s string) (RevisionRole, bool) {
	return closed.Parse(s, RoleSaved)
}

// Effect is what the shell must do, in the transaction that stores the
// post a decision returns, for that post to hold.
//
//sumtype:decl
type Effect interface {
	effect()
}

// QueuePublish queues the job that publishes the post at At.
type QueuePublish struct {
	At time.Time
}

// EndShareLink ends the post's share link, if it has one.
type EndShareLink struct{}

// KeepRevision keeps the working copy as a revision of role As. When As
// is RoleScheduled or RolePublic, the post's earlier revision of that
// role, if any, becomes RoleSaved.
type KeepRevision struct {
	As RevisionRole
}

// RetireRevision makes the post's revision of role Role, if any,
// RoleSaved.
type RetireRevision struct {
	Role RevisionRole
}

// KeepOldSlug keeps Slug as one of the post's old slugs, which no other
// post in the blog may take, so that its old address can lead to it.
type KeepOldSlug struct {
	Slug Slug
}

func (QueuePublish) effect()   {}
func (EndShareLink) effect()   {}
func (KeepRevision) effect()   {}
func (RetireRevision) effect() {}
func (KeepOldSlug) effect()    {}

// Publish decides what the writer's Publish does to p at now. A draft or
// a scheduled post whose Date is after now is scheduled at that date: it
// keeps a RoleScheduled revision, queues its publishing, and ends its
// share link. Any other post is published, or, if published already,
// updated: it keeps a RolePublic revision and ends its share link, and a
// scheduled one's RoleScheduled revision is retired. Its first public
// time is kept if it has one, and is now if not. A page with a future
// Date is refused with ErrPageScheduled, and p is returned unchanged.
func Publish(p Post, now time.Time) (Post, []Effect, error) {
	date, dated := p.Date.Time()
	future := dated && date.After(now)
	if future && p.Kind == KindPage {
		return p, nil, ErrPageScheduled
	}
	var retire []Effect
	switch p.State.(type) {
	case Draft, nil:
	case Scheduled:
		retire = []Effect{RetireRevision{Role: RoleScheduled}}
	case Published:
		future = false
	}
	if future {
		p.State = Scheduled{At: date}
		return p, []Effect{KeepRevision{As: RoleScheduled}, QueuePublish{At: date}, EndShareLink{}}, nil
	}
	first := firstPublic(p, now)
	p.FirstPublic = NewFirstPublic(first)
	p.State = Published{First: first}
	return p, append(retire, KeepRevision{As: RolePublic}, EndShareLink{}), nil
}

// firstPublic returns when p first went public, or now if it never has.
func firstPublic(p Post, now time.Time) time.Time {
	if first, ok := p.FirstPublic.Time(); ok {
		return first
	}
	if pub, ok := p.State.(Published); ok && !pub.First.IsZero() {
		return pub.First
	}
	return now
}

// Unpublish decides what unpublishing p does: a published or scheduled
// post becomes a draft, keeping its date and its first public time, and
// its RolePublic or RoleScheduled revision is retired. A draft is refused
// with ErrIsDraft, and p is returned unchanged.
func Unpublish(p Post) (Post, []Effect, error) {
	var role RevisionRole
	switch p.State.(type) {
	case Draft, nil:
		return p, nil, ErrIsDraft
	case Scheduled:
		role = RoleScheduled
	case Published:
		role = RolePublic
	}
	p.State = Draft{}
	return p, []Effect{RetireRevision{Role: role}}, nil
}

// Rename decides what giving p the slug to does. A published post keeps
// its old slug, so its old address can lead to it; no other post does,
// since no reader has seen its address, and a slug that does not change
// keeps nothing.
func Rename(p Post, to Slug) (Post, []Effect) {
	old := p.Slug
	p.Slug = to
	if _, ok := p.State.(Published); !ok || old == to || old == (Slug{}) {
		return p, nil
	}
	return p, []Effect{KeepOldSlug{Slug: old}}
}

// DueVerdict is what Due decides of a post when its publish job runs.
// The zero DueVerdict is DueNothing.
type DueVerdict uint8

// The verdicts.
const (
	// DueNothing is a post that is not scheduled: the job does nothing.
	DueNothing DueVerdict = iota
	// DueNow is a scheduled post whose time has come, whose writer is
	// active and whose blog is not suspended: the job publishes it.
	DueNow
	// DueLater is a scheduled post whose time has not come, as when it
	// was scheduled again for later: the job does nothing, and the job
	// queued for its new time publishes it.
	DueLater
	// DueHeld is a scheduled post whose time has come while its writer is
	// not active, or its blog is suspended: it stays scheduled, and is
	// overdue once both are lifted, until the writer publishes or
	// schedules it again.
	DueHeld
)

// Due decides what p's publish job does at now, when p's writer's account
// is in the state writer and p's blog has the standing standing. A
// suspended blog's post is held, and so is one of the zero Standing, so
// that a standing never read never publishes.
func Due(p Post, writer account.State, standing blog.Standing, now time.Time) DueVerdict {
	s, ok := p.State.(Scheduled)
	open := standing == blog.StandingNormal || standing == blog.StandingHidden
	switch {
	case !ok:
		return DueNothing
	case now.Before(s.At):
		return DueLater
	case writer != account.StateActive || !open:
		return DueHeld
	}
	return DueNow
}

// Overdue reports whether p is scheduled and its time has come by now:
// a post whose publishing was held, shown so to its writer.
func Overdue(p Post, now time.Time) bool {
	s, ok := p.State.(Scheduled)
	return ok && !now.Before(s.At)
}

// Reschedule decides what the writer's Save does to when p publishes: a
// scheduled post whose Date is after now, and is not when it is
// scheduled, is scheduled at its Date instead, and its publishing queued
// then; the job queued for the old time then finds it due later, or
// published, and does nothing. Its scheduled revision stays as it is,
// as a Save never changes what publishes. Any other post, a scheduled
// one with no Date or a Date that has passed among them, is returned as
// it is, with no effect.
func Reschedule(p Post, now time.Time) (Post, []Effect) {
	s, ok := p.State.(Scheduled)
	date, dated := p.Date.Time()
	if !ok || !dated || !date.After(now) || date.Equal(s.At) {
		return p, nil
	}
	p.State = Scheduled{At: date}
	return p, []Effect{QueuePublish{At: date}}
}

// PublishDue returns p, a scheduled post its publish job found due at
// now (DueNow), published: first public at the time it first went public,
// when it has, else now. Its scheduled revision becomes its public one,
// which the job does as it stores it.
func PublishDue(p Post, now time.Time) Post {
	first := firstPublic(p, now)
	p.FirstPublic = NewFirstPublic(first)
	p.State = Published{First: first}
	return p
}
