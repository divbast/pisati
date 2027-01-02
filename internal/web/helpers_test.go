// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"bufio"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/riverqueue/river"
	"golang.org/x/net/html"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/gophersite"
	"github.com/pisati-platform/pisati/internal/core/render"
	sitecfg "github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/fedtest"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/maths"
	"github.com/pisati-platform/pisati/internal/outbound"
	"github.com/pisati-platform/pisati/internal/passkeytest"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/storetest"
	"github.com/pisati-platform/pisati/internal/telemetry"
	"github.com/pisati-platform/pisati/internal/throttle"
	"github.com/pisati-platform/pisati/internal/web"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// The site's address in every test but those that say otherwise.
const (
	origin = "https://blog.example.org"
	host   = "blog.example.org"
)

// testVersion is the version of Pisati the tests' sites run.
const testVersion = "0.9.0"

// The answers the cache policy gives.
const (
	publicPage = "public, max-age=300"
	noStore    = "no-store"
)

// pisati is the public site as a browser reaches it: SecurityHeaders,
// CrossOrigin, SessionMiddleware, then the site's own handler, with the
// use cases it was built with.
type pisati struct {
	t        testing.TB
	site     *web.Site
	deps     web.Deps
	h        http.Handler
	logs     *logBuffer
	log      *slog.Logger
	store    *store.Store
	sessions *app.Sessions
	accounts *app.Accounts
	settings *app.Settings
	clock    func() time.Time
	// held is the site's clock when the test gave none: the wall clock,
	// which atOneInstant holds still.
	held     *heldClock
	keys     *crypto.Keyring
	creds    *app.Credentials
	flows    *app.Flows
	throttle *app.Throttle
	steps    *app.SignIn
	notices  *app.Notices
	enrol    *app.Enrolment
	stepUp   *app.StepUp
	manage   *app.Manage
	links    *app.Links
	setup    *app.Setup
	signups  *app.Signups
	invites  *app.Invites
	passkeys *app.Passkeys
	// tokens makes, lists and revokes the accounts' personal tokens.
	tokens    *app.Tokens
	renderer  *app.Renderer
	sitePages *app.SitePages
	// panel reads the admin panel, and moderation allows new blogs again.
	panel      *app.Panel
	moderation *app.Moderation
	// adminReports and adminSearch are the panel's reports and search.
	adminReports *app.Reports
	adminSearch  *app.AdminSearch
	// adminMail, adminHistory and adminDigest are the panel's messages, its
	// history and the daily email's switch.
	adminMail    *app.AdminMail
	adminHistory *app.AdminHistory
	adminDigest  *app.AdminDigest
	blogs        *app.Blogs
	followers    *app.FollowerControls
	// followForm is the Follow form's use case, made by newFederation.
	followForm *app.FollowForm
	shares     *app.Shares
	posts      *app.Posts
	imports    *app.Import
	unlocks    *app.Unlocks
	reading    *app.Reading
	reader     *app.Reader
	feeds      *app.Feeds
	sitemaps   *app.Sitemaps
	search     *app.Search
	// addresses keeps the accounts' email addresses, and mailKeys are the
	// keys their lookups are made under, while options turned mail on.
	addresses *app.Addresses
	resets    *app.Resets
	news      *app.Newsletter
	postEmail *app.PostEmail
	replyTo   *app.ReplyTo
	subs      *app.Subscriptions
	owner     *app.Subscribers
	unsub     *app.Unsubscribe
	mailKeys  app.MailKeys
	// authn is the authenticator of the browser the tests' requests come
	// from, for a page of the site's origin.
	authn *passkeytest.Authenticator
	// tel holds the counter of sign-in attempts, which Metrics serves.
	tel telemetry.Providers
	// bad counts the session cookies that name no session.
	bad *web.BadCookies
	// fed is the site's federation, docs its documents, and inbox its
	// inbox, nil for a site that cannot federate.
	fed      *app.Federation
	docs     *app.FedDocs
	verifier *app.Verifier
	inbox    *app.Inbox
	// fake is the OIDC provider the site signs in with, and oidc its use
	// case, when options asked for one; nil otherwise.
	fake *webProvider
	oidc *app.OIDC
}

// options change what newPisati makes. The zero options serve origin,
// with the build's assets, the CSP-report limiter Pisati uses on the
// wall clock, on a new store with a keyring of its own, reading the wall
// clock. A store shared by several sites comes with its keyring, keys.
type options struct {
	base         string
	dev          config.Dev
	reports      *httpx.LimiterOptions
	mathsOptions *maths.Options
	store        *store.Store
	keys         *crypto.Keyring
	clock        func() time.Time
	// level is the least level the site logs; nil for info.
	level slog.Leveler
	// provider is the OIDC provider's name, when oidc gives the site one:
	// Example ID when it is "".
	provider string
	// oidc gives the site an OIDC provider, a fake one on loopback named
	// as provider says, which trusts the amr value mfa.
	oidc bool
	// passwords is whether a password signs in: on, the zero value,
	// unless a test turns it off.
	passwords config.PasswordSignIn
	// linked is the provider the site offers, with no fake provider to
	// sign in with, the zero OIDC for none: an account's links count only
	// at its issuer, and the accounts' export names a link to it, as serve
	// passes the site's. When oidc gives the site a fake provider, that one
	// is, and linked is not looked at.
	linked config.OIDC
	// build is the front end's build the site loads, build(manifest) when
	// nil.
	build fstest.MapFS
	// notSetUp gives the site no setup token, so that, with no owner set
	// up, its pages say it is not set up yet. Every other site is given
	// the token setupTyped spells, with which its pages serve while it has
	// no owner.
	notSetUp bool
	// mode is the site's mode: multi, the zero Mode, unless a test says
	// single.
	mode sitecfg.Mode
	// verse is the fake fediverse the site fetches keys from, nil for a
	// site that reaches none.
	verse *fedtest.Fediverse
	// followHosts is the limiter of the Follow form's lookups by the
	// reader's server, httpx.FollowHostLimiterOptions' when nil.
	followHosts *httpx.Limiter
	// limiters are the site's limiters, limiters(t, clock) when nil.
	limiters *web.Limiters
	// mail is whether the site sends mail: off, the zero value, as with
	// no smtp section, unless a test turns it on. Its messages wait in
	// the outbox, which no dispatcher sends.
	mail bool
	// gopher is where the site serves Gopher: the zero Origin, as with no
	// gopher section, unless a test sets it.
	gopher gophersite.Origin
}

// idExample returns the provider at https://id.example, named Example ID,
// as options.linked takes it: the provider of the tests that link an
// account to one by hand.
func idExample(t testing.TB) config.OIDC {
	t.Helper()
	issuer, err := config.ParseOptionalIssuer("https://id.example")
	if err != nil {
		t.Fatal(err)
	}
	return config.OIDC{Issuer: issuer, Name: "Example ID"}
}

// newPisati returns the site o describes.
func newPisati(t testing.TB, o options) *pisati {
	t.Helper()
	if o.base == "" {
		o.base = origin
	}
	if o.store == nil {
		o.store = newStore(t)
	}
	if o.oidc && o.provider == "" {
		o.provider = "Example ID"
	}
	var held *heldClock
	if o.clock == nil {
		held = &heldClock{}
		o.clock = held.now
	}
	base := baseURL(t, o.base)
	if o.build == nil {
		o.build = build(manifest)
	}
	assets, err := web.NewAssets(t.Context(), o.build, base, o.dev)
	if err != nil {
		t.Fatalf("NewAssets: %v", err)
	}
	limits := httpx.CSPReportLimiterOptions()
	if o.reports != nil {
		limits = *o.reports
	}
	reports, err := httpx.NewLimiter(limits, time.Now)
	if err != nil {
		t.Fatalf("NewLimiter: %v", err)
	}
	logs := &logBuffer{}
	log := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: o.level}))
	p := &pisati{t: t, logs: logs, log: log, store: o.store, held: held}
	// The fake provider first, so that every use case reads an account's
	// links at its issuer, and the accounts' export knows it, as serve
	// gives them the site's provider.
	if o.oidc {
		p.fake = newWebProvider(t)
		issuer, err := config.ParseOptionalIssuer(p.fake.issuer)
		if err != nil {
			t.Fatal(err)
		}
		o.linked = config.OIDC{Issuer: issuer, Name: o.provider}
	}
	ways := app.SignInWays{Passwords: o.passwords, Provider: o.linked.Issuer}
	if p.sessions, err = app.NewSessions(o.store, o.clock, rand.Reader, base, ways, log); err != nil {
		t.Fatalf("NewSessions: %v", err)
	}
	p.clock, p.keys = o.clock, o.keys
	if p.keys == nil {
		p.keys = newKeyring(t, o.store)
	}
	logKey, err := app.LoadLogKey(t.Context(), o.store, p.keys, rand.Reader)
	if err != nil {
		t.Fatalf("LoadLogKey: %v", err)
	}
	securityLog, err := app.NewSecurityLog(app.SecurityLogDeps{
		Store: o.store, Key: logKey, Clock: o.clock, Rand: rand.Reader, Logger: log, Provider: o.provider,
	})
	if err != nil {
		t.Fatalf("NewSecurityLog: %v", err)
	}
	core, err := render.New(render.Config{MathsParser: maths.NewParser(), Clock: time.Now})
	if err != nil {
		t.Fatalf("render.New: %v", err)
	}
	if p.accounts, err = app.NewAccounts(app.AccountsDeps{
		Store: o.store, Sessions: p.sessions, Log: securityLog, Clock: o.clock, Rand: rand.Reader, Logger: log,
		Provider: o.linked, Ways: ways, Jobs: queuedJobs{}, Core: core, Keyring: p.keys,
	}); err != nil {
		t.Fatalf("NewAccounts: %v", err)
	}
	if p.settings, err = app.NewSettings(o.store, o.clock, log, o.mode, base); err != nil {
		t.Fatalf("NewSettings: %v", err)
	}
	p.newPisatiSignIn(t, o, base, ways, securityLog, log)
	p.newPisatiAccounts(t, o, base, ways, securityLog, log)
	started := p.newPisatiReading(t, o, base, securityLog, log)
	p.authn = passkeytest.New(o.base, rand.Reader)
	if p.tel, err = telemetry.NewProviders(t.Context(), config.Telemetry{}, "test", log); err != nil {
		t.Fatalf("NewProviders: %v", err)
	}
	t.Cleanup(func() {
		if err := p.tel.Shutdown(context.WithoutCancel(t.Context())); err != nil {
			t.Errorf("Shutdown: %v", err)
		}
	})
	if o.oidc {
		p.oidc = newSiteOIDC(t, p, base, o.provider, securityLog, log)
	}
	p.newFederation(base, o, log)
	if p.followers, err = app.NewFollowerControls(app.FollowerControlsDeps{
		Store: o.store, Federation: p.fed, Jobs: queuedJobs{}, Zones: time.LoadLocation, Clock: o.clock, Rand: rand.Reader, Log: log,
	}); err != nil {
		t.Fatalf("NewFollowerControls: %v", err)
	}
	p.newAddresses(t, o, securityLog, log)
	p.newAdminSearch(t)
	p.newAdminUses(t, o, log)
	if p.tokens, err = app.NewTokens(app.TokensDeps{
		Store: o.store, Log: securityLog, Clock: o.clock, Rand: rand.Reader, Logger: log,
	}); err != nil {
		t.Fatalf("NewTokens: %v", err)
	}
	apps, err := app.NewApps(app.AppsDeps{Store: o.store, Tokens: p.tokens, Settings: p.settings, Log: securityLog, Clients: appClient{}, Base: base, Mode: o.mode, Clock: o.clock, Rand: rand.Reader, Logger: log, Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	lims := limiters(t, o.clock)
	if o.limiters != nil {
		lims = *o.limiters
	}
	p.deps = web.Deps{
		Assets: assets, Base: base, Reports: reports, IP: httpx.NewClientIP(nil), Limiters: lims, Log: log,
		SignIns:  p.tel.SignIns(),
		Sessions: p.sessions, Accounts: p.accounts, Settings: p.settings, SecurityLog: securityLog,
		Flows: p.flows, Credentials: p.creds, Throttle: p.throttle, SignIn: p.steps, Notices: p.notices,
		Enrolment: p.enrol, StepUp: p.stepUp, Manage: p.manage, Writing: app.NewWriting(o.store), Links: p.links, Setup: p.setup, Signups: p.signups,
		Invites: p.invites, Passkeys: p.passkeys, Tokens: p.tokens, Apps: apps, Blogs: p.blogs, Followers: p.followers, FollowForm: p.followForm, Posts: p.posts, Shares: p.shares, Import: p.imports, OIDC: p.oidc, Ways: ways,
		Started: started, Clock: o.clock, Reading: p.reading, Reader: p.reader, Feeds: p.feeds, Sitemaps: p.sitemaps, Unlocks: p.unlocks, Mode: o.mode,
		Search: p.search, SitePages: p.sitePages, Panel: p.panel, Moderation: p.moderation, Version: testVersion, AdminReports: p.adminReports, AdminSearch: p.adminSearch,
		AdminMail: p.adminMail, AdminHistory: p.adminHistory, AdminDigest: p.adminDigest, Jobs: queuedJobs{},
		Addresses: p.addresses, Resets: p.resets, Newsletter: p.news, PostEmail: p.postEmail, ReplyTo: p.replyTo, Subscriptions: p.subs, Subscribers: p.owner, Unsubscribe: p.unsub, Mail: o.mail, Federation: p.fed, FedDocs: p.docs, Verifier: p.verifier, Inbox: p.inbox,
		Gopher: o.gopher,
	}
	if p.site, err = web.NewSite(p.deps); err != nil {
		t.Fatalf("NewSite: %v", err)
	}
	if p.bad, err = web.NewBadCookies(httpx.NewClientIP(nil), o.clock, log); err != nil {
		t.Fatalf("NewBadCookies: %v", err)
	}
	h := web.SessionMiddleware(p.sessions, p.bad, log)(p.site.Handler())
	p.h = httpx.Chain(h, httpx.SecurityHeaders(base, config.HSTSHostOnly, o.dev), httpx.CrossOrigin(base, p.site, web.HeaderlessPost))
	return p
}

// newPisatiSignIn makes, in order, p's credentials, flows, throttle,
// sign-in, notices, enrolment, step-up, management of methods and
// one-time links, for a site at base that signs in as ways says.
func (p *pisati) newPisatiSignIn(t testing.TB, o options, base config.BaseURL, ways app.SignInWays,
	securityLog *app.SecurityLog, log *slog.Logger,
) {
	t.Helper()
	var err error
	if p.creds, err = app.NewCredentials(o.store, p.keys, base, o.clock, rand.Reader); err != nil {
		t.Fatalf("NewCredentials: %v", err)
	}
	if p.flows, err = app.NewFlows(o.store, p.keys, securityLog, base, o.clock, rand.Reader); err != nil {
		t.Fatalf("NewFlows: %v", err)
	}
	if p.throttle, err = app.NewThrottle(o.store, p.keys, base, o.clock, rand.Reader, app.DefaultThrottleOptions()); err != nil {
		t.Fatalf("NewThrottle: %v", err)
	}
	if p.steps, err = app.NewSignIn(app.SignInDeps{
		Store: o.store, Accounts: p.accounts, Credentials: p.creds, Flows: p.flows, Sessions: p.sessions,
		Log: securityLog, Throttle: p.throttle, Hasher: newCheapVerifier(t), Logger: log,
	}); err != nil {
		t.Fatalf("NewSignIn: %v", err)
	}
	if p.notices, err = app.NewNotices(o.store, o.clock); err != nil {
		t.Fatalf("NewNotices: %v", err)
	}
	if p.enrol, err = app.NewEnrolment(app.EnrolDeps{
		Store: o.store, Credentials: p.creds, Flows: p.flows, Sessions: p.sessions, Log: securityLog,
		Throttle: p.throttle, SignIn: p.steps, Hasher: newCheapVerifier(t), Base: base, Clock: o.clock,
		Ways: ways,
	}); err != nil {
		t.Fatalf("NewEnrolment: %v", err)
	}
	if p.stepUp, err = app.NewStepUp(app.StepUpDeps{SignIn: p.steps}); err != nil {
		t.Fatalf("NewStepUp: %v", err)
	}
	if p.manage, err = app.NewManage(app.ManageDeps{
		Store: o.store, Credentials: p.creds, Flows: p.flows, Sessions: p.sessions, Log: securityLog,
		Throttle: p.throttle, SignIn: p.steps, Hasher: newCheapVerifier(t), Clock: o.clock,
	}); err != nil {
		t.Fatalf("NewManage: %v", err)
	}
	if p.links, err = app.NewLinks(app.LinksDeps{
		Store: o.store, Sessions: p.sessions, Log: securityLog, Throttle: p.throttle, Logger: log,
		Clock: o.clock, Ways: ways,
	}); err != nil {
		t.Fatalf("NewLinks: %v", err)
	}
}

// newPisatiAccounts makes, in order, p's setup page's use case, with the
// setup token unless o says the site is not set up, its sign-up, invites
// and passkeys.
func (p *pisati) newPisatiAccounts(t testing.TB, o options, base config.BaseURL, ways app.SignInWays,
	securityLog *app.SecurityLog, log *slog.Logger,
) {
	t.Helper()
	var err error
	var tok auth.SetupToken
	if !o.notSetUp {
		if tok, err = auth.ParseSetupToken([]byte(setupTyped())); err != nil {
			t.Fatalf("ParseSetupToken: %v", err)
		}
	}
	if p.setup, err = app.NewSetup(app.SetupDeps{
		Store: o.store, Accounts: p.accounts, Sessions: p.sessions, Token: tok, Logger: log,
	}); err != nil {
		t.Fatalf("NewSetup: %v", err)
	}
	if p.signups, err = app.NewSignups(app.SignupDeps{
		Store: o.store, Accounts: p.accounts, Sessions: p.sessions, Logger: log, Clock: o.clock,
	}); err != nil {
		t.Fatalf("NewSignups: %v", err)
	}
	if p.invites, err = app.NewInvites(app.InvitesDeps{
		Store: o.store, Logger: log, Clock: o.clock, Rand: rand.Reader, Flows: p.flows,
	}); err != nil {
		t.Fatalf("NewInvites: %v", err)
	}
	if p.passkeys, err = app.NewPasskeys(app.PasskeyDeps{
		Store: o.store, Credentials: p.creds, Flows: p.flows, Sessions: p.sessions, Log: securityLog,
		Throttle: p.throttle, SignIn: p.steps, Base: base, Clock: o.clock, Rand: rand.Reader, Ways: ways,
	}); err != nil {
		t.Fatalf("NewPasskeys: %v", err)
	}
	if p.panel, err = app.NewPanel(app.PanelDeps{
		Store: o.store, Clock: o.clock, Keyring: p.keys, Ways: ways, Mode: o.mode,
	}); err != nil {
		t.Fatalf("NewPanel: %v", err)
	}
	if p.moderation, err = app.NewModeration(app.ModerationDeps{Accounts: p.accounts}); err != nil {
		t.Fatalf("NewModeration: %v", err)
	}
}

// newPisatiReading makes, in order, p's renderer, blogs, share links,
// posts, unlocks, federation, reading, reader, feeds, sitemaps and
// search, and returns when the reading started. The reading is closed as
// the test ends.
func (p *pisati) newPisatiReading(t testing.TB, o options, base config.BaseURL, securityLog *app.SecurityLog,
	log *slog.Logger,
) time.Time {
	t.Helper()
	var err error
	p.renderer = newRendererIn(t, o.store, log, o.mode, o.mathsOptions)
	if p.blogs, err = app.NewBlogs(app.BlogsDeps{
		Store: o.store, Renderer: p.renderer, Hasher: newCheapVerifier(t), Jobs: queuedJobs{}, Zones: time.LoadLocation,
		Clock: o.clock, Rand: rand.Reader, Log: log, Mode: o.mode,
	}); err != nil {
		t.Fatalf("NewBlogs: %v", err)
	}
	if p.sitePages, err = app.NewSitePages(app.SitePagesDeps{
		Store: o.store, Clock: o.clock, Renderer: p.renderer, Settings: p.settings, Logger: log, Mode: o.mode,
	}); err != nil {
		t.Fatalf("NewSitePages: %v", err)
	}
	if p.shares, err = app.NewShares(app.SharesDeps{Store: o.store, Log: securityLog, Clock: o.clock, Rand: rand.Reader}); err != nil {
		t.Fatalf("NewShares: %v", err)
	}
	if p.posts, err = app.NewPosts(app.PostsDeps{
		Store: o.store, Renderer: p.renderer, Blogs: p.blogs, Shares: p.shares, Jobs: queuedJobs{}, Clock: o.clock,
		Rand: rand.Reader, Base: base, MailOn: o.mail,
	}); err != nil {
		t.Fatalf("NewPosts: %v", err)
	}
	if p.imports, err = app.NewImport(app.ImportDeps{Store: o.store, Posts: p.posts}); err != nil {
		t.Fatalf("NewImport: %v", err)
	}
	table, err := throttle.NewTable(app.UnlockTableSize)
	if err != nil {
		t.Fatalf("NewTable: %v", err)
	}
	if p.unlocks, err = app.NewUnlocks(app.UnlockDeps{
		Store: o.store, Hasher: newCheapVerifier(t), Clock: o.clock, Rand: rand.Reader, Table: table,
		Policy: app.UnlockPolicy(), Logger: slog.New(slog.DiscardHandler),
	}); err != nil {
		t.Fatalf("NewUnlocks: %v", err)
	}
	started := o.clock()
	if p.fed, err = app.NewFederation(app.FederationDeps{
		Store: o.store, Keyring: p.keys, Clock: o.clock, Rand: rand.Reader, Log: log, Base: base,
		NewKey: actorKey,
	}); err != nil {
		t.Fatalf("NewFederation: %v", err)
	}
	if p.reading, err = app.NewReading(app.ReadingDeps{
		Store: o.store, Renderer: p.renderer, Unlocks: p.unlocks, Zones: time.LoadLocation, Started: started, Federation: p.fed,
		MailOn: o.mail,
	}); err != nil {
		t.Fatalf("NewReading: %v", err)
	}
	if p.reader, err = app.NewReader(app.ReaderDeps{Reading: p.reading, Mode: o.mode}); err != nil {
		t.Fatalf("NewReader: %v", err)
	}
	if p.feeds, err = app.NewFeeds(app.FeedsDeps{
		Reading: p.reading, Mode: o.mode, Base: base, ReadTheRest: msg.FeedReadTheRest(msg.English),
		ReaderTitle: func(site string) string { return msg.ReaderFeedTitle(msg.English, site) },
	}); err != nil {
		t.Fatalf("NewFeeds: %v", err)
	}
	if p.sitemaps, err = app.NewSitemaps(app.SitemapsDeps{Reading: p.reading, Mode: o.mode, Base: base, Log: log}); err != nil {
		t.Fatalf("NewSitemaps: %v", err)
	}
	if p.search, err = app.NewSearch(app.SearchDeps{Reading: p.reading, Mode: o.mode}); err != nil {
		t.Fatalf("NewSearch: %v", err)
	}
	t.Cleanup(func() {
		if err := p.reading.Close(context.WithoutCancel(t.Context())); err != nil {
			t.Errorf("Reading.Close: %v", err)
		}
	})
	return started
}

// newMaillessAddresses makes p's addresses' use cases on st, with mail
// off.
func (p *pisati) newMaillessAddresses(t testing.TB, st *store.Store) {
	t.Helper()
	var err error
	if p.addresses, err = app.NewAddresses(app.AddressesDeps{Store: st}); err != nil {
		t.Fatalf("NewAddresses: %v", err)
	}
	if p.resets, err = app.NewResets(app.ResetsDeps{Store: st}); err != nil {
		t.Fatalf("NewResets: %v", err)
	}
	if p.news, err = app.NewNewsletter(app.NewsletterDeps{Store: st}); err != nil {
		t.Fatalf("NewNewsletter: %v", err)
	}
	if p.postEmail, err = app.NewPostEmail(app.PostEmailDeps{Store: st}); err != nil {
		t.Fatalf("NewPostEmail: %v", err)
	}
	if p.replyTo, err = app.NewReplyTo(app.ReplyToDeps{Store: st}); err != nil {
		t.Fatalf("NewReplyTo: %v", err)
	}
	if p.subs, err = app.NewSubscriptions(app.SubscriptionsDeps{Store: st}); err != nil {
		t.Fatalf("NewSubscriptions: %v", err)
	}
	if p.owner, err = app.NewSubscribers(app.SubscribersDeps{Store: st}); err != nil {
		t.Fatalf("NewSubscribers: %v", err)
	}
	if p.unsub, err = app.NewUnsubscribe(app.UnsubscribeDeps{Store: st}); err != nil {
		t.Fatalf("NewUnsubscribe: %v", err)
	}
}

// newAdminSearch makes p's admin search, which finds an account by a whole
// address under the mail keys while options turned mail on, as serve makes
// it, and by none otherwise.
func (p *pisati) newAdminSearch(t testing.TB) {
	t.Helper()
	var err error
	if p.adminSearch, err = app.NewAdminSearch(app.AdminSearchDeps{Panel: p.panel, Search: p.search, Keys: p.mailKeys}); err != nil {
		t.Fatalf("NewAdminSearch: %v", err)
	}
}

// newAdminUses makes p's messages, history and daily email, which queue
// mail only while options turned mail on.
func (p *pisati) newAdminUses(t testing.TB, o options, log *slog.Logger) {
	t.Helper()
	var err error
	if p.adminMail, err = app.NewAdminMail(app.AdminMailDeps{
		On: o.mail, Store: o.store, Jobs: queuedJobs{}, Clock: o.clock, Rand: rand.Reader, Log: log,
	}); err != nil {
		t.Fatalf("NewAdminMail: %v", err)
	}
	if p.adminHistory, err = app.NewAdminHistory(app.AdminHistoryDeps{Store: o.store, Clock: o.clock, Logger: log}); err != nil {
		t.Fatalf("NewAdminHistory: %v", err)
	}
	var queue app.MailQueue
	if o.mail {
		if queue, err = app.NewMailQueue(app.MailQueueDeps{On: true, Store: o.store, Clock: o.clock, Log: log}); err != nil {
			t.Fatalf("NewMailQueue: %v", err)
		}
	}
	if p.adminDigest, err = app.NewAdminDigest(app.AdminDigestDeps{Store: o.store, Clock: o.clock, Mail: queue}); err != nil {
		t.Fatalf("NewAdminDigest: %v", err)
	}
}

// newAddresses makes p's addresses' use case, sending mail as o says.
func (p *pisati) newAddresses(t testing.TB, o options, securityLog *app.SecurityLog, log *slog.Logger) {
	t.Helper()
	var err error
	if !o.mail {
		p.newMaillessAddresses(t, o.store)
		return
	}
	if p.mailKeys, err = app.LoadMailKeys(t.Context(), o.store, p.keys, rand.Reader); err != nil {
		t.Fatalf("LoadMailKeys: %v", err)
	}
	queue, err := app.NewMailQueue(app.MailQueueDeps{On: true, Store: o.store, Clock: o.clock, Log: log})
	if err != nil {
		t.Fatalf("NewMailQueue: %v", err)
	}
	if p.addresses, err = app.NewAddresses(app.AddressesDeps{
		MailOn: true, Store: o.store, Sessions: p.sessions, SignIn: p.steps, Passkeys: p.passkeys, Log: securityLog,
		Keyring: p.keys, Keys: p.mailKeys, Mail: queue, Clock: o.clock, Rand: rand.Reader, Logger: log,
	}); err != nil {
		t.Fatalf("NewAddresses: %v", err)
	}
	if p.resets, err = app.NewResets(app.ResetsDeps{
		MailOn: true, Store: o.store, Sessions: p.sessions, Credentials: p.creds, SignIn: p.steps, Passkeys: p.passkeys,
		Log: securityLog, Hasher: newCheapVerifier(t), Keys: p.mailKeys, Mail: queue, Clock: o.clock,
	}); err != nil {
		t.Fatalf("NewResets: %v", err)
	}
	if p.news, err = app.NewNewsletter(app.NewsletterDeps{
		MailOn: true, Store: o.store, Keyring: p.keys, Keys: p.mailKeys, Mail: queue, Clock: o.clock,
	}); err != nil {
		t.Fatalf("NewNewsletter: %v", err)
	}
	if p.postEmail, err = app.NewPostEmail(app.PostEmailDeps{
		MailOn: true, Store: o.store, Keyring: p.keys, Keys: p.mailKeys, Mail: queue, Clock: o.clock,
	}); err != nil {
		t.Fatalf("NewPostEmail: %v", err)
	}
	if p.replyTo, err = app.NewReplyTo(app.ReplyToDeps{MailOn: true, Store: o.store, Keyring: p.keys, Clock: o.clock}); err != nil {
		t.Fatalf("NewReplyTo: %v", err)
	}
	if p.subs, err = app.NewSubscriptions(app.SubscriptionsDeps{
		MailOn: true, Store: o.store, Keyring: p.keys, Keys: p.mailKeys, Mail: queue, Clock: o.clock, Rand: rand.Reader,
	}); err != nil {
		t.Fatalf("NewSubscriptions: %v", err)
	}
	if p.owner, err = app.NewSubscribers(app.SubscribersDeps{MailOn: true, Store: o.store, Keyring: p.keys}); err != nil {
		t.Fatalf("NewSubscribers: %v", err)
	}
	if p.unsub, err = app.NewUnsubscribe(app.UnsubscribeDeps{MailOn: true, Store: o.store, Keys: p.mailKeys}); err != nil {
		t.Fatalf("NewUnsubscribe: %v", err)
	}
}

// newSiteOIDC returns the OIDC of p's fake provider, named name, for a
// site at base, trusting the amr value mfa.
func newSiteOIDC(t testing.TB, p *pisati, base config.BaseURL, name string, log *app.SecurityLog,
	logger *slog.Logger,
) *app.OIDC {
	t.Helper()
	issuer, err := config.ParseOptionalIssuer(p.fake.issuer)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := config.NewSecret([]byte(fakeSecret))
	if err != nil {
		t.Fatal(err)
	}
	u, _ := issuer.Get()
	ex, err := outbound.NewExemptHost(&u)
	if err != nil {
		t.Fatal(err)
	}
	opts := outbound.DefaultOptions()
	opts.Exempt = ex
	client, err := outbound.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.CloseIdleConnections)
	o, err := app.NewOIDC(t.Context(), app.OIDCDeps{
		Config: config.OIDC{
			Issuer: issuer, ClientID: fakeClientID, ClientSecret: config.FromFile{Path: "/unused"},
			Scopes: []string{"openid", "profile"}, Name: name, MFAAMR: []string{"mfa"},
		},
		Secret: secret, Base: base, Client: client.HTTPClient(), Store: p.store, Accounts: p.accounts, Flows: p.flows,
		Sessions: p.sessions, Log: log, SignIn: p.steps, Passkeys: p.passkeys, Logger: logger, Clock: p.clock,
		Rand: rand.Reader,
	})
	if err != nil {
		t.Fatal(err)
	}
	return o
}

// limiters returns the account pages' limiters, each made with its
// presets, the sign-in's of both its bands, reading the time from clock,
// failing the test on an error.
func limiters(t testing.TB, clock func() time.Time) web.Limiters {
	t.Helper()
	made := func(o httpx.LimiterOptions) *httpx.Limiter {
		l, err := httpx.NewLimiter(o, clock)
		if err != nil {
			t.Fatalf("NewLimiter(%+v): %v", o, err)
		}
		return l
	}
	signIn, err := httpx.NewLimiterOf(clock, httpx.SignInLimiterOptions(), httpx.SignInDailyLimiterOptions())
	if err != nil {
		t.Fatalf("NewLimiterOf: %v", err)
	}
	return web.Limiters{
		SignIn:     signIn,
		NewAccount: made(httpx.NewAccountLimiterOptions()),
		Setup:      made(httpx.SetupLimiterOptions()),
		Reset:      made(httpx.ResetLimiterOptions()),
		Invites:    made(httpx.NewAccountLimiterOptions()),
		Preview:    made(httpx.PreviewLimiterOptions()),
		Share:      made(httpx.ShareLimiterOptions()),
		Autosave:   made(httpx.AutosaveLimiterOptions()),
		Unlock:     made(httpx.UnlockLimiterOptions()),
		Search:     made(httpx.SearchLimiterOptions()),
		Inbox:      made(httpx.InboxLimiterOptions()),
		InboxHost:  made(httpx.InboxHostLimiterOptions()),
		Documents:  made(httpx.DocumentLimiterOptions()),
		WebFinger:  made(httpx.WebFingerLimiterOptions()),
		Follow:     made(httpx.FollowLimiterOptions()),
		Subscribe:  made(httpx.SubscribeLimiterOptions()),
		Import:     made(httpx.ImportLimiterOptions()),
		EditorOpen: made(httpx.EditorOpenLimiterOptions()),
		EditorDraw: made(httpx.EditorDrawLimiterOptions()),
	}
}

// testEngine is the maths engine every site of the package's tests
// draws with, made once: compiling Temml is the slow part, and the engine
// is safe for concurrent use and holds nothing of a site.
var testEngine = sync.OnceValues(func() (*maths.Engine, error) {
	o := maths.DefaultOptions(2)
	// No test that is not about time fails on a slow machine.
	o.CallTimeout, o.Budget = 30*time.Second, time.Minute
	return maths.NewEngine(o)
})

// newRendererIn returns a Renderer of s on a site in mode m, using the
// shared maths engine unless opts requests one of its own.
func newRendererIn(t testing.TB, s *store.Store, log *slog.Logger, m sitecfg.Mode, opts *maths.Options) *app.Renderer {
	t.Helper()
	var engine *maths.Engine
	var err error
	if opts == nil {
		engine, err = testEngine()
	} else {
		engine, err = maths.NewEngine(*opts)
	}
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	core, err := render.New(render.Config{MathsParser: maths.NewParser(), Clock: time.Now})
	if err != nil {
		t.Fatalf("render.New: %v", err)
	}
	r, err := app.NewRenderer(app.RendererDeps{Store: s, Core: core, Engine: engine, Log: log, Clock: time.Now, Mode: m})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	return r
}

// account makes the active account name, with the role r, as the
// operator does with the CLI, failing the test on an error.
func (p *pisati) account(name string, r account.Role) account.Account {
	p.t.Helper()
	u, err := account.ParseUsername(name)
	if err != nil {
		p.t.Fatal(err)
	}
	a, err := p.accounts.Create(p.t.Context(), app.ActorOperatorCLI, app.NewAccount{
		Username: u, Role: r, State: account.StateActive, Origin: app.OriginCLI,
	})
	if err != nil {
		p.t.Fatalf("Create(%s): %v", name, err)
	}
	return a
}

// newKeyring returns the keyring of s, opened with a main key of its own,
// loaded from a key file mode 0400, as the operator gives one, with every
// field Pisati seals given.
func newKeyring(t testing.TB, s *store.Store) *crypto.Keyring {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "main.key")
	if err := os.WriteFile(path, append(base64.StdEncoding.AppendEncode(nil, key), '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o400); err != nil {
		t.Fatal(err)
	}
	m, err := crypto.LoadMainKey(t.Context(), config.FromFile{Path: path}, nil, nil, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	k, err := crypto.OpenKeyring(t.Context(), s, m, app.SealedFields()...)
	if err != nil {
		t.Fatalf("OpenKeyring: %v", err)
	}
	return k
}

// cheapParams are the least argon2id params that ParseHash takes, which
// the tests hash passwords with: Verify uses the params a hash was made
// with, so each check takes microseconds.
var cheapParams = auth.Params{Memory: 8, Time: 1, Threads: 1}

// testPepper returns the pepper the tests hash passwords under.
func testPepper(t testing.TB) auth.Pepper {
	t.Helper()
	p, err := auth.NewPepper(1, [32]byte([]byte("the web tests' pepper, 32 bytes!")))
	if err != nil {
		t.Fatalf("NewPepper: %v", err)
	}
	return p
}

// cheapVerifier checks and hashes passwords as the Hasher does, under
// testPepper, but with cheapParams: a hash with the params it was made
// with, and the zero Hash, which stands for no account, against a decoy.
// Its hashes are cheap for speed, which is no reason to hash them again,
// so a Match never asks for a rehash.
type cheapVerifier struct {
	pepper auth.Pepper
	decoy  auth.Hash
}

func newCheapVerifier(t testing.TB) cheapVerifier {
	t.Helper()
	return cheapVerifier{pepper: testPepper(t), decoy: cheapHash(t, "a decoy that no account has")}
}

func (v cheapVerifier) Verify(_ context.Context, p auth.Password, h auth.Hash) (auth.Verdict, error) {
	if h.String() == "" {
		auth.Verify(p, v.pepper, v.decoy)
		return auth.Mismatch{}, nil
	}
	if _, ok := auth.Verify(p, v.pepper, h).(auth.Match); ok {
		return auth.Match{}, nil
	}
	return auth.Mismatch{}, nil
}

func (v cheapVerifier) Hash(_ context.Context, p auth.Password) (auth.Hash, error) {
	return hashCheaply(p, v.pepper)
}

// hashCheaply returns p's hash under pepper, made with cheapParams.
func hashCheaply(p auth.Password, pepper auth.Pepper) (auth.Hash, error) {
	var salt auth.Salt
	if _, err := rand.Read(salt[:]); err != nil {
		return auth.Hash{}, err
	}
	return auth.HashPassword(p, pepper, salt, cheapParams)
}

// cheapHash returns typed's hash under testPepper, made with cheapParams.
func cheapHash(t testing.TB, typed string) auth.Hash {
	t.Helper()
	p, err := auth.ParsePassword(typed)
	if err != nil {
		t.Fatalf("ParsePassword: %v", err)
	}
	h, err := hashCheaply(p, testPepper(t))
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	return h
}

// exec runs a statement on the site's database, failing the test on an
// error.
func (p *pisati) exec(query string, args ...any) {
	p.t.Helper()
	if _, err := p.store.DB().ExecContext(p.t.Context(), query, args...); err != nil {
		p.t.Fatalf("%s: %v", query, err)
	}
}

// fillSubscribers gives bw's blog n confirmed subscribers by address at
// once, through storetest.Bulk. Their public IDs and lookups count up, so
// that the indexes on them grow at their end as the rows go in, and none
// is a lookup an address hashes to.
func (p *pisati) fillSubscribers(bw blogWriter, n int) {
	p.t.Helper()
	storetest.Bulk(p.t, p.store, `WITH RECURSIVE k(n) AS (SELECT 1 UNION ALL SELECT n + 1 FROM k WHERE n < ?)
		INSERT INTO subscribers (public_id, blog_id, address, lookup, nonce, created_at, confirmed_at)
		SELECT printf('%032x', n), ?, x'00', unhex(printf('%064x', n)), randomblob(16), 1, 1 FROM k`,
		n, int64(bw.blog.ID))
}

// password gives a the password typed, hashed with cheapParams.
func (p *pisati) password(a account.Account, typed string) {
	p.t.Helper()
	p.exec(`UPDATE users SET password_hash = ? WHERE id = ?`, cheapHash(p.t, typed).PHC(), a.ID)
}

// totp gives a a new TOTP key, sealed as Pisati seals one, confirmed by
// the code of the step before now's, and returns it.
func (p *pisati) totp(a account.Account) auth.TOTPKey {
	p.t.Helper()
	var b [20]byte
	if _, err := rand.Read(b[:]); err != nil {
		p.t.Fatal(err)
	}
	key, err := auth.NewTOTPKey(b)
	if err != nil {
		p.t.Fatal(err)
	}
	sealed, err := p.keys.Seal(key.Raw(), app.TOTPField().Assoc(int64(a.ID)))
	if err != nil {
		p.t.Fatal(err)
	}
	p.exec(`UPDATE users SET totp_secret = ?, totp_last_step = ? WHERE id = ?`, sealed,
		int64(auth.StepOf(p.clock()))-1, a.ID)
	return key
}

// code returns key's code now, as a person types it.
func (p *pisati) code(key auth.TOTPKey) string {
	p.t.Helper()
	step := auth.StepOf(p.clock())
	if step < 0 {
		p.t.Fatal("the clock is before 1970, which has no TOTP step")
		return ""
	}
	return auth.HOTP(key, uint64(step)).Reveal()
}

// recoveryCodes gives a a set of recovery codes, and returns it.
func (p *pisati) recoveryCodes(a account.Account) []auth.RecoveryCode {
	p.t.Helper()
	set := make([]auth.RecoveryCode, 0, auth.RecoveryCodesPerSet)
	for range auth.RecoveryCodesPerSet {
		var b [15]byte
		if _, err := rand.Read(b[:]); err != nil {
			p.t.Fatal(err)
		}
		c, err := auth.NewRecoveryCode(b)
		if err != nil {
			p.t.Fatal(err)
		}
		d := c.Digest()
		p.exec(`INSERT INTO recovery_codes (user_id, code_hash) VALUES (?, ?)`, a.ID, d[:])
		set = append(set, c)
	}
	return set
}

// passkey gives a a passkey.
func (p *pisati) passkey(a account.Account) {
	p.t.Helper()
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		p.t.Fatal(err)
	}
	public, err := account.NewPublicID(b)
	if err != nil {
		p.t.Fatal(err)
	}
	// A credential as go-webauthn stores one, of no key: it signs nothing,
	// but the account holds it, and its page lists it.
	cred, err := json.Marshal(map[string]any{"id": b[:]})
	if err != nil {
		p.t.Fatal(err)
	}
	p.exec(`INSERT INTO passkeys (public_id, user_id, credential_id, credential, name, created_at)
		VALUES (?, ?, ?, ?, 'Passkey', 1)`, public.String(), a.ID, b[:], cred)
}

// fields returns the form the sign-in page posts: name and typed, and
// next when it is not empty.
func fields(name, typed, next string) url.Values {
	v := url.Values{}
	v.Set("username", name)
	v.Set("password", typed)
	if next != "" {
		v.Set("next", next)
	}
	return v
}

// post sends form, as a browser posts it, to target, with cookies.
func (p *pisati) post(target string, form url.Values, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	p.t.Helper()
	return p.do(request{method: http.MethodPost, target: target, body: form.Encode(), cookies: cookies})
}

// setCookie returns the cookie named name that w sets, as the browser
// sends it back, and whether w sets one, failing the test if it sets two.
func setCookie(t testing.TB, w *httptest.ResponseRecorder, name string) (*http.Cookie, bool) {
	t.Helper()
	var found *http.Cookie
	for _, v := range w.Header().Values("Set-Cookie") {
		c, err := http.ParseSetCookie(v)
		if err != nil {
			t.Fatalf("Set-Cookie %q: %v", v, err)
		}
		if c.Name != name {
			continue
		}
		if found != nil {
			t.Fatalf("two Set-Cookie of %s: %q", name, w.Header().Values("Set-Cookie"))
		}
		found = c
	}
	return found, found != nil
}

// firefoxOnMac is the agent the tests' sessions sign in from, unless
// they say otherwise.
var firefoxOnMac = auth.Agent{Browser: auth.BrowserFirefox, System: auth.SystemMacOS}

// signIn starts a session of a, signed in with m from agent, failing the
// test on an error, and returns its cookie as the browser sends it back.
func (p *pisati) signIn(a account.Account, m auth.Method, agent auth.Agent) *http.Cookie {
	p.t.Helper()
	c, err := p.sessions.Renew(p.t.Context(), a.ID, m, agent)
	if err != nil {
		p.t.Fatalf("Renew(%s, %s): %v", a.Username, m, err)
	}
	return requestCookie(c.Name, c.Value)
}

// loads reports whether the session cookie value names a live session.
func (p *pisati) loads(value string) bool {
	p.t.Helper()
	tok, ok := auth.ParseToken(value)
	if !ok {
		return false
	}
	_, live, err := p.sessions.Load(p.t.Context(), tok)
	if err != nil {
		p.t.Fatalf("Load: %v", err)
	}
	return live
}

// heldClock reads the wall clock, but while hold holds it at an instant,
// it reads that instant. Safe for concurrent use.
type heldClock struct {
	// at is the instant held, in Unix nanoseconds; 0 while none is.
	at atomic.Int64
}

func (c *heldClock) now() time.Time {
	if at := c.at.Load(); at != 0 {
		return time.Unix(0, at)
	}
	return time.Now()
}

// atOneInstant runs f with the site's clock held at the instant f is
// given, so that what f works out from that instant, as an app's code of
// a TOTP step, is what the site reads too, however long f takes: no step
// edge falls between them. A site whose clock the test gave runs f at its
// clock's reading, unheld.
func (p *pisati) atOneInstant(f func(now time.Time)) {
	if p.held == nil {
		f(p.clock())
		return
	}
	now := time.Now()
	p.held.at.Store(now.UnixNano())
	defer p.held.at.Store(0)
	f(now)
}

// testClock is a clock a test sets, safe for concurrent use. When onRead
// is set, each reading of the clock calls it first.
type testClock struct {
	millis atomic.Int64
	onRead atomic.Pointer[func()]
}

func newTestClock(at time.Time) *testClock {
	c := &testClock{}
	c.set(at)
	return c
}

func (c *testClock) now() time.Time {
	if f := c.onRead.Load(); f != nil {
		(*f)()
	}
	return time.UnixMilli(c.millis.Load())
}

func (c *testClock) set(at time.Time) { c.millis.Store(at.UnixMilli()) }

// request is one request a test sends: a browser's, unless it says
// otherwise.
type request struct {
	method, target, body string
	// header holds the request's headers, beyond those a browser sends
	// with a form: Sec-Fetch-Site same-origin and the site's Origin, for
	// any method but GET and HEAD. A header set to "" is left out.
	header map[string]string
	// length, when not 0, is the Content-Length the request declares;
	// -1 sends the body chunked, with no length.
	length  int64
	cookies []*http.Cookie
	remote  string
	// rawQuery, when not empty, is the query exactly as sent, unescaped.
	rawQuery string
	// stream, when not nil, is the body, sent chunked, in place of body.
	stream io.Reader
	// host, when not empty, is the Host the request names, which is
	// otherwise the site's.
	host string
}

// do sends req through the site, and returns the answer.
func (p *pisati) do(req request) *httptest.ResponseRecorder {
	p.t.Helper()
	if req.method == "" {
		req.method = http.MethodGet
	}
	r := httptest.NewRequestWithContext(p.t.Context(), req.method, req.target, strings.NewReader(req.body))
	r.Host = host
	if req.host != "" {
		r.Host = req.host
	}
	if req.remote != "" {
		r.RemoteAddr = req.remote
	}
	if req.method != http.MethodGet && req.method != http.MethodHead {
		r.Header.Set("Sec-Fetch-Site", "same-origin")
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for k, v := range req.header {
		if v == "" {
			r.Header.Del(k)
			continue
		}
		r.Header.Set(k, v)
	}
	switch {
	case req.length < 0:
		r.ContentLength = -1
		r.Body = io.NopCloser(strings.NewReader(req.body))
	case req.length > 0:
		r.ContentLength = req.length
	}
	if req.stream != nil {
		r.ContentLength = -1
		r.Body = io.NopCloser(req.stream)
	}
	for _, c := range req.cookies {
		r.AddCookie(c)
	}
	if req.rawQuery != "" {
		r.URL.RawQuery = req.rawQuery
		r.RequestURI = r.URL.Path + "?" + req.rawQuery
	}
	w := httptest.NewRecorder()
	p.h.ServeHTTP(w, r)
	return w
}

// page sends a GET for target, and fails the test unless it is answered
// with status and an HTML page, which it returns parsed.
func (p *pisati) page(target string, status int, cookies ...*http.Cookie) (*httptest.ResponseRecorder, *html.Node) {
	p.t.Helper()
	w := p.do(request{target: target, cookies: cookies})
	if w.Code != status {
		p.t.Fatalf("GET %s = %d, want %d; body:\n%s", target, w.Code, status, w.Body.String())
	}
	return w, parse(p.t, w)
}

// records returns each JSON record logged since the site was made.
func (p *pisati) records() []map[string]any {
	p.t.Helper()
	var out []map[string]any
	sc := bufio.NewScanner(strings.NewReader(p.logs.String()))
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		var rec map[string]any
		if err := json.Unmarshal(sc.Bytes(), &rec); err != nil {
			p.t.Fatalf("a log line is not JSON: %v: %s", err, sc.Text())
		}
		out = append(out, rec)
	}
	return out
}

// parse returns w's body parsed as HTML, failing the test unless it is
// sent as HTML.
func parse(t testing.TB, w *httptest.ResponseRecorder) *html.Node {
	t.Helper()
	if ct := w.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Fatalf("Content-Type %q, want text/html; charset=utf-8", ct)
	}
	doc, err := html.Parse(strings.NewReader(w.Body.String()))
	if err != nil {
		t.Fatalf("the page is not HTML: %v", err)
	}
	return doc
}

// all returns every element under n named tag, in document order.
func all(n *html.Node, tag string) []*html.Node {
	var out []*html.Node
	for d := range n.Descendants() {
		if d.Type == html.ElementNode && d.Data == tag {
			out = append(out, d)
		}
	}
	return out
}

// attr returns n's attribute key, and whether n has it.
func attr(n *html.Node, key string) (string, bool) {
	for _, a := range n.Attr {
		if a.Namespace == "" && a.Key == key {
			return a.Val, true
		}
	}
	return "", false
}

// text returns the text n holds, with runs of space made one.
func text(n *html.Node) string {
	var b strings.Builder
	for d := range n.Descendants() {
		if d.Type == html.TextNode {
			b.WriteString(d.Data)
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// byAttr returns the elements named tag under n whose attribute key is
// val.
func byAttr(n *html.Node, tag, key, val string) []*html.Node {
	var out []*html.Node
	for _, e := range all(n, tag) {
		if v, ok := attr(e, key); ok && v == val {
			out = append(out, e)
		}
	}
	return out
}

// one returns the one element in list, failing the test unless there is
// exactly one.
func one(t *testing.T, list []*html.Node, what string) *html.Node {
	t.Helper()
	if len(list) != 1 {
		t.Fatalf("%d of %s, want exactly one", len(list), what)
	}
	return list[0]
}

// nonceRE finds the nonce in a Content-Security-Policy.
var nonceRE = regexp.MustCompile(`'nonce-([^']+)'`)

// nonceOf returns the nonce w's policy allows scripts by.
func nonceOf(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	m := nonceRE.FindStringSubmatch(w.Header().Get("Content-Security-Policy"))
	if m == nil {
		t.Fatalf("the policy %q has no nonce", w.Header().Get("Content-Security-Policy"))
	}
	return m[1]
}

// wantCache fails the test unless w has Cache-Control cc, and, for the
// public answer, Vary: Cookie.
func wantCache(t testing.TB, w *httptest.ResponseRecorder, cc, when string) {
	t.Helper()
	if got := w.Header().Get("Cache-Control"); got != cc {
		t.Errorf("%s: Cache-Control %q, want %q", when, got, cc)
	}
	vary := strings.Join(w.Header().Values("Vary"), ",")
	if cc == publicPage && !strings.Contains(vary, "Cookie") {
		t.Errorf("%s: Vary %q, want Cookie in it", when, vary)
	}
}

// queuedJobs is a Jobs that queues nothing: the jobs a change of role
// causes are the app tests' to check.
type queuedJobs struct{}

func (queuedJobs) InsertTx(context.Context, *sql.Tx, river.JobArgs) (bool, error) { return true, nil }

func (queuedJobs) InsertTxAt(context.Context, *sql.Tx, river.JobArgs, time.Time) (bool, error) {
	return true, nil
}
