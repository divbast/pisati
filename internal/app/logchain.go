// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// chainBroken is the operator's record of an account's security log whose
// chain does not hold, with the account's public ID and the number of the
// first entry Pisati cannot vouch for: what Pisati found, when that
// happens, and what to do. It names no one as having made the change, as
// an operator's own edit of the database breaks a chain too.
const chainBroken = "security log no longer matches what Pisati wrote, at or after the entry named here: this " +
	"happens when the database file is changed outside Pisati. If no one changed it by hand, compare the database " +
	"with a backup, and restore one with pisati restore if needed. If you know why it changed and want to keep the " +
	"database, run pisati user acknowledge-log: the warning then stops. pisati user list shows which account has the " +
	"ID named here"

// eventColumns are the columns of one event of the security log that its
// MAC covers, beside the account's ID, the entry's number and the MAC
// before it: every other column, as the database holds it.
type eventColumns struct {
	Kind         string
	Method       sql.NullString
	Factor       sql.NullString
	Detail       sql.NullString
	Actor        string
	AgentBrowser sql.NullString
	AgentSystem  sql.NullString
	At           int64
}

// entry returns c as the entry of the chain of user numbered seq, after
// the entry whose MAC is prev: its fields in the order of the table's
// columns, a NULL one as none.
func (c eventColumns) entry(user auth.UserID, seq auth.LogSeq, prev auth.LogMAC) auth.LogEntry {
	field := func(s sql.NullString) auth.LogField {
		if !s.Valid {
			return auth.LogField{}
		}
		return auth.LogText(s.String)
	}
	return auth.LogEntry{User: user, Seq: seq, Prev: prev, At: c.At, Fields: []auth.LogField{
		auth.LogText(c.Kind), field(c.Method), field(c.Factor), field(c.Detail), auth.LogText(c.Actor),
		field(c.AgentBrowser), field(c.AgentSystem),
	}}
}

// chainRow is one event of the security log as the chain's queries read
// it: its number, the MAC before it and its own, and its columns.
type chainRow = storedb.ChainSecurityEventsRow

// linkOf returns r as an entry of the chain of user, with its MAC. A MAC
// that is not 32 bytes reads as the zero LogMAC, which fails.
func linkOf(user auth.UserID, r chainRow) (auth.LogEntry, auth.LogMAC) {
	prev, _ := auth.ParseLogMAC(r.PrevMac)
	mac, _ := auth.ParseLogMAC(r.Mac)
	c := eventColumns{
		Kind: r.Kind, Method: r.Method, Factor: r.Factor, Detail: r.Detail, Actor: r.Actor, AgentBrowser: r.AgentBrowser,
		AgentSystem: r.AgentSystem, At: r.At,
	}
	return c.entry(user, auth.LogSeq(r.Seq), prev), mac
}

// storedHead is the head of an account's chain as its row holds it: the
// account's public ID, the head, and the head's MAC, the zero LogMAC when
// it has none.
type storedHead struct {
	publicID string
	head     auth.LogHead
	mac      auth.LogMAC
}

// headIn returns the head of the chain of user, in the transaction q runs
// in, or false when there is no such account. A MAC that is not 32 bytes
// reads as the zero LogMAC, which fails.
func headIn(ctx context.Context, q *storedb.Queries, user auth.UserID) (storedHead, bool, error) {
	r, err := q.SecurityLogHead(ctx, int64(user))
	if errors.Is(err, sql.ErrNoRows) {
		return storedHead{}, false, nil
	}
	if err != nil {
		return storedHead{}, false, fmt.Errorf("the head of the account's security log cannot be read from the database: %w",
			err)
	}
	last, _ := auth.ParseLogMAC(r.LogMac)
	mac, _ := auth.ParseLogMAC(r.LogHeadMac)
	h := auth.LogHead{User: user, Seq: auth.LogSeq(r.LogSeq), Last: last, Swept: auth.LogSeq(r.LogSwept), Acknowledged: r.LogAcknowledged != 0}
	return storedHead{publicID: r.PublicID, head: h, mac: mac}, true, nil
}

// setHead stores h, with its MAC m, as the head of its account's chain, in
// the transaction q runs in. A head with no entry stores no last MAC, and
// the zero m none.
func setHead(ctx context.Context, q *storedb.Queries, h auth.LogHead, m auth.LogMAC) error {
	p := storedb.SetSecurityLogHeadParams{ID: int64(h.User), Seq: int64(h.Seq), Swept: int64(h.Swept)}
	if h.Acknowledged {
		p.Acknowledged = 1
	}
	if h.Seq > 0 {
		p.Mac = h.Last.Bytes()
	}
	if m != (auth.LogMAC{}) {
		p.HeadMac = m.Bytes()
	}
	n, err := q.SetSecurityLogHead(ctx, p)
	if err != nil {
		return fmt.Errorf("the head of the account's security log cannot be saved in the database: %w", err)
	}
	if n != 1 {
		return fmt.Errorf("the head of the security log of the account %d cannot be saved, as there is no such account, "+
			"%s", h.User, bug)
	}
	return nil
}

// append adds the event of kind whose columns are c to the security log
// of user, in the transaction q runs in, as the next entry of its chain:
// numbered one past the head, after the head's last MAC, with its own MAC
// under l's key. The head moves on to it. Its new MAC is signed only when
// the head it replaces holds, or when the chain begins, as an account's
// creation begins it: so a head someone changed stays one whose MAC
// fails, and the next event never vouches for it.
func (l *SecurityLog) append(ctx context.Context, q *storedb.Queries, user auth.UserID, kind EventKind, c eventColumns) error {
	stored, ok, err := headIn(ctx, q, user)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("the security log of the account %d cannot be added to, as there is no such account, %s", user,
			bug)
	}
	h := stored.head
	begins := stored.mac == (auth.LogMAC{}) && h == (auth.LogHead{User: user}) && kind == EventAccountCreated
	holds := begins || l.key.Verify(h, stored.mac)
	mac, err := l.insertEntry(ctx, q, c.entry(user, h.Seq+1, h.Last), c)
	if err != nil {
		return err
	}
	next := auth.LogHead{User: user, Seq: h.Seq + 1, Last: mac, Swept: h.Swept, Acknowledged: h.Acknowledged}
	nextMAC := stored.mac
	if holds {
		if nextMAC, err = l.key.Sign(next); err != nil {
			return err
		}
	}
	return setHead(ctx, q, next, nextMAC)
}

// insertEntry stores e, whose columns are c, in the transaction q runs in,
// with its MAC under l's key, which it returns.
func (l *SecurityLog) insertEntry(ctx context.Context, q *storedb.Queries, e auth.LogEntry, c eventColumns) (auth.LogMAC,
	error,
) {
	mac, err := l.key.Sign(e)
	if err != nil {
		return auth.LogMAC{}, err
	}
	return mac, q.InsertSecurityEvent(ctx, storedb.InsertSecurityEventParams{
		UserID: int64(e.User), Seq: int64(e.Seq), PrevMac: e.Prev.Bytes(), Mac: mac.Bytes(), Kind: c.Kind, Method: c.Method,
		Factor: c.Factor, Detail: c.Detail, Actor: c.Actor, AgentBrowser: c.AgentBrowser, AgentSystem: c.AgentSystem,
		At: c.At,
	})
}

// logAcknowledged is the operator's record of a security log acknowledged,
// with the account's public ID and the number of the entry its chain
// begins again at.
const logAcknowledged = "security log acknowledged as changed outside Pisati"

// acknowledge has the chain of acct begin again, in the transaction, when
// it does not hold, and reports whether it did: it adds an entry of the
// kind EventLogAcknowledged, by by, which follows none, and a head,
// signed, that says so. The entries before it stay as they are, and are
// signed by no one again: they are not proven. The new entry's number is
// past the head and past every entry stored, as someone may have added one
// past the head.
func (t *logTx) acknowledge(ctx context.Context, acct account.Account, by Actor) (bool, error) {
	found, err := t.log.checkIn(ctx, t.q, acct.ID)
	if err != nil || !found.broken {
		return false, err
	}
	stored, _, err := headIn(ctx, t.q, acct.ID)
	if err != nil {
		return false, err
	}
	highest, err := t.q.HighestSecurityEvent(ctx, int64(acct.ID))
	if err != nil {
		return false, fmt.Errorf("the account's security log cannot be read from the database: %w", err)
	}
	seq := max(stored.head.Seq, auth.LogSeq(highest)) + 1
	c := eventColumns{Kind: EventLogAcknowledged.String(), Actor: by.String(), At: t.log.clock().UnixMilli()}
	mac, err := t.log.insertEntry(ctx, t.q, c.entry(acct.ID, seq, auth.LogMAC{}), c)
	if err != nil {
		return false, fmt.Errorf("the acknowledgement cannot be added to the security log: %w", err)
	}
	head := auth.LogHead{User: acct.ID, Seq: seq, Last: mac, Swept: seq - 1, Acknowledged: true}
	headMAC, err := t.log.key.Sign(head)
	if err != nil {
		return false, err
	}
	if err := setHead(ctx, t.q, head, headMAC); err != nil {
		return false, err
	}
	t.ops.add(func(ctx context.Context) {
		t.log.logger.InfoContext(ctx, logAcknowledged, "account", found.publicID, "entry", int64(seq))
	})
	return true, nil
}

// chainFound is what a check of one account's chain found: the account's
// public ID, whether its chain is broken, and if so the number of the
// first entry Pisati cannot vouch for; and the highest number of the
// entries that are not proven, whether the chain holds or not, as an
// operator acknowledged that they were changed, 0 for none. The zero
// chainFound is a chain that holds, or no account.
type chainFound struct {
	publicID string
	broken   bool
	first    auth.LogSeq
	unproven auth.LogSeq
	// provenFrom is when the first entry after those happened, as allIn
	// finds it among the entries it reads, while the chain holds.
	provenFrom time.Time
}

// checkIn checks the chain of user, in the transaction q runs in, reading
// its entries rowBatch at a time, every one the account has, as
// ChainCheck says. No account is the zero chainFound.
func (l *SecurityLog) checkIn(ctx context.Context, q *storedb.Queries, user auth.UserID) (chainFound, error) {
	stored, ok, err := headIn(ctx, q, user)
	if err != nil || !ok {
		return chainFound{}, err
	}
	check := auth.NewChainCheck(l.key, stored.head, stored.mac)
	var after int64
	for {
		rows, err := q.ChainSecurityEvents(ctx, storedb.ChainSecurityEventsParams{
			UserID: int64(user), After: after, Most: rowBatch,
		})
		if err != nil {
			return chainFound{}, fmt.Errorf("the account's security log cannot be read from the database: %w", err)
		}
		for _, r := range rows {
			check.Next(linkOf(user, r))
			after = r.Seq
		}
		if _, broken := check.Broken(); broken || len(rows) < rowBatch {
			break
		}
	}
	first, broken := check.End()
	found := chainFound{publicID: stored.publicID, broken: broken, first: first}
	if stored.head.Acknowledged {
		found.unproven = stored.head.Swept
	}
	return found, nil
}

// report writes the operator's record of f, a chain that does not hold, as
// a warning; nothing for one that holds.
func (l *SecurityLog) report(ctx context.Context, f chainFound) {
	if f.broken {
		l.logger.WarnContext(ctx, chainBroken, "account", f.publicID, "entry", int64(f.first))
	}
}

// CheckChains checks the chain of every account's security log, once
// ChainCheckEvery has passed since it last did, or on its first call,
// writing the operator's record of each that does not hold; it returns how
// many do not, and 0 when it is not yet due. It is a Sweep's Run, which
// SweepEvery calls each round. It reads one account's chain at a time, in
// a snapshot of its own, and the accounts rowBatch at a time. On an error
// it returns the error and how many it had found broken, and checks again
// at the next call.
func (l *SecurityLog) CheckChains(ctx context.Context) (int, error) {
	if err := l.Made(); err != nil {
		return 0, err
	}
	now := l.clock()
	l.mu.Lock()
	due := l.checked.IsZero() || now.Sub(l.checked) >= ChainCheckEvery
	l.mu.Unlock()
	if !due {
		return 0, nil
	}
	broken := 0
	var after int64
	for {
		ids, err := l.store.Queries().ChainAccounts(ctx, storedb.ChainAccountsParams{After: after, Most: rowBatch})
		if err != nil {
			return broken, fmt.Errorf("the accounts cannot be read from the database: %w", err)
		}
		for _, id := range ids {
			var found chainFound
			if err := l.store.InReadTx(ctx, func(q *storedb.Queries) error {
				var err error
				found, err = l.checkIn(ctx, q, auth.UserID(id))
				return err
			}); err != nil {
				return broken, err
			}
			l.report(ctx, found)
			if found.broken {
				broken++
			}
			after = id
		}
		if len(ids) < rowBatch {
			break
		}
	}
	l.mu.Lock()
	l.checked = now
	l.mu.Unlock()
	return broken, nil
}

// sweepBatch deletes, in the transaction q runs in, at most rowBatch of
// the events that happened at before or earlier, from the start of each
// account's chain, as sweepAccount does, and returns how many it deleted.
func (l *SecurityLog) sweepBatch(ctx context.Context, q *storedb.Queries, before int64) (int64, error) {
	users, err := q.SweepableAccounts(ctx, storedb.SweepableAccountsParams{Before: before, Most: rowBatch})
	if err != nil {
		return 0, err
	}
	var removed int64
	for _, user := range users {
		if removed >= rowBatch {
			break
		}
		n, err := l.sweepAccount(ctx, q, auth.UserID(user), before, rowBatch-removed)
		if err != nil {
			return removed, err
		}
		removed += n
	}
	return removed, nil
}

// sweepAccount deletes, in the transaction q runs in, at most most of the
// events of user that happened at before or earlier, from the start of
// its chain, and returns how many it deleted. The head's swept number
// moves on to the last one deleted, and the head is signed again only when
// it held, and the events deleted were the chain's start, each whole: so
// the sweep never vouches for a chain someone changed, and the change
// stays found once the events that showed it are gone. An Acknowledged
// head keeps its mark until the sweep moves past the entries that are not
// proven, which are then all gone.
func (l *SecurityLog) sweepAccount(ctx context.Context, q *storedb.Queries, user auth.UserID, before, most int64) (int64, error) {
	rows, err := q.SweepableSecurityEvents(ctx, storedb.SweepableSecurityEventsParams{
		UserID: int64(user), Before: before, Most: most,
	})
	if err != nil || len(rows) == 0 {
		return 0, err
	}
	stored, ok, err := headIn(ctx, q, user)
	if err != nil || !ok {
		return 0, err
	}
	check := auth.NewChainCheck(l.key, stored.head, stored.mac)
	for _, r := range rows {
		check.Next(linkOf(user, chainRow(r)))
	}
	through := rows[len(rows)-1].Seq
	next := stored.head
	// A number past the head is one someone added; the head never says
	// more were swept than it holds.
	next.Swept = max(next.Swept, min(auth.LogSeq(through), next.Seq))
	next.Acknowledged = next.Acknowledged && next.Swept == stored.head.Swept
	nextMAC := stored.mac
	if _, broken := check.Broken(); !broken {
		if nextMAC, err = l.key.Sign(next); err != nil {
			return 0, err
		}
	}
	if err := setHead(ctx, q, next, nextMAC); err != nil {
		return 0, err
	}
	n, err := q.DeleteSweptSecurityEvents(ctx, storedb.DeleteSweptSecurityEventsParams{UserID: int64(user), Through: through})
	if err != nil {
		return 0, err
	}
	return n, nil
}
