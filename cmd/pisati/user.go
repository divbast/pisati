// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"text/tabwriter"
	"time"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/config"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/explain"
	"github.com/divbast/pisati/internal/store"
	"github.com/divbast/pisati/internal/telemetry"
)

// userCmd is pisati user.
type userCmd struct {
	List          userListCmd          `cmd:"" help:"List every account: its username, role and state, and when it was made."`
	Show          userShowCmd          `cmd:"" help:"Show one account: its role and state, when it was made, and how it signs in."`
	Role          userRoleCmd          `cmd:"" help:"Give an account the role admin, trusted or user. The site's owner changes only with pisati user transfer-owner."`
	Disable       userDisableCmd       `cmd:"" help:"Turn an account off: it can no longer sign in, and every one of its sessions ends. The site's owner cannot be turned off."`
	Enable        userEnableCmd        `cmd:"" help:"Turn an account that was turned off on again, so that it can sign in."`
	TransferOwner userTransferOwnerCmd `cmd:"" help:"Make an active account the site's owner. The account that owned the site becomes an admin."`
}

// userListCmd is pisati user list.
type userListCmd struct{}

// userShowCmd is pisati user show.
type userShowCmd struct {
	Username string `arg:"" help:"The account's username."`
}

// userRoleCmd is pisati user role.
type userRoleCmd struct {
	Username string `arg:"" help:"The account's username."`
	Role     string `arg:"" help:"The role to give it: admin, trusted or user."`
}

// userDisableCmd is pisati user disable.
type userDisableCmd struct {
	Username string `arg:"" help:"The account's username."`
}

// userEnableCmd is pisati user enable.
type userEnableCmd struct {
	Username string `arg:"" help:"The account's username."`
}

// userTransferOwnerCmd is pisati user transfer-owner.
type userTransferOwnerCmd struct {
	Username string `arg:"" help:"The username of the account that is to own the site."`
}

// accountsState is the database in the state directory, open beside any
// pisati serve that runs on it, and the use cases the account and
// settings commands run on it.
type accountsState struct {
	db       *store.Store
	accounts *app.Accounts
	settings *app.Settings
}

// withAccounts reads the configuration, opens the database in the state
// directory, checks that its schema is this Pisati's, runs work on it,
// and closes it, until a second SIGTERM or SIGINT stops it at once. It
// takes no lock, so it works while pisati serve runs, as SQLite's
// write-ahead log lets two programs use one database. It never makes a
// database, nor changes one whose schema is not this Pisati's: with no
// database in the state directory, or one at another schema version, it
// refuses, saying what to run first.
func withAccounts(ctx context.Context, h Host, work func(*accountsState) error) error {
	return untilHalt(h, func() (err error) {
		st, err := openAccounts(ctx, h)
		if err != nil {
			return err
		}
		defer func() {
			err = errors.Join(err, st.db.Close())
		}()
		return work(st)
	})
}

// openAccounts is withAccounts' opening of the database: see there.
func openAccounts(ctx context.Context, h Host) (*accountsState, error) {
	cfg, _, err := loadConfig(ctx, h)
	if err != nil {
		return nil, err
	}
	path := store.DatabasePath(cfg.Storage.StateDir)
	// store.Open makes the database when there is none, so its absence is
	// looked for first.
	switch _, err := os.Lstat(path); {
	case errors.Is(err, fs.ErrNotExist):
		return nil, fmt.Errorf("there is no database at %s yet. Run pisati migrate, or start pisati serve once, then "+
			"try again", path)
	case err != nil:
		return nil, explain.New(err, "Pisati cannot read the database %s: %s", path, reason(err))
	}
	db, err := store.Open(ctx, path)
	if err != nil {
		return nil, err
	}
	st, err := useCases(ctx, h, db, cfg)
	if err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return st, nil
}

// The lines a database at another schema is refused with.
const (
	schemaOlderLine = "the database's schema is older than this Pisati's. Run pisati migrate, or start pisati serve " +
		"once, then try again"
	schemaNewerLine = "the database's schema is newer than this Pisati's, because a newer version of Pisati has " +
		"updated it. Run this command with that newer version"
)

// useCases checks the schema of db, then builds the use cases on it.
func useCases(ctx context.Context, h Host, db *store.Store, cfg config.Config) (*accountsState, error) {
	switch err := db.CheckSchema(ctx); {
	case errors.Is(err, store.ErrSchemaOlder):
		return nil, explain.New(err, "%s", schemaOlderLine)
	case errors.Is(err, store.ErrSchemaNewer):
		return nil, explain.New(err, "%s", schemaNewerLine)
	case err != nil:
		return nil, err
	}
	log := telemetry.NewLogger(h.Stderr, cfg.Log)
	sessions, err := app.NewSessions(db, h.Clock, h.Rand, cfg.Server.BaseURL, log)
	if err != nil {
		return nil, err
	}
	securityLog, err := app.NewSecurityLog(db, h.Clock, h.Rand)
	if err != nil {
		return nil, err
	}
	accounts, err := app.NewAccounts(app.AccountsDeps{Store: db, Sessions: sessions, Log: securityLog, Clock: h.Clock, Rand: h.Rand})
	if err != nil {
		return nil, err
	}
	settings, err := app.NewSettings(db)
	if err != nil {
		return nil, err
	}
	return &accountsState{db: db, accounts: accounts, settings: settings}, nil
}

// parseUsernameArg returns s, a username the command line gave, as a
// Username, or an error that says why no account has it.
func parseUsernameArg(s string) (account.Username, error) {
	u, err := account.ParseUsername(s)
	switch {
	case errors.Is(err, account.ErrUsernameLength):
		return account.Username{}, fmt.Errorf("%q is not a username, so no account has it: a username has 2 to 30 "+
			"characters", s)
	case errors.Is(err, account.ErrUsernameForm):
		return account.Username{}, fmt.Errorf("%q is not a username, so no account has it: a username holds only "+
			"the letters a to z, digits and single hyphens, not at the start or end", s)
	case errors.Is(err, account.ErrUsernameReserved):
		return account.Username{}, fmt.Errorf("no account has the username %s: Pisati keeps that name for itself", s)
	case err != nil:
		return account.Username{}, err
	}
	return u, nil
}

// notFound is the error for the username u, which no account has.
func notFound(u account.Username) error {
	return fmt.Errorf("there is no account with the username %s. Run pisati user list to see every account", u)
}

// lookup returns the account the command line names as s.
func (st *accountsState) lookup(ctx context.Context, s string) (account.Account, error) {
	u, err := parseUsernameArg(s)
	if err != nil {
		return account.Account{}, err
	}
	a, ok, err := st.accounts.Find(ctx, u)
	if err != nil {
		return account.Account{}, err
	}
	if !ok {
		return account.Account{}, notFound(u)
	}
	return a, nil
}

// madeLayout is how the commands write a time: as in 26 November 2026,
// 14:05 UTC.
const madeLayout = "2 January 2006, 15:04 UTC"

// when returns t as the commands write a time, in UTC.
func when(t time.Time) string {
	return t.UTC().Format(madeLayout)
}

// Run lists every account, one a line, under a line that names the
// columns.
func (userListCmd) Run(ctx context.Context, h Host) error {
	return withAccounts(ctx, h, func(st *accountsState) error {
		all, err := st.accounts.List(ctx)
		if err != nil {
			return err
		}
		if len(all) == 0 {
			_, err := io.WriteString(h.Stdout, "There are no accounts yet.\n")
			return err
		}
		tw := tabwriter.NewWriter(h.Stdout, 0, 0, 2, ' ', 0)
		if _, err := io.WriteString(tw, "Username\tRole\tState\tCreated\n"); err != nil {
			return err
		}
		for _, a := range all {
			if _, err := fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", a.Username, a.Role, a.State, when(a.Created)); err != nil {
				return err
			}
		}
		return tw.Flush()
	})
}

// held is whether an account holds a sign-in method, as pisati user show
// writes it.
type held bool

// String returns yes or no.
func (h held) String() string {
	if h {
		return "yes"
	}
	return "no"
}

// Run shows the account c names: its role and state, when it was made,
// and how many of each sign-in method it has, never a method itself.
func (c userShowCmd) Run(ctx context.Context, h Host) error {
	return withAccounts(ctx, h, func(st *accountsState) error {
		a, err := st.lookup(ctx, c.Username)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintf(h.Stdout, "Username: %s\nRole: %s\nState: %s\nCreated: %s\nPasskeys: %d\nPassword: %s\n"+
			"Authenticator app: %s\nLinked provider accounts: %d\n",
			a.Username, a.Role, a.State, when(a.Created), a.Methods.Passkeys, held(a.Methods.Password),
			held(a.Methods.TOTP), a.Methods.Providers)
		return err
	})
}

// Run gives the account c names the role c names.
func (c userRoleCmd) Run(ctx context.Context, h Host) error {
	return withAccounts(ctx, h, func(st *accountsState) error {
		u, err := parseUsernameArg(c.Username)
		if err != nil {
			return err
		}
		r, err := account.ParseRole(c.Role)
		if err != nil {
			return fmt.Errorf("%q is not a role. Give admin, trusted or user", c.Role)
		}
		err = st.accounts.SetRole(ctx, app.ActorOperatorCLI, u, r)
		switch {
		case errors.Is(err, account.ErrOwnerByTransfer) && r == account.RoleOwner:
			return fmt.Errorf("the owner's role is not given with pisati user role. To make %s the site's owner, run "+
				"pisati user transfer-owner %s", u, u)
		case errors.Is(err, account.ErrOwnerByTransfer):
			return fmt.Errorf("%s owns the site, so its role cannot be changed. Make another account the owner first, "+
				"with pisati user transfer-owner", u)
		case isNotFound(err):
			return notFound(u)
		case err != nil:
			return err
		}
		_, err = fmt.Fprintf(h.Stdout, "The account %s now has the role %s.\n", u, r)
		return err
	})
}

// isNotFound reports whether err is an *app.NotFound.
func isNotFound(err error) bool {
	_, ok := errors.AsType[*app.NotFound](err)
	return ok
}

// Run turns off the account c names.
func (c userDisableCmd) Run(ctx context.Context, h Host) error {
	return withAccounts(ctx, h, func(st *accountsState) error {
		u, err := parseUsernameArg(c.Username)
		if err != nil {
			return err
		}
		err = st.accounts.Disable(ctx, app.ActorOperatorCLI, u)
		switch {
		case errors.Is(err, app.ErrOwnerDisabled):
			return fmt.Errorf("%s owns the site, so it cannot be turned off. Make another account the owner first, "+
				"with pisati user transfer-owner, then turn %s off", u, u)
		case isNotFound(err):
			return notFound(u)
		case err != nil:
			return err
		}
		_, err = fmt.Fprintf(h.Stdout, "The account %s is now turned off. It cannot sign in, and its sessions have "+
			"ended.\n", u)
		return err
	})
}

// Run turns on again the account c names.
func (c userEnableCmd) Run(ctx context.Context, h Host) error {
	return withAccounts(ctx, h, func(st *accountsState) error {
		u, err := parseUsernameArg(c.Username)
		if err != nil {
			return err
		}
		err = st.accounts.Enable(ctx, app.ActorOperatorCLI, u)
		switch {
		case errors.Is(err, app.ErrAwaitingApproval):
			return fmt.Errorf("the account %s has applied to join, and its application is not approved yet. pisati "+
				"user enable turns on only an account that was turned off", u)
		case isNotFound(err):
			return notFound(u)
		case err != nil:
			return err
		}
		_, err = fmt.Fprintf(h.Stdout, "The account %s is now turned on. It can sign in again.\n", u)
		return err
	})
}

// Run makes the account c names the site's owner.
func (c userTransferOwnerCmd) Run(ctx context.Context, h Host) error {
	return withAccounts(ctx, h, func(st *accountsState) error {
		u, err := parseUsernameArg(c.Username)
		if err != nil {
			return err
		}
		// For the line below alone: TransferOwner finds the owner again, in
		// its transaction.
		before, owned, err := st.owner(ctx)
		if err != nil {
			return err
		}
		err = st.accounts.TransferOwner(ctx, app.ActorOperatorCLI, u)
		switch {
		case errors.Is(err, account.ErrNotActive):
			return fmt.Errorf("the account %s cannot own the site, because it is not active: an account that is "+
				"turned off, or waiting for its application to be approved, cannot. Choose an active account", u)
		case isNotFound(err):
			return notFound(u)
		case err != nil:
			return err
		}
		line := fmt.Sprintf("The account %s now owns the site.", u)
		if owned && before != u {
			line += fmt.Sprintf(" The account %s, which owned it before, is now an admin.", before)
		}
		_, err = fmt.Fprintln(h.Stdout, line)
		return err
	})
}

// owner returns the site's owner's username, or false when the site has
// no owner.
func (st *accountsState) owner(ctx context.Context) (account.Username, bool, error) {
	all, err := st.accounts.List(ctx)
	if err != nil {
		return account.Username{}, false, err
	}
	for _, a := range all {
		if a.Role == account.RoleOwner {
			return a.Username, true, nil
		}
	}
	return account.Username{}, false, nil
}
