// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Command browserseed gives the browser suite's fixture,
// test/browser/users.ts, what Pisati itself writes for an account, so
// that the fixture copies no rule of Pisati's: each password's hash, under
// the pepper of the database in the state directory that its one argument
// names, and how long a session lives unused. just browser builds it
// beside pisati; the image never holds it.
//
// It reads the passwords from stdin as a JSON array of strings, and
// writes {"hashes": [...], "sessionIdleMilliseconds": ...} to stdout, the
// hashes in the passwords' order. pisati migrate must have made the
// database. It holds the state directory's lock while it works, and makes
// there what pisati serve makes on its first start, with the main key
// Pisati generates in the state directory, the one the browser suite's
// Pisati uses: the main key, the data keys and the pepper.
//
//	echo '["correct horse battery staple"]' | browserseed /tmp/state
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

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/config"
	"github.com/divbast/pisati/internal/core/auth"
	"github.com/divbast/pisati/internal/crypto"
	"github.com/divbast/pisati/internal/store"
)

// inputLimit is the most stdin may hold: a test's few passwords are far
// less.
const inputLimit = 1 << 20

// seeded is what browserseed writes.
type seeded struct {
	Hashes                  []string `json:"hashes"`
	SessionIdleMilliseconds int64    `json:"sessionIdleMilliseconds"`
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err := run(ctx, os.Args[1:], os.Stdin, os.Stdout)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "browserseed:", err)
		os.Exit(1)
	}
}

// run is browserseed, with its arguments, stdin and stdout.
func run(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	if len(args) != 1 {
		return fmt.Errorf("give the state directory, and nothing else: %d arguments were given", len(args))
	}
	dir, err := config.ParseStateDir(args[0])
	if err != nil {
		return err
	}
	var passwords []string
	dec := json.NewDecoder(io.LimitReader(in, inputLimit))
	if err := dec.Decode(&passwords); err != nil {
		return fmt.Errorf("stdin does not hold the passwords as a JSON array of strings: %w", err)
	}
	if dec.More() {
		return errors.New("stdin holds more than the passwords' JSON array")
	}
	lock, err := store.AcquireLock(ctx, dir)
	if err != nil {
		return err
	}
	hashes, err := hashAll(ctx, dir, passwords)
	if err := errors.Join(err, lock.Release()); err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(seeded{Hashes: hashes, SessionIdleMilliseconds: auth.IdleLimit.Milliseconds()})
}

// hashAll returns the hash of each of passwords, under the pepper of the
// database in dir, making there whatever pisati serve makes on its first
// start.
func hashAll(ctx context.Context, dir config.StateDir, passwords []string) (_ []string, err error) {
	root, err := os.OpenRoot(dir.String())
	if err != nil {
		return nil, err
	}
	key, err := crypto.LoadMainKey(ctx, config.Generated{}, nil, root, slog.New(slog.DiscardHandler))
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
	hashes := make([]string, 0, len(passwords))
	for i, typed := range passwords {
		p, err := auth.ParsePassword(typed)
		if err != nil {
			return nil, fmt.Errorf("password number %d: %w", i+1, err)
		}
		h, err := hasher.Hash(ctx, p)
		if err != nil {
			return nil, err
		}
		hashes = append(hashes, h.PHC())
	}
	return hashes, nil
}
