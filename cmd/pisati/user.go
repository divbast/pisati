// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	coresite "github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/explain"
	"github.com/pisati-platform/pisati/internal/jobs"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/telemetry"
)

// userCmd is pisati user.
type userCmd struct {
	Create         userCreateCmd         `cmd:"" help:"Make an account, and print a one-time link that sets it up, for you to give to its user. The link works once, for 24 hours. The account has no way to sign in until its user uses the link."`
	Reset          userResetCmd          `cmd:"" help:"Reset how an account signs in, and print a one-time link that sets it up again, for you to give to its user. Without --methods, only the password is reset, and the account keeps its authenticator app and its passkeys. Without --now, nothing changes until the link is used: until then, every way the account signs in now keeps working. With --now, the reset happens at once: every session of the account ends, and what was reset stops working. Use --now when you think someone else can sign in to the account."`
	List           userListCmd           `cmd:"" help:"List every account: its username, role and state, and when it was made."`
	Show           userShowCmd           `cmd:"" help:"Show one account: its role and state, when it was made, and how it signs in."`
	Role           userRoleCmd           `cmd:"" help:"Give an account the role admin, trusted or user. The site's owner changes only with pisati user transfer-owner."`
	Disable        userDisableCmd        `cmd:"" help:"Turn an account off: it can no longer sign in, and every one of its sessions ends. The site's owner cannot be turned off."`
	Enable         userEnableCmd         `cmd:"" help:"Turn an account that was turned off on again, so that it can sign in."`
	TransferOwner  userTransferOwnerCmd  `cmd:"" help:"Make an active account the site's owner. The account that owned the site becomes an admin."`
	SignOut        userSignOutCmd        `cmd:"" help:"Sign an account out everywhere: end every one of its sessions, and forget each browser it signed in from. With --all instead of a username, sign every account out."`
	AcknowledgeLog userAcknowledgeLogCmd `cmd:"" help:"Accept that an account's security log was changed outside Pisati, once you know why. Its entries up to now stay, marked as not proven. The log is proven again from a new entry on, and the daily warning stops. With --all instead of a username, do this for every account whose log was changed."`
	Delete         userDeleteCmd         `cmd:"" help:"Delete an account at once, with everything it holds: its ways to sign in, its sessions, its security log, and the invites it made. This cannot be undone. Its username stays reserved, so no account can take it again. The site's owner cannot be deleted: make another account the owner first, with pisati user transfer-owner."`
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

// userSignOutCmd is pisati user sign-out.
type userSignOutCmd struct {
	Username string `arg:"" optional:"" help:"The account's username."`
	All      bool   `help:"Sign every account out, rather than one."`
}

// userAcknowledgeLogCmd is pisati user acknowledge-log.
type userAcknowledgeLogCmd struct {
	Username string `arg:"" optional:"" help:"The account's username."`
	All      bool   `help:"Do this for every account whose log was changed, rather than one."`
}

// userDeleteCmd is pisati user delete.
type userDeleteCmd struct {
	Username string `arg:"" help:"The account's username."`
}

// Validate refuses a command line that names no account and no --all, or
// both, before anything runs.
func (c userSignOutCmd) Validate() error {
	switch {
	case c.All && c.Username != "":
		return errors.New("give the username of one account, or --all, but not both")
	case !c.All && c.Username == "":
		return errors.New("give the username of the account to sign out, or --all to sign every account out")
	}
	return nil
}

// Validate refuses a command line as userSignOutCmd's does.
func (c userAcknowledgeLogCmd) Validate() error {
	switch {
	case c.All && c.Username != "":
		return errors.New("give the username of one account, or --all, but not both")
	case !c.All && c.Username == "":
		return errors.New("give the username of the account whose security log to acknowledge, or --all for every " +
			"account whose log was changed")
	}
	return nil
}

// accountsState is the database in the state directory, open beside any
// pisati serve that runs on it, and the use cases the account, invite,
// sign-up and settings commands run on it.
type accountsState struct {
	db       *store.Store
	accounts *app.Accounts
	settings *app.Settings
	signups  *app.Signups
	invites  *app.Invites
	// fed holds the site's federation switches, its lists and its keys.
	fed *app.Federation
	// jobs queues the jobs a command's change causes, for a command that
	// may queue one (withQueueingAccounts); nil for any other.
	jobs app.Jobs
	// admin queues the messages the operator sends to the accounts, for
	// a command that needs it (queuesMail); nil for any other.
	admin *app.AdminMail
	// base is the site's base URL, which a one-time link is at.
	base config.BaseURL
	// log is the operator's log, on stderr, as log.format and log.level
	// say.
	log *slog.Logger
	// mode is the site's mode, site.mode, which the settings it lets
	// change are checked against, and modeFrom where it was given.
	mode     coresite.Mode
	modeFrom config.Given
	// mail says whether the site sends mail, as pisati settings show
	// words it: on, with the relay and how it is secured, or off.
	mail string
	// gopher says whether the site serves Gopher, as pisati settings
	// show words it: on, with its address and contact, or off.
	gopher string
}

// jobsNeed is whether a command queues jobs, and so needs the jobs
// Client, which only such a command builds; and whether it needs the
// secrets pisati serve makes at its first start. A command that needs
// them is refused on a database no serve has used, as serveFirstLine
// says, before anything is made.
type jobsNeed uint8

// The needs.
const (
	// queuesNone is a command that queues no job and needs no secret of
	// serve's.
	queuesNone jobsNeed = iota
	// queuesNoneAfterServe is a command that queues no job but needs the
	// secrets serve makes: turning an account off or on.
	queuesNoneAfterServe
	// queuesJobs is a command that may queue a job, and so needs the
	// secrets serve makes: a change of role or of the site's owner, a
	// key's rotation, an account's deletion, or a change of the hosts
	// posts may embed from.
	queuesJobs
	// queuesMail is a command that queues the jobs of mail alone, and
	// needs the secrets serve makes: pisati mail users.
	queuesMail
)

// withAccounts reads the configuration, opens the database in the state
// directory, checks that its schema is this Pisati's, runs work on it,
// and closes it, until a second SIGTERM or SIGINT stops it at once. It
// takes no lock, so it works while pisati serve runs, as SQLite's
// write-ahead log lets two programs use one database. It never makes a
// database, nor changes one whose schema is not this Pisati's: with no
// database in the state directory, or one at another schema version, it
// refuses, saying what to run first.
func withAccounts(ctx context.Context, h Host, work func(*accountsState) error) error {
	return withAccountsFor(ctx, h, queuesNone, work)
}

// withQueueingAccounts is withAccounts for a command that may queue a
// job, whose accounts queue it with the jobs Client newJobs builds. It
// needs the secrets pisati serve makes at its first start.
func withQueueingAccounts(ctx context.Context, h Host, work func(*accountsState) error) error {
	return withAccountsFor(ctx, h, queuesJobs, work)
}

// withServedAccounts is withAccounts for a command that queues no job but
// needs the secrets pisati serve makes at its first start.
func withServedAccounts(ctx context.Context, h Host, work func(*accountsState) error) error {
	return withAccountsFor(ctx, h, queuesNoneAfterServe, work)
}

// withAccountsFor is withAccounts, building the jobs Client when need
// says so.
func withAccountsFor(ctx context.Context, h Host, need jobsNeed, work func(*accountsState) error) error {
	return untilHalt(h, func() (err error) {
		st, err := openAccounts(ctx, h, need)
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
func openAccounts(ctx context.Context, h Host, need jobsNeed) (*accountsState, error) {
	cfg, creds, err := loadConfig(ctx, h)
	if err != nil {
		return nil, err
	}
	path := store.DatabasePath(cfg.Storage.StateDir)
	if err := databaseThere(path); err != nil {
		return nil, err
	}
	db, err := openThere(ctx, path)
	if err != nil {
		return nil, err
	}
	st, err := useCases(ctx, h, db, cfg, creds, need)
	if err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return st, nil
}

// openThere opens the database at path, which databaseThere has found
// there, and never creates one, not even with its first connection. Had
// the database gone since, the error says so, as databaseThere does.
func openThere(ctx context.Context, path string) (*store.Store, error) {
	db, err := store.Open(ctx, path, store.Existing())
	if errors.Is(err, fs.ErrNotExist) {
		if gone := databaseThere(path); gone != nil {
			return nil, gone
		}
	}
	return db, err
}

// databaseThere returns nil when path, followed through any symbolic
// link, is a regular file at least as long as the 100 bytes every SQLite
// database starts with, as /healthz checks too; and otherwise an error
// that says what is there, and that storage.state_dir may name the wrong
// directory. store.Open would make a database at a path that holds none,
// or in an empty file, which these commands never do: a database is made
// only by pisati migrate or pisati serve.
func databaseThere(path string) error {
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("there is no database at %s. Check that %s names Pisati's state directory. If it does, run "+
			"pisati migrate, or start pisati serve once, then try again", path, stateDirSetting)
	case err != nil:
		return explain.New(err, "Pisati cannot read the database %s: %s", path, reason(err))
	case !info.Mode().IsRegular():
		return fmt.Errorf("%s is not a file, so it holds no database. Check that %s names Pisati's state directory",
			path, stateDirSetting)
	case info.Size() < sqliteHeaderBytes:
		return fmt.Errorf("the file %s holds no database: it is shorter than the 100 bytes that every SQLite database "+
			"starts with. Check that %s names Pisati's state directory. If it does, restore your last backup with "+
			"pisati restore", path, stateDirSetting)
	}
	return nil
}

// sqliteHeaderBytes is how long the header that starts every SQLite
// database is.
const sqliteHeaderBytes = 100

// The lines a database at another schema is refused with.
const (
	schemaOlderLine = "the database's schema is older than this Pisati's. Run pisati migrate, or start pisati serve " +
		"once, then try again"
	schemaNewerLine = "the database's schema is newer than this Pisati's, because a newer version of Pisati has " +
		"updated it. Run this command with that newer version"
)

// serveFirstLine refuses a command that needs the secrets pisati serve
// makes at its first start, on a database no serve has used.
const serveFirstLine = "nothing was changed. Start pisati serve once first: it makes the site's secrets"

// useCases checks the schema of db, and, when need is not queuesNone,
// that pisati serve has made the site's secrets, then builds the use
// cases on it, with the key the security log is chained under, which
// accountsLogKey loads from the credentials creds holds, or the state
// directory; and, when need is queuesJobs, the jobs Client the accounts
// queue jobs with.
func useCases(ctx context.Context, h Host, db *store.Store, cfg config.Config, creds fs.FS, need jobsNeed) (*accountsState,
	error,
) {
	if err := useCasesCheck(ctx, db, need); err != nil {
		return nil, err
	}
	log := telemetry.NewLogger(h.Stderr, cfg.Log)
	ways := signInWays(cfg)
	sessions, err := app.NewSessions(db, h.Clock, h.Rand, cfg.Server.BaseURL, ways, log)
	if err != nil {
		return nil, err
	}
	logKey, keyring, err := accountsLogKey(ctx, h, db, cfg, creds, log)
	if err != nil {
		return nil, err
	}
	client, built, err := commandJobs(ctx, h, db, keyring, cfg, need, log)
	if err != nil {
		return nil, err
	}
	// A nil queue, not a nil Client, for a command with none.
	var queue app.Jobs
	if built {
		queue = client
	}
	// The mail a command's change sends waits in the outbox: a command
	// with no jobs Client leaves it to the next sweep of pisati serve.
	_, mailOn := cfg.SMTP.Host.Get()
	securityLog, err := commandSecurityLog(db, queue, mailOn, logKey, cfg, h, log)
	if err != nil {
		return nil, err
	}
	core, err := newCore(h.Clock, cfg.Site.Mode)
	if err != nil {
		return nil, err
	}
	accounts, err := app.NewAccounts(app.AccountsDeps{
		Store: db, Sessions: sessions, Log: securityLog, Clock: h.Clock, Rand: h.Rand, Logger: log, Provider: cfg.OIDC,
		Ways: ways, Jobs: queue, Core: core, Mode: cfg.Site.Mode,
	})
	if err != nil {
		return nil, err
	}
	settings, err := app.NewSettings(db, h.Clock, log, cfg.Site.Mode, cfg.Server.BaseURL)
	if err != nil {
		return nil, err
	}
	signups, err := app.NewSignups(app.SignupDeps{
		Store: db, Accounts: accounts, Sessions: sessions, Logger: log, Clock: h.Clock, Mode: cfg.Site.Mode,
	})
	if err != nil {
		return nil, err
	}
	invites, err := app.NewInvites(app.InvitesDeps{Store: db, Logger: log, Clock: h.Clock, Rand: h.Rand, Mode: cfg.Site.Mode})
	if err != nil {
		return nil, err
	}
	fed, err := app.NewFederation(app.FederationDeps{
		Store: db, Keyring: keyring, Clock: h.Clock, Rand: h.Rand, Log: log, Base: cfg.Server.BaseURL, Mode: cfg.Site.Mode,
	})
	if err != nil {
		return nil, err
	}
	var admin *app.AdminMail
	if need == queuesMail {
		admin, err = app.NewAdminMail(app.AdminMailDeps{
			On: mailOn, Store: db, Jobs: queue, Clock: h.Clock, Rand: h.Rand, Log: log,
		})
		if err != nil {
			return nil, err
		}
	}
	return &accountsState{
		db: db, admin: admin, accounts: accounts, settings: settings, signups: signups, invites: invites, fed: fed, jobs: queue,
		base: cfg.Server.BaseURL, log: log, mode: cfg.Site.Mode, modeFrom: cfg.Site.ModeFrom, mail: mailLine(cfg.SMTP), gopher: gopherLine(cfg.Gopher),
	}, nil
}

// useCasesCheck refuses a command on db when db's schema is not this
// Pisati's, or, when need is not queuesNone, when pisati serve has not
// made the site's secrets. It runs before the main key and the security
// log's key are loaded, which a command makes when there are none, so
// that a refused command makes nothing.
func useCasesCheck(ctx context.Context, db *store.Store, need jobsNeed) error {
	switch err := db.CheckSchema(ctx); {
	case errors.Is(err, store.ErrSchemaOlder):
		return explain.New(err, "%s", schemaOlderLine)
	case errors.Is(err, store.ErrSchemaNewer):
		return explain.New(err, "%s", schemaNewerLine)
	case err != nil:
		return err
	}
	if need == queuesNone {
		return nil
	}
	made, err := app.PepperMade(ctx, db)
	if err != nil {
		return err
	}
	if !made {
		return explain.New(nil, "%s", serveFirstLine)
	}
	return nil
}

// commandJobs returns the jobs Client a command that need says queues a
// job builds, and whether it builds one: with the real workers, those that
// send activities among them, for which the renderer compiles Temml,
// once; or with the mail's alone, for a command that queues mail.
func commandJobs(ctx context.Context, h Host, db *store.Store, keyring *crypto.Keyring, cfg config.Config,
	need jobsNeed, log *slog.Logger,
) (*jobs.Client, bool, error) {
	var (
		client *jobs.Client
		err    error
	)
	switch need {
	case queuesMail:
		client, err = newMailJobs(db, keyring, cfg, h, log)
	case queuesJobs:
		client, err = newCommandJobs(ctx, h, db, keyring, cfg, log)
	case queuesNone, queuesNoneAfterServe:
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return client, client != nil, nil
}

// newCommandJobs returns the jobs Client with the real workers, those
// that send activities among them: the renderer compiles Temml, once.
func newCommandJobs(ctx context.Context, h Host, db *store.Store, keyring *crypto.Keyring, cfg config.Config,
	log *slog.Logger,
) (*jobs.Client, error) {
	renderer, err := newRenderer(db, h.Clock, log, cfg.Site.Mode)
	if err != nil {
		return nil, err
	}
	snd, err := newSenders(ctx, db, keyring, renderer, cfg, h, log, h.Clock())
	if err != nil {
		return nil, err
	}
	_, mailOn := cfg.SMTP.Host.Get()
	return newJobs(db, keyring, renderer, cfg.Server.BaseURL, mailOn, h, log, snd.register)
}

// commandSecurityLog returns the security log a command records its
// changes in, under logKey, with its mail queued in the outbox through
// queue, sent while mailOn.
func commandSecurityLog(db *store.Store, queue app.Jobs, mailOn bool, logKey auth.LogKey, cfg config.Config, h Host,
	log *slog.Logger,
) (*app.SecurityLog, error) {
	mailQueue, err := app.NewMailQueue(app.MailQueueDeps{On: mailOn, Store: db, Jobs: queue, Clock: h.Clock, Log: log})
	if err != nil {
		return nil, err
	}
	return app.NewSecurityLog(app.SecurityLogDeps{
		Store: db, Key: logKey, Clock: h.Clock, Rand: h.Rand, Logger: log, Provider: providerName(cfg), Mail: mailQueue,
	})
}

// accountsLogKey returns the key the security log in db is chained
// under, and the keyring that seals it, as serve loads them: with the main key from where cfg says it is,
// in creds or the state directory, the keyring it opens, and the key the
// keyring seals, made when there is none, as on a database that pisati
// migrate made and no pisati serve has used. A main key that Pisati
// generates, and that is not in the state directory yet, is made under
// the state directory's lock, as serve makes it, so that it is never made
// twice: a pisati serve holding the lock is refused as lockState says.
// A database that holds data keys already gets no key generated: the
// command is refused, as noMainKeyLine says.
// log takes the warnings loading the main key gives.
func accountsLogKey(ctx context.Context, h Host, db *store.Store, cfg config.Config, creds fs.FS, log *slog.Logger) (_ auth.LogKey,
	_ *crypto.Keyring, err error,
) {
	dir, src := cfg.Storage.StateDir, cfg.Keys.MainKey
	lock, err := lockForNewMainKey(ctx, db, dir, src)
	if err != nil {
		return auth.LogKey{}, nil, err
	}
	defer func() {
		err = errors.Join(err, lock.Release())
	}()
	key, origin, err := loadMainKey(ctx, src, creds, dir, log)
	if err != nil {
		return auth.LogKey{}, nil, err
	}
	keyring, err := openKeyring(ctx, db, dir, src, key, origin)
	if err != nil {
		return auth.LogKey{}, nil, err
	}
	logKey, err := app.LoadLogKey(ctx, db, keyring, h.Rand)
	if err != nil {
		return auth.LogKey{}, nil, err
	}
	return logKey, keyring, nil
}

// lockForNewMainKey returns the state directory's lock when Pisati is to
// generate the main key from src and it is not in dir yet, and the zero
// Lock, which releases nothing, otherwise.
func lockForNewMainKey(ctx context.Context, db *store.Store, dir config.StateDir, src config.SecretSource) (store.Lock, error) {
	if _, generated := src.(config.Generated); !generated {
		return store.Lock{}, nil
	}
	if _, err := os.Lstat(generatedKeyPath(dir)); !errors.Is(err, fs.ErrNotExist) {
		return store.Lock{}, nil
	}
	// A database that holds data keys already was opened with a main
	// key from somewhere else, as pisati serve's from a file or a
	// credential this command was not given: a new one would open
	// nothing.
	held, err := crypto.HasKeyset(ctx, db)
	if err != nil {
		return store.Lock{}, err
	}
	if held {
		return store.Lock{}, explain.New(nil, "%s", noMainKeyLine)
	}
	return lockState(ctx, dir)
}

// noMainKeyLine refuses an account command that has no main key for a
// database whose data keys a main key already encrypts.
const noMainKeyLine = "the database holds data keys that a main key encrypts, but this command was given no main " +
	"key, and Pisati makes a main key only for a database that holds none. Give this command the same main key " +
	"that pisati serve has: set keys.main_key_file (PISATI_KEYS_MAIN_KEY_FILE) to the file that holds it, or give " +
	"it the credential pisati-main-key"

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
// columns, writing each line as it reads the account, so that it holds
// no more than a batch of accounts however many there are. The columns
// are as wide as their longest value can be, so that no line waits for
// the others.
func (userListCmd) Run(ctx context.Context, h Host) error {
	return withAccounts(ctx, h, func(st *accountsState) error {
		listed := 0
		err := st.accounts.List(ctx, func(a account.Account) error {
			if listed == 0 {
				if _, err := io.WriteString(h.Stdout, listLine("Username", "Role", "State", "Created", "ID")); err != nil {
					return err
				}
			}
			listed++
			_, err := io.WriteString(h.Stdout, listLine(a.Username.String(), a.Role.String(), a.State.String(),
				when(a.Created), a.PublicID.String()))
			return err
		})
		if err != nil || listed > 0 {
			return err
		}
		_, err = io.WriteString(h.Stdout, "There are no accounts yet.\n")
		return err
	})
}

// listLine returns one line of pisati user list: the username, role, state
// and time, each padded to the widest its column can be, and the public
// ID, which the operator's log names an account by.
func listLine(username, role, state, created, id string) string {
	roles, states := 0, 0
	for r := account.RoleUser; r.String() != ""; r++ {
		roles = max(roles, len(r.String()))
	}
	for st := account.StatePending; st.String() != ""; st++ {
		states = max(states, len(st.String()))
	}
	return fmt.Sprintf("%-*s  %-*s  %-*s  %-*s  %s\n", account.MaxUsernameChars, username, roles, role, states, state,
		len("30 September 2026, 14:05 UTC"), created, id)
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
	return withQueueingAccounts(ctx, h, func(st *accountsState) error {
		u, err := parseUsernameArg(c.Username)
		if err != nil {
			return err
		}
		r, err := account.ParseRole(c.Role)
		if err != nil {
			return fmt.Errorf("%q is not a role. Give admin, trusted or user", c.Role)
		}
		err = st.accounts.SetRole(ctx, app.ByOperator{}, u, r)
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

// isNotFound reports whether err is an *app.NotFoundError.
func isNotFound(err error) bool {
	_, ok := errors.AsType[*app.NotFoundError](err)
	return ok
}

// Run turns off the account c names.
func (c userDisableCmd) Run(ctx context.Context, h Host) error {
	return withServedAccounts(ctx, h, func(st *accountsState) error {
		u, err := parseUsernameArg(c.Username)
		if err != nil {
			return err
		}
		err = st.accounts.Disable(ctx, app.ByOperator{}, u)
		switch {
		case errors.Is(err, app.ErrAwaitingApproval):
			return awaitingApproval(u)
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
	return withServedAccounts(ctx, h, func(st *accountsState) error {
		u, err := parseUsernameArg(c.Username)
		if err != nil {
			return err
		}
		err = st.accounts.Enable(ctx, app.ByOperator{}, u)
		switch {
		case errors.Is(err, app.ErrAwaitingApproval):
			return awaitingApproval(u)
		case isNotFound(err):
			return notFound(u)
		case err != nil:
			return err
		}
		_, err = fmt.Fprintf(h.Stdout, "The account %s is now turned on. It can sign in again.\n", u)
		return err
	})
}

// awaitingApproval is the error for the pending account u, which is not
// turned off or on: its application is approved or declined.
func awaitingApproval(u account.Username) error {
	return fmt.Errorf("the account %s is waiting for its application to be approved. Approve or decline the "+
		"application instead, with pisati signup approve %s or pisati signup decline %s", u, u, u)
}

// Run makes the account c names the site's owner.
func (c userTransferOwnerCmd) Run(ctx context.Context, h Host) error {
	return withQueueingAccounts(ctx, h, func(st *accountsState) error {
		u, err := parseUsernameArg(c.Username)
		if err != nil {
			return err
		}
		before, owned, err := st.accounts.TransferOwner(ctx, app.ByOperator{}, u)
		switch {
		case errors.Is(err, account.ErrNotActive):
			return fmt.Errorf("the account %s is not active, so it cannot own the site. Choose an active account", u)
		case errors.Is(err, app.ErrNotEnrolled):
			return fmt.Errorf("the account %s has not finished setting up how it signs in, so it cannot own the site "+
				"yet. Try again once it has", u)
		case isNotFound(err):
			return notFound(u)
		case err != nil:
			return err
		}
		var line string
		switch {
		case owned && before == u:
			line = fmt.Sprintf("The account %s already owns the site. Nothing changed.", u)
		case owned:
			line = fmt.Sprintf("The account %s now owns the site. The account %s, which owned it before, is now an "+
				"admin.", u, before)
		default:
			line = fmt.Sprintf("The account %s now owns the site.", u)
		}
		_, err = fmt.Fprintln(h.Stdout, line)
		return err
	})
}

// Run signs out everywhere the account c names, or every account with
// --all, and says how many sessions ended.
func (c userSignOutCmd) Run(ctx context.Context, h Host) error {
	return withAccounts(ctx, h, func(st *accountsState) error {
		if c.All {
			n, err := st.accounts.SignOutEveryone(ctx, app.ActorOperatorCLI)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintf(h.Stdout, "Every account is now signed out everywhere: %s ended.\n", sessionsEnded(n))
			return err
		}
		u, err := parseUsernameArg(c.Username)
		if err != nil {
			return err
		}
		n, err := st.accounts.SignOutUser(ctx, app.ByOperator{}, u)
		switch {
		case isNotFound(err):
			return notFound(u)
		case err != nil:
			return err
		}
		_, err = fmt.Fprintf(h.Stdout, "The account %s is now signed out everywhere: %s ended.\n", u, sessionsEnded(n))
		return err
	})
}

// sessionsEnded is n sessions, as the sign-out commands count them.
func sessionsEnded(n int) string {
	if n == 1 {
		return "1 session"
	}
	return fmt.Sprintf("%d sessions", n)
}

// Run acknowledges that the security log of the account c names, or of
// every account whose log no longer holds with --all, was changed outside
// Pisati, and says so in a line for each, as it is done; or that nothing
// changed.
func (c userAcknowledgeLogCmd) Run(ctx context.Context, h Host) error {
	return withAccounts(ctx, h, func(st *accountsState) error {
		say := func(u account.Username) error {
			_, err := fmt.Fprintf(h.Stdout, "Acknowledged the changed security log of the account %s. Its entries up to now "+
				"stay, marked as not proven. The log is proven again from the new entry on.\n", u)
			return err
		}
		if c.All {
			n, err := st.accounts.AcknowledgeLogs(ctx, app.ActorOperatorCLI, say)
			if err != nil || n > 0 {
				return err
			}
			_, err = io.WriteString(h.Stdout, "Every security log is as Pisati wrote it. Nothing changed.\n")
			return err
		}
		u, err := parseUsernameArg(c.Username)
		if err != nil {
			return err
		}
		did, err := st.accounts.AcknowledgeLog(ctx, app.ActorOperatorCLI, u)
		switch {
		case isNotFound(err):
			return notFound(u)
		case err != nil:
			return err
		case did:
			return say(u)
		}
		_, err = fmt.Fprintf(h.Stdout, "The security log of the account %s is as Pisati wrote it. Nothing changed.\n", u)
		return err
	})
}

// Run deletes the account c names, at once, and says so in one line that
// names no account. On a database no pisati serve has used, it deletes
// nothing, as serveFirstLine says.
func (c userDeleteCmd) Run(ctx context.Context, h Host) error {
	return withQueueingAccounts(ctx, h, func(st *accountsState) error {
		u, err := parseUsernameArg(c.Username)
		if err != nil {
			return err
		}
		err = st.accounts.Delete(ctx, &app.DeleteByOperator{Username: u})
		switch {
		case errors.Is(err, account.ErrOwnerCannotDelete):
			return fmt.Errorf("%s owns the site, so its account cannot be deleted. Make another account the owner "+
				"first, with pisati user transfer-owner, then delete %s", u, u)
		case errors.Is(err, app.ErrSearchIndexStale):
			return errors.New("the search index was made by another version of Pisati, so no account can be " +
				"deleted yet. Start pisati serve once, so that it rebuilds the index, then try again")
		case isNotFound(err):
			return notFound(u)
		case err != nil:
			return err
		}
		// The line names no account: the operator's record, by public ID,
		// is the one trace a deletion leaves.
		_, err = fmt.Fprintln(h.Stdout, "The account is deleted, with everything it held. Its username stays "+
			"reserved, so no account can take it again.")
		return err
	})
}
