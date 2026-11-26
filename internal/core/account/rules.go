// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package account

import (
	"errors"
	"time"

	"github.com/divbast/pisati/internal/core/auth"
)

// Methods is what an account holds to sign in with: how many passkeys and
// linked OIDC provider accounts, and whether it has a password and a TOTP
// key. A count of 0 or less is none. The zero Methods holds nothing, as a
// new account does.
type Methods struct {
	Passkeys, Providers int
	Password, TOTP      bool
}

// Account is an account as the rules see it, each field read and parsed
// from what the store holds. ID is a real UserID, never zero: a function
// that may find no account returns (Account, bool). Created is when the
// account was made, which pages and the CLI show; no rule reads it.
type Account struct {
	ID       auth.UserID
	PublicID PublicID
	Username Username
	Role     Role
	State    State
	Methods  Methods
	Created  time.Time
}

// Scope is what a session may do. The zero Scope is none, which allows
// nothing: Account.Scope returns it only for a Method that is not one of
// auth's constants.
type Scope uint8

// The scopes.
const (
	// ScopeFull is a session that may do all that its account's role
	// allows.
	ScopeFull Scope = iota + 1
	// ScopeEnrol is a session that may do nothing but set up its account's
	// sign-in methods, until they meet the MFA rule; for an account that
	// is not active, nothing but that and the page its state shows.
	ScopeEnrol
	// ScopeRecover is a session signed in with a password and a recovery
	// code. It may do nothing but set up a new second factor.
	ScopeRecover
)

// Scope returns what a session of a, signed in with m, may do under rule:
//   - a passkey, a password with TOTP, a recovered session, and the OIDC
//     provider with its own MFA or with TOTP give ScopeFull;
//   - a password alone, and the provider alone, give ScopeFull where
//     PasswordAlone(rule) holds, and ScopeEnrol elsewhere;
//   - a password with a recovery code gives ScopeRecover;
//   - an enrolment gives ScopeEnrol, whatever a holds.
//
// An account that is not active gets ScopeEnrol wherever an active one
// would get ScopeFull. For an m that is not one of auth's constants, the
// zero Scope.
func (a Account) Scope(rule MFARule, m auth.Method) Scope {
	switch m {
	case auth.MethodPasskey, auth.MethodPasswordTOTP, auth.MethodRecovered, auth.MethodProviderMFA,
		auth.MethodProviderTOTP:
		return a.full()
	case auth.MethodPassword, auth.MethodProvider:
		if a.PasswordAlone(rule) {
			return a.full()
		}
		return ScopeEnrol
	case auth.MethodPasswordRecovery:
		return ScopeRecover
	case auth.MethodEnrolment:
		return ScopeEnrol
	}
	return 0
}

// full returns the scope of a sign-in of a that meets its rule:
// ScopeFull for an active account, and ScopeEnrol for any other.
func (a Account) full() Scope {
	switch a.State {
	case StateActive:
		return ScopeFull
	case StatePending, StateDisabled:
	}
	return ScopeEnrol
}

// PasswordAlone reports whether rule lets a sign in with a password alone,
// or with the OIDC provider alone when its token asserts no MFA: only
// under MFARelaxed, and only for a user or a trusted user. It is false for
// a Role or an MFARule that is not one of the constants.
func (a Account) PasswordAlone(rule MFARule) bool {
	switch rule {
	case MFARelaxed:
		switch a.Role {
		case RoleUser, RoleTrusted:
			return true
		case RoleAdmin, RoleOwner:
		}
	case MFARequired:
	}
	return false
}

// StepUpCounts reports whether a sign-in of a with m counts as a step-up
// under rule: a passkey, a password with TOTP, and the OIDC provider with
// its own MFA or with TOTP count; a password alone, and the provider
// alone, count where PasswordAlone(rule) holds; a password with a
// recovery code, a recovered session and an enrolment never count, and
// nor does an m that is not one of auth's constants. The caller checks
// that the sign-in is recent enough, with auth.StepUpFresh.
func (a Account) StepUpCounts(rule MFARule, m auth.Method) bool {
	switch m {
	case auth.MethodPasskey, auth.MethodPasswordTOTP, auth.MethodProviderMFA, auth.MethodProviderTOTP:
		return true
	case auth.MethodPassword, auth.MethodProvider:
		return a.PasswordAlone(rule)
	case auth.MethodPasswordRecovery, auth.MethodRecovered, auth.MethodEnrolment:
	}
	return false
}

// Removal is a sign-in method that a user asks to remove. The zero Removal
// is none.
type Removal uint8

// The removals.
const (
	// RemovePasskey removes one passkey.
	RemovePasskey Removal = iota + 1
	// RemovePassword removes the password.
	RemovePassword
	// RemoveTOTP removes the TOTP key.
	RemoveTOTP
	// UnlinkProvider unlinks one OIDC provider account.
	UnlinkProvider
)

// The ways CanRemove refuses a removal that the account holds.
var (
	// ErrLastMethod is a removal that would leave the account with no way
	// to sign in: no passkey, password or linked provider account. A TOTP
	// key is a second factor, not a way to sign in, so it does not count.
	ErrLastMethod = errors.New("removing it would leave the account with no way to sign in")
	// ErrBelowRule is a removal that would leave the account a way to sign
	// in that does not meet its MFA rule, as Missing judges it.
	ErrBelowRule = errors.New("removing it would leave the account without the sign-in methods that the site's MFA " +
		"rule asks for")
)

// CanRemove returns nil when a may remove x under rule: what is left
// meets the rule, as Missing judges it. It returns ErrLastMethod when no
// way to sign in would be left (a passkey, a password or a provider; a
// TOTP key alone is not one), ErrBelowRule when what would be left does
// not meet the rule, and an error wrapping ErrInvalid when a holds no x,
// or x is not one of the constants.
func (a Account) CanRemove(rule MFARule, x Removal) error {
	left := a
	m := &left.Methods
	switch x {
	case RemovePasskey:
		if m.Passkeys <= 0 {
			return refuse("the account has no passkey to remove")
		}
		m.Passkeys--
	case RemovePassword:
		if !m.Password {
			return refuse("the account has no password to remove")
		}
		m.Password = false
	case RemoveTOTP:
		if !m.TOTP {
			return refuse("the account has no TOTP key to remove")
		}
		m.TOTP = false
	case UnlinkProvider:
		if m.Providers <= 0 {
			return refuse("the account has no linked provider account to unlink")
		}
		m.Providers--
	default:
		return refuse("a removal must be of a passkey, the password, the TOTP key or a linked provider account")
	}
	switch left.Missing(rule) {
	case MissingNothing:
		return nil
	case MissingFirstMethod, MissingPassword:
		// Missing gives these only when no passkey, password or provider is
		// left.
		return ErrLastMethod
	case MissingSecondFactor:
	}
	return ErrBelowRule
}

// Next is what a sign-in asks for once its first step is right. The zero
// Next is none.
type Next uint8

// What a sign-in asks for next.
const (
	// NextSignIn is nothing: the sign-in is done, and the caller signs
	// the session in.
	NextSignIn Next = iota + 1
	// NextSecondFactor is a code: a TOTP code, or, after a password, a
	// recovery code.
	NextSecondFactor
	// NextPasskey is one of the account's passkeys, which then signs in on
	// its own, as auth.MethodPasskey.
	NextPasskey
)

// AfterPassword returns what a sign-in asks for once a's password was
// right, under rule:
//   - NextSecondFactor when a has a TOTP key;
//   - otherwise NextSignIn, with auth.MethodPassword, where
//     PasswordAlone(rule) holds;
//   - otherwise NextPasskey when a has a passkey, so that a password alone
//     never reaches an account that holds one;
//   - otherwise NextSignIn, with auth.MethodPassword, which Scope makes a
//     ScopeEnrol session: a password-only account enrols a second factor.
func (a Account) AfterPassword(rule MFARule) Next {
	switch {
	case a.Methods.TOTP:
		return NextSecondFactor
	case a.PasswordAlone(rule):
		return NextSignIn
	case a.Methods.Passkeys > 0:
		return NextPasskey
	}
	return NextSignIn
}

// ProviderMFA is whether the OIDC provider's ID token asserts a second
// factor, by an amr or acr value that the site trusts. The zero
// ProviderMFA is ProviderMFAAbsent: a token asserts nothing unless it
// holds such a value.
type ProviderMFA uint8

// Whether the provider asserts MFA.
const (
	// ProviderMFAAbsent is a token that asserts no second factor.
	ProviderMFAAbsent ProviderMFA = iota
	// ProviderMFAAsserted is a token that asserts one.
	ProviderMFAAsserted
)

// AfterProvider returns what a sign-in asks for once the OIDC provider
// signed a in, and, when that is NextSignIn, the Method to sign the
// session in with:
//   - with mfa asserted, NextSignIn and auth.MethodProviderMFA;
//   - otherwise, NextSecondFactor when a has a TOTP key (the second step
//     also offers a's passkeys), NextPasskey when a has a passkey and no
//     TOTP key, and NextSignIn and auth.MethodProvider when it has
//     neither. Scope then says what that session may do.
//
// The Method is the zero Method unless Next is NextSignIn, and both are
// zero for an mfa that is not one of the constants.
func (a Account) AfterProvider(mfa ProviderMFA) (Next, auth.Method) {
	switch mfa {
	case ProviderMFAAsserted:
		return NextSignIn, auth.MethodProviderMFA
	case ProviderMFAAbsent:
		switch {
		case a.Methods.TOTP:
			return NextSecondFactor, 0
		case a.Methods.Passkeys > 0:
			return NextPasskey, 0
		}
		return NextSignIn, auth.MethodProvider
	}
	return 0, 0
}

// Admission is what a sign-in of an account leads to, by its state. The
// zero Admission is none.
type Admission uint8

// What a sign-in leads to.
const (
	// AdmitActive is a session.
	AdmitActive Admission = iota + 1
	// AdmitPending is the page that says the application is waiting, and
	// no session for anything else.
	AdmitPending
	// AdmitDisabled is the page that says the account is disabled, and no
	// session.
	AdmitDisabled
)

// Admission returns what a sign-in of a leads to, by its State, once
// every factor that the rule asks for is right; the zero Admission for a
// State that is not one of the constants.
func (a Account) Admission() Admission {
	switch a.State {
	case StateActive:
		return AdmitActive
	case StatePending:
		return AdmitPending
	case StateDisabled:
		return AdmitDisabled
	}
	return 0
}

// Missing is what an account must still set up before its sign-in
// methods meet the MFA rule. The zero Missing is none, which
// Account.Missing never returns.
type Missing uint8

// What enrolment must still set up.
const (
	// MissingNothing is nothing: the methods meet the rule.
	MissingNothing Missing = iota + 1
	// MissingFirstMethod is a first sign-in method, for an account that
	// holds none, as a new account does.
	MissingFirstMethod
	// MissingPassword is a password, for an account whose only method is
	// a TOTP key, as an admin's password reset leaves it.
	MissingPassword
	// MissingSecondFactor is a second factor, for a password or a linked
	// provider that the rule does not let stand alone.
	MissingSecondFactor
)

// Missing returns what a must still set up under rule:
//   - MissingFirstMethod when a holds nothing, and MissingPassword when
//     it holds a TOTP key alone;
//   - MissingSecondFactor when a password has no TOTP key beside it, even
//     where a has a passkey, as a password account keeps its TOTP key
//     while the rule is required; or when a linked provider has neither a
//     TOTP key nor a passkey beside it, as AfterProvider asks for one of
//     those. Missing cannot know whether the provider's token will assert
//     MFA, so it judges it as one that does not. Neither applies where
//     PasswordAlone(rule) holds;
//   - MissingNothing otherwise.
func (a Account) Missing(rule MFARule) Missing {
	m := a.Methods
	passkey, provider := m.Passkeys > 0, m.Providers > 0
	alone := a.PasswordAlone(rule)
	switch {
	case !passkey && !provider && !m.Password:
		if m.TOTP {
			return MissingPassword
		}
		return MissingFirstMethod
	case m.Password && !m.TOTP && !alone:
		return MissingSecondFactor
	case provider && !m.TOTP && !passkey && !alone:
		return MissingSecondFactor
	}
	return MissingNothing
}
