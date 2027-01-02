// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// newNotices returns w's Notices.
func (w *world) newNotices(t *testing.T) *app.Notices {
	t.Helper()
	n, err := app.NewNotices(w.store, w.clock.now)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// liveKinds returns the kinds of the notices s shows now, newest first.
func liveKinds(t *testing.T, n *app.Notices, s app.Session) []app.NoticeKind {
	t.Helper()
	live, err := n.Live(t.Context(), s)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]app.NoticeKind, 0, len(live))
	for _, nt := range live {
		out = append(out, nt.Kind)
	}
	return out
}

// TestEventNoticeKinds: each event that changes how the account signs in
// shows a method-changed notice, a recovery code's use a recovery notice,
// and every other event, a sign-in among them, none. The web's
// TestNoticeKinds shows each kind's text.
func TestEventNoticeKinds(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	for _, k := range allKinds() {
		t.Run(k.String(), func(t *testing.T) {
			w := newWorld(t)
			u := w.create(t, "noor", account.RoleUser, app.OriginCLI)
			w.enrol(t, u.ID)
			s := loaded(t, w.sessions, renew(t, w.sessions, u.ID).Value, "the session")
			if err := w.log.Record(t.Context(), u.ID, shaped(k)); err != nil {
				t.Fatal(err)
			}
			var want []app.NoticeKind
			switch k {
			case app.EventMethodAdded, app.EventMethodRemoved, app.EventPasswordChanged, app.EventRecoveryCodesMade,
				app.EventProviderLinked, app.EventProviderUnlinked, app.EventReset, app.EventRecoveryCompleted,
				app.EventPasswordReset:
				want = []app.NoticeKind{app.NoticeMethodChanged}
			case app.EventAddressAdded, app.EventAddressChanged, app.EventAddressRemoved:
				want = []app.NoticeKind{app.NoticeAddressChanged}
			case app.EventRecoveryCodeUsed:
				want = []app.NoticeKind{app.NoticeRecovery}
			case app.EventAccountCreated, app.EventSignedIn, app.EventSessionRevoked, app.EventOtherSessionsRevoked,
				app.EventSignedOutEverywhere, app.EventExported, app.EventRoleChanged, app.EventDisabled, app.EventEnabled,
				app.EventBecameOwner, app.EventGaveOwnership, app.EventApproved, app.EventShareMade, app.EventShareWithdrawn,
				app.EventAddressReported, app.EventNewBlogsAllowed, app.EventTokenMade, app.EventTokenRevoked,
				app.EventTokensEnded, app.EventTokenRefused, app.EventAppApproved, app.EventAppSignedIn, app.EventTokenCodeReused,
				app.EventLogAcknowledged, app.EventProviderReplaced:
			}
			if got := liveKinds(t, w.newNotices(t), s); !slices.Equal(got, want) {
				t.Errorf("after %s the session shows %v, want %v", k, got, want)
			}
		})
	}
}

// TestDismiss: a session that dismisses a notice no longer shows it; any
// other session of the account still does; a dismissal a second time
// changes nothing; and a notice that is not the account's, or not there,
// is *NotFoundError, as is the zero Session.
func TestDismiss(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ctx := t.Context()
	u := w.create(t, "omar", account.RoleUser, app.OriginCLI)
	w.enrol(t, u.ID)
	other := w.create(t, "pia", account.RoleUser, app.OriginCLI)
	w.enrol(t, other.ID)
	a := loaded(t, w.sessions, renew(t, w.sessions, u.ID).Value, "session A")
	b := loaded(t, w.sessions, renew(t, w.sessions, u.ID).Value, "session B")
	o := loaded(t, w.sessions, renew(t, w.sessions, other.ID).Value, "pia's session")
	if err := w.log.Record(ctx, u.ID, shaped(app.EventPasswordChanged)); err != nil {
		t.Fatal(err)
	}
	if err := w.log.Record(ctx, other.ID, shaped(app.EventPasswordChanged)); err != nil {
		t.Fatal(err)
	}
	n := w.newNotices(t)
	live, err := n.Live(ctx, a)
	if err != nil || len(live) != 1 {
		t.Fatalf("Live(A) = %v, %v; want one", live, err)
	}
	theirs, err := n.Live(ctx, o)
	if err != nil || len(theirs) != 1 {
		t.Fatalf("Live(pia) = %v, %v; want one", theirs, err)
	}
	if err := n.Dismiss(ctx, a, theirs[0].ID); !isNotFound(err) {
		t.Errorf("Dismiss of another account's notice = %v, want *NotFoundError", err)
	}
	var b16 [16]byte
	b16[0] = 9
	none, err := account.NewPublicID(b16)
	if err != nil {
		t.Fatal(err)
	}
	if err := n.Dismiss(ctx, a, none); !isNotFound(err) {
		t.Errorf("Dismiss of no notice = %v, want *NotFoundError", err)
	}
	if err := n.Dismiss(ctx, app.Session{}, live[0].ID); !isNotFound(err) {
		t.Errorf("the zero Session's Dismiss = %v, want *NotFoundError", err)
	}
	for i := range 2 {
		if err := n.Dismiss(ctx, a, live[0].ID); err != nil {
			t.Fatalf("Dismiss number %d: %v", i+1, err)
		}
	}
	if got := liveKinds(t, n, a); len(got) != 0 {
		t.Errorf("session A shows %v after its dismissal, want none", got)
	}
	if got := liveKinds(t, n, b); !slices.Equal(got, []app.NoticeKind{app.NoticeMethodChanged}) {
		t.Errorf("session B shows %v, want the notice A dismissed", got)
	}
	if got := liveKinds(t, n, o); !slices.Equal(got, []app.NoticeKind{app.NoticeMethodChanged}) {
		t.Errorf("pia's session shows %v, want her own notice", got)
	}
	var zero *app.Notices
	if err := zero.Dismiss(ctx, a, live[0].ID); err == nil {
		t.Error("the nil Notices dismissed")
	}
}

// TestDismissSurvivesRotation: a session's dismissal stays with it when it
// gets a new ID, as a step-up gives it.
func TestDismissSurvivesRotation(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ctx := t.Context()
	u := w.create(t, "quin", account.RoleUser, app.OriginCLI)
	w.enrol(t, u.ID)
	a := loaded(t, w.sessions, renew(t, w.sessions, u.ID).Value, "session A")
	if err := w.log.Record(ctx, u.ID, shaped(app.EventPasswordChanged)); err != nil {
		t.Fatal(err)
	}
	n := w.newNotices(t)
	live, err := n.Live(ctx, a)
	if err != nil || len(live) != 1 {
		t.Fatalf("Live = %v, %v; want one", live, err)
	}
	if err := n.Dismiss(ctx, a, live[0].ID); err != nil {
		t.Fatal(err)
	}
	c, err := w.sessions.Rotate(ctx, a, auth.MethodPasskey, app.StepUpNow)
	if err != nil {
		t.Fatal(err)
	}
	rotated := loaded(t, w.sessions, c.Value, "session A after its new ID")
	if got := liveKinds(t, n, rotated); len(got) != 0 {
		t.Errorf("after its new ID, session A shows %v, want none: its dismissal stays", got)
	}
}

// TestNoticesSweep: the sweep deletes the notices that have expired, at
// their expiry or after, their dismissals with them, 500 a transaction,
// and keeps the rest.
func TestNoticesSweep(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newWorld(t)
	ctx := t.Context()
	u := w.create(t, "rosa", account.RoleUser, app.OriginCLI)
	w.enrol(t, u.ID)
	a := loaded(t, w.sessions, renew(t, w.sessions, u.ID).Value, "session A")
	const old = 1203
	for i := range old {
		exec(t, w.store, `INSERT INTO notices (public_id, user_id, kind, created_at, expires_at) VALUES (?, ?, 'recovery', ?, ?)`,
			fmt.Sprintf("old-%d", i), u.ID, ms(start.Add(-app.NoticeWindow)), ms(start.Add(-time.Duration(old-i)*time.Millisecond)))
	}
	exec(t, w.store, `INSERT INTO notices (public_id, user_id, kind, created_at, expires_at) VALUES
		('at-expiry', ?1, 'recovery', ?2, ?3), ('kept', ?1, 'recovery', ?2, ?4)`, u.ID, ms(start.Add(-app.NoticeWindow)),
		ms(start), ms(start.Add(time.Millisecond)))
	exec(t, w.store, `INSERT INTO notice_dismissals (notice_id, session_id) SELECT id, (SELECT id FROM sessions LIMIT 1)
		FROM notices WHERE public_id IN ('old-0', 'kept')`)
	n := w.newNotices(t)
	exec(t, w.store, fmt.Sprintf(`CREATE TRIGGER refuse_one BEFORE DELETE ON notices WHEN old.public_id = 'old-%d'
		BEGIN SELECT RAISE(ABORT, 'refused'); END`, 500))
	if got, err := n.Sweep(ctx); err == nil || got != 500 {
		t.Errorf("Sweep = %d, %v; want 500 and the refusal: 500 a transaction, the first to expire first", got, err)
	}
	exec(t, w.store, `DROP TRIGGER refuse_one`)
	if got, err := n.Sweep(ctx); err != nil || got != old-500+1 {
		t.Errorf("Sweep = %d, %v; want %d: the rest, and the one that expires now", got, err, old-500+1)
	}
	if left := count(t, w.store, `SELECT count(*) FROM notices`); left != 1 {
		t.Errorf("%d notices left, want the one that expires a millisecond from now", left)
	}
	if left := count(t, w.store, `SELECT count(*) FROM notice_dismissals`); left != 1 {
		t.Errorf("%d dismissals left, want the kept notice's", left)
	}
	if got := liveKinds(t, n, a); len(got) != 0 {
		t.Errorf("session A shows %v, want none: it dismissed the one left", got)
	}
	var zero *app.Notices
	if _, err := zero.Sweep(ctx); err == nil {
		t.Error("the nil Notices swept")
	}
}

// TestDismissByAnEndedSession: a session that ended while its request ran,
// as one signed out from another browser meanwhile, dismisses nothing:
// *NotFoundError, as a notice not its own is.
func TestDismissByAnEndedSession(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	u := w.create(t, "omar", account.RoleUser, app.OriginCLI)
	w.enrol(t, u.ID)
	s := loaded(t, w.sessions, renew(t, w.sessions, u.ID).Value, "omar's session")
	if err := w.log.Record(t.Context(), u.ID, shaped(app.EventPasswordChanged)); err != nil {
		t.Fatal(err)
	}
	n := w.newNotices(t)
	live, err := n.Live(t.Context(), s)
	if err != nil || len(live) != 1 {
		t.Fatalf("Live = %v, %v; want one", live, err)
	}
	exec(t, w.store, `DELETE FROM sessions WHERE user_id = ?`, u.ID)
	if err := n.Dismiss(t.Context(), s, live[0].ID); !isNotFound(err) {
		t.Errorf("Dismiss by an ended session: %v, want *app.NotFoundError", err)
	}
}
