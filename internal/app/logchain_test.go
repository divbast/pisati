// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"bytes"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// chainBroken is the message of the operator's record of a chain that
// does not hold.
const chainBroken = "security log no longer matches what Pisati wrote, at or after the entry named here: this " +
	"happens when the database file is changed outside Pisati. If no one changed it by hand, compare the database " +
	"with a backup, and restore one with pisati restore if needed. If you know why it changed and want to keep the " +
	"database, run pisati user acknowledge-log: the warning then stops. pisati user list shows which account has the " +
	"ID named here"

// logDeps returns what w's security log is built from, its logger
// discarding what it logs.
func (w *world) logDeps() app.SecurityLogDeps {
	return app.SecurityLogDeps{
		Store: w.store, Key: w.logKey, Clock: w.clock.now, Rand: rand.Reader, Logger: slog.New(slog.DiscardHandler),
	}
}

// chainRecords returns the account and entry of each record of a broken
// chain logs holds.
func chainRecords(t *testing.T, logs *logBuffer) []chainRecord {
	t.Helper()
	var out []chainRecord
	for line := range strings.Lines(logs.String()) {
		var r struct {
			Msg     string `json:"msg"`
			Level   string `json:"level"`
			Account string `json:"account"`
			Entry   int64  `json:"entry"`
		}
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("a record that is not JSON: %q", line)
		}
		if r.Msg != chainBroken {
			continue
		}
		if r.Level != "WARN" {
			t.Errorf("the record of a broken chain is at %s, want WARN", r.Level)
		}
		out = append(out, chainRecord{account: r.Account, entry: r.Entry})
	}
	return out
}

// chainRecord is what the record of a broken chain names.
type chainRecord struct {
	account string
	entry   int64
}

// checkChains checks every chain with a security log of its own, under
// w's key, and returns how many it found broken and the records it wrote.
func (w *world) checkChains(t *testing.T) (int, []chainRecord) {
	t.Helper()
	log, logs := newSecurityLog(t, w.store, w.logKey, w.clock.now)
	n, err := log.CheckChains(t.Context())
	if err != nil {
		t.Fatalf("CheckChains: %v", err)
	}
	return n, chainRecords(t, logs)
}

// wantChainHolds fails the test unless a's chain holds, as CheckChains
// and List both find.
func (w *world) wantChainHolds(t *testing.T, a account.Account) {
	t.Helper()
	if n, records := w.checkChains(t); n != 0 || len(records) != 0 {
		t.Errorf("CheckChains found %d broken, recording %v; want the chain to hold", n, records)
	}
	log, logs := newSecurityLog(t, w.store, w.logKey, w.clock.now)
	if _, err := log.List(t.Context(), a.ID); err != nil {
		t.Fatalf("List: %v", err)
	}
	if records := chainRecords(t, logs); len(records) != 0 {
		t.Errorf("List recorded %v; want the chain to hold", records)
	}
}

// wantChainBroken fails the test unless a's chain is broken from entry
// on, as CheckChains finds and records once, naming a by its public ID,
// and records no more until the next day's check; and List still gives
// the events, as often as it is asked, recording nothing: the page a
// person views warns the operator of nothing.
func (w *world) wantChainBroken(t *testing.T, a account.Account, entry int64) {
	t.Helper()
	want := chainRecord{account: a.PublicID.String(), entry: entry}
	log, logs := newSecurityLog(t, w.store, w.logKey, w.clock.now)
	for range 3 {
		events, err := log.List(t.Context(), a.ID)
		if err != nil {
			t.Fatalf("List: %v", err)
		}
		if n := count(t, w.store, `SELECT count(*) FROM security_events WHERE user_id = ?`, a.ID); len(events) != min(n, app.SecurityPageEvents) {
			t.Errorf("List gives %d events of a broken chain; want all %d, or the newest 200, all the same", len(events), n)
		}
	}
	if records := chainRecords(t, logs); len(records) != 0 {
		t.Errorf("three pages of a broken chain recorded %v; want nothing", records)
	}
	for _, check := range []string{"the day's check", "a second check that day"} {
		n, err := log.CheckChains(t.Context())
		if err != nil {
			t.Fatalf("CheckChains: %v", err)
		}
		if records := chainRecords(t, logs); check == "the day's check" && (n != 1 || len(records) != 1 ||
			records[0] != want) || check != "the day's check" && len(records) != 1 {
			t.Errorf("%s found %d broken, the log holding %v; want one record in all, %v", check, n, records, want)
		}
	}
}

// fiveEvents makes the account ivy and gives it four events after its
// making: a chain of five.
func (w *world) fiveEvents(t *testing.T) account.Account {
	t.Helper()
	a := w.create(t, "ivy", account.RoleUser, app.OriginCLI)
	for range 4 {
		w.clock.set(w.clock.now().Add(time.Second))
		if err := w.log.Record(t.Context(), a.ID, app.Event{Kind: app.EventExported, Actor: app.ActorAccount}); err != nil {
			t.Fatal(err)
		}
	}
	if n := count(t, w.store, `SELECT count(*) FROM security_events WHERE user_id = ?`, a.ID); n != 5 {
		t.Fatalf("%d events, want 5", n)
	}
	return a
}

func TestChainHolds(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	a := w.fiveEvents(t)
	w.wantChainHolds(t, a)
	var seqs []int64
	rows, err := w.store.DB().QueryContext(t.Context(), `SELECT seq FROM security_events WHERE user_id = ? ORDER BY id`, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var s int64
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		seqs = append(seqs, s)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		t.Fatal(err)
	}
	if len(seqs) != 5 || seqs[0] != 1 || seqs[4] != 5 {
		t.Errorf("the events are numbered %v, want 1 to 5", seqs)
	}
	if n := count(t, w.store, `SELECT log_seq FROM users WHERE id = ?`, a.ID); n != 5 {
		t.Errorf("the head says %d, want 5", n)
	}
}

func TestChainFindsAChangedEvent(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	a := w.fiveEvents(t)
	exec(t, w.store, `UPDATE security_events SET kind = 'signed-out-everywhere' WHERE user_id = ? AND seq = 3`, a.ID)
	w.wantChainBroken(t, a, 3)
}

func TestChainFindsAChangedTime(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	a := w.fiveEvents(t)
	exec(t, w.store, `UPDATE security_events SET at = at - 1 WHERE user_id = ? AND seq = 4`, a.ID)
	w.wantChainBroken(t, a, 4)
}

func TestChainFindsARemovedMiddleEvent(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	a := w.fiveEvents(t)
	exec(t, w.store, `DELETE FROM security_events WHERE user_id = ? AND seq = 3`, a.ID)
	w.wantChainBroken(t, a, 3)
}

func TestChainFindsARemovedNewestEvent(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	a := w.fiveEvents(t)
	exec(t, w.store, `DELETE FROM security_events WHERE user_id = ? AND seq = 5`, a.ID)
	w.wantChainBroken(t, a, 5)
}

func TestChainFindsTheOldestRemovedOutsideTheSweep(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	a := w.fiveEvents(t)
	exec(t, w.store, `DELETE FROM security_events WHERE user_id = ? AND seq = 1`, a.ID)
	w.wantChainBroken(t, a, 1)
}

func TestChainFindsAChangedHead(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	a := w.fiveEvents(t)
	// The newest removed, and the head moved back to say so, unsigned.
	exec(t, w.store, `DELETE FROM security_events WHERE user_id = ? AND seq = 5`, a.ID)
	exec(t, w.store, `UPDATE users SET log_seq = 4, log_mac = (SELECT mac FROM security_events WHERE user_id = ?1 AND seq = 4)
		WHERE id = ?1`, a.ID)
	w.wantChainBroken(t, a, 1)
	// The next event does not vouch for the head someone changed.
	w.clock.set(w.clock.now().Add(time.Second))
	if err := w.log.Record(t.Context(), a.ID, app.Event{Kind: app.EventExported, Actor: app.ActorAccount}); err != nil {
		t.Fatal(err)
	}
	w.wantChainBroken(t, a, 1)
}

func TestChainFindsAWipedLog(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	a := w.fiveEvents(t)
	exec(t, w.store, `DELETE FROM security_events WHERE user_id = ?`, a.ID)
	exec(t, w.store, `UPDATE users SET log_seq = 0, log_mac = NULL, log_swept = 0, log_head_mac = NULL WHERE id = ?`, a.ID)
	w.wantChainBroken(t, a, 1)
	// No event but an account's making begins a chain.
	if err := w.log.Record(t.Context(), a.ID, app.Event{Kind: app.EventExported, Actor: app.ActorAccount}); err != nil {
		t.Fatal(err)
	}
	w.wantChainBroken(t, a, 1)
}

func TestChainFindsAnEventCopiedFromAnotherAccount(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	a := w.fiveEvents(t)
	b := w.create(t, "jay", account.RoleUser, app.OriginCLI)
	// jay's making, put in place of ivy's, MAC and all.
	exec(t, w.store, `UPDATE security_events SET (kind, actor, at, mac) =
		(SELECT kind, actor, at, mac FROM security_events WHERE user_id = ?1 AND seq = 1) WHERE user_id = ?2 AND seq = 1`,
		b.ID, a.ID)
	w.wantChainBroken(t, a, 1)
}

func TestSweepLeavesAChainThatHolds(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	retention := app.SecurityLogRetention
	w.clock.set(start.Add(-retention - time.Hour))
	a := w.fiveEvents(t)
	w.clock.set(start)
	if err := w.log.Record(t.Context(), a.ID, app.Event{Kind: app.EventExported, Actor: app.ActorAccount}); err != nil {
		t.Fatal(err)
	}
	if n, err := w.log.Sweep(t.Context()); err != nil || n != 5 {
		t.Fatalf("Sweep = %d, %v; want the 5 old events", n, err)
	}
	if n := count(t, w.store, `SELECT log_swept FROM users WHERE id = ?`, a.ID); n != 5 {
		t.Errorf("the head says %d were swept, want 5", n)
	}
	w.wantChainHolds(t, a)
	if err := w.log.Record(t.Context(), a.ID, app.Event{Kind: app.EventExported, Actor: app.ActorAccount}); err != nil {
		t.Fatal(err)
	}
	w.wantChainHolds(t, a)
	// Everything swept: no events, and the chain still holds.
	w.clock.set(start.Add(retention + time.Hour))
	if n, err := w.log.Sweep(t.Context()); err != nil || n != 2 {
		t.Fatalf("Sweep = %d, %v; want the 2 left", n, err)
	}
	w.wantChainHolds(t, a)
}

// TestSweepNeverVouchesForAChange: an old event someone changed, which the
// sweep then removes, leaves the head saying so, and the chain broken.
func TestSweepNeverVouchesForAChange(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	retention := app.SecurityLogRetention
	w.clock.set(start.Add(-retention - time.Hour))
	a := w.fiveEvents(t)
	w.clock.set(start)
	if err := w.log.Record(t.Context(), a.ID, app.Event{Kind: app.EventExported, Actor: app.ActorAccount}); err != nil {
		t.Fatal(err)
	}
	exec(t, w.store, `UPDATE security_events SET kind = 'signed-out-everywhere' WHERE user_id = ? AND seq = 2`, a.ID)
	if n, err := w.log.Sweep(t.Context()); err != nil || n != 5 {
		t.Fatalf("Sweep = %d, %v; want the 5 old events", n, err)
	}
	if n := count(t, w.store, `SELECT count(*) FROM security_events WHERE user_id = ?`, a.ID); n != 1 {
		t.Fatalf("%d events left, want 1", n)
	}
	w.wantChainBroken(t, a, 6)
}

// TestSweepNeverVouchesForARemoval: the oldest event removed by someone,
// then the rest swept, leaves the chain broken.
func TestSweepNeverVouchesForARemoval(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	retention := app.SecurityLogRetention
	w.clock.set(start.Add(-retention - time.Hour))
	a := w.fiveEvents(t)
	w.clock.set(start)
	if err := w.log.Record(t.Context(), a.ID, app.Event{Kind: app.EventExported, Actor: app.ActorAccount}); err != nil {
		t.Fatal(err)
	}
	exec(t, w.store, `DELETE FROM security_events WHERE user_id = ? AND seq = 1`, a.ID)
	if n, err := w.log.Sweep(t.Context()); err != nil || n != 4 {
		t.Fatalf("Sweep = %d, %v; want the 4 old events left", n, err)
	}
	w.wantChainBroken(t, a, 6)
}

func TestConcurrentEventsLeaveAChainThatHolds(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	a := w.create(t, "kim", account.RoleUser, app.OriginCLI)
	const each = 20
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			for range each {
				if err := w.log.Record(t.Context(), a.ID, app.Event{Kind: app.EventExported, Actor: app.ActorAccount}); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	if n := count(t, w.store, `SELECT max(seq) FROM security_events WHERE user_id = ?`, a.ID); n != 2*each+1 {
		t.Errorf("the newest event is number %d, want %d", n, 2*each+1)
	}
	w.wantChainHolds(t, a)
}

func TestCheckChainsOnceADay(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	a := w.fiveEvents(t)
	log, logs := newSecurityLog(t, w.store, w.logKey, w.clock.now)
	if n, err := log.CheckChains(t.Context()); err != nil || n != 0 {
		t.Fatalf("the first CheckChains = %d, %v; want 0", n, err)
	}
	exec(t, w.store, `DELETE FROM security_events WHERE user_id = ? AND seq = 3`, a.ID)
	w.clock.set(w.clock.now().Add(app.ChainCheckEvery - time.Millisecond))
	if n, err := log.CheckChains(t.Context()); err != nil || n != 0 || len(chainRecords(t, logs)) != 0 {
		t.Errorf("CheckChains before a day has passed = %d, %v; want 0, and no check", n, err)
	}
	w.clock.set(w.clock.now().Add(time.Millisecond))
	if n, err := log.CheckChains(t.Context()); err != nil || n != 1 {
		t.Errorf("CheckChains a day after = %d, %v; want 1", n, err)
	}
	if records := chainRecords(t, logs); len(records) != 1 || records[0].entry != 3 {
		t.Errorf("recorded %v, want entry 3", records)
	}
	if app.ChainCheckEvery != 24*time.Hour {
		t.Errorf("ChainCheckEvery = %v, want a day", app.ChainCheckEvery)
	}
}

// TestCheckChainsReadsEveryAccount: the check reads the accounts, and each
// chain, rowBatch at a time, and finds a break in any.
func TestCheckChainsReadsEveryAccount(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newWorld(t)
	var last account.Account
	for i := range 3 {
		last = w.create(t, "acct-"+string(rune('a'+i)), account.RoleUser, app.OriginCLI)
	}
	events := make([]app.Event, 0, 1200)
	for range 1200 {
		events = append(events, app.Event{Kind: app.EventExported, Actor: app.ActorAccount})
	}
	if err := w.log.Record(t.Context(), last.ID, events...); err != nil {
		t.Fatal(err)
	}
	w.wantChainHolds(t, last)
	exec(t, w.store, `DELETE FROM security_events WHERE user_id = ? AND seq = 1100`, last.ID)
	w.wantChainBroken(t, last, 1100)
}

// logRows returns each entry of the log of a as the database holds it: its
// number, kind, actor and both MACs.
func (w *world) logRows(t *testing.T, a account.Account) []string {
	t.Helper()
	var rows string
	if err := w.store.DB().QueryRowContext(t.Context(), `SELECT group_concat(seq || ' ' || kind || ' ' || actor || ' ' ||
		hex(prev_mac) || ' ' || hex(mac), char(10) ORDER BY seq) FROM security_events WHERE user_id = ?`, a.ID).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	return strings.Split(rows, "\n")
}

// acknowledge acknowledges the log of a, and returns whether it changed
// it.
func (w *world) acknowledge(t *testing.T, a account.Account) bool {
	t.Helper()
	did, err := w.accounts.AcknowledgeLog(t.Context(), app.ActorOperatorCLI, a.Username)
	if err != nil {
		t.Fatalf("AcknowledgeLog: %v", err)
	}
	return did
}

// TestAcknowledgeLog: a log changed outside Pisati holds again from a new
// entry on once the operator acknowledges it; the old entries stay as they
// are, signed by no one, and a later change is found as any is. A log that
// holds is left as it is.
func TestAcknowledgeLog(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	a := w.fiveEvents(t)
	if w.acknowledge(t, a) {
		t.Error("a log that holds was acknowledged")
	}
	exec(t, w.store, `UPDATE security_events SET at = at + 1 WHERE user_id = ? AND seq = 3`, a.ID)
	w.wantChainBroken(t, a, 3)
	before := w.logRows(t, a)
	if !w.acknowledge(t, a) {
		t.Error("the changed log was not acknowledged")
	}
	w.wantChainHolds(t, a)
	after := w.logRows(t, a)
	if len(after) != 6 || !slices.Equal(after[:5], before) ||
		!strings.HasPrefix(after[5], "6 log-acknowledged operator-cli "+strings.Repeat("00", 32)+" ") {
		t.Errorf("the log after:\n%q\nwant the five entries before, and the acknowledgement:\n%q", after, before)
	}
	if w.acknowledge(t, a) {
		t.Error("a log that holds was acknowledged")
	}
	if got := w.logRows(t, a); !slices.Equal(got, after) {
		t.Errorf("a second acknowledgement changed the log:\n%q\nwant\n%q", got, after)
	}
	exec(t, w.store, `UPDATE security_events SET at = at + 1 WHERE user_id = ? AND seq = 6`, a.ID)
	w.wantChainBroken(t, a, 6)
	if _, err := w.accounts.AcknowledgeLog(t.Context(), app.ActorAccount, a.Username); err == nil {
		t.Error("an account acknowledged its own log")
	}
}

// TestAcknowledgeLogWithAnAddedEvent: an entry someone added past the head
// does not stand in the acknowledgement's way.
func TestAcknowledgeLogWithAnAddedEvent(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	a := w.fiveEvents(t)
	exec(t, w.store, `INSERT INTO security_events (user_id, seq, prev_mac, mac, kind, actor, at)
		SELECT user_id, 9, prev_mac, mac, kind, actor, at FROM security_events WHERE user_id = ? AND seq = 5`, a.ID)
	w.wantChainBroken(t, a, 6)
	if !w.acknowledge(t, a) {
		t.Error("the changed log was not acknowledged")
	}
	w.wantChainHolds(t, a)
	if got := w.logRows(t, a); !strings.HasPrefix(got[len(got)-1], "10 log-acknowledged ") {
		t.Errorf("the newest entry is %q, want the acknowledgement, numbered 10", got[len(got)-1])
	}
}

// TestSweepAfterAnAcknowledgement: the retention's sweep removes the
// entries that are not proven as any others, and the chain holds while
// some are left and once all are gone, when the head's mark goes too.
func TestSweepAfterAnAcknowledgement(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	a := w.fiveEvents(t)
	exec(t, w.store, `UPDATE security_events SET at = at + 1 WHERE user_id = ? AND seq = 3`, a.ID)
	w.clock.set(w.clock.now().Add(24 * time.Hour))
	acknowledged := w.clock.now()
	if !w.acknowledge(t, a) {
		t.Error("the changed log was not acknowledged")
	}
	w.clock.set(acknowledged.Add(24 * time.Hour))
	if err := w.log.Record(t.Context(), a.ID, app.Event{Kind: app.EventExported, Actor: app.ActorAccount}); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		now          time.Time
		left, marked int
	}{
		{acknowledged.Add(app.SecurityLogRetention - time.Hour), 2, 1},
		{acknowledged.Add(app.SecurityLogRetention + 48*time.Hour), 0, 0},
	} {
		w.clock.set(step.now)
		if _, err := w.log.Sweep(t.Context()); err != nil {
			t.Fatal(err)
		}
		w.wantChainHolds(t, a)
		left := count(t, w.store, `SELECT count(*) FROM security_events WHERE user_id = ?`, a.ID)
		marked := count(t, w.store, `SELECT log_acknowledged FROM users WHERE id = ?`, a.ID)
		if left != step.left || marked != step.marked {
			t.Errorf("after the sweep %d entries are left, the mark %d; want %d, %d", left, marked, step.left, step.marked)
		}
	}
}

// TestAcknowledgeLogs: every log that does not hold is acknowledged, each
// named once, and the others are left as they are.
func TestAcknowledgeLogs(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ivy := w.fiveEvents(t)
	sound := w.create(t, "alma", account.RoleUser, app.OriginCLI)
	zoe := w.create(t, "zoe", account.RoleUser, app.OriginCLI)
	exec(t, w.store, `UPDATE security_events SET at = at + 1 WHERE user_id IN (?, ?)`, ivy.ID, zoe.ID)
	before := w.logRows(t, sound)
	for _, want := range [][]account.Username{{ivy.Username, zoe.Username}, nil} {
		var named []account.Username
		n, err := w.accounts.AcknowledgeLogs(t.Context(), app.ActorOperatorCLI, func(u account.Username) error {
			named = append(named, u)
			return nil
		})
		if err != nil || n != len(want) || !slices.Equal(named, want) {
			t.Errorf("AcknowledgeLogs = %d, %v, naming %v; want %v", n, err, named, want)
		}
	}
	if got := w.logRows(t, sound); !slices.Equal(got, before) {
		t.Errorf("the log that holds changed:\n%q\nwant\n%q", got, before)
	}
}

// TestUnenrolledSweepTakesTheChain: the sweep of an account never set up
// deletes its chain with it, head and entries, and leaves every other
// chain holding.
func TestUnenrolledSweepTakesTheChain(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	gone := w.create(t, "gone", account.RoleUser, app.OriginSignup)
	kept := w.fiveEvents(t)
	if n := count(t, w.store, `SELECT log_seq FROM users WHERE id = ?`, gone.ID); n != 1 {
		t.Fatalf("the account never set up has a chain of %d, want 1", n)
	}
	w.clock.set(start.Add(time.Hour))
	if n, err := w.accounts.SweepUnenrolled(t.Context()); err != nil || n != 1 {
		t.Fatalf("SweepUnenrolled = %d, %v; want 1", n, err)
	}
	if n := count(t, w.store, `SELECT count(*) FROM security_events WHERE user_id = ?`, gone.ID); n != 0 {
		t.Errorf("%d events of the swept account left", n)
	}
	if n := count(t, w.store, `SELECT count(*) FROM users WHERE id = ?`, gone.ID); n != 0 {
		t.Errorf("the swept account's row, which holds its chain's head, is left")
	}
	w.wantChainHolds(t, kept)
}

// TestDeclineTakesTheChain: declining an application deletes the
// applicant's chain with it, head and entries.
func TestDeclineTakesTheChain(t *testing.T) {
	t.Parallel()
	w := newSignupWorld(t)
	w.mode(t, account.SignupApproval, account.InvitesByAdmins)
	quinn, value := w.signUp(t, form("quinn", "Hello.", auth.Token{}))
	w.enrolFully(t, value)
	if n := count(t, w.s, `SELECT count(*) FROM security_events WHERE user_id = ?`, quinn.ID); n == 0 {
		t.Fatal("the applicant has no events to delete")
	}
	if n := count(t, w.s, `SELECT log_seq FROM users WHERE id = ?`, quinn.ID); n == 0 {
		t.Fatal("the applicant's chain has no head")
	}
	if err := w.signups.Decline(t.Context(), app.ByOperator{}, quinn.Username); err != nil {
		t.Fatalf("Decline: %v", err)
	}
	if n := count(t, w.s, `SELECT count(*) FROM security_events WHERE user_id = ?`, quinn.ID); n != 0 {
		t.Errorf("%d events of the declined account left", n)
	}
	if n := count(t, w.s, `SELECT count(*) FROM users WHERE id = ?`, quinn.ID); n != 0 {
		t.Errorf("the declined account's row, which holds its chain's head, is left")
	}
}

// TestListLeavesOutAnEventItCannotRead: an event whose kind someone
// changed to one its other columns do not fit breaks the chain, which
// List finds, recording nothing, and List leaves that event out, giving the rest; while
// the chain holds, such a row is an error, as Pisati never writes one.
func TestListLeavesOutAnEventItCannotRead(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	a := w.fiveEvents(t)
	exec(t, w.store, `UPDATE security_events SET kind = 'role-changed' WHERE user_id = ? AND seq = 3`, a.ID)
	log, logs := newSecurityLog(t, w.store, w.logKey, w.clock.now)
	events, err := log.List(t.Context(), a.ID)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(events) != 4 {
		t.Errorf("List gives %d events, want the 4 it can read", len(events))
	}
	for _, e := range events {
		if e.Kind == app.EventRoleChanged {
			t.Error("List gives the event it cannot read")
		}
	}
	// The page warns of nothing: the day's check does.
	if got := chainRecords(t, logs); len(got) != 0 {
		t.Errorf("List recorded %v, want nothing", got)
	}
}

// sealedLogKey returns the security log's key, sealed, as its row holds
// it.
func sealedLogKey(t *testing.T, s *store.Store) []byte {
	t.Helper()
	var b []byte
	if err := s.DB().QueryRowContext(t.Context(), `SELECT sealed FROM security_log_key WHERE id = 1`).Scan(&b); err != nil {
		t.Fatal(err)
	}
	return b
}

func TestLoadLogKey(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, dir := newStore(t)
	k, _ := newKeyring(t, s)
	keys := make([]auth.LogKey, 8)
	var loading sync.WaitGroup
	for i := range keys {
		loading.Go(func() {
			key, err := app.LoadLogKey(ctx, s, k, rand.Reader)
			if err != nil {
				t.Errorf("LoadLogKey %d: %v", i, err)
			}
			keys[i] = key
		})
	}
	loading.Wait()
	if n := count(t, s, `SELECT count(*) FROM security_log_key`); n != 1 {
		t.Fatalf("%d keys after 8 loads at once, want 1", n)
	}
	raw := keys[0].Raw()
	if len(raw) != 32 {
		t.Fatalf("the key is %d bytes, want 32", len(raw))
	}
	for i, key := range keys {
		if !bytes.Equal(key.Raw(), raw) {
			t.Errorf("load %d found another key", i)
		}
	}
	again, err := app.LoadLogKey(ctx, s, k, failingRand{})
	if err != nil || !bytes.Equal(again.Raw(), raw) {
		t.Errorf("LoadLogKey again = %v; want the one key, drawing nothing", err)
	}
	wantNowhere(t, dir, "the security log's key", raw)
	pepper, err := app.LoadPepper(ctx, s, k, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(pepper.Raw(), raw) {
		t.Error("the security log's key is the pepper")
	}
	sealed := sealedLogKey(t, s)
	if opened, err := k.Open(sealed, app.LogKeyField().Assoc(1)); err != nil || !bytes.Equal(opened, raw) {
		t.Errorf("the sealed key opens for its row to another key (%v)", err)
	}
	if _, err := k.Open(sealed, app.PepperField().Assoc(1)); err == nil {
		t.Error("the sealed key opens as the pepper: it is not bound to its row")
	}
	if !slices.Contains(app.SealedFields(), app.LogKeyField()) {
		t.Error("SealedFields leaves out the security log's key, so a rotation would not seal it again")
	}
	for name, f := range map[string]func() error{
		"store":   func() error { _, err := app.LoadLogKey(ctx, nil, k, rand.Reader); return err },
		"keyring": func() error { _, err := app.LoadLogKey(ctx, s, nil, rand.Reader); return err },
		"rand":    func() error { _, err := app.LoadLogKey(ctx, s, k, nil); return err },
	} {
		if f() == nil {
			t.Errorf("LoadLogKey without its %s returned no error", name)
		}
	}
	fresh, _ := newStore(t)
	fk, _ := newKeyring(t, fresh)
	if _, err := app.LoadLogKey(ctx, fresh, fk, failingRand{}); err == nil {
		t.Error("LoadLogKey made a key from a source that fails")
	}
	if n := count(t, fresh, `SELECT count(*) FROM security_log_key`); n != 0 {
		t.Errorf("%d keys kept after a source that fails, want 0", n)
	}
}

// TestLogKeySealedAgainOnRotation: a rotation of the data keys seals the
// security log's key again with the new one, under which it opens to the
// same key, so that every chain still holds.
func TestLogKeySealedAgainOnRotation(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, _ := newStore(t)
	k, _ := newKeyring(t, s)
	key, err := app.LoadLogKey(ctx, s, k, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	before := sealedLogKey(t, s)
	rotate(t, s, k)
	after := sealedLogKey(t, s)
	if keyIDOf(t, after) == keyIDOf(t, before) {
		t.Errorf("after a rotation, the key is sealed with the same data key, %s", keyIDOf(t, after))
	}
	again, err := app.LoadLogKey(ctx, s, k, failingRand{})
	if err != nil || !bytes.Equal(again.Raw(), key.Raw()) {
		t.Errorf("LoadLogKey after the rotation = %v; want the same key", err)
	}
}

// appendUnreadable appends to a's chain, as Pisati would sign it, an
// event Pisati never writes: a role change that names no role, which
// eventOf cannot read, as appendSigned appends it. It returns the event's
// number.
func (w *world) appendUnreadable(t *testing.T, a account.Account) int64 {
	t.Helper()
	return appendSigned(t, w.store, w.logKey, a.ID, w.clock.now(), "role-changed", sql.NullString{})
}

// appendSigned appends to the chain of user, in s, as Pisati would sign it
// under key, an event of kind, by the operator, with detail, at at, and
// nothing else: whether or not Pisati would write it. Its MAC covers the
// event's columns in the table's order, the account's ID, its number and
// the MAC before it, and the head moves on to it, signed, so the chain
// holds. It returns the event's number.
func appendSigned(t *testing.T, s *store.Store, key auth.LogKey, user auth.UserID, at time.Time, kind string,
	detail sql.NullString,
) int64 {
	t.Helper()
	var seq, swept int64
	var last []byte
	if err := s.DB().QueryRowContext(t.Context(), `SELECT log_seq, log_mac, log_swept FROM users WHERE id = ?`,
		user).Scan(&seq, &last, &swept); err != nil {
		t.Fatal(err)
	}
	prev, _ := auth.ParseLogMAC(last)
	field := auth.LogField{}
	if detail.Valid {
		field = auth.LogText(detail.String)
	}
	e := auth.LogEntry{User: user, Seq: auth.LogSeq(seq + 1), Prev: prev, At: at.UnixMilli(), Fields: []auth.LogField{
		auth.LogText(kind), {}, {}, field, auth.LogText("operator-cli"), {}, {},
	}}
	mac, err := key.Sign(e)
	if err != nil {
		t.Fatal(err)
	}
	head := auth.LogHead{User: user, Seq: e.Seq, Last: mac, Swept: auth.LogSeq(swept)}
	headMAC, err := key.Sign(head)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().ExecContext(t.Context(), `INSERT INTO security_events (user_id, seq, prev_mac, mac, kind, detail,
		actor, at) VALUES (?, ?, ?, ?, ?, ?, 'operator-cli', ?)`, user, seq+1, prev.Bytes(), mac.Bytes(), kind, detail,
		at.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB().ExecContext(t.Context(), `UPDATE users SET log_seq = ?, log_mac = ?, log_head_mac = ? WHERE id = ?`,
		seq+1, mac.Bytes(), headMAC.Bytes(), user); err != nil {
		t.Fatal(err)
	}
	return seq + 1
}

// TestListRefusesAnUnreadableEventTheChainVouchesFor: an event the chain
// vouches for, which Pisati signed, but which eventOf cannot read, is an
// error of List's, as Pisati never writes one: while the chain holds, and
// also once the chain is broken at a later event, as that break vouches
// for nothing before it.
func TestListRefusesAnUnreadableEventTheChainVouchesFor(t *testing.T) {
	t.Parallel()
	t.Run("the chain holds", func(t *testing.T) {
		w := newWorld(t)
		a := w.fiveEvents(t)
		w.appendUnreadable(t, a)
		if n, records := w.checkChains(t); n != 0 || len(records) != 0 {
			t.Fatalf("CheckChains found %d broken, recording %v; want the chain to hold", n, records)
		}
		if events, err := w.log.List(t.Context(), a.ID); err == nil {
			t.Errorf("List = %d events, no error; want an error for the event it cannot read", len(events))
		}
	})
	t.Run("the chain is broken at a later event", func(t *testing.T) {
		w := newWorld(t)
		a := w.fiveEvents(t)
		unreadable := w.appendUnreadable(t, a)
		for range 2 {
			w.clock.set(w.clock.now().Add(time.Second))
			if err := w.log.Record(t.Context(), a.ID, app.Event{Kind: app.EventExported, Actor: app.ActorAccount}); err != nil {
				t.Fatal(err)
			}
		}
		exec(t, w.store, `UPDATE security_events SET at = at + 1 WHERE user_id = ? AND seq = ?`, a.ID, unreadable+2)
		if n, records := w.checkChains(t); n != 1 || len(records) != 1 || records[0].entry != unreadable+2 {
			t.Fatalf("CheckChains found %d broken, recording %v; want the break at %d", n, records, unreadable+2)
		}
		if events, err := w.log.List(t.Context(), a.ID); err == nil {
			t.Errorf("List = %d events, no error; want an error for the event before the break it cannot read",
				len(events))
		}
	})
}
