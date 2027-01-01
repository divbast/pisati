// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/pisati-platform/pisati/internal/core/admin"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// AdminDigestDeps is what NewAdminDigest builds AdminDigest from: the
// Store, which holds the accounts, the applications and the reports;
// Clock; and Mail, which queues the emails, the zero MailQueue for a site
// whose mail is off.
type AdminDigestDeps struct {
	Store *store.Store
	Clock func() time.Time
	Mail  MailQueue
}

// AdminDigest sends each owner and admin who has not turned it off one
// email a day, at most, while sign-ups or reports wait that arrived since
// the last one: the count of each, and the link to the panel, never a
// name, a note or the text of a report. Make it with NewAdminDigest. Its
// methods are safe for concurrent use. The zero AdminDigest has no
// database: its methods return an error.
type AdminDigest struct {
	db    *store.Store
	clock func() time.Time
	mail  MailQueue
}

// NewAdminDigest returns the AdminDigest d describes, or an error naming
// each of d's fields that is missing.
func NewAdminDigest(d AdminDigestDeps) (*AdminDigest, error) {
	if err := missingDeps("app.NewAdminDigest", "AdminDigestDeps",
		depNeed{"Store", "a store that store.Open returned", d.Store.DB() == nil},
		depNeed{"Clock", "a clock", d.Clock == nil},
	); err != nil {
		return nil, err
	}
	return &AdminDigest{db: d.Store, clock: d.Clock, mail: d.Mail}, nil
}

// Made returns nil for an AdminDigest that NewAdminDigest made, and an
// error for any other, the zero AdminDigest and a nil one among them.
func (d *AdminDigest) Made() error {
	if d == nil || d.db == nil {
		return errors.New("app.AdminDigest was used without app.NewAdminDigest, " + bug)
	}
	return nil
}

// Send queues the daily email, as a sweep, to each active owner or admin
// who has it on and a confirmed address, when admin.DigestEvery has passed
// since the last one (or none was sent) and an application or a report
// that is still waiting arrived after it, each in a write transaction of
// its own that sets when it was sent. It returns how many it queued, and
// on an error the error and how many it had queued before. With mail off
// it does nothing and returns 0.
func (d *AdminDigest) Send(ctx context.Context) (int, error) {
	if err := d.Made(); err != nil {
		return 0, err
	}
	if !d.mail.on {
		return 0, nil
	}
	now := d.clock()
	cutoff := sql.NullInt64{Int64: now.Add(-admin.DigestEvery).UnixMilli(), Valid: true}
	queued, after := 0, int64(0)
	for {
		var due []storedb.DigestDueRow
		err := d.db.InReadTx(ctx, func(q *storedb.Queries) error {
			var err error
			due, err = q.DigestDue(ctx, storedb.DigestDueParams{Cutoff: cutoff, After: after, Batch: rowBatch})
			return err
		})
		if err != nil {
			return queued, fmt.Errorf("the admins due a daily email cannot be read from the database: %w", err)
		}
		for _, row := range due {
			ok, err := d.queueFor(ctx, row, now)
			if err != nil {
				return queued, err
			}
			if ok {
				queued++
			}
			after = row.ID
		}
		if len(due) < rowBatch {
			return queued, nil
		}
	}
}

// queueFor queues the daily email to the account row names, as it was
// last sent it at row.DigestAt, and sets that it is sent at now, in one
// write transaction; it reports whether it queued one. It queues none
// when nothing that waits arrived since, or when the account's email was
// turned off or sent meanwhile.
func (d *AdminDigest) queueFor(ctx context.Context, row storedb.DigestDueRow, now time.Time) (bool, error) {
	queued := false
	err := inTx(ctx, d.db, func(q *storedb.Queries, ops *opLog) error {
		w, err := q.DigestWaiting(ctx, sql.NullInt64{Int64: row.DigestAt.Int64, Valid: true})
		if err != nil {
			return fmt.Errorf("the applications and reports waiting cannot be counted in the database: %w", err)
		}
		if w.NewSignups+w.NewReports == 0 {
			return nil
		}
		n, err := q.ClaimDigest(ctx, storedb.ClaimDigestParams{
			SentAt: sql.NullInt64{Int64: now.UnixMilli(), Valid: true}, ID: row.ID, Last: row.DigestAt,
		})
		if err != nil {
			return fmt.Errorf("an admin's daily email cannot be marked sent in the database: %w", err)
		}
		if n == 0 {
			return nil
		}
		queued = true
		return d.mail.queue(ctx, q, ops, OutboxMessage{
			Kind: mail.KindAdminDigest, User: auth.UserID(row.ID),
			Detail: strconv.FormatInt(w.Signups, 10) + "," + strconv.FormatInt(w.Reports, 10),
		})
	})
	if err != nil {
		return false, err
	}
	return queued, nil
}

// digestCountsOf returns the applications and reports an admin digest in
// the outbox, whose detail is detail, tells are waiting.
func digestCountsOf(detail string) (signups, reports int, err error) {
	s, r, ok := strings.Cut(detail, ",")
	if ok {
		signups, err = strconv.Atoi(s)
	}
	if err == nil && ok {
		reports, err = strconv.Atoi(r)
	}
	if !ok || err != nil || signups < 0 || reports < 0 {
		return 0, 0, unbuildablef("an admin digest in the outbox says it tells of %q, which is no two counts, %s", detail, bug)
	}
	return signups, reports, nil
}

// DigestSwitch is what an admin chooses for their daily email. The zero
// DigestSwitch is no choice.
type DigestSwitch uint8

// The choices.
const (
	// DigestOff stops the daily email.
	DigestOff DigestSwitch = iota + 1
	// DigestOn sends it, while sign-ups or reports wait.
	DigestOn
)

// SetOn turns the daily email of the account of s on or off, as to says,
// as that admin chooses on their email page. It returns a *NotFoundError
// for a session that may not use the admin panel, as panelAdmin says; it
// asks for no step-up, as it changes no sign-in or setting of the site.
// A to that is neither choice is a bug, and an error.
func (d *AdminDigest) SetOn(ctx context.Context, s Session, to DigestSwitch) error {
	if err := d.Made(); err != nil {
		return err
	}
	var on int64
	switch to {
	case DigestOn:
		on = 1
	case DigestOff:
	default:
		return fmt.Errorf("app.AdminDigest.SetOn was given the choice %d, which is neither, %s", to, bug)
	}
	return inTx(ctx, d.db, func(q *storedb.Queries, _ *opLog) error {
		user, _, err := adminSession(ctx, q, s)
		if err != nil {
			return err
		}
		if err := q.SetDigestOn(ctx, storedb.SetDigestOnParams{On: on, ID: int64(user)}); err != nil {
			return fmt.Errorf("an admin's daily email cannot be turned on or off in the database: %w", err)
		}
		return nil
	})
}

// Choice returns what the account of s chose for its daily email, and
// true; or the zero DigestSwitch and false for a session that may not use
// the admin panel, whose email page offers no such choice. It asks for no
// step-up, as SetOn asks for none.
func (d *AdminDigest) Choice(ctx context.Context, s Session) (DigestSwitch, bool, error) {
	if err := d.Made(); err != nil {
		return 0, false, err
	}
	var on int64
	err := d.db.InReadTx(ctx, func(q *storedb.Queries) error {
		user, _, err := adminSession(ctx, q, s)
		if err != nil {
			return err
		}
		if on, err = q.DigestIsOn(ctx, int64(user)); err != nil {
			return fmt.Errorf("an admin's daily email cannot be read from the database: %w", err)
		}
		return nil
	})
	if _, none := errors.AsType[*NotFoundError](err); none {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	if on == 1 {
		return DigestOn, true, nil
	}
	return DigestOff, true, nil
}
