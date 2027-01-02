// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"database/sql"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/apitoken"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/store/storedb"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// eventSpellings is every event kind's spelling, in the order of the
// constants.
var eventSpellings = []string{
	"account-created", "signed-in", "method-added", "method-removed", "password-changed", "recovery-codes-made",
	"recovery-code-used", "recovery-completed", "provider-linked", "provider-unlinked", "session-revoked",
	"other-sessions-revoked", "signed-out-everywhere", "exported", "role-changed", "disabled", "enabled", "reset",
	"became-owner", "gave-ownership", "approved", "share-made", "share-withdrawn", "address-added",
	"address-changed", "address-removed", "address-reported", "password-reset", "new-blogs-allowed", "token-made",
	"token-revoked", "tokens-ended", "token-refused", "app-approved", "app-signed-in", "token-code-reused",
	"log-acknowledged", "provider-replaced",
}

// allKinds returns every event kind, in the order of the constants.
func allKinds() []app.EventKind {
	var all []app.EventKind
	for k := app.EventAccountCreated; k.String() != ""; k++ {
		all = append(all, k)
	}
	return all
}

// shaped returns an event of kind k with what k needs: a sign-in method
// for signed-in, a factor for method-added and method-removed, and a role
// for role-changed.
func shaped(k app.EventKind) app.Event {
	e := app.Event{Kind: k, Actor: app.ActorAccount}
	if k == app.EventSignedIn {
		e.Method = auth.MethodPasswordTOTP
	}
	if k == app.EventMethodAdded || k == app.EventMethodRemoved {
		e.Factor = auth.FactorTOTP
	}
	if k == app.EventRoleChanged {
		e.Detail = app.DetailRole(account.RoleTrusted)
	}
	if k == app.EventReset {
		e.Detail = app.DetailReset(app.ResetMethods)
	}
	if k == app.EventTokenMade || k == app.EventTokenRevoked || k == app.EventTokenRefused ||
		k == app.EventAppApproved || k == app.EventAppSignedIn || k == app.EventTokenCodeReused {
		name, err := apitoken.NewName("a script")
		if err != nil {
			panic(err)
		}
		e.Detail = app.DetailToken(name)
	}
	return e
}

// notices returns the kind, created_at and expires_at of each notice of
// user, in the order they were raised.
func (w *world) notices(t *testing.T, user auth.UserID) []noticeRow {
	t.Helper()
	rows, err := w.store.DB().QueryContext(t.Context(),
		`SELECT public_id, kind, created_at, expires_at FROM notices WHERE user_id = ? ORDER BY id`, user)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			t.Error(err)
		}
	}()
	var out []noticeRow
	for rows.Next() {
		var n noticeRow
		if err := rows.Scan(&n.publicID, &n.kind, &n.created, &n.expires); err != nil {
			t.Fatal(err)
		}
		out = append(out, n)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// noticeRow is one row of the notices table.
type noticeRow struct {
	publicID, kind   string
	created, expires int64
}

// noticeKinds returns the kinds of ns, in their order.
func noticeKinds(ns []noticeRow) []string {
	out := make([]string, 0, len(ns))
	for _, n := range ns {
		out = append(out, n.kind)
	}
	return out
}

func TestEventKinds(t *testing.T) {
	t.Parallel()
	all := allKinds()
	got := make([]string, 0, len(all))
	for _, k := range all {
		got = append(got, k.String())
	}
	if !slices.Equal(got, eventSpellings) {
		t.Errorf("the event kinds are spelt %v, want %v", got, eventSpellings)
	}
	for _, k := range []app.EventKind{0, app.EventProviderReplaced + 1} {
		if s := k.String(); s != "" {
			t.Errorf("EventKind(%d).String() = %q, want \"\"", k, s)
		}
		if _, ok := k.Notice(); ok {
			t.Errorf("EventKind(%d) raises a notice", k)
		}
	}
	methodChanged := []app.EventKind{
		app.EventMethodAdded, app.EventMethodRemoved, app.EventPasswordChanged, app.EventRecoveryCodesMade,
		app.EventProviderLinked, app.EventProviderUnlinked, app.EventReset, app.EventRecoveryCompleted,
		app.EventPasswordReset,
	}
	addressChanged := []app.EventKind{app.EventAddressAdded, app.EventAddressChanged, app.EventAddressRemoved}
	for _, k := range all {
		n, ok := k.Notice()
		switch {
		case slices.Contains(methodChanged, k):
			if !ok || n != app.NoticeMethodChanged {
				t.Errorf("%v raises %v, %v; want method-changed", k, n, ok)
			}
		case slices.Contains(addressChanged, k):
			if !ok || n != app.NoticeAddressChanged {
				t.Errorf("%v raises %v, %v; want address-changed", k, n, ok)
			}
		case k == app.EventRecoveryCodeUsed:
			if !ok || n != app.NoticeRecovery {
				t.Errorf("%v raises %v, %v; want recovery", k, n, ok)
			}
		case ok:
			t.Errorf("%v raises %v, want no notice", k, n)
		}
	}
	if app.NoticeMethodChanged.String() != "method-changed" || app.NoticeRecovery.String() != "recovery" ||
		app.NoticeAddressChanged.String() != "address-changed" || app.NoticeKind(0).String() != "" {
		t.Error("the notice kinds are not spelt method-changed, recovery and address-changed, with none for the " +
			"zero NoticeKind")
	}
	if app.ActorAccount.String() != "account" || app.ActorOperatorCLI.String() != "operator-cli" || app.Actor(0).String() != "" {
		t.Error("the actors are not spelt account and operator-cli, with none for the zero Actor")
	}
	if (app.EventDetail{}).String() != "" {
		t.Error("the zero EventDetail is spelt")
	}
	if _, ok := (app.EventDetail{}).Role(); ok {
		t.Error("the zero EventDetail names a role")
	}
}

func TestSecurityLogRecordsActorAndAgent(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ctx := t.Context()
	u := w.create(t, "una", account.RoleUser, app.OriginSignup)
	w.enrol(t, u.ID)

	firefox := auth.Agent{Browser: auth.BrowserFirefox, System: auth.SystemLinux}
	w.clock.set(start.Add(time.Minute))
	if err := w.log.Record(ctx, u.ID, app.Event{Kind: app.EventSignedIn, Method: auth.MethodPasskey, Actor: app.ActorAccount, Agent: firefox}); err != nil {
		t.Fatalf("Record: %v", err)
	}
	w.clock.set(start.Add(2 * time.Minute))
	if err := w.log.Record(ctx, u.ID, app.Event{
		Kind: app.EventRoleChanged, Detail: app.DetailRole(account.RoleTrusted), Actor: app.ActorOperatorCLI,
		Agent: auth.Agent{Browser: auth.BrowserChrome, System: auth.SystemWindows},
	}); err != nil {
		t.Fatalf("Record: %v", err)
	}
	// An event that says when it happened keeps that time.
	at := start.Add(3 * time.Minute)
	if err := w.log.Record(ctx, u.ID, app.Event{At: at, Kind: app.EventMethodAdded, Factor: auth.FactorPassword, Actor: app.ActorAccount}); err != nil {
		t.Fatalf("Record: %v", err)
	}

	events := w.wantKinds(t, u.ID, app.EventMethodAdded, app.EventRoleChanged, app.EventSignedIn, app.EventAccountCreated)
	want := []app.Event{
		{At: at, Kind: app.EventMethodAdded, Factor: auth.FactorPassword, Actor: app.ActorAccount},
		{At: start.Add(2 * time.Minute), Kind: app.EventRoleChanged, Detail: app.DetailRole(account.RoleTrusted), Actor: app.ActorOperatorCLI},
		{At: start.Add(time.Minute), Kind: app.EventSignedIn, Method: auth.MethodPasskey, Actor: app.ActorAccount, Agent: firefox},
	}
	for i, e := range want {
		got := events[i]
		if !got.At.Equal(e.At) || got.Kind != e.Kind || got.Method != e.Method || got.Factor != e.Factor ||
			got.Detail != e.Detail || got.Actor != e.Actor || got.Agent != e.Agent {
			t.Errorf("event %d = %+v, want %+v", i, got, e)
		}
	}
	// The operator works from the command line, where there is no browser.
	if n := count(t, w.store, `SELECT count(*) FROM security_events WHERE actor = 'operator-cli' AND agent_browser IS NULL AND agent_system IS NULL`); n != 1 {
		t.Errorf("%d operator events with no browser or system, want 1", n)
	}
	if n := count(t, w.store, `SELECT count(*) FROM security_events WHERE agent_browser = 'firefox' AND agent_system = 'linux' AND method = 'passkey'`); n != 1 {
		t.Errorf("%d sign-ins from Firefox on Linux with a passkey, want 1", n)
	}

	t.Run("every kind", func(t *testing.T) {
		v := newWorld(t)
		x := v.create(t, "xena", account.RoleUser, app.OriginCLI)
		for _, k := range allKinds() {
			if err := v.log.Record(t.Context(), x.ID, shaped(k)); err != nil {
				t.Errorf("Record(%v): %v", k, err)
			}
		}
		if n := count(t, v.store, `SELECT count(DISTINCT kind) FROM security_events WHERE user_id = ?`, x.ID); n != len(eventSpellings) {
			t.Errorf("%d kinds stored, want %d", n, len(eventSpellings))
		}
		if got := len(v.events(t, x.ID)); got != len(eventSpellings)+1 {
			t.Errorf("List gives %d events, want %d", got, len(eventSpellings)+1)
		}
	})

	t.Run("refused as a bug", func(t *testing.T) {
		before := count(t, w.store, `SELECT count(*) FROM security_events`)
		for name, e := range map[string]app.Event{
			"no kind":                   {Actor: app.ActorAccount},
			"a kind past the last":      {Kind: app.EventProviderReplaced + 1, Actor: app.ActorAccount},
			"no actor":                  {Kind: app.EventExported},
			"an actor past the last":    {Kind: app.EventExported, Actor: app.ActorAdmin + 1},
			"a sign-in with no method":  {Kind: app.EventSignedIn, Actor: app.ActorAccount},
			"a sign-in by enrolment":    {Kind: app.EventSignedIn, Method: auth.MethodEnrolment, Actor: app.ActorAccount},
			"a sign-in when recovered":  {Kind: app.EventSignedIn, Method: auth.MethodRecovered, Actor: app.ActorAccount},
			"a method added, no factor": {Kind: app.EventMethodAdded, Actor: app.ActorAccount},
			"a method added by method": {
				Kind: app.EventMethodAdded, Method: auth.MethodPasskey, Factor: auth.FactorPasskey, Actor: app.ActorAccount,
			},
			"a factor past the last":     {Kind: app.EventMethodRemoved, Factor: auth.FactorTOTP + 1, Actor: app.ActorAccount},
			"a role change with no role": {Kind: app.EventRoleChanged, Actor: app.ActorOperatorCLI},
			"a role on another kind":     {Kind: app.EventDisabled, Detail: app.DetailRole(account.RoleUser), Actor: app.ActorOperatorCLI},
			"a method on another kind":   {Kind: app.EventExported, Method: auth.MethodPasskey, Actor: app.ActorAccount},
			"a factor on another kind":   {Kind: app.EventExported, Factor: auth.FactorPasskey, Actor: app.ActorAccount},
			"a role past the last":       {Kind: app.EventRoleChanged, Detail: app.DetailRole(account.RoleOwner + 1), Actor: app.ActorOperatorCLI},
			"a reset with no kind":       {Kind: app.EventReset, Actor: app.ActorOperatorCLI},
			"a reset's kind elsewhere":   {Kind: app.EventDisabled, Detail: app.DetailReset(app.ResetPassword), Actor: app.ActorOperatorCLI},
			"a reset past the last":      {Kind: app.EventReset, Detail: app.DetailReset(app.ResetMethods + 1), Actor: app.ActorOperatorCLI},
			"a token's event, no name":   {Kind: app.EventTokenMade, Actor: app.ActorAccount},
			"a token's name elsewhere":   {Kind: app.EventTokensEnded, Detail: shaped(app.EventTokenMade).Detail, Actor: app.ActorAccount},
		} {
			if err := w.log.Record(t.Context(), u.ID, e); err == nil {
				t.Errorf("%s: Record succeeded", name)
			}
		}
		if err := w.log.Record(t.Context(), 0, shaped(app.EventExported)); err == nil {
			t.Error("Record for the zero UserID succeeded")
		}
		if after := count(t, w.store, `SELECT count(*) FROM security_events`); after != before {
			t.Errorf("%d events stored by refused records", after-before)
		}
	})
}

func TestRecordRaisesNotice(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ctx := t.Context()
	u := w.create(t, "vera", account.RoleUser, app.OriginCLI)
	w.enrol(t, u.ID)
	w.clock.set(start.Add(time.Hour))
	if err := w.log.Record(ctx, u.ID, shaped(app.EventPasswordChanged)); err != nil {
		t.Fatal(err)
	}
	ns := w.notices(t, u.ID)
	if len(ns) != 1 || ns[0].kind != "method-changed" || ns[0].created != ms(start.Add(time.Hour)) ||
		ns[0].expires != ms(start.Add(time.Hour+14*24*time.Hour)) || len(ns[0].publicID) != 26 {
		t.Fatalf("notices %+v, want one method-changed, from now until 14 days on, with a public ID", ns)
	}
	if err := w.log.Record(ctx, u.ID, shaped(app.EventSignedIn)); err != nil {
		t.Fatal(err)
	}
	if got := noticeKinds(w.notices(t, u.ID)); !slices.Equal(got, []string{"method-changed"}) {
		t.Errorf("notices %v after a sign-in, want the one method-changed alone", got)
	}
	if err := w.log.Record(ctx, u.ID, shaped(app.EventRecoveryCodeUsed)); err != nil {
		t.Fatal(err)
	}
	if got := noticeKinds(w.notices(t, u.ID)); !slices.Equal(got, []string{"method-changed", "recovery"}) {
		t.Errorf("notices %v after a recovery code, want method-changed and recovery", got)
	}
	// The same kind again, in a transaction of its own, is a notice of its
	// own.
	if err := w.log.Record(ctx, u.ID, shaped(app.EventMethodRemoved)); err != nil {
		t.Fatal(err)
	}
	if got := noticeKinds(w.notices(t, u.ID)); !slices.Equal(got, []string{"method-changed", "recovery", "method-changed"}) {
		t.Errorf("notices %v, want a second method-changed", got)
	}
	if ns := w.notices(t, u.ID); ns[0].publicID == ns[2].publicID {
		t.Error("two notices share a public ID")
	}
}

func TestRecordOneNoticePerTransaction(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ctx := t.Context()
	u := w.create(t, "wade", account.RoleUser, app.OriginCLI)
	w.enrol(t, u.ID)
	if err := w.log.Record(ctx, u.ID,
		shaped(app.EventMethodAdded), shaped(app.EventMethodRemoved), shaped(app.EventRecoveryCodesMade)); err != nil {
		t.Fatal(err)
	}
	if got := noticeKinds(w.notices(t, u.ID)); !slices.Equal(got, []string{"method-changed"}) {
		t.Errorf("notices %v after three changes in one transaction, want one method-changed", got)
	}
	if n := len(w.events(t, u.ID)); n != 4 {
		t.Errorf("%d events, want each change recorded, and the account's making", n)
	}
	if err := w.log.Record(ctx, u.ID, shaped(app.EventRecoveryCodeUsed), shaped(app.EventRecoveryCompleted),
		shaped(app.EventRecoveryCodesMade)); err != nil {
		t.Fatal(err)
	}
	if got := noticeKinds(w.notices(t, u.ID)); !slices.Equal(got, []string{"method-changed", "recovery", "method-changed"}) {
		t.Errorf("notices %v, want one of each kind for the second transaction", got)
	}
	// Another account in the same transaction has its own notice.
	x := w.create(t, "xavi", account.RoleUser, app.OriginCLI)
	w.enrol(t, x.ID)
	if err := w.store.InTx(ctx, func(q *storedb.Queries) error {
		return w.log.RecordIn(ctx, q, map[auth.UserID][]app.Event{
			u.ID: {shaped(app.EventPasswordChanged)},
			x.ID: {shaped(app.EventPasswordChanged)},
		})
	}); err != nil {
		t.Fatal(err)
	}
	if n := len(w.notices(t, x.ID)); n != 1 {
		t.Errorf("%d notices of the second account, want 1", n)
	}
	if n := len(w.notices(t, u.ID)); n != 4 {
		t.Errorf("%d notices of the first account, want 4", n)
	}
}

func TestRecordNoNoticeBeforeEnrolment(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ctx := t.Context()
	u := w.create(t, "yara", account.RoleUser, app.OriginSignup)
	if err := w.log.Record(ctx, u.ID, shaped(app.EventMethodAdded), shaped(app.EventRecoveryCodesMade)); err != nil {
		t.Fatal(err)
	}
	if ns := w.notices(t, u.ID); len(ns) != 0 {
		t.Errorf("notices %+v for a first enrolment, want none", ns)
	}
	w.wantKinds(t, u.ID, app.EventRecoveryCodesMade, app.EventMethodAdded, app.EventAccountCreated)
	w.enrol(t, u.ID)
	if err := w.log.Record(ctx, u.ID, shaped(app.EventMethodAdded)); err != nil {
		t.Fatal(err)
	}
	if got := noticeKinds(w.notices(t, u.ID)); !slices.Equal(got, []string{"method-changed"}) {
		t.Errorf("notices %v once enrolled, want one method-changed", got)
	}
	if err := w.log.Record(ctx, 999, shaped(app.EventMethodAdded)); err == nil {
		t.Error("Record for no account succeeded")
	}
}

// insertEvents stores n events of user, the i-th at at(i), in one
// transaction.
func (w *world) insertEvents(t *testing.T, user auth.UserID, n int, at func(i int) time.Time) {
	t.Helper()
	events := make([]app.Event, 0, n)
	for i := range n {
		events = append(events, app.Event{
			Kind: app.EventExported, Actor: app.ActorAccount, At: at(i),
			Agent: auth.Agent{Browser: auth.BrowserOther, System: auth.SystemOther},
		})
	}
	if err := w.log.Record(t.Context(), user, events...); err != nil {
		t.Fatal(err)
	}
}

func TestSecurityLogListAndAll(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ctx := t.Context()
	u := w.create(t, "zoe", account.RoleUser, app.OriginCLI)
	// Past the retention, and not swept yet: neither shows.
	w.insertEvents(t, u.ID, 3, func(i int) time.Time { return start.Add(-90*24*time.Hour - time.Duration(i)*time.Second) })
	w.insertEvents(t, u.ID, 204, func(i int) time.Time { return start.Add(-time.Duration(204-i) * time.Second) })

	newest, err := w.log.List(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(newest) != app.SecurityPageEvents || app.SecurityPageEvents != 200 {
		t.Fatalf("List gives %d events, want the newest %d, which is 200", len(newest), app.SecurityPageEvents)
	}
	if newest[0].Kind != app.EventAccountCreated || !newest[1].At.Equal(start.Add(-time.Second)) ||
		!newest[199].At.Equal(start.Add(-199*time.Second)) {
		t.Errorf("List runs from %v (%v) to %v, want the newest first", newest[0].Kind, newest[1].At, newest[199].At)
	}
	all, err := w.log.All(ctx, u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 205 || !all[0].At.Equal(start.Add(-204*time.Second)) || all[204].Kind != app.EventAccountCreated {
		t.Errorf("All gives %d events, from %v; want 205, the oldest kept first", len(all), all[0].At)
	}
	if got, err := w.log.List(ctx, 999); err != nil || len(got) != 0 {
		t.Errorf("List of no account = %v, %v; want none", got, err)
	}
}

func TestSecurityLogSweep(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newWorld(t)
	ctx := t.Context()
	retention := 90 * 24 * time.Hour
	if app.SecurityLogRetention != retention {
		t.Errorf("SecurityLogRetention = %v, want 90 days", app.SecurityLogRetention)
	}
	const many, refused = 1203, 500
	// The account is made before its events, as every account is.
	w.clock.set(start.Add(-retention - time.Hour))
	u := w.create(t, "ada", account.RoleUser, app.OriginCLI)
	w.clock.set(start)
	w.insertEvents(t, u.ID, many, func(i int) time.Time { return start.Add(-retention - time.Duration(many-i)*time.Millisecond) })
	w.insertEvents(t, u.ID, 1, func(int) time.Time { return start.Add(-retention) })
	w.insertEvents(t, u.ID, 1, func(int) time.Time { return start.Add(-retention + time.Millisecond) })
	// A trigger takes no parameters, so the time is written into it: that
	// of the 501st event, the account's making the first.
	exec(t, w.store, fmt.Sprintf(`CREATE TRIGGER refuse_one BEFORE DELETE ON security_events WHEN old.at = %d
		BEGIN SELECT RAISE(ABORT, 'refused'); END`, ms(start.Add(-retention-time.Duration(many-refused+1)*time.Millisecond))))
	n, err := w.log.Sweep(ctx)
	if err == nil || n != refused {
		t.Errorf("Sweep = %d, %v; want %d and the refusal: 500 a transaction, the oldest first", n, err, refused)
	}
	exec(t, w.store, `DROP TRIGGER refuse_one`)
	if n, err := w.log.Sweep(ctx); err != nil || n != many-refused+2 {
		t.Errorf("Sweep = %d, %v; want %d: the rest, and the event exactly 90 days old", n, err, many-refused+2)
	}
	if left := count(t, w.store, `SELECT count(*) FROM security_events`); left != 1 {
		t.Errorf("%d events left, want the one a millisecond younger than 90 days", left)
	}
	w.wantChainHolds(t, u)
}

func TestNewSecurityLogRefusesMissingDeps(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	for name, f := range map[string]func() (*app.SecurityLog, error){
		"store": func() (*app.SecurityLog, error) { d := w.logDeps(); d.Store = nil; return app.NewSecurityLog(d) },
		"key": func() (*app.SecurityLog, error) {
			d := w.logDeps()
			d.Key = auth.LogKey{}
			return app.NewSecurityLog(d)
		},
		"clock": func() (*app.SecurityLog, error) { d := w.logDeps(); d.Clock = nil; return app.NewSecurityLog(d) },
		"rand":  func() (*app.SecurityLog, error) { d := w.logDeps(); d.Rand = nil; return app.NewSecurityLog(d) },
		"logger": func() (*app.SecurityLog, error) {
			d := w.logDeps()
			d.Logger = nil
			return app.NewSecurityLog(d)
		},
		"provider's name of 1 to 40 characters": func() (*app.SecurityLog, error) {
			d := w.logDeps()
			d.Provider = strings.Repeat("é", 41)
			return app.NewSecurityLog(d)
		},
	} {
		if _, err := f(); err == nil {
			t.Errorf("NewSecurityLog without its %s returned no error", name)
		}
	}
	var zero *app.SecurityLog
	if _, err := zero.Sweep(t.Context()); err == nil {
		t.Error("the nil SecurityLog swept")
	}
	if _, err := zero.List(t.Context(), 1); err == nil {
		t.Error("the nil SecurityLog listed")
	}
	if _, err := zero.CheckChains(t.Context()); err == nil {
		t.Error("the nil SecurityLog checked")
	}
	if _, err := app.NewSecurityLog(w.logDeps()); err != nil {
		t.Errorf("NewSecurityLog with every dependency: %v", err)
	}
}

func TestEventDetailReadByKind(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		kind   string
		detail sql.NullString
	}{
		"a role change with no role":      {"role-changed", sql.NullString{}},
		"a role change with no such role": {"role-changed", sql.NullString{String: "root", Valid: true}},
		"a detail on a kind with none":    {"exported", sql.NullString{String: "admin", Valid: true}},
		"a provider's event with no name": {"provider-linked", sql.NullString{}},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			u := w.create(t, "wren", account.RoleUser, app.OriginCLI)
			w.clock.set(time.UnixMilli(2))
			// Signed, so that the chain vouches for the row: All, as the
			// export reads the log, then refuses it, as List does, as
			// Pisati never writes one.
			appendSigned(t, w.store, w.logKey, u.ID, w.clock.now(), c.kind, c.detail)
			if events, err := w.log.All(t.Context(), u.ID); err == nil {
				t.Errorf("All = %+v, want an error for the row", events)
			}
			if records := chainRecords(t, w.logs); len(records) != 0 {
				t.Errorf("All recorded %v, want the chain to hold", records)
			}
		})
	}
}

// TestNoProviderEventWithoutAProvider: a site that offers no provider
// records no event of a provider, which would name none: it is a bug, and
// an error that records nothing.
func TestNoProviderEventWithoutAProvider(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	u := w.create(t, "wren", account.RoleUser, app.OriginCLI)
	log, err := app.NewSecurityLog(w.logDeps())
	if err != nil {
		t.Fatal(err)
	}
	if err := log.Record(t.Context(), u.ID, app.Event{Kind: app.EventProviderLinked, Actor: app.ActorAccount}); err == nil {
		t.Error("a site with no provider recorded a provider's event")
	}
	if n := count(t, w.store, `SELECT count(*) FROM security_events WHERE user_id = ? AND kind = 'provider-linked'`,
		u.ID); n != 0 {
		t.Errorf("%d provider events recorded, want none", n)
	}
}
