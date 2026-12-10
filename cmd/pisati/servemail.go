// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"context"
	"log/slog"

	"github.com/riverqueue/river"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/config"
	"github.com/divbast/pisati/internal/crypto"
	"github.com/divbast/pisati/internal/jobs"
	"github.com/divbast/pisati/internal/mailview"
	"github.com/divbast/pisati/internal/relay"
	"github.com/divbast/pisati/internal/store"
)

// What pisati serve's log says of mail as it starts.
const (
	mailOnLine  = "mail goes through a relay"
	mailOffLine = "mail is off: no smtp section is set"
)

// serveMail is how pisati serve sends mail: whether it does, and, with
// mail on, what registers the worker that sends account and blog mail.
type serveMail struct {
	opts     app.MailOptions
	register func(*river.Workers) error
}

// newServeMail logs whether mail is on, and with mail on returns what
// sends it, through the relay cfg.SMTP names, signing in with given's
// password and trusting given's roots. It opens no connection: the relay
// is reached at the first message, so a relay that is down never stops
// Pisati from starting.
func newServeMail(ctx context.Context, cfg config.Config, given secrets, db *store.Store, keyring *crypto.Keyring,
	h Host, log *slog.Logger,
) (serveMail, error) {
	host, on := cfg.SMTP.Host.Get()
	if !on {
		log.InfoContext(ctx, mailOffLine)
		return serveMail{}, nil
	}
	opts := app.MailOptions{
		On: true, Sender: cfg.SMTP.Sender, Base: cfg.Server.BaseURL, RelayHost: host, RelayPort: cfg.SMTP.Port,
		Rate: cfg.SMTP.Rate,
	}
	pw := given.relayPassword
	r, err := relay.New(relay.Options{
		Host: host, Port: cfg.SMTP.Port, Security: cfg.SMTP.Security, Username: cfg.SMTP.Username,
		Password: pw, Roots: given.relayRoots, Helo: cfg.Server.BaseURL.Hostname(),
	})
	if err != nil {
		return serveMail{}, err
	}
	pacer, err := app.NewPacer(cfg.SMTP.Rate, h.Clock)
	if err != nil {
		return serveMail{}, err
	}
	dispatch, err := app.NewDispatchWorker(app.DispatchDeps{
		Store: db, Keys: keyring, Relay: app.RelayOf(r), Pacer: pacer, Text: mailview.Texts{}, Mail: opts,
		Jobs: jobs.Running{}, Clock: h.Clock, Rand: h.Rand, Log: log,
	})
	if err != nil {
		return serveMail{}, err
	}
	log.InfoContext(ctx, mailOnLine, "host", host, "port", cfg.SMTP.Port, "security", cfg.SMTP.Security.String())
	return serveMail{opts: opts, register: func(w *river.Workers) error {
		return river.AddWorkerSafely(w, dispatch)
	}}, nil
}

// and returns what registers first's workers, then, with mail on, the
// worker that sends account and blog mail.
func (m serveMail) and(first func(*river.Workers) error) func(*river.Workers) error {
	if m.register == nil {
		return first
	}
	return func(w *river.Workers) error {
		if first != nil {
			if err := first(w); err != nil {
				return err
			}
		}
		return m.register(w)
	}
}

// newAddresses returns the use case of each account's email address. With
// mail on, as opts say, it loads the keys an address's lookup is made under, made on
// the first start that sends mail; with mail off it needs none, and the
// use case offers no page.
func newAddresses(ctx context.Context, opts app.MailOptions, db *store.Store, keyring *crypto.Keyring, sessions *app.Sessions,
	signIn *app.SignIn, passkeys *app.Passkeys, securityLog *app.SecurityLog, queue app.MailQueue, h Host, log *slog.Logger,
) (*app.Addresses, error) {
	if !opts.On {
		return app.NewAddresses(app.AddressesDeps{Store: db})
	}
	keys, err := app.LoadMailKeys(ctx, db, keyring, h.Rand)
	if err != nil {
		return nil, err
	}
	return app.NewAddresses(app.AddressesDeps{
		MailOn: true, Store: db, Sessions: sessions, SignIn: signIn, Passkeys: passkeys, Log: securityLog,
		Keyring: keyring, Keys: keys, Mail: queue, Clock: h.Clock, Rand: h.Rand, Logger: log,
	})
}
