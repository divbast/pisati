// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// FieldPassword is a new password, as the form that sets one names it.
const FieldPassword Field = "password"

// siteWord is the word every password is checked against beside the
// account's and the site's names: the software's own.
const siteWord = "pisati"

// Credentials keeps each account's credentials but its passkeys: its
// password, as an argon2id hash under the site's pepper; its TOTP key,
// sealed with the keyring in TOTPField, with the step of the code last
// accepted for it, so that no code is accepted twice; and its recovery
// codes, each kept as its SHA-256 alone, and gone once used.
//
// Everything that changes or uses a credential runs through the Queries
// of the caller's write transaction, so that it commits together with the
// events and the session that go with it: setPassword, rehashPassword,
// activateTOTP and replaceRecoveryCodes change them; CheckTOTP and
// UseRecoveryCode each take a code in one statement, whose row count says
// whether it was taken, so that one code passes once however many
// requests bring it. Its methods are safe for concurrent use. The zero
// Credentials has no database: its methods return an error.
type Credentials struct {
	store *store.Store
	keys  *crypto.Keyring
	// words are the site's context words, which no password may hold:
	// the base URL's host, each of its dot-separated labels, and pisati.
	words []string
	clock func() time.Time
	rnd   io.Reader
}

// NewCredentials returns the Credentials kept in s, sealing TOTP keys with
// k, checking new passwords against the names of the site at base,
// reading the time from clock, and drawing keys and codes from rnd, which
// must be safe for concurrent use, as crypto/rand's Reader is. It returns
// an error for a store Open did not return, a nil keyring, clock or rnd,
// or the zero base.
func NewCredentials(s *store.Store, k *crypto.Keyring, base config.BaseURL, clock func() time.Time, rnd io.Reader) (*Credentials, error) {
	var errs []error
	if s.DB() == nil {
		errs = append(errs, errors.New("app.NewCredentials was given a store that store.Open did not return, "+bug))
	}
	if k == nil {
		errs = append(errs, errors.New("app.NewCredentials was given no keyring, "+bug))
	}
	if base == (config.BaseURL{}) {
		errs = append(errs, errors.New("app.NewCredentials was given no base URL (the zero BaseURL), "+bug))
	}
	if clock == nil {
		errs = append(errs, errors.New("app.NewCredentials was given no clock, "+bug))
	}
	if rnd == nil {
		errs = append(errs, errors.New("app.NewCredentials was given no random source, "+bug))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	host := base.Hostname()
	words := append([]string{host}, strings.Split(host, ".")...)
	return &Credentials{store: s, keys: k, words: append(words, siteWord), clock: clock, rnd: rnd}, nil
}

// Made returns nil for Credentials that NewCredentials made, and an error
// for any other, the zero Credentials and a nil one among them, whose
// methods can do nothing: as a caller wiring it up checks.
func (c *Credentials) Made() error {
	if c == nil || c.store == nil {
		return errors.New("app.Credentials was used without app.NewCredentials, " + bug)
	}
	return nil
}

// checkPassword returns raw, exactly as it was typed, never trimmed or
// changed, as the new password of the account u, or an *InvalidError of
// FieldPassword that wraps the core's reason: TooLong past
// auth.MaxPasswordBytes, Malformed when raw is not UTF-8, TooShort under
// auth.MinPasswordRunes, and NotAllowed when it holds one of its context
// words, ignoring case: u, the site's host, a label of the host of 4
// characters or more (the core passes over shorter words), or pisati. A
// form can send any bytes, so each is the user's to correct, never the
// server's fault. It hashes nothing: the caller hashes what it returns
// with Hasher.Hash, before any transaction, and gives the hash to
// setPassword.
func (c *Credentials) checkPassword(raw string, u account.Username) (auth.Password, error) {
	if err := c.Made(); err != nil {
		return auth.Password{}, err
	}
	p, err := auth.ParsePassword(raw)
	switch {
	case errors.Is(err, auth.ErrPasswordTooLong):
		return auth.Password{}, fmt.Errorf("%w: %w", &InvalidError{Field: FieldPassword, Reason: TooLong}, err)
	case errors.Is(err, auth.ErrPasswordNotUTF8):
		return auth.Password{}, fmt.Errorf("%w: %w", &InvalidError{Field: FieldPassword, Reason: Malformed}, err)
	case errors.Is(err, auth.ErrPasswordTooShort):
		return auth.Password{}, fmt.Errorf("%w: %w", &InvalidError{Field: FieldPassword, Reason: TooShort}, err)
	case err != nil:
		return auth.Password{}, fmt.Errorf("auth.ParsePassword refused a password for a reason app does not know, %s: %w",
			bug, err)
	}
	words := append([]string{u.String()}, c.words...)
	if err := auth.CheckPassword(p, words...); errors.Is(err, auth.ErrContextWord) {
		return auth.Password{}, fmt.Errorf("%w: %w", &InvalidError{Field: FieldPassword, Reason: NotAllowed}, err)
	} else if err != nil {
		return auth.Password{}, fmt.Errorf("auth.CheckPassword refused a password for a reason app does not know, %s: %w",
			bug, err)
	}
	return p, nil
}

// setPassword stores h as the password of the account user, inside the
// transaction q runs in, so that a use case sets it together with the
// events and the session that go with it. h is a hash Hasher.Hash made
// before that transaction began: argon2id takes tens of milliseconds and
// 64 MiB, and must never run while a transaction holds the database's
// write lock, which every other writer waits for. So setPassword takes a
// hash, never a password, and hashes nothing. The zero Hash, a user that
// is not positive, and one with no account, are each a bug, and an error.
func (c *Credentials) setPassword(ctx context.Context, q *storedb.Queries, user auth.UserID, h auth.Hash) error {
	if err := c.Made(); err != nil {
		return err
	}
	phc := h.PHC()
	if user <= 0 || phc == "" {
		return fmt.Errorf("app.Credentials.setPassword was given the user ID %d and a hash of %d characters, but it "+
			"takes a user ID above 0 and a hash Hasher made, %s", user, len(phc), bug)
	}
	n, err := q.SetPasswordHash(ctx, storedb.SetPasswordHashParams{
		PasswordHash: sql.NullString{String: phc, Valid: true}, ID: int64(user),
	})
	if err != nil {
		return fmt.Errorf("the account's new password cannot be saved in the database: %w", err)
	}
	if n != 1 {
		return fmt.Errorf("app.Credentials.setPassword was given the account %d, which does not exist, %s", user, bug)
	}
	return nil
}

// rehashPassword stores rehashed, a new hash of the password that checked
// hashes, as the password of the account user, in place of checked, inside
// the transaction q runs in: a password hash made again with today's
// params. It changes nothing when the account no longer holds checked, as
// when its password was changed or cleared meanwhile, so that a hash made
// again never replaces a password set since. As for setPassword, rehashed
// was made with Hasher.Hash before the transaction began. The zero Hash
// for either, and a user that is not positive, are each a bug, and an
// error.
func (c *Credentials) rehashPassword(ctx context.Context, q *storedb.Queries, user auth.UserID, checked, rehashed auth.Hash) error {
	if err := c.Made(); err != nil {
		return err
	}
	old, made := checked.PHC(), rehashed.PHC()
	if user <= 0 || old == "" || made == "" {
		return fmt.Errorf("app.Credentials.rehashPassword was given the user ID %d and hashes of %d and %d characters, "+
			"but it takes a user ID above 0 and two hashes, %s", user, len(old), len(made), bug)
	}
	if _, err := q.ReplacePasswordHash(ctx, storedb.ReplacePasswordHashParams{
		Rehashed: sql.NullString{String: made, Valid: true}, ID: int64(user), Checked: sql.NullString{String: old, Valid: true},
	}); err != nil {
		return fmt.Errorf("the account's password, hashed again, cannot be saved in the database: %w", err)
	}
	return nil
}

// clearPassword removes the password of the account user, inside the
// transaction q runs in, and its recovery codes, which stand in for a
// second factor beside a password alone, so that a removal never leaves
// codes that could no longer be used. A user that is not positive, and
// one with no account, are each a bug, and an error.
func (c *Credentials) clearPassword(ctx context.Context, q *storedb.Queries, user auth.UserID) error {
	if err := c.Made(); err != nil {
		return err
	}
	n, err := q.ClearPasswordHash(ctx, int64(user))
	if err != nil {
		return fmt.Errorf("the account's password cannot be removed from the database: %w", err)
	}
	if n != 1 {
		return fmt.Errorf("app.Credentials.clearPassword was given the account %d, which does not exist, %s", user, bug)
	}
	return c.clearRecoveryCodes(ctx, q, user)
}

// totpRecoveredAt returns when a recovery set up the TOTP key of the
// account user, through q, in UTC, or the zero time when none did, as for
// an account with no key.
func totpRecoveredAt(ctx context.Context, q *storedb.Queries, user auth.UserID) (time.Time, error) {
	at, err := q.TOTPRecoveredAt(ctx, int64(user))
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return time.Time{}, nil
	case err != nil:
		return time.Time{}, fmt.Errorf("when the account's TOTP key was set up cannot be read from the database: %w", err)
	case !at.Valid:
		return time.Time{}, nil
	}
	return time.UnixMilli(at.Int64).UTC(), nil
}

// markTOTPRecovered records, through q, that a recovery set up the TOTP
// key of the account user at now. An account with no key is a bug, and an
// error.
func markTOTPRecovered(ctx context.Context, q *storedb.Queries, user auth.UserID, now time.Time) error {
	n, err := q.MarkTOTPRecovered(ctx, storedb.MarkTOTPRecoveredParams{
		RecoveredAt: sql.NullInt64{Int64: now.UnixMilli(), Valid: true}, ID: int64(user),
	})
	if err != nil {
		return fmt.Errorf("that a recovery set up the account's TOTP key cannot be recorded in the database: %w", err)
	}
	if n != 1 {
		return fmt.Errorf("app was asked to record a recovery's TOTP key for the account %d, which has none, %s", user, bug)
	}
	return nil
}

// clearTOTP removes the TOTP key of the account user, with the step last
// accepted for it and its drift, inside the transaction q runs in, and its
// recovery codes, which stand in for that key. A user that is not
// positive, and one with no account, are each a bug, and an error.
func (c *Credentials) clearTOTP(ctx context.Context, q *storedb.Queries, user auth.UserID) error {
	if err := c.Made(); err != nil {
		return err
	}
	n, err := q.ClearTOTP(ctx, int64(user))
	if err != nil {
		return fmt.Errorf("the account's TOTP key cannot be removed from the database: %w", err)
	}
	if n != 1 {
		return fmt.Errorf("app.Credentials.clearTOTP was given the account %d, which does not exist, %s", user, bug)
	}
	return c.clearRecoveryCodes(ctx, q, user)
}

// clearRecoveryCodes deletes every recovery code of the account user,
// through q.
func (c *Credentials) clearRecoveryCodes(ctx context.Context, q *storedb.Queries, user auth.UserID) error {
	if err := q.DeleteRecoveryCodes(ctx, int64(user)); err != nil {
		return fmt.Errorf("the account's recovery codes cannot be deleted from the database: %w", err)
	}
	return nil
}

// storedHash returns phc, the password hash that the account user's row
// holds, as Hasher.Verify takes it: the zero Hash for NULL, an account
// with no password, which Verify checks against its decoy all the same.
// A hash that auth.ParseHash refuses is an error, never taken for no
// password.
func storedHash(user auth.UserID, phc sql.NullString) (auth.Hash, error) {
	if !phc.Valid {
		return auth.Hash{}, nil
	}
	h, err := auth.ParseHash(phc.String)
	if err != nil {
		return auth.Hash{}, fmt.Errorf("the account %d has a password hash that this Pisati never writes: the database is "+
			"damaged; restore a backup with pisati restore: %w", user, err)
	}
	return h, nil
}

// NewTOTPKey returns a new TOTP key, of 20 bytes from the random source.
// It returns an error when the source fails, and one wrapping
// auth.ErrInvalid for 20 zero bytes, which a working source never gives.
func (c *Credentials) NewTOTPKey() (auth.TOTPKey, error) {
	if err := c.Made(); err != nil {
		return auth.TOTPKey{}, err
	}
	var b [20]byte
	if _, err := io.ReadFull(c.rnd, b[:]); err != nil {
		return auth.TOTPKey{}, fmt.Errorf("the %d random bytes of a new TOTP key cannot be read: %w", len(b), err)
	}
	k, err := auth.NewTOTPKey(b)
	clear(b[:])
	if err != nil {
		return auth.TOTPKey{}, fmt.Errorf("a new TOTP key cannot be made: %w", err)
	}
	return k, nil
}

// activateTOTP stores k as the TOTP key of the account user, sealed with
// the keyring for TOTPField in the account's row, inside the transaction
// q runs in, with used, the step of the code that confirmed it, as the
// step last accepted, so that that code, and every one before it, never
// passes CheckTOTP, and d, that code's drift, as auth.CheckTOTP found it,
// as the drift recorded. It replaces any key the account had, and the
// drift recorded for it. The zero TOTPKey, a step that is not positive, a
// drift that is not one of auth's, a user that is not positive, and one
// with no account, are each a bug, and an error.
func (c *Credentials) activateTOTP(ctx context.Context, q *storedb.Queries, user auth.UserID, k auth.TOTPKey, used auth.Step,
	d auth.Drift,
) error {
	if err := c.Made(); err != nil {
		return err
	}
	raw := k.Raw()
	defer clear(raw)
	if user <= 0 || used <= 0 || raw == nil || (d != auth.DriftBehind && d != auth.DriftNone) {
		return fmt.Errorf("app.Credentials.activateTOTP was given the user ID %d, the step %d, the drift %d and a key of "+
			"%d bytes, but it takes a user ID and a step above 0, a drift of -1 or 0 and a key, %s", user, used, d,
			len(raw), bug)
	}
	sealed, err := c.keys.Seal(raw, TOTPField().Assoc(int64(user)))
	if err != nil {
		return fmt.Errorf("the account's TOTP key cannot be encrypted: %w", err)
	}
	n, err := q.SetTOTP(ctx, storedb.SetTOTPParams{
		TotpSecret: sealed, TotpLastStep: sql.NullInt64{Int64: int64(used), Valid: true}, TotpDrift: int64(d),
		ID: int64(user),
	})
	if err != nil {
		return fmt.Errorf("the account's TOTP key cannot be saved in the database: %w", err)
	}
	if n != 1 {
		return fmt.Errorf("app.Credentials.activateTOTP was given the account %d, which does not exist, %s", user, bug)
	}
	return nil
}

// CheckTOTP reports whether code is the TOTP code of the account user's
// key for the step now is in, or for the one before it, never a later
// one, as auth.CheckTOTP decides, for a step after the one last accepted;
// and, when it is, records its step as the last accepted and its drift,
// 0 or -1, in one statement that takes it only while no other check has
// taken that step or a later one, and only while the account still holds,
// sealed, the key it was checked against. So a code passes once, however
// many checks of it run at once, and never after the account's key was
// replaced. The drift is a record for the account's security page, and
// never moves which steps are taken.
//
// It reads and writes through q: a submit runs it in the write
// transaction that claimed its flow first and then holds the outcome, as
// Flows describes, so that the code is taken only together with the
// sign-in it pays for. When the key's sealed value changed between the
// read and the update, as the re-encryption job re-seals a key in place
// when q runs outside a transaction, and the step last accepted is still
// below this code's, it reads the key once more and checks the code
// again, so that a right code is not refused for the re-sealing.
//
// It returns false, and no error, for an account with no TOTP and for one
// that does not exist. A key that does not open, or a key without the
// step last accepted, is an error, never taken for a wrong code; so is a
// nil q, which is a bug.
func (c *Credentials) CheckTOTP(ctx context.Context, q *storedb.Queries, user auth.UserID, code auth.Code) (bool, error) {
	if err := c.Made(); err != nil {
		return false, err
	}
	if q == nil {
		return false, errors.New("app.Credentials.CheckTOTP was given no Queries, " + bug)
	}
	key, ok, err := c.totpOf(ctx, q, user)
	if err != nil || !ok {
		return false, err
	}
	for retried := false; ; retried = true {
		taken, step, err := c.takeCode(ctx, q, user, key, code)
		if err != nil || taken || step == 0 || retried {
			return taken, err
		}
		again, ok, err := c.totpOf(ctx, q, user)
		if err != nil || !ok {
			return false, err
		}
		// Another check took this step or a later one, or the key was
		// replaced and its last step with it: the code is spent.
		if bytes.Equal(again.sealed, key.sealed) || again.last >= step {
			return false, nil
		}
		key = again
	}
}

// storedTOTP is an account's TOTP key as the database holds it: sealed,
// and the step of the code last accepted for it.
type storedTOTP struct {
	sealed []byte
	last   auth.Step
}

// totpOf returns the account user's TOTP key as the database holds it,
// through q, or false when the account has none, or does not exist.
func (c *Credentials) totpOf(ctx context.Context, q *storedb.Queries, user auth.UserID) (storedTOTP, bool, error) {
	row, err := q.GetTOTP(ctx, int64(user))
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return storedTOTP{}, false, nil
	case err != nil:
		return storedTOTP{}, false, fmt.Errorf("the account's TOTP key cannot be read from the database: %w", err)
	case row.TotpSecret == nil:
		return storedTOTP{}, false, nil
	case !row.TotpLastStep.Valid:
		return storedTOTP{}, false, fmt.Errorf("the account %d has a TOTP key but no step last accepted, which this "+
			"Pisati never writes: the database is damaged; restore a backup with pisati restore", user)
	}
	return storedTOTP{sealed: row.TotpSecret, last: auth.Step(row.TotpLastStep.Int64)}, true, nil
}

// takeCode checks code against key, the account user's key as read, and,
// when it is right, takes its step through q while the account still
// holds key and has taken no step as late. It returns whether it took
// it, and the code's step: 0 when the code is not right for key.
func (c *Credentials) takeCode(ctx context.Context, q *storedb.Queries, user auth.UserID, key storedTOTP, code auth.Code) (bool, auth.Step, error) {
	raw, err := c.keys.Open(key.sealed, TOTPField().Assoc(int64(user)))
	if err != nil {
		return false, 0, fmt.Errorf("the account's TOTP key cannot be decrypted: %w", err)
	}
	k, err := auth.ParseTOTPKey(raw)
	clear(raw)
	if err != nil {
		return false, 0, fmt.Errorf("the account's TOTP key, decrypted, is not one: %w", err)
	}
	step, drift, ok := auth.CheckTOTP(k, code, c.clock(), key.last)
	if !ok {
		return false, 0, nil
	}
	n, err := q.AcceptTOTPStep(ctx, storedb.AcceptTOTPStepParams{
		Step: int64(step), Drift: int64(drift), ID: int64(user), Sealed: key.sealed,
	})
	if err != nil {
		return false, 0, fmt.Errorf("the step of the TOTP code accepted cannot be saved in the database: %w", err)
	}
	return n == 1, step, nil
}

// NewRecoverySet returns a new set of auth.RecoveryCodesPerSet recovery
// codes, each of 15 bytes from the random source, to show the user once
// and then give to replaceRecoveryCodes. It returns an error when the
// source fails, and one wrapping auth.ErrInvalid for 15 zero bytes, which a
// working source never gives.
func (c *Credentials) NewRecoverySet() ([]auth.RecoveryCode, error) {
	if err := c.Made(); err != nil {
		return nil, err
	}
	set := make([]auth.RecoveryCode, 0, auth.RecoveryCodesPerSet)
	for range auth.RecoveryCodesPerSet {
		var b [15]byte
		if _, err := io.ReadFull(c.rnd, b[:]); err != nil {
			return nil, fmt.Errorf("the %d random bytes of a new recovery code cannot be read: %w", len(b), err)
		}
		code, err := auth.NewRecoveryCode(b)
		clear(b[:])
		if err != nil {
			return nil, fmt.Errorf("a new recovery code cannot be made: %w", err)
		}
		set = append(set, code)
	}
	return set, nil
}

// replaceRecoveryCodes makes set, a set NewRecoverySet made, the recovery
// codes of the account user, in place of any it had, inside the
// transaction q runs in, keeping only each code's SHA-256. A set of other
// than auth.RecoveryCodesPerSet codes, the zero RecoveryCode or one code
// twice in it, a user that is not positive, and one with no account, are
// each a bug, and an error.
func (c *Credentials) replaceRecoveryCodes(ctx context.Context, q *storedb.Queries, user auth.UserID, set []auth.RecoveryCode) error {
	if err := c.Made(); err != nil {
		return err
	}
	var errs []error
	if user <= 0 {
		errs = append(errs, fmt.Errorf("the user ID %d is not above 0", user))
	}
	if len(set) != auth.RecoveryCodesPerSet {
		errs = append(errs, fmt.Errorf("the set holds %d codes, not %d", len(set), auth.RecoveryCodesPerSet))
	}
	seen := make(map[auth.Digest]bool, len(set))
	for i, code := range set {
		d := code.Digest()
		switch {
		case d == (auth.Digest{}):
			errs = append(errs, fmt.Errorf("code number %d is the zero RecoveryCode", i+1))
		case seen[d]:
			errs = append(errs, fmt.Errorf("code number %d is in the set twice", i+1))
		}
		seen[d] = true
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("app.Credentials.replaceRecoveryCodes cannot store the set, %s: %w", bug, err)
	}
	if ok, err := accountExists(ctx, q, user); err != nil {
		return err
	} else if !ok {
		return fmt.Errorf("app.Credentials.replaceRecoveryCodes was given the account %d, which does not exist, %s",
			user, bug)
	}
	if err := q.DeleteRecoveryCodes(ctx, int64(user)); err != nil {
		return fmt.Errorf("the account's recovery codes cannot be deleted from the database: %w", err)
	}
	for _, code := range set {
		d := code.Digest()
		if err := q.InsertRecoveryCode(ctx, storedb.InsertRecoveryCodeParams{UserID: int64(user), CodeHash: d[:]}); err != nil {
			return fmt.Errorf("the account's new recovery codes cannot be saved in the database: %w", err)
		}
	}
	return nil
}

// UseRecoveryCode spends code, if it is one of the account user's recovery
// codes, and reports whether it was: it deletes the code through q, in one
// statement that only one use of a code wins, so a code works once,
// however many requests bring it at once. A submit runs it in the write
// transaction that claimed its flow first and then holds the outcome, as
// CheckTOTP does, so that the code is gone only together with the sign-in
// and the event it pays for. The zero RecoveryCode is no code of anyone's,
// and reads no database. A nil q is a bug, and an error.
func (c *Credentials) UseRecoveryCode(ctx context.Context, q *storedb.Queries, user auth.UserID, code auth.RecoveryCode) (bool, error) {
	if err := c.Made(); err != nil {
		return false, err
	}
	if q == nil {
		return false, errors.New("app.Credentials.UseRecoveryCode was given no Queries, " + bug)
	}
	d := code.Digest()
	if d == (auth.Digest{}) {
		return false, nil
	}
	_, err := q.UseRecoveryCode(ctx, storedb.UseRecoveryCodeParams{UserID: int64(user), CodeHash: d[:]})
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("the recovery code cannot be spent in the database: %w", err)
	}
	return true, nil
}

// RecoveryCodesLeft returns how many recovery codes the account user has
// left: 0 for an account that has none, or does not exist.
func (c *Credentials) RecoveryCodesLeft(ctx context.Context, user auth.UserID) (int, error) {
	if err := c.Made(); err != nil {
		return 0, err
	}
	n, err := c.store.Queries().CountRecoveryCodes(ctx, int64(user))
	if err != nil {
		return 0, fmt.Errorf("the account's recovery codes cannot be counted: %w", err)
	}
	return int(n), nil
}
