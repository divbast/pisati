// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/admin"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// HistoryShown is how many entries a page of the panel's history shows.
const HistoryShown = 50

// adminChange is what the operator's log is told of each entry of the
// panel's history, once its change has committed: its kind, who made it
// and what it was made to, by their public IDs, and never a reason, a
// name or a value.
const adminChange = "admin change"

// commandLine is how the operator's log names the command line as who
// made a change.
const commandLine = "command-line"

// TargetKind is what an entry of the panel's history was made to: an
// account, a blog, a report, a setting, a server, an invite, a message,
// a page, or the site as a whole. String spells each as the database
// holds it. The zero TargetKind is none, which no entry has.
type TargetKind uint8

// The target kinds.
const (
	// TargetAccount is an account.
	TargetAccount TargetKind = iota + 1
	// TargetBlog is a blog.
	TargetBlog
	// TargetReport is a report another server sent.
	TargetReport
	// TargetSetting is one of the site's settings.
	TargetSetting
	// TargetServer is another server, by its host, on a federation list
	// or among the embed hosts.
	TargetServer
	// TargetInvite is an invite.
	TargetInvite
	// TargetMessage is a message to every account, or to one.
	TargetMessage
	// TargetPage is the About or the Privacy page.
	TargetPage
	// TargetSite is the site as a whole, as every account signed out.
	TargetSite
)

// String returns k as the database spells it, as in account; "" for the
// zero TargetKind and for any value that is not one of the constants.
func (k TargetKind) String() string {
	switch k {
	case TargetAccount:
		return "account"
	case TargetBlog:
		return "blog"
	case TargetReport:
		return "report"
	case TargetSetting:
		return "setting"
	case TargetServer:
		return "server"
	case TargetInvite:
		return "invite"
	case TargetMessage:
		return "message"
	case TargetPage:
		return "page"
	case TargetSite:
		return "site"
	}
	return ""
}

// EntryBy is who made a change the history records: the command line,
// or the admin, by Username and PublicID. Username is the zero Username
// for the command line, and once the admin's account is gone; PublicID is
// the zero PublicID for the command line.
type EntryBy struct {
	CommandLine bool
	Username    account.Username
	PublicID    account.PublicID
}

// EntryTarget is what a change the history records was made to: its
// Kind; its Name, as a username, a blog's name, a setting's key or a
// server's host, at the time of the change, "" for none and once the
// account or blog it names is gone; its PublicID, "" for none; and Exists,
// whether the account or blog the entry names is there still, false for
// an entry that names neither.
type EntryTarget struct {
	Kind     TargetKind
	Name     string
	PublicID string
	Exists   bool
	// user and blog are the rows of the account and blog the entry names,
	// 0 for none, by which the database finds them once they are gone.
	user auth.UserID
	blog int64
}

// Entry is one entry of the panel's history: when the change was made,
// by whom, of what kind, to what, with the old and new value of what it
// changed, each "" for none, and the reason given, if any.
type Entry struct {
	At       time.Time
	By       EntryBy
	Kind     admin.Kind
	Target   EntryTarget
	Old, New string
	Reason   admin.Reason
}

// HistoryPage is one page of the panel's history: its entries, newest
// first, HistoryShown at most, and Older, which Page takes as before to
// give the next page, 0 when there are no older entries.
type HistoryPage struct {
	Entries []Entry
	Older   int64
}

// accountTarget returns acct as an entry's target.
func accountTarget(acct account.Account) EntryTarget {
	return EntryTarget{
		Kind: TargetAccount, Name: acct.Username.String(), PublicID: acct.PublicID.String(), Exists: true, user: acct.ID,
	}
}

// AdminHistoryDeps is what NewAdminHistory builds AdminHistory from, each
// required: the store its entries are kept in; Clock; and Logger, the
// operator's log, which is told of each entry once its change commits.
type AdminHistoryDeps struct {
	Store  *store.Store
	Clock  func() time.Time
	Logger *slog.Logger
}

// AdminHistory keeps the panel's history: one entry for each change an
// admin makes in the panel, or the operator with the command line, each
// written in its change's transaction, so that a change that fails or
// changes nothing leaves none. Its methods are safe for concurrent use.
// The zero AdminHistory has no database: its methods return an error.
type AdminHistory struct {
	store  *store.Store
	clock  func() time.Time
	logger *slog.Logger
}

// NewAdminHistory returns the AdminHistory d describes, or an error naming
// each of d's fields that is missing.
func NewAdminHistory(d AdminHistoryDeps) (*AdminHistory, error) {
	if err := missingDeps("app.NewAdminHistory", "AdminHistoryDeps",
		depNeed{"Store", "a store that store.Open returned", d.Store.DB() == nil},
		depNeed{"Clock", "a clock", d.Clock == nil},
		depNeed{"Logger", "the operator's log", d.Logger == nil},
	); err != nil {
		return nil, err
	}
	return newAdminHistory(d.Store, d.Clock, d.Logger), nil
}

// newAdminHistory returns the AdminHistory of s, clock and logger, which
// a use case's constructor has checked, for its changes to record.
func newAdminHistory(s *store.Store, clock func() time.Time, logger *slog.Logger) *AdminHistory {
	return &AdminHistory{store: s, clock: clock, logger: logger}
}

// Made returns nil for an AdminHistory that NewAdminHistory made, and an
// error for any other, the zero AdminHistory and a nil one among them.
func (h *AdminHistory) Made() error {
	if h == nil || h.store == nil {
		return errors.New("app.AdminHistory was used without app.NewAdminHistory, " + bug)
	}
	return nil
}

// record writes e, made by by at the time begin gave it, through q, in
// the transaction of its change, and holds in ops the operator's record
// of it, written once the transaction commits. e's At and By are taken
// from by. A kind or a target kind that is none of the constants, and a
// by that begin did not give, are each a bug, and an error.
func (h *AdminHistory) record(ctx context.Context, q *storedb.Queries, ops *opLog, by changeBy, e Entry) error {
	kind, target := e.Kind.String(), e.Target.Kind.String()
	if kind == "" || target == "" {
		return fmt.Errorf("app.AdminHistory was given the kind %d and the target kind %d, %s", e.Kind, e.Target.Kind, bug)
	}
	who := commandLine
	p := storedb.InsertAdminHistoryParams{
		At: by.at.UnixMilli(), Kind: kind, TargetKind: target,
		TargetUser:   sql.NullInt64{Int64: int64(e.Target.user), Valid: e.Target.user > 0},
		TargetBlog:   sql.NullInt64{Int64: e.Target.blog, Valid: e.Target.blog > 0},
		TargetPublic: nullable(e.Target.PublicID), TargetName: nullable(e.Target.Name),
		OldValue: nullable(e.Old), NewValue: nullable(e.New), Reason: nullable(e.Reason.String()),
	}
	switch by.actor {
	case ActorOperatorCLI:
		p.ByKind = ActorOperatorCLI.String()
	case ActorAdmin:
		who = by.public.String()
		p.ByKind = ActorAdmin.String()
		p.ByUser = sql.NullInt64{Int64: int64(by.user), Valid: true}
		p.ByPublic = nullable(who)
	case ActorAccount:
		return fmt.Errorf("app.AdminHistory was given a change by the account itself, which it does not record, %s", bug)
	default:
		return fmt.Errorf("app.AdminHistory was given the actor %d, which it does not know, %s", by.actor, bug)
	}
	if err := q.InsertAdminHistory(ctx, p); err != nil {
		return fmt.Errorf("an entry of the admin history cannot be saved in the database: %w", err)
	}
	public := e.Target.PublicID
	ops.add(func(ctx context.Context) {
		h.logger.InfoContext(ctx, adminChange, "kind", kind, "by", who, "target", target, "target_id", public)
	})
	return nil
}

// Page returns the page of the history that s's admin asks for: the
// HistoryShown entries whose IDs come before before, newest first, or the
// newest for before 0, read in one read transaction. It returns
// panelAdmin's refusals of s. An entry holding what this Pisati does not
// write is an error.
func (h *AdminHistory) Page(ctx context.Context, s Session, before int64) (HistoryPage, error) {
	if err := h.Made(); err != nil {
		return HistoryPage{}, err
	}
	if before <= 0 {
		before = math.MaxInt64
	}
	var page HistoryPage
	err := h.store.InReadTx(ctx, func(q *storedb.Queries) error {
		if _, _, err := panelAdmin(ctx, q, s, h.clock()); err != nil {
			return err
		}
		rows, err := q.AdminHistoryBefore(ctx, storedb.AdminHistoryBeforeParams{Before: before, Batch: HistoryShown + 1})
		if err != nil {
			return fmt.Errorf("the admin history cannot be read from the database: %w", err)
		}
		if len(rows) > HistoryShown {
			rows = rows[:HistoryShown]
			page.Older = rows[HistoryShown-1].ID
		}
		page.Entries = make([]Entry, 0, len(rows))
		for _, r := range rows {
			e, err := entryOf(r)
			if err != nil {
				return err
			}
			page.Entries = append(page.Entries, e)
		}
		return nil
	})
	if err != nil {
		return HistoryPage{}, err
	}
	return page, nil
}

// entryOf returns the Entry a row of AdminHistoryBefore holds, or an
// error when it holds what this Pisati does not write.
func entryOf(r storedb.AdminHistoryBeforeRow) (Entry, error) {
	var errs []error
	kind, ok := admin.ParseKind(r.Kind)
	if !ok {
		errs = append(errs, errors.New("its kind is not one Pisati writes"))
	}
	target, err := parseSpelt(r.TargetKind, TargetAccount, "a target kind")
	if err != nil {
		errs = append(errs, err)
	}
	by, err := entryByOf(r)
	if err != nil {
		errs = append(errs, err)
	}
	reason, err := admin.NewReason(r.Reason.String)
	if err != nil {
		errs = append(errs, err)
	}
	if err := errors.Join(errs...); err != nil {
		return Entry{}, fmt.Errorf("an entry of the admin history in the database cannot be read: %w", err)
	}
	return Entry{
		At: time.UnixMilli(r.At).UTC(), By: by, Kind: kind,
		Target: EntryTarget{
			Kind: target, Name: r.TargetName.String, PublicID: r.TargetPublic.String, Exists: r.UserExists || r.BlogExists,
		},
		Old: r.OldValue.String, New: r.NewValue.String, Reason: reason,
	}, nil
}

// entryByOf returns who made the change of r, or an error when r holds
// what this Pisati does not write.
func entryByOf(r storedb.AdminHistoryBeforeRow) (EntryBy, error) {
	actor, err := parseActor(r.ByKind)
	if err != nil {
		return EntryBy{}, err
	}
	switch actor {
	case ActorOperatorCLI:
		return EntryBy{CommandLine: true}, nil
	case ActorAdmin:
	case ActorAccount:
		return EntryBy{}, errors.New("it is by an account, which the history never records")
	}
	public, err := parsePublicID(r.ByPublic.String)
	if err != nil {
		return EntryBy{}, err
	}
	by := EntryBy{PublicID: public}
	if r.ByUsername.Valid {
		if by.Username, err = account.ParseUsername(r.ByUsername.String); err != nil {
			return EntryBy{}, err
		}
	}
	return by, nil
}

// Sweep deletes every entry of the history made admin.HistoryKept or
// more before now, the oldest first, rowBatch in each write transaction,
// and returns how many it deleted. On an error it returns the error and
// how many it had deleted before it.
func (h *AdminHistory) Sweep(ctx context.Context) (int, error) {
	if err := h.Made(); err != nil {
		return 0, err
	}
	before := h.clock().Add(-admin.HistoryKept).UnixMilli()
	n, err := sweepInBatches(ctx, h.store, func(ctx context.Context, q *storedb.Queries, _ *opLog) (int64, error) {
		return q.SweepAdminHistory(ctx, storedb.SweepAdminHistoryParams{Before: before + 1, Batch: rowBatch})
	})
	if err != nil {
		return n, fmt.Errorf("the admin history past its time cannot be deleted from the database: %w", err)
	}
	return n, nil
}
