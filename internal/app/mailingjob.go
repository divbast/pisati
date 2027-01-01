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
	"time"

	"github.com/riverqueue/river"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// MailingDeps is what NewMailingWorker builds a MailingWorker from: the
// store its mailings are in; Mail, how the site sends mail; Clock; and
// Log, the operator's log, each required. With mail on, these are
// required too: Text, which writes the newsletter; Mode, the site's mode,
// which says where a post's address is; Jobs, which queues the chunks
// (jobs.Running in Pisati); and Rand, crypto/rand's Reader in Pisati,
// the source of each mailing's placeholder.
type MailingDeps struct {
	Store *store.Store
	Text  MailText
	Mail  MailOptions
	Mode  site.Mode
	Jobs  Jobs
	Clock func() time.Time
	Rand  io.Reader
	Log   *slog.Logger
}

// MailingWorker runs mailing jobs, each due when a newsletter's hold
// ends. In one write transaction it reads the mailing (one gone, or
// started already, ends the job), and the post, its blog and the site as
// they are now, and asks mail.AtHoldEnd whether it goes. A newsletter
// that does not go ends dropped, with the reason, and is logged. One that
// goes is written once (its snapshot, kept on the mailing with a
// placeholder of its own for each subscriber's unsubscribe link); each of
// its confirmed subscribers then becomes a recipient, in chunks of
// NewsletterChunk, and one chunk job is queued for each; the mailing is
// sending, and cut off NewsletterLife after it was due. On a members-only
// site the subscribers by address are left out, counted dropped for
// site-off; a member subscriber whose account is not active, or has no
// confirmed address, is no recipient at all, neither counted nor
// dropped. A mailing with no recipient ends at once. A mailing still
// waiting at its cut-off, NewsletterLife after it was due whatever its
// row's cutoff_at holds, ends dropped for mailSwitch.cut.
//
// An error of the database ends the job with it, and River tries it
// again; so does a snapshot that cannot be built, whose cause is logged
// at error level. Should River's tries run out first, the sweep ends the
// mailing after its cut-off.
type MailingWorker struct {
	river.WorkerDefaults[MailingArgs]

	d       MailingDeps
	builder newsletterBuilder
}

// NewMailingWorker returns the worker d describes, or an error naming
// each of its fields that is missing.
func NewMailingWorker(d MailingDeps) (*MailingWorker, error) {
	var errs []error
	if d.Store.DB() == nil {
		errs = append(errs, errors.New("app.NewMailingWorker was given a store that store.Open did not return, "+bug))
	}
	for _, c := range []struct {
		missing bool
		what    string
	}{
		{d.Clock == nil, "clock"},
		{d.Log == nil, "logger"},
		{d.Mail.On && d.Text == nil, "mail text"},
		{d.Mail.On && d.Mail.Base.Hostname() == "", "base URL"},
		{d.Mail.On && d.Jobs == nil, "Jobs"},
		{d.Mail.On && d.Rand == nil, "random source"},
	} {
		if c.missing {
			errs = append(errs, fmt.Errorf("app.NewMailingWorker was given no %s, %s", c.what, bug))
		}
	}
	if d.Mail.On {
		if err := modeKnown(d.Mode); err != nil {
			errs = append(errs, err)
		}
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &MailingWorker{d: d, builder: newsletterBuilder{text: d.Text, base: d.Mail.Base, mode: d.Mode, rand: d.Rand}}, nil
}

// Work runs one mailing job.
func (w *MailingWorker) Work(ctx context.Context, job *river.Job[MailingArgs]) error {
	var end mailingEnd
	err := w.d.Store.InSQLTx(ctx, func(tx *sql.Tx, q *storedb.Queries) error {
		var err error
		end, err = w.take(ctx, tx, q, job.Args.Mailing, job.Args.Account)
		return err
	})
	if err != nil {
		return err
	}
	logEnd(ctx, w.d.Log, end)
	return nil
}

// take decides, through q, in tx, the mailing id, to the account only when it
// is an admin message to one, and returns how it ended, if it did.
func (w *MailingWorker) take(ctx context.Context, tx *sql.Tx, q *storedb.Queries, id, only int64) (mailingEnd, error) {
	m, err := q.Mailing(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		return mailingEnd{}, nil
	}
	if err != nil {
		return mailingEnd{}, fmt.Errorf("a mailing cannot be read from the database: %w", err)
	}
	if m.State != string(mailingWaiting) {
		return mailingEnd{}, nil
	}
	if m.Kind == mailingKindAdmin {
		return w.takeAdmin(ctx, tx, q, m, only)
	}
	if m.Kind != mail.KindNewsletter.String() || !m.PostID.Valid {
		return mailingEnd{}, fmt.Errorf("the mailing job was given a mailing of kind %q, which it does not send, %s", m.Kind, bug)
	}
	now := w.d.Clock()
	if now.UnixMilli() >= newsletterCutoff(m.DueAt) {
		return endMailing(ctx, q, m, mailingDropped, mailSwitch(w.d.Mail.On).cut(), now)
	}
	f, ok, err := readNewsletterFacts(ctx, q, m.PostID.Int64)
	if err != nil || !ok {
		// Deleting the post, its blog or its owner deletes the mailing.
		return mailingEnd{}, err
	}
	set, err := siteSettingsIn(ctx, q)
	if err != nil {
		return mailingEnd{}, err
	}
	g := f.gate(set, w.d.Mail.On)
	switch d := mail.AtHoldEnd(g, f.postFacts()).(type) {
	case mail.Drop:
		return endMailing(ctx, q, m, mailingDropped, d.Reason, now)
	case mail.Send:
		return w.start(ctx, tx, q, m, f, mail.ReachesAddresses(g), now)
	default:
		return mailingEnd{}, fmt.Errorf("mail.AtHoldEnd returned a decision mail does not name, %s", bug)
	}
}

// start takes the snapshot of the mailing m of f's post, through q, in
// tx, stores its recipients, those by address only when addresses is
// set, and queues its chunks.
func (w *MailingWorker) start(ctx context.Context, tx *sql.Tx, q *storedb.Queries, m storedb.Mailing,
	f newsletterFacts, addresses bool, now time.Time,
) (mailingEnd, error) {
	snap, err := w.builder.snapshot(f)
	if err != nil {
		// The cause is logged here, once, for the operator, as the reason
		// the mailing will end with at its cut-off is only the nearest;
		// River is given the error alone, and tries again.
		w.d.Log.ErrorContext(ctx, newsletterNotSentMsg, "post", f.post.PublicID, "mailing", m.PublicID,
			"reason", mailSwitch(true).cut().String(), "error", err)
		return mailingEnd{}, fmt.Errorf("the newsletter of mailing %s cannot be built, %s", m.PublicID, bug)
	}
	stored, siteOff, err := newsletterRecipientsStored(ctx, q, m.ID, f.blog.ID, addresses)
	if err != nil {
		return mailingEnd{}, err
	}
	n, err := q.StartMailing(ctx, storedb.StartMailingParams{
		Subject: sql.NullString{String: snap.Subject, Valid: true}, HTML: nullBytes(snap.HTML), Text: []byte(snap.Text),
		Placeholder: sql.NullString{String: snap.Placeholder, Valid: snap.Placeholder != ""},
		Total:       stored + siteOff, CutoffAt: newsletterCutoff(m.DueAt), ID: m.ID,
	})
	if err != nil {
		return mailingEnd{}, fmt.Errorf("a newsletter's snapshot cannot be stored in the database: %w", err)
	}
	if n != 1 {
		return mailingEnd{}, fmt.Errorf("a newsletter waiting could not be started, %s", bug)
	}
	if err := dropIn(ctx, q, m.ID, siteOff, mail.DropSiteOff); err != nil {
		return mailingEnd{}, err
	}
	if err := w.queueMailingChunks(ctx, tx, m.ID, stored); err != nil {
		return mailingEnd{}, err
	}
	return endIfSettled(ctx, q, m.ID, now)
}

// newsletterRecipientsStored stores, through q, the subscribers of the
// blog blogID as recipients of the newsletter mailing mailingID, in
// chunks of NewsletterChunk, those by address only when addresses is set,
// and returns how many it stored, and how many by address it did not, as
// the site sends them none.
func newsletterRecipientsStored(ctx context.Context, q *storedb.Queries, mailingID, blogID int64, addresses bool,
) (stored, siteOff int64, err error) {
	after := storedb.NewsletterRecipientsAfterParams{
		BlogID: blogID, ConfirmedAt: sql.NullInt64{Int64: -1, Valid: true}, ID: sql.NullInt64{Valid: true},
		Limit: recipientBatch,
	}
	for {
		rows, err := q.NewsletterRecipientsAfter(ctx, after)
		if err != nil {
			return 0, 0, fmt.Errorf("a blog's subscribers cannot be read from the database: %w", err)
		}
		for _, r := range rows {
			switch {
			case !r.UserID.Valid && !addresses:
				siteOff++
				continue
			case r.UserID.Valid && (r.MemberState.String != account.StateActive.String() || r.MemberHasAddress == 0):
				// A member the site sends no mail to is not one of the
				// mailing's recipients at all: neither counted nor dropped.
				continue
			}
			if err := q.InsertMailingRecipient(ctx, storedb.InsertMailingRecipientParams{
				MailingID: mailingID, Chunk: stored / NewsletterChunk, SubscriberID: sql.NullInt64{Int64: r.ID, Valid: true},
			}); err != nil {
				return 0, 0, fmt.Errorf("a newsletter's recipient cannot be stored in the database: %w", err)
			}
			stored++
		}
		if len(rows) < recipientBatch {
			return stored, siteOff, nil
		}
		last := rows[len(rows)-1]
		after.ConfirmedAt, after.ID = last.ConfirmedAt, sql.NullInt64{Int64: last.ID, Valid: true}
	}
}

// queueMailingChunks queues, in tx, a chunk job for each chunk of
// NewsletterChunk of the stored recipients of the mailing mailingID.
func (w *MailingWorker) queueMailingChunks(ctx context.Context, tx *sql.Tx, mailingID, stored int64) error {
	for c := range (stored + NewsletterChunk - 1) / NewsletterChunk {
		if _, err := w.d.Jobs.InsertTx(ctx, tx, ChunkArgs{Mailing: mailingID, Chunk: int(c)}); err != nil {
			return err
		}
	}
	return nil
}

// nullBytes returns s as a column that is NULL for "".
func nullBytes(s string) []byte {
	if s == "" {
		return nil
	}
	return []byte(s)
}

// takeAdmin takes, through q, in tx, the snapshot of the admin message
// mailing m, to the account only when it is not 0, else to every account
// that receives one, and returns how it ended, if it did. A mailing past
// its cut-off, or with mail off, ends dropped. Otherwise its message is
// written once, by the text (MailText.Admin), with the site's name as it
// is now, and stored on the mailing; each account that receives it now
// becomes a recipient, in chunks of NewsletterChunk, each with a chunk
// job; one with no recipient ends at once.
func (w *MailingWorker) takeAdmin(ctx context.Context, tx *sql.Tx, q *storedb.Queries, m storedb.Mailing, only int64,
) (mailingEnd, error) {
	now := w.d.Clock()
	if now.UnixMilli() >= adminCutoff(m.DueAt) {
		return endMailing(ctx, q, m, mailingDropped, mailSwitch(w.d.Mail.On).cut(), now)
	}
	if !w.d.Mail.On {
		return endMailing(ctx, q, m, mailingDropped, mail.DropMailOff, now)
	}
	if !m.MessageID.Valid {
		return mailingEnd{}, fmt.Errorf("an admin message's mailing names no message, %s", bug)
	}
	msg, err := q.AdminMessage(ctx, m.MessageID.Int64)
	if err != nil {
		return mailingEnd{}, fmt.Errorf("an admin message cannot be read from the database: %w", err)
	}
	if len(msg.Body) == 0 {
		return mailingEnd{}, fmt.Errorf("an admin message's text is gone before its mailing started, %s", bug)
	}
	set, err := siteSettingsIn(ctx, q)
	if err != nil {
		return mailingEnd{}, err
	}
	parts, err := w.d.Text.Admin(set.Name.String(), msg.Subject, string(msg.Body))
	if err != nil {
		return mailingEnd{}, fmt.Errorf("the admin message of mailing %s cannot be built, %s: %w", m.PublicID, bug, err)
	}
	stored, err := adminRecipientsStored(ctx, q, m.ID, only)
	if err != nil {
		return mailingEnd{}, err
	}
	n, err := q.StartMailing(ctx, storedb.StartMailingParams{
		Subject: sql.NullString{String: parts.Subject, Valid: true}, Text: []byte(parts.Flowed), Total: stored,
		CutoffAt: adminCutoff(m.DueAt), ID: m.ID,
	})
	if err != nil {
		return mailingEnd{}, fmt.Errorf("an admin message's snapshot cannot be stored in the database: %w", err)
	}
	if n != 1 {
		return mailingEnd{}, fmt.Errorf("an admin message waiting could not be started, %s", bug)
	}
	if err := w.queueMailingChunks(ctx, tx, m.ID, stored); err != nil {
		return mailingEnd{}, err
	}
	return endIfSettled(ctx, q, m.ID, now)
}

// adminRecipientsStored stores, through q, the recipients of the admin
// message mailing mailingID, in chunks of NewsletterChunk: the account
// only, when it is not 0 and receives one, else every account that
// receives one. It returns how many it stored.
func adminRecipientsStored(ctx context.Context, q *storedb.Queries, mailingID, only int64) (int64, error) {
	var stored int64
	add := func(id int64) error {
		if err := q.InsertMailingRecipient(ctx, storedb.InsertMailingRecipientParams{
			MailingID: mailingID, Chunk: stored / NewsletterChunk, UserID: sql.NullInt64{Int64: id, Valid: true},
		}); err != nil {
			return fmt.Errorf("an admin message's recipient cannot be stored in the database: %w", err)
		}
		stored++
		return nil
	}
	if only != 0 {
		ok, err := adminReaches(ctx, q, only)
		if err != nil {
			return 0, err
		}
		if ok {
			err = add(only)
		}
		if err != nil {
			return 0, err
		}
	} else if err := eachAdminRecipient(ctx, q, add); err != nil {
		return 0, err
	}
	return stored, nil
}
