// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/admin"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// The limits of an admin message.
const (
	// AdminSubjectMax is the most characters its subject holds.
	AdminSubjectMax = 200
	// AdminBodyMax is the most bytes its text holds.
	AdminBodyMax = 64 << 10
	// AdminMessageLife is how long after it is due an admin message may
	// still go out: what is left unsent then is dropped. A decision of the
	// site's owner: 24 hours, as a newsletter's (NewsletterLife), which the
	// sweep reads the cut-off of a mailing that waits by.
	AdminMessageLife = 24 * time.Hour
)

var (
	// ErrAdminSubject is a subject of no characters, of nothing but
	// spaces, of more than AdminSubjectMax characters, or that is not
	// UTF-8.
	ErrAdminSubject = errors.New("an admin message's subject is empty, too long, or not UTF-8")
	// ErrAdminBody is a text of no characters, of nothing but spaces, of
	// more than AdminBodyMax bytes, or that is not UTF-8.
	ErrAdminBody = errors.New("an admin message's text is empty, too long, or not UTF-8")
	// ErrAdminNoRecipient is the one account an admin message was to go
	// to, which has no confirmed address or is not active, or does not
	// exist.
	ErrAdminNoRecipient = errors.New("the account has no confirmed address, or is not active")
	// ErrMailOff is an admin message queued while mail is off.
	ErrMailOff = errors.New("mail is off")
)

// AdminTo is who an admin message goes to: every account that receives
// it, or one named account.
type AdminTo struct {
	one   account.Username
	named bool
}

// ToEveryAccount is every active account with a confirmed address.
func ToEveryAccount() AdminTo { return AdminTo{} }

// ToAccount is the one account named u, when it is active and has a
// confirmed address.
func ToAccount(u account.Username) AdminTo { return AdminTo{one: u, named: true} }

// adminQueuedMsg is what the operator's log is told of an admin message
// queued.
const adminQueuedMsg = "an admin message was queued"

// adminCutoff returns the cut-off of an admin message due at due, in Unix
// milliseconds: AdminMessageLife after it.
func adminCutoff(due int64) int64 {
	return time.UnixMilli(due).Add(AdminMessageLife).UnixMilli()
}

// AdminMailDeps is what NewAdminMail builds AdminMail from: the store its
// messages are kept in; Clock; and Log, the operator's log, each
// required, and On, whether the site sends mail. With mail on, Jobs,
// which queues the mailing's job, and Rand, crypto/rand's Reader in
// Pisati, the source of the mailing's public ID, are required too.
type AdminMailDeps struct {
	On    bool
	Store *store.Store
	Jobs  Jobs
	Clock func() time.Time
	Rand  io.Reader
	Log   *slog.Logger
}

// AdminMail queues the messages the site's operators send to its
// accounts: service messages, never marketing. Make it with NewAdminMail.
type AdminMail struct {
	d       AdminMailDeps
	history *AdminHistory
}

// NewAdminMail returns AdminMail built from d, or an error naming each of
// d's fields that is missing.
func NewAdminMail(d AdminMailDeps) (*AdminMail, error) {
	var errs []error
	if d.Store.DB() == nil {
		errs = append(errs, errors.New("app.NewAdminMail was given a store that store.Open did not return, "+bug))
	}
	for _, c := range []struct {
		missing bool
		what    string
	}{
		{d.Clock == nil, "clock"},
		{d.Log == nil, "logger"},
		{d.On && d.Jobs == nil, "Jobs"},
		{d.On && d.Rand == nil, "random source"},
	} {
		if c.missing {
			errs = append(errs, fmt.Errorf("app.NewAdminMail was given no %s, %s", c.what, bug))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &AdminMail{d: d, history: newAdminHistory(d.Store, d.Clock, d.Log)}, nil
}

// Made returns nil for an AdminMail that NewAdminMail made, and an error
// for any other, the zero AdminMail and a nil one among them.
func (a *AdminMail) Made() error {
	if a == nil || a.history == nil {
		return errors.New("app.AdminMail was used without app.NewAdminMail, " + bug)
	}
	return nil
}

// MailOn reports whether the AdminMail was made with mail on.
func (a *AdminMail) MailOn() bool { return a.d.On }

// CheckAdminMessage returns ErrAdminSubject or ErrAdminBody when subject
// or body is outside the limits of an admin message, is not UTF-8, or says
// nothing a reader could see, as Queue judges them, and nil when it holds.
func CheckAdminMessage(subject string, body []byte) error { return checkAdmin(subject, body) }

// Queue queues the message with subject and text body, due now, to to,
// by by, as admin.ActMessage on the site, and returns how many accounts it is to go to as of
// now: active accounts with a confirmed address (mail.Receives), as they
// are when the mailing's job takes its snapshot. In one write transaction
// it stores the message, its mailing (kind admin, cut off AdminMessageLife
// after it is due) and the mailing's job, and logs once, after the
// commit, who queued it and for how many, never its subject or text.
//
// It returns ErrMailOff when mail is off; ErrAdminSubject or ErrAdminBody
// for a subject or text outside the limits or not UTF-8; and
// ErrAdminNoRecipient when to names an account that is not active, has no
// confirmed address, or does not exist; and ByAdmin's refusals, before
// any of those but the first three. Nothing is stored for any of them. With no account to go to, nothing is stored either, and it
// returns 0.
func (a *AdminMail) Queue(ctx context.Context, by Changer, subject string, body []byte, to AdminTo) (int, error) {
	if !a.d.On {
		return 0, ErrMailOff
	}
	if err := checkAdmin(subject, body); err != nil {
		return 0, err
	}
	public, err := drawMailingID(a.d.Rand)
	if err != nil {
		return 0, err
	}
	var n int
	var who changeBy
	err = inSQLTx(ctx, a.d.Store, func(tx *sql.Tx, q *storedb.Queries, ops *opLog) error {
		var err error
		if who, err = begin(ctx, q, by, a.d.Clock(), admin.ActMessage, admin.Site{}); err != nil {
			return err
		}
		var only int64
		target := EntryTarget{Kind: TargetMessage, PublicID: public.String()}
		if to.named {
			id, ok, err := adminTarget(ctx, q, to.one)
			if err != nil {
				return err
			}
			if !ok {
				return ErrAdminNoRecipient
			}
			only, n = id, 1
			target.Name, target.user = to.one.String(), auth.UserID(id)
		} else {
			var err error
			if n, err = countAdminRecipients(ctx, q); err != nil || n == 0 {
				return err
			}
		}
		now := who.at
		message, err := q.InsertAdminMessage(ctx, storedb.InsertAdminMessageParams{
			Subject: subject, Body: body, CreatedAt: now.UnixMilli(),
		})
		if err != nil {
			return fmt.Errorf("an admin message cannot be stored in the database: %w", err)
		}
		mailing, err := q.InsertAdminMailing(ctx, storedb.InsertAdminMailingParams{
			PublicID: public.String(), MessageID: sql.NullInt64{Int64: message, Valid: true}, DueAt: now.UnixMilli(),
			CutoffAt: adminCutoff(now.UnixMilli()),
		})
		if err != nil {
			return fmt.Errorf("an admin message's mailing cannot be stored in the database: %w", err)
		}
		if _, err := a.d.Jobs.InsertTx(ctx, tx, MailingArgs{Mailing: mailing, Account: only}); err != nil {
			return fmt.Errorf("the job of an admin message's mailing cannot be queued: %w", err)
		}
		return a.history.record(ctx, q, ops, who, Entry{Kind: admin.KindMessageSent, Target: target})
	})
	if err != nil {
		return 0, err
	}
	if n > 0 {
		a.d.Log.InfoContext(ctx, adminQueuedMsg, "by", who.actor.String(), "recipients", n)
	}
	return n, nil
}

// checkAdmin returns ErrAdminSubject or ErrAdminBody when subject or body
// is outside the limits, is not UTF-8, or says nothing a reader could see.
func checkAdmin(subject string, body []byte) error {
	if !utf8.ValidString(subject) || utf8.RuneCountInString(subject) > AdminSubjectMax ||
		mail.CleanSubject(subject) == "" {
		return ErrAdminSubject
	}
	if !utf8.Valid(body) || len(body) > AdminBodyMax || strings.TrimSpace(string(body)) == "" {
		return ErrAdminBody
	}
	return nil
}

// receivesAdmin reports whether the account whose state is s, with a
// confirmed address, is sent an admin message: the same rule as every
// message of its kind (mail.Receives).
func receivesAdmin(s account.State) bool {
	return mail.Receives(mail.KindAdminMessage, s, mail.Confirmed)
}

// adminTarget returns the ID of the account named u, and true, when an
// admin message goes to it: false for one that does not exist, is not
// active, or has no confirmed address.
func adminTarget(ctx context.Context, q *storedb.Queries, u account.Username) (int64, bool, error) {
	row, err := q.AccountByUsername(ctx, storedb.AccountByUsernameParams{Username: u.String()})
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("an account cannot be read from the database: %w", err)
	}
	ok, err := adminReaches(ctx, q, row.ID)
	return row.ID, ok, err
}

// adminReaches reports whether an admin message goes to the account id
// now: it exists, receives one, and has a confirmed address.
func adminReaches(ctx context.Context, q *storedb.Queries, id int64) (bool, error) {
	acc, ok, err := mailAccount(ctx, q, id)
	if err != nil || !ok || !receivesAdmin(acc.state) {
		return false, err
	}
	if _, err := q.AccountAddress(ctx, id); errors.Is(err, sql.ErrNoRows) {
		return false, nil
	} else if err != nil {
		return false, fmt.Errorf("an account's address cannot be read from the database: %w", err)
	}
	return true, nil
}

// eachAdminRecipient calls fn with the ID of each account an admin
// message goes to as of now, the lowest ID first, a batch at a time,
// until fn returns an error.
func eachAdminRecipient(ctx context.Context, q *storedb.Queries, fn func(id int64) error) error {
	var after int64
	for {
		rows, err := q.AdminRecipientsAfter(ctx, storedb.AdminRecipientsAfterParams{ID: after, Limit: recipientBatch})
		if err != nil {
			return fmt.Errorf("the accounts with an address cannot be read from the database: %w", err)
		}
		for _, r := range rows {
			state, err := account.ParseState(r.State)
			if err != nil {
				return fmt.Errorf("an account in the database has a state that is not one: %w", err)
			}
			if !receivesAdmin(state) {
				continue
			}
			if err := fn(r.ID); err != nil {
				return err
			}
		}
		if len(rows) < recipientBatch {
			return nil
		}
		after = rows[len(rows)-1].ID
	}
}

// countAdminRecipients returns how many accounts an admin message goes
// to as of now.
func countAdminRecipients(ctx context.Context, q *storedb.Queries) (int, error) {
	var n int
	err := eachAdminRecipient(ctx, q, func(int64) error {
		n++
		return nil
	})
	return n, err
}
