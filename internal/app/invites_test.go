// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/auth"
)

// maker makes the active account name of role r, set up, and returns it
// and a session of it that has just signed in with a passkey, so that it
// is full and fresh.
func (w *signupWorld) maker(t *testing.T, name string, r account.Role) (account.Account, app.Session) {
	t.Helper()
	a, err := w.accounts.Create(t.Context(), app.ActorOperatorCLI, app.NewAccount{
		Username: username(t, name), Role: r, State: account.StateActive, Origin: app.OriginCLI,
	})
	if err != nil {
		t.Fatalf("Create(%s): %v", name, err)
	}
	exec(t, w.s, `UPDATE users SET enrolled_at = 1 WHERE id = ?`, a.ID)
	return a, w.session(t, renewWith(t, w.sessions, a.ID, auth.MethodPasskey, firefoxOnMac).Value)
}

// make makes the invite spec describes, by, failing the test on an error.
func (w *signupWorld) make(t *testing.T, by app.InviteMaker, spec app.InviteSpec) (app.Invite, auth.Token) {
	t.Helper()
	inv, tok, err := w.invites.Make(t.Context(), by, spec)
	if err != nil {
		t.Fatalf("Make(%+v): %v", spec, err)
	}
	return inv, tok
}

// operator is the operator, as an invites' maker.
var operator = &app.MakerOperator{}

// listed returns the invites by has made, as List gives them.
func (w *signupWorld) listed(t *testing.T, by app.InviteMaker) []app.Invite {
	t.Helper()
	var all []app.Invite
	if err := w.invites.List(t.Context(), by, func(i app.Invite) error {
		all = append(all, i)
		return nil
	}); err != nil {
		t.Fatalf("List: %v", err)
	}
	return all
}

// oneInvite returns the invite id among list, failing the test when it is not.
func oneInvite(t *testing.T, list []app.Invite, id account.PublicID) app.Invite {
	t.Helper()
	for _, i := range list {
		if i.ID == id {
			return i
		}
	}
	t.Fatalf("the invite %s is not listed among %d", id, len(list))
	return app.Invite{}
}

// wantDead fails the test unless the invite tok works for nothing: its
// page is *NotFoundError, and so is a sign-up with it, which makes nothing.
func (w *signupWorld) wantDead(t *testing.T, what string, tok auth.Token) {
	t.Helper()
	if _, err := w.invites.Check(t.Context(), tok); !isNotFound(err) {
		t.Errorf("%s: Check = %v, want *app.NotFoundError", what, err)
	}
	before := w.accountCount(t)
	for _, name := range []string{"newcomer", "Bad_Name", "admin"} {
		if _, err := w.signups.Begin(t.Context(), form(name, "", tok)); !isNotFound(err) {
			t.Errorf("%s: Begin as %s = %v, want *app.NotFoundError", what, name, err)
		}
	}
	if n := w.accountCount(t); n != before {
		t.Errorf("%s: %d accounts made with it", what, n-before)
	}
}

func TestParseInviteExpiry(t *testing.T) {
	t.Parallel()
	for s, want := range map[string]app.InviteExpiry{"1d": app.Expiry1Day, "7d": app.Expiry7Days, "30d": app.Expiry30Days} {
		got, ok := app.ParseInviteExpiry(s)
		if !ok || got != want || got.String() != s {
			t.Errorf("ParseInviteExpiry(%q) = %v, %t; want %v", s, got, ok, want)
		}
	}
	for e, want := range map[app.InviteExpiry]time.Duration{
		app.Expiry1Day: 24 * time.Hour, app.Expiry7Days: 7 * 24 * time.Hour, app.Expiry30Days: 30 * 24 * time.Hour, 200: 0,
	} {
		if got := e.Lifetime(); got != want {
			t.Errorf("%v.Lifetime() = %s, want %s", e, got, want)
		}
	}
	if app.InviteExpiry(0) != app.Expiry7Days || app.InviteExpiry(200).String() != "" {
		t.Error("the zero InviteExpiry is not 7 days, or a value no constant names is spelt")
	}
	for _, s := range []string{"", "7", "7D", "7 d", " 7d", "2d", "1w", "30d\n", "07d", "-1d"} {
		if got, ok := app.ParseInviteExpiry(s); ok {
			t.Errorf("ParseInviteExpiry(%q) = %v, want it refused", s, got)
		}
	}
}

// FuzzParseInviteExpiry: what ParseInviteExpiry takes, String spells back
// exactly, and lasts a day, 7 days or 30 days.
func FuzzParseInviteExpiry(f *testing.F) {
	for _, s := range []string{"1d", "7d", "30d", "", "7", "1w", "30d\n", "07d"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		e, ok := app.ParseInviteExpiry(s)
		if !ok {
			if e != 0 {
				t.Fatalf("ParseInviteExpiry(%q) refused it, but gave %v", s, e)
			}
			return
		}
		if e.String() != s {
			t.Fatalf("ParseInviteExpiry(%q) = %v, which String spells %q", s, e, e.String())
		}
		if d := e.Lifetime(); d != 24*time.Hour && d != 7*24*time.Hour && d != 30*24*time.Hour {
			t.Fatalf("ParseInviteExpiry(%q) = %v, which lasts %s", s, e, d)
		}
	})
}

func TestNewInvitesRefuses(t *testing.T) {
	t.Parallel()

	w := newSignupWorld(t)
	full := w.invitesDeps()
	for field, unset := range map[string]func(*app.InvitesDeps){
		"Store":  func(d *app.InvitesDeps) { d.Store = nil },
		"Logger": func(d *app.InvitesDeps) { d.Logger = nil },
		"Clock":  func(d *app.InvitesDeps) { d.Clock = nil },
		"Rand":   func(d *app.InvitesDeps) { d.Rand = nil },
		"Flows":  func(d *app.InvitesDeps) { d.Flows = &app.Flows{} },
	} {
		d := full
		unset(&d)
		if i, err := app.NewInvites(d); err == nil || i != nil || !strings.Contains(err.Error(), "InvitesDeps."+field) {
			t.Errorf("NewInvites without %s = %v, %v; want an error naming InvitesDeps.%s", field, i, err, field)
		}
	}
	var zero app.Invites
	if zero.Made() == nil {
		t.Error("the zero Invites is made")
	}
	if _, _, err := zero.Make(t.Context(), operator, app.InviteSpec{Uses: 1}); err == nil {
		t.Error("the zero Invites' Make succeeded")
	}
	var none *app.Invites
	if none.Made() == nil {
		t.Error("a nil Invites is made")
	}
}

// TestInviteMake: an account makes an invite only with a full session
// that has just stepped up, while its role may, as the invites setting
// says; with 7 days and the uses asked for, 1 to 100; and fewer than 20
// that still work. The operator makes as many as it likes. The token is
// returned once, and only its hash is stored. Each invite an account
// makes is told to the operator's log, with its maker's public ID and
// never its token.
func TestInviteMake(t *testing.T) {
	t.Parallel()

	w := newSignupWorld(t)
	ada, s := w.maker(t, "ada", account.RoleAdmin)
	by := &app.MakerSession{Session: s}
	if ok, err := w.invites.MayMake(t.Context(), s); err != nil || !ok {
		t.Errorf("MayMake of an admin = %t, %v; want true", ok, err)
	}
	inv, tok := w.make(t, by, app.InviteSpec{Uses: 1})
	if inv.MaxUses != 1 || inv.Uses != 0 || inv.Ended || !inv.Expires.Equal(at.Add(7*24*time.Hour)) {
		t.Errorf("the invite is %+v, want 1 use, none taken, working for 7 days", inv)
	}
	digest := sha256.Sum256(tokenBytes(t, tok))
	if n := count(t, w.s, `SELECT count(*) FROM invites WHERE token_hash = ? AND maker_id = ? AND made_by = 'user'`,
		digest[:], ada.ID); n != 1 {
		t.Error("the invite is not stored by its token's hash, as ada's")
	}
	if n := count(t, w.s, `SELECT count(*) FROM invites WHERE instr(public_id || hex(token_hash), ?) > 0`, tok.Reveal()); n != 0 {
		t.Error("the invite's token is stored as it is")
	}
	inviteMakeCheckUses(t, w, by)
	_, _, err := w.invites.Make(t.Context(), by, app.InviteSpec{Expiry: 200, Uses: 1})
	if _, isAppError := errors.AsType[app.Error](err); err == nil || isAppError {
		t.Errorf("Make of an expiry no constant names = %v, want an error that is a bug's", err)
	}
	if got := w.listed(t, by); len(got) != 3 {
		t.Errorf("ada lists %d invites, want 3", len(got))
	}

	// The 21st that still works is refused, until one is withdrawn.
	for range app.InvitesPerAccount - 3 {
		w.make(t, by, app.InviteSpec{Uses: 1})
	}
	_, _, err = w.invites.Make(t.Context(), by, app.InviteSpec{Uses: 1})
	if _, ok := errors.AsType[*app.ConflictError](err); !ok || !errors.Is(err, app.ErrInvitesFull) {
		t.Errorf("the 21st invite: %v, want *app.ConflictError wrapping app.ErrInvitesFull", err)
	}
	if err := w.invites.Revoke(t.Context(), by, inv.ID); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	w.make(t, by, app.InviteSpec{Uses: 1})

	// Not fresh: a step-up first.
	w.clock.set(at.Add(auth.StepUpWindow + time.Second))
	_, _, err = w.invites.Make(t.Context(), &app.MakerSession{Session: w.session(t, renewWith(t, w.sessions, ada.ID,
		auth.MethodPassword, firefoxOnMac).Value)}, app.InviteSpec{Uses: 1})
	wantForbidden(t, "a session signed in with a password alone", err)
	_, _, err = w.invites.Make(t.Context(), by, app.InviteSpec{Uses: 1})
	if _, ok := errors.AsType[*app.StepUpRequiredError](err); !ok {
		t.Errorf("a session that stepped up %s ago: %v, want *app.StepUpRequiredError", auth.StepUpWindow+time.Second, err)
	}
	if _, _, err := w.invites.Make(t.Context(), &app.MakerSession{}, app.InviteSpec{Uses: 1}); !isUnauthenticated(err) {
		t.Errorf("Make with no session: %v, want *app.UnauthenticatedError", err)
	}

	// A user makes one only while every account may.
	ula, us := w.maker(t, "ula", account.RoleUser)
	if ok, err := w.invites.MayMake(t.Context(), us); err != nil || ok {
		t.Errorf("MayMake of a user while admins make invites = %t, %v; want false", ok, err)
	}
	_, _, err = w.invites.Make(t.Context(), &app.MakerSession{Session: us}, app.InviteSpec{Uses: 1})
	wantForbidden(t, "a user, while admins make invites", err)
	// Not sent to step up, which would not let it.
	staleUser := w.session(t, renewWith(t, w.sessions, ula.ID, auth.MethodPasswordTOTP, firefoxOnMac).Value)
	w.clock.set(w.now().Add(auth.StepUpWindow + time.Second))
	_, _, err = w.invites.Make(t.Context(), &app.MakerSession{Session: staleUser}, app.InviteSpec{Uses: 1})
	wantForbidden(t, "a user that has not just stepped up, while admins make invites", err)
	enrolling := w.session(t, renewWith(t, w.sessions, ula.ID, auth.MethodEnrolment, firefoxOnMac).Value)
	w.mode(t, account.SignupClosed, account.InvitesByEveryone)
	if ok, err := w.invites.MayMake(t.Context(), enrolling); err != nil || ok {
		t.Errorf("MayMake of a session that may only enrol = %t, %v; want false", ok, err)
	}
	if ok, err := w.invites.MayMake(t.Context(), app.Session{}); err != nil || ok {
		t.Errorf("MayMake of no session = %t, %v; want false", ok, err)
	}
	w.mode(t, account.SignupClosed, account.InvitesByAdmins)
	us = w.session(t, renewWith(t, w.sessions, ula.ID, auth.MethodPasskey, firefoxOnMac).Value)
	w.mode(t, account.SignupClosed, account.InvitesByEveryone)
	if ok, err := w.invites.MayMake(t.Context(), us); err != nil || !ok {
		t.Errorf("MayMake of a user while everyone makes invites = %t, %v; want true", ok, err)
	}
	userInvite, _ := w.make(t, &app.MakerSession{Session: us}, app.InviteSpec{Uses: 1})

	// The operator: no step-up, no cap.
	for range app.InvitesPerAccount + 1 {
		w.make(t, operator, app.InviteSpec{Expiry: app.Expiry30Days, Uses: app.MaxInviteUses})
	}
	if n := count(t, w.s, `SELECT count(*) FROM invites WHERE made_by = 'operator' AND maker_id IS NULL`); n != app.InvitesPerAccount+1 {
		t.Errorf("%d invites by the operator, want %d", n, app.InvitesPerAccount+1)
	}

	inviteMakeCheckLog(t, w.inviteLogs.String(), tok, userInvite, ada, ula)
}

// inviteMakeCheckUses checks that Make takes 1 to 100 uses, and refuses
// any other number as *InvalidError of FieldUses with NotAllowed.
func inviteMakeCheckUses(t *testing.T, w *signupWorld, by app.InviteMaker) {
	t.Helper()
	for uses, ok := range map[int]bool{0: false, 1: true, 100: true, 101: false, -1: false} {
		_, _, err := w.invites.Make(t.Context(), by, app.InviteSpec{Expiry: app.Expiry1Day, Uses: uses})
		if ok && err != nil {
			t.Errorf("Make of %d uses: %v", uses, err)
		}
		if !ok {
			wantInvalid(t, err, app.FieldUses, app.NotAllowed)
		}
	}
}

// inviteMakeCheckLog checks logged, the operator's log after
// TestInviteMake: one record of each invite made, naming ada's and ula's
// public IDs and that of userInvite, and never tok.
func inviteMakeCheckLog(t *testing.T, logged string, tok auth.Token, userInvite app.Invite, ada, ula account.Account) {
	t.Helper()
	if got, want := strings.Count(logged, `"msg":"invite made on the invites page"`), app.InvitesPerAccount+2; got != want {
		t.Errorf("%d records of an invite made, want %d, one an invite an account made:\n%s", got, want, logged)
	}
	for _, who := range []account.Account{ada, ula} {
		if !strings.Contains(logged, `"account":"`+who.PublicID.String()+`"`) {
			t.Errorf("no record names %s's public ID:\n%s", who.Username, logged)
		}
	}
	if !strings.Contains(logged, `"invite":"`+userInvite.ID.String()+`"`) {
		t.Errorf("no record names the invite's public ID:\n%s", logged)
	}
	if strings.Contains(logged, tok.Reveal()) {
		t.Errorf("the operator's log holds an invite's token:\n%s", logged)
	}
}

// tokenBytes returns the 32 bytes tok spells.
func tokenBytes(t *testing.T, tok auth.Token) []byte {
	t.Helper()
	return idOf(t, tok.Reveal())
}

// TestInviteRedeem: an invite makes an active account in every mode, of
// origin invite, naming the invite, which counts the use; the account
// sets up how it signs in and is signed in fully, as any active account
// is. Its page shows when it stops working, and changes nothing.
func TestInviteRedeem(t *testing.T) {
	t.Parallel()

	w := newSignupWorld(t)
	_, s := w.maker(t, "ada", account.RoleAdmin)
	by := &app.MakerSession{Session: s}
	inv, tok := w.make(t, by, app.InviteSpec{Expiry: app.Expiry1Day, Uses: 3})
	for range 2 {
		if v, err := w.invites.Check(t.Context(), tok); err != nil || !v.Expires.Equal(inv.Expires) {
			t.Errorf("Check = %+v, %v; want the invite's expiry", v, err)
		}
	}
	if got := oneInvite(t, w.listed(t, by), inv.ID); got.Uses != 0 {
		t.Errorf("Check took a use: %+v", got)
	}

	for i, m := range []account.SignupMode{account.SignupClosed, account.SignupApproval, account.SignupOpen} {
		w.mode(t, m, account.InvitesByAdmins)
		name := []string{"ivy", "ian", "ida"}[i]
		a, value := w.signUp(t, form(name, "a note no invite asks for", tok))
		if a.State != account.StateActive || a.Role != account.RoleUser {
			t.Errorf("%s: the invited account is %s %s, want an active user", m, a.State, a.Role)
		}
		r, _ := w.row(t, name)
		if r.origin != "invite" || r.note != "" || r.invite == 0 {
			t.Errorf("%s: the invited account's row is %+v, want origin invite, no note, and its invite", m, r)
		}
		if got := oneInvite(t, w.listed(t, by), inv.ID); got.Uses != i+1 || got.Ended != (i == 2) {
			t.Errorf("%s: the invite is %+v after %d uses", m, got, i+1)
		}
		if i == 0 {
			res, _ := w.enrolFully(t, value)
			w.wantFinished(t, res, a.ID, auth.MethodPasswordTOTP, account.ScopeFull)
		}
	}
	w.wantDead(t, "used up", tok)
	if strings.Contains(w.signupLogs.String(), tok.Reveal()) || !strings.Contains(w.signupLogs.String(), `"origin":"invite"`) ||
		!strings.Contains(w.signupLogs.String(), `"invite":"`+inv.ID.String()+`"`) {
		t.Errorf("the sign-up's records, want each to name the invite's public ID, never its token:\n%s", w.signupLogs)
	}

	// The operator's invite works the same way. The operator lists every
	// invite, each with its maker: an account's username, or none for its
	// own.
	opInvite, otok := w.make(t, operator, app.InviteSpec{Uses: 1})
	if a, _ := w.signUp(t, form("ora", "", otok)); a.State != account.StateActive {
		t.Errorf("the account of the operator's invite is %s, want active", a.State)
	}
	all := w.listed(t, operator)
	if len(all) != 2 || all[0].ID != opInvite.ID || all[0].Maker != (account.Username{}) || all[0].Uses != 1 ||
		!all[0].Ended || all[1].ID != inv.ID || all[1].Maker.String() != "ada" {
		t.Errorf("the operator lists %+v, want its own, used up, then ada's", all)
	}
	if got := w.listed(t, by); len(got) != 1 || got[0].Maker.String() != "ada" {
		t.Errorf("ada lists %+v, want its own alone", got)
	}
}

// TestInviteDead: an invite that has run out of time, been withdrawn, been
// used up, or whose maker is turned off, works for nothing, and nor does
// a token no invite has; nor, as it was withdrawn for good, does the one
// of a maker turned on again.
func TestInviteDead(t *testing.T) {
	t.Parallel()

	w := newSignupWorld(t)
	ada, s := w.maker(t, "ada", account.RoleAdmin)
	by := &app.MakerSession{Session: s}
	_, expiring := w.make(t, by, app.InviteSpec{Expiry: app.Expiry1Day, Uses: 1})
	revoked, revokedTok := w.make(t, by, app.InviteSpec{Uses: 1})
	_, usedUp := w.make(t, by, app.InviteSpec{Uses: 1})
	_, madeByAda := w.make(t, by, app.InviteSpec{Expiry: app.Expiry30Days, Uses: 1})
	if err := w.invites.Revoke(t.Context(), by, revoked.ID); err != nil {
		t.Fatal(err)
	}
	w.signUp(t, form("una", "", usedUp))
	w.wantDead(t, "withdrawn", revokedTok)
	w.wantDead(t, "used up", usedUp)
	w.wantDead(t, "no invite's", token(t, strings.Repeat("Q", 43)))
	if _, err := w.invites.Check(t.Context(), auth.Token{}); !isNotFound(err) {
		t.Errorf("Check of the zero Token = %v, want *app.NotFoundError", err)
	}

	w.clock.set(at.Add(24*time.Hour - time.Millisecond))
	if _, err := w.invites.Check(t.Context(), expiring); err != nil {
		t.Errorf("a millisecond before its end: %v", err)
	}
	w.clock.set(at.Add(24 * time.Hour))
	w.wantDead(t, "run out of time", expiring)

	if err := w.accounts.Disable(t.Context(), app.ActorOperatorCLI, ada.Username); err != nil {
		t.Fatal(err)
	}
	w.wantDead(t, "its maker turned off", madeByAda)
	if err := w.accounts.Enable(t.Context(), app.ActorOperatorCLI, ada.Username); err != nil {
		t.Fatal(err)
	}
	w.wantDead(t, "its maker turned on again, as it was withdrawn for good", madeByAda)
}

// TestInviteLastUseRace: two visitors who use the last use of an invite
// at once make one account: the other is told the invite does not work.
func TestInviteLastUseRace(t *testing.T) {
	t.Parallel()
	for range 5 {
		w := newSignupWorld(t)
		_, tok := w.make(t, operator, app.InviteSpec{Uses: 1})
		results := make(chan error, 2)
		var n atomic.Int32
		together(t, 2, func() {
			name := []string{"amy", "bea"}[n.Add(1)-1]
			_, err := w.signups.Begin(t.Context(), form(name, "", tok))
			results <- err
		})
		close(results)
		made, dead := 0, 0
		for err := range results {
			switch {
			case err == nil:
				made++
			case isNotFound(err):
				dead++
			default:
				t.Errorf("a sign-up of two at once: %v", err)
			}
		}
		if made != 1 || dead != 1 || w.accountCount(t) != 1 {
			t.Errorf("of two at once, %d made an account and %d found the invite used up; want 1 and 1", made, dead)
		}
		if got := w.listed(t, operator); len(got) != 1 || got[0].Uses != 1 {
			t.Errorf("the invite is %+v, want one use taken", got)
		}
	}
}

// TestAbandonedInviteSignupGivesUseBack: an account an invite made that is
// never set up is swept 30 minutes after its making, and the invite gets
// its use back, so that it works again.
func TestAbandonedInviteSignupGivesUseBack(t *testing.T) {
	t.Parallel()

	w := newSignupWorld(t)
	_, tok := w.make(t, operator, app.InviteSpec{Uses: 1})
	w.signUp(t, form("abby", "", tok))
	w.wantDead(t, "used up", tok)
	w.clock.set(at.Add(app.UnenrolledLimit))
	if n, err := w.accounts.SweepUnenrolled(t.Context()); err != nil || n != 1 {
		t.Fatalf("SweepUnenrolled = %d, %v; want 1", n, err)
	}
	if got := w.listed(t, operator); len(got) != 1 || got[0].Uses != 0 || got[0].Ended {
		t.Errorf("the invite is %+v, want its use given back", got)
	}
	if _, err := w.invites.Check(t.Context(), tok); err != nil {
		t.Errorf("the invite after its use was given back: %v", err)
	}
	w.signUp(t, form("abby", "", tok))
}

// TestInviteSweep: an invite is kept 30 days after it ends, however it
// ended: run out of time, withdrawn, or used up; then Sweep deletes it.
// One that still works, or ended less than 30 days ago, is kept.
func TestInviteSweep(t *testing.T) {
	t.Parallel()

	w := newSignupWorld(t)
	start := at
	w.clock.set(start.Add(-24 * time.Hour))
	expired, _ := w.make(t, operator, app.InviteSpec{Expiry: app.Expiry1Day, Uses: 1})
	revoked, _ := w.make(t, operator, app.InviteSpec{Expiry: app.Expiry30Days, Uses: 1})
	usedUp, usedTok := w.make(t, operator, app.InviteSpec{Expiry: app.Expiry30Days, Uses: 1})
	working, _ := w.make(t, operator, app.InviteSpec{Expiry: app.Expiry30Days, Uses: 2})
	w.clock.set(start)
	if err := w.invites.Revoke(t.Context(), operator, revoked.ID); err != nil {
		t.Fatal(err)
	}
	w.signUp(t, form("ulla", "", usedTok))
	later, _ := w.make(t, operator, app.InviteSpec{Expiry: app.Expiry1Day, Uses: 1})

	w.clock.set(start.Add(app.InviteKept - time.Millisecond))
	if n, err := w.invites.Sweep(t.Context()); err != nil || n != 0 {
		t.Errorf("a millisecond before 30 days: Sweep = %d, %v; want 0", n, err)
	}
	w.clock.set(start.Add(app.InviteKept))
	if n, err := w.invites.Sweep(t.Context()); err != nil || n != 3 {
		t.Errorf("at 30 days: Sweep = %d, %v; want 3", n, err)
	}
	left := w.listed(t, operator)
	if len(left) != 2 {
		t.Fatalf("%d invites left, want 2", len(left))
	}
	oneInvite(t, left, working.ID)
	oneInvite(t, left, later.ID)
	for _, gone := range []app.Invite{expired, revoked, usedUp} {
		for _, i := range left {
			if i.ID == gone.ID {
				t.Errorf("the invite %s is left", gone.ID)
			}
		}
	}
	if r, _ := w.row(t, "ulla"); r.invite != 0 {
		t.Errorf("the account keeps the swept invite's ID %d", r.invite)
	}
}

// TestInviteRevoke: an account withdraws its own invites, with any full
// session, stepped up or not; no one else's, which are *NotFoundError to it, as the operator's are. The
// operator withdraws any. An account's withdrawal is told to the
// operator's log once, with the maker's public ID; one of an invite
// withdrawn already changes nothing.
func TestInviteRevoke(t *testing.T) {
	t.Parallel()

	w := newSignupWorld(t)
	w.mode(t, account.SignupClosed, account.InvitesByEveryone)
	ula, us := w.maker(t, "ula", account.RoleUser)
	_, as := w.maker(t, "ada", account.RoleAdmin)
	by := &app.MakerSession{Session: us}
	inv, tok := w.make(t, by, app.InviteSpec{Uses: 1})
	adas, _ := w.make(t, &app.MakerSession{Session: as}, app.InviteSpec{Uses: 1})
	opInvite, _ := w.make(t, operator, app.InviteSpec{Uses: 1})
	w.clock.set(at.Add(auth.StepUpWindow + time.Minute))
	stale := w.session(t, renewWith(t, w.sessions, ula.ID, auth.MethodPasswordTOTP, firefoxOnMac).Value)
	w.clock.set(at.Add(2*auth.StepUpWindow + time.Minute))

	for what, id := range map[string]account.PublicID{"ada's": adas.ID, "the operator's": opInvite.ID} {
		if err := w.invites.Revoke(t.Context(), &app.MakerSession{Session: stale}, id); !isNotFound(err) {
			t.Errorf("ula withdraws %s invite: %v, want *app.NotFoundError", what, err)
		}
	}
	// The operator withdraws any invite, ada's among them.
	if err := w.invites.Revoke(t.Context(), operator, adas.ID); err != nil {
		t.Errorf("the operator withdraws ada's invite: %v", err)
	}
	if got := oneInvite(t, w.listed(t, operator), adas.ID); !got.Ended {
		t.Errorf("ada's invite after the operator withdrew it is %+v, want it ended", got)
	}
	if err := w.invites.Revoke(t.Context(), &app.MakerSession{Session: stale}, inv.ID); err != nil {
		t.Fatalf("ula withdraws its own invite: %v", err)
	}
	if got := w.listed(t, &app.MakerSession{Session: stale}); len(got) != 1 || !got[0].Ended {
		t.Errorf("ula's invites are %+v, want the one, ended", got)
	}
	w.wantDead(t, "withdrawn", tok)
	if err := w.invites.Revoke(t.Context(), &app.MakerSession{Session: stale}, inv.ID); err != nil {
		t.Errorf("a second withdrawal: %v", err)
	}
	logged := w.inviteLogs.String()
	if strings.Count(logged, `"msg":"invite withdrawn on the invites page"`) != 1 ||
		!strings.Contains(logged, `"account":"`+ula.PublicID.String()+`","invite":"`+inv.ID.String()+`"`) {
		t.Errorf("want one record of the withdrawal, naming ula and the invite:\n%s", logged)
	}
	if err := w.invites.Revoke(t.Context(), &app.MakerSession{}, inv.ID); !isUnauthenticated(err) {
		t.Errorf("Revoke with no session: %v, want *app.UnauthenticatedError", err)
	}
	enrolling := w.session(t, renewWith(t, w.sessions, ula.ID, auth.MethodEnrolment, firefoxOnMac).Value)
	if err := w.invites.List(t.Context(), &app.MakerSession{Session: enrolling}, func(app.Invite) error { return nil }); err == nil {
		t.Error("a session that may only enrol lists invites")
	}
}

// TestInviteDiesWithItsMakersRight: an account's invite works only while
// its maker may make invites, as account.CanInvite says of its role and
// the invites setting now: a user's dies when the setting moves from
// everyone to admins, an admin's when it is made a user, and an admin's
// when its account is turned off, for its page and for a sign-up alike,
// each withdrawn for good and told to the operator's log by its public ID.
// None works again once its maker may make invites again. The operator's
// works through all of it.
func TestInviteDiesWithItsMakersRight(t *testing.T) {
	t.Parallel()

	w := newSignupWorld(t)
	w.mode(t, account.SignupClosed, account.InvitesByEveryone)
	_, us := w.maker(t, "ula", account.RoleUser)
	ada, as := w.maker(t, "ada", account.RoleAdmin)
	_, ulas := w.make(t, &app.MakerSession{Session: us}, app.InviteSpec{Uses: 5})
	_, adas := w.make(t, &app.MakerSession{Session: as}, app.InviteSpec{Uses: 5})
	_, ops := w.make(t, operator, app.InviteSpec{Uses: 5})
	works := func(what string, tok auth.Token) {
		t.Helper()
		if _, err := w.invites.Check(t.Context(), tok); err != nil {
			t.Errorf("%s: Check = %v, want it working", what, err)
		}
	}

	// ended reports whether the invite tok, as by's page and the
	// operator's list show it, has ended, failing the test unless both
	// say the same.
	ended := func(s app.Session, tok auth.Token) bool {
		t.Helper()
		digest := tok.Digest()
		var public string
		if err := w.s.DB().QueryRowContext(t.Context(), `SELECT public_id FROM invites WHERE token_hash = ?`, digest[:]).Scan(&public); err != nil {
			t.Fatal(err)
		}
		page, err := w.invites.Page(t.Context(), s)
		if err != nil {
			t.Fatalf("Page: %v", err)
		}
		var onPage, inList []bool
		for _, i := range page {
			if i.ID.String() == public {
				onPage = append(onPage, i.Ended)
			}
		}
		for _, i := range w.listed(t, operator) {
			if i.ID.String() == public {
				inList = append(inList, i.Ended)
			}
		}
		if len(onPage) != 1 || len(inList) != 1 || onPage[0] != inList[0] {
			t.Fatalf("the invite is on the page as %v, and in the operator's list as %v; want once each, alike", onPage, inList)
		}
		return onPage[0]
	}
	if ended(us, ulas) || ended(as, adas) {
		t.Error("an invite whose maker may make invites shows as ended")
	}

	w.mode(t, account.SignupClosed, account.InvitesByAdmins)
	w.wantDead(t, "a user's, once admins alone make invites", ulas)
	if !ended(us, ulas) {
		t.Error("a user's invite, once admins alone make invites, shows as working")
	}
	works("an admin's, once admins alone make invites", adas)
	works("the operator's, once admins alone make invites", ops)
	w.signUp(t, form("by-op", "", ops))

	if err := w.accounts.SetRole(t.Context(), app.ActorOperatorCLI, ada.Username, account.RoleUser); err != nil {
		t.Fatal(err)
	}
	w.wantDead(t, "an admin's, once it is a user", adas)
	if !ended(as, adas) {
		t.Error("an admin's invite, once it is a user, shows as working")
	}
	works("the operator's, once ada is a user", ops)
	w.signUp(t, form("by-op-again", "", ops))

	dot, ds := w.maker(t, "dot", account.RoleAdmin)
	_, dots := w.make(t, &app.MakerSession{Session: ds}, app.InviteSpec{Uses: 5})
	if err := w.accounts.Disable(t.Context(), app.ActorOperatorCLI, dot.Username); err != nil {
		t.Fatal(err)
	}
	w.wantDead(t, "an admin's, once its account is turned off", dots)
	works("the operator's, once dot is turned off", ops)

	for _, r := range []struct {
		logs     *logBuffer
		tok      auth.Token
		why, who string
	}{
		{w.inviteLogs, ulas, "the site's settings no longer let its maker's role make invites", "ula's"},
		{w.accountLogs, adas, "its maker's new role may not make invites", "ada's"},
		{w.accountLogs, dots, "its maker's account was turned off", "dot's"},
	} {
		wantRevokedLogged(t, w, r.logs, r.tok, r.why, r.who)
	}

	w.mode(t, account.SignupClosed, account.InvitesByEveryone)
	if err := w.accounts.SetRole(t.Context(), app.ActorOperatorCLI, ada.Username, account.RoleAdmin); err != nil {
		t.Fatal(err)
	}
	if err := w.accounts.Enable(t.Context(), app.ActorOperatorCLI, dot.Username); err != nil {
		t.Fatal(err)
	}
	w.wantDead(t, "a user's, once everyone makes invites again", ulas)
	w.wantDead(t, "ada's, once she is an admin again", adas)
	w.wantDead(t, "dot's, once dot is turned on again", dots)
	if !ended(us, ulas) {
		t.Error("a user's invite withdrawn for good shows as working")
	}
	works("the operator's, through all of it", ops)
}

// wantRevokedLogged fails the test unless logs holds exactly one record
// that the invite tok, who's, was withdrawn for good, for why, naming its
// public ID.
func wantRevokedLogged(t *testing.T, w *signupWorld, logs *logBuffer, tok auth.Token, why, who string) {
	t.Helper()
	digest := tok.Digest()
	var public string
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT public_id FROM invites WHERE token_hash = ?`, digest[:]).
		Scan(&public); err != nil {
		t.Fatal(err)
	}
	n := 0
	for line := range strings.Lines(logs.String()) {
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			t.Fatalf("a record that is not JSON: %q", line)
		}
		if rec["msg"] == "invite withdrawn for good, as its maker may no longer make invites" && rec["invite"] == public {
			n++
			if rec["why"] != why || rec["level"] != "INFO" {
				t.Errorf("%s invite's record says %v at %v, want %q at INFO", who, rec["why"], rec["level"], why)
			}
		}
	}
	if n != 1 {
		t.Errorf("%d records of %s invite withdrawn for good, want 1", n, who)
	}
}

// TestInvitesPage: an account's invites page gets every invite of its
// that still works, the newest first, then those that ended, the newest
// first, InvitesShown in all at most, however many it has: a live invite
// older than every ended one among them.
func TestInvitesPage(t *testing.T) {
	t.Parallel()

	w := newSignupWorld(t)
	ada, s := w.maker(t, "ada", account.RoleAdmin)
	by := &app.MakerSession{Session: s}
	var live []account.PublicID
	for range 3 {
		inv, _ := w.make(t, by, app.InviteSpec{Expiry: app.Expiry30Days, Uses: 1})
		live = append([]account.PublicID{inv.ID}, live...)
	}
	const ended = app.InvitesShown + 50
	for i := range ended {
		var b [16]byte
		b[0], b[1], b[2] = 0xee, byte(i>>8), byte(i)
		id, err := account.NewPublicID(b)
		if err != nil {
			t.Fatal(err)
		}
		exec(t, w.s, `INSERT INTO invites (public_id, token_hash, maker_id, made_by, max_uses, expires_at, revoked_at,
			created_at) VALUES (?, ?, ?, 'user', 1, ?, ?, ?)`, id.String(), b[:], ada.ID, ms(at.Add(time.Hour)), ms(at), ms(at))
	}
	page, err := w.invites.Page(t.Context(), s)
	if err != nil {
		t.Fatalf("Page: %v", err)
	}
	if len(page) != app.InvitesShown {
		t.Fatalf("Page gave %d invites of %d, want %d", len(page), ended+3, app.InvitesShown)
	}
	for i, id := range live {
		if page[i].ID != id || page[i].Ended {
			t.Errorf("invite %d of the page is %+v, want the live %s", i+1, page[i], id)
		}
	}
	for i := 3; i < len(page); i++ {
		if !page[i].Ended {
			t.Errorf("invite %d of the page is %+v, want an ended one", i+1, page[i])
		}
	}
	// The ended ones are the newest: the last 197 inserted, newest first.
	var b [16]byte
	b[0], b[1], b[2] = 0xee, byte((ended-1)>>8), byte(ended-1)
	newest, err := account.NewPublicID(b)
	if err != nil {
		t.Fatal(err)
	}
	if page[3].ID != newest {
		t.Errorf("the first ended invite of the page is %s, want the newest, %s", page[3].ID, newest)
	}
	b[0], b[1], b[2] = 0xee, byte((ended-app.InvitesShown+3)>>8), byte(ended-app.InvitesShown+3)
	oldest, err := account.NewPublicID(b)
	if err != nil {
		t.Fatal(err)
	}
	if page[len(page)-1].ID != oldest {
		t.Errorf("the last invite of the page is %s, want %s", page[len(page)-1].ID, oldest)
	}
	if _, err := w.invites.Page(t.Context(), app.Session{}); !isUnauthenticated(err) {
		t.Errorf("Page with no session = %v, want *app.UnauthenticatedError", err)
	}
}

// TestInvitesPageOneSnapshot: the page's two reads, of the invites that
// still work and of those that ended, read one snapshot of the database,
// so that an invite that ends between them is shown once, as it was at the
// first.
func TestInvitesPageOneSnapshot(t *testing.T) {
	t.Parallel()

	w := newSignupWorld(t)
	_, s := w.maker(t, "ada", account.RoleAdmin)
	by := &app.MakerSession{Session: s}
	inv, _ := w.make(t, by, app.InviteSpec{Uses: 1})
	var revoked error
	page, err := w.invites.PageBetween(t.Context(), s, func() {
		revoked = w.invites.Revoke(t.Context(), by, inv.ID)
	})
	if err != nil || revoked != nil {
		t.Fatalf("PageBetween = %v; the withdrawal between its reads: %v", err, revoked)
	}
	if len(page) != 1 || page[0].ID != inv.ID || page[0].Ended {
		t.Errorf("the page is %+v, want the invite once, working, as it was at the page's first read", page)
	}
	if page, err := w.invites.Page(t.Context(), s); err != nil || len(page) != 1 || !page[0].Ended {
		t.Errorf("the next page is %+v, %v; want the invite once, ended", page, err)
	}
}

// TestMakeJudgesTheRoleAsItIsNow: an invite is made only for an account
// whose role, as the database holds it while the invite is made, may make
// invites: a session read while its account was an admin makes none once
// it is a user.
func TestMakeJudgesTheRoleAsItIsNow(t *testing.T) {
	t.Parallel()

	w := newSignupWorld(t)
	ada, s := w.maker(t, "ada", account.RoleAdmin)
	exec(t, w.s, `UPDATE users SET role = 'user' WHERE id = ?`, ada.ID)
	if _, _, err := w.invites.Make(t.Context(), &app.MakerSession{Session: s}, app.InviteSpec{Uses: 1}); !isForbidden(err) {
		t.Errorf("Make by a session read while its account was an admin, once it is a user: %v, want *app.ForbiddenError", err)
	}
}

// TestInviteRefusedAfterDisable: an account turned off after its
// session was read, as by the operator between the invites form's read
// and the invite's transaction, makes no invite: Make reads the account
// again in its transaction, and refuses one that is not active, so no
// invite of it comes back to work once it is turned on again.
func TestInviteRefusedAfterDisable(t *testing.T) {
	t.Parallel()

	w := newSignupWorld(t)
	w.mode(t, account.SignupClosed, account.InvitesByEveryone)
	dot, ds := w.maker(t, "dot", account.RoleAdmin)
	if err := w.accounts.Disable(t.Context(), app.ActorOperatorCLI, dot.Username); err != nil {
		t.Fatal(err)
	}
	_, _, err := w.invites.Make(t.Context(), &app.MakerSession{Session: ds}, app.InviteSpec{Uses: 5})
	wantForbidden(t, "an invite of an account turned off since its session was read", err)
	if err := w.accounts.Enable(t.Context(), app.ActorOperatorCLI, dot.Username); err != nil {
		t.Fatal(err)
	}
	if n := count(t, w.s, `SELECT count(*) FROM invites WHERE maker_id = ?`, dot.ID); n != 0 {
		t.Errorf("the account has %d invites once turned on again, want none", n)
	}
}
