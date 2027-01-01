// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/passkeytest"
)

// passwordsOff makes w's Passkeys those of a site whose operator has
// turned password sign-in off.
func (w *passkeyWorld) passwordsOff(t *testing.T) {
	t.Helper()
	d := w.passkeyDeps(t, httpsBase)
	d.Ways.Passwords = config.PasswordSignInOff
	var err error
	if w.passkeys, err = app.NewPasskeys(d); err != nil {
		t.Fatalf("NewPasskeys: %v", err)
	}
}

// TestResetLinkNeverPassesAKeptApp: while password sign-in is off, an
// account a reset left with its app alone has no way to sign in, and its
// link's session sets up a passkey in place of the password; but only
// once the app's current code is given, so that the link alone never
// gets past the app the account kept. The recovery codes it kept, of no
// use with no password, go once the passkey is set up.
func TestResetLinkNeverPassesAKeptApp(t *testing.T) {
	t.Parallel()
	w := newPasskeyWorld(t)
	w.passwordsOff(t)
	kai := w.account(t, "kai", account.RoleUser, account.StateActive)
	key := w.totp(t, kai.ID)
	// The recovery codes kai kept beside the password the reset took.
	w.recoveryCodes(t, kai.ID)
	value := w.linkSession(t, kai)
	s := loaded(t, w.sessions, value, "the link's session")

	if _, err := w.add(t, value, auth.Token{}, "Phone", passkeytest.Answer{}); !errors.As(err, new(*app.ForbiddenError)) {
		t.Errorf("an add with no code = %v, want *ForbiddenError", err)
	}
	if n := w.passkeysOf(t, kai.ID); n != 0 {
		t.Fatalf("the link alone made %d passkeys, want none", n)
	}
	if _, err := w.passkeys.BeginAdd(t.Context(), s, &app.TypedCurrent{Value: "000000"}, auth.Token{},
		app.DeviceCookie{}); !errors.As(err, new(*app.InvalidError)) {
		t.Errorf("an add begun with a wrong code = %v, want *InvalidError", err)
	}
	if n := w.passkeysOf(t, kai.ID); n != 0 {
		t.Fatalf("a wrong code made %d passkeys, want none", n)
	}

	c, err := w.passkeys.BeginAdd(t.Context(), s, &app.TypedCurrent{Value: codeAt(t, key, w.now()).Reveal()}, auth.Token{},
		app.DeviceCookie{})
	if err != nil {
		t.Fatalf("an add begun with the app's code = %v", err)
	}
	r, err := w.add(t, value, token(t, c.Value), "Phone", passkeytest.Answer{})
	if err != nil {
		t.Fatalf("the add after the code = %v", err)
	}
	if _, next := r.(*app.SignInNext); !next {
		t.Errorf("the add after the code came to %T, want *SignInNext, as a link's session ends", r)
	}
	if n := w.passkeysOf(t, kai.ID); n != 1 {
		t.Errorf("the add after the code made %d passkeys, want 1", n)
	}
	// A recovery code works only beside a password, which kai has no more.
	if n := count(t, w.s, `SELECT count(*) FROM recovery_codes WHERE user_id = ?`, kai.ID); n != 0 {
		t.Errorf("%d recovery codes kept once the enrolment ended with an app and a passkey, want none", n)
	}
}

// TestNoPasskeyInPlaceOfAWayIn: while password sign-in is off, an account
// that still has a way to sign in, a link to the provider beside its app
// or a passkey it kept, is offered no passkey in place of its password,
// and its link's session adds none.
func TestNoPasskeyInPlaceOfAWayIn(t *testing.T) {
	t.Parallel()
	for name, m := range map[string]account.Methods{
		"the provider and an app": {Providers: 1, TOTP: true},
		"a passkey kept":          {Passkeys: 1},
		"a passkey and an app":    {Passkeys: 1, TOTP: true},
	} {
		got, err := app.OffersOf(account.ScopeEnrol, account.Account{ID: 1, Methods: m}, app.StartLink,
			app.SignInWays{Passwords: config.PasswordSignInOff})
		if err != nil {
			t.Fatal(err)
		}
		if slices.Contains(got, app.ChoosePasskey) || slices.Contains(got, app.ChooseCodeThenPasskey) {
			t.Errorf("a link's session of an account with %s is offered %v, want no passkey", name, got)
		}
	}

	w := newPasskeyWorld(t)
	w.passwordsOff(t)
	lia := w.account(t, "lia", account.RoleUser, account.StateActive)
	w.give(t, lia.ID)
	value := w.linkSession(t, lia)
	if _, err := w.add(t, value, auth.Token{}, "Phone", passkeytest.Answer{}); !errors.As(err, new(*app.ForbiddenError)) {
		t.Errorf("an add by the link's session of an account that kept a passkey = %v, want *ForbiddenError", err)
	}
	if n := w.passkeysOf(t, lia.ID); n != 1 {
		t.Errorf("the account holds %d passkeys, want the 1 it kept", n)
	}
}

// TestResetLinkSignsInAWayKept: while password sign-in is off, the link of
// a password's reset starts no session for an account that kept a way to
// sign in, a passkey or a link to the provider: it has nothing to set up,
// and its browser goes to sign in that way. An account the reset left
// with its app alone gets the session that sets up a passkey after the
// app's code.
func TestResetLinkSignsInAWayKept(t *testing.T) {
	t.Parallel()
	w := newLinkWorld(t)
	d := w.linksDeps(t)
	d.Ways.Passwords = config.PasswordSignInOff
	var err error
	if w.links, err = app.NewLinks(d); err != nil {
		t.Fatalf("NewLinks: %v", err)
	}
	mia := w.account(t, "mia", account.RoleUser, account.StateActive)
	w.password(t, mia.ID, "a long enough password for mia")
	w.passkey(t, mia.ID)
	used := w.use(t, w.reset(t, "mia", app.ResetPassword))
	if !used.SignIn {
		t.Error("the link of an account that kept a passkey started a session, want its browser sent to sign in")
	}
	if used.Session.MaxAge >= 0 {
		t.Errorf("the link gave a session cookie of MaxAge %d, want one that expires the browser's", used.Session.MaxAge)
	}
	var live int
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT COUNT(*) FROM sessions WHERE user_id = ?`, mia.ID).
		Scan(&live); err != nil || live != 0 {
		t.Errorf("%d sessions of the account, %v; want none", live, err)
	}

	noa := w.account(t, "noa", account.RoleUser, account.StateActive)
	w.password(t, noa.ID, "a long enough password for noa")
	w.totp(t, noa.ID)
	if used := w.use(t, w.reset(t, "noa", app.ResetPassword)); used.SignIn || used.Session.Value == "" {
		t.Errorf("the link of an account left with its app alone sends it to sign in: %t, with a session: %t; want "+
			"the session that sets up a passkey", used.SignIn, used.Session.Value != "")
	}
}

// TestNoWayInByAProviderGone: a link to the provider is a way in only
// while the site offers that provider. An account whose link the site
// no longer counts, as after its issuer is removed, holds its app alone,
// and is offered the app's code then a passkey while password sign-in is
// off, or a new password while it is on; one whose link counts is
// offered nothing while password sign-in is off. End to end, the reset's
// link of an account linked to a provider the site no longer offers
// starts the session that sets it up.
func TestNoWayInByAProviderGone(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		pw   config.PasswordSignIn
		want app.EnrolChoice
	}{
		{config.PasswordSignInOff, app.ChooseCodeThenPasskey},
		{config.PasswordSignInOffPasskeysOnly, app.ChooseCodeThenPasskey},
		{config.PasswordSignInOn, app.ChoosePassword},
	} {
		ways := app.SignInWays{Passwords: tc.pw}
		dead := account.Account{ID: 1, Methods: account.Methods{TOTP: true}}
		got, err := app.OffersOf(account.ScopeEnrol, dead, app.StartLink, ways)
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(got, []app.EnrolChoice{tc.want}) {
			t.Errorf("passwords %v, with the link not counted: the link's session is offered %v, want %v", tc.pw,
				got, []app.EnrolChoice{tc.want})
		}
		live := account.Account{ID: 1, Methods: account.Methods{Providers: 1, TOTP: true}}
		got, err = app.OffersOf(account.ScopeEnrol, live, app.StartLink, ways)
		if err != nil {
			t.Fatal(err)
		}
		if !tc.pw.Allows() && len(got) != 0 {
			t.Errorf("passwords %v, with the link counted: the link's session is offered %v, want none", tc.pw,
				got)
		}
	}

	w := newLinkWorld(t)
	d := w.linksDeps(t)
	d.Ways = app.SignInWays{Passwords: config.PasswordSignInOffPasskeysOnly}
	var err error
	if w.links, err = app.NewLinks(d); err != nil {
		t.Fatalf("NewLinks: %v", err)
	}
	ida := w.account(t, "ida", account.RoleUser, account.StateActive)
	w.password(t, ida.ID, "a long enough password for ida")
	w.totp(t, ida.ID)
	exec(t, w.s, `INSERT INTO oidc_identities (user_id, issuer, subject, created_at) VALUES (?, ?, ?, ?)`, ida.ID,
		"https://id.example", "ida-at-provider", ms(w.now()))
	if used := w.use(t, w.reset(t, "ida", app.ResetPassword)); used.SignIn || used.Session.Value == "" {
		t.Errorf("the link of an account linked to a provider the site no longer offers sends it to sign in: %t; "+
			"want the session that sets up a passkey", used.SignIn)
	}
}
