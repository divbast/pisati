// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/admin"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/core/site"
)

// historyWorld is newWorld's accounts with every other use case whose
// changes the panel's history records, all on one store, telling one
// log, accountLogs.
type historyWorld struct {
	*world
	signups  *app.Signups
	settings *app.Settings
	fed      *app.Federation
	invites  *app.Invites
	history  *app.AdminHistory
	jobs     *queuedJobs
}

// newHistoryWorld returns a historyWorld on a new store.
func newHistoryWorld(t *testing.T) *historyWorld {
	t.Helper()
	w := newWorld(t)
	log := slog.New(slog.NewJSONHandler(w.accountLogs, nil))
	h := &historyWorld{world: w, jobs: &queuedJobs{}}
	var err error
	if h.signups, err = app.NewSignups(app.SignupDeps{
		Store: w.store, Accounts: w.accounts, Sessions: w.sessions, Logger: log, Clock: w.clock.now, Mode: site.ModeMulti,
	}); err != nil {
		t.Fatal(err)
	}
	if h.settings, err = app.NewSettings(w.store, w.clock.now, log, site.ModeMulti, baseURL(t, httpsBase)); err != nil {
		t.Fatal(err)
	}
	keys, _ := newKeyring(t, w.store)
	if h.fed, err = app.NewFederation(app.FederationDeps{
		Store: w.store, Keyring: keys, Clock: w.clock.now, Rand: rand.Reader, Log: log, Base: baseURL(t, httpsBase),
		Mode: site.ModeMulti,
	}); err != nil {
		t.Fatal(err)
	}
	if h.invites, err = app.NewInvites(app.InvitesDeps{
		Store: w.store, Logger: log, Clock: w.clock.now, Rand: rand.Reader, Mode: site.ModeMulti,
	}); err != nil {
		t.Fatal(err)
	}
	if h.history, err = app.NewAdminHistory(app.AdminHistoryDeps{Store: w.store, Clock: w.clock.now, Logger: log}); err != nil {
		t.Fatal(err)
	}
	return h
}

// entryRow is an entry of the history as the database holds it, each
// NULL as "".
type entryRow struct {
	byKind, byPublic, kind, targetKind, targetPublic, targetName, old, new string
}

// entriesAfter returns the entries of the history whose IDs come after
// mark, oldest first, and the last one's ID, mark for none.
func entriesAfter(t *testing.T, w *world, mark int64) ([]entryRow, int64) {
	t.Helper()
	rows, err := w.store.DB().QueryContext(t.Context(), `SELECT id, by_kind, coalesce(by_public, ''), kind,
		target_kind, coalesce(target_public, ''), coalesce(target_name, ''), coalesce(old_value, ''),
		coalesce(new_value, '') FROM admin_history WHERE id > ? ORDER BY id`, mark)
	if err != nil {
		t.Fatal(err)
	}
	var got []entryRow
	for rows.Next() {
		var e entryRow
		if err := rows.Scan(&mark, &e.byKind, &e.byPublic, &e.kind, &e.targetKind, &e.targetPublic, &e.targetName,
			&e.old, &e.new); err != nil {
			t.Fatal(errors.Join(err, rows.Close()))
		}
		got = append(got, e)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		t.Fatal(err)
	}
	return got, mark
}

// lastEntry returns the ID of the newest entry of the history, 0 for
// none.
func lastEntry(t *testing.T, w *world) int64 {
	t.Helper()
	_, last := entriesAfter(t, w, 0)
	return last
}

// wantNoEntry checks the history holds no entry after mark.
func wantNoEntry(t *testing.T, w *world, mark int64, when string) {
	t.Helper()
	if got, _ := entriesAfter(t, w, mark); len(got) != 0 {
		t.Errorf("%s: the history holds %v, want nothing new", when, got)
	}
}

// historyStep is one change TestEveryChangeOneEntry makes, by by, and the
// entry it wants, but for who made it.
type historyStep struct {
	name string
	by   app.Changer
	do   func(app.Changer) error
	want entryRow
}

// TestEveryChangeOneEntry: each change the panel and the command line
// share, made by each, and each the command line alone makes, leaves one
// entry, naming who made it, its kind, its target, and the old and new
// value where it has them.
func TestEveryChangeOneEntry(t *testing.T) {
	t.Parallel()
	h := newHistoryWorld(t)
	ctx := t.Context()
	olga := h.create(t, "olga", account.RoleOwner, app.OriginCLI)
	ada := h.create(t, "ada", account.RoleAdmin, app.OriginCLI)
	uma := h.create(t, "uma", account.RoleUser, app.OriginCLI)
	vic := h.create(t, "vic", account.RoleUser, app.OriginCLI)
	wes := h.create(t, "wes", account.RoleUser, app.OriginCLI)
	// Ownership moves only to an account that has set up how it signs in.
	exec(t, h.store, `UPDATE users SET enrolled_at = 1 WHERE id IN (?, ?)`, olga.ID, ada.ID)
	applicants := map[string]account.Account{}
	for _, name := range []string{"pam", "pia", "pat", "pez"} {
		a := h.createIn(t, name, account.RoleUser, account.StatePending, app.OriginSignup)
		exec(t, h.store, `UPDATE users SET enrolled_at = 1 WHERE id = ?`, a.ID)
		applicants[name] = a
	}
	invites := make([]app.Invite, 2)
	for i := range invites {
		inv, _, err := h.invites.Make(ctx, &app.MakerOperator{}, app.InviteSpec{Expiry: app.Expiry7Days, Uses: 1})
		if err != nil {
			t.Fatal(err)
		}
		invites[i] = inv
	}
	adaAdmin := h.adminOf(t, ada, auth.MethodPasskey)
	op, byAda := app.Changer(app.ByOperator{}), app.Changer(adaAdmin)
	host := func(s string) render.EmbedHost {
		e, err := render.ParseEmbedHost(s)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	acct := func(kind admin.Kind, a account.Account, was, now string) entryRow {
		return entryRow{
			kind: kind.String(), targetKind: "account", targetPublic: a.PublicID.String(),
			targetName: a.Username.String(), old: was, new: now,
		}
	}
	server := func(kind admin.Kind, name string) entryRow {
		return entryRow{kind: kind.String(), targetKind: "server", targetName: name}
	}
	second := func(_ any, err error) error { return err }
	steps := []historyStep{
		{
			"SetRole", op, func(by app.Changer) error { return h.accounts.SetRole(ctx, by, uma.Username, account.RoleTrusted) },
			acct(admin.KindRoleChanged, uma, "user", "trusted"),
		},
		{
			"SetRole", byAda, func(by app.Changer) error { return h.accounts.SetRole(ctx, by, uma.Username, account.RoleUser) },
			acct(admin.KindRoleChanged, uma, "trusted", "user"),
		},
		{
			"Disable", op, func(by app.Changer) error { return h.accounts.Disable(ctx, by, uma.Username) },
			acct(admin.KindAccountDisabled, uma, "", ""),
		},
		{
			"Enable", byAda, func(by app.Changer) error { return h.accounts.Enable(ctx, by, uma.Username) },
			acct(admin.KindAccountEnabled, uma, "", ""),
		},
		{
			"Disable", byAda, func(by app.Changer) error { return h.accounts.Disable(ctx, by, uma.Username) },
			acct(admin.KindAccountDisabled, uma, "", ""),
		},
		{
			"Enable", op, func(by app.Changer) error { return h.accounts.Enable(ctx, by, uma.Username) },
			acct(admin.KindAccountEnabled, uma, "", ""),
		},
	}
	for _, by := range []app.Changer{op, byAda} {
		steps = append(steps, historyStep{"SignOutUser", by, func(by app.Changer) error {
			return second(h.accounts.SignOutUser(ctx, by, uma.Username))
		}, acct(admin.KindSignedOut, uma, "", "")})
	}
	for name, by := range map[string]app.Changer{"pam": op, "pia": byAda} {
		a := applicants[name]
		steps = append(steps, historyStep{"Approve", by, func(by app.Changer) error {
			return h.signups.Approve(ctx, by, a.Username)
		}, acct(admin.KindSignupApproved, a, "", "")})
	}
	for name, by := range map[string]app.Changer{"pat": op, "pez": byAda} {
		a := applicants[name]
		// The account goes with the change, so its entry keeps its public
		// ID alone.
		want := acct(admin.KindSignupDeclined, a, "", "")
		want.targetName = ""
		steps = append(steps, historyStep{"Decline", by, func(by app.Changer) error {
			return h.signups.Decline(ctx, by, a.Username)
		}, want})
	}
	deletedVic, deletedWes := acct(admin.KindAccountDeleted, vic, "", ""), acct(admin.KindAccountDeleted, wes, "", "")
	deletedVic.targetName, deletedWes.targetName = "", ""
	steps = append(steps,
		historyStep{"Delete", op, func(app.Changer) error {
			return h.accounts.Delete(ctx, &app.DeleteByOperator{Username: vic.Username})
		}, deletedVic},
		historyStep{"Delete", byAda, func(app.Changer) error {
			return h.accounts.Delete(ctx, &app.DeleteByAdmin{
				Session: adaAdmin.Session, Username: wes.Username, Typed: "wes",
			})
		}, deletedWes},
		historyStep{"AddEmbedHost", op, func(by app.Changer) error {
			return third(h.settings.AddEmbedHost(ctx, by, h.jobs, host("a.example.org")))
		}, server(admin.KindEmbedHostAdded, "a.example.org")},
		historyStep{"AddEmbedHost", byAda, func(by app.Changer) error {
			return third(h.settings.AddEmbedHost(ctx, by, h.jobs, host("b.example.org")))
		}, server(admin.KindEmbedHostAdded, "b.example.org")},
		historyStep{"RemoveEmbedHost", op, func(by app.Changer) error {
			return third(h.settings.RemoveEmbedHost(ctx, by, h.jobs, host("b.example.org")))
		}, server(admin.KindEmbedHostRemoved, "b.example.org")},
		historyStep{"RemoveEmbedHost", byAda, func(by app.Changer) error {
			return third(h.settings.RemoveEmbedHost(ctx, by, h.jobs, host("a.example.org")))
		}, server(admin.KindEmbedHostRemoved, "a.example.org")},
	)
	for _, c := range []struct {
		name string
		by   app.Changer
		d    string
	}{{"op", op, "x.example"}, {"ada", byAda, "y.example"}} {
		steps = append(steps,
			historyStep{"Block", c.by, func(by app.Changer) error {
				return second(h.fed.Block(ctx, by, domain(t, c.d)))
			}, server(admin.KindServerBlocked, c.d)},
			historyStep{"Unblock", c.by, func(by app.Changer) error {
				return second(h.fed.Unblock(ctx, by, domain(t, c.d)))
			}, server(admin.KindServerUnblocked, c.d)},
			historyStep{"Allow", c.by, func(by app.Changer) error {
				return second(h.fed.Allow(ctx, by, domain(t, c.d)))
			}, server(admin.KindServerAllowed, c.d)},
			historyStep{"Disallow", c.by, func(by app.Changer) error {
				return second(h.fed.Disallow(ctx, by, domain(t, c.d)))
			}, server(admin.KindServerDisallowed, c.d)},
		)
	}
	withdrawn := func(i app.Invite) entryRow {
		return entryRow{kind: admin.KindInviteWithdrawn.String(), targetKind: "invite", targetPublic: i.ID.String()}
	}
	steps = append(steps,
		historyStep{"Revoke", op, func(app.Changer) error {
			return h.invites.Revoke(ctx, &app.MakerOperator{}, invites[0].ID)
		}, withdrawn(invites[0])},
		historyStep{"Revoke", byAda, func(app.Changer) error {
			return h.invites.Revoke(ctx, &app.MakerAdmin{Session: adaAdmin.Session}, invites[1].ID)
		}, withdrawn(invites[1])},
		// ada becomes the owner, and then gives it back, as the owner.
		historyStep{"TransferOwner", op, func(by app.Changer) error {
			return third(h.accounts.TransferOwner(ctx, by, ada.Username))
		}, acct(admin.KindOwnershipMoved, ada, "", "")},
		historyStep{"TransferOwner", byAda, func(by app.Changer) error {
			return third(h.accounts.TransferOwner(ctx, by, olga.Username))
		}, acct(admin.KindOwnershipMoved, olga, "", "")},
	)
	mark := lastEntry(t, h.world)
	for _, s := range steps {
		if err := s.do(s.by); err != nil {
			t.Fatalf("%s by %T: %v", s.name, s.by, err)
		}
		var got []entryRow
		got, mark = entriesAfter(t, h.world, mark)
		want := s.want
		want.byKind = "operator-cli"
		if _, ok := s.by.(app.ByAdmin); ok {
			want.byKind, want.byPublic = "admin", ada.PublicID.String()
		}
		if len(got) != 1 || got[0] != want {
			t.Errorf("%s by %s: the history gained %+v, want one entry %+v", s.name, want.byKind, got, want)
		}
	}

	// The command line's own: an account made, and reset, and every
	// account signed out.
	zed, err := h.accounts.Create(ctx, app.ActorOperatorCLI, app.NewAccount{
		Username: username(t, "zed"), Role: account.RoleUser, State: account.StateActive, Origin: app.OriginCLI,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.accounts.Reset(ctx, app.ActorOperatorCLI, zed.Username, app.ResetMethods,
		app.ResetWhenLinkUsed); err != nil {
		t.Fatal(err)
	}
	if _, err := h.accounts.SignOutEveryone(ctx, app.ActorOperatorCLI); err != nil {
		t.Fatal(err)
	}
	got, _ := entriesAfter(t, h.world, mark)
	cli := func(e entryRow) entryRow {
		e.byKind = "operator-cli"
		return e
	}
	want := []entryRow{
		cli(acct(admin.KindAccountCreated, zed, "", "user")), cli(acct(admin.KindAccountReset, zed, "", "")),
		cli(entryRow{kind: admin.KindEveryoneSignedOut.String(), targetKind: "site"}),
	}
	if !slices.Equal(got, want) {
		t.Errorf("the command line's own changes left %+v, want %+v", got, want)
	}
}

// third returns err, dropping the two results before it.
func third[A, B any](_ A, _ B, err error) error { return err }

// TestMessageOneEntry: an admin message, to every account or to one,
// leaves one entry, by each side, naming the mailing and the one account.
func TestMessageOneEntry(t *testing.T) {
	t.Parallel()
	w, _ := newMailingWorldAt(t)
	sessions := newSessions(t, w.s, w.clock, httpsBase)
	mail := w.adminMail(t, true)
	ctx := t.Context()
	if n, err := mail.Queue(ctx, app.ByOperator{}, adminSubject, []byte(adminText), app.ToEveryAccount()); err != nil ||
		n != 1 {
		t.Fatalf("Queue to ana alone = %d, %v", n, err)
	}
	w.accounts(t)
	cy := w.id(t, `SELECT id FROM users WHERE username = 'cy'`)
	cyPublic := ""
	if err := w.s.DB().QueryRowContext(ctx, `SELECT public_id FROM users WHERE id = ?`, cy).Scan(&cyPublic); err != nil {
		t.Fatal(err)
	}
	c := renewWith(t, sessions, auth.UserID(cy), auth.MethodPasskey, firefoxOnMac)
	byCy := app.ByAdmin{Session: loaded(t, sessions, c.Value, "cy's session")}
	if _, err := mail.Queue(ctx, byCy, adminSubject, []byte(adminText), app.ToAccount(adminUser(t, "bob"))); err != nil {
		t.Fatal(err)
	}
	rows, err := w.s.DB().QueryContext(ctx, `SELECT h.by_kind || '/' || coalesce(h.by_public, '') || '/' || h.kind ||
		'/' || coalesce(h.target_name, '') || '/' || (h.target_public = m.public_id)
		FROM admin_history AS h JOIN mailings AS m ON m.public_id = h.target_public ORDER BY h.id`)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(errors.Join(err, rows.Close()))
		}
		got = append(got, s)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		t.Fatal(err)
	}
	want := []string{"operator-cli//message-sent//1", "admin/" + cyPublic + "/message-sent/bob/1"}
	if !slices.Equal(got, want) {
		t.Errorf("the history of the messages = %q, want %q", got, want)
	}
}

// TestNoOpNoEntry: a role an account has already changes nothing, and
// leaves no entry, by either side.
func TestNoOpNoEntry(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	uma := w.create(t, "uma", account.RoleUser, app.OriginCLI)
	ada := w.create(t, "ada", account.RoleAdmin, app.OriginCLI)
	mark := lastEntry(t, w)
	for _, by := range []app.Changer{app.ByOperator{}, w.adminOf(t, ada, auth.MethodPasskey)} {
		if err := w.accounts.SetRole(t.Context(), by, uma.Username, account.RoleUser); err != nil {
			t.Errorf("SetRole to the role it has, by %T: %v", by, err)
		}
	}
	wantNoEntry(t, w, mark, "a role it has already")
}

// refuseSecurityEvents makes every write to the security log fail, until
// the test ends: a store failure after a change's first writes.
func refuseSecurityEvents(t *testing.T, w *world) func() {
	t.Helper()
	exec(t, w.store, `CREATE TRIGGER refuse_events BEFORE INSERT ON security_events
		BEGIN SELECT RAISE(ABORT, 'refused'); END`)
	return func() { exec(t, w.store, `DROP TRIGGER refuse_events`) }
}

// TestFailedChangeNoEntry: a refused change, and one whose transaction
// fails after its first write, leave no entry and change nothing.
func TestFailedChangeNoEntry(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	olga := w.create(t, "olga", account.RoleOwner, app.OriginCLI)
	ada := w.create(t, "ada", account.RoleAdmin, app.OriginCLI)
	uma := w.create(t, "uma", account.RoleUser, app.OriginCLI)
	byAda := w.adminOf(t, ada, auth.MethodPasskey)
	ctx := t.Context()
	mark := lastEntry(t, w)
	if err := w.accounts.Disable(ctx, app.ByOperator{}, olga.Username); !isConflict(err) {
		t.Errorf("Disable of the owner: %v, want *app.ConflictError", err)
	}
	if err := w.accounts.Disable(ctx, byAda, olga.Username); !isForbidden(err) {
		t.Errorf("Disable of the owner by an admin: %v, want *app.ForbiddenError", err)
	}
	wantNoEntry(t, w, mark, "after the refusals")

	restore := refuseSecurityEvents(t, w)
	for _, by := range []app.Changer{app.ByOperator{}, byAda} {
		if err := w.accounts.SetRole(ctx, by, uma.Username, account.RoleTrusted); err == nil {
			t.Errorf("SetRole by %T with the security log refused: no error", by)
		}
	}
	restore()
	wantNoEntry(t, w, mark, "after the failed changes")
	if got := w.get(t, uma.ID); got.Role != account.RoleUser {
		t.Errorf("uma's role is %s after the failed changes, want user", got.Role)
	}
}

// TestHistoryLogLineAfterCommit: a change tells the operator's log of its
// entry once it has committed, with its kind, who made it and its target
// by their public IDs, and nothing else; a change that fails tells it
// nothing.
func TestHistoryLogLineAfterCommit(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.create(t, "ada", account.RoleAdmin, app.OriginCLI)
	uma := w.create(t, "uma", account.RoleUser, app.OriginCLI)
	byAda := w.adminOf(t, ada, auth.MethodPasskey)
	before := strings.Count(w.accountLogs.String(), adminChangeMsg)
	restore := refuseSecurityEvents(t, w)
	if err := w.accounts.SetRole(t.Context(), byAda, uma.Username, account.RoleTrusted); err == nil {
		t.Fatal("SetRole with the security log refused: no error")
	}
	restore()
	if got := strings.Count(w.accountLogs.String(), adminChangeMsg); got != before {
		t.Errorf("a failed change logged %d records of the history", got-before)
	}
	if err := w.accounts.SetRole(t.Context(), byAda, uma.Username, account.RoleTrusted); err != nil {
		t.Fatal(err)
	}
	var lines []map[string]any
	for line := range strings.Lines(w.accountLogs.String()) {
		var r map[string]any
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("a record that is not JSON: %q", line)
		}
		if r["msg"] == adminChangeMsg && r["kind"] == admin.KindRoleChanged.String() {
			lines = append(lines, r)
		}
	}
	if len(lines) != 1 {
		t.Fatalf("%d records of the role changed, want 1", len(lines))
	}
	r := lines[0]
	delete(r, "time")
	want := map[string]any{
		"level": "INFO", "msg": adminChangeMsg, "kind": "role-changed", "by": ada.PublicID.String(),
		"target": "account", "target_id": uma.PublicID.String(),
	}
	if !maps.Equal(r, want) {
		t.Errorf("the record is %v, want %v", r, want)
	}
	wantNoName(t, w.accountLogs.String(), "uma")
}

// TestCommandLineEntry: an entry the command line made is shown as the
// command line's, naming no account.
func TestCommandLineEntry(t *testing.T) {
	t.Parallel()
	w := newHistoryWorld(t)
	ada := w.create(t, "ada", account.RoleAdmin, app.OriginCLI)
	uma := w.create(t, "uma", account.RoleUser, app.OriginCLI)
	if err := w.accounts.Disable(t.Context(), app.ByOperator{}, uma.Username); err != nil {
		t.Fatal(err)
	}
	page, err := w.history.Page(t.Context(), w.adminOf(t, ada, auth.MethodPasskey).Session, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Entries) == 0 {
		t.Fatal("the history is empty")
	}
	e := page.Entries[0]
	if e.Kind != admin.KindAccountDisabled || e.By != (app.EntryBy{CommandLine: true}) ||
		e.Target.Name != "uma" || !e.Target.Exists {
		t.Errorf("the newest entry is %+v, want uma turned off by the command line", e)
	}
}

// TestDeletedTargetShowsPublicID: once an account is deleted, the entries
// that name it, and those it made, keep its public ID alone.
func TestDeletedTargetShowsPublicID(t *testing.T) {
	t.Parallel()
	w := newHistoryWorld(t)
	olga := w.create(t, "olga", account.RoleOwner, app.OriginCLI)
	ada := w.create(t, "ada", account.RoleAdmin, app.OriginCLI)
	uma := w.create(t, "uma", account.RoleUser, app.OriginCLI)
	ctx := t.Context()
	if err := w.accounts.Disable(ctx, w.adminOf(t, ada, auth.MethodPasskey), uma.Username); err != nil {
		t.Fatal(err)
	}
	for _, u := range []account.Username{uma.Username, ada.Username} {
		if err := w.accounts.Delete(ctx, &app.DeleteByOperator{Username: u}); err != nil {
			t.Fatal(err)
		}
	}
	page, err := w.history.Page(ctx, w.adminOf(t, olga, auth.MethodPasskey).Session, 0)
	if err != nil {
		t.Fatal(err)
	}
	var disabled []app.Entry
	for _, e := range page.Entries {
		if e.Kind == admin.KindAccountDisabled {
			disabled = append(disabled, e)
		}
		if e.Target.PublicID == uma.PublicID.String() && (e.Target.Name != "" || e.Target.Exists) {
			t.Errorf("an entry of uma's, deleted, is %+v, want her public ID alone", e)
		}
	}
	want := app.EntryBy{PublicID: ada.PublicID}
	if len(disabled) != 1 || disabled[0].By != want {
		t.Errorf("the entries of uma turned off are %+v, want one by ada's public ID alone", disabled)
	}
}

// TestHistoryShowsAnyStoredReason: a reason stored before its rule was
// made stricter is shown as it was written, and refuses no page.
func TestHistoryShowsAnyStoredReason(t *testing.T) {
	t.Parallel()
	w := newHistoryWorld(t)
	olga := w.create(t, "olga", account.RoleOwner, app.OriginCLI)
	uma := w.create(t, "uma", account.RoleUser, app.OriginCLI)
	if err := w.accounts.Disable(t.Context(), app.ByOperator{}, uma.Username); err != nil {
		t.Fatal(err)
	}
	const old = "Spam\u202elinks" // admin.NewReason refuses it
	exec(t, w.store, `UPDATE admin_history SET reason = ?`, old)
	page, err := w.history.Page(t.Context(), w.adminOf(t, olga, auth.MethodPasskey).Session, 0)
	if err != nil || len(page.Entries) == 0 || page.Entries[0].Reason != old {
		t.Errorf("Page = %+v, %v; want its first entry with the reason %q", page.Entries, err, old)
	}
}

// TestHistorySweep: the sweep deletes the entries admin.HistoryKept old,
// and keeps the younger.
func TestHistorySweep(t *testing.T) {
	t.Parallel()
	w := newHistoryWorld(t)
	w.create(t, "uma", account.RoleUser, app.OriginCLI)
	w.clock.set(start.Add(time.Hour))
	w.create(t, "vic", account.RoleUser, app.OriginCLI)
	w.clock.set(start.Add(admin.HistoryKept - time.Millisecond))
	if n, err := w.history.Sweep(t.Context()); err != nil || n != 0 {
		t.Errorf("Sweep before its time = %d, %v; want 0", n, err)
	}
	w.clock.set(start.Add(admin.HistoryKept))
	if n, err := w.history.Sweep(t.Context()); err != nil || n != 1 {
		t.Errorf("Sweep at its time = %d, %v; want 1", n, err)
	}
	if got, _ := entriesAfter(t, w.world, 0); len(got) != 1 || got[0].targetName != "vic" {
		t.Errorf("the history after the sweep is %+v, want vic's making alone", got)
	}
}
