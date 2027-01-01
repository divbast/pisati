// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"crypto/rand"
	"log/slog"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/site"
)

// adminOf returns ByAdmin of a new session of the account a, signed in
// with m now.
func (w *world) adminOf(t *testing.T, a account.Account, m auth.Method) app.ByAdmin {
	t.Helper()
	c := renewWith(t, w.sessions, a.ID, m, firefoxOnMac)
	return app.ByAdmin{Session: loaded(t, w.sessions, c.Value, "the admin's session")}
}

// panelChanges are changes an admin makes to the account u, each
// returning its error.
func (w *world) panelChanges(t *testing.T, u account.Account) map[string]func(app.ByAdmin) error {
	t.Helper()
	ctx := t.Context()
	return map[string]func(app.ByAdmin) error{
		"SetRole": func(by app.ByAdmin) error { return w.accounts.SetRole(ctx, by, u.Username, account.RoleTrusted) },
		"Disable": func(by app.ByAdmin) error { return w.accounts.Disable(ctx, by, u.Username) },
		"SignOutUser": func(by app.ByAdmin) error {
			_, err := w.accounts.SignOutUser(ctx, by, u.Username)
			return err
		},
		"Delete": func(by app.ByAdmin) error {
			return w.accounts.Delete(ctx, &app.DeleteByAdmin{Session: by.Session, Username: u.Username, Typed: "uma"})
		},
	}
}

// wantUntouched checks the account u is as it was made: an active user
// with only its making in its security log.
func (w *world) wantUntouched(t *testing.T, u account.Account, when string) {
	t.Helper()
	got, ok, err := w.accounts.Get(t.Context(), u.ID)
	if err != nil || !ok || got.Role != account.RoleUser || got.State != account.StateActive {
		t.Errorf("%s: uma is %+v, %t, %v; want an active user", when, got, ok, err)
	}
	w.wantKinds(t, u.ID, app.EventAccountCreated)
}

func TestNonAdminIsNotFound(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	uma := w.create(t, "uma", account.RoleUser, app.OriginCLI)
	tia := w.create(t, "tia", account.RoleTrusted, app.OriginCLI)
	ada := w.create(t, "ada", account.RoleAdmin, app.OriginCLI)
	ended := w.adminOf(t, ada, auth.MethodPasskey)
	if _, err := w.sessions.Destroy(t.Context(), ended.Session); err != nil {
		t.Fatal(err)
	}
	invites, err := app.NewInvites(app.InvitesDeps{
		Store: w.store, Logger: slog.New(slog.DiscardHandler), Clock: w.clock.now, Rand: rand.Reader,
		Mode: site.ModeMulti,
	})
	if err != nil {
		t.Fatal(err)
	}
	inv, _, err := invites.Make(t.Context(), &app.MakerOperator{}, app.InviteSpec{Expiry: app.Expiry7Days, Uses: 1})
	if err != nil {
		t.Fatal(err)
	}
	for name, by := range map[string]app.ByAdmin{
		"no session":                   {},
		"a trusted account":            w.adminOf(t, tia, auth.MethodPasskey),
		"an admin with a password":     w.adminOf(t, ada, auth.MethodPassword),
		"an admin whose session ended": ended,
	} {
		for change, do := range w.panelChanges(t, uma) {
			if err := do(by); !isNotFound(err) {
				t.Errorf("%s by %s: %v, want *app.NotFoundError", change, name, err)
			}
		}
		// Every invite of the site is the panel's to list and withdraw.
		listed := 0
		if err := invites.List(t.Context(), &app.MakerAdmin{Session: by.Session}, func(app.Invite) error {
			listed++
			return nil
		}); !isNotFound(err) || listed != 0 {
			t.Errorf("List of the invites by %s: %d listed, %v; want none, *app.NotFoundError", name, listed, err)
		}
		if err := invites.Revoke(t.Context(), &app.MakerAdmin{Session: by.Session}, inv.ID); !isNotFound(err) {
			t.Errorf("Revoke of an invite by %s: %v, want *app.NotFoundError", name, err)
		}
		// An account that does not exist answers the same.
		if err := w.accounts.Disable(t.Context(), by, username(t, "nobody-here")); !isNotFound(err) {
			t.Errorf("Disable of no account by %s: %v, want *app.NotFoundError", name, err)
		}
	}
	w.wantUntouched(t, uma, "after the refusals")
	// The panel makes no invite, even for an admin who may use it.
	_, _, err = invites.Make(t.Context(), &app.MakerAdmin{Session: w.adminOf(t, ada, auth.MethodPasskey).Session},
		app.InviteSpec{Expiry: app.Expiry7Days, Uses: 1})
	if !isForbidden(err) {
		t.Errorf("Make by an admin: %v, want *app.ForbiddenError", err)
	}
}

func TestStaleAdminIsStepUp(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	uma := w.create(t, "uma", account.RoleUser, app.OriginCLI)
	ada := w.create(t, "ada", account.RoleAdmin, app.OriginCLI)
	by := w.adminOf(t, ada, auth.MethodPasskey)
	w.clock.set(start.Add(auth.StepUpWindow + time.Second))
	for change, do := range w.panelChanges(t, uma) {
		if err := do(by); !isStepUpRequired(err) {
			t.Errorf("%s by a stale admin: %v, want *app.StepUpRequiredError", change, err)
		}
	}
	// The missing account asks for the step-up too, so that it tells
	// nothing until then.
	if err := w.accounts.Disable(t.Context(), by, username(t, "nobody-here")); !isStepUpRequired(err) {
		t.Errorf("Disable of no account by a stale admin: %v, want *app.StepUpRequiredError", err)
	}
	w.wantUntouched(t, uma, "after the refusals")
}

func TestDemotedMidwayChangesNothing(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	uma := w.create(t, "uma", account.RoleUser, app.OriginCLI)
	ada := w.create(t, "ada", account.RoleAdmin, app.OriginCLI)
	by := w.adminOf(t, ada, auth.MethodPasskey)
	// The operator makes ada a user after her page was loaded.
	if err := w.accounts.SetRole(t.Context(), app.ByOperator{}, ada.Username, account.RoleUser); err != nil {
		t.Fatal(err)
	}
	mark := lastEntry(t, w)
	for change, do := range w.panelChanges(t, uma) {
		if err := do(by); !isNotFound(err) {
			t.Errorf("%s by a demoted admin: %v, want *app.NotFoundError", change, err)
		}
	}
	w.wantUntouched(t, uma, "after the refusals")
	wantNoEntry(t, w, mark, "after the refusals")
}

func TestSecurityLogSaysAnAdmin(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	uma := w.create(t, "uma", account.RoleUser, app.OriginCLI)
	ada := w.create(t, "ada", account.RoleAdmin, app.OriginCLI)
	if err := w.accounts.Disable(t.Context(), w.adminOf(t, ada, auth.MethodPasskey), uma.Username); err != nil {
		t.Fatalf("Disable by an admin: %v", err)
	}
	e := w.wantKinds(t, uma.ID, app.EventDisabled, app.EventAccountCreated)[0]
	if e.Actor != app.ActorAdmin || e.Agent != (auth.Agent{}) {
		t.Errorf("the event %+v, want an admin's, with no browser", e)
	}
}
