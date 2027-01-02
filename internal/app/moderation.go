// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/admin"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// The ways a suspension refuses a writer, each wrapped in a
// *ConflictError.
var (
	// ErrBlogSuspended is a change to a suspended blog by its writer:
	// writing, publishing, scheduling or restoring a post, sharing a
	// draft, or changing the blog's settings, its CSS or its newsletter.
	// Reading, the preview, export, deleting a post, deleting the blog
	// and removing a subscriber are not refused.
	ErrBlogSuspended = errors.New("the blog is suspended, so it can't be changed")
	// ErrBlogsHeld is a new blog asked for by an account one of whose
	// blogs is suspended, or one of whose blogs was deleted while
	// suspended, until an admin allows it again.
	ErrBlogsHeld = errors.New("the account can't make a new blog while one of its blogs is suspended, " +
		"or after one was deleted while suspended")
	// ErrBlogsNotHeld is an account allowed new blogs again that no
	// deleted blog keeps from making them, as none was deleted while
	// suspended: a blog suspended still is lifted instead.
	ErrBlogsNotHeld = errors.New("no deleted blog keeps the account from making new blogs")
)

// StandingNote is what a writer's list of blogs tells them of what an
// admin of the site did to a blog: its Standing, the Reason the admin
// gave, "" for none, and At, when the admin did it. The zero StandingNote
// is nothing to tell: a blog no admin has acted on, or one made normal
// again admin.LiftShown or more ago.
type StandingNote struct {
	Standing blog.Standing
	Reason   string
	At       time.Time
}

// ModerationDeps is what NewModeration builds Moderation from, each
// required: Accounts, whose store, clock, security log and history its
// changes share; and Mail, which queues the email a writer is told by,
// the zero MailQueue when the site sends no mail.
type ModerationDeps struct {
	Accounts *Accounts
	Mail     MailQueue
}

// Moderation hides and suspends blogs, and makes them normal again, and
// allows an account new blogs again, each by the operator or an admin of
// the site, in one write transaction with its entry in the panel's
// history. Its methods are safe for concurrent use. The zero Moderation
// has no database: its methods return an error.
type Moderation struct {
	accounts *Accounts
	mail     MailQueue
}

// NewModeration returns the Moderation d describes, or an error naming
// each of d's fields that is missing.
func NewModeration(d ModerationDeps) (*Moderation, error) {
	if err := missingDeps("app.NewModeration", "ModerationDeps",
		depNeed{"Accounts", "Accounts that NewAccounts made", d.Accounts.Made() != nil},
	); err != nil {
		return nil, err
	}
	return &Moderation{accounts: d.Accounts, mail: d.Mail}, nil
}

// Made returns nil for a Moderation that NewModeration made, and an error
// for any other, the zero Moderation and a nil one among them.
func (m *Moderation) Made() error {
	if m == nil || m.accounts == nil {
		return errors.New("app.Moderation was used without app.NewModeration, " + bug)
	}
	return nil
}

// SetStanding gives the blog b the standing to, by, with the reason why
// its writer is shown, in one write transaction: the blog's standing,
// reason and the time it changed; the site's pages changed, as the blog
// moves in or out of the reader and the sitemap; the writer's email, to
// their confirmed address, naming no admin; and one entry in the panel's
// history, with the old and new standing and the reason. A standing the
// blog has already changes nothing, and records nothing. No blog b is
// missing's answer. For ByAdmin, the act is admin.ActStanding on the
// blog's writer. A to that is none of the standings is a bug, and an
// error.
func (m *Moderation) SetStanding(ctx context.Context, by Changer, b blog.Name, to blog.Standing, why admin.Reason) error {
	if err := m.Made(); err != nil {
		return err
	}
	if to.String() == "" {
		return fmt.Errorf("app.Moderation.SetStanding was given the standing %d, which is none, %s", to, bug)
	}
	a := m.accounts
	return inTx(ctx, a.store, func(q *storedb.Queries, ops *opLog) error {
		now := a.clock()
		row, err := q.BlogByName(ctx, b.String())
		if errors.Is(err, sql.ErrNoRows) {
			return missing(ctx, q, by, now)
		}
		if err != nil {
			return fmt.Errorf("a blog cannot be read from the database: %w", err)
		}
		writer, ok, err := accountIn(ctx, q, a.ways, auth.UserID(row.UserID))
		if err != nil {
			return err
		}
		if !ok {
			return fmt.Errorf("the blog %d has no account, %s", row.ID, bug)
		}
		who, err := begin(ctx, q, by, now, admin.ActStanding, accountOn(by, writer))
		if err != nil {
			return err
		}
		was, err := standingIn(row.Standing)
		if err != nil || was == to {
			return err
		}
		switch n, err := q.SetBlogStanding(ctx, storedb.SetBlogStandingParams{
			Standing: to.String(), Reason: why.String(), At: sql.NullInt64{Int64: now.UnixMilli(), Valid: true}, ID: row.ID,
		}); {
		case err != nil:
			return fmt.Errorf("a blog's standing cannot be saved in the database: %w", err)
		case n != 1:
			return fmt.Errorf("the blog %d, which the transaction read, was not changed, %s", row.ID, bug)
		}
		if err := siteChanged(ctx, q, now); err != nil {
			return err
		}
		if err := m.mail.queue(ctx, q, ops, OutboxMessage{
			Kind: mail.KindBlogStanding, User: writer.ID, Blog: row.ID, Detail: to.String(),
		}); err != nil {
			return err
		}
		return a.history.record(ctx, q, ops, who, Entry{
			Kind: admin.KindBlogStanding, Old: was.String(), New: to.String(), Reason: why.String(),
			Target: EntryTarget{Kind: TargetBlog, Name: row.Name, PublicID: row.PublicID, Exists: true, blog: row.ID},
		})
	})
}

// blogsHeld returns, through q, what keeps the account user from making
// a new blog: its own block, and a blog of it suspended.
func blogsHeld(ctx context.Context, q *storedb.Queries, user auth.UserID) (storedb.BlogsHeldRow, error) {
	held, err := q.BlogsHeld(ctx, int64(user))
	if err != nil {
		return storedb.BlogsHeldRow{}, fmt.Errorf("an account's block on new blogs cannot be read from the database: %w",
			err)
	}
	return held, nil
}

// writable returns nil when the writer may change a blog of standing,
// as the database spells it, and a *ConflictError wrapping
// ErrBlogSuspended when it is suspended.
func writable(standing string) error {
	s, err := standingIn(standing)
	if err != nil {
		return err
	}
	if !s.Writable() {
		return fmt.Errorf("%w: %w", &ConflictError{}, ErrBlogSuspended)
	}
	return nil
}

// noteOf returns what a writer's list of blogs tells of a blog of
// standing, with reason, last changed by an admin at, invalid before one
// did, at now: the zero StandingNote for a normal blog no admin acted
// on, or one made normal again admin.LiftShown or more before now.
func noteOf(standing blog.Standing, reason string, at sql.NullInt64, now time.Time) StandingNote {
	if !at.Valid {
		return StandingNote{}
	}
	when := time.UnixMilli(at.Int64).UTC()
	if standing == blog.StandingNormal && !now.Before(when.Add(admin.LiftShown)) {
		return StandingNote{}
	}
	return StandingNote{Standing: standing, Reason: reason, At: when}
}

// AllowNewBlogs lets the account u make new blogs again, by, once one of
// its blogs was deleted while suspended, in one write transaction that
// records new-blogs-allowed in its security log and one entry in the
// panel's history. An account not held so, as one whose blog is
// suspended but none deleted, whose suspension is lifted instead, is a
// *ConflictError wrapping ErrBlogsNotHeld, and changes nothing; a blog
// suspended still keeps the account from new blogs once it is allowed. No account u is a
// *NotFoundError, as Accounts' changes answer. For ByAdmin, the act is
// admin.ActAccount on u.
func (m *Moderation) AllowNewBlogs(ctx context.Context, by Changer, u account.Username) error {
	if err := m.Made(); err != nil {
		return err
	}
	return m.accounts.changeAs(ctx, by, u, actOn(admin.ActAccount), func(_ *sql.Tx, q *storedb.Queries, log *logTx,
		acct account.Account, who changeBy,
	) error {
		held, err := blogsHeld(ctx, q, acct.ID)
		if err != nil {
			return err
		}
		if held.Own != 1 {
			return fmt.Errorf("%w: %w", &ConflictError{}, ErrBlogsNotHeld)
		}
		if err := q.SetBlogsHeld(ctx, storedb.SetBlogsHeldParams{Held: 0, ID: int64(acct.ID)}); err != nil {
			return fmt.Errorf("an account's block on new blogs cannot be lifted in the database: %w", err)
		}
		if err := m.accounts.history.record(ctx, q, log.ops, who, Entry{
			Kind: admin.KindBlogsAllowed, Target: accountTarget(acct),
		}); err != nil {
			return err
		}
		return log.record(ctx, acct.ID, Event{Kind: EventNewBlogsAllowed, Actor: who.actor})
	})
}
