// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/mailkit"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// The fields the newsletter settings name in an InvalidError.
const (
	// FieldNewsletterFormat is how a blog's newsletter is written.
	FieldNewsletterFormat Field = "newsletter-format"
	// FieldNewsletterLength is how much of a post a newsletter holds.
	FieldNewsletterLength Field = "newsletter-length"
	// FieldHold is how many minutes a newsletter waits.
	FieldHold Field = "hold"
	// FieldPostal is a newsletter's postal address.
	FieldPostal Field = "postal"
	// FieldReplyTo is a newsletter's reply-to address. Malformed is one
	// that is no address, and NotAllowed one that is not ASCII, as every
	// newsletter's headers hold it.
	FieldReplyTo Field = "reply-to"
)

// NewsletterForm is the newsletter settings form as it was typed: On, the
// owner's switch, and the text of each other field. ReplyTo "" is none.
type NewsletterForm struct {
	On                                    bool
	Format, Length, Hold, Postal, ReplyTo string
}

// NewsletterView is what a blog's newsletter page shows: its settings;
// ReplyTo, the confirmed reply-to address, and ReplyToPending, the one
// that waits for its link to be opened, "" for none of either; Count, how
// many subscribers, of both kinds, will receive the next post; whether the
// blog's subscriptions are Paused and PauseReason says why; and
// MembersOnly, whether the site offers them to its members alone.
type NewsletterView struct {
	Settings                mail.Settings
	ReplyTo, ReplyToPending string
	Count                   int
	PauseReason             mail.PauseReason
	Paused, MembersOnly     bool
	// Suspended is whether an admin suspended the blog, whose settings then
	// cannot be changed.
	Suspended bool
}

// NewsletterDeps is what NewNewsletter builds Newsletter from. MailOn is
// whether the site sends mail; with it off, only Store is needed, and
// Newsletter shows no page. With it on, each other field is required:
// Keyring, which seals the reply-to address; Keys, which look it up for
// its window; Mail, which queues its confirmation; and Clock.
type NewsletterDeps struct {
	MailOn  bool
	Store   *store.Store
	Keyring *crypto.Keyring
	Keys    MailKeys
	Mail    MailQueue
	Clock   func() time.Time
}

// Newsletter shows and saves a blog's newsletter settings, for its owner
// alone. Its methods are safe for concurrent use. The zero Newsletter has
// no database: its methods return an error.
type Newsletter struct {
	d NewsletterDeps
}

// NewNewsletter returns the Newsletter d describes, or an error naming
// each of d's fields that is missing.
func NewNewsletter(d NewsletterDeps) (*Newsletter, error) {
	var errs []error
	if d.Store.DB() == nil {
		errs = append(errs, errors.New("app.NewNewsletter was given a store that store.Open did not return, "+bug))
	}
	if d.MailOn {
		for _, c := range []struct {
			missing bool
			what    string
		}{
			{d.Keyring == nil, "keyring"},
			{d.Keys.lookup == nil, "mail keys"},
			{!d.Mail.on, "mail queue that queues"},
			{d.Clock == nil, "clock"},
		} {
			if c.missing {
				errs = append(errs, fmt.Errorf("app.NewNewsletter was given no %s, %s", c.what, bug))
			}
		}
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &Newsletter{d: d}, nil
}

// Made returns nil for a Newsletter that NewNewsletter made, and an error
// for any other.
func (n *Newsletter) Made() error {
	if n == nil || n.d.Store == nil {
		return errors.New("app.Newsletter was used without app.NewNewsletter, " + bug)
	}
	return nil
}

// MailOn reports whether the site sends mail, and so whether the page is
// offered.
func (n *Newsletter) MailOn() bool {
	return n != nil && n.d.MailOn
}

// mailSettingsOf returns the newsletter settings row holds.
func mailSettingsOf(row storedb.Blog) (mail.Settings, error) {
	var errs []error
	s := mail.Settings{On: row.MailOn == 1}
	if row.MailOn != 0 && row.MailOn != 1 {
		errs = append(errs, errors.New("its newsletter switch is not one"))
	}
	var ok bool
	if s.Format, ok = mail.ParseFormat(row.MailFormat); !ok {
		errs = append(errs, errors.New("its newsletter format is not one"))
	}
	if s.Length, ok = mail.ParseLength(row.MailLength); !ok {
		errs = append(errs, errors.New("its newsletter length is not one"))
	}
	var err error
	if s.Hold, err = mail.ParseHoldMinutes(int(row.MailHoldMinutes)); err != nil {
		errs = append(errs, err)
	}
	if s.Postal, err = mail.ParsePostal(row.MailPostal); err != nil {
		errs = append(errs, err)
	}
	if err := errors.Join(errs...); err != nil {
		return mail.Settings{}, fmt.Errorf("a blog's newsletter settings in the database cannot be read: %w", err)
	}
	return s, nil
}

// page returns the blog id of s's account, when mail is on: *NotFoundError
// for mail off, a blog of another account and none; ownedBlog's other
// errors.
func (n *Newsletter) page(ctx context.Context, q *storedb.Queries, s Session, id account.PublicID) (storedb.Blog, error) {
	if err := n.Made(); err != nil {
		return storedb.Blog{}, err
	}
	if !n.d.MailOn {
		return storedb.Blog{}, &NotFoundError{}
	}
	return ownedBlog(ctx, q, s, id)
}

// Show returns what the newsletter page of the blog id shows, as the
// database holds it now. A pending reply-to address whose link has ended
// shows as none. It returns *NotFoundError for mail off, a blog of another
// account, and none.
func (n *Newsletter) Show(ctx context.Context, s Session, id account.PublicID) (NewsletterView, error) {
	q := n.d.Store.Queries()
	row, err := n.page(ctx, q, s, id)
	if err != nil {
		return NewsletterView{}, err
	}
	settings, err := mailSettingsOf(row)
	if err != nil {
		return NewsletterView{}, err
	}
	own, err := siteSettingsIn(ctx, q)
	if err != nil {
		return NewsletterView{}, err
	}
	vis, ok := blog.ParseVisibility(row.Visibility)
	if !ok {
		return NewsletterView{}, errors.New("a blog in the database has a visibility that is not one, " + bug)
	}
	owner, ok, err := mailAccount(ctx, q, row.UserID)
	if err != nil {
		return NewsletterView{}, err
	}
	if !ok {
		return NewsletterView{}, &NotFoundError{}
	}
	standing, err := standingIn(row.Standing)
	if err != nil {
		return NewsletterView{}, err
	}
	v := NewsletterView{Settings: settings, MembersOnly: own.MembersOnly == site.On, Suspended: standing == blog.StandingSuspended}
	v.PauseReason, v.Paused = mail.Paused(mail.Gate{
		Relay: true, Site: own.Subscriptions, MembersOnly: v.MembersOnly, Blog: settings, Visibility: vis, Writer: owner.state,
		Standing: standing,
	})
	// On a members-only site address subscribers get no mail.
	countOf := q.CountConfirmedSubscribers
	if v.MembersOnly {
		countOf = q.CountConfirmedMembers
	}
	count, err := countOf(ctx, row.ID)
	if err != nil {
		return NewsletterView{}, fmt.Errorf("a blog's subscribers cannot be counted in the database: %w", err)
	}
	v.Count = int(count)
	cur, ok, err := n.replyTo(ctx, q, row.ID)
	if err != nil {
		return NewsletterView{}, err
	}
	switch {
	case !ok:
	case cur.confirmed:
		v.ReplyTo = cur.addr.String()
	default:
		v.ReplyToPending = cur.addr.String()
	}
	return v, nil
}

// storedReplyTo is a blog's reply-to address as it stands: opened, and
// whether it is confirmed.
type storedReplyTo struct {
	addr      mailkit.Address
	confirmed bool
}

// replyTo returns the reply-to address of the blog id that is in force or
// waits for its link, opened, and true; or false for none, as for one
// whose link has ended.
func (n *Newsletter) replyTo(ctx context.Context, q *storedb.Queries, blogID int64) (storedReplyTo, bool, error) {
	rt, err := q.BlogReplyTo(ctx, blogID)
	if errors.Is(err, sql.ErrNoRows) {
		return storedReplyTo{}, false, nil
	}
	if err != nil {
		return storedReplyTo{}, false, fmt.Errorf("a blog's reply-to address cannot be read from the database: %w", err)
	}
	if !rt.ConfirmedAt.Valid && rt.ExpiresAt.Int64 <= n.d.Clock().UnixMilli() {
		return storedReplyTo{}, false, nil
	}
	addr, err := openReplyTo(n.d.Keyring, rt.Address, blogID)
	if err != nil {
		return storedReplyTo{}, false, err
	}
	return storedReplyTo{addr: addr, confirmed: rt.ConfirmedAt.Valid}, true, nil
}

// openReplyTo opens the reply-to address of the blog blogID, sealed.
func openReplyTo(k *crypto.Keyring, sealed []byte, blogID int64) (mailkit.Address, error) {
	plain, err := k.Open(sealed, ReplyToField().Assoc(blogID))
	if err != nil {
		return mailkit.Address{}, fmt.Errorf("a blog's reply-to address cannot be opened: %w", err)
	}
	defer clear(plain)
	addr, err := mailkit.ParseAddress(string(plain))
	if err != nil {
		return mailkit.Address{}, fmt.Errorf("a blog's reply-to address in the database is not one, %s: %w", bug, err)
	}
	return addr, nil
}

// parsed is a newsletter form once each field has been read.
type parsed struct {
	settings mail.Settings
	replyTo  mailkit.Address
}

// parseForm reads each field of in, and returns every refusal at once,
// joined, as an *InvalidError for each field.
func parseForm(in NewsletterForm) (parsed, error) {
	var errs []error
	refuse := func(f Field, r Reason) { errs = append(errs, &InvalidError{Field: f, Reason: r}) }
	p := parsed{settings: mail.Settings{On: in.On}}
	var ok bool
	if p.settings.Format, ok = mail.ParseFormat(in.Format); !ok {
		refuse(FieldNewsletterFormat, Malformed)
	}
	if p.settings.Length, ok = mail.ParseLength(in.Length); !ok {
		refuse(FieldNewsletterLength, Malformed)
	}
	minutes, err := strconv.Atoi(strings.TrimSpace(in.Hold))
	if err == nil {
		p.settings.Hold, err = mail.ParseHoldMinutes(minutes)
	}
	if err != nil {
		refuse(FieldHold, Malformed)
	}
	// Browsers send the breaks of a textarea as CRLF, and a break at either
	// end would count as one more line.
	postal := strings.TrimSpace(strings.ReplaceAll(in.Postal, "\r\n", "\n"))
	if p.settings.Postal, err = mail.ParsePostal(postal); err != nil {
		refuse(FieldPostal, Malformed)
	}
	if typed := strings.TrimSpace(in.ReplyTo); typed != "" {
		switch addr, err := mailkit.ParseAddress(typed); {
		case err != nil:
			refuse(FieldReplyTo, Malformed)
		case !addr.ASCII():
			refuse(FieldReplyTo, NotAllowed)
		default:
			p.replyTo = addr
		}
	}
	return p, errors.Join(errs...)
}

// Save stores in as the newsletter settings of the blog id, for its owner
// alone, in one write transaction. It returns *NotFoundError for mail off, a
// blog of another account and none; and, checking every field before it
// stores any, an *InvalidError for each field that is wrong, joined: of
// FieldNewsletterFormat, FieldNewsletterLength, FieldHold and FieldPostal
// with Malformed, and of FieldReplyTo with Malformed for what is no
// address and NotAllowed for one that is not ASCII. A blog that is not
// public keeps its switch as saved: it is paused, not off. A suspended
// blog is a *ConflictError wrapping ErrBlogSuspended, and stores nothing.
//
// A reply-to address that differs from the one in force or waiting is
// stored unconfirmed in its place, and its confirmation is queued, unless
// the address was asked already in the last 24 hours, whatever the blog:
// the answer is the same, and no message goes. An empty one removes the
// stored one.
func (n *Newsletter) Save(ctx context.Context, s Session, id account.PublicID, in NewsletterForm) error {
	row, err := n.page(ctx, n.d.Store.Queries(), s, id)
	if err != nil {
		return err
	}
	p, err := parseForm(in)
	if err != nil {
		return err
	}
	return inTx(ctx, n.d.Store, func(q *storedb.Queries, ops *opLog) error {
		// The blog's standing as the transaction reads it.
		current, err := n.page(ctx, q, s, id)
		if err != nil {
			return err
		}
		if err := writable(current.Standing); err != nil {
			return err
		}
		on := int64(0)
		if p.settings.On {
			on = 1
		}
		changed, err := q.SetBlogMailSettings(ctx, storedb.SetBlogMailSettingsParams{
			MailOn: on, MailFormat: p.settings.Format.String(), MailLength: p.settings.Length.String(),
			MailHoldMinutes: int64(p.settings.Hold.Minutes()), MailPostal: p.settings.Postal.String(), ID: row.ID,
		})
		if err != nil {
			return fmt.Errorf("a blog's newsletter settings cannot be saved in the database: %w", err)
		}
		if changed != 1 {
			return &NotFoundError{}
		}
		// The blog's pages show the subscribe form by the switch, so a
		// page a browser keeps changes with it.
		if on != row.MailOn {
			if err := q.SetBlogChangedAt(ctx, storedb.SetBlogChangedAtParams{ChangedAt: n.d.Clock().UnixMilli(), ID: row.ID}); err != nil {
				return fmt.Errorf("when a blog's pages changed cannot be stored in the database: %w", err)
			}
		}
		return n.saveReplyTo(ctx, q, ops, row.ID, p.replyTo)
	})
}

// saveReplyTo makes addr, the zero Address for none, the reply-to address
// of the blog blogID, as Save says.
func (n *Newsletter) saveReplyTo(ctx context.Context, q *storedb.Queries, ops *opLog, blogID int64, addr mailkit.Address) error {
	cur, has, err := n.replyTo(ctx, q, blogID)
	if err != nil {
		return err
	}
	if addr.IsZero() {
		if err := q.DeleteBlogReplyTo(ctx, blogID); err != nil {
			return fmt.Errorf("a blog's reply-to address cannot be deleted from the database: %w", err)
		}
		return nil
	}
	now := n.d.Clock()
	same := has && cur.addr.Fold() == addr.Fold()
	if same && cur.confirmed {
		return nil
	}
	if !same {
		sealed, err := n.d.Keyring.Seal([]byte(addr.String()), ReplyToField().Assoc(blogID))
		if err != nil {
			return fmt.Errorf("a reply-to address cannot be sealed: %w", err)
		}
		if err := q.SetBlogReplyTo(ctx, storedb.SetBlogReplyToParams{
			BlogID: blogID, Address: sealed,
			ExpiresAt: sql.NullInt64{Int64: now.Add(ReplyToLinkLife).UnixMilli(), Valid: true},
		}); err != nil {
			return fmt.Errorf("a blog's reply-to address cannot be stored in the database: %w", err)
		}
	}
	// The window decides whether a link goes, for an address that waits as
	// for a new one: a link that was held back goes once the window has
	// passed, and the one that was sent is left working until then.
	lookup := n.d.Keys.AddressLookup(addr)
	w, err := openWindow(ctx, q, mail.WindowReplyTo, lookup, now)
	if err != nil {
		return err
	}
	if w.admits() {
		w.take()
		if err := n.d.Mail.queue(ctx, q, ops, OutboxMessage{
			Kind: mail.KindReplyToConfirm, Blog: blogID, Detail: hex.EncodeToString(lookup),
		}); err != nil {
			return err
		}
	}
	return w.store(ctx, q, now)
}
