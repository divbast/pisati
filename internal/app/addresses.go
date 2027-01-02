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

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/mailkit"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// FieldEmail is the email address a form of the account's email page
// gives.
const FieldEmail Field = "email"

// reportedMsg is what the operator's log is told of a change of an
// account's address that its report link reported.
const reportedMsg = "an email change was reported"

// The kinds of address change, as the database spells them.
const (
	changeAdd    = "add"
	changeChange = "change"
	changeRemove = "remove"
)

// AddressView is what the account's email page shows: Current, the
// account's confirmed address, "" for none, and Confirmed, when it was
// confirmed; Pending, the address a change waits to move to until its
// link is opened, "" for none; and Ask, what a change asks for beside a
// recent sign-in.
type AddressView struct {
	Current, Pending string
	Confirmed        time.Time
	Ask              FactorAsk
}

// ChangeForm is the form that adds or changes the account's address:
// Address, as it was typed, and Current, the second factor, as
// FactorAskOf says the account gives it.
type ChangeForm struct {
	Address string
	Current Current
}

// AddressAnswer is what asking to add or change the account's address
// came to: *AddressSent and *AddressUnchanged get the same answer, which
// tells nothing of whether the address is taken; *AddressTooMany says the
// account has asked for too many confirmation links today. Each is a
// pointer type, so a value of the struct alone is no AddressAnswer.
//
//sumtype:decl
type AddressAnswer interface {
	addressAnswer()
}

// AddressSent is a request that may have sent mail: a confirmation link
// to a new address, or a notice to the account that holds it already.
type AddressSent struct{}

// AddressUnchanged is a request for the address the account has already,
// which sends nothing.
type AddressUnchanged struct{}

// AddressTooMany is a request past mail.WindowChange's limit, which
// changes nothing and sends nothing.
type AddressTooMany struct{}

func (*AddressSent) addressAnswer()      {}
func (*AddressUnchanged) addressAnswer() {}
func (*AddressTooMany) addressAnswer()   {}

// Each variant is an AddressAnswer as a pointer, and only as one.
var (
	_ AddressAnswer = (*AddressSent)(nil)
	_ AddressAnswer = (*AddressUnchanged)(nil)
	_ AddressAnswer = (*AddressTooMany)(nil)
)

// ConfirmView is what the page of an address's confirmation link shows:
// the address it confirms.
type ConfirmView struct {
	Address string
}

// AddressesDeps is what NewAddresses builds Addresses from. MailOn is
// whether the site sends mail; with it off, only Store is needed, and
// Addresses shows no page and confirms no link. With it on, each other
// field is required: the use cases whose sessions, second factors,
// passkeys and security log it goes through; Keyring, which seals each
// address; Keys, which look addresses and accounts up; Mail, which queues
// its messages; Clock; Rand, which change IDs are drawn from; and Log,
// the operator's log.
type AddressesDeps struct {
	MailOn   bool
	Store    *store.Store
	Sessions *Sessions
	SignIn   *SignIn
	Passkeys *Passkeys
	Log      *SecurityLog
	Keyring  *crypto.Keyring
	Keys     MailKeys
	Mail     MailQueue
	Clock    func() time.Time
	Rand     io.Reader
	Logger   *slog.Logger
}

// Addresses lets an account add, change and remove its email address,
// and confirms and reports changes by the links mailed for them.
//
// A change follows OWASP's process for an account with a second factor:
// a recent sign-in (sensitive), and the second factor at the change
// itself, as checkSecondFactor checks it. The new address waits as
// pending, the address in use staying in use, until the link mailed to it
// is opened and its page's button pressed; the old address, if any, is
// told, with a link that reports the change. Every request does the same
// database work up to its answer: one write transaction that upserts the
// account's change window and the address's taken window, whoever holds
// the address, so that neither the answer nor its work tells whether
// another account holds it; that account is told instead, at most once a
// day. Its methods are safe for concurrent use. The zero Addresses has no
// database: its methods return an error.
type Addresses struct {
	d AddressesDeps
}

// NewAddresses returns the Addresses d describes, or an error naming
// each of d's fields that is missing.
func NewAddresses(d AddressesDeps) (*Addresses, error) {
	var errs []error
	if d.Store.DB() == nil {
		errs = append(errs, errors.New("app.NewAddresses was given a store that store.Open did not return, "+bug))
	}
	if d.MailOn {
		for _, c := range []struct {
			missing bool
			what    string
		}{
			{d.Sessions.Made() != nil, "Sessions that NewSessions made"},
			{d.SignIn.Made() != nil, "a SignIn that NewSignIn made"},
			{d.Passkeys == nil, "Passkeys"},
			{d.Log.Made() != nil, "a SecurityLog that NewSecurityLog made"},
			{d.Keyring == nil, "keyring"},
			{d.Keys.lookup == nil, "mail keys"},
			{!d.Mail.on, "mail queue that queues"},
			{d.Clock == nil, "clock"},
			{d.Rand == nil, "random source"},
			{d.Logger == nil, "logger"},
		} {
			if c.missing {
				errs = append(errs, fmt.Errorf("app.NewAddresses was given no %s, %s", c.what, bug))
			}
		}
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &Addresses{d: d}, nil
}

// Made returns nil for Addresses that NewAddresses made, and an error for
// any other, the zero Addresses and a nil one among them.
func (a *Addresses) Made() error {
	if a == nil || a.d.Store == nil {
		return errors.New("app.Addresses was used without app.NewAddresses, " + bug)
	}
	return nil
}

// MailOn reports whether the site sends mail, and so whether the email
// page and its links are offered.
func (a *Addresses) MailOn() bool {
	return a != nil && a.d.MailOn
}

// page returns nil when s may see the email page: mail is on, and its
// account is not waiting to be approved or set up. Mail off is
// *NotFoundError; a pending account is *ForbiddenError; the zero Session is
// *UnauthenticatedError.
func (a *Addresses) page(s Session) error {
	if err := a.Made(); err != nil {
		return err
	}
	if !a.d.MailOn {
		return &NotFoundError{}
	}
	if _, ok := s.User(); !ok {
		return &UnauthenticatedError{}
	}
	return mayHaveAddress(s.Account().State)
}

// mayHaveAddress returns nil for an account in state st that may have an
// address, active or disabled, and *ForbiddenError for a pending one.
func mayHaveAddress(st account.State) error {
	switch st {
	case account.StateActive, account.StateDisabled:
		return nil
	case account.StatePending:
		return &ForbiddenError{}
	}
	return fmt.Errorf("an account has the state %d, which app.Addresses does not know, %s", st, bug)
}

// Show returns what the email page of s's account shows. A pending change
// whose link has ended shows as none. It returns page's errors.
func (a *Addresses) Show(ctx context.Context, s Session) (AddressView, error) {
	if err := a.page(s); err != nil {
		return AddressView{}, err
	}
	user, _ := s.User()
	v := AddressView{Ask: FactorAskOf(s.Account())}
	q := a.d.Store.Queries()
	cur, ok, err := a.current(ctx, q, user)
	if err != nil {
		return AddressView{}, err
	}
	if ok {
		v.Current, v.Confirmed = cur.addr.String(), cur.confirmed
	}
	p, err := q.PendingAddressChange(ctx, int64(user))
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return v, nil
	case err != nil:
		return AddressView{}, fmt.Errorf("an account's pending address change cannot be read from the database: %w", err)
	}
	if a.d.Clock().UnixMilli() < p.ConfirmBy {
		addr, err := a.open(p.NewAddress, NewAddressField().Assoc(p.ID))
		if err != nil {
			return AddressView{}, err
		}
		v.Pending = addr.String()
	}
	return v, nil
}

// currentAddress is an account's confirmed address: the address, opened,
// its keyed hash, and when it was confirmed.
type currentAddress struct {
	addr      mailkit.Address
	lookup    []byte
	confirmed time.Time
}

// current returns the confirmed address of user, opened, and true; or
// false when it has none.
func (a *Addresses) current(ctx context.Context, q *storedb.Queries, user auth.UserID) (currentAddress, bool, error) {
	row, err := q.AccountAddress(ctx, int64(user))
	if errors.Is(err, sql.ErrNoRows) {
		return currentAddress{}, false, nil
	}
	if err != nil {
		return currentAddress{}, false, fmt.Errorf("an account's address cannot be read from the database: %w", err)
	}
	addr, err := a.open(row.Address, AccountAddressField().Assoc(int64(user)))
	if err != nil {
		return currentAddress{}, false, err
	}
	return currentAddress{addr: addr, lookup: row.Lookup, confirmed: time.UnixMilli(row.ConfirmedAt).UTC()}, true, nil
}

// open opens sealed, an address sealed for assoc, and parses it.
func (a *Addresses) open(sealed, assoc []byte) (mailkit.Address, error) {
	return openAddress(a.d.Keyring, sealed, assoc)
}

// shownAddress returns, through q, the address of the account user that
// an export or the admin panel shows at now, still sealed, with what it
// is sealed for: its confirmed address, and true; or, when it has none,
// the one a change that adds or changes it and has not run out waits to
// confirm, and false; ok is false for none.
func shownAddress(ctx context.Context, q *storedb.Queries, user auth.UserID, now time.Time) (sealed, assoc []byte,
	confirmed, ok bool, err error,
) {
	switch row, err := q.AccountAddress(ctx, int64(user)); {
	case err == nil:
		return row.Address, AccountAddressField().Assoc(int64(user)), true, true, nil
	case !errors.Is(err, sql.ErrNoRows):
		return nil, nil, false, false, fmt.Errorf("the account's address cannot be read from the database: %w", err)
	}
	change, err := q.PendingAddressChange(ctx, int64(user))
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return nil, nil, false, false, nil
	case err != nil:
		return nil, nil, false, false, fmt.Errorf("the account's address change cannot be read from the database: %w", err)
	case change.Kind == changeRemove || now.UnixMilli() >= change.ConfirmBy:
		return nil, nil, false, false, nil
	}
	return change.NewAddress, NewAddressField().Assoc(change.ID), false, true, nil
}

// openAddress opens sealed, an address sealed for assoc under keys, and
// parses it.
func openAddress(keys *crypto.Keyring, sealed, assoc []byte) (mailkit.Address, error) {
	plain, err := keys.Open(sealed, assoc)
	if err != nil {
		return mailkit.Address{}, fmt.Errorf("an address in the database cannot be opened: %w", err)
	}
	defer clear(plain)
	addr, err := mailkit.ParseAddress(string(plain))
	if err != nil {
		return mailkit.Address{}, fmt.Errorf("an address in the database is not one, %s: %w", bug, err)
	}
	return addr, nil
}

// seal seals addr for assoc.
func (a *Addresses) seal(addr mailkit.Address, assoc []byte) ([]byte, error) {
	sealed, err := a.d.Keyring.Seal([]byte(addr.String()), assoc)
	if err != nil {
		return nil, fmt.Errorf("an address cannot be sealed: %w", err)
	}
	return sealed, nil
}

// userLookup returns the keyed hash an account's windows are counted by:
// its public ID's.
func (a *Addresses) userLookup(acct account.Account) []byte {
	return a.d.Keys.Lookup(LookupUser, []byte(acct.PublicID.String()))
}

// Change asks to add or change the address of s's account to in.Address,
// once in.Current, its second factor, is right, as checkSecondFactor
// checks it, from the browser whose device cookie is device. It returns:
//   - page's errors, and sensitive's: *StepUpRequiredError for a session that
//     has not signed in recently;
//   - *InvalidError of FieldEmail with Malformed for an address
//     mailkit.ParseAddress refuses, before the factor is looked at;
//   - the factor's answers: *InvalidError of FieldCurrentCode or FieldPasskey
//     with Wrong, committing that failure alone, and *RateLimitedError;
//   - otherwise, after one write transaction that upserts the account's
//     change window and the address's taken window in every case: an
//     *AddressTooMany past the change window, changing nothing; else, as
//     mail.PlanChange decides, *AddressSent for a new address, now
//     pending in place of any other pending change, with its confirmation
//     queued, and a notice to the old address, with a report link;
//     *AddressSent for an address another account holds, which is pending
//     all the same, with the old address told as for a new address, but no
//     confirmation, so that it never confirms, and whose holder is told,
//     once a day at most; and *AddressUnchanged for the account's own
//     address.
func (a *Addresses) Change(ctx context.Context, s Session, in ChangeForm, device DeviceCookie) (AddressAnswer, error) {
	if err := a.page(s); err != nil {
		return nil, err
	}
	if err := sensitive(s, a.d.Clock()); err != nil {
		return nil, err
	}
	proposed, err := mailkit.ParseAddress(in.Address)
	if err != nil {
		return nil, &InvalidError{Field: FieldEmail, Reason: Malformed}
	}
	pr, err := checkSecondFactor(ctx, a.d.SignIn, a.d.Passkeys, s.Account(), in.Current, device)
	if err != nil {
		return nil, err
	}
	var answer AddressAnswer
	err = changeWith(ctx, a.d.Store, a.d.SignIn, s, pr, device, guardAddress,
		func(q *storedb.Queries, ops *opLog, now account.Account) error {
			var err error
			answer, err = a.change(ctx, q, ops, now, proposed)
			return err
		})
	if err != nil {
		return nil, err
	}
	return answer, nil
}

// guardAddress refuses a change of the address of acct, as the change's
// transaction reads it, when it may not have one.
func guardAddress(acct account.Account) error {
	return mayHaveAddress(acct.State)
}

// change makes the change Change asks for of acct's address to proposed,
// through q, once the factor holds.
func (a *Addresses) change(ctx context.Context, q *storedb.Queries, ops *opLog, acct account.Account,
	proposed mailkit.Address,
) (AddressAnswer, error) {
	f, err := a.changeFacts(ctx, q, acct, proposed)
	if err != nil {
		return nil, err
	}
	if !f.admitted {
		return &AddressTooMany{}, nil
	}
	switch p := f.plan.(type) {
	case mail.ConfirmNew:
		id, err := a.pending(ctx, q, acct.ID, proposed, f.lookup, f.old, f.now)
		if err != nil {
			return nil, err
		}
		if err := a.d.Mail.queue(ctx, q, ops, OutboxMessage{Kind: mail.KindAddressConfirm, Change: id}); err != nil {
			return nil, err
		}
		if p.NotifyOld {
			if err := a.d.Mail.queue(ctx, q, ops, OutboxMessage{Kind: mail.KindAddressChanging, Change: id}); err != nil {
				return nil, err
			}
		}
		return &AddressSent{}, nil
	case mail.TellTaken:
		// Another account's address waits as the account's pending one all
		// the same, and its old address is told, so that neither the page
		// nor the old inbox tells it apart from an address no one holds.
		// No confirmation is sent, so its row never has the link that
		// confirms it, and it ends as any pending change does.
		id, err := a.pending(ctx, q, acct.ID, proposed, f.lookup, f.old, f.now)
		if err != nil {
			return nil, err
		}
		if f.old != nil {
			if err := a.d.Mail.queue(ctx, q, ops, OutboxMessage{Kind: mail.KindAddressChanging, Change: id}); err != nil {
				return nil, err
			}
		}
		if f.tell {
			if err := a.d.Mail.queue(ctx, q, ops, OutboxMessage{Kind: mail.KindAddressTaken, User: f.holder}); err != nil {
				return nil, err
			}
		}
		return &AddressSent{}, nil
	case mail.Unchanged:
		return &AddressUnchanged{}, nil
	default:
		return nil, fmt.Errorf("mail.PlanChange gave %T, which app does not know, %s", f.plan, bug)
	}
}

// addressChangeFacts is what a change of an account's address is decided
// on, as changeFacts gathers it: the time; whether the account's window
// admitted the change; the proposed address's keyed hash; the account's
// current address, nil for none; the plan; the account holding the
// proposed address; and whether its window lets a notice go to it.
type addressChangeFacts struct {
	now      time.Time
	admitted bool
	lookup   []byte
	old      *mailkit.Address
	plan     mail.Plan
	holder   auth.UserID
	tell     bool
}

// changeFacts gathers, through q, the facts change decides on, and writes
// both windows: the account's, which counts the change when it admits
// it, and the proposed address's, which is written for every request and
// counts only a notice it lets go to the holder.
func (a *Addresses) changeFacts(ctx context.Context, q *storedb.Queries, acct account.Account,
	proposed mailkit.Address,
) (addressChangeFacts, error) {
	f := addressChangeFacts{now: a.d.Clock()}
	changes, err := openWindow(ctx, q, mail.WindowChange, a.userLookup(acct), f.now)
	if err != nil {
		return addressChangeFacts{}, err
	}
	f.admitted = changes.admits()
	if f.admitted {
		changes.take()
	}
	if err := changes.store(ctx, q, f.now); err != nil {
		return addressChangeFacts{}, err
	}
	f.lookup = a.d.Keys.AddressLookup(proposed)
	cur, hasCurrent, err := a.current(ctx, q, acct.ID)
	if err != nil {
		return addressChangeFacts{}, err
	}
	if hasCurrent {
		f.old = &cur.addr
	}
	var owner mail.Owner
	if owner, f.holder, err = ownerOf(ctx, q, f.lookup, acct.ID); err != nil {
		return addressChangeFacts{}, err
	}
	f.plan = mail.PlanChange(cur.addr, proposed, owner)
	_, taken := f.plan.(mail.TellTaken)
	tries, err := openWindow(ctx, q, mail.WindowTaken, f.lookup, f.now)
	if err != nil {
		return addressChangeFacts{}, err
	}
	f.tell = tries.admits()
	if taken && f.admitted && f.tell {
		tries.take()
	}
	if err := tries.store(ctx, q, f.now); err != nil {
		return addressChangeFacts{}, err
	}
	return f, nil
}

// ownerOf returns who holds the address whose keyed hash is lookup, as
// the account user asks for it, with the account holding it.
func ownerOf(ctx context.Context, q *storedb.Queries, lookup []byte, user auth.UserID) (mail.Owner, auth.UserID, error) {
	holder, err := q.AccountByAddress(ctx, lookup)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return mail.OwnerNone, 0, nil
	case err != nil:
		return 0, 0, fmt.Errorf("who holds an address cannot be read from the database: %w", err)
	case auth.UserID(holder) == user:
		return mail.OwnerSelf, user, nil
	}
	return mail.OwnerOther, auth.UserID(holder), nil
}

// pending stores proposed, whose keyed hash is lookup, as the pending
// change of user's address, from old, nil for none, in place of any
// change that waited before, whose messages go with it, and returns its
// ID.
func (a *Addresses) pending(ctx context.Context, q *storedb.Queries, user auth.UserID, proposed mailkit.Address,
	lookup []byte, old *mailkit.Address, now time.Time,
) (int64, error) {
	if err := cancelPending(ctx, q, user); err != nil {
		return 0, err
	}
	kind := changeAdd
	if old != nil {
		kind = changeChange
	}
	return a.insertChange(ctx, q, storedb.InsertAddressChangeParams{
		UserID: int64(user), Kind: kind, NewLookup: lookup, CreatedAt: now.UnixMilli(),
		ConfirmBy: now.Add(AddressLinkLife).UnixMilli(), ReportBy: now.Add(ReportLinkLife).UnixMilli(),
	}, &proposed, old)
}

// insertChange stores the change p describes, with a public ID drawn
// here, and its addresses, to and from, nil for none, sealed for its row,
// and returns its ID.
func (a *Addresses) insertChange(ctx context.Context, q *storedb.Queries, p storedb.InsertAddressChangeParams,
	to, from *mailkit.Address,
) (int64, error) {
	var b [16]byte
	if _, err := io.ReadFull(a.d.Rand, b[:]); err != nil {
		return 0, fmt.Errorf("the %d random bytes of an address change's public ID cannot be read: %w", len(b), err)
	}
	public, err := account.NewPublicID(b)
	if err != nil {
		return 0, fmt.Errorf("an address change's public ID cannot be made: %w", err)
	}
	p.PublicID = public.String()
	id, err := q.InsertAddressChange(ctx, p)
	if err != nil {
		return 0, fmt.Errorf("an address change cannot be stored in the database: %w", err)
	}
	var seal storedb.SealAddressChangeParams
	seal.ID = id
	if to != nil {
		if seal.NewAddress, err = a.seal(*to, NewAddressField().Assoc(id)); err != nil {
			return 0, err
		}
	}
	if from != nil {
		if seal.OldAddress, err = a.seal(*from, OldAddressField().Assoc(id)); err != nil {
			return 0, err
		}
	}
	if err := q.SealAddressChange(ctx, seal); err != nil {
		return 0, fmt.Errorf("an address change's addresses cannot be stored in the database: %w", err)
	}
	return id, nil
}

// Remove removes the address of s's account, once cur, its second factor,
// is right, as Change checks it: the removed address is told, with a link
// that reports the removal, any change that waits is cancelled, every
// blog subscription the account holds as a member ends, and
// address-removed is recorded, which raises its notice. An account with no
// address is left as it is, and cur is not checked, so that a form sent
// twice uses up no second code. It returns page's errors, sensitive's and
// the factor's, as Change does.
func (a *Addresses) Remove(ctx context.Context, s Session, cur Current, device DeviceCookie) error {
	if err := a.page(s); err != nil {
		return err
	}
	if err := sensitive(s, a.d.Clock()); err != nil {
		return err
	}
	if _, ok, err := a.current(ctx, a.d.Store.Queries(), s.Account().ID); err != nil || !ok {
		return err
	}
	pr, err := checkSecondFactor(ctx, a.d.SignIn, a.d.Passkeys, s.Account(), cur, device)
	if err != nil {
		return err
	}
	return changeWith(ctx, a.d.Store, a.d.SignIn, s, pr, device, guardAddress,
		func(q *storedb.Queries, ops *opLog, acct account.Account) error {
			old, ok, err := a.current(ctx, q, acct.ID)
			if err != nil || !ok {
				return err
			}
			if err := cancelPending(ctx, q, acct.ID); err != nil {
				return err
			}
			if err := dropAddress(ctx, q, acct.ID); err != nil {
				return err
			}
			now := a.d.Clock()
			id, err := a.insertChange(ctx, q, storedb.InsertAddressChangeParams{
				UserID: int64(acct.ID), Kind: changeRemove, CreatedAt: now.UnixMilli(), ConfirmBy: now.UnixMilli(),
				ReportBy: now.Add(ReportLinkLife).UnixMilli(), ConfirmedAt: sql.NullInt64{Int64: now.UnixMilli(), Valid: true},
			}, nil, &old.addr)
			if err != nil {
				return err
			}
			if err := a.d.Mail.queue(ctx, q, ops, OutboxMessage{Kind: mail.KindAddressRemoved, Change: id}); err != nil {
				return err
			}
			return a.d.Log.in(q, ops).record(ctx, acct.ID, Event{
				At: now, Kind: EventAddressRemoved, Actor: ActorAccount, Agent: s.Agent(),
			})
		})
}

// confirmable returns the change the confirmation link whose token is
// token confirms, if it still may be at now: mail is on, the token is
// one, its change waits, its link has not ended, and its account may have
// an address; else false.
func (a *Addresses) confirmable(ctx context.Context, q *storedb.Queries, token string, now time.Time) (storedb.AddressChangeRow,
	bool, error,
) {
	if !a.d.MailOn {
		return storedb.AddressChangeRow{}, false, nil
	}
	t, ok := auth.ParseToken(token)
	if !ok {
		return storedb.AddressChangeRow{}, false, nil
	}
	d := t.Digest()
	row, err := q.AddressChangeByConfirmToken(ctx, d[:])
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return storedb.AddressChangeRow{}, false, nil
	case err != nil:
		return storedb.AddressChangeRow{}, false, fmt.Errorf("an address change cannot be read from the database: %w", err)
	}
	ch := storedb.AddressChangeRow(row)
	// The query does not hold the link's end: it is checked here.
	if ch.ConfirmedAt.Valid || len(ch.NewAddress) == 0 || now.UnixMilli() >= ch.ConfirmBy {
		return storedb.AddressChangeRow{}, false, nil
	}
	st, err := stateOf(ctx, q, ch.UserID)
	if err != nil {
		return storedb.AddressChangeRow{}, false, err
	}
	err = mayHaveAddress(st)
	if _, pending := errors.AsType[*ForbiddenError](err); pending {
		return storedb.AddressChangeRow{}, false, nil
	}
	if err != nil {
		return storedb.AddressChangeRow{}, false, err
	}
	same, err := a.fromCurrent(ctx, q, ch)
	if err != nil || !same {
		return storedb.AddressChangeRow{}, false, err
	}
	return ch, true, nil
}

// fromCurrent reports whether the account's address is still the one the
// change ch was asked from: none for an add. A change asked from an
// address the account no longer has does not confirm.
func (a *Addresses) fromCurrent(ctx context.Context, q *storedb.Queries, ch storedb.AddressChangeRow) (bool, error) {
	cur, has, err := a.current(ctx, q, auth.UserID(ch.UserID))
	if err != nil {
		return false, err
	}
	if len(ch.OldAddress) == 0 || !has {
		return len(ch.OldAddress) == 0 && !has, nil
	}
	old, err := a.open(ch.OldAddress, OldAddressField().Assoc(ch.ID))
	if err != nil {
		return false, err
	}
	return old.Fold() == cur.addr.Fold(), nil
}

// cancelPending cancels the change of user's address that waits, if any,
// with the messages that wait about it.
func cancelPending(ctx context.Context, q *storedb.Queries, user auth.UserID) error {
	if _, err := q.DeletePendingAddressChange(ctx, int64(user)); err != nil {
		return fmt.Errorf("an account's pending address change cannot be deleted from the database: %w", err)
	}
	return nil
}

// stateOf returns the state of the account id.
func stateOf(ctx context.Context, q *storedb.Queries, id int64) (account.State, error) {
	r, ok, err := mailAccount(ctx, q, id)
	if err != nil {
		return 0, err
	}
	if !ok {
		return account.StatePending, nil
	}
	return r.state, nil
}

// CheckConfirm returns what the page of the confirmation link whose
// token is token shows, and true; or false when the link does not work:
// mail is off, or it is wrong, used, ended or its change gone, or the
// account's address is no longer the one the change was asked from. It
// reads
// once, and changes nothing, so that a GET of the link, as a mail
// client's scanner makes, leaves it working.
func (a *Addresses) CheckConfirm(ctx context.Context, token string) (ConfirmView, bool, error) {
	if err := a.Made(); err != nil || !a.d.MailOn {
		return ConfirmView{}, false, err
	}
	ch, ok, err := a.confirmable(ctx, a.d.Store.Queries(), token, a.d.Clock())
	if err != nil || !ok {
		return ConfirmView{}, false, err
	}
	addr, err := a.open(ch.NewAddress, NewAddressField().Assoc(ch.ID))
	if err != nil {
		return ConfirmView{}, false, err
	}
	return ConfirmView{Address: addr.String()}, true, nil
}

// Confirm confirms the change the confirmation link whose token is token
// names, as its page's button asks: the address becomes the account's,
// confirmed now, and address-added or address-changed is recorded, which
// raises its notice. It returns what the page then shows, and true; or
// false, changing nothing, when the link does not work, as CheckConfirm
// says, or another account has confirmed the address since it was asked
// for.
func (a *Addresses) Confirm(ctx context.Context, token string) (ConfirmView, bool, error) {
	if err := a.Made(); err != nil || !a.d.MailOn {
		return ConfirmView{}, false, err
	}
	var v ConfirmView
	var done bool
	err := inTx(ctx, a.d.Store, func(q *storedb.Queries, ops *opLog) error {
		now := a.d.Clock()
		ch, ok, err := a.confirmable(ctx, q, token, now)
		if err != nil || !ok {
			return err
		}
		user := auth.UserID(ch.UserID)
		if owner, _, err := ownerOf(ctx, q, ch.NewLookup, user); err != nil {
			return err
		} else if owner == mail.OwnerOther {
			return nil
		}
		n, err := q.ConfirmAddressChange(ctx, storedb.ConfirmAddressChangeParams{ID: ch.ID, ConfirmedAt: sql.NullInt64{
			Int64: now.UnixMilli(), Valid: true,
		}})
		if err != nil {
			return fmt.Errorf("an address change cannot be confirmed in the database: %w", err)
		}
		if n == 0 {
			return nil
		}
		addr, err := a.open(ch.NewAddress, NewAddressField().Assoc(ch.ID))
		if err != nil {
			return err
		}
		if err := a.setAddress(ctx, q, user, addr, ch.NewLookup, now); err != nil {
			return err
		}
		kind := EventAddressChanged
		if ch.Kind == changeAdd {
			kind = EventAddressAdded
		}
		if err := a.d.Log.in(q, ops).record(ctx, user, Event{At: now, Kind: kind, Actor: ActorAccount}); err != nil {
			return err
		}
		v, done = ConfirmView{Address: addr.String()}, true
		return nil
	})
	if err != nil {
		return ConfirmView{}, false, err
	}
	return v, done, nil
}

// setAddress stores addr, whose keyed hash is lookup, as user's confirmed
// address, confirmed at now.
func (a *Addresses) setAddress(ctx context.Context, q *storedb.Queries, user auth.UserID, addr mailkit.Address, lookup []byte,
	now time.Time,
) error {
	sealed, err := a.seal(addr, AccountAddressField().Assoc(int64(user)))
	if err != nil {
		return err
	}
	if err := q.SetAccountAddress(ctx, storedb.SetAccountAddressParams{
		UserID: int64(user), Address: sealed, Lookup: lookup, ConfirmedAt: now.UnixMilli(),
	}); err != nil {
		return fmt.Errorf("an account's address cannot be stored in the database: %w", err)
	}
	return nil
}

// reportAftermath does, through q, what Report does always once the
// reported change ch of the account user, whose public ID is public, is
// ended and undone: it cancels any other change that waits and ends
// every change confirmed after ch, signs every session and browser of
// the account out, records address-reported and mails each active owner
// and admin with a confirmed address, the account itself excepted.
func (a *Addresses) reportAftermath(ctx context.Context, q *storedb.Queries, ops *opLog, user auth.UserID,
	public account.PublicID, ch storedb.AddressChangeRow, now time.Time,
) error {
	// A request made since, by whoever made the reported change, must
	// not bring it back, nor may a change made since: its report link
	// went to an address the reported change gave the account.
	if err := cancelPending(ctx, q, user); err != nil {
		return err
	}
	if _, err := q.EndLaterAddressChanges(ctx, storedb.EndLaterAddressChangesParams{
		UserID: ch.UserID, ID: ch.ID, EndedAt: sql.NullInt64{Int64: now.UnixMilli(), Valid: true},
	}); err != nil {
		return fmt.Errorf("an account's later address changes cannot be ended in the database: %w", err)
	}
	if _, err := a.d.Sessions.endAll(ctx, q, ops, user, public, endSignedOutEverywhere); err != nil {
		return err
	}
	if err := revokeDevices(ctx, q, user, DeviceCookie{}); err != nil {
		return err
	}
	if err := a.d.Log.in(q, ops).record(ctx, user, Event{At: now, Kind: EventAddressReported, Actor: ActorAccount}); err != nil {
		return err
	}
	admins, err := q.PrivilegedWithAddress(ctx, int64(user))
	if err != nil {
		return fmt.Errorf("the site's admins cannot be read from the database: %w", err)
	}
	for _, id := range admins {
		if err := a.d.Mail.queue(ctx, q, ops, OutboxMessage{
			Kind: mail.KindAddressReported, User: auth.UserID(id), Change: ch.ID,
		}); err != nil {
			return err
		}
	}
	return nil
}

// reportable returns the change the report link whose token is token
// reports, if it still may be at now: mail is on, the token is one, its
// link has not ended nor been used, and no report has ended its change;
// else false.
func (a *Addresses) reportable(ctx context.Context, q *storedb.Queries, token string, now time.Time) (storedb.AddressChangeRow,
	bool, error,
) {
	if !a.d.MailOn {
		return storedb.AddressChangeRow{}, false, nil
	}
	t, ok := auth.ParseToken(token)
	if !ok {
		return storedb.AddressChangeRow{}, false, nil
	}
	d := t.Digest()
	row, err := q.AddressChangeByReportToken(ctx, d[:])
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return storedb.AddressChangeRow{}, false, nil
	case err != nil:
		return storedb.AddressChangeRow{}, false, fmt.Errorf("an address change cannot be read from the database: %w", err)
	}
	ch := storedb.AddressChangeRow(row)
	// A change a report has ended, its own or an earlier change's, is no
	// longer the account's history: its link must not bring it back.
	if now.UnixMilli() >= ch.ReportBy || ch.EndedAt.Valid {
		return storedb.AddressChangeRow{}, false, nil
	}
	return ch, true, nil
}

// CheckReport reports whether the report link whose token is token
// works, as Report takes it. It reads once, and changes nothing.
func (a *Addresses) CheckReport(ctx context.Context, token string) (bool, error) {
	if err := a.Made(); err != nil || !a.d.MailOn {
		return false, err
	}
	_, ok, err := a.reportable(ctx, a.d.Store.Queries(), token, a.d.Clock())
	return ok, err
}

// Report undoes the change the report link whose token is token names,
// as its page's button asks, and reports whether it did: false, changing
// nothing, when the link does not work. A change that still waits is
// cancelled; one confirmed, within the link's life, is undone: the old
// address, if any, is the account's again, unless another account holds
// it now, and the new one goes. Then, always, any other change that waits
// is cancelled, every change confirmed after it is ended, so that its
// report link no longer works, every session and every
// browser of the account is signed out, address-reported is recorded, and
// each active owner and admin with a confirmed address, the account
// itself excepted, is mailed. The link then works no more.
func (a *Addresses) Report(ctx context.Context, token string) (bool, error) {
	if err := a.Made(); err != nil || !a.d.MailOn {
		return false, err
	}
	var done bool
	var public account.PublicID
	err := inTx(ctx, a.d.Store, func(q *storedb.Queries, ops *opLog) error {
		now := a.d.Clock()
		ch, ok, err := a.reportable(ctx, q, token, now)
		if err != nil || !ok {
			return err
		}
		user := auth.UserID(ch.UserID)
		acct, ok, err := mailAccount(ctx, q, ch.UserID)
		if err != nil || !ok {
			return err
		}
		if public, ok = account.ParsePublicID(acct.account.PublicID); !ok {
			return fmt.Errorf("an account in the database has a public ID that is not one, %s", bug)
		}
		n, err := q.EndAddressChange(ctx, storedb.EndAddressChangeParams{
			ID: ch.ID, EndedAt: sql.NullInt64{Int64: now.UnixMilli(), Valid: true},
		})
		if err != nil {
			return fmt.Errorf("an address change cannot be ended in the database: %w", err)
		}
		if n == 0 {
			return nil
		}
		if ch.ConfirmedAt.Valid {
			if err := a.undo(ctx, q, user, ch, now); err != nil {
				return err
			}
		}
		if err := a.reportAftermath(ctx, q, ops, user, public, ch, now); err != nil {
			return err
		}
		done = true
		return nil
	})
	if err != nil {
		return false, err
	}
	if done {
		a.d.Logger.InfoContext(ctx, reportedMsg, "account", public.String())
	}
	return done, nil
}

// undo undoes ch, a confirmed change of user's address: its old address,
// if any, is the account's again, unless another account holds it now;
// any other address goes, and with none left every blog subscription the
// account holds as a member ends.
func (a *Addresses) undo(ctx context.Context, q *storedb.Queries, user auth.UserID, ch storedb.AddressChangeRow,
	now time.Time,
) error {
	if len(ch.OldAddress) > 0 {
		old, err := a.open(ch.OldAddress, OldAddressField().Assoc(ch.ID))
		if err != nil {
			return err
		}
		lookup := a.d.Keys.AddressLookup(old)
		owner, _, err := ownerOf(ctx, q, lookup, user)
		if err != nil {
			return err
		}
		// An old address another account has added since stays theirs: the
		// reporter disowned the new one, and is left with none.
		if owner != mail.OwnerOther {
			return a.setAddress(ctx, q, user, old, lookup, now)
		}
	}
	return dropAddress(ctx, q, user)
}

// dropAddress deletes the address of user, and with it every blog
// subscription user holds as a member: a member's subscription ends with
// the address it reaches.
func dropAddress(ctx context.Context, q *storedb.Queries, user auth.UserID) error {
	if _, err := q.DeleteAccountAddress(ctx, int64(user)); err != nil {
		return fmt.Errorf("an account's address cannot be deleted from the database: %w", err)
	}
	return endMemberSubscriptions(ctx, q, user)
}

// endMemberSubscriptions deletes every blog subscription user holds as a
// member.
func endMemberSubscriptions(ctx context.Context, q *storedb.Queries, user auth.UserID) error {
	if _, err := q.DeleteMemberSubscriptions(ctx, sql.NullInt64{Int64: int64(user), Valid: true}); err != nil {
		return fmt.Errorf("an account's subscriptions as a member cannot be deleted from the database: %w", err)
	}
	return nil
}

// window is the count of one mail window, of a keyed hash, as read at a
// request: its limit, most, how many it has counted, count, since its
// span started, at start.
type window struct {
	w            mail.Window
	lookup       []byte
	most         int
	count, start int64
}

// openWindow reads the window w of the keyed hash lookup at now: a window
// with no row, or one whose span has passed, starts again at now.
func openWindow(ctx context.Context, q *storedb.Queries, w mail.Window, lookup []byte, now time.Time) (window, error) {
	most, span := w.Limit()
	if most == 0 || len(lookup) == 0 {
		return window{}, fmt.Errorf("a mail window of %d, or one for no keyed hash, is none, %s", w, bug)
	}
	o := window{w: w, lookup: lookup, most: most, start: now.UnixMilli()}
	row, err := q.MailWindow(ctx, storedb.MailWindowParams{Lookup: lookup, Purpose: w.String()})
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return window{}, fmt.Errorf("a mail window cannot be read from the database: %w", err)
	case now.UnixMilli() < row.WindowStart+span.Milliseconds():
		o.count, o.start = row.Count, row.WindowStart
	}
	return o, nil
}

// admits reports whether o has counted fewer than its limit.
func (o *window) admits() bool { return o.count < int64(o.most) }

// take counts one request more in o.
func (o *window) take() { o.count++ }

// store writes o's row, its last request now. Every request writes it,
// whether it was counted or not, so that each does the same work whatever
// it comes to.
func (o *window) store(ctx context.Context, q *storedb.Queries, now time.Time) error {
	if err := q.SetMailWindow(ctx, storedb.SetMailWindowParams{
		Lookup: o.lookup, Purpose: o.w.String(), Count: o.count, WindowStart: o.start, LastAt: now.UnixMilli(),
	}); err != nil {
		return fmt.Errorf("a mail window cannot be stored in the database: %w", err)
	}
	return nil
}
