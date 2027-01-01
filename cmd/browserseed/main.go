// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Command browserseed gives the browser suite's fixture,
// test/browser/users.ts, what Pisati itself writes for an account, so
// that the fixture copies no rule of Pisati's: each account, made as the
// operator makes one, with pisati user create's own use case, so that its
// security log begins as Pisati begins one, with a signed account-created
// entry; each password's hash, under the pepper of the database in the
// state directory that its first argument names; and how long a session
// lives unused. Its second argument is the site's base URL, as
// server.base_url gives it. just browser builds it beside pisati; the
// image never holds it.
//
// It reads the accounts from stdin as a JSON array of objects, each with
// a username and a password, "" for none, and writes
// {"hashes": [...], "sessionIdleMilliseconds": ...} to stdout, a hash for
// each account in their order, "" for one with no password. Each account
// is made active, with the role user and no sign-in method: the fixture
// writes the rest. pisati migrate must have made the database. It holds
// the state directory's lock while it works, and makes there what pisati
// serve makes on its first start, with the main key Pisati generates in
// the state directory, the one the browser suite's Pisati uses: the main
// key, the data keys, the pepper and the security log's key.
//
// With the password in the place of PW:
//
//	echo '[{"username": "robin", "password": PW}]' | browserseed /tmp/state http://127.0.0.1:8080
//
// With ca in the place of the state directory, and a full path to a
// directory and a host after it, it makes instead what the suite's mail
// relay needs, new on each run: an authority, written to ca.pem, a
// certificate for the host that it signs, and its key, to cert.pem and
// key.pem. The certificate is good for a day, and is never kept:
//
//	browserseed ca /tmp/certs 127.0.0.1
package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/maths"
	"github.com/pisati-platform/pisati/internal/store"
)

// inputLimit is the most stdin may hold: a test's few accounts are far
// less.
const inputLimit = 1 << 20

// person is one account stdin asks for: its username, and its password,
// "" for none.
type person struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// seedAccount is one account to make, as parse reads it from a person:
// its username, and its password, when hasPassword says it has one.
type seedAccount struct {
	name        account.Username
	password    auth.Password
	hasPassword bool
}

// parse returns each of people as the account to make, in their order,
// or an error naming the first that Pisati refuses: a username or a
// password of the wrong form. Every one is read before any is made.
func parse(people []person) ([]seedAccount, error) {
	out := make([]seedAccount, 0, len(people))
	for i, p := range people {
		name, err := account.ParseUsername(p.Username)
		if err != nil {
			return nil, fmt.Errorf("account number %d: %w", i+1, err)
		}
		a := seedAccount{name: name}
		if p.Password != "" {
			if a.password, err = auth.ParsePassword(p.Password); err != nil {
				return nil, fmt.Errorf("account number %d: %w", i+1, err)
			}
			a.hasPassword = true
		}
		out = append(out, a)
	}
	return out, nil
}

// seeded is what browserseed writes.
type seeded struct {
	Hashes                  []string `json:"hashes"`
	SessionIdleMilliseconds int64    `json:"sessionIdleMilliseconds"`
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err := run(ctx, os.Args[1:], os.Stdin, os.Stdout, time.Now)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "browserseed:", err)
		os.Exit(1)
	}
}

// run is browserseed, with its arguments, stdin and stdout, and the
// clock the accounts are made by.
func run(ctx context.Context, args []string, in io.Reader, out io.Writer, clock func() time.Time) error {
	if len(args) > 0 && args[0] == "ca" {
		return authorityCommand(args[1:], clock)
	}
	if len(args) != 2 {
		return fmt.Errorf("give the state directory and the base URL, and nothing else: %d arguments were given",
			len(args))
	}
	dir, err := config.ParseStateDir(args[0])
	if err != nil {
		return err
	}
	base, err := config.ParseBaseURL(args[1])
	if err != nil {
		return err
	}
	var people []person
	dec := json.NewDecoder(io.LimitReader(in, inputLimit))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&people); err != nil {
		return fmt.Errorf("stdin does not hold the accounts as a JSON array of objects: %w", err)
	}
	if dec.More() {
		return errors.New("stdin holds more than the accounts' JSON array")
	}
	toMake, err := parse(people)
	if err != nil {
		return err
	}
	lock, err := store.AcquireLock(ctx, dir)
	if err != nil {
		return err
	}
	hashes, err := makeAll(ctx, dir, base, clock, toMake)
	if err := errors.Join(err, lock.Release()); err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(seeded{Hashes: hashes, SessionIdleMilliseconds: auth.IdleLimit.Milliseconds()})
}

// makeAll makes each of toMake in the database in dir, as makeOne does,
// making there first whatever pisati serve makes on its first start, and
// returns the hash of each one's password, "" for one with none.
func makeAll(ctx context.Context, dir config.StateDir, base config.BaseURL, clock func() time.Time,
	toMake []seedAccount,
) (_ []string, err error) {
	root, err := os.OpenRoot(dir.String())
	if err != nil {
		return nil, err
	}
	discard := slog.New(slog.DiscardHandler)
	key, err := crypto.LoadMainKey(ctx, config.Generated{}, nil, root, discard)
	if err := errors.Join(err, root.Close()); err != nil {
		return nil, err
	}
	db, err := store.Open(ctx, store.DatabasePath(dir))
	if err != nil {
		return nil, err
	}
	defer func() {
		err = errors.Join(err, db.Close())
	}()
	keyring, err := crypto.OpenKeyring(ctx, db, key, app.SealedFields()...)
	if err != nil {
		return nil, err
	}
	pepper, err := app.LoadPepper(ctx, db, keyring, rand.Reader)
	if err != nil {
		return nil, err
	}
	hasher, err := app.NewHasher(ctx, pepper, rand.Reader)
	if err != nil {
		return nil, err
	}
	accounts, err := accountsOf(ctx, db, keyring, base, clock, discard)
	if err != nil {
		return nil, err
	}
	hashes := make([]string, 0, len(toMake))
	for i, a := range toMake {
		h, err := makeOne(ctx, accounts, hasher, a)
		if err != nil {
			return nil, fmt.Errorf("account number %d: %w", i+1, err)
		}
		hashes = append(hashes, h)
	}
	return hashes, nil
}

// accountsOf returns the accounts' use case on db, as pisati user create
// builds it, with the security log's key that keyring seals, made when
// there is none.
func accountsOf(ctx context.Context, db *store.Store, keyring *crypto.Keyring, base config.BaseURL,
	clock func() time.Time, log *slog.Logger,
) (*app.Accounts, error) {
	// The seed makes accounts and judges none of their sign-in methods,
	// so it reads them as a site that offers no provider.
	sessions, err := app.NewSessions(db, clock, rand.Reader, base, app.SignInWays{}, log)
	if err != nil {
		return nil, err
	}
	logKey, err := app.LoadLogKey(ctx, db, keyring, rand.Reader)
	if err != nil {
		return nil, err
	}
	securityLog, err := app.NewSecurityLog(app.SecurityLogDeps{
		Store: db, Key: logKey, Clock: clock, Rand: rand.Reader, Logger: log,
	})
	if err != nil {
		return nil, err
	}
	// The core's renderer's parser finds an export's tags; the seed never
	// exports, but every Accounts holds one.
	core, err := render.New(render.Config{MathsParser: maths.NewParser(), Clock: clock})
	if err != nil {
		return nil, err
	}
	return app.NewAccounts(app.AccountsDeps{
		Store: db, Sessions: sessions, Log: securityLog, Clock: clock, Rand: rand.Reader, Logger: log,
		Ways: app.SignInWays{}, Core: core, Keyring: keyring,
	})
}

// makeOne makes a's account, active, with the role user, as the
// operator's pisati user create makes one, and returns its password's
// hash under hasher, "" for none.
func makeOne(ctx context.Context, accounts *app.Accounts, hasher *app.Hasher, a seedAccount) (string, error) {
	if _, err := accounts.Create(ctx, app.ActorOperatorCLI, app.NewAccount{
		Username: a.name, Role: account.RoleUser, State: account.StateActive, Origin: app.OriginCLI,
	}); err != nil {
		return "", err
	}
	if !a.hasPassword {
		return "", nil
	}
	h, err := hasher.Hash(ctx, a.password)
	if err != nil {
		return "", err
	}
	return h.PHC(), nil
}
