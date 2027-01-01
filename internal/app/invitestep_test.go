// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
)

// step returns the invites page's step for s, from the flow cookie flow,
// failing the test on an error.
func (w *signupWorld) step(t *testing.T, s app.Session, flow auth.Token) app.InviteStep {
	t.Helper()
	st, err := w.invites.Step(t.Context(), s, flow)
	if err != nil {
		t.Fatalf("Step: %v", err)
	}
	return st
}

// flowOf returns the token of the flow cookie c, failing the test when c
// sets none.
func flowOf(t *testing.T, c http.Cookie) auth.Token {
	t.Helper()
	if c.Name == "" {
		t.Fatal("the step sets no flow cookie")
	}
	return token(t, c.Value)
}

// inviteRows returns how many invites the database holds.
func (w *signupWorld) inviteRows(t *testing.T) int {
	t.Helper()
	return count(t, w.s, `SELECT count(*) FROM invites`)
}

// TestInviteStepShowsOnce: the invites page begins its step, and keeps it
// however often it is shown; the form makes its invite in that step, and
// a second submit of it makes none; the page then shows the invite's
// token once, and begins a new step for the next form, so that the page
// shown again shows nothing, and a submit with the old step makes
// nothing. The token is never in the operator's log.
func TestInviteStepShowsOnce(t *testing.T) {
	t.Parallel()

	w := newSignupWorld(t)
	_, s := w.maker(t, "ada", account.RoleAdmin)
	first := w.step(t, s, auth.Token{})
	if _, made := first.Made(); made {
		t.Fatal("a new step shows an invite")
	}
	flow := flowOf(t, first.Flow)
	if again := w.step(t, s, flow); again.Flow.Name != "" {
		t.Errorf("the page shown again begins another step: %+v", again.Flow)
	}
	spec := app.InviteSpec{Expiry: app.Expiry1Day, Uses: 2}
	for i := range 2 {
		if err := w.invites.MakeOnPage(t.Context(), s, flow, spec); err != nil {
			t.Fatalf("MakeOnPage %d: %v", i+1, err)
		}
	}
	if n := w.inviteRows(t); n != 1 {
		t.Fatalf("a form sent twice made %d invites, want 1", n)
	}
	shown := w.step(t, s, flow)
	tok, made := shown.Made()
	if !made {
		t.Fatal("the page after the form shows no invite")
	}
	if v, err := w.invites.Check(t.Context(), tok); err != nil || !v.Expires.Equal(w.now().Add(24*time.Hour).Truncate(time.Millisecond)) {
		t.Errorf("the invite shown = %+v, %v; want the one made, working for a day", v, err)
	}
	next := flowOf(t, shown.Flow)
	for _, f := range []auth.Token{flow, next} {
		if again, err := w.invites.Step(t.Context(), s, f); err != nil {
			t.Fatalf("Step: %v", err)
		} else if _, made := again.Made(); made {
			t.Error("the page shown again shows the invite again")
		}
	}
	if err := w.invites.MakeOnPage(t.Context(), s, flow, spec); !errors.Is(err, app.ErrFlowGone) {
		t.Errorf("a submit of the step that showed its invite = %v, want ErrFlowGone", err)
	}
	if n := w.inviteRows(t); n != 1 {
		t.Errorf("%d invites made, want 1", n)
	}
	if strings.Contains(w.inviteLogs.String(), tok.Reveal()) {
		t.Errorf("the operator's log holds the invite's token:\n%s", w.inviteLogs)
	}
}

// TestInviteStepSentTwiceAtOnce: of two submits of the form at once, one
// makes the invite, and the other makes none, and both answer as done, so
// that the page either is sent to shows the one invite.
func TestInviteStepSentTwiceAtOnce(t *testing.T) {
	t.Parallel()

	w := newSignupWorld(t)
	_, s := w.maker(t, "ada", account.RoleAdmin)
	flow := flowOf(t, w.step(t, s, auth.Token{}).Flow)
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Go(func() {
			errs[i] = w.invites.MakeOnPage(t.Context(), s, flow, app.InviteSpec{Uses: 1})
		})
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Errorf("submit %d: %v", i+1, err)
		}
	}
	if n := w.inviteRows(t); n != 1 {
		t.Errorf("two submits at once made %d invites, want 1", n)
	}
	if _, made := w.step(t, s, flow).Made(); !made {
		t.Error("the page after the two submits shows no invite")
	}
}

// TestInviteStepLasts30Minutes: the step lasts InviteStepLifetime, 30
// minutes, from the page that began it: a millisecond before, its form
// makes an invite; at it, the page shows nothing of that invite, and the
// form makes none.
func TestInviteStepLasts30Minutes(t *testing.T) {
	t.Parallel()

	if app.InviteStepLifetime != 30*time.Minute {
		t.Errorf("InviteStepLifetime = %s, want 30m", app.InviteStepLifetime)
	}
	w := newSignupWorld(t)
	ada, s := w.maker(t, "ada", account.RoleAdmin)
	flow := flowOf(t, w.step(t, s, auth.Token{}).Flow)
	start := w.now()
	// fresh returns a session of ada's that has just signed in, as the
	// form needs one that has just stepped up.
	fresh := func() app.Session {
		return w.session(t, renewWith(t, w.sessions, ada.ID, auth.MethodPasskey, firefoxOnMac).Value)
	}
	w.clock.set(start.Add(app.InviteStepLifetime - time.Millisecond))
	if err := w.invites.MakeOnPage(t.Context(), fresh(), flow, app.InviteSpec{Uses: 1}); err != nil {
		t.Fatalf("MakeOnPage a millisecond before the step ends: %v", err)
	}
	w.clock.set(start.Add(app.InviteStepLifetime))
	s = fresh()
	if st := w.step(t, s, flow); st.Flow.Name == "" {
		t.Error("the page of a step that has ended begins no new one")
	} else if _, made := st.Made(); made {
		t.Error("the page of a step that has ended shows its invite")
	}
	if err := w.invites.MakeOnPage(t.Context(), s, flow, app.InviteSpec{Uses: 1}); !errors.Is(err, app.ErrFlowGone) {
		t.Errorf("MakeOnPage once the step has ended = %v, want ErrFlowGone", err)
	}
	if n := w.inviteRows(t); n != 1 {
		t.Errorf("%d invites made, want 1", n)
	}
}

// TestInviteStepRefuses: the step is an account's own: another account's
// step shows nothing of it and makes nothing with it; an account that may
// not make invites gets no step; and the form keeps Make's answers.
func TestInviteStepRefuses(t *testing.T) {
	t.Parallel()

	w := newSignupWorld(t)
	_, ada := w.maker(t, "ada", account.RoleAdmin)
	_, abe := w.maker(t, "abe", account.RoleAdmin)
	_, ula := w.maker(t, "ula", account.RoleUser)
	flow := flowOf(t, w.step(t, ada, auth.Token{}).Flow)
	if err := w.invites.MakeOnPage(t.Context(), abe, flow, app.InviteSpec{Uses: 1}); !errors.Is(err, app.ErrFlowGone) {
		t.Errorf("another account's submit of the step = %v, want ErrFlowGone", err)
	}
	if err := w.invites.MakeOnPage(t.Context(), ada, flow, app.InviteSpec{Uses: 1}); err != nil {
		t.Fatalf("MakeOnPage: %v", err)
	}
	if st := w.step(t, abe, flow); st.Flow.Name == "" {
		t.Error("another account's page takes up the step")
	} else if _, made := st.Made(); made {
		t.Error("another account's page shows the invite")
	}
	if st := w.step(t, ula, auth.Token{}); st.Flow.Name != "" {
		t.Errorf("an account that may not make invites gets a step: %+v", st.Flow)
	}
	if err := w.invites.MakeOnPage(t.Context(), ula, flow, app.InviteSpec{Uses: 1}); !isForbidden(err) {
		t.Errorf("a user's submit = %v, want *app.ForbiddenError", err)
	}
	next := flowOf(t, w.step(t, ada, auth.Token{}).Flow)
	err := w.invites.MakeOnPage(t.Context(), ada, next, app.InviteSpec{Uses: 0})
	if inv, ok := errors.AsType[*app.InvalidError](err); !ok || inv.Field != app.FieldUses {
		t.Errorf("uses of 0 = %v, want *app.InvalidError of uses", err)
	}
	if err := w.invites.MakeOnPage(t.Context(), ada, next, app.InviteSpec{Uses: 1}); err != nil {
		t.Errorf("the step after a refused form: %v", err)
	}
	if _, err := w.invites.Step(t.Context(), app.Session{}, auth.Token{}); !isUnauthenticated(err) {
		t.Errorf("Step with no session = %v, want *app.UnauthenticatedError", err)
	}
	var none app.Invites
	if _, err := none.Step(t.Context(), ada, auth.Token{}); err == nil {
		t.Error("the zero Invites' Step succeeded")
	}
	if err := none.MakeOnPage(t.Context(), ada, flow, app.InviteSpec{Uses: 1}); err == nil {
		t.Error("the zero Invites' MakeOnPage succeeded")
	}
	d := w.invitesDeps()
	d.Flows = nil
	cli, err := app.NewInvites(d)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cli.Step(t.Context(), ada, auth.Token{}); err == nil {
		t.Error("the Step of Invites with no Flows succeeded")
	}
}
