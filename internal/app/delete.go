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
	"github.com/pisati-platform/pisati/internal/core/admin"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// accountDeleted is the operator's record of an account deleted, with its
// public ID and who asked, by, and never its username: the record is the
// one trace the deletion leaves, beside the username's tombstone.
const accountDeleted = "account deleted at once, with everything it held. Its username stays reserved, so that " +
	"no other account can take it"

// deletedBy returns who asked for a deletion, as the operator's record of
// it says: the account's own user, for ActorAccount, and the operator,
// for ActorOperatorCLI; false for any other Actor, which is a bug.
func deletedBy(by Actor) (string, bool) {
	switch by {
	case ActorAccount:
		return "the account's own user, on its delete page", true
	case ActorOperatorCLI:
		return "the operator, with pisati user delete", true
	case ActorAdmin:
		return "an admin of the site, in the admin panel", true
	}
	return "", false
}

// DeleteRequest is who asks for an account to be deleted:
// *DeleteBySession, the account's own user, signed in;
// *DeleteByOperator, the site's operator, with the CLI; or
// *DeleteByAdmin, an admin of the site, in the admin panel. Each is a
// pointer type, so a value of the struct alone is no DeleteRequest.
//
//sumtype:decl
type DeleteRequest interface {
	deleteRequest()
}

// DeleteBySession is the account's own user asking, in Session, which
// must be a full session that stepped up within auth.StepUpWindow, with
// Typed, the username as it was typed to confirm, trimmed at the edge,
// which must be the account's own, in any case of its letters.
type DeleteBySession struct {
	Session Session
	Typed   string
}

// DeleteByOperator is the operator asking, with the CLI, for the account
// Username.
type DeleteByOperator struct {
	Username account.Username
}

// DeleteByAdmin is an admin of the site asking, in the admin panel, with
// Session, as ByAdmin is checked, for the account Username, with Typed,
// the username as it was typed to confirm, trimmed at the edge, which
// must be that account's, in any case of its letters.
type DeleteByAdmin struct {
	Session  Session
	Username account.Username
	Typed    string
}

func (*DeleteBySession) deleteRequest()  {}
func (*DeleteByOperator) deleteRequest() {}
func (*DeleteByAdmin) deleteRequest()    {}

// Each variant is a DeleteRequest as a pointer, and only as one.
var (
	_ DeleteRequest = (*DeleteBySession)(nil)
	_ DeleteRequest = (*DeleteByOperator)(nil)
	_ DeleteRequest = (*DeleteByAdmin)(nil)
)

// Delete deletes the account r names, at once, in one write
// transaction: the account's row, and with it, by the database's
// cascades, every row it holds (its sign-in methods, its provider link,
// the browsers it signed in from, its sessions, whose cookies the
// database then knows as sessions that ended, its flows, notices and
// security log with its chain, the invites it made, whose accounts keep
// theirs, and its blogs, with their CSS, posts, revisions, working
// renders, slugs, tags and share links); its username and its blogs'
// names, kept as tombstones, so that no account or blog takes them again;
// and the time the site's pages changed, as its blogs leave the reader
// and the sitemap; and the actor of each of its blogs departs (depart):
// its address answers as gone, and a blog on the fediverse sends its
// followers its Delete. Once it commits, the operator's log gets one record,
// at info, naming the account by its public ID and who asked, never by
// its username. It returns:
//   - for a *DeleteBySession, sensitive's errors, and *UnauthenticatedError
//     for an account gone meanwhile;
//   - for a *DeleteByOperator, *NotFoundError when no account has the name;
//   - for a *DeleteByAdmin, ByAdmin's refusals, judged before anything
//     else, of admin.ActAccount on the account, and *NotFoundError when no
//     account has the name;
//   - for either, a *ConflictError wrapping account.ErrOwnerCannotDelete
//     for the site's owner, as account.CanDelete says, whatever was typed,
//     so that its page always says why;
//   - for a *DeleteBySession or a *DeleteByAdmin of any other account,
//     *InvalidError of FieldUsername with Mismatch when Typed, read as a
//     username, with A to Z as a to z, is not the account's;
//   - for either, ErrSearchIndexStale while the words search index was
//     made by another version of Pisati and is not rebuilt yet, as the
//     account's posts take their search documents with them.
//
// Each refusal deletes nothing.
//
// A nil r, or a variant that is nil or names no account, is a bug, and an
// error that changes nothing.
func (a *Accounts) Delete(ctx context.Context, r DeleteRequest) error {
	if err := a.Made(); err != nil {
		return err
	}
	d, err := a.deletionOf(ctx, r)
	if err != nil {
		return err
	}
	asked, known := deletedBy(d.by)
	if d.find == nil || !known {
		return fmt.Errorf("app.Accounts.Delete was given %T, which names no account to delete, %s", r, bug)
	}
	return inSQLTx(ctx, a.store, func(tx *sql.Tx, q *storedb.Queries, ops *opLog) error {
		now := a.clock()
		acct, who, err := d.judge(ctx, q, now)
		if err != nil {
			return err
		}
		// Written while the account is there, which the deletion then
		// leaves known by its public ID alone.
		if d.changer != nil {
			if err := a.history.record(ctx, q, ops, who, Entry{
				Kind: admin.KindAccountDeleted, Target: accountTarget(acct),
			}); err != nil {
				return err
			}
		}
		// The account's posts take their search documents with them.
		if err := searchIndexCurrent(ctx, q); err != nil {
			return err
		}
		if err := accountDeletedTombstones(ctx, q, acct); err != nil {
			return err
		}
		if err := departAccount(ctx, tx, q, a.jobs, int64(acct.ID), now); err != nil {
			return err
		}
		switch n, err := q.DeleteUser(ctx, int64(acct.ID)); {
		case err != nil:
			return fmt.Errorf("the account cannot be deleted from the database: %w", err)
		case n != 1:
			return fmt.Errorf("deleting the account %d, which the transaction read, deleted %d rows of users, not 1, %s",
				acct.ID, n, bug)
		}
		if err := eraseOrphans(ctx, q); err != nil {
			return err
		}
		// Its blogs leave the reader and the sitemap, which no post's time
		// left there shows.
		if err := siteChanged(ctx, q, now); err != nil {
			return err
		}
		public := acct.PublicID.String()
		ops.add(func(ctx context.Context) {
			a.logger.InfoContext(ctx, accountDeleted, "account", public, "by", asked)
		})
		return nil
	})
}

// accountDeletion is how Delete goes about the account a DeleteRequest
// names: who asked, and, for a change the panel and the command line
// share, as which Changer, nil for the account's own user; how it finds
// the account at a time, nil for a request that names none; and how it
// judges what the request typed, once the account may be deleted.
type accountDeletion struct {
	by        Actor
	changer   Changer
	find      func(*storedb.Queries, time.Time) (account.Account, error)
	confirmed func(account.Account) error
}

// judge returns the account d names, through q at now, and who d's
// changer is, the zero changeBy for none, once it may be deleted: by d's
// changer, if any, then as accountDeletable says, the owner first,
// whatever was typed, then as d confirms what was typed.
func (d accountDeletion) judge(ctx context.Context, q *storedb.Queries, now time.Time) (account.Account, changeBy,
	error,
) {
	acct, err := d.find(q, now)
	if err != nil {
		return account.Account{}, changeBy{}, err
	}
	var who changeBy
	if d.changer != nil {
		if who, err = begin(ctx, q, d.changer, now, admin.ActAccount, accountOn(d.changer, acct)); err != nil {
			return account.Account{}, changeBy{}, err
		}
	}
	if err := accountDeletable(acct); err != nil {
		return account.Account{}, changeBy{}, err
	}
	if err := d.confirmed(acct); err != nil {
		return account.Account{}, changeBy{}, err
	}
	return acct, who, nil
}

// deletionOf returns how Delete goes about the account r names, and
// sensitive's errors for a *DeleteBySession. A variant that is nil or
// names no account gives an accountDeletion with no find.
func (a *Accounts) deletionOf(ctx context.Context, r DeleteRequest) (accountDeletion, error) {
	// A request that types nothing is confirmed as it is.
	d := accountDeletion{confirmed: func(account.Account) error { return nil }}
	switch r := r.(type) {
	case *DeleteBySession:
		if r == nil {
			return d, nil
		}
		return a.deletionBySession(ctx, r)
	case *DeleteByOperator:
		if r == nil || r.Username == (account.Username{}) {
			return d, nil
		}
		return a.deletionByOperator(ctx, r), nil
	case *DeleteByAdmin:
		if r == nil || r.Username == (account.Username{}) {
			return d, nil
		}
		return a.deletionByAdmin(ctx, r), nil
	}
	return d, nil
}

// deletionBySession returns how Delete goes about the account of the
// session of r, which asks for a step-up and the account's username typed.
func (a *Accounts) deletionBySession(ctx context.Context, r *DeleteBySession) (accountDeletion, error) {
	if err := sensitive(r.Session, a.clock()); err != nil {
		return accountDeletion{}, err
	}
	user, _ := r.Session.User()
	return accountDeletion{
		by: ActorAccount,
		find: func(q *storedb.Queries, _ time.Time) (account.Account, error) {
			acct, ok, err := accountIn(ctx, q, a.ways, user)
			switch {
			case err != nil:
				return account.Account{}, err
			case !ok:
				return account.Account{}, &UnauthenticatedError{}
			}
			return acct, nil
		},
		confirmed: typedAs(r.Typed),
	}, nil
}

// typedAs returns how a deletion judges typed, the username as it was
// typed to confirm: *InvalidError of FieldUsername with Mismatch when it is
// not the account's, read as a username, with A to Z as a to z.
func typedAs(typed string) func(account.Account) error {
	u, err := account.ParseUsername(typed)
	mismatch := err != nil
	return func(acct account.Account) error {
		if mismatch || u != acct.Username {
			return &InvalidError{Field: FieldUsername, Reason: Mismatch}
		}
		return nil
	}
}

// deletionByOperator returns how Delete goes about the account r names
// by its username, which types nothing.
func (a *Accounts) deletionByOperator(ctx context.Context, r *DeleteByOperator) accountDeletion {
	return accountDeletion{
		by: ActorOperatorCLI, changer: ByOperator{}, find: a.findNamed(ctx, ByOperator{}, r.Username),
		confirmed: func(account.Account) error { return nil },
	}
}

// deletionByAdmin returns how Delete goes about the account r names by
// its username, which asks for the username typed.
func (a *Accounts) deletionByAdmin(ctx context.Context, r *DeleteByAdmin) accountDeletion {
	by := ByAdmin{Session: r.Session}
	return accountDeletion{
		by: ActorAdmin, changer: by, find: a.findNamed(ctx, by, r.Username), confirmed: typedAs(r.Typed),
	}
}

// findNamed returns how a deletion by by finds the account u: missing's
// answer when there is none.
func (a *Accounts) findNamed(ctx context.Context, by Changer, u account.Username) func(*storedb.Queries,
	time.Time) (account.Account, error) {
	return func(q *storedb.Queries, now time.Time) (account.Account, error) {
		acct, ok, err := a.find(ctx, q, u)
		switch {
		case err != nil:
			return account.Account{}, err
		case !ok:
			return account.Account{}, missing(ctx, q, by, now)
		}
		return acct, nil
	}
}

// accountDeletable returns nil when acct may be deleted; a *ConflictError
// wrapping account.ErrOwnerCannotDelete for the site's owner; and any
// other refusal of account.CanDelete.
func accountDeletable(acct account.Account) error {
	if err := account.CanDelete(acct); errors.Is(err, account.ErrOwnerCannotDelete) {
		return fmt.Errorf("%w: %w", &ConflictError{}, err)
	} else if err != nil {
		return fmt.Errorf("the account cannot be deleted: %w", err)
	}
	return nil
}

// accountDeletedTombstones keeps, through q, the username of the deleted
// account acct as a tombstone, then its blogs' names, which the deletion
// takes with it: its own blog's name is its username, kept once.
func accountDeletedTombstones(ctx context.Context, q *storedb.Queries, acct account.Account) error {
	if err := q.InsertUsernameTombstone(ctx, acct.Username.String()); err != nil {
		return fmt.Errorf("the deleted account's username cannot be kept as a tombstone: %w", err)
	}
	if err := q.InsertBlogNameTombstones(ctx, int64(acct.ID)); err != nil {
		return fmt.Errorf("the deleted account's blog names cannot be kept as tombstones: %w", err)
	}
	return nil
}
