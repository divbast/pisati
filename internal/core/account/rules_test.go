// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package account_test

import (
	"errors"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
)

// The roles each table row is read under.
const (
	user    = account.RoleUser
	trusted = account.RoleTrusted
	admin   = account.RoleAdmin
	owner   = account.RoleOwner
)

// everyRole is each role, and two values that are none of them.
var everyRole = []account.Role{user, trusted, admin, owner, 0, 200}

// active returns an active account of role r holding m.
func active(r account.Role, m account.Methods) account.Account {
	return account.Account{ID: 1, Role: r, State: account.StateActive, Methods: m}
}

// inState returns a as an account in state s.
func inState(s account.State, a account.Account) account.Account {
	a.State = s
	return a
}

// The methods most rows hold.
var (
	noMethods     = account.Methods{}
	passkey       = account.Methods{Passkeys: 1}
	password      = account.Methods{Password: true}
	passwordTOTP  = account.Methods{Password: true, TOTP: true}
	provider      = account.Methods{Providers: 1}
	everyMethod   = account.Methods{Passkeys: 1, Providers: 1, Password: true, TOTP: true}
	totpAlone     = account.Methods{TOTP: true}
	notAMethod    = auth.Method(200)
	allSignInWays = []auth.Method{
		auth.MethodPasskey, auth.MethodPasswordTOTP, auth.MethodPassword, auth.MethodPasswordRecovery,
		auth.MethodRecovered, auth.MethodProviderMFA, auth.MethodProviderTOTP, auth.MethodProvider,
		auth.MethodEnrolment,
	}
)

// spelling is a constant of a closed set and its database spelling.
type spelling[T any] struct {
	v T
	s string
}

// roundTrip checks that each constant in want is spelt as want says and
// parses back, that they are distinct, and that every spelling in refused,
// and every other case of theirs, is refused with ErrInvalid.
func roundTrip[T interface {
	comparable
	String() string
}](t *testing.T, set string, parse func(string) (T, error), want []spelling[T], refused ...string) {
	t.Helper()
	seen := map[T]bool{}
	for _, c := range want {
		if seen[c.v] {
			t.Errorf("%s %q is the same value as another constant", set, c.s)
		}
		seen[c.v] = true
		if got := c.v.String(); got != c.s {
			t.Errorf("%s %q: String() = %q", set, c.s, got)
		}
		if got, err := parse(c.s); err != nil || got != c.v {
			t.Errorf("Parse%s(%q) = %v, %v; want %v", set, c.s, got, err, c.v)
		}
	}
	refused = append(refused, "", " ", "unknown", "\xff")
	for _, c := range want {
		refused = append(refused, " "+c.s, c.s+" ", c.s+"s", upper(c.s))
	}
	for _, s := range refused {
		if _, err := parse(s); !errors.Is(err, account.ErrInvalid) {
			t.Errorf("Parse%s(%q) = %v; want ErrInvalid", set, s, err)
		}
	}
}

// upper upper-cases the letters a to z alone.
func upper(s string) string {
	b := []byte(s)
	for i, c := range b {
		if 'a' <= c && c <= 'z' {
			b[i] = c - 'a' + 'A'
		}
	}
	return string(b)
}

// The database spellings are written out, so that a change to one fails
// the tests: stored rows and the CLI's settings hold them.
func TestClosedSetsRoundTrip(t *testing.T) {
	roundTrip(t, "Role", account.ParseRole, []spelling[account.Role]{
		{account.RoleUser, "user"},
		{account.RoleTrusted, "trusted"},
		{account.RoleAdmin, "admin"},
		{account.RoleOwner, "owner"},
	}, "admins", "administrator", "root")
	roundTrip(t, "State", account.ParseState, []spelling[account.State]{
		{account.StatePending, "pending"}, {account.StateActive, "active"}, {account.StateDisabled, "disabled"},
	}, "enabled", "approved")
	roundTrip(t, "SignupMode", account.ParseSignupMode, []spelling[account.SignupMode]{
		{account.SignupClosed, "closed"}, {account.SignupApproval, "approval"}, {account.SignupOpen, "open"},
	}, "invite", "approve")
	roundTrip(t, "InviteMakers", account.ParseInviteMakers, []spelling[account.InviteMakers]{
		{account.InvitesByAdmins, "admins"}, {account.InvitesByEveryone, "everyone"},
	}, "admin", "users", "all")

	// A Role or State that is not one of the constants spells nothing.
	var noRole account.Role
	var noState account.State
	for _, s := range []string{
		noRole.String(), account.Role(200).String(), noState.String(), account.State(200).String(),
		account.SignupMode(200).String(), account.InviteMakers(200).String(),
	} {
		if s != "" {
			t.Errorf("a value outside its set's constants spells %q, want \"\"", s)
		}
	}
}

// Each refusal names every spelling, so that an operator reading it knows
// what to write instead, and never repeats what it refused.
func TestParseRefusalsNameEachSpelling(t *testing.T) {
	const odd = "zz-not-one"
	for _, c := range []struct {
		parse func(string) error
		want  string
	}{
		{func(s string) error { _, err := account.ParseRole(s); return err }, "a role must be user, trusted, admin or owner"},
		{func(s string) error { _, err := account.ParseState(s); return err }, "an account's state must be pending, active or disabled"},
		{func(s string) error { _, err := account.ParseSignupMode(s); return err }, "the sign-up mode must be closed, approval or open"},
		{func(s string) error { _, err := account.ParseInviteMakers(s); return err }, "the invites setting must be admins or everyone"},
	} {
		if err := c.parse(odd); err == nil || err.Error() != c.want {
			t.Errorf("refusing %q: %v; want %q", odd, err, c.want)
		}
	}
}

// The zero value of each setting is its default.
func TestZeroSettingsAreTheDefaults(t *testing.T) {
	var s account.Settings
	if s.Signup != account.SignupClosed || s.Invites != account.InvitesByAdmins {
		t.Errorf("the zero Settings = %+v; want sign-up closed and invites by admins", s)
	}
}

func TestPrivileged(t *testing.T) {
	for _, c := range []struct {
		role       account.Role
		privileged bool
	}{
		{user, false},
		{trusted, false},
		{admin, true},
		{owner, true},
		{0, false},
		{200, false},
	} {
		if got := c.role.Privileged(); got != c.privileged {
			t.Errorf("Role %v Privileged() = %t, want %t", c.role, got, c.privileged)
		}
	}
}

func TestAdmission(t *testing.T) {
	for _, c := range []struct {
		state account.State
		want  account.Admission
	}{
		{account.StateActive, account.AdmitActive},
		{account.StatePending, account.AdmitPending},
		{account.StateDisabled, account.AdmitDisabled},
		{0, 0},
		{200, 0},
	} {
		if got := inState(c.state, active(user, passkey)).Admission(); got != c.want {
			t.Errorf("State %d Admission() = %d, want %d", c.state, got, c.want)
		}
	}
}

func TestScope(t *testing.T) {
	full, enrol, rec := account.ScopeFull, account.ScopeEnrol, account.ScopeRecover
	providerTOTP := account.Methods{Providers: 1, TOTP: true}
	type row struct {
		a    account.Account
		m    auth.Method
		want account.Scope
	}
	rows := []row{
		{active(user, passkey), auth.MethodPasskey, full},
		{active(owner, passkey), auth.MethodPasskey, full},
		{active(user, passwordTOTP), auth.MethodPasswordTOTP, full},
		{active(admin, passwordTOTP), auth.MethodPasswordTOTP, full},
		{active(user, passwordTOTP), auth.MethodRecovered, full},
		{active(user, provider), auth.MethodProviderMFA, full},
		{active(admin, provider), auth.MethodProviderMFA, full},
		{active(user, providerTOTP), auth.MethodProviderTOTP, full},
		{active(owner, providerTOTP), auth.MethodProviderTOTP, full},
		// An account that is not active gets no full session, whatever the
		// method.
		{inState(account.StatePending, active(user, passkey)), auth.MethodPasskey, enrol},
		{inState(account.StateDisabled, active(user, passkey)), auth.MethodPasskey, enrol},
		{inState(account.StateDisabled, active(admin, passwordTOTP)), auth.MethodRecovered, enrol},
		{inState(account.StatePending, active(user, provider)), auth.MethodProviderMFA, enrol},
		{inState(0, active(user, passkey)), auth.MethodPasskey, enrol},
		{inState(200, active(user, passkey)), auth.MethodPasskey, enrol},
		{inState(account.StatePending, active(user, passwordTOTP)), auth.MethodPasswordRecovery, rec},
		{active(0, passkey), 0, 0},
		{active(user, passkey), notAMethod, 0},
	}
	// A password alone, and the provider alone, which is treated as a
	// password is, leave a session that can only enrol a second factor,
	// whatever the role and the methods. A password and a recovery code,
	// and an enrolment, give the same scope whatever the account and its
	// methods.
	for _, r := range everyRole {
		for _, m := range []account.Methods{noMethods, passkey, password, passwordTOTP, provider, everyMethod} {
			for _, a := range []account.Account{active(r, m), inState(account.StatePending, active(r, m))} {
				rows = append(rows,
					row{a, auth.MethodPassword, enrol},
					row{a, auth.MethodProvider, enrol},
					row{a, auth.MethodEnrolment, enrol})
			}
			rows = append(rows, row{active(r, m), auth.MethodPasswordRecovery, rec})
		}
	}
	for _, c := range rows {
		if got := c.a.Scope(c.m); got != c.want {
			t.Errorf("%v %v %+v, signed in with %q: Scope = %d, want %d", c.a.State, c.a.Role, c.a.Methods, c.m, got,
				c.want)
		}
	}
}

func TestStepUpCounts(t *testing.T) {
	for _, r := range everyRole {
		for _, a := range []account.Account{active(r, password), active(r, everyMethod)} {
			for _, m := range append([]auth.Method{0, notAMethod}, allSignInWays...) {
				var want bool
				switch m {
				case auth.MethodPasskey, auth.MethodPasswordTOTP, auth.MethodProviderMFA, auth.MethodProviderTOTP:
					want = true
				case auth.MethodPassword, auth.MethodProvider, auth.MethodPasswordRecovery, auth.MethodRecovered,
					auth.MethodEnrolment:
					want = false
				}
				if got := a.StepUpCounts(m); got != want {
					t.Errorf("%v %+v: StepUpCounts(%q) = %t, want %t", a.Role, a.Methods, m, got, want)
				}
			}
		}
	}
}

func TestCanRemove(t *testing.T) {
	passkeyPassword := account.Methods{Passkeys: 1, Password: true}
	passkeyPasswordTOTP := account.Methods{Passkeys: 1, Password: true, TOTP: true}
	// A TOTP key is a second factor, not a way to sign in: a removal that
	// leaves it alone leaves no way to sign in.
	for _, c := range []struct {
		a    account.Account
		x    account.Removal
		want error
	}{
		// Passkeys.
		{active(user, passkey), account.RemovePasskey, account.ErrLastMethod},
		{active(user, account.Methods{Passkeys: 2}), account.RemovePasskey, nil},
		{active(user, passkeyPasswordTOTP), account.RemovePasskey, nil},
		{active(owner, passkeyPasswordTOTP), account.RemovePasskey, nil},
		{active(user, passkeyPassword), account.RemovePasskey, account.ErrBelowRule},
		{active(admin, passkeyPassword), account.RemovePasskey, account.ErrBelowRule},
		{active(user, account.Methods{Passkeys: 1, TOTP: true}), account.RemovePasskey, account.ErrLastMethod},
		// The password.
		{active(user, passkeyPassword), account.RemovePassword, nil},
		{active(user, passkeyPasswordTOTP), account.RemovePassword, nil},
		{active(user, passwordTOTP), account.RemovePassword, account.ErrLastMethod},
		{active(admin, passwordTOTP), account.RemovePassword, account.ErrLastMethod},
		{active(user, password), account.RemovePassword, account.ErrLastMethod},
		// TOTP.
		{active(user, passwordTOTP), account.RemoveTOTP, account.ErrBelowRule},
		{active(trusted, passwordTOTP), account.RemoveTOTP, account.ErrBelowRule},
		{active(admin, passwordTOTP), account.RemoveTOTP, account.ErrBelowRule},
		{active(owner, passwordTOTP), account.RemoveTOTP, account.ErrBelowRule},
		{active(user, passkeyPasswordTOTP), account.RemoveTOTP, account.ErrBelowRule},
		{active(user, account.Methods{Passkeys: 1, TOTP: true}), account.RemoveTOTP, nil},
		{active(user, account.Methods{Providers: 1, TOTP: true}), account.RemoveTOTP, account.ErrBelowRule},
		{active(user, account.Methods{Providers: 1, Passkeys: 1, TOTP: true}), account.RemoveTOTP, nil},
		// The provider.
		{active(user, provider), account.UnlinkProvider, account.ErrLastMethod},
		{active(user, account.Methods{Providers: 1, Passkeys: 1}), account.UnlinkProvider, nil},
		{active(user, account.Methods{Providers: 1, Password: true, TOTP: true}), account.UnlinkProvider, nil},
		{active(user, account.Methods{Providers: 1, TOTP: true}), account.UnlinkProvider, account.ErrLastMethod},
		{active(user, account.Methods{Providers: 1, Passkeys: 1}), account.RemovePasskey, account.ErrBelowRule},
		// A provider is a way to sign in, so the password may go beside one
		// when what is left holds a second factor, as Missing judges it.
		{active(user, account.Methods{Providers: 1, Password: true, TOTP: true}), account.RemovePassword, nil},
		{active(user, account.Methods{Providers: 1, Password: true}), account.RemovePassword, account.ErrBelowRule},
		// Nothing of that kind to remove, or no removal at all.
		{active(user, passwordTOTP), account.RemovePasskey, account.ErrInvalid},
		{active(user, passkey), account.RemovePassword, account.ErrInvalid},
		{active(user, passkey), account.RemoveTOTP, account.ErrInvalid},
		{active(user, passkey), account.UnlinkProvider, account.ErrInvalid},
		{active(user, account.Methods{Passkeys: -1}), account.RemovePasskey, account.ErrInvalid},
		{active(user, everyMethod), 0, account.ErrInvalid},
		{active(user, everyMethod), 200, account.ErrInvalid},
	} {
		if err := c.a.CanRemove(c.x); !sameError(err, c.want) {
			t.Errorf("%v %+v: CanRemove(%d) = %v, want %v", c.a.Role, c.a.Methods, c.x, err, c.want)
		}
	}
}

func TestAfterPasswordAndProvider(t *testing.T) {
	passkeyPassword := account.Methods{Passkeys: 1, Password: true}
	for _, c := range []struct {
		a    account.Account
		want account.Next
	}{
		{active(user, passwordTOTP), account.NextSecondFactor},
		{active(admin, account.Methods{Passkeys: 1, Password: true, TOTP: true}), account.NextSecondFactor},
		// Otherwise an account with a passkey is asked for it, so that a
		// password alone never reaches it.
		{active(user, passkeyPassword), account.NextPasskey},
		{active(trusted, passkeyPassword), account.NextPasskey},
		{active(admin, passkeyPassword), account.NextPasskey},
		{active(owner, account.Methods{Passkeys: 2, Password: true}), account.NextPasskey},
		{active(0, passkeyPassword), account.NextPasskey},
	} {
		if got := c.a.AfterPassword(); got != c.want {
			t.Errorf("%v %+v: AfterPassword = %d, want %d", c.a.Role, c.a.Methods, got, c.want)
		}
	}
	// A password alone, with no second factor and no passkey, signs in to
	// enrol a second factor, whatever the role.
	for _, r := range everyRole {
		if got := active(r, password).AfterPassword(); got != account.NextSignIn {
			t.Errorf("%v %+v: AfterPassword = %d, want NextSignIn", r, password, got)
		}
	}
	for _, c := range []struct {
		m      account.Methods
		mfa    account.ProviderMFA
		want   account.Next
		method auth.Method
	}{
		{provider, account.ProviderMFAAsserted, account.NextSignIn, auth.MethodProviderMFA},
		{everyMethod, account.ProviderMFAAsserted, account.NextSignIn, auth.MethodProviderMFA},
		{account.Methods{Providers: 1, TOTP: true}, account.ProviderMFAAbsent, account.NextSecondFactor, 0},
		// With TOTP, the second step also offers the passkeys.
		{account.Methods{Providers: 1, Passkeys: 1, TOTP: true}, account.ProviderMFAAbsent, account.NextSecondFactor, 0},
		{account.Methods{Providers: 1, Passkeys: 2}, account.ProviderMFAAbsent, account.NextPasskey, 0},
		{provider, account.ProviderMFAAbsent, account.NextSignIn, auth.MethodProvider},
		{account.Methods{Providers: 1, Password: true}, account.ProviderMFAAbsent, account.NextSignIn, auth.MethodProvider},
		{everyMethod, 200, 0, 0},
	} {
		next, method := active(user, c.m).AfterProvider(c.mfa)
		if next != c.want || method != c.method {
			t.Errorf("%+v, provider MFA %d: AfterProvider = %d, %q; want %d, %q", c.m, c.mfa, next, method, c.want, c.method)
		}
	}
	var mfa account.ProviderMFA
	if mfa != account.ProviderMFAAbsent {
		t.Errorf("the zero ProviderMFA is %d, want ProviderMFAAbsent: a token asserts nothing unless it says so", mfa)
	}
}

func TestMissing(t *testing.T) {
	nothing, first := account.MissingNothing, account.MissingFirstMethod
	pw, second := account.MissingPassword, account.MissingSecondFactor
	for _, c := range []struct {
		a    account.Account
		want account.Missing
	}{
		{active(user, noMethods), first},
		{active(owner, noMethods), first},
		{active(user, account.Methods{Providers: 1, TOTP: true}), nothing},
		{active(user, account.Methods{Providers: 1, Passkeys: 1}), nothing},
		// A password reset keeps the second factor: the password is next.
		{active(user, totpAlone), pw},
		{active(admin, totpAlone), pw},
		{active(owner, passwordTOTP), nothing},
		{active(user, passkey), nothing},
		{active(owner, passkey), nothing},
		{active(user, account.Methods{Passkeys: 1, TOTP: true}), nothing},
		// A password account keeps its TOTP key, even beside a passkey.
		{active(user, account.Methods{Passkeys: 1, Password: true}), second},
		{active(user, everyMethod), nothing},
		{active(user, account.Methods{Passkeys: -1, Providers: -1}), first},
	} {
		if got := c.a.Missing(); got != c.want {
			t.Errorf("%v %+v: Missing = %d, want %d", c.a.Role, c.a.Methods, got, c.want)
		}
	}
	// A password, or a linked provider, with no second factor beside it is
	// short of one, whatever the role.
	for _, r := range everyRole {
		for _, m := range []account.Methods{password, provider} {
			if got := active(r, m).Missing(); got != second {
				t.Errorf("%v %+v: Missing = %d, want MissingSecondFactor", r, m, got)
			}
		}
	}
}
