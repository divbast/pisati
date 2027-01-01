// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/mailkit"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// ResetView is what the page of a reset link shows: the username of the
// account it resets, and what the reset asks for beside the new
// password, FactorCode or FactorPasskey.
type ResetView struct {
	Username string
	Ask      FactorAsk
}

// ResetForm is the form of a reset link's page: Token, the link's token;
// Password, the new password, as it was typed; Code, the code of the
// account's app or one of its recovery codes, as it was typed, for an
// account that FactorAskOf says gives a code; Flow, the token of the
// browser's flow cookie, which names the passkey ceremony PasskeyOptions
// began, and Assertion, the JSON of its PublicKeyCredential, for an
// account that gives a passkey; Agent, the browser and system it came
// from; and Device, the browser's device cookie.
type ResetForm struct {
	Token, Password, Code, Assertion string
	Flow                             auth.Token
	Agent                            auth.Agent
	Device                           DeviceCookie
}

// ResetAnswer is what the form of a reset link came to: *ResetDone, the
// password set; *ResetRetry, a code the throttle holds back, which
// changes nothing; *ResetGone, a link that does not work, which changes
// nothing. Each is a pointer type, so a value of the struct alone is no
// ResetAnswer.
//
//sumtype:decl
type ResetAnswer interface {
	resetAnswer()
}

// ResetDone is a password set by a reset link: every session of the
// account has ended, and every browser it signed in from is forgotten.
type ResetDone struct{}

// ResetRetry is a code the throttle holds back, after too many wrong
// ones: RetryAfter is how long until it judges another.
type ResetRetry struct {
	RetryAfter time.Duration
}

// RetryAfterSeconds returns RetryAfter in whole seconds, rounded up, as
// a Retry-After header says it; 0 for a nil ResetRetry.
func (r *ResetRetry) RetryAfterSeconds() int64 {
	if r == nil {
		return 0
	}
	return wholeSeconds(r.RetryAfter)
}

// ResetGone is a reset link that does not work: mail is off, or its token
// is wrong, used, past its time or replaced by a newer link's, or its
// account may no longer be reset by mail.
type ResetGone struct{}

func (*ResetDone) resetAnswer()  {}
func (*ResetRetry) resetAnswer() {}
func (*ResetGone) resetAnswer()  {}

// Each variant is a ResetAnswer as a pointer, and only as one.
var (
	_ ResetAnswer = (*ResetDone)(nil)
	_ ResetAnswer = (*ResetRetry)(nil)
	_ ResetAnswer = (*ResetGone)(nil)
)

// ResetsDeps is what NewResets builds Resets from. MailOn is whether the
// site sends mail; with it off, only Store is needed, and Resets takes no
// request and opens no link. With it on, each other field is required:
// the use cases whose sessions, credentials, second factors, passkeys and
// security log it goes through; Hasher, which hashes the new password;
// Keys, which look accounts and what was typed up; Mail, which queues the
// link's message; and Clock.
type ResetsDeps struct {
	MailOn      bool
	Store       *store.Store
	Sessions    *Sessions
	Credentials *Credentials
	SignIn      *SignIn
	Passkeys    *Passkeys
	Log         *SecurityLog
	Hasher      passwordMaker
	Keys        MailKeys
	Mail        MailQueue
	Clock       func() time.Time
}

// Resets resets a password by a link mailed to the account's confirmed
// address, as OWASP's Forgot Password Cheat Sheet describes, and never
// without the account's second factor.
//
// A request names an account by its username or its address, and is
// answered alike whatever it names: it does one write transaction, which
// always writes one mail window, of the account it names, or else of what
// was typed, and queues the link's message only for an active account
// with a password, a second factor and a confirmed address, at most once
// in mail.WindowReset's span. It hashes no password. The dispatcher makes
// the link's token as it sends the message, stored only as its SHA-256,
// and a newer link replaces an older one.
//
// The link works ResetLinkLife, once. Its page reads, and changes
// nothing. Its form takes the new password with the second factor that
// FactorAskOf names: a code of the app or a recovery code, judged by
// SignIn's throttle, or one of the account's own passkeys, from a
// ceremony bound to the account. On success the password is set, the link
// is spent, every session ends and every browser is forgotten, and
// password-reset is recorded, which raises its notice and mails it. Its
// methods are safe for concurrent use. The zero Resets has no database:
// its methods return an error.
type Resets struct {
	d ResetsDeps
}

// NewResets returns the Resets d describes, or an error naming each of
// d's fields that is missing.
func NewResets(d ResetsDeps) (*Resets, error) {
	var errs []error
	if d.Store.DB() == nil {
		errs = append(errs, errors.New("app.NewResets was given a store that store.Open did not return, "+bug))
	}
	if d.MailOn {
		for _, c := range []struct {
			missing bool
			what    string
		}{
			{d.Sessions.Made() != nil, "Sessions that NewSessions made"},
			{d.Credentials.Made() != nil, "Credentials that NewCredentials made"},
			{d.SignIn.Made() != nil, "a SignIn that NewSignIn made"},
			{d.Passkeys.Made() != nil, "Passkeys that NewPasskeys made"},
			{d.Log.Made() != nil, "a SecurityLog that NewSecurityLog made"},
			{d.Hasher == nil, "password hasher"},
			{d.Keys.lookup == nil, "mail keys"},
			{!d.Mail.on, "mail queue that queues"},
			{d.Clock == nil, "clock"},
		} {
			if c.missing {
				errs = append(errs, fmt.Errorf("app.NewResets was given no %s, %s", c.what, bug))
			}
		}
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &Resets{d: d}, nil
}

// Made returns nil for Resets that NewResets made, and an error for any
// other, the zero Resets and a nil one among them.
func (r *Resets) Made() error {
	if r == nil || r.d.Store == nil {
		return errors.New("app.Resets was used without app.NewResets, " + bug)
	}
	return nil
}

// MailOn reports whether the site sends mail, and so whether the reset
// page is offered.
func (r *Resets) MailOn() bool {
	return r != nil && r.d.MailOn
}

// offered reports whether the site offers resets: it sends mail, and
// lets an account sign in with a password, which is what a reset sets.
func (r *Resets) offered() bool {
	return r.d.MailOn && r.ways().Passwords.Allows()
}

// ways returns how the site lets an account sign in, which counts an
// account's links to providers.
func (r *Resets) ways() SignInWays {
	return r.d.SignIn.accounts.ways
}

// Request asks for a reset link for the account typed names, a username
// or an address, as it was typed. It returns nil whatever typed names,
// once its one write transaction has committed, as Resets describes; and
// *NotFoundError with mail off, or with password sign-in off.
func (r *Resets) Request(ctx context.Context, typed string) error {
	if err := r.Made(); err != nil {
		return err
	}
	if !r.offered() {
		return &NotFoundError{}
	}
	typed = strings.TrimSpace(typed)
	return inTx(ctx, r.d.Store, func(q *storedb.Queries, ops *opLog) error {
		acct, found, lookup, err := r.resolve(ctx, q, typed)
		if err != nil {
			return err
		}
		now := r.d.Clock()
		resets, err := openWindow(ctx, q, mail.WindowReset, lookup, now)
		if err != nil {
			return err
		}
		send := false
		if found && resets.admits() {
			if send, err = resettable(ctx, q, acct); err != nil {
				return err
			}
		}
		if send {
			resets.take()
		}
		if err := resets.store(ctx, q, now); err != nil {
			return err
		}
		if !send {
			return nil
		}
		return r.d.Mail.queue(ctx, q, ops, OutboxMessage{Kind: mail.KindReset, User: acct.ID})
	})
}

// resolve returns the account typed names, through q, and true, with the
// keyed hash of its reset window: the account's, by its public ID. When
// typed names none, it returns false, with the keyed hash of typed
// itself: of the address it is, folded, or else of the name it is.
func (r *Resets) resolve(ctx context.Context, q *storedb.Queries, typed string) (account.Account, bool, []byte, error) {
	var (
		id     auth.UserID
		lookup []byte
	)
	if addr, err := mailkit.ParseAddress(typed); err == nil {
		lookup = r.d.Keys.AddressLookup(addr)
		holder, err := q.AccountByAddress(ctx, lookup)
		switch {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return account.Account{}, false, nil, fmt.Errorf("who holds an address cannot be read from the database: %w", err)
		default:
			id = auth.UserID(holder)
		}
	} else {
		name := typed
		if u, err := account.ParseUsername(typed); err == nil {
			name = u.String()
		}
		lookup = r.d.Keys.Lookup(LookupName, []byte(name))
		row, err := q.AccountByUsername(ctx, storedb.AccountByUsernameParams{Issuer: r.ways().linksAt(), Username: name})
		switch {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return account.Account{}, false, nil, fmt.Errorf("the account cannot be read from the database: %w", err)
		default:
			id = auth.UserID(row.ID)
		}
	}
	if id == 0 {
		return account.Account{}, false, lookup, nil
	}
	acct, ok, err := accountIn(ctx, q, r.ways(), id)
	if err != nil || !ok {
		return account.Account{}, false, lookup, err
	}
	return acct, true, r.d.Keys.Lookup(LookupUser, []byte(acct.PublicID.String())), nil
}

// resettable reports whether acct, as q reads it, may reset its password
// by mail: it is active, has a password and a second factor, and has a
// confirmed address.
func resettable(ctx context.Context, q *storedb.Queries, acct account.Account) (bool, error) {
	if !resetsByMail(acct) {
		return false, nil
	}
	if _, err := q.AccountAddress(ctx, int64(acct.ID)); errors.Is(err, sql.ErrNoRows) {
		return false, nil
	} else if err != nil {
		return false, fmt.Errorf("an account's address cannot be read from the database: %w", err)
	}
	return true, nil
}

// resetsByMail reports whether acct may reset its password by a mailed
// link at all: it is active, has a password, and has a second factor that
// FactorAskOf asks for, an app or a passkey. Email never stands in for
// the second factor.
func resetsByMail(acct account.Account) bool {
	if acct.State != account.StateActive || !acct.Methods.Password {
		return false
	}
	switch FactorAskOf(acct) {
	case FactorCode, FactorPasskey:
		return true
	case FactorProvider:
	}
	return false
}

// linkOf returns the account the reset link whose token is token resets,
// through q, at now, and true; or false when it does not work: mail is
// off, or the token is none, or no live link has it, or its account may
// no longer reset its password by mail.
func (r *Resets) linkOf(ctx context.Context, q *storedb.Queries, token string, now time.Time) (account.Account, bool,
	error,
) {
	if !r.d.MailOn {
		return account.Account{}, false, nil
	}
	t, ok := auth.ParseToken(token)
	if !ok {
		return account.Account{}, false, nil
	}
	d := t.Digest()
	row, err := q.ResetTokenByToken(ctx, storedb.ResetTokenByTokenParams{Token: d[:], Now: now.UnixMilli()})
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return account.Account{}, false, nil
	case err != nil:
		return account.Account{}, false, fmt.Errorf("a reset link cannot be read from the database: %w", err)
	}
	acct, ok, err := accountIn(ctx, q, r.ways(), auth.UserID(row.UserID))
	if err != nil || !ok || !resetsByMail(acct) {
		return account.Account{}, false, err
	}
	return acct, true, nil
}

// Check returns what the page of the reset link whose token is token
// shows, and true; or false when the link does not work, as linkOf says.
// It reads, and changes nothing, so that a GET of the link, as a mail
// client's scanner makes, leaves it working.
func (r *Resets) Check(ctx context.Context, token string) (ResetView, bool, error) {
	if err := r.Made(); err != nil || !r.offered() {
		return ResetView{}, false, err
	}
	acct, ok, err := r.linkOf(ctx, r.d.Store.Queries(), token, r.d.Clock())
	if err != nil || !ok {
		return ResetView{}, false, err
	}
	return ResetView{Username: acct.Username.String(), Ask: FactorAskOf(acct)}, true, nil
}

// PasskeyOptions begins the passkey ceremony of the reset link whose
// token is token, for an account that FactorAskOf says gives a passkey,
// from agent: a new flow, bound to the link's account, which replaces the
// browser's, prev, and whose cookie it returns, with the ceremony's
// options, the account's own passkeys alone listed. A link that does not
// work, or whose account gives a code, is *NotFoundError, as is a site that
// offers no passkeys.
func (r *Resets) PasskeyOptions(ctx context.Context, token string, prev auth.Token, agent auth.Agent) (json.RawMessage,
	http.Cookie, error,
) {
	if err := r.Made(); err != nil {
		return nil, http.Cookie{}, err
	}
	if !r.offered() || r.d.Passkeys.ready() != nil {
		return nil, http.Cookie{}, &NotFoundError{}
	}
	var opts json.RawMessage
	var c http.Cookie
	err := inTx(ctx, r.d.Store, func(q *storedb.Queries, ops *opLog) error {
		acct, ok, err := r.linkOf(ctx, q, token, r.d.Clock())
		switch {
		case err != nil:
			return err
		case !ok || FactorAskOf(acct) != FactorPasskey:
			return &NotFoundError{}
		}
		opts, c, err = r.d.Passkeys.beginStepUp(ctx, q, ops, acct, prev, agent)
		return err
	})
	if err != nil {
		return nil, http.Cookie{}, err
	}
	return opts, c, nil
}

// Finish ends the reset in, from the form of its link's page: a new
// password set, never without the account's second factor, as Resets
// describes. It returns:
//   - *ResetGone for a link that does not work, changing nothing;
//   - *InvalidError of FieldPassword for a password the rules refuse, as
//     Credentials says, before the factor is looked at;
//   - the factor's refusals, as checkSecondFactor gives them: *InvalidError of
//     FieldCurrentCode or FieldPasskey with Wrong, committing that failure
//     alone, the link still working; and *ResetRetry for a code the
//     throttle holds back;
//   - *ResetDone otherwise, as Resets describes. A recovery code so spent
//     records no event of its own: password-reset stands for it.
func (r *Resets) Finish(ctx context.Context, in ResetForm) (ResetAnswer, error) {
	if err := r.Made(); err != nil {
		return nil, err
	}
	if !r.offered() {
		return &ResetGone{}, nil
	}
	acct, ok, err := r.linkOf(ctx, r.d.Store.Queries(), in.Token, r.d.Clock())
	if err != nil {
		return nil, err
	}
	if !ok {
		return &ResetGone{}, nil
	}
	p, err := r.d.Credentials.checkPassword(in.Password, acct.Username)
	if err != nil {
		return nil, err
	}
	var current Current = &TypedCurrent{Value: in.Code}
	if FactorAskOf(acct) == FactorPasskey {
		current = &PasskeyCurrent{Flow: in.Flow, Response: in.Assertion}
	}
	pr, err := checkSecondFactor(ctx, r.d.SignIn, r.d.Passkeys, acct, current, in.Device)
	if held, ok := errors.AsType[*RateLimitedError](err); ok {
		return &ResetRetry{RetryAfter: held.RetryAfter}, nil
	}
	if err != nil {
		return nil, err
	}
	h, err := r.d.Hasher.Hash(ctx, p)
	if err != nil {
		return nil, err
	}
	answer, err := r.finish(ctx, in, acct, pr, h)
	if held, ok := errors.AsType[*RateLimitedError](err); ok {
		return &ResetRetry{RetryAfter: held.RetryAfter}, nil
	}
	return answer, err
}

// finish holds pr, the second factor checked for acct, in one write
// transaction, and there sets h as the account's password, as Finish
// says, once the link still works and still names acct.
func (r *Resets) finish(ctx context.Context, in ResetForm, acct account.Account, pr proof, h auth.Hash) (ResetAnswer,
	error,
) {
	var answer ResetAnswer
	err := inTx(ctx, r.d.Store, func(q *storedb.Queries, ops *opLog) error {
		now, ok, err := r.linkOf(ctx, q, in.Token, r.d.Clock())
		switch {
		case err != nil:
			return err
		case !ok || now.ID != acct.ID || FactorAskOf(now) != FactorAskOf(acct):
			answer = &ResetGone{}
			return nil
		}
		right, err := r.d.SignIn.holdCurrent(ctx, q, ops, now, pr, in.Device)
		switch {
		case err != nil:
			return err
		case !right:
			// The failure commits alone; the link still works.
			answer = nil
			return nil
		}
		if err := r.reset(ctx, q, ops, now, h, in.Agent); err != nil {
			return err
		}
		answer = &ResetDone{}
		return nil
	})
	if err != nil {
		return nil, err
	}
	if answer == nil {
		return nil, &InvalidError{Field: wrongField(pr), Reason: Wrong}
	}
	return answer, nil
}

// reset sets h as acct's password, through q, from the browser agent: the
// link is spent, the second steps begun with the old password end, every
// session ends, every browser is forgotten and every token ends, as
// endTokens does, and password-reset is recorded, which raises its notice.
func (r *Resets) reset(ctx context.Context, q *storedb.Queries, ops *opLog, acct account.Account, h auth.Hash,
	agent auth.Agent,
) error {
	n, err := q.DeleteResetToken(ctx, int64(acct.ID))
	if err != nil {
		return fmt.Errorf("a reset link cannot be deleted from the database: %w", err)
	}
	if n != 1 {
		return fmt.Errorf("the reset link of the account %d was read in this transaction but is gone, %s", acct.ID, bug)
	}
	if err := r.d.Credentials.setPassword(ctx, q, acct.ID, h); err != nil {
		return err
	}
	log := r.d.Log.in(q, ops)
	if err := endSecondSteps(ctx, log, acct.ID, passwordSteps); err != nil {
		return err
	}
	if _, err := r.d.Sessions.endAll(ctx, q, ops, acct.ID, acct.PublicID, endResetByMail); err != nil {
		return err
	}
	if err := revokeDevices(ctx, q, acct.ID, DeviceCookie{}); err != nil {
		return err
	}
	if err := endTokens(ctx, log, acct.ID, ActorAccount, agent); err != nil {
		return err
	}
	return log.record(ctx, acct.ID, Event{Kind: EventPasswordReset, Actor: ActorAccount, Agent: agent})
}
