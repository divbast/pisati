// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"slices"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/admin"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/site"
)

// digestWorld is a panel world whose admins can be sent the daily email.
type digestWorld struct {
	*panelWorld
	digest *app.AdminDigest
	blog   int64
}

// newDigestWorld returns a digest world whose digest queues its mail
// through the world's queue, which has mail on.
func newDigestWorld(t *testing.T) *digestWorld {
	t.Helper()
	w := &digestWorld{panelWorld: newPanelWorld(t, site.ModeMulti)}
	var err error
	if w.digest, err = app.NewAdminDigest(app.AdminDigestDeps{Store: w.s, Clock: w.now, Mail: w.mail.queue}); err != nil {
		t.Fatalf("NewAdminDigest: %v", err)
	}
	w.blog = blogID(w.writer(t, "wren", account.RoleUser))
	return w
}

// adminWithAddress returns a session of a new admin named name, who has
// a confirmed address.
func (w *digestWorld) adminWithAddress(t *testing.T, name string) app.Session {
	t.Helper()
	s := w.signedIn(t, name, account.RoleAdmin, auth.MethodPasskey)
	w.mail.address(t, s.Account().ID, name+"@example.org")
	return s
}

// signup stores an application, waiting from now.
func (w *digestWorld) signup(t *testing.T, name string) {
	t.Helper()
	w.account(t, name, account.RoleUser, account.StatePending)
}

// report stores an open report, made now, whose comment is comment.
func (w *digestWorld) report(t *testing.T, comment string) {
	t.Helper()
	exec(t, w.s, `INSERT INTO fed_reports (public_id, blog_id, host, comment, made_at) VALUES (?, ?, 'social.example', ?, ?)`,
		newPublicID(t).String(), w.blog, comment, ms(w.now()))
}

// send runs the digest, failing the test unless it queues want emails.
func (w *digestWorld) send(t *testing.T, what string, want int) {
	t.Helper()
	if got, err := w.digest.Send(t.Context()); err != nil || got != want {
		t.Errorf("%s: Send = %d, %v; want %d", what, got, err, want)
	}
}

// emails returns the details of the digests waiting for user, oldest first.
func (w *digestWorld) emails(t *testing.T, user auth.UserID) []string {
	t.Helper()
	return w.mailOf(t, user)
}

func TestDigestOncePerDay(t *testing.T) {
	t.Parallel()
	w := newDigestWorld(t)
	ada := w.adminWithAddress(t, "ada").Account().ID
	w.signup(t, "pam")
	w.send(t, "the first", 1)
	w.send(t, "a second at once", 0)
	w.clock.set(w.now().Add(admin.DigestEvery - time.Minute))
	w.report(t, "")
	w.send(t, "a minute short of a day", 0)
	w.clock.set(w.now().Add(time.Minute))
	w.send(t, "a day on", 1)
	if got, want := w.emails(t, ada), []string{"admin-digest 1,0", "admin-digest 1,1"}; !slices.Equal(got, want) {
		t.Errorf("the outbox holds %q, want %q", got, want)
	}
}

func TestDigestOnlyWhenNew(t *testing.T) {
	t.Parallel()
	w := newDigestWorld(t)
	ada := w.adminWithAddress(t, "ada").Account().ID
	w.send(t, "with nothing waiting", 0)
	w.signup(t, "pam")
	w.send(t, "with a sign-up", 1)
	w.clock.set(w.now().Add(2 * admin.DigestEvery))
	w.send(t, "a day on, with nothing new", 0)
	// An application an admin dealt with since it arrived waits no more.
	w.signup(t, "quin")
	exec(t, w.s, `UPDATE users SET state = 'active' WHERE username = 'quin'`)
	w.send(t, "with the new sign-up dealt with", 0)
	w.report(t, "")
	w.send(t, "with a new report", 1)
	if got, want := w.emails(t, ada), []string{"admin-digest 1,0", "admin-digest 1,1"}; !slices.Equal(got, want) {
		t.Errorf("the outbox holds %q, want %q", got, want)
	}
}

func TestDigestSwitchOff(t *testing.T) {
	t.Parallel()
	w := newDigestWorld(t)
	ada := w.adminWithAddress(t, "ada")
	bea := w.adminWithAddress(t, "bea")
	w.signup(t, "pam")
	if err := w.digest.SetOn(t.Context(), ada, app.DigestOff); err != nil {
		t.Fatalf("SetOn(DigestOff): %v", err)
	}
	w.send(t, "with the email off for ada alone", 1)
	if got := w.emails(t, ada.Account().ID); len(got) != 0 {
		t.Errorf("ada, who turned it off, has %q waiting", got)
	}
	if err := w.digest.SetOn(t.Context(), bea, app.DigestOff); err != nil {
		t.Fatalf("SetOn(DigestOff): %v", err)
	}
	w.report(t, "")
	w.clock.set(w.now().Add(admin.DigestEvery))
	w.send(t, "with the email off for both", 0)
	if err := w.digest.SetOn(t.Context(), ada, app.DigestOn); err != nil {
		t.Fatalf("SetOn(DigestOn): %v", err)
	}
	w.send(t, "with the email on again for ada", 1)
	if err := w.digest.SetOn(t.Context(), ada, 0); err == nil {
		t.Error("SetOn with no choice succeeded, want an error")
	}
	uma := w.signedIn(t, "uma", account.RoleUser, auth.MethodPasskey)
	if err := w.digest.SetOn(t.Context(), uma, app.DigestOff); !isNotFound(err) {
		t.Errorf("SetOn by a user: %v, want *app.NotFoundError", err)
	}
}

func TestDigestNeedsConfirmedAddressAndMail(t *testing.T) {
	t.Parallel()
	w := newDigestWorld(t)
	w.signedIn(t, "bare", account.RoleAdmin, auth.MethodPasskey)
	w.mail.address(t, w.account(t, "uma", account.RoleUser, account.StateActive).ID, "uma@example.org")
	dis := w.account(t, "dis", account.RoleAdmin, account.StateDisabled)
	w.mail.address(t, dis.ID, "dis@example.org")
	w.signup(t, "pam")
	w.send(t, "with no admin who can receive it", 0)
	ada := w.adminWithAddress(t, "ada").Account().ID
	// Mail off sends nothing, and keeps the day for when it is on.
	offDigest, err := app.NewAdminDigest(app.AdminDigestDeps{Store: w.s, Clock: w.now})
	if err != nil {
		t.Fatalf("NewAdminDigest: %v", err)
	}
	if got, err := offDigest.Send(t.Context()); err != nil || got != 0 {
		t.Errorf("Send with mail off = %d, %v; want 0", got, err)
	}
	w.send(t, "with an admin who can", 1)
	if got := w.emails(t, ada); len(got) != 1 {
		t.Errorf("ada's outbox holds %q, want one digest", got)
	}
}

func TestDigestHoldsNoText(t *testing.T) {
	t.Parallel()
	w := newDigestWorld(t)
	w.adminWithAddress(t, "ada")
	w.signup(t, "pamela")
	w.report(t, "secret words of a server")
	w.send(t, "with both waiting", 1)
	var detail string
	var refs int
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT detail, (change_id IS NOT NULL) + (subscriber_id IS NOT NULL) +
		(blog_id IS NOT NULL) + (post_id IS NOT NULL) + (notice_id IS NOT NULL) FROM mail_outbox`).Scan(&detail, &refs); err != nil {
		t.Fatal(err)
	}
	if detail != "1,1" || refs != 0 {
		t.Errorf("the digest holds the detail %q and %d references, want %q and none: the two counts alone", detail, refs, "1,1")
	}
}
