// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package account_test

import (
	"errors"
	"testing"

	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/auth"
)

// The roles and rules each table row is read under.
const (
	user     = account.RoleUser
	trusted  = account.RoleTrusted
	admin    = account.RoleAdmin
	owner    = account.RoleOwner
	required = account.MFARequired
	relaxed  = account.MFARelaxed
)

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
	roundTrip(t, "MFARule", account.ParseMFARule, []spelling[account.MFARule]{
		{account.MFARequired, "required"}, {account.MFARelaxed, "relaxed"},
	}, "off", "on", "optional")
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
		account.MFARule(200).String(), account.SignupMode(200).String(), account.InviteMakers(200).String(),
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
		{func(s string) error { _, err := account.ParseMFARule(s); return err }, "the MFA rule must be required or relaxed"},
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
	if s.Signup != account.SignupClosed || s.Invites != account.InvitesByAdmins || s.MFA != account.MFARequired {
		t.Errorf("the zero Settings = %+v; want sign-up closed, invites by admins and MFA required", s)
	}
}

func TestPrivilegedAndPasswordAlone(t *testing.T) {
	for _, c := range []struct {
		role       account.Role
		privileged bool
		alone      bool // under the relaxed rule
	}{
		{user, false, true},
		{trusted, false, true},
		{admin, true, false},
		{owner, true, false},
		{0, false, false},
		{200, false, false},
	} {
		a := active(c.role, password)
		if got := c.role.Privileged(); got != c.privileged {
			t.Errorf("Role %v Privileged() = %t, want %t", c.role, got, c.privileged)
		}
		if got := a.PasswordAlone(relaxed); got != c.alone {
			t.Errorf("Role %v PasswordAlone(relaxed) = %t, want %t", c.role, got, c.alone)
		}
		if a.PasswordAlone(required) {
			t.Errorf("Role %v PasswordAlone(required) = true, want false", c.role)
		}
		if a.PasswordAlone(account.MFARule(200)) {
			t.Errorf("Role %v PasswordAlone(MFARule(200)) = true, want false", c.role)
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
		rule account.MFARule
		m    auth.Method
		want account.Scope
	}
	rows := []row{
		{active(user, passkey), required, auth.MethodPasskey, full},
		{active(owner, passkey), required, auth.MethodPasskey, full},
		{active(user, passwordTOTP), required, auth.MethodPasswordTOTP, full},
		{active(admin, passwordTOTP), required, auth.MethodPasswordTOTP, full},
		{active(user, password), relaxed, auth.MethodPassword, full},
		{active(trusted, password), relaxed, auth.MethodPassword, full},
		// The required rule, and always the owner and admins: a password
		// alone leaves a session that can only enrol a second factor.
		{active(user, password), required, auth.MethodPassword, enrol},
		{active(trusted, password), required, auth.MethodPassword, enrol},
		{active(admin, password), relaxed, auth.MethodPassword, enrol},
		{active(owner, password), relaxed, auth.MethodPassword, enrol},
		{active(user, passwordTOTP), required, auth.MethodRecovered, full},
		{active(owner, passwordTOTP), relaxed, auth.MethodRecovered, full},
		{active(user, provider), required, auth.MethodProviderMFA, full},
		{active(admin, provider), required, auth.MethodProviderMFA, full},
		{active(user, providerTOTP), required, auth.MethodProviderTOTP, full},
		{active(owner, providerTOTP), required, auth.MethodProviderTOTP, full},
		// The provider alone is treated as a password is.
		{active(user, provider), required, auth.MethodProvider, enrol},
		{active(user, provider), relaxed, auth.MethodProvider, full},
		{active(trusted, provider), relaxed, auth.MethodProvider, full},
		{active(admin, provider), relaxed, auth.MethodProvider, enrol},
		{active(owner, provider), relaxed, auth.MethodProvider, enrol},
		// An account that is not active gets no full session, whatever the
		// method.
		{inState(account.StatePending, active(user, passkey)), required, auth.MethodPasskey, enrol},
		{inState(account.StateDisabled, active(user, passkey)), required, auth.MethodPasskey, enrol},
		{inState(account.StatePending, active(user, password)), relaxed, auth.MethodPassword, enrol},
		{inState(account.StateDisabled, active(admin, passwordTOTP)), required, auth.MethodRecovered, enrol},
		{inState(account.StatePending, active(user, provider)), required, auth.MethodProviderMFA, enrol},
		{inState(0, active(user, passkey)), required, auth.MethodPasskey, enrol},
		{inState(200, active(user, passkey)), required, auth.MethodPasskey, enrol},
		{inState(account.StatePending, active(user, passwordTOTP)), required, auth.MethodPasswordRecovery, rec},
		// A role that is not one of the constants never keeps a password
		// alone.
		{active(0, password), relaxed, auth.MethodPassword, enrol},
		{active(0, passkey), required, 0, 0},
		{active(user, passkey), required, notAMethod, 0},
	}
	// A password and a recovery code, and an enrolment, give the same
	// scope whatever the account, its methods and the rule.
	for _, r := range []account.Role{user, trusted, admin, owner} {
		for _, m := range []account.Methods{noMethods, passkey, password, passwordTOTP, provider, everyMethod} {
			for _, rule := range []account.MFARule{required, relaxed} {
				rows = append(rows,
					row{active(r, m), rule, auth.MethodPasswordRecovery, rec},
					row{active(r, m), rule, auth.MethodEnrolment, enrol},
					row{inState(account.StatePending, active(r, m)), rule, auth.MethodEnrolment, enrol})
			}
		}
	}
	for _, c := range rows {
		if got := c.a.Scope(c.rule, c.m); got != c.want {
			t.Errorf("%v %v %+v, rule %v, signed in with %q: Scope = %d, want %d",
				c.a.State, c.a.Role, c.a.Methods, c.rule, c.m, got, c.want)
		}
	}
}

func TestStepUpCounts(t *testing.T) {
	for _, c := range []struct {
		a     account.Account
		rule  account.MFARule
		alone bool // whether PasswordAlone holds
	}{
		{active(user, password), relaxed, true},
		{active(trusted, password), relaxed, true},
		{active(user, password), required, false},
		{active(admin, password), relaxed, false},
		{active(owner, everyMethod), relaxed, false},
	} {
		for _, m := range append([]auth.Method{0, notAMethod}, allSignInWays...) {
			var want bool
			switch m {
			case auth.MethodPasskey, auth.MethodPasswordTOTP, auth.MethodProviderMFA, auth.MethodProviderTOTP:
				want = true
			case auth.MethodPassword, auth.MethodProvider:
				want = c.alone
			case auth.MethodPasswordRecovery, auth.MethodRecovered, auth.MethodEnrolment:
				want = false
			}
			if got := c.a.StepUpCounts(c.rule, m); got != want {
				t.Errorf("%v, rule %v: StepUpCounts(%q) = %t, want %t", c.a.Role, c.rule, m, got, want)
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
		rule account.MFARule
		x    account.Removal
		want error
	}{
		// Passkeys.
		{active(user, passkey), required, account.RemovePasskey, account.ErrLastMethod},
		{active(user, passkey), relaxed, account.RemovePasskey, account.ErrLastMethod},
		{active(user, account.Methods{Passkeys: 2}), required, account.RemovePasskey, nil},
		{active(user, passkeyPasswordTOTP), required, account.RemovePasskey, nil},
		{active(owner, passkeyPasswordTOTP), required, account.RemovePasskey, nil},
		{active(user, passkeyPassword), required, account.RemovePasskey, account.ErrBelowRule},
		{active(user, passkeyPassword), relaxed, account.RemovePasskey, nil},
		{active(admin, passkeyPassword), relaxed, account.RemovePasskey, account.ErrBelowRule},
		{active(user, account.Methods{Passkeys: 1, TOTP: true}), required, account.RemovePasskey, account.ErrLastMethod},
		// The password.
		{active(user, passkeyPassword), required, account.RemovePassword, nil},
		{active(user, passkeyPasswordTOTP), required, account.RemovePassword, nil},
		{active(user, passwordTOTP), required, account.RemovePassword, account.ErrLastMethod},
		{active(admin, passwordTOTP), relaxed, account.RemovePassword, account.ErrLastMethod},
		{active(user, password), relaxed, account.RemovePassword, account.ErrLastMethod},
		// TOTP.
		{active(user, passwordTOTP), required, account.RemoveTOTP, account.ErrBelowRule},
		{active(user, passkeyPasswordTOTP), required, account.RemoveTOTP, account.ErrBelowRule},
		{active(user, passwordTOTP), relaxed, account.RemoveTOTP, nil},
		{active(trusted, passwordTOTP), relaxed, account.RemoveTOTP, nil},
		{active(admin, passwordTOTP), relaxed, account.RemoveTOTP, account.ErrBelowRule},
		{active(owner, passwordTOTP), relaxed, account.RemoveTOTP, account.ErrBelowRule},
		{active(user, account.Methods{Passkeys: 1, TOTP: true}), required, account.RemoveTOTP, nil},
		{active(user, account.Methods{Providers: 1, TOTP: true}), required, account.RemoveTOTP, account.ErrBelowRule},
		{active(user, account.Methods{Providers: 1, Passkeys: 1, TOTP: true}), required, account.RemoveTOTP, nil},
		// The provider.
		{active(user, provider), required, account.UnlinkProvider, account.ErrLastMethod},
		{active(user, provider), relaxed, account.UnlinkProvider, account.ErrLastMethod},
		{active(user, account.Methods{Providers: 1, Passkeys: 1}), required, account.UnlinkProvider, nil},
		{active(user, account.Methods{Providers: 1, Password: true, TOTP: true}), required, account.UnlinkProvider, nil},
		{active(user, account.Methods{Providers: 1, TOTP: true}), required, account.UnlinkProvider, account.ErrLastMethod},
		{active(user, account.Methods{Providers: 1, Passkeys: 1}), required, account.RemovePasskey, account.ErrBelowRule},
		{active(user, account.Methods{Providers: 1, Passkeys: 1}), relaxed, account.RemovePasskey, nil},
		// A provider is a way to sign in, so the password may go beside one
		// when what is left meets the rule, as Missing judges it.
		{active(user, account.Methods{Providers: 1, Password: true, TOTP: true}), required, account.RemovePassword, nil},
		{active(user, account.Methods{Providers: 1, Password: true}), relaxed, account.RemovePassword, nil},
		{active(user, account.Methods{Providers: 1, Password: true}), required, account.RemovePassword, account.ErrBelowRule},
		// Nothing of that kind to remove, or no removal at all.
		{active(user, passwordTOTP), required, account.RemovePasskey, account.ErrInvalid},
		{active(user, passkey), required, account.RemovePassword, account.ErrInvalid},
		{active(user, passkey), required, account.RemoveTOTP, account.ErrInvalid},
		{active(user, passkey), required, account.UnlinkProvider, account.ErrInvalid},
		{active(user, account.Methods{Passkeys: -1}), required, account.RemovePasskey, account.ErrInvalid},
		{active(user, everyMethod), required, 0, account.ErrInvalid},
		{active(user, everyMethod), required, 200, account.ErrInvalid},
	} {
		if err := c.a.CanRemove(c.rule, c.x); !sameError(err, c.want) {
			t.Errorf("%v %+v, rule %v: CanRemove(%d) = %v, want %v", c.a.Role, c.a.Methods, c.rule, c.x, err, c.want)
		}
	}
}

func TestAfterPasswordAndProvider(t *testing.T) {
	passkeyPassword := account.Methods{Passkeys: 1, Password: true}
	for _, c := range []struct {
		a    account.Account
		rule account.MFARule
		want account.Next
	}{
		{active(user, passwordTOTP), required, account.NextSecondFactor},
		{active(user, passwordTOTP), relaxed, account.NextSecondFactor},
		{active(admin, account.Methods{Passkeys: 1, Password: true, TOTP: true}), required, account.NextSecondFactor},
		// A password alone signs in only where the rule lets the account
		// keep one, or, with no passkey, to enrol a second factor.
		{active(user, password), required, account.NextSignIn},
		{active(user, password), relaxed, account.NextSignIn},
		{active(admin, password), relaxed, account.NextSignIn},
		// Otherwise an account with a passkey is asked for it, so that a
		// password alone never reaches it.
		{active(user, passkeyPassword), required, account.NextPasskey},
		{active(user, passkeyPassword), relaxed, account.NextSignIn},
		{active(trusted, passkeyPassword), relaxed, account.NextSignIn},
		{active(admin, passkeyPassword), relaxed, account.NextPasskey},
		{active(owner, account.Methods{Passkeys: 2, Password: true}), required, account.NextPasskey},
		{active(0, passkeyPassword), relaxed, account.NextPasskey},
	} {
		if got := c.a.AfterPassword(c.rule); got != c.want {
			t.Errorf("%v %+v, rule %v: AfterPassword = %d, want %d", c.a.Role, c.a.Methods, c.rule, got, c.want)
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
		rule account.MFARule
		want account.Missing
	}{
		{active(user, noMethods), required, first},
		{active(owner, noMethods), relaxed, first},
		{active(user, provider), required, second},
		{active(user, provider), relaxed, nothing},
		{active(trusted, provider), relaxed, nothing},
		{active(admin, provider), relaxed, second},
		{active(user, account.Methods{Providers: 1, TOTP: true}), required, nothing},
		{active(user, account.Methods{Providers: 1, Passkeys: 1}), required, nothing},
		// A password reset keeps the second factor: the password is next.
		{active(user, totpAlone), required, pw},
		{active(admin, totpAlone), relaxed, pw},
		{active(user, password), required, second},
		{active(user, password), relaxed, nothing},
		{active(trusted, password), relaxed, nothing},
		{active(admin, password), relaxed, second},
		{active(owner, password), relaxed, second},
		{active(0, password), relaxed, second},
		{active(owner, passwordTOTP), required, nothing},
		{active(user, passkey), required, nothing},
		{active(owner, passkey), required, nothing},
		{active(user, account.Methods{Passkeys: 1, TOTP: true}), required, nothing},
		// A password account keeps its TOTP key while the rule is required,
		// even beside a passkey.
		{active(user, account.Methods{Passkeys: 1, Password: true}), required, second},
		{active(user, account.Methods{Passkeys: 1, Password: true}), relaxed, nothing},
		{active(user, everyMethod), required, nothing},
		{active(user, account.Methods{Passkeys: -1, Providers: -1}), required, first},
	} {
		if got := c.a.Missing(c.rule); got != c.want {
			t.Errorf("%v %+v, rule %v: Missing = %d, want %d", c.a.Role, c.a.Methods, c.rule, got, c.want)
		}
	}
}
