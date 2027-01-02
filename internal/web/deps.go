// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"log/slog"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/gophersite"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/telemetry"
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
//   - Followers lists a blog's followers and the accounts it blocks, and
//     removes, blocks and unblocks them;
//   - FollowForm sends a reader who types their fediverse address to
//     their own server to follow a blog;
//   - Blogs and Posts are the use cases of blogs and posts: the files
//     of blogs' CSS, the pad, and the previews of posts, the writer's and
//     a share link's; Shares makes and withdraws a draft's share link;
//   - Reading reads a blog's pages for its readers: its home, its posts,
//     its tags and its archive; Unlocks lets a reader into a password blog
//     with its password;
//   - Reader reads the site-wide reader's pages: the newest posts of every
//     listed blog, which the landing page links to and Chorus shows at the
//     site's root;
//   - Feeds writes the Atom and RSS feeds of blogs, tags and the reader;
//     Sitemaps writes the sitemap and robots.txt;
//   - Search searches a blog for its readers, the site's listed blogs
//     for the reader's, and a writer's own posts;
//   - Addresses keeps an account's email address, through the email page
//     and the pages of its links; Mail is whether the site sends mail, as
//     Addresses was made with: while it does not, no page offers a form
//     that mails, and the links' pages say the link no longer works;
//     Resets resets a password by a mailed link, through the reset page,
//     which the sign-in page links to, and the page of its link, made
//     with the same Mail;
//   - Mode is the site's mode, config.Site.Mode: in single mode the one
//     blog's addresses start at the site's root;
//   - OIDC signs visitors in with the site's OIDC provider; the zero OIDC,
//     as main gives it with the default settings, or nil, for a site with
//     none, whose pages then offer no provider;
//   - Federation says whether federation is on, by which the ActivityPub
//     addresses, WebFinger and NodeInfo answer; FedDocs builds the
//     documents they serve; Verifier checks the signature of a request for
//     a document; and Inbox receives the activities other servers post to
//     the inboxes, nil for a site whose address cannot federate, not https
//     at a host name, whose inboxes then answer as a route that is not
//     there.
//
// OIDC and Inbox are the ones that may be left empty. Started, Clock and
// Version are required as well.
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
	// Writing reads and saves an account's editor preference.
	Writing *app.Writing
	// Tokens makes the account's personal tokens, and lists and revokes
	// those and its writing apps' tokens, on the token pages.
	Tokens     *app.Tokens
	Apps       *app.Apps
	Blogs      *app.Blogs
	Followers  *app.FollowerControls
	FollowForm *app.FollowForm
	Posts      *app.Posts
	Shares     *app.Shares
	// Import makes drafts from the files a writer sends, on a blog's
	// import page.
	Import   *app.Import
	Reading  *app.Reading
	Reader   *app.Reader
	Feeds    *app.Feeds
	Sitemaps *app.Sitemaps
	Unlocks  *app.Unlocks
	Search   *app.Search
	// SitePages reads the site's About and Privacy pages, which the
	// footer of the site's own pages links to and /about and /privacy show.
	SitePages *app.SitePages
	// Panel reads what the admin panel at /admin shows, and checks who may
	// use it; Moderation allows an account new blogs again from its page
	// there. Version is this Pisati's, which the panel's overview names.
	Panel      *app.Panel
	Moderation *app.Moderation
	Version    string
	// AdminReports reads and closes the reports other servers sent, and
	// AdminSearch searches accounts, blogs and posts, both for the panel.
	AdminReports *app.Reports
	AdminSearch  *app.AdminSearch
	// AdminMail queues the messages the messages page sends, AdminHistory
	// reads the history page, and AdminDigest reads and sets the switch of
	// the daily email on an admin's email page. Jobs queues, with a change
	// of the embed hosts, the job that draws posts again with the new list.
	AdminMail    *app.AdminMail
	AdminHistory *app.AdminHistory
	AdminDigest  *app.AdminDigest
	Jobs         app.Jobs
	Addresses    *app.Addresses
	Resets       *app.Resets
	Newsletter   *app.Newsletter
	// PostEmail shows a post's email page to its writer.
	PostEmail  *app.PostEmail
	ReplyTo    *app.ReplyTo
	Mail       bool
	Mode       site.Mode
	OIDC       *app.OIDC
	Federation *app.Federation
	FedDocs    *app.FedDocs
	Verifier   *app.Verifier
	Inbox      *app.Inbox
	// Subscriptions lets readers subscribe to a blog by email.
	Subscriptions *app.Subscriptions
	// Subscribers shows a blog's subscribers to its owner, and
	// Unsubscribe takes a newsletter's unsubscribe link.
	Subscribers *app.Subscribers
	Unsubscribe *app.Unsubscribe
	// Ways is how the site lets an account sign in, as the use cases were
	// built with: while it lets no password sign in, no page offers or
	// takes one.
	Ways app.SignInWays
	// Started is when this Pisati started, from main's clock: the oldest
	// a page's Last-Modified may be, for the pages no use case gives one.
	Started time.Time
	// Clock tells the time, from main's clock.
	Clock func() time.Time
	// Gopher is where the site serves Gopher, which a blog's settings page
	// gives its address at: the zero Origin while Gopher is off.
	Gopher gophersite.Origin
}

// Limiters are the per-IP limiters of the account pages, each a Limiter
// of its own, made with its presets: SignIn, with
// httpx.SignInLimiterOptions and httpx.SignInDailyLimiterOptions at once,
// as httpx.NewLimiterOf makes one, limits every step of a sign-in by the 5
// minutes and by the day; NewAccount,
// with httpx.NewAccountLimiterOptions, the forms that make an account,
// the sign-up page's and an invite's, which share it;
// Setup, with httpx.SetupLimiterOptions, the setup page; Reset, with
// httpx.ResetLimiterOptions, the form that asks for a password reset
// link; and Invites, with
// httpx.NewAccountLimiterOptions too, but a Limiter of its own, the form
// that makes an invite; Preview, with httpx.PreviewLimiterOptions, the
// writer's previews; Share, with httpx.ShareLimiterOptions, the views
// of share links; and Autosave, with httpx.AutosaveLimiterOptions, the
// pad's saves as the writer types; and Unlock, with
// httpx.UnlockLimiterOptions, the tries at a password blog's password;
// and Search, with httpx.SearchLimiterOptions, every search: a blog's,
// the reader's and the writer's, which share it.
//
// The federation's routes have limiters of their own, in place of the
// page limiter, which serve has skip them (FederationRoute): Inbox, with
// httpx.InboxLimiterOptions, the posts to the two inboxes by address, and
// InboxHost, with httpx.InboxHostLimiterOptions, the same posts by the
// host of the server whose key signed them; Documents, with
// httpx.DocumentLimiterOptions, the requests for the ActivityPub
// documents, the site's actor among them; and WebFinger, with
// httpx.WebFingerLimiterOptions, WebFinger and NodeInfo. Follow, with
// httpx.FollowLimiterOptions, is the limiter of a reader's follows of a
// blog from another server, by the reader's address, beside the page
// limiter. Subscribe, with httpx.SubscribeLimiterOptions, is the limiter
// of the subscribe form's posts, beside the page limiter. Import, with
// httpx.ImportLimiterOptions, is the limiter of the imports of files, by
// the account that sends them, beside the page limiter. EditorOpen,
// with httpx.EditorOpenLimiterOptions, limits document and check calls
// together, and EditorDraw, with httpx.EditorDrawLimiterOptions, limits
// drawing calls. Both are by account, beside the page limiter. Each
// limiter is required.
type Limiters struct {
	SignIn, NewAccount, Setup, Reset, Invites, Preview, Share, Autosave, Unlock, Search *httpx.Limiter
	Inbox, InboxHost, Documents, WebFinger, Follow                                      *httpx.Limiter
	Subscribe, Import, EditorOpen, EditorDraw                                           *httpx.Limiter
}
