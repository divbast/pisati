// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/url"
	"time"

	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/apitoken"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/indieauth"
	"github.com/pisati-platform/pisati/internal/store"
)

// AppsDeps supplies the guarded client, site and account services and sources
// of time and randomness shared by all authorization requests.
type AppsDeps struct {
	Store    *store.Store
	Tokens   *Tokens
	Settings *Settings
	Log      *SecurityLog
	Clients  appTransport
	Base     config.BaseURL
	Mode     site.Mode
	Clock    func() time.Time
	Rand     io.Reader
	Logger   *slog.Logger
	Version  string
}

// Apps keeps consent requests for this process and issues single-use codes.
type Apps struct {
	waiting  appWaiting
	store    *store.Store
	tokens   *Tokens
	settings *Settings
	log      *SecurityLog
	clients  *appClients
	base     config.BaseURL
	mode     site.Mode
	clock    func() time.Time
	rnd      io.Reader
	logger   *slog.Logger
}

// NewApps returns the site's shared app service or reports missing dependencies.
func NewApps(d AppsDeps) (*Apps, error) {
	if err := missingDeps("app.NewApps", "AppsDeps",
		depNeed{"Store", "an open store", d.Store.DB() == nil},
		depNeed{"Tokens", "a token service", d.Tokens.Made() != nil},
		depNeed{"Settings", "site settings", d.Settings.Made() != nil},
		depNeed{"Log", "a security log", d.Log.Made() != nil},
		depNeed{"Clients", "a guarded client", d.Clients == nil},
		depNeed{"Base", "a base address", d.Base.String() == ""},
		depNeed{"Mode", "a site mode", d.Mode.String() == ""},
		depNeed{"Clock", "a clock", d.Clock == nil},
		depNeed{"Rand", "a random source", d.Rand == nil},
		depNeed{"Logger", "a logger", d.Logger == nil},
		depNeed{"Version", "the server version", d.Version == ""},
	); err != nil {
		return nil, err
	}
	return &Apps{
		store: d.Store, tokens: d.Tokens, settings: d.Settings, log: d.Log,
		clients: newAppClients(d.Clients, d.Clock, d.Logger, d.Version),
		base:    d.Base, mode: d.Mode, clock: d.Clock, rnd: d.Rand, logger: d.Logger,
	}, nil
}

// Made reports use of Apps without NewApps.
func (a *Apps) Made() error {
	if a == nil || a.store == nil {
		return errors.New("app.Apps was used without app.NewApps, " + bug)
	}
	return nil
}

// On reports whether the site currently accepts writing apps.
func (a *Apps) On(ctx context.Context) (bool, error) {
	if err := a.Made(); err != nil {
		return false, err
	}
	set, err := a.settings.Site(ctx)
	return set.Apps == site.On, err
}

// Issuer returns the site's canonical base address.
func (a *Apps) Issuer() string { return a.base.String() }

// Me returns the blog's public identity address.
func (a *Apps) Me(b blog.Name) string {
	return a.Issuer() + address.Path(a.mode, address.BlogHome{Blog: b})
}

// Consent is the writer's view of a checked request. Only Handle identifies it.
type Consent struct {
	Handle                       string
	App                          ClientShown
	Return                       string
	Blogs                        []ConsentBlog
	Asked                        []AskedScope
	Profile, SignInOnly, AtLimit bool
}

// ClientShown names the requesting app and any different advertised home host.
type ClientShown struct {
	Name, Host        string
	Loopback, Unnamed bool
	ElsewhereHost     string
}

// ConsentBlog is an eligible identity, optionally hinted by the app.
type ConsentBlog struct {
	ID     account.PublicID
	Name   blog.Name
	Title  string
	Hinted bool
}

// AskedScope preserves the spelling of even a scope the site cannot grant.
type AskedScope struct {
	Name  string
	Known bool
	Scope apitoken.Scope
}

// ConsentDecision holds the writer's choices before validation.
type ConsentDecision struct {
	Handle string
	Blog   account.PublicID
	Scopes []string
	Life   string
}

// ConsentFault selects the message on a local refusal page.
type ConsentFault uint8

// Local refusals never send the writer to the app.
const (
	AppFaultMissing ConsentFault = iota + 1
	AppFaultClientID
	AppFaultRedirect
	AppFaultTooLong
	AppFaultNoBlog
	AppFaultSuspended
	AppFaultEnded
)

// ConsentPageError requires a local page without a redirect.
type ConsentPageError struct{ Why ConsentFault }

func (e *ConsentPageError) Error() string { return "the app request cannot be approved" }

// ConsentRedirectError carries a protocol error to an already verified address.
type ConsentRedirectError struct{ To string }

func (e *ConsentRedirectError) Error() string { return "the app request was refused" }

// Shape checks addresses before the site asks the writer to sign in.
func (a *Apps) Shape(q url.Values) error {
	_, _, err := appAddresses(q)
	return err
}

func appAddresses(q url.Values) (indieauth.ClientID, indieauth.Redirect, error) {
	id, r, err := indieauth.ParseAddresses(q)
	if e, ok := errors.AsType[*indieauth.PageError](err); ok {
		switch e.Why {
		case indieauth.FaultMissing:
			err = &ConsentPageError{Why: AppFaultMissing}
		case indieauth.FaultClientID:
			err = &ConsentPageError{Why: AppFaultClientID}
		case indieauth.FaultRedirect:
			err = &ConsentPageError{Why: AppFaultRedirect}
		}
	}
	return id, r, err
}
