// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/mailkit"
	"github.com/pisati-platform/pisati/internal/passkeytest"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// addrWorld is a passkey world whose site sends mail, with the account
// addresses' use case.
type addrWorld struct {
	*passkeyWorld
	mailKeys app.MailKeys
	addrs    *app.Addresses
	opLogs   *logBuffer
}

// newAddrWorld returns an address world on a new store, mail on.
func newAddrWorld(t *testing.T) *addrWorld {
	t.Helper()
	w := &addrWorld{passkeyWorld: newPasskeyWorld(t), opLogs: &logBuffer{}}
	var err error
	if w.mailKeys, err = app.LoadMailKeys(t.Context(), w.s, w.keys, rand.Reader); err != nil {
		t.Fatalf("LoadMailKeys: %v", err)
	}
	q, err := app.NewMailQueue(app.MailQueueDeps{On: true, Store: w.s, Clock: w.now, Log: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatalf("NewMailQueue: %v", err)
	}
	if w.addrs, err = app.NewAddresses(app.AddressesDeps{
		MailOn: true, Store: w.s, Sessions: w.sessions, SignIn: w.signIn, Passkeys: w.passkeys, Log: w.log,
		Keyring: w.keys, Keys: w.mailKeys, Mail: q, Clock: w.now, Rand: rand.Reader,
		Logger: slog.New(slog.NewJSONHandler(w.opLogs, nil)),
	}); err != nil {
		t.Fatalf("NewAddresses: %v", err)
	}
	return w
}

// giveAddress stores addr as the confirmed address of user.
func (w *addrWorld) giveAddress(t *testing.T, user auth.UserID, addr string) {
	t.Helper()
	a, err := mailkit.ParseAddress(addr)
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := w.keys.Seal([]byte(a.String()), app.AccountAddressField().Assoc(int64(user)))
	if err != nil {
		t.Fatal(err)
	}
	exec(t, w.s, `INSERT INTO account_addresses (user_id, address, lookup, confirmed_at) VALUES (?, ?, ?, ?)`, user,
		sealed, w.mailKeys.AddressLookup(a), ms(w.now()))
}

// providerOnly makes the active account name with neither an app nor a
// passkey: its change asks for its recent step-up alone.
func (w *addrWorld) providerOnly(t *testing.T, name string, r account.Role) account.Account {
	t.Helper()
	return w.account(t, name, r, account.StateActive)
}

// fresh returns a session of a, stepped up now.
func (w *addrWorld) fresh(t *testing.T, a account.Account) app.Session {
	t.Helper()
	return loaded(t, w.sessions, w.signedIn(t, a), a.Username.String()+"'s session")
}

// typed returns value as the typed second factor.
func typed(value string) *app.TypedCurrent {
	return &app.TypedCurrent{Value: value}
}

// change asks to change s's address to addr with cur.
func (w *addrWorld) change(t *testing.T, s app.Session, addr string, cur app.Current) (app.AddressAnswer, error) {
	t.Helper()
	return w.addrs.Change(t.Context(), s, app.ChangeForm{Address: addr, Current: cur}, app.DeviceCookie{})
}

// mustChange is change, failing the test on an error.
func (w *addrWorld) mustChange(t *testing.T, s app.Session, addr string, cur app.Current) app.AddressAnswer {
	t.Helper()
	ans, err := w.change(t, s, addr, cur)
	if err != nil {
		t.Fatalf("Change(%s): %v", addr, err)
	}
	return ans
}

// outboxRows returns each row of the outbox as kind:user:change, in order.
func (w *addrWorld) outboxRows(t *testing.T) []string {
	t.Helper()
	return w.stringsOf(t, `SELECT kind || ':' || coalesce(user_id, 0) || ':' || coalesce(change_id, 0) FROM mail_outbox ORDER BY id`)
}

// kinds returns the kinds of the outbox's rows, in order.
func (w *addrWorld) kinds(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, r := range w.outboxRows(t) {
		k, _, _ := strings.Cut(r, ":")
		out = append(out, k)
	}
	return out
}

// clearOutbox empties the outbox.
func (w *addrWorld) clearOutbox(t *testing.T) {
	t.Helper()
	exec(t, w.s, `DELETE FROM mail_outbox`)
}

// stringsOf returns the one string column query gives, row by row.
func (w *addrWorld) stringsOf(t *testing.T, query string) []string {
	t.Helper()
	rows, err := w.s.DB().QueryContext(t.Context(), query)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(errors.Join(err, rows.Close()))
		}
		out = append(out, s)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		t.Fatal(err)
	}
	return out
}

// count returns the one integer query gives.
func (w *addrWorld) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := w.s.DB().QueryRowContext(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

// pendingID returns the ID of user's pending change.
func (w *addrWorld) pendingID(t *testing.T, user auth.UserID) int64 {
	t.Helper()
	return int64(w.count(t, `SELECT id FROM address_changes WHERE user_id = ? AND confirmed_at IS NULL`, user))
}

// newLinkToken returns a new token, as a link carries it, and its hash.
func newLinkToken(t *testing.T) (string, []byte) {
	t.Helper()
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	s := base64.RawURLEncoding.EncodeToString(b)
	tok, ok := auth.ParseToken(s)
	if !ok {
		t.Fatalf("%q is no token", s)
	}
	d := tok.Digest()
	return s, d[:]
}

// confirmLink gives the change id a confirmation link, as the dispatcher
// does when it sends its message, and returns its token.
func (w *addrWorld) confirmLink(t *testing.T, id int64) string {
	t.Helper()
	s, d := newLinkToken(t)
	exec(t, w.s, `UPDATE address_changes SET confirm_token = ? WHERE id = ?`, d, id)
	return s
}

// reportLink gives the change id a report link, and returns its token.
func (w *addrWorld) reportLink(t *testing.T, id int64) string {
	t.Helper()
	s, d := newLinkToken(t)
	exec(t, w.s, `UPDATE address_changes SET report_token = ? WHERE id = ?`, d, id)
	return s
}

// shown returns the email page of s.
func (w *addrWorld) shown(t *testing.T, s app.Session) app.AddressView {
	t.Helper()
	v, err := w.addrs.Show(t.Context(), s)
	if err != nil {
		t.Fatalf("Show: %v", err)
	}
	return v
}

// confirm confirms the pending change of user by its link, failing the
// test unless it does.
func (w *addrWorld) confirm(t *testing.T, user auth.UserID) {
	t.Helper()
	if _, ok, err := w.addrs.Confirm(t.Context(), w.confirmLink(t, w.pendingID(t, user))); err != nil || !ok {
		t.Fatalf("Confirm: %t, %v", ok, err)
	}
}

func isSent(a app.AddressAnswer) bool {
	_, ok := a.(*app.AddressSent)
	return ok
}

// TestChangeNeedsStepUpAndFactor: a change needs a recent sign-in, then
// the second factor at the change itself, never the password: a code of
// the app or a recovery code, which is spent and records no event of its
// own; a passkey of the account's for one with passkeys and no app; and
// nothing more for an account that signs in through its provider alone.
func TestChangeNeedsStepUpAndFactor(t *testing.T) {
	t.Parallel()
	w := newAddrWorld(t)
	alice, key, codes := w.alice(t)
	value := w.signedIn(t, alice)
	w.clock.set(w.now().Add(auth.StepUpWindow))
	stale := loaded(t, w.sessions, value, "alice's old session")
	if _, err := w.change(t, stale, "alice@example.org", typed(codeAt(t, key, w.now()).Reveal())); !errors.As(err, new(*app.StepUpRequiredError)) {
		t.Errorf("a change by a session that has not stepped up: %v, want *app.StepUpRequiredError", err)
	}
	s := w.fresh(t, alice)
	if _, err := w.change(t, s, "not an address", typed(codeAt(t, key, w.now()).Reveal())); err == nil {
		t.Error("a change to no address was taken")
	} else {
		wantInvalid(t, err, app.FieldEmail, app.Malformed)
	}
	_, err := w.change(t, s, "alice@example.org", typed(codeAt(t, key, w.now().Add(time.Hour)).Reveal()))
	wantInvalid(t, err, app.FieldCurrentCode, app.Wrong)
	_, err = w.change(t, s, "alice@example.org", typed(alicePhrase))
	wantInvalid(t, err, app.FieldCurrentCode, app.Wrong)
	if got := w.kinds(t); len(got) != 0 {
		t.Fatalf("a refused change queued %q", got)
	}
	if !isSent(w.mustChange(t, s, "alice@example.org", typed(codeAt(t, key, w.now()).Reveal()))) {
		t.Error("the app's code did not change the address")
	}
	if !isSent(w.mustChange(t, s, "alice2@example.org", typed(codes[0].Reveal()))) {
		t.Error("a recovery code did not change the address")
	}
	_, err = w.change(t, s, "alice3@example.org", typed(codes[0].Reveal()))
	wantInvalid(t, err, app.FieldCurrentCode, app.Wrong)
	if got := w.eventsOf(t, alice.ID); slices.Contains(got, "recovery-code-used") {
		t.Errorf("a recovery code spent at an address change recorded %q", got)
	}
	if got := w.verifier.calls.Load() + w.verifier.hashes.Load(); got != 0 {
		t.Errorf("a change hashed %d passwords, want none", got)
	}

	cora := w.passkeyOnly(t, "cora")
	cs := loaded(t, w.sessions, renewWith(t, w.sessions, cora.ID, auth.MethodPasskey, firefoxOnMac).Value, "cora's session")
	passkey := func(authn *passkeytest.Authenticator) *app.PasskeyCurrent {
		t.Helper()
		opts, c, err := w.passkeys.StepUpOptions(t.Context(), cs, auth.Token{})
		resp, err := authn.Get(options(t, opts, err), nil, passkeytest.Answer{})
		if err != nil {
			t.Fatal(err)
		}
		return &app.PasskeyCurrent{Flow: token(t, c.Value), Response: string(resp)}
	}
	if !isSent(w.mustChange(t, cs, "cora@example.org", passkey(w.authn))) {
		t.Error("cora's passkey did not change her address")
	}
	stranger := passkeytest.New(httpsBase, rand.Reader)
	otto := w.account(t, "otto", account.RoleUser, account.StateActive)
	if _, err := w.passkeys.GivePasskey(t.Context(), otto.ID, stranger, "Laptop"); err != nil {
		t.Fatal(err)
	}
	opts, c, err := w.passkeys.StepUpOptions(t.Context(), cs, auth.Token{})
	options(t, opts, err)
	foreign, err := stranger.Get(opts, stranger.Passkeys()[0].ID, passkeytest.Answer{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = w.change(t, cs, "cora2@example.org", &app.PasskeyCurrent{Flow: token(t, c.Value), Response: string(foreign)})
	wantInvalid(t, err, app.FieldPasskey, app.Wrong)
	if _, err := w.change(t, cs, "cora2@example.org", typed("123456")); !isForbidden(err) {
		t.Errorf("a code typed for a passkey account: %v, want *app.ForbiddenError", err)
	}

	olaf := w.providerOnly(t, "olaf", account.RoleUser)
	if !isSent(w.mustChange(t, w.fresh(t, olaf), "olaf@example.org", nil)) {
		t.Error("a provider-only account's fresh session did not change its address")
	}
}

// TestFactorAskOf: an app asks for a code, else a passkey for one, else
// nothing more.
func TestFactorAskOf(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		m    account.Methods
		want app.FactorAsk
	}{
		{account.Methods{Password: true, TOTP: true, Passkeys: 1}, app.FactorCode},
		{account.Methods{TOTP: true, Providers: 1}, app.FactorCode},
		{account.Methods{Password: true, Passkeys: 2}, app.FactorPasskey},
		{account.Methods{Providers: 1}, app.FactorProvider},
	} {
		if got := app.FactorAskOf(account.Account{Methods: tc.m}); got != tc.want {
			t.Errorf("FactorAskOf(%+v) = %d, want %d", tc.m, got, tc.want)
		}
	}
}

// windowRows returns each mail window as purpose:count, in order.
func (w *addrWorld) windowRows(t *testing.T) []string {
	t.Helper()
	return w.stringsOf(t, `SELECT purpose || ':' || count || ':' || last_at FROM mail_windows ORDER BY purpose`)
}

// TestChangeDoesAlikeWork: an address no account holds, the account's own
// and another account's each write the account's change window and the
// address's taken window, and get an answer the page shows alike. An
// address no account holds and another account's both wait as the
// account's pending address, and both tell the old address; the first
// gets its confirmation, the second tells its holder instead. The
// account's own changes nothing.
func TestChangeDoesAlikeWork(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, addr string
		want       []string
	}{
		{"free", "new@example.org", []string{"address-confirm", "address-changing"}},
		{"own", "Pia@Example.org", nil},
		{"another's", "olga@example.org", []string{"address-changing", "address-taken"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			w := newAddrWorld(t)
			pia := w.providerOnly(t, "pia", account.RoleUser)
			olga := w.providerOnly(t, "olga", account.RoleUser)
			w.giveAddress(t, pia.ID, "pia@example.org")
			w.giveAddress(t, olga.ID, "olga@example.org")
			ans := w.mustChange(t, w.fresh(t, pia), tc.addr, nil)
			switch ans.(type) {
			case *app.AddressSent, *app.AddressUnchanged:
			case *app.AddressTooMany:
				t.Errorf("answer %T, want one the page shows as sent", ans)
			}
			if got := w.kinds(t); !slices.Equal(got, tc.want) {
				t.Errorf("outbox %q, want %q", got, tc.want)
			}
			now := ms(w.now())
			taken := 0
			if tc.name == "another's" {
				taken = 1
			}
			want := []string{
				"change:1:" + itoa(now),
				"taken:" + itoa(int64(taken)) + ":" + itoa(now),
			}
			if got := w.windowRows(t); !slices.Equal(got, want) {
				t.Errorf("windows %q, want %q", got, want)
			}
			if tc.name == "another's" {
				if rows := w.outboxRows(t); len(rows) != 2 || !strings.HasPrefix(rows[1], "address-taken:"+itoa(int64(olga.ID))+":") {
					t.Errorf("the taken notice %q, want it to go to olga", rows)
				}
			}
			wantPending := tc.addr
			if tc.name == "own" {
				wantPending = ""
			}
			if v := w.shown(t, w.fresh(t, pia)); v.Pending != wantPending || v.Current != "pia@example.org" {
				t.Errorf("the page shows %+v, want pia@example.org with %q pending", v, wantPending)
			}
		})
	}
}

// TestTakenAddressNeverConfirms: the pending change to an address another
// account holds has no confirmation link, so it never confirms; the old
// address's report link cancels it as it cancels any pending change.
func TestTakenAddressNeverConfirms(t *testing.T) {
	t.Parallel()
	w := newAddrWorld(t)
	pia := w.providerOnly(t, "pia", account.RoleUser)
	olga := w.providerOnly(t, "olga", account.RoleUser)
	w.giveAddress(t, pia.ID, "pia@example.org")
	w.giveAddress(t, olga.ID, "olga@example.org")
	w.mustChange(t, w.fresh(t, pia), "olga@example.org", nil)
	id := w.pendingID(t, pia.ID)
	if n := w.count(t, `SELECT count(*) FROM mail_outbox WHERE kind = 'address-confirm'`); n != 0 {
		t.Errorf("%d confirmations queued for another account's address, want none", n)
	}
	if n := w.count(t, `SELECT count(*) FROM address_changes WHERE id = ? AND confirm_token IS NULL`, id); n != 1 {
		t.Error("the pending change to another account's address has a confirmation link")
	}
	if ok, err := w.addrs.Report(t.Context(), w.reportLink(t, id)); err != nil || !ok {
		t.Fatalf("Report = %t, %v", ok, err)
	}
	if v := w.shown(t, w.fresh(t, pia)); v.Current != "pia@example.org" || v.Pending != "" {
		t.Errorf("after the report the page shows %+v, want pia@example.org alone", v)
	}
	if v := w.shown(t, w.fresh(t, olga)); v.Current != "olga@example.org" {
		t.Errorf("olga's page shows %+v, want her address kept", v)
	}
}

// TestReportLeavesNoAddressWhenOldTaken: a report of a confirmed change
// whose old address another account has added since gives the reporter
// no address: the new one is disowned, and the old one is not theirs.
func TestReportLeavesNoAddressWhenOldTaken(t *testing.T) {
	t.Parallel()
	w := newAddrWorld(t)
	rita := w.providerOnly(t, "rita", account.RoleUser)
	olga := w.providerOnly(t, "olga", account.RoleUser)
	w.giveAddress(t, rita.ID, "old@example.org")
	w.mustChange(t, w.fresh(t, rita), "new@example.org", nil)
	report := w.reportLink(t, w.pendingID(t, rita.ID))
	w.confirm(t, rita.ID)
	w.giveAddress(t, olga.ID, "old@example.org")
	if ok, err := w.addrs.Report(t.Context(), report); err != nil || !ok {
		t.Fatalf("Report = %t, %v", ok, err)
	}
	if v := w.shown(t, w.fresh(t, rita)); v.Current != "" || v.Pending != "" {
		t.Errorf("rita's page after the report shows %+v, want no address", v)
	}
	if v := w.shown(t, w.fresh(t, olga)); v.Current != "old@example.org" {
		t.Errorf("olga's page shows %+v, want old@example.org kept", v)
	}
}

// TestTakenNoticeOncePerDay: the holder of an address hears once a day at
// most that another account tried to add it.
func TestTakenNoticeOncePerDay(t *testing.T) {
	t.Parallel()
	w := newAddrWorld(t)
	pia := w.providerOnly(t, "pia", account.RoleUser)
	olga := w.providerOnly(t, "olga", account.RoleUser)
	w.giveAddress(t, olga.ID, "olga@example.org")
	for range 3 {
		if !isSent(w.mustChange(t, w.fresh(t, pia), "olga@example.org", nil)) {
			t.Fatal("a taken address was not answered as sent")
		}
	}
	if got := w.kinds(t); !slices.Equal(got, []string{"address-taken"}) {
		t.Errorf("three tries in a day queued %q, want one address-taken", got)
	}
	w.clock.set(w.now().Add(24 * time.Hour))
	w.mustChange(t, w.fresh(t, pia), "olga@example.org", nil)
	if got := w.kinds(t); len(got) != 2 {
		t.Errorf("a try a day later queued %q, want a second address-taken", got)
	}
}

// TestFiveConfirmationsADay: an account asks for five confirmation links
// a day; the sixth changes nothing and says so; a day after the first,
// it may again.
func TestFiveConfirmationsADay(t *testing.T) {
	t.Parallel()
	w := newAddrWorld(t)
	pia := w.providerOnly(t, "pia", account.RoleUser)
	for i := range 5 {
		if !isSent(w.mustChange(t, w.fresh(t, pia), "pia"+itoa(int64(i))+"@example.org", nil)) {
			t.Fatalf("request %d was not sent", i+1)
		}
	}
	before := w.pendingID(t, pia.ID)
	if ans := w.mustChange(t, w.fresh(t, pia), "pia9@example.org", nil); !isTooMany(ans) {
		t.Errorf("the sixth request: %T, want *app.AddressTooMany", ans)
	}
	if got := w.pendingID(t, pia.ID); got != before {
		t.Error("the sixth request changed the pending change")
	}
	if got := w.count(t, `SELECT count(*) FROM mail_outbox WHERE kind = 'address-confirm'`); got != 1 {
		t.Errorf("%d confirmations wait, want the newest alone", got)
	}
	w.clock.set(w.now().Add(24 * time.Hour))
	if !isSent(w.mustChange(t, w.fresh(t, pia), "pia9@example.org", nil)) {
		t.Error("a request a day later was not sent")
	}
}

func isTooMany(a app.AddressAnswer) bool {
	_, ok := a.(*app.AddressTooMany)
	return ok
}

// TestConfirmByLink: the link's page reads the change and changes
// nothing; its button confirms it once; a link past its 24 hours, by a
// millisecond, works no more.
func TestConfirmByLink(t *testing.T) {
	t.Parallel()
	w := newAddrWorld(t)
	pia := w.providerOnly(t, "pia", account.RoleUser)
	s := w.fresh(t, pia)
	w.mustChange(t, s, "Pia@Example.org", nil)
	if v := w.shown(t, s); v.Pending != "Pia@example.org" || v.Current != "" {
		t.Errorf("the page shows %+v, want the pending address alone", v)
	}
	tok := w.confirmLink(t, w.pendingID(t, pia.ID))
	for range 2 {
		if v, ok, err := w.addrs.CheckConfirm(t.Context(), tok); err != nil || !ok || v.Address != "Pia@example.org" {
			t.Fatalf("CheckConfirm = %+v, %t, %v", v, ok, err)
		}
	}
	if v := w.shown(t, s); v.Current != "" {
		t.Errorf("a GET of the link set the address: %+v", v)
	}
	if v, ok, err := w.addrs.Confirm(t.Context(), tok); err != nil || !ok || v.Address != "Pia@example.org" {
		t.Fatalf("Confirm = %+v, %t, %v", v, ok, err)
	}
	if v := w.shown(t, s); v.Current != "Pia@example.org" || v.Pending != "" || !v.Confirmed.Equal(w.now().Truncate(time.Millisecond)) {
		t.Errorf("after the confirmation the page shows %+v", v)
	}
	if _, ok, err := w.addrs.Confirm(t.Context(), tok); err != nil || ok {
		t.Errorf("a second Confirm = %t, %v; want the link gone", ok, err)
	}

	w.mustChange(t, s, "late@example.org", nil)
	late := w.confirmLink(t, w.pendingID(t, pia.ID))
	w.clock.set(w.now().Add(app.AddressLinkLife - time.Millisecond))
	if _, ok, err := w.addrs.CheckConfirm(t.Context(), late); err != nil || !ok {
		t.Errorf("a link a millisecond before its end: %t, %v; want it working", ok, err)
	}
	w.clock.set(w.now().Add(2 * time.Millisecond))
	if _, ok, err := w.addrs.CheckConfirm(t.Context(), late); err != nil || ok {
		t.Errorf("CheckConfirm at 24 h + 1 ms: %t, %v; want the link gone", ok, err)
	}
	if _, ok, err := w.addrs.Confirm(t.Context(), late); err != nil || ok {
		t.Errorf("Confirm at 24 h + 1 ms: %t, %v; want the link gone", ok, err)
	}
	for _, bad := range []string{"", "nonsense", strings.Repeat("A", 43)} {
		if _, ok, err := w.addrs.CheckConfirm(t.Context(), bad); err != nil || ok {
			t.Errorf("CheckConfirm(%q) = %t, %v", bad, ok, err)
		}
	}
}

// TestConfirmRechecksUniqueness: an address another account confirmed
// between the request and its confirmation is not confirmed, and nothing
// changes.
func TestConfirmRechecksUniqueness(t *testing.T) {
	t.Parallel()
	w := newAddrWorld(t)
	pia := w.providerOnly(t, "pia", account.RoleUser)
	olga := w.providerOnly(t, "olga", account.RoleUser)
	w.mustChange(t, w.fresh(t, pia), "both@example.org", nil)
	tok := w.confirmLink(t, w.pendingID(t, pia.ID))
	w.giveAddress(t, olga.ID, "both@example.org")
	if _, ok, err := w.addrs.Confirm(t.Context(), tok); err != nil || ok {
		t.Errorf("Confirm of an address taken since: %t, %v; want the link gone", ok, err)
	}
	if n := w.count(t, `SELECT count(*) FROM account_addresses WHERE user_id = ?`, pia.ID); n != 0 {
		t.Error("pia got the address olga holds")
	}
	if n := w.count(t, `SELECT count(*) FROM address_changes WHERE user_id = ? AND confirmed_at IS NULL`, pia.ID); n != 1 {
		t.Error("the change stopped waiting")
	}
}

// TestReportCancelsOrRestores: the report link cancels a change that
// waits, and undoes one confirmed within its 7 days; after 7 days it no
// longer works. A report signs the account out everywhere, forgets its
// browsers, records itself, and mails each active admin with an address
// but the reporter.
func TestReportCancelsOrRestores(t *testing.T) {
	t.Parallel()
	setUp := func(t *testing.T) (*addrWorld, account.Account, app.Session) {
		t.Helper()
		w := newAddrWorld(t)
		rita := w.providerOnly(t, "rita", account.RoleAdmin)
		w.giveAddress(t, rita.ID, "old@example.org")
		return w, rita, w.fresh(t, rita)
	}
	address := func(t *testing.T, w *addrWorld, s app.Session) string {
		t.Helper()
		return w.shown(t, s).Current
	}

	t.Run("pending", func(t *testing.T) {
		t.Parallel()
		w, rita, s := setUp(t)
		w.mustChange(t, s, "new@example.org", nil)
		id := w.pendingID(t, rita.ID)
		confirm := w.confirmLink(t, id)
		report := w.reportLink(t, id)
		olga := w.providerOnly(t, "olga", account.RoleAdmin)
		w.giveAddress(t, olga.ID, "olga@example.org")
		dora := w.account(t, "dora", account.RoleAdmin, account.StateDisabled)
		w.giveAddress(t, dora.ID, "dora@example.org")
		w.providerOnly(t, "abe", account.RoleAdmin)
		exec(t, w.s, `INSERT INTO device_cookies (token_hash, user_id, created_at, expires_at) VALUES (?, ?, 1, ?)`,
			make([]byte, 32), rita.ID, ms(w.now().Add(time.Hour)))
		w.clearOutbox(t)
		if ok, err := w.addrs.CheckReport(t.Context(), report); err != nil || !ok {
			t.Fatalf("CheckReport = %t, %v", ok, err)
		}
		if ok, err := w.addrs.Report(t.Context(), report); err != nil || !ok {
			t.Fatalf("Report = %t, %v", ok, err)
		}
		s2 := w.fresh(t, rita)
		if v := w.shown(t, s2); v.Current != "old@example.org" || v.Pending != "" {
			t.Errorf("after the report the page shows %+v, want the old address alone", v)
		}
		if _, ok, err := w.addrs.CheckConfirm(t.Context(), confirm); err != nil || ok {
			t.Errorf("the cancelled change's confirmation link: %t, %v; want it gone", ok, err)
		}
		if ok, err := w.addrs.Report(t.Context(), report); err != nil || ok {
			t.Errorf("the report link a second time: %t, %v; want it gone", ok, err)
		}
		if n := w.count(t, `SELECT count(*) FROM sessions WHERE user_id = ?`, rita.ID); n != 1 {
			t.Errorf("%d sessions of rita's, want only the one made after the report", n)
		}
		if n := w.count(t, `SELECT count(*) FROM device_cookies WHERE user_id = ?`, rita.ID); n != 0 {
			t.Errorf("%d browsers of rita's remembered, want none", n)
		}
		if got := w.outboxRows(t); !slices.Equal(got, []string{"address-reported:" + itoa(int64(olga.ID)) + ":" + itoa(id)}) {
			t.Errorf("outbox %q, want one address-reported to olga alone", got)
		}
		// The queue holds back a disabled account's service mail too: the
		// query names the active admins alone, so no row is ever offered.
		admins, err := storedb.New(w.s.DB()).PrivilegedWithAddress(t.Context(), int64(rita.ID))
		if err != nil || !slices.Equal(admins, []int64{int64(olga.ID)}) {
			t.Errorf("PrivilegedWithAddress = %v, %v; want olga alone", admins, err)
		}
		if got := w.eventsOf(t, rita.ID); !slices.Contains(got, "address-reported") {
			t.Errorf("events %q, want address-reported", got)
		}
		if !strings.Contains(w.opLogs.String(), `"msg":"an email change was reported","account":"`+rita.PublicID.String()+`"`) {
			t.Errorf("the operator's log: %s", w.opLogs)
		}
	})

	t.Run("confirmed 6 days ago", func(t *testing.T) {
		t.Parallel()
		w, rita, s := setUp(t)
		w.mustChange(t, s, "new@example.org", nil)
		id := w.pendingID(t, rita.ID)
		report := w.reportLink(t, id)
		w.confirm(t, rita.ID)
		if got := address(t, w, s); got != "new@example.org" {
			t.Fatalf("after the confirmation: %q", got)
		}
		w.clock.set(w.now().Add(6 * 24 * time.Hour))
		if ok, err := w.addrs.Report(t.Context(), report); err != nil || !ok {
			t.Fatalf("Report = %t, %v", ok, err)
		}
		if got := address(t, w, w.fresh(t, rita)); got != "old@example.org" {
			t.Errorf("after the report: %q, want the old address back", got)
		}
	})

	t.Run("confirmed 8 days ago", func(t *testing.T) {
		t.Parallel()
		w, rita, s := setUp(t)
		w.mustChange(t, s, "new@example.org", nil)
		report := w.reportLink(t, w.pendingID(t, rita.ID))
		w.confirm(t, rita.ID)
		w.clock.set(w.now().Add(8 * 24 * time.Hour))
		after := w.fresh(t, rita)
		sessions := w.count(t, `SELECT count(*) FROM sessions WHERE user_id = ?`, rita.ID)
		if ok, err := w.addrs.CheckReport(t.Context(), report); err != nil || ok {
			t.Errorf("CheckReport after 8 days = %t, %v; want the link gone", ok, err)
		}
		if ok, err := w.addrs.Report(t.Context(), report); err != nil || ok {
			t.Errorf("Report after 8 days = %t, %v; want the link gone", ok, err)
		}
		if n := w.count(t, `SELECT count(*) FROM sessions WHERE user_id = ?`, rita.ID); n != sessions {
			t.Errorf("%d sessions after a dead report, want the %d before kept", n, sessions)
		}
		if got := address(t, w, after); got != "new@example.org" {
			t.Errorf("after a dead report: %q, want the new address kept", got)
		}
	})
}

// TestReportCancelsLaterPending: once a change from A to X is confirmed,
// a later request from X to Y waits; a report of the first change from A
// restores A and cancels the later request too, whose link then no longer
// works, and A stays.
func TestReportCancelsLaterPending(t *testing.T) {
	t.Parallel()
	w := newAddrWorld(t)
	pia := w.providerOnly(t, "pia", account.RoleUser)
	w.giveAddress(t, pia.ID, "a@example.org")
	w.mustChange(t, w.fresh(t, pia), "x@example.org", nil)
	report := w.reportLink(t, w.pendingID(t, pia.ID))
	w.confirm(t, pia.ID)
	w.mustChange(t, w.fresh(t, pia), "y@example.org", nil)
	later := w.confirmLink(t, w.pendingID(t, pia.ID))
	if ok, err := w.addrs.Report(t.Context(), report); err != nil || !ok {
		t.Fatalf("Report = %t, %v", ok, err)
	}
	if _, ok, err := w.addrs.CheckConfirm(t.Context(), later); err != nil || ok {
		t.Errorf("CheckConfirm of the later request after the report: %t, %v; want the link gone", ok, err)
	}
	if _, ok, err := w.addrs.Confirm(t.Context(), later); err != nil || ok {
		t.Errorf("Confirm of the later request after the report: %t, %v; want the link gone", ok, err)
	}
	if v := w.shown(t, w.fresh(t, pia)); v.Current != "a@example.org" || v.Pending != "" {
		t.Errorf("after the report the page shows %+v, want a@example.org alone", v)
	}
}

// TestReportEndsLaterChanges: after a change from A to X and one from X
// to Y, both confirmed, a report of the first from A restores A, and the
// second's report link, which went to X, no longer works: it can't bring
// X back. A report of the later change first leaves the earlier one's
// link working, which then restores A.
func TestReportEndsLaterChanges(t *testing.T) {
	t.Parallel()
	setUp := func(t *testing.T) (*addrWorld, account.Account, string, string) {
		t.Helper()
		w := newAddrWorld(t)
		pia := w.providerOnly(t, "pia", account.RoleUser)
		w.giveAddress(t, pia.ID, "a@example.org")
		w.mustChange(t, w.fresh(t, pia), "x@example.org", nil)
		first := w.reportLink(t, w.pendingID(t, pia.ID))
		w.confirm(t, pia.ID)
		w.mustChange(t, w.fresh(t, pia), "y@example.org", nil)
		second := w.reportLink(t, w.pendingID(t, pia.ID))
		w.confirm(t, pia.ID)
		return w, pia, first, second
	}

	t.Run("the first reported first", func(t *testing.T) {
		t.Parallel()
		w, pia, first, second := setUp(t)
		if ok, err := w.addrs.Report(t.Context(), first); err != nil || !ok {
			t.Fatalf("Report of A to X = %t, %v", ok, err)
		}
		if got := w.shown(t, w.fresh(t, pia)).Current; got != "a@example.org" {
			t.Fatalf("after the first report: %q, want a@example.org", got)
		}
		if ok, err := w.addrs.CheckReport(t.Context(), second); err != nil || ok {
			t.Errorf("CheckReport of X to Y after the report = %t, %v; want the link gone", ok, err)
		}
		if ok, err := w.addrs.Report(t.Context(), second); err != nil || ok {
			t.Errorf("Report of X to Y after the report = %t, %v; want the link gone", ok, err)
		}
		if got := w.shown(t, w.fresh(t, pia)).Current; got != "a@example.org" {
			t.Errorf("after the second link: %q, want a@example.org kept", got)
		}
	})

	t.Run("the later reported first", func(t *testing.T) {
		t.Parallel()
		w, pia, first, second := setUp(t)
		if ok, err := w.addrs.Report(t.Context(), second); err != nil || !ok {
			t.Fatalf("Report of X to Y = %t, %v", ok, err)
		}
		if got := w.shown(t, w.fresh(t, pia)).Current; got != "x@example.org" {
			t.Fatalf("after the later report: %q, want x@example.org", got)
		}
		if ok, err := w.addrs.Report(t.Context(), first); err != nil || !ok {
			t.Fatalf("Report of A to X after the later one = %t, %v; want it working", ok, err)
		}
		if got := w.shown(t, w.fresh(t, pia)).Current; got != "a@example.org" {
			t.Errorf("after both reports: %q, want a@example.org", got)
		}
	})
}

// memberOf makes member a member subscriber of a public blog of owner's,
// as on a members-only site.
func memberOf(t *testing.T, s *store.Store, owner, member auth.UserID) {
	t.Helper()
	var blog int64
	if err := s.DB().QueryRowContext(t.Context(), `INSERT INTO blogs (public_id, user_id, name, title, description,
		visibility, maths, signature, renderer_version, renderer_fingerprint, rendered_role, render_stamp, created_at,
		mail_on) VALUES (?, ?, ?, 'Notes', '', 'public', 0, '', 0, '', 'user', 'old', 1, 1) RETURNING id`,
		newPublicID(t).String(), owner, "notes-"+newPublicID(t).String()[:8]).Scan(&blog); err != nil {
		t.Fatal(err)
	}
	exec(t, s, `INSERT INTO subscribers (public_id, blog_id, user_id, nonce, created_at, confirmed_at)
		VALUES (?, ?, ?, randomblob(16), 1, 1)`, newPublicID(t).String(), blog, member)
}

// memberSubscriptions returns how many blogs member subscribes to.
func memberSubscriptions(t *testing.T, s *store.Store, member auth.UserID) int {
	t.Helper()
	return count(t, s, `SELECT count(*) FROM subscribers WHERE user_id = ?`, member)
}

// TestAddressGoneEndsMemberSubscriptions: a member's subscriptions end
// when the member removes their address, and when a report leaves the
// account with none; a report that gives the old address back keeps them,
// and another member's are kept throughout.
func TestAddressGoneEndsMemberSubscriptions(t *testing.T) {
	t.Parallel()
	setUp := func(t *testing.T) (*addrWorld, account.Account, account.Account) {
		t.Helper()
		w := newAddrWorld(t)
		owner := w.providerOnly(t, "olga", account.RoleUser)
		pia := w.providerOnly(t, "pia", account.RoleUser)
		memberOf(t, w.s, owner.ID, pia.ID)
		memberOf(t, w.s, owner.ID, owner.ID)
		return w, owner, pia
	}

	t.Run("removed", func(t *testing.T) {
		t.Parallel()
		w, owner, pia := setUp(t)
		w.giveAddress(t, pia.ID, "a@example.org")
		if err := w.addrs.Remove(t.Context(), w.fresh(t, pia), nil, app.DeviceCookie{}); err != nil {
			t.Fatalf("Remove: %v", err)
		}
		if n := memberSubscriptions(t, w.s, pia.ID); n != 0 {
			t.Errorf("%d subscriptions of pia's after the removal, want none", n)
		}
		if n := memberSubscriptions(t, w.s, owner.ID); n != 1 {
			t.Errorf("%d subscriptions of olga's, want hers kept", n)
		}
	})

	t.Run("reported away", func(t *testing.T) {
		t.Parallel()
		w, owner, pia := setUp(t)
		w.mustChange(t, w.fresh(t, pia), "x@example.org", nil)
		report := w.reportLink(t, w.pendingID(t, pia.ID))
		w.confirm(t, pia.ID)
		if ok, err := w.addrs.Report(t.Context(), report); err != nil || !ok {
			t.Fatalf("Report = %t, %v", ok, err)
		}
		if n := memberSubscriptions(t, w.s, pia.ID); n != 0 {
			t.Errorf("%d subscriptions of pia's after a report left no address, want none", n)
		}
		if n := memberSubscriptions(t, w.s, owner.ID); n != 1 {
			t.Errorf("%d subscriptions of olga's, want hers kept", n)
		}
	})

	t.Run("reported back", func(t *testing.T) {
		t.Parallel()
		w, _, pia := setUp(t)
		w.giveAddress(t, pia.ID, "a@example.org")
		w.mustChange(t, w.fresh(t, pia), "x@example.org", nil)
		report := w.reportLink(t, w.pendingID(t, pia.ID))
		w.confirm(t, pia.ID)
		if ok, err := w.addrs.Report(t.Context(), report); err != nil || !ok {
			t.Fatalf("Report = %t, %v", ok, err)
		}
		if n := memberSubscriptions(t, w.s, pia.ID); n != 1 {
			t.Errorf("%d subscriptions of pia's after a report gave her address back, want hers kept", n)
		}
	})
}

// TestRemoveCancelsPending: removing the address cancels a request that
// waits, a taken address's included, whose link then no longer works.
func TestRemoveCancelsPending(t *testing.T) {
	t.Parallel()
	w := newAddrWorld(t)
	pia := w.providerOnly(t, "pia", account.RoleUser)
	olga := w.providerOnly(t, "olga", account.RoleUser)
	w.giveAddress(t, pia.ID, "a@example.org")
	w.giveAddress(t, olga.ID, "olga@example.org")
	for _, addr := range []string{"x@example.org", "olga@example.org"} {
		w.mustChange(t, w.fresh(t, pia), addr, nil)
		link := w.confirmLink(t, w.pendingID(t, pia.ID))
		if err := w.addrs.Remove(t.Context(), w.fresh(t, pia), nil, app.DeviceCookie{}); err != nil {
			t.Fatalf("Remove: %v", err)
		}
		if n := w.count(t, `SELECT count(*) FROM address_changes WHERE user_id = ? AND confirmed_at IS NULL`, pia.ID); n != 0 {
			t.Errorf("%s: %d changes still wait after the removal", addr, n)
		}
		if _, ok, err := w.addrs.Confirm(t.Context(), link); err != nil || ok {
			t.Errorf("%s: Confirm after the removal: %t, %v; want the link gone", addr, ok, err)
		}
		w.giveAddress(t, pia.ID, "a@example.org")
	}
}

// TestConfirmNeedsTheSameOldAddress: a change confirms only while the
// account's address is still the one the change was asked from: none for
// an add.
func TestConfirmNeedsTheSameOldAddress(t *testing.T) {
	t.Parallel()
	w := newAddrWorld(t)
	pia := w.providerOnly(t, "pia", account.RoleUser)
	w.giveAddress(t, pia.ID, "a@example.org")
	w.mustChange(t, w.fresh(t, pia), "x@example.org", nil)
	moved := w.confirmLink(t, w.pendingID(t, pia.ID))
	exec(t, w.s, `DELETE FROM account_addresses WHERE user_id = ?`, pia.ID)
	w.giveAddress(t, pia.ID, "b@example.org")
	if _, ok, err := w.addrs.CheckConfirm(t.Context(), moved); err != nil || ok {
		t.Errorf("CheckConfirm from an address no longer the account's: %t, %v; want the link gone", ok, err)
	}
	if _, ok, err := w.addrs.Confirm(t.Context(), moved); err != nil || ok {
		t.Errorf("Confirm from an address no longer the account's: %t, %v; want the link gone", ok, err)
	}

	olaf := w.providerOnly(t, "olaf", account.RoleUser)
	w.mustChange(t, w.fresh(t, olaf), "o@example.org", nil)
	added := w.confirmLink(t, w.pendingID(t, olaf.ID))
	w.giveAddress(t, olaf.ID, "p@example.org")
	if _, ok, err := w.addrs.Confirm(t.Context(), added); err != nil || ok {
		t.Errorf("Confirm of an add once the account has an address: %t, %v; want the link gone", ok, err)
	}
	if v := w.shown(t, w.fresh(t, olaf)); v.Current != "p@example.org" {
		t.Errorf("olaf's page shows %+v, want p@example.org kept", v)
	}
}

// TestRemoveNotifiesRemovedAddress: removing the address needs the
// factor, tells the removed address with a report link, and its report
// gives it back.
func TestRemoveNotifiesRemovedAddress(t *testing.T) {
	t.Parallel()
	w := newAddrWorld(t)
	alice, key, _ := w.alice(t)
	w.giveAddress(t, alice.ID, "alice@example.org")
	s := w.fresh(t, alice)
	err := w.addrs.Remove(t.Context(), s, typed(codeAt(t, key, w.now().Add(time.Hour)).Reveal()), app.DeviceCookie{})
	wantInvalid(t, err, app.FieldCurrentCode, app.Wrong)
	if err := w.addrs.Remove(t.Context(), s, typed(codeAt(t, key, w.now()).Reveal()), app.DeviceCookie{}); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if v := w.shown(t, s); v.Current != "" {
		t.Errorf("after the removal the page shows %+v", v)
	}
	rows := w.outboxRows(t)
	if len(rows) != 1 || !strings.HasPrefix(rows[0], "address-removed:0:") {
		t.Fatalf("outbox %q, want one address-removed", rows)
	}
	id := int64(w.count(t, `SELECT id FROM address_changes WHERE user_id = ? AND kind = 'remove'`, alice.ID))
	if ok, err := w.addrs.Report(t.Context(), w.reportLink(t, id)); err != nil || !ok {
		t.Fatalf("Report = %t, %v", ok, err)
	}
	if v := w.shown(t, w.fresh(t, alice)); v.Current != "alice@example.org" {
		t.Errorf("after reporting the removal the page shows %+v", v)
	}
}

// TestPendingAccountForbidden: an account waiting to be approved or set
// up has no email page.
func TestPendingAccountForbidden(t *testing.T) {
	t.Parallel()
	w := newAddrWorld(t)
	pat := w.account(t, "pat", account.RoleUser, account.StatePending)
	s := loaded(t, w.sessions, renewWith(t, w.sessions, pat.ID, auth.MethodPasskey, firefoxOnMac).Value, "pat's session")
	if _, err := w.addrs.Show(t.Context(), s); !isForbidden(err) {
		t.Errorf("Show: %v, want *app.ForbiddenError", err)
	}
	if _, err := w.change(t, s, "pat@example.org", nil); !isForbidden(err) {
		t.Errorf("Change: %v, want *app.ForbiddenError", err)
	}
	if err := w.addrs.Remove(t.Context(), s, nil, app.DeviceCookie{}); !isForbidden(err) {
		t.Errorf("Remove: %v, want *app.ForbiddenError", err)
	}
}

// noticesOf returns the kinds of user's notices, in order.
func (w *addrWorld) noticesOf(t *testing.T, user auth.UserID) int {
	t.Helper()
	return w.count(t, `SELECT count(*) FROM notices WHERE user_id = ? AND kind = 'address-changed'`, user)
}

// TestEventsAndNotices: an address added, changed and removed each record
// their event, which raises the address-changed notice; a report records
// its own, which raises none.
func TestEventsAndNotices(t *testing.T) {
	t.Parallel()
	w := newAddrWorld(t)
	pia := w.providerOnly(t, "pia", account.RoleUser)
	s := w.fresh(t, pia)
	w.mustChange(t, s, "one@example.org", nil)
	if got := w.eventsOf(t, pia.ID); len(got) != 0 {
		t.Errorf("a request recorded %q, want nothing until it is confirmed", got)
	}
	w.confirm(t, pia.ID)
	w.mustChange(t, s, "two@example.org", nil)
	id := w.pendingID(t, pia.ID)
	report := w.reportLink(t, id)
	w.confirm(t, pia.ID)
	if err := w.addrs.Remove(t.Context(), s, nil, app.DeviceCookie{}); err != nil {
		t.Fatal(err)
	}
	if ok, err := w.addrs.Report(t.Context(), report); err != nil || !ok {
		t.Fatalf("Report = %t, %v", ok, err)
	}
	want := []string{"address-added", "address-changed", "address-removed", "address-reported"}
	if got := w.eventsOf(t, pia.ID); !slices.Equal(got, want) {
		t.Errorf("events %q, want %q", got, want)
	}
	if n := w.noticesOf(t, pia.ID); n != 3 {
		t.Errorf("%d address-changed notices, want 3", n)
	}
	for k, want := range map[app.EventKind]app.NoticeKind{
		app.EventAddressAdded: app.NoticeAddressChanged, app.EventAddressChanged: app.NoticeAddressChanged,
		app.EventAddressRemoved: app.NoticeAddressChanged, app.EventPasswordReset: app.NoticeMethodChanged,
	} {
		if got, ok := k.Notice(); !ok || got != want {
			t.Errorf("%s.Notice() = %s, %t; want %s", k, got, ok, want)
		}
	}
	if _, ok := app.EventAddressReported.Notice(); ok {
		t.Error("address-reported raises a notice")
	}
}

// TestMailOffShowsNothing: with mail off there is no email page and no
// link works.
func TestMailOffShowsNothing(t *testing.T) {
	t.Parallel()
	w := newAddrWorld(t)
	off, err := app.NewAddresses(app.AddressesDeps{Store: w.s})
	if err != nil {
		t.Fatalf("NewAddresses with mail off: %v", err)
	}
	pia := w.providerOnly(t, "pia", account.RoleUser)
	w.mustChange(t, w.fresh(t, pia), "pia@example.org", nil)
	tok := w.confirmLink(t, w.pendingID(t, pia.ID))
	if _, err := off.Show(t.Context(), w.fresh(t, pia)); !errors.As(err, new(*app.NotFoundError)) {
		t.Errorf("Show with mail off: %v, want *app.NotFoundError", err)
	}
	if _, ok, err := off.CheckConfirm(t.Context(), tok); err != nil || ok {
		t.Errorf("CheckConfirm with mail off: %t, %v", ok, err)
	}
}

// TestRemoveOfNoAddressKeepsTheCode: removing the address of an account
// that has none, as a form sent twice does, uses up no recovery code.
func TestRemoveOfNoAddressKeepsTheCode(t *testing.T) {
	t.Parallel()
	w := newAddrWorld(t)
	alice, _, codes := w.alice(t)
	if err := w.addrs.Remove(t.Context(), w.fresh(t, alice), typed(codes[0].Reveal()), app.DeviceCookie{}); err != nil {
		t.Errorf("Remove of no address: %v", err)
	}
	if n := count(t, w.s, `SELECT count(*) FROM recovery_codes WHERE user_id = ?`, alice.ID); n != len(codes) {
		t.Errorf("after it alice has %d recovery codes, want all %d", n, len(codes))
	}
}
