// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"context"
	"errors"
	"log/slog"

	"github.com/riverqueue/river"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/jobs"
	"github.com/pisati-platform/pisati/internal/mailview"
	"github.com/pisati-platform/pisati/internal/relay"
	"github.com/pisati-platform/pisati/internal/store"
)

// What pisati serve's log says of mail as it starts.
const (
	mailOnLine  = "mail goes through a relay"
	mailOffLine = "mail is off: no smtp section is set"
)

// serveMail is how pisati serve sends mail: whether it does, and what
// registers the workers of mail's jobs: with mail on, those that send
// account and blog mail, take each newsletter's snapshot and send its
// chunks, all sharing one budget of messages; with mail off, those that
// drop each newsletter whose hold ends, and hold its chunks until mail is
// on again or their cut-off.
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
		mailing, err := app.NewMailingWorker(app.MailingDeps{Store: db, Clock: h.Clock, Log: log})
		if err != nil {
			return serveMail{}, err
		}
		chunk, err := app.NewChunkWorker(app.ChunkDeps{Store: db, Clock: h.Clock, Rand: h.Rand, Log: log})
		if err != nil {
			return serveMail{}, err
		}
		return serveMail{register: func(w *river.Workers) error {
			return errors.Join(river.AddWorkerSafely(w, mailing), river.AddWorkerSafely(w, chunk))
		}}, nil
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
	keys, err := app.LoadMailKeys(ctx, db, keyring, h.Rand)
	if err != nil {
		return serveMail{}, err
	}
	dispatch, err := app.NewDispatchWorker(app.DispatchDeps{
		Store: db, Keys: keyring, MailKeys: keys, Relay: app.RelayOf(r), Pacer: pacer, Text: mailview.Texts{}, Mail: opts,
		Mode: cfg.Site.Mode, Jobs: jobs.Running{}, Clock: h.Clock, Rand: h.Rand, Log: log,
	})
	if err != nil {
		return serveMail{}, err
	}
	mailing, err := app.NewMailingWorker(app.MailingDeps{
		Store: db, Text: mailview.Texts{}, Mail: opts, Mode: cfg.Site.Mode, Jobs: jobs.Running{}, Clock: h.Clock,
		Rand: h.Rand, Log: log,
	})
	if err != nil {
		return serveMail{}, err
	}
	chunk, err := app.NewChunkWorker(app.ChunkDeps{
		Store: db, Keys: keyring, MailKeys: keys, Relay: app.RelayOf(r), Pacer: pacer, Mail: opts, Clock: h.Clock,
		Rand: h.Rand, Log: log,
	})
	if err != nil {
		return serveMail{}, err
	}
	log.InfoContext(ctx, mailOnLine, "host", host, "port", cfg.SMTP.Port, "security", cfg.SMTP.Security.String())
	return serveMail{opts: opts, register: func(w *river.Workers) error {
		return errors.Join(river.AddWorkerSafely(w, dispatch), river.AddWorkerSafely(w, mailing),
			river.AddWorkerSafely(w, chunk))
	}}, nil
}

// and returns what registers first's workers, then mail's.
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

// mailUses are the use cases of the mail an account receives: its email
// address, and the reset of its password by a mailed link.
type mailUses struct {
	addresses *app.Addresses
	resets    *app.Resets
	news      *app.Newsletter
	postEmail *app.PostEmail
	replyTo   *app.ReplyTo
	subs      *app.Subscriptions
	owner     *app.Subscribers
	unsub     *app.Unsubscribe
	// keys are the keys an address's lookup is made under, the zero
	// MailKeys while the site sends no mail.
	keys app.MailKeys
}

// mailDeps are what newMailUses makes the mail's use cases from.
type mailDeps struct {
	opts        app.MailOptions
	db          *store.Store
	keyring     *crypto.Keyring
	sessions    *app.Sessions
	credentials *app.Credentials
	signIn      *app.SignIn
	passkeys    *app.Passkeys
	securityLog *app.SecurityLog
	hasher      *app.Hasher
	queue       app.MailQueue
}

// newMailUses returns the use cases of each account's email address and
// of its password's reset by a mailed link. With mail on, as d's opts
// say, it loads the keys an address's lookup is made under, made on the
// first start that sends mail; with mail off it needs none, and neither
// use case offers a page.
func newMailUses(ctx context.Context, d mailDeps, h Host, log *slog.Logger) (mailUses, error) {
	if !d.opts.On {
		return mailUsesOff(d)
	}
	return mailUsesOn(ctx, d, h, log)
}

// mailUsesOff returns the mail's use cases with mail off, which need no
// keys and offer no page.
func mailUsesOff(d mailDeps) (mailUses, error) {
	addresses, err := app.NewAddresses(app.AddressesDeps{Store: d.db})
	if err != nil {
		return mailUses{}, err
	}
	resets, err := app.NewResets(app.ResetsDeps{Store: d.db})
	if err != nil {
		return mailUses{}, err
	}
	news, err := app.NewNewsletter(app.NewsletterDeps{Store: d.db})
	if err != nil {
		return mailUses{}, err
	}
	postEmail, err := app.NewPostEmail(app.PostEmailDeps{Store: d.db})
	if err != nil {
		return mailUses{}, err
	}
	replyTo, err := app.NewReplyTo(app.ReplyToDeps{Store: d.db})
	if err != nil {
		return mailUses{}, err
	}
	subs, err := app.NewSubscriptions(app.SubscriptionsDeps{Store: d.db})
	if err != nil {
		return mailUses{}, err
	}
	owner, err := app.NewSubscribers(app.SubscribersDeps{Store: d.db})
	if err != nil {
		return mailUses{}, err
	}
	unsub, err := app.NewUnsubscribe(app.UnsubscribeDeps{Store: d.db})
	if err != nil {
		return mailUses{}, err
	}
	return mailUses{
		addresses: addresses, resets: resets, news: news, postEmail: postEmail, replyTo: replyTo, subs: subs, owner: owner, unsub: unsub,
	}, nil
}

// mailUsesOn returns the mail's use cases with mail on, loading the keys
// an address's lookup is made under, made on the first start that sends
// mail.
func mailUsesOn(ctx context.Context, d mailDeps, h Host, log *slog.Logger) (mailUses, error) {
	keys, err := app.LoadMailKeys(ctx, d.db, d.keyring, h.Rand)
	if err != nil {
		return mailUses{}, err
	}
	addresses, err := app.NewAddresses(app.AddressesDeps{
		MailOn: true, Store: d.db, Sessions: d.sessions, SignIn: d.signIn, Passkeys: d.passkeys, Log: d.securityLog,
		Keyring: d.keyring, Keys: keys, Mail: d.queue, Clock: h.Clock, Rand: h.Rand, Logger: log,
	})
	if err != nil {
		return mailUses{}, err
	}
	resets, err := app.NewResets(app.ResetsDeps{
		MailOn: true, Store: d.db, Sessions: d.sessions, Credentials: d.credentials, SignIn: d.signIn,
		Passkeys: d.passkeys, Log: d.securityLog, Hasher: d.hasher, Keys: keys, Mail: d.queue, Clock: h.Clock,
	})
	if err != nil {
		return mailUses{}, err
	}
	news, err := app.NewNewsletter(app.NewsletterDeps{
		MailOn: true, Store: d.db, Keyring: d.keyring, Keys: keys, Mail: d.queue, Clock: h.Clock,
	})
	if err != nil {
		return mailUses{}, err
	}
	postEmail, err := app.NewPostEmail(app.PostEmailDeps{
		MailOn: true, Store: d.db, Keyring: d.keyring, Keys: keys, Mail: d.queue, Clock: h.Clock,
	})
	if err != nil {
		return mailUses{}, err
	}
	replyTo, err := app.NewReplyTo(app.ReplyToDeps{MailOn: true, Store: d.db, Keyring: d.keyring, Clock: h.Clock})
	if err != nil {
		return mailUses{}, err
	}
	subs, err := app.NewSubscriptions(app.SubscriptionsDeps{
		MailOn: true, Store: d.db, Keyring: d.keyring, Keys: keys, Mail: d.queue, Clock: h.Clock, Rand: h.Rand,
	})
	if err != nil {
		return mailUses{}, err
	}
	owner, err := app.NewSubscribers(app.SubscribersDeps{MailOn: true, Store: d.db, Keyring: d.keyring})
	if err != nil {
		return mailUses{}, err
	}
	unsub, err := app.NewUnsubscribe(app.UnsubscribeDeps{MailOn: true, Store: d.db, Keys: keys})
	if err != nil {
		return mailUses{}, err
	}
	return mailUses{
		addresses: addresses, resets: resets, news: news, postEmail: postEmail, replyTo: replyTo, subs: subs, owner: owner, unsub: unsub,
		keys: keys,
	}, nil
}
