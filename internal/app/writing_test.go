// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"errors"
	"testing"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/auth"
)

func TestEditorStartsOnPad(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	a := w.create(t, "alice", account.RoleUser, app.OriginCLI)
	s := loaded(t, w.sessions, renew(t, w.sessions, a.ID).Value, "alice's session")
	if got, err := app.NewWriting(w.store).Editor(t.Context(), s); err != nil || got != account.EditorPad {
		t.Errorf("Editor = %v, %v, want pad", got, err)
	}
}

func TestSetEditor(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	a := w.create(t, "alice", account.RoleUser, app.OriginCLI)
	s := loaded(t, w.sessions, renew(t, w.sessions, a.ID).Value, "alice's session")
	enrolling := loaded(t, w.sessions, renewWith(t, w.sessions, a.ID, auth.MethodEnrolment, firefoxOnMac).Value,
		"an enrolling session")
	w.clock.set(start.Add(auth.StepUpWindow))
	writing := app.NewWriting(w.store)

	for _, want := range []account.Editor{account.EditorRich, account.EditorPad} {
		if err := writing.SetEditor(t.Context(), s, want); err != nil {
			t.Fatalf("SetEditor(%v): %v", want, err)
		}
		if got, err := writing.Editor(t.Context(), s); err != nil || got != want {
			t.Errorf("Editor = %v, %v, want %v", got, err, want)
		}
	}
	if err := writing.SetEditor(t.Context(), s, account.Editor(255)); !errors.Is(err, account.ErrInvalid) {
		t.Errorf("SetEditor with an invalid editor = %v, want account.ErrInvalid", err)
	}
	if err := writing.SetEditor(t.Context(), enrolling, account.EditorRich); !isWritingForbidden(err) {
		t.Errorf("SetEditor while enrolling = %v, want *app.ForbiddenError", err)
	}
	if _, err := writing.Editor(t.Context(), enrolling); !isWritingForbidden(err) {
		t.Errorf("Editor while enrolling = %v, want *app.ForbiddenError", err)
	}
}

func isWritingForbidden(err error) bool {
	_, ok := errors.AsType[*app.ForbiddenError](err)
	return ok
}
