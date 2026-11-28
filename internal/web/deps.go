// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"log/slog"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/config"
	"github.com/divbast/pisati/internal/httpx"
	"github.com/divbast/pisati/internal/telemetry"
)

// Deps is what NewSite builds the site from, made once, in main, and
// each required:
//   - Assets gives pages the front end's stylesheet and script;
//   - Base is the site's base URL: its scheme sets the cookies Secure, and
//     its origin is what a Referer of the site starts with;
//   - Reports limits CSP reports, a Limiter of its own, made with
//     httpx.CSPReportLimiterOptions, which limits /_/csp-report alone,
//     beside the page limiter every request passes; IP finds each
//     client for it;
//   - Limiters are the account pages' own per-IP limiters, each beside
//     the page limiter too, which IP finds each client for as well;
//   - Log takes what the site logs;
//   - SignIns counts the answers to the sign-in's steps, by how each
//     ended, for /metrics: telemetry.Providers.SignIns;
//   - Sessions, Accounts, Settings, SecurityLog, Flows, Credentials,
//     Throttle, SignIn, Notices, Enrolment, StepUp, Manage, Links, Setup,
//     Signups, Invites and Passkeys are the use cases of the accounts the
//     site's pages serve; Setup also says whether the site is set up,
//     without which its pages say it is not, and Passkeys whether the site
//     offers passkeys, without which its pages offer none;
//   - OIDC signs visitors in with the site's OIDC provider; nil, as main
//     leaves it with the default settings, for a site with none, whose
//     pages then offer no provider;
//   - Provider is the name the site's OIDC provider goes by, as the
//     security log's entries of a provider name it: "" while the site has
//     no provider.
//
// OIDC and Provider are the two that may be left empty.
type Deps struct {
	Assets      *Assets
	Base        config.BaseURL
	Reports     *httpx.Limiter
	IP          httpx.ClientIP
	Limiters    Limiters
	Log         *slog.Logger
	SignIns     telemetry.SignIns
	Sessions    *app.Sessions
	Accounts    *app.Accounts
	Settings    *app.Settings
	SecurityLog *app.SecurityLog
	Flows       *app.Flows
	Credentials *app.Credentials
	Throttle    *app.Throttle
	SignIn      *app.SignIn
	Notices     *app.Notices
	Enrolment   *app.Enrolment
	StepUp      *app.StepUp
	Manage      *app.Manage
	Links       *app.Links
	Setup       *app.Setup
	Signups     *app.Signups
	Invites     *app.Invites
	Passkeys    *app.Passkeys
	OIDC        *app.OIDC
	Provider    string
	// Passwords is whether a password signs in: on, the zero value,
	// unless the operator turned it off, and then no page offers or takes
	// one.
	Passwords config.PasswordSignIn
}

// Limiters are the per-IP limiters of the account pages, each a Limiter
// of its own, made with its presets: SignIn, with
// httpx.SignInLimiterOptions and httpx.SignInDailyLimiterOptions at once,
// as httpx.NewLimiterOf makes one, limits every step of a sign-in by the 5
// minutes and by the day; NewAccount,
// with httpx.NewAccountLimiterOptions, the forms that make an account,
// the sign-up page's and an invite's, which share it;
// Setup, with httpx.SetupLimiterOptions, the setup page; and Invites, with
// httpx.NewAccountLimiterOptions too, but a Limiter of its own, the form
// that makes an invite. Each is required.
type Limiters struct {
	SignIn, NewAccount, Setup, Invites *httpx.Limiter
}
