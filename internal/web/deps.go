// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"log/slog"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/config"
	"github.com/divbast/pisati/internal/httpx"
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
//   - Log takes what the site logs;
//   - Sessions, Accounts, Settings, SecurityLog, Flows, Credentials and
//     SignIn are the use cases of the accounts the site's pages serve.
type Deps struct {
	Assets      *Assets
	Base        config.BaseURL
	Reports     *httpx.Limiter
	IP          httpx.ClientIP
	Log         *slog.Logger
	Sessions    *app.Sessions
	Accounts    *app.Accounts
	Settings    *app.Settings
	SecurityLog *app.SecurityLog
	Flows       *app.Flows
	Credentials *app.Credentials
	SignIn      *app.SignIn
}
