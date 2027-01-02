// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/a-h/templ"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/gophersite"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/maths"
	"github.com/pisati-platform/pisati/internal/telemetry"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// Access is who may use a route: *Public, anyone; *SignedIn, a visitor
// whose session may do all its account's role allows; *Enrolling, a
// visitor with any live session; or *Admin, the site's owner or an admin.
// Each is a pointer type, so a value of the struct alone is no Access.
//
//sumtype:decl
type Access interface {
	access()
}

// Public is a route anyone may use.
type Public struct{}

// SignedIn is a route only a visitor signed in with a session of
// account.ScopeFull may use. A visitor with no session is sent to sign
// in, with 303 See Other to /login, which carries as next the page to
// come back to, as returnPage gives it; one whose session may only set up
// its sign-in methods, or set up a new second factor after a recovery, is
// sent to do that, with 303 See Other to /enrol.
type SignedIn struct{}

// Enrolling is a route any visitor with a live session may use, whatever
// it may do, as setting up how the account signs in is. A visitor with no
// session is sent to sign in, as for SignedIn.
type Enrolling struct{}

// Admin is a route of the admin panel, which only a full session of an
// active owner or admin of the site may use, as app.Panel.Enter reads the
// account at the time of the request. Its check comes before anything
// else Route adds: a visitor with no session is sent to sign in, as for
// SignedIn; any other visitor it refuses is answered as the same request
// to a path no route takes (asMissing), its method, headers and body
// kept, so that the answer is the site's for a missing page, 404 or 405
// alike, with none of the route's headers and before its body limit. A
// session that may use the panel but has not stepped up lately is let
// through, and the page's use case sends it to confirm it is its user.
// The site's own handler checks every request for a path of the panel
// so, whether or not a route takes it (adminGate).
type Admin struct{}

func (*Public) access()    {}
func (*SignedIn) access()  {}
func (*Enrolling) access() {}
func (*Admin) access()     {}

// Each variant is an Access as a pointer, and only as one.
var (
	_ Access = (*Public)(nil)
	_ Access = (*SignedIn)(nil)
	_ Access = (*Enrolling)(nil)
	_ Access = (*Admin)(nil)
)

// noBody is the body limit of a route that takes none, as a GET: a
// request that declares a body is answered 413.
const noBody httpx.ByteLimit = 0

// The pages the access checks send a visitor to.
const (
	// signInPath is the sign-in page.
	signInPath = "/login"
	// enrolPath is where a session sets up its account's sign-in methods.
	enrolPath = "/enrol"
)

// Route registers h on mux for pattern, and is the only way a route is
// registered: it declares who may use the route, a, whether its
// responses are cross-origin isolated, iso, and how much body a request
// to it may carry, limit, in one place. A request it matches first tells
// telemetry its route (telemetry.RecordRoute), then gets iso's headers,
// then is answered 413 when it declares more body than limit, then gets
// a's check, and then reaches h with its body held to limit
// (httpx.BodyLimit). A visitor a's check refuses is sent on as s sends
// one, with returnPage's next: a request too large is refused before
// anything looks at who sent it, but on a route of *Admin, whose check
// comes first, before telemetry's route alone. NewSite registers the site's routes on
// its own mux; a test may register one on another.
//
// A route whose path holds a token, as its pattern's {token} names it,
// hides it as hideToken does, before anything else: its log records show
// the pattern's path, no cache stores its answers, and they are sent with
// Referrer-Policy: no-referrer. Its path must be one of TokenPaths, from
// which main masks the access log's paths by their prefix.
//
// While the site is not set up, a page's route, a GET's, answers with the
// page that says so, as setUpFirst does, once iso's headers are set and
// before the body limit and a's check: but the routes beforeSetUp names,
// which serve all the same.
//
// A nil s, mux, Access or h, a pattern mux refuses, and a token in a
// path TokenPaths does not name, is a bug, and Route panics on it, as the
// site's routes are registered once, at start.
func (s *Site) Route(mux *http.ServeMux, pattern string, a Access, iso httpx.Isolation, limit httpx.ByteLimit, h http.Handler) {
	if s == nil || mux == nil || h == nil {
		panic("web.Site.Route was given no site, no mux or no handler for " + pattern + ", which is a bug in Pisati")
	}
	shown := pattern[max(strings.IndexByte(pattern, '/'), 0):]
	tokened := strings.Contains(shown, tokenWildcard)
	if tokened && !slices.Contains(TokenPaths(), shown) {
		panic("web.Site.Route was given " + pattern + ", whose path holds a token but is not one of web.TokenPaths, " +
			"which is a bug in Pisati")
	}
	var checked http.Handler
	admin := false
	switch a.(type) {
	case *Public:
		checked = h
	case *SignedIn:
		checked = s.signedIn(h)
	case *Enrolling:
		checked = s.enrolling(h)
	case *Admin:
		checked, admin = h, true
	default:
		panic("web.Site.Route was given no Access for " + pattern + ", which is a bug in Pisati")
	}
	limited := httpx.BodyLimit(limit, s)(checked)
	if !beforeSetUp(pattern) {
		limited = s.setUpFirst(limited)
	}
	served := iso.Middleware()(limited)
	if admin {
		served = s.admitted(served)
	}
	if tokened {
		served = hideToken(served, shown)
	}
	if mux == s.mux {
		s.patterns = append(s.patterns, pattern)
	}
	mux.Handle(pattern, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		telemetry.RecordRoute(r)
		served.ServeHTTP(w, r)
	}))
}

// signedIn serves next a request whose session is of account.ScopeFull,
// sends one whose session may only enrol or recover to /enrol, and any
// other to sign in.
func (s *Site) signedIn(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess, ok := SessionFrom(r.Context())
		if !ok {
			s.redirectToSignIn(w, r)
			return
		}
		switch scope := sess.Scope(); scope {
		case account.ScopeFull:
			next.ServeHTTP(w, r)
		case account.ScopeEnrol, account.ScopeRecover:
			redirectTo(w, enrolPath)
		default:
			// Only a session whose method is not one of auth's has no
			// scope: a bug, which may do nothing.
			s.serverError(w, r, fmt.Errorf("a session has the scope %d, which web does not know, which is a bug in "+
				"Pisati", scope))
		}
	})
}

// enrolling serves next a request with a live session, and sends any
// other to sign in.
func (s *Site) enrolling(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := SessionFrom(r.Context()); !ok {
			s.redirectToSignIn(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// redirectTo answers with 303 See Other to path, a page of the site, which
// no cache keeps: where it sends depends on the session.
func redirectTo(w http.ResponseWriter, path string) {
	w.Header().Set("Location", path)
	w.Header().Set("Cache-Control", noStore)
	w.WriteHeader(http.StatusSeeOther)
}

// Site is Pisati's public website: every route it serves, behind one
// cache policy, and the pages and error pages they answer with. Make one
// with NewSite, once, in main. The zero Site serves nothing: its methods
// are a bug, and panic.
type Site struct {
	assets *Assets
	secure bool
	// origin is the base URL's String: what a Referer of this site starts
	// with.
	origin string
	log    *slog.Logger
	// signIns counts the answers to the sign-in's steps.
	signIns telemetry.SignIns
	// reports is the limiter of CSP reports, as middleware; signInLimit
	// the sign-in's limiter, which every one of its steps passes;
	// setupLimit the setup page's, which its form passes;
	// newAccountLimit the one the forms that make an account share: the
	// sign-up page's and an invite's; and inviteLimit the form's that
	// makes an invite.
	reports, signInLimit, setupLimit, newAccountLimit, inviteLimit httpx.Middleware
	// resetLimit is the limiter of the form that asks for a password reset
	// link.
	resetLimit httpx.Middleware
	// previewLimit is the limiter of the writer's previews, shareLimit
	// that of the views of share links, and autosaveLimit that of the
	// pad's saves as the writer types; unlockLimit that of the tries at a
	// password blog's password, and searchLimit that of every search.
	previewLimit, shareLimit, autosaveLimit, unlockLimit, searchLimit httpx.Middleware
	// inboxLimit is the limiter of the posts to the inboxes, by address,
	// and inboxHosts the one they spend from by the host of the server
	// that signed them; documentLimit is the limiter of the ActivityPub
	// documents, and webFingerLimit that of WebFinger and NodeInfo; and
	// followLimit that of a reader's follows of a blog from another
	// server.
	inboxLimit, documentLimit, webFingerLimit, followLimit httpx.Middleware
	inboxHosts                                             *httpx.Limiter
	// subscribeLimit is the limiter of the subscribe form's posts.
	subscribeLimit httpx.Middleware
	// importLimit is the limiter of the imports of files, by account.
	importLimit *httpx.Limiter
	// The editor shares one account bucket for document and check, with
	// a separate bucket for drawing.
	editorOpenLimit, editorDrawLimit *httpx.Limiter
	// importSlots holds a place for each import being served, up to
	// maxImports at once across the site.
	importSlots chan struct{}
	// importing holds the public ID of each account whose import is being
	// served, as an account has one at a time.
	importing sync.Map
	// exports counts the exports being served, which exportLimited caps.
	exports exportPlaces
	// clock tells the time an export's own limit counts from.
	clock func() time.Time
	// fed says whether federation is on; docs builds the documents the
	// federation's routes serve; verifier checks the signature of a
	// request for one; and inbox receives activities, nil for a site that
	// cannot federate.
	fed      *app.Federation
	docs     *app.FedDocs
	verifier *app.Verifier
	inbox    *app.Inbox
	// newAccounts is the limiter newAccountLimit spends from, which the
	// provider's callback spends from too when it makes an account, and ip
	// finds each request's client for it.
	newAccounts *httpx.Limiter
	ip          httpx.ClientIP
	// The use cases the account pages run on. The sessions, the flows and
	// the sign-in have pages; the others are for the account pages still
	// to be built.
	sessions    *app.Sessions
	accounts    *app.Accounts
	settings    *app.Settings
	securityLog *app.SecurityLog
	flows       *app.Flows
	credentials *app.Credentials
	throttle    *app.Throttle
	signIn      *app.SignIn
	notices     *app.Notices
	enrolment   *app.Enrolment
	stepUp      *app.StepUp
	manage      *app.Manage
	writing     *app.Writing
	links       *app.Links
	setup       *app.Setup
	signups     *app.Signups
	invites     *app.Invites
	passkeys    *app.Passkeys
	tokens      *app.Tokens
	apps        *app.Apps
	blogs       *app.Blogs
	followers   *app.FollowerControls
	followForm  *app.FollowForm
	posts       *app.Posts
	shares      *app.Shares
	imports     *app.Import
	unlocks     *app.Unlocks
	// addresses keeps the account's email address, resets resets a
	// password by a mailed link, and mail is whether the site sends mail.
	addresses *app.Addresses
	resets    *app.Resets
	news      *app.Newsletter
	// postEmail is a post's email page.
	postEmail *app.PostEmail
	replyTo   *app.ReplyTo
	subs      *app.Subscriptions
	// subscribers is a blog's subscribers page, and unsub the newsletter's
	// unsubscribe link.
	subscribers *app.Subscribers
	unsub       *app.Unsubscribe
	mail        bool
	// gopher is where the site serves Gopher, the zero Origin while it is
	// off.
	gopher gophersite.Origin
	// maths are the files a page showing maths loads.
	maths *mathsAssets
	// oidc is the site's OIDC provider's use case: the zero OIDC, as serve
	// gives a site with none, or nil, either of which offers none, and
	// whose provider routes are 404.
	oidc *app.OIDC
	// ways is how the site lets an account sign in.
	ways app.SignInWays
	// started is when this Pisati started, in UTC.
	started time.Time
	// read reads a blog's pages, and mode is the site's mode.
	read *app.Reading
	// reader reads the site-wide reader.
	reader *app.Reader
	// search searches a blog, the site and a writer's own posts.
	search *app.Search
	// sitePages reads the site's About and Privacy pages.
	sitePages *app.SitePages
	// panel reads what the admin panel shows, and moderation allows an
	// account new blogs again; version is this Pisati's, which the
	// panel's overview names.
	panel      *app.Panel
	moderation *app.Moderation
	version    string
	// adminReports reads and closes the reports other servers sent, and
	// adminSearch searches for the panel.
	adminReports *app.Reports
	adminSearch  *app.AdminSearch
	// adminMail queues the panel's messages, adminHistory reads its
	// history, adminDigest holds the daily email's switch, and jobs queues
	// the job that follows a change of the embed hosts.
	adminMail    *app.AdminMail
	adminHistory *app.AdminHistory
	adminDigest  *app.AdminDigest
	jobs         app.Jobs
	// feeds writes the feeds, and sitemaps the sitemap and robots.txt.
	feeds    *app.Feeds
	sitemaps *app.Sitemaps
	mode     site.Mode
	// patterns are the patterns of the site's own routes, as Route
	// registered them on mux.
	patterns []string
	// mux holds every route, and handler is mux inside the cache policy.
	mux     *http.ServeMux
	handler http.Handler
}

// NewSite returns the site d describes. It returns an error naming each
// field of d that is missing: nil, the zero BaseURL, or a use case its
// constructor did not make, as its Made says. A Limiter not made by
// httpx.NewLimiter is a bug, and NewSite panics on it.
func NewSite(d Deps) (*Site, error) {
	if err := errors.Join(newSiteMissingDeps(d)...); err != nil {
		return nil, err
	}
	mathsFiles, err := newMathsAssets(maths.Assets())
	if err != nil {
		return nil, err
	}
	s := &Site{
		assets: d.Assets, secure: d.Base.IsHTTPS(), origin: d.Base.String(), log: d.Log, signIns: d.SignIns,
		newAccounts: d.Limiters.NewAccount, ip: d.IP,
		sessions: d.Sessions, accounts: d.Accounts, settings: d.Settings, securityLog: d.SecurityLog, flows: d.Flows,
		credentials: d.Credentials, throttle: d.Throttle, signIn: d.SignIn, notices: d.Notices, enrolment: d.Enrolment,
		stepUp: d.StepUp, manage: d.Manage, writing: d.Writing, links: d.Links, setup: d.Setup, signups: d.Signups, invites: d.Invites,
		passkeys: d.Passkeys, tokens: d.Tokens, apps: d.Apps, blogs: d.Blogs, followers: d.Followers, followForm: d.FollowForm, posts: d.Posts, shares: d.Shares, maths: mathsFiles, oidc: d.OIDC, ways: d.Ways,
		started: d.Started.UTC(), read: d.Reading, reader: d.Reader, feeds: d.Feeds, sitemaps: d.Sitemaps, mode: d.Mode, unlocks: d.Unlocks,
		search: d.Search, sitePages: d.SitePages, panel: d.Panel, moderation: d.Moderation, version: d.Version, adminReports: d.AdminReports, adminSearch: d.AdminSearch, adminMail: d.AdminMail, adminHistory: d.AdminHistory, adminDigest: d.AdminDigest, jobs: d.Jobs, addresses: d.Addresses, resets: d.Resets, news: d.Newsletter, postEmail: d.PostEmail, replyTo: d.ReplyTo, subs: d.Subscriptions, subscribers: d.Subscribers, unsub: d.Unsubscribe, mail: d.Mail, gopher: d.Gopher, fed: d.Federation, docs: d.FedDocs, verifier: d.Verifier, inbox: d.Inbox,
		inboxHosts: d.Limiters.InboxHost, imports: d.Import, importLimit: d.Limiters.Import,
		editorOpenLimit: d.Limiters.EditorOpen, editorDrawLimit: d.Limiters.EditorDraw,
		importSlots: make(chan struct{}, maxImports), clock: d.Clock,
	}
	// The limiters answer a client they refuse with the site's own page.
	s.reports, s.signInLimit = d.Reports.Middleware(d.IP, s), d.Limiters.SignIn.Middleware(d.IP, s)
	s.setupLimit, s.newAccountLimit = d.Limiters.Setup.Middleware(d.IP, s), d.Limiters.NewAccount.Middleware(d.IP, s)
	s.resetLimit = d.Limiters.Reset.Middleware(d.IP, s)
	s.inviteLimit = d.Limiters.Invites.Middleware(d.IP, s)
	s.previewLimit, s.shareLimit = d.Limiters.Preview.Middleware(d.IP, s), d.Limiters.Share.Middleware(d.IP, s)
	s.autosaveLimit = d.Limiters.Autosave.Middleware(d.IP, s)
	s.unlockLimit, s.searchLimit = d.Limiters.Unlock.Middleware(d.IP, s), d.Limiters.Search.Middleware(d.IP, s)
	s.inboxLimit, s.documentLimit = d.Limiters.Inbox.Middleware(d.IP, s), d.Limiters.Documents.Middleware(d.IP, s)
	s.webFingerLimit, s.followLimit = d.Limiters.WebFinger.Middleware(d.IP, s), d.Limiters.Follow.Middleware(d.IP, s)
	s.subscribeLimit = d.Limiters.Subscribe.Middleware(d.IP, subscribeRefuser{s: s})
	s.mux = http.NewServeMux()
	s.routes(s.mux)
	s.handler = cachePolicy(s.hideTokens(s.adminGate(s.mux)))
	return s, nil
}

// siteDepMissing is the error NewSite reports for a field of Deps that is
// missing; what says what the field should have held.
func siteDepMissing(field, what string) error {
	return fmt.Errorf("web.NewSite was given no Deps.%s: %s, which is a bug in Pisati", field, what)
}

// siteMadeDep is a field of Deps that a constructor must have made: made
// is the error its Made, or the like, returns, nil when it was made.
type siteMadeDep struct {
	field, what string
	made        error
}

// siteMailDep is a use case of Deps that a constructor must have made with
// the site's own Deps.Mail: mailOn says whether it was, and is called only
// once made is nil.
type siteMailDep struct {
	field, what string
	made        error
	mailOn      func() bool
}

// newSiteMissingDeps returns an error for each field of d that is missing
// or does not agree with Deps.Mail, in the order of Deps' checks.
func newSiteMissingDeps(d Deps) []error {
	var errs []error
	errs = append(errs, newSiteMissingShell(d)...)
	errs = append(errs, newSiteMissingLimiters(d.Limiters)...)
	errs = append(errs, newSiteMissingUseCases(d)...)
	errs = append(errs, newSiteMissingMailUses(d)...)
	if d.Mode.String() == "" {
		errs = append(errs, fmt.Errorf("web.NewSite was given the Deps.Mode %d, which is none of the modes, which is a bug "+
			"in Pisati", d.Mode))
	}
	if d.Started.IsZero() {
		errs = append(errs, siteDepMissing("Started", "when this Pisati started (the zero time)"))
	}
	if d.Clock == nil {
		errs = append(errs, siteDepMissing("Clock", "the clock that tells the time"))
	}
	if d.Version == "" {
		errs = append(errs, siteDepMissing("Version", "this Pisati's version"))
	}
	return errs
}

// newSiteMissingShell returns an error for each of d's assets, base URL,
// CSP report limiter and ClientIP that is missing.
func newSiteMissingShell(d Deps) []error {
	var errs []error
	if d.Assets == nil {
		errs = append(errs, siteDepMissing("Assets", "the stylesheets and scripts that pages load"))
	}
	if d.Base == (config.BaseURL{}) {
		errs = append(errs, siteDepMissing("Base", "the site's base URL (the zero BaseURL)"))
	}
	if d.Reports == nil {
		errs = append(errs, siteDepMissing("Reports", "the limiter of CSP reports"))
	}
	if d.IP == nil {
		errs = append(errs, siteDepMissing("IP", "the ClientIP that finds each client"))
	}
	return errs
}

// newSiteMissingLimiters returns an error for each limiter of l that is
// nil: first the site's own, in order, then the federation's, in no
// particular order.
func newSiteMissingLimiters(l Limiters) []error {
	var errs []error
	for _, c := range []struct {
		field, what string
		l           *httpx.Limiter
	}{
		{"SignIn", "the limiter of the sign-in's steps", l.SignIn},
		{"NewAccount", "the limiter of the forms that make an account", l.NewAccount},
		{"Setup", "the limiter of the setup page", l.Setup},
		{"Reset", "the limiter of the form that asks for a password reset link", l.Reset},
		{"Invites", "the limiter of the form that makes an invite", l.Invites},
		{"Preview", "the limiter of the writer's previews", l.Preview},
		{"Share", "the limiter of the views of share links", l.Share},
		{"Autosave", "the limiter of the pad's saves as the writer types", l.Autosave},
		{"Unlock", "the limiter of the tries at a password blog's password", l.Unlock},
		{"Search", "the limiter of searches", l.Search},
		{"Subscribe", "the limiter of the subscribe form", l.Subscribe},
		{"Import", "the limiter of the imports of files", l.Import},
		{"EditorOpen", "the limiter of opening and checking editor documents", l.EditorOpen},
		{"EditorDraw", "the limiter of editor drawings", l.EditorDraw},
	} {
		if c.l == nil {
			errs = append(errs, siteDepMissing("Limiters."+c.field, c.what))
		}
	}
	for field, fl := range map[string]*httpx.Limiter{
		"Inbox": l.Inbox, "InboxHost": l.InboxHost, "Documents": l.Documents,
		"WebFinger": l.WebFinger, "Follow": l.Follow,
	} {
		if fl == nil {
			errs = append(errs, siteDepMissing("Limiters."+field, "a limiter of the federation's routes"))
		}
	}
	return errs
}

// newSiteMissingUseCases returns an error for each use case of d, and the
// verifier and logger among them, that is missing.
func newSiteMissingUseCases(d Deps) []error {
	var errs []error
	errs = append(errs, newSiteUnmade([]siteMadeDep{
		{"Federation", "a Federation that app.NewFederation made", d.Federation.Made()},
		{"FedDocs", "FedDocs that app.NewFedDocs made", d.FedDocs.Made()},
	})...)
	if d.Verifier == nil {
		errs = append(errs, siteDepMissing("Verifier", "a Verifier that app.NewVerifier made"))
	}
	if d.Log == nil {
		errs = append(errs, siteDepMissing("Log", "the logger"))
	}
	if d.Writing == nil {
		errs = append(errs, siteDepMissing("Writing", "the account editor preference use case"))
	}
	if d.Jobs == nil {
		errs = append(errs, siteDepMissing("Jobs", "the queue of jobs, which a change of the embed hosts adds to"))
	}
	return append(errs, newSiteUnmade([]siteMadeDep{
		{"SignIns", "the counter of sign-in attempts that telemetry.Providers.SignIns returns", d.SignIns.Made()},
		{"Sessions", "Sessions that app.NewSessions made", d.Sessions.Made()},
		{"Accounts", "Accounts that app.NewAccounts made", d.Accounts.Made()},
		{"Settings", "Settings that app.NewSettings made", d.Settings.Made()},
		{"SecurityLog", "a SecurityLog that app.NewSecurityLog made", d.SecurityLog.Made()},
		{"Flows", "Flows that app.NewFlows made", d.Flows.Made()},
		{"Credentials", "Credentials that app.NewCredentials made", d.Credentials.Made()},
		{"Throttle", "a Throttle that app.NewThrottle made", d.Throttle.Made()},
		{"SignIn", "a SignIn that app.NewSignIn made", d.SignIn.Made()},
		{"Notices", "Notices that app.NewNotices made", d.Notices.Made()},
		{"Enrolment", "an Enrolment that app.NewEnrolment made", d.Enrolment.Made()},
		{"StepUp", "a StepUp that app.NewStepUp made", d.StepUp.Made()},
		{"Manage", "a Manage that app.NewManage made", d.Manage.Made()},
		{"Links", "Links that app.NewLinks made", d.Links.Made()},
		{"Setup", "a Setup that app.NewSetup made", d.Setup.Made()},
		{"Signups", "Signups that app.NewSignups made", d.Signups.Made()},
		{"Invites", "Invites that app.NewInvites made with Flows, which keep the invites page's step", d.Invites.Steps()},
		{"Passkeys", "Passkeys that app.NewPasskeys made", d.Passkeys.Made()},
		{"Apps", "Apps that app.NewApps made", d.Apps.Made()},
		{"Tokens", "Tokens that app.NewTokens made", d.Tokens.Made()},
		{"Blogs", "Blogs that app.NewBlogs made", d.Blogs.Made()},
		{"Followers", "FollowerControls that app.NewFollowerControls made", d.Followers.Made()},
		{"FollowForm", "FollowForm that app.NewFollowForm made", d.FollowForm.Made()},
		{"Posts", "Posts that app.NewPosts made", d.Posts.Made()},
		{"Import", "an Import that app.NewImport made", d.Import.Made()},
		{"Shares", "Shares that app.NewShares made", d.Shares.Made()},
		{"Unlocks", "Unlocks that app.NewUnlocks made", d.Unlocks.Made()},
		{"Reading", "Reading that app.NewReading made", d.Reading.Made()},
		{"Reader", "Reader that app.NewReader made", d.Reader.Made()},
		{"Feeds", "Feeds that app.NewFeeds made", d.Feeds.Made()},
		{"Sitemaps", "Sitemaps that app.NewSitemaps made", d.Sitemaps.Made()},
		{"Search", "Search that app.NewSearch made", d.Search.Made()},
		{"SitePages", "SitePages that app.NewSitePages made", d.SitePages.Made()},
		{"Panel", "a Panel that app.NewPanel made", d.Panel.Made()},
		{"Moderation", "Moderation that app.NewModeration made", d.Moderation.Made()},
		{"AdminReports", "Reports that app.NewReports made", d.AdminReports.Made()},
		{"AdminSearch", "an AdminSearch that app.NewAdminSearch made", d.AdminSearch.Made()},
		{"AdminHistory", "an AdminHistory that app.NewAdminHistory made", d.AdminHistory.Made()},
		{"AdminDigest", "an AdminDigest that app.NewAdminDigest made", d.AdminDigest.Made()},
	})...)
}

// newSiteUnmade returns an error for each of deps that its constructor did
// not make.
func newSiteUnmade(deps []siteMadeDep) []error {
	var errs []error
	for _, c := range deps {
		if c.made != nil {
			errs = append(errs, siteDepMissing(c.field, c.what))
		}
	}
	return errs
}

// newSiteMissingMailUses returns an error for each use case of d that
// sends mail and is missing, or was made with a MailOn that is not
// Deps.Mail.
func newSiteMissingMailUses(d Deps) []error {
	var errs []error
	for _, c := range []siteMailDep{
		{"Addresses", "Addresses that app.NewAddresses made", d.Addresses.Made(), d.Addresses.MailOn},
		{"Resets", "Resets that app.NewResets made", d.Resets.Made(), d.Resets.MailOn},
		{"Newsletter", "Newsletter that app.NewNewsletter made", d.Newsletter.Made(), d.Newsletter.MailOn},
		{"PostEmail", "PostEmail that app.NewPostEmail made", d.PostEmail.Made(), d.PostEmail.MailOn},
		{"ReplyTo", "ReplyTo that app.NewReplyTo made", d.ReplyTo.Made(), d.ReplyTo.MailOn},
		{"Subscriptions", "Subscriptions that app.NewSubscriptions made", d.Subscriptions.Made(), d.Subscriptions.MailOn},
		{"Subscribers", "Subscribers that app.NewSubscribers made", d.Subscribers.Made(), d.Subscribers.MailOn},
		{"Unsubscribe", "Unsubscribe that app.NewUnsubscribe made", d.Unsubscribe.Made(), d.Unsubscribe.MailOn},
		{"AdminMail", "AdminMail that app.NewAdminMail made", d.AdminMail.Made(), d.AdminMail.MailOn},
	} {
		if c.made != nil {
			errs = append(errs, siteDepMissing(c.field, c.what))
		} else if on := c.mailOn(); on != d.Mail {
			errs = append(errs, fmt.Errorf("web.NewSite was given Deps.Mail %t, but Deps.%s was made with MailOn %t, "+
				"which is a bug in Pisati", d.Mail, c.field, on))
		}
	}
	return errs
}

// Handler returns the site's handler: a mux holding every route, each
// registered with Route, inside the cache policy, which decides what a
// cache may keep of every response it sends, and hiding the token of any
// path that holds one, whatever answers it, as hideTokens does, and
// checking every request for a path of the admin panel first, as
// adminGate does. It is the last of the
// public listener's middleware, after SessionMiddleware, whose session it
// reads. Every call returns the same handler.
func (s *Site) Handler() http.Handler {
	s.made()
	return s.handler
}

// Missing returns the handler that answers every request as Handler
// answers the same request to a path no route takes, its method, headers,
// query and body kept: the site's missing page, for a part of the site
// that is turned off, as the API is while the site has it off. Every call
// returns a handler that serves the same.
func (s *Site) Missing() http.Handler {
	s.made()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.handler.ServeHTTP(w, asMissingPath(r))
	})
}

// routes registers every route of the site on mux.
func (s *Site) routes(mux *http.ServeMux) {
	// The reading pages, the site's front page among them, go through
	// one dispatcher, which names each address's own route.
	s.Route(mux, "GET /{$}", &Public{}, httpx.NotIsolated, noBody, http.HandlerFunc(s.reading))
	// The sign-in's pages depend on the site's settings and the browser's
	// flow, so no cache keeps them. Each of its steps passes the sign-in's
	// own limiter.
	s.Route(mux, "GET "+signInPath, &Public{}, httpx.Isolated, noBody, storeNothing(http.HandlerFunc(s.signInPage)))
	s.Route(mux, "POST "+signInPath, &Public{}, httpx.Isolated, httpx.FormLimit, s.signInLimit(http.HandlerFunc(s.signInPost)))
	s.Route(mux, "GET "+codePath, &Public{}, httpx.Isolated, noBody, storeNothing(http.HandlerFunc(s.codePage)))
	s.Route(mux, "POST "+codePath, &Public{}, httpx.Isolated, httpx.FormLimit, s.signInLimit(http.HandlerFunc(s.codePost)))
	// The passkey ceremonies: each one's options, and the form its
	// response is posted with, which pass the sign-in's limiter, as every
	// step of a sign-in and every check of a credential does, with a body
	// a passkey's response fits in. No cache keeps any of them: the
	// options start a ceremony of the browser's own.
	for path, h := range map[string]http.HandlerFunc{
		signInPasskeyPath + optionsSuffix: s.signInPasskeyOptions,
		signInPasskeyPath:                 s.signInPasskey,
		codePasskeyPath + optionsSuffix:   s.codePasskeyOptions,
		codePasskeyPath:                   s.codePasskey,
	} {
		s.Route(mux, "POST "+path, &Public{}, httpx.Isolated, httpx.PasskeyLimit, s.signInLimit(storeNothing(h)))
	}
	// The sign-in page's autofill asks for its options as the page loads,
	// on every view: the page limiter judges it, as it judges the page.
	s.Route(mux, "POST "+autofillOptionsPath, &Public{}, httpx.Isolated, httpx.PasskeyLimit,
		storeNothing(http.HandlerFunc(s.signInPasskeyOptions)))
	for path, h := range map[string]http.HandlerFunc{
		enrolPasskeyPath + optionsSuffix:   s.enrolPasskeyOptions,
		enrolPasskeyPath:                   s.enrolPasskey,
		confirmPasskeyPath + optionsSuffix: s.confirmPasskeyOptions,
		confirmPasskeyPath:                 s.confirmPasskey,
	} {
		s.Route(mux, "POST "+path, &Enrolling{}, httpx.Isolated, httpx.PasskeyLimit, s.signInLimit(storeNothing(h)))
	}
	for path, h := range map[string]http.HandlerFunc{
		accountPasskeysPath:         s.addPasskey,
		accountPasskeyRenamePattern: s.renamePasskey,
		accountPasskeyRemovePattern: s.removePasskey,
	} {
		s.Route(mux, "POST "+path, &SignedIn{}, httpx.Isolated, httpx.PasskeyLimit, s.signInLimit(storeNothing(h)))
	}
	s.Route(mux, "GET "+accountPasskeyNewPath, &SignedIn{}, httpx.Isolated, noBody,
		storeNothing(http.HandlerFunc(s.addPasskeyPage)))
	// A try at a password blog's password passes the unlock limiter, beside
	// the blog's own slowing; no cache keeps the answer.
	s.Route(mux, "POST "+unlockPath, &Public{}, httpx.NotIsolated, httpx.FormLimit,
		storeNothing(s.unlockLimit(http.HandlerFunc(s.unlockPost))))
	s.Route(mux, "POST /_/theme", &Public{}, httpx.NotIsolated, httpx.FormLimit, http.HandlerFunc(s.setTheme))
	s.Route(mux, "POST /_/csp-report", &Public{}, httpx.NotIsolated, httpx.CSPReportLimit, s.reports(http.HandlerFunc(s.cspReport)))
	s.Route(mux, "GET "+accountPath, &SignedIn{}, httpx.Isolated, noBody, storeNothing(http.HandlerFunc(s.accountPage)))
	s.Route(mux, "POST "+accountEditorPath, &SignedIn{}, httpx.Isolated, httpx.FormLimit,
		storeNothing(http.HandlerFunc(s.setEditor)))
	// A step-up and every form of the account's page that checks a
	// password or a code pass the sign-in's limiter, as a sign-in's steps
	// do. The confirm page takes any session, which it sends to set up
	// what it lacks first when it is not full.
	s.Route(mux, "GET "+confirmPath, &Enrolling{}, httpx.Isolated, noBody, storeNothing(http.HandlerFunc(s.confirmPage)))
	s.Route(mux, "POST "+confirmPath, &Enrolling{}, httpx.Isolated, httpx.FormLimit,
		s.signInLimit(storeNothing(http.HandlerFunc(s.confirmPost))))
	for path, h := range map[string]http.HandlerFunc{
		accountPasswordPath:       s.changePassword,
		accountPasswordRemovePath: s.removePassword,
		accountTOTPPath:           s.setUpTOTP,
		accountTOTPRemovePath:     s.removeTOTP,
		accountCodesPath:          s.newCodes,
	} {
		s.Route(mux, "POST "+path, &SignedIn{}, httpx.Isolated, httpx.FormLimit, s.signInLimit(storeNothing(h)))
	}
	// The new set of recovery codes is the session's alone, so no cache
	// keeps its page.
	s.Route(mux, "GET "+accountCodesPath, &SignedIn{}, httpx.Isolated, noBody, storeNothing(http.HandlerFunc(s.newCodesPage)))
	s.Route(mux, "POST "+accountCodesSavePath, &SignedIn{}, httpx.Isolated, httpx.FormLimit,
		storeNothing(http.HandlerFunc(s.saveCodes)))
	s.Route(mux, "POST "+accountRevokePattern, &SignedIn{}, httpx.Isolated, httpx.FormLimit,
		storeNothing(http.HandlerFunc(s.revokeSession)))
	s.Route(mux, "POST "+accountRevokeOthersPath, &SignedIn{}, httpx.Isolated, httpx.FormLimit,
		storeNothing(http.HandlerFunc(s.revokeOthers)))
	// A notice shows on every account page, the set-up's among them, so
	// any session may dismiss one. A GET of the path finds no page: the
	// site's 404.
	s.Route(mux, "POST "+dismissPattern, &Enrolling{}, httpx.Isolated, httpx.FormLimit,
		storeNothing(http.HandlerFunc(s.dismissNotice)))
	// The enrolment's pages are the session's alone, and hold a key or
	// codes, so no cache keeps them. A code that proves the account's
	// second factor, and the app's form, which may check the current
	// password, pass the sign-in's limiter, as a sign-in's code does.
	s.Route(mux, "GET "+enrolPath, &Enrolling{}, httpx.Isolated, noBody, storeNothing(http.HandlerFunc(s.enrolPage)))
	s.Route(mux, "POST "+enrolPasswordPath, &Enrolling{}, httpx.Isolated, httpx.FormLimit,
		storeNothing(http.HandlerFunc(s.enrolPassword)))
	s.Route(mux, "GET "+enrolTOTPPath, &Enrolling{}, httpx.Isolated, noBody, storeNothing(http.HandlerFunc(s.totpPage)))
	s.Route(mux, "POST "+enrolTOTPPath, &Enrolling{}, httpx.Isolated, httpx.FormLimit,
		s.signInLimit(storeNothing(http.HandlerFunc(s.totpPost))))
	s.Route(mux, "GET "+enrolCodesPath, &Enrolling{}, httpx.Isolated, noBody, storeNothing(http.HandlerFunc(s.codesPage)))
	s.Route(mux, "POST "+enrolCodesPath, &Enrolling{}, httpx.Isolated, httpx.FormLimit,
		storeNothing(http.HandlerFunc(s.codesPost)))
	s.Route(mux, "POST "+enrolProvePath, &Enrolling{}, httpx.Isolated, httpx.FormLimit,
		s.signInLimit(storeNothing(http.HandlerFunc(s.provePost))))
	// A one-time link's page shows it, and its form spends it: both are
	// anyone's, as the link is all its visitor has. Route hides the
	// token of each.
	s.Route(mux, "GET "+linkPattern, &Public{}, httpx.Isolated, noBody, http.HandlerFunc(s.linkPage))
	s.Route(mux, "POST "+linkPattern, &Public{}, httpx.Isolated, httpx.FormLimit, http.HandlerFunc(s.linkPost))
	// The setup page is anyone's, as the setup token is all its visitor
	// has, and its own 404 while it is not offered; its form passes the
	// setup page's limiter. No cache keeps either.
	s.Route(mux, "GET "+setupPath, &Public{}, httpx.Isolated, noBody, storeNothing(http.HandlerFunc(s.setupPage)))
	s.Route(mux, "POST "+setupPath, &Public{}, httpx.Isolated, httpx.FormLimit,
		storeNothing(s.setupLimit(http.HandlerFunc(s.setupPost))))
	// The sign-up page depends on the site's settings, so no cache keeps
	// it; an invite's page and its form are anyone's, as the invite is all
	// its visitor has, and Route hides the token of each. Both forms pass
	// the new-account limiter, a refusal of a name included.
	s.Route(mux, "GET "+signupPath, &Public{}, httpx.Isolated, noBody, storeNothing(http.HandlerFunc(s.signupPage)))
	s.Route(mux, "POST "+signupPath, &Public{}, httpx.Isolated, httpx.FormLimit,
		storeNothing(s.newAccountLimit(http.HandlerFunc(s.signupPost))))
	s.Route(mux, "GET "+invitePattern, &Public{}, httpx.Isolated, noBody, http.HandlerFunc(s.invitePage))
	s.Route(mux, "POST "+invitePattern, &Public{}, httpx.Isolated, httpx.FormLimit,
		s.newAccountLimit(http.HandlerFunc(s.invitePost)))
	// The invites page lists the account's own, and shows, once, the link
	// of the invite its form has just made, so no cache keeps it or the
	// form's answer. The form passes a limiter of its own, as each invite
	// it makes can make accounts.
	s.Route(mux, "GET "+accountInvitesPath, &SignedIn{}, httpx.Isolated, noBody, storeNothing(http.HandlerFunc(s.invitesPage)))
	s.Route(mux, "POST "+accountInvitesPath, &SignedIn{}, httpx.Isolated, httpx.FormLimit,
		storeNothing(s.inviteLimit(http.HandlerFunc(s.makeInvite))))
	s.Route(mux, "POST "+accountRevokeInvite, &SignedIn{}, httpx.Isolated, httpx.FormLimit,
		storeNothing(http.HandlerFunc(s.revokeInvite)))
	s.Route(mux, "GET "+authorizePath, &Public{}, httpx.Isolated, noBody, storeNothing(http.HandlerFunc(s.authorize)))
	s.Route(mux, "POST "+consentPath, &SignedIn{}, httpx.Isolated, httpx.FormLimit, storeNothing(http.HandlerFunc(s.consent)))
	// Keep the reading catch-all from treating the form target as a blog.
	s.Route(mux, consentGet, &Public{}, httpx.Isolated, noBody, storeNothing(http.HandlerFunc(consentMethod)))
	// The token pages are a full session's alone, and the answer that
	// makes a token shows it, once, so no cache keeps any of them. The
	// form's page and both forms send a session that has not just stepped
	// up to confirm it is its user first.
	s.Route(mux, "GET "+accountTokensPath, &SignedIn{}, httpx.Isolated, noBody, storeNothing(http.HandlerFunc(s.tokensPage)))
	s.Route(mux, "GET "+accountTokenNewPath, &SignedIn{}, httpx.Isolated, noBody,
		storeNothing(http.HandlerFunc(s.newTokenPage)))
	s.Route(mux, "POST "+accountTokensPath, &SignedIn{}, httpx.Isolated, httpx.FormLimit,
		storeNothing(http.HandlerFunc(s.makeToken)))
	s.Route(mux, "POST "+accountTokenRevokePattern, &SignedIn{}, httpx.Isolated, httpx.FormLimit,
		storeNothing(http.HandlerFunc(s.revokeToken)))
	// The email page is a full session's, and only while the site sends
	// mail. Its forms check the second factor, a code among them, so they
	// pass the sign-in's limiter, as a sign-in's code does. The pages of
	// the links its messages carry are anyone's, as the link is all its
	// visitor has, and are there with mail off too, saying the link no
	// longer works; Route hides the token of each. Only their buttons act.
	if s.mail {
		s.Route(mux, "GET "+accountEmailPath, &SignedIn{}, httpx.Isolated, noBody, storeNothing(http.HandlerFunc(s.emailPage)))
		s.Route(mux, "POST "+accountEmailPath, &SignedIn{}, httpx.Isolated, httpx.FormLimit,
			s.signInLimit(storeNothing(http.HandlerFunc(s.changeEmail))))
		s.Route(mux, "POST "+accountEmailRemovePath, &SignedIn{}, httpx.Isolated, httpx.FormLimit,
			s.signInLimit(storeNothing(http.HandlerFunc(s.removeEmail))))
		// An owner's or admin's switch of the daily email checks no second
		// factor.
		s.Route(mux, "POST "+accountEmailDigestPath, &SignedIn{}, httpx.Isolated, httpx.FormLimit,
			storeNothing(http.HandlerFunc(s.setDigest)))
	}
	// The page that asks for a password reset link is there only while
	// the site sends mail and lets an account sign in with a password,
	// which is what a reset sets; its form passes a limiter of its own. A
	// reset link's page is anyone's, as the link is all its visitor has,
	// and is there otherwise too, saying the link no longer works; Route
	// hides its token. Its posts, the passkey's options and the form that checks
	// the second factor, pass the sign-in's limiter, as a sign-in's code
	// does.
	if s.mail && s.ways.Passwords.Allows() {
		s.Route(mux, "GET "+resetPath, &Public{}, httpx.Isolated, noBody, http.HandlerFunc(s.resetPage))
		s.Route(mux, "POST "+resetPath, &Public{}, httpx.Isolated, httpx.FormLimit,
			s.resetLimit(storeNothing(http.HandlerFunc(s.resetPost))))
	}
	// The reply-to link's page and button are anyone's, as the other mailed
	// links are: showing it changes nothing.
	s.Route(mux, "GET "+replyToPattern, &Public{}, httpx.Isolated, noBody, http.HandlerFunc(s.replyToPage))
	s.Route(mux, "POST "+replyToPattern, &Public{}, httpx.Isolated, httpx.FormLimit,
		storeNothing(http.HandlerFunc(s.replyToPost)))
	// The subscribe form on a blog's pages is anyone's, and there only
	// while the site sends mail: its answer depends on what the reader
	// typed, so no cache keeps it, and it passes the subscribe limiter,
	// beside the page limiter. The page it sends every address to is
	// anyone's too. The subscription link's page and button are anyone's,
	// as the other mailed links are, and are there with mail off too,
	// saying the link no longer works: showing it changes nothing.
	if s.mail {
		s.Route(mux, "POST "+subscribePattern, &Public{}, httpx.NotIsolated, httpx.FormLimit,
			storeNothing(s.subscribeLimit(http.HandlerFunc(s.subscribePost))))
		s.Route(mux, "GET "+subscribeSentPattern, &Public{}, httpx.Isolated, noBody,
			storeNothing(http.HandlerFunc(s.subscribeSentPage)))
	}
	s.Route(mux, "GET "+subscriptionPattern, &Public{}, httpx.Isolated, noBody, http.HandlerFunc(s.subscriptionPage))
	s.Route(mux, "POST "+subscriptionPattern, &Public{}, httpx.Isolated, httpx.FormLimit,
		storeNothing(http.HandlerFunc(s.subscriptionPost)))
	// A newsletter's unsubscribe link is anyone's, as the other mailed
	// links are. Its POST takes the page's button and a mail client's
	// one-click POST (RFC 8058), which serve's cross-origin check lets
	// through with neither Sec-Fetch-Site nor Origin, and which still
	// meets the page limiter.
	s.Route(mux, "GET "+unsubscribePattern, &Public{}, httpx.Isolated, noBody, http.HandlerFunc(s.unsubscribePage))
	s.Route(mux, "POST "+unsubscribePattern, &Public{}, httpx.Isolated, httpx.FormLimit,
		storeNothing(http.HandlerFunc(s.unsubscribePost)))
	s.Route(mux, "GET "+resetPattern, &Public{}, httpx.Isolated, noBody, http.HandlerFunc(s.resetLinkPage))
	s.Route(mux, "POST "+resetPattern, &Public{}, httpx.Isolated, httpx.PasskeyLimit,
		s.signInLimit(storeNothing(http.HandlerFunc(s.resetLinkPost))))
	s.Route(mux, "GET "+emailConfirmPattern, &Public{}, httpx.Isolated, noBody, http.HandlerFunc(s.emailConfirmPage))
	s.Route(mux, "POST "+emailConfirmPattern, &Public{}, httpx.Isolated, httpx.FormLimit, http.HandlerFunc(s.emailConfirmPost))
	s.Route(mux, "GET "+emailReportPattern, &Public{}, httpx.Isolated, noBody, http.HandlerFunc(s.emailReportPage))
	s.Route(mux, "POST "+emailReportPattern, &Public{}, httpx.Isolated, httpx.FormLimit, http.HandlerFunc(s.emailReportPost))
	// The sign-in with the OIDC provider. Its start and its callback pass
	// the sign-in's limiter, as every step of a sign-in does, and the form
	// that makes an account with it the new-account limiter, as the
	// sign-up page's does. No cache keeps any of them: each depends on the
	// browser's flow, and the callback's address holds the provider's
	// answer. The account's link, unlink and step-up through the provider
	// are a full session's.
	s.Route(mux, "POST "+oidcStartPath, &Public{}, httpx.Isolated, httpx.FormLimit,
		s.signInLimit(storeNothing(http.HandlerFunc(s.oidcStart))))
	s.Route(mux, "GET "+oidcCallbackPath, &Public{}, httpx.Isolated, noBody,
		s.signInLimit(storeNothing(http.HandlerFunc(s.oidcCallback))))
	s.Route(mux, "GET "+oidcUsernamePath, &Public{}, httpx.Isolated, noBody, storeNothing(http.HandlerFunc(s.oidcUsernamePage)))
	s.Route(mux, "GET "+oidcAnswerPath, &Public{}, httpx.Isolated, noBody, storeNothing(http.HandlerFunc(s.oidcAnswerPage)))
	s.Route(mux, "POST "+oidcUsernamePath, &Public{}, httpx.Isolated, httpx.FormLimit,
		storeNothing(s.newAccountLimit(http.HandlerFunc(s.oidcUsernamePost))))
	s.Route(mux, "POST "+confirmOIDCPath, &SignedIn{}, httpx.Isolated, httpx.FormLimit,
		s.signInLimit(storeNothing(http.HandlerFunc(s.confirmOIDC))))
	// The link and the unlink check the current credential, a passkey's
	// response among them, as a change of a passkey does.
	for path, h := range map[string]http.HandlerFunc{
		accountLinkPath:   s.linkOIDC,
		accountUnlinkPath: s.unlinkOIDC,
	} {
		s.Route(mux, "POST "+path, &SignedIn{}, httpx.Isolated, httpx.PasskeyLimit, s.signInLimit(storeNothing(h)))
	}
	// The export and the deletion of the account. Each page, and each
	// form's answer, the zip among them, is the session's alone, so no
	// cache keeps it; each form asks for a fresh step-up.
	s.Route(mux, "GET "+accountExportPath, &SignedIn{}, httpx.Isolated, noBody, storeNothing(http.HandlerFunc(s.exportPage)))
	s.Route(mux, "POST "+accountExportPath, &SignedIn{}, httpx.Isolated, httpx.FormLimit,
		storeNothing(s.exportLimited(http.HandlerFunc(s.exportPost))))
	s.Route(mux, "GET "+accountDeletePath, &SignedIn{}, httpx.Isolated, noBody, storeNothing(http.HandlerFunc(s.deletePage)))
	s.Route(mux, "POST "+accountDeletePath, &SignedIn{}, httpx.Isolated, httpx.FormLimit,
		storeNothing(http.HandlerFunc(s.deletePost)))
	// A writer's blogs: the list, whose form makes one, each blog's
	// settings and custom CSS, and its deletion, which asks for a fresh
	// step-up, are cross-origin isolated; the list of a blog's posts is
	// not, as the pad and the preview it links to are not. Each is the
	// account's alone, so no cache keeps it.
	s.Route(mux, "GET "+blogsPath, &SignedIn{}, httpx.Isolated, noBody, storeNothing(http.HandlerFunc(s.blogsPage)))
	s.Route(mux, "POST "+blogsPath, &SignedIn{}, httpx.Isolated, httpx.FormLimit, storeNothing(http.HandlerFunc(s.makeBlog)))
	s.Route(mux, "GET "+blogPattern, &SignedIn{}, httpx.NotIsolated, noBody, storeNothing(http.HandlerFunc(s.blogPostsPage)))
	// The writer's search of their own posts links to each pad, so it is
	// not isolated either; each search passes the search limiter.
	s.Route(mux, "GET "+ownSearchPath, &SignedIn{}, httpx.NotIsolated, noBody,
		storeNothing(s.searchLimit(http.HandlerFunc(s.ownSearch))))
	s.Route(mux, "GET "+blogSettingsPattern, &SignedIn{}, httpx.Isolated, noBody,
		storeNothing(http.HandlerFunc(s.blogSettingsPage)))
	s.Route(mux, "POST "+blogSettingsPattern, &SignedIn{}, httpx.Isolated, httpx.FormLimit,
		storeNothing(http.HandlerFunc(s.saveBlogSettings)))
	// A blog's newsletter page: with the site sending no mail, its use
	// case finds nothing, and the page is the site's 404.
	s.Route(mux, "GET "+newsletterPattern, &SignedIn{}, httpx.Isolated, noBody,
		storeNothing(http.HandlerFunc(s.newsletterPage)))
	s.Route(mux, "POST "+newsletterPattern, &SignedIn{}, httpx.Isolated, httpx.FormLimit,
		storeNothing(http.HandlerFunc(s.saveNewsletter)))
	// A post's email page and its two forms, the writer's alone: with the
	// site sending no mail, their use case finds nothing, and each is the
	// site's 404.
	s.Route(mux, "GET "+postEmailPattern, &SignedIn{}, httpx.Isolated, noBody,
		storeNothing(http.HandlerFunc(s.postEmailPage)))
	s.Route(mux, "POST "+postEmailSkipPattern, &SignedIn{}, httpx.Isolated, httpx.FormLimit,
		storeNothing(http.HandlerFunc(s.saveSkip)))
	s.Route(mux, "POST "+postEmailTestPattern, &SignedIn{}, httpx.Isolated, httpx.FormLimit,
		storeNothing(http.HandlerFunc(s.sendTest)))
	// A blog's subscribers page, the form that removes one, and the
	// export of them all, for its owner: with the site sending no mail,
	// their use case finds nothing, and each is the site's 404.
	s.Route(mux, "GET "+subscribersPattern, &SignedIn{}, httpx.Isolated, noBody,
		storeNothing(http.HandlerFunc(s.subscribersPage)))
	s.Route(mux, "POST "+subscriberRemovePattern, &SignedIn{}, httpx.Isolated, httpx.FormLimit,
		storeNothing(http.HandlerFunc(s.removeSubscriber)))
	s.Route(mux, "GET "+subscribersExportPath, &SignedIn{}, httpx.Isolated, noBody,
		storeNothing(s.exportLimited(http.HandlerFunc(s.exportSubscribers))))
	s.Route(mux, "POST "+blogCSSPattern, &SignedIn{}, httpx.Isolated, httpx.CSSLimit,
		storeNothing(http.HandlerFunc(s.saveBlogCSS)))
	// A blog's followers page, and the forms that remove and block a
	// follower and lift a block, are the account's alone as well: no cache
	// keeps them, and each form answers with 303 back to the page.
	s.Route(mux, "GET "+followersPattern, &SignedIn{}, httpx.Isolated, noBody,
		storeNothing(http.HandlerFunc(s.followersPage)))
	s.Route(mux, "POST "+followerRemovePattern, &SignedIn{}, httpx.Isolated, httpx.FormLimit,
		storeNothing(http.HandlerFunc(s.removeFollower)))
	s.Route(mux, "POST "+followerBlockPattern, &SignedIn{}, httpx.Isolated, httpx.FormLimit,
		storeNothing(http.HandlerFunc(s.blockFollower)))
	s.Route(mux, "POST "+unblockPattern, &SignedIn{}, httpx.Isolated, httpx.FormLimit,
		storeNothing(http.HandlerFunc(s.unblockAccount)))
	// The Follow form on a blog's pages is anyone's: its answer depends on
	// what the reader typed, so no cache keeps it. It passes the follow
	// limiter, by the reader's address, beside the page limiter.
	s.Route(mux, "POST "+followPath, &Public{}, httpx.NotIsolated, httpx.FormLimit,
		storeNothing(s.followLimit(http.HandlerFunc(s.followPost))))
	// A blog's import page, and its form, which takes the files as a
	// stream in parts up to ImportLimit, each import through the import
	// limiter, by account; the form's answer is the page of what became
	// of each file.
	s.Route(mux, "GET "+blogImportPattern, &SignedIn{}, httpx.Isolated, noBody,
		storeNothing(http.HandlerFunc(s.importPage)))
	s.Route(mux, "POST "+blogImportPattern, &SignedIn{}, httpx.Isolated, httpx.ImportLimit,
		storeNothing(s.importLimited(http.HandlerFunc(s.importPost))))
	s.Route(mux, "GET "+blogDeletePattern, &SignedIn{}, httpx.Isolated, noBody,
		storeNothing(http.HandlerFunc(s.blogDeletePage)))
	s.Route(mux, "POST "+blogDeletePattern, &SignedIn{}, httpx.Isolated, httpx.FormLimit,
		storeNothing(http.HandlerFunc(s.deleteBlog)))
	// The pad, a new post's and a post's, the page of two versions it
	// answers with, a post's deletion and its share page, none of them
	// cross-origin isolated, as the preview the pad sends to is not, but
	// the delete page, which shows nothing of the post's but its title;
	// its form answers with the blog's posts, which are not. The
	// pad takes a text up to the post's limit, form-encoded; a share link
	// is shown once, on the answer to the form that made it. Each is the
	// account's alone, so no cache keeps it.
	s.Route(mux, "GET "+newPadPattern, &SignedIn{}, httpx.NotIsolated, noBody, storeNothing(http.HandlerFunc(s.newPadPage)))
	s.Route(mux, "POST "+newPadPattern, &SignedIn{}, httpx.NotIsolated, httpx.PadLimit,
		storeNothing(http.HandlerFunc(s.createPost)))
	s.Route(mux, "GET "+editPadPattern, &SignedIn{}, httpx.NotIsolated, noBody, storeNothing(http.HandlerFunc(s.editPadPage)))
	s.Route(mux, "POST "+postPattern, &SignedIn{}, httpx.NotIsolated, httpx.PadLimit, storeNothing(http.HandlerFunc(s.savePost)))
	s.Route(mux, "POST "+editorDocumentPattern, &SignedIn{}, httpx.NotIsolated, httpx.PadLimit,
		storeNothing(http.HandlerFunc(s.editorDocument)))
	s.Route(mux, "POST "+editorCheckPattern, &SignedIn{}, httpx.NotIsolated, httpx.CheckLimit,
		storeNothing(http.HandlerFunc(s.editorCheck)))
	s.Route(mux, "POST "+editorDrawPattern, &SignedIn{}, httpx.NotIsolated, httpx.PadLimit,
		storeNothing(http.HandlerFunc(s.editorDraw)))
	// The pad's script saves as the writer types, a new post under its
	// draft key until the first save names it: a body as the pad's, each
	// save through a limiter of its own, and an answer in JSON that no
	// cache keeps.
	s.Route(mux, "POST "+newAutosavePattern, &SignedIn{}, httpx.NotIsolated, httpx.PadLimit,
		storeNothing(s.autosaveLimit(http.HandlerFunc(s.autosaveNew))))
	s.Route(mux, "POST "+autosavePattern, &SignedIn{}, httpx.NotIsolated, httpx.PadLimit,
		storeNothing(s.autosaveLimit(http.HandlerFunc(s.autosavePost))))
	s.Route(mux, "GET "+postDeletePattern, &SignedIn{}, httpx.Isolated, noBody,
		storeNothing(http.HandlerFunc(s.postDeletePage)))
	s.Route(mux, "POST "+postDeletePattern, &SignedIn{}, httpx.NotIsolated, httpx.FormLimit,
		storeNothing(http.HandlerFunc(s.deleteOnePost)))
	s.Route(mux, "GET "+postSharePattern, &SignedIn{}, httpx.NotIsolated, noBody,
		storeNothing(http.HandlerFunc(s.postSharePage)))
	s.Route(mux, "POST "+postSharePattern, &SignedIn{}, httpx.NotIsolated, httpx.FormLimit,
		storeNothing(http.HandlerFunc(s.makeShare)))
	s.Route(mux, "POST "+postWithdrawPattern, &SignedIn{}, httpx.NotIsolated, httpx.FormLimit,
		storeNothing(http.HandlerFunc(s.withdrawShare)))
	// A post's history, a version's comparison with the current text, and
	// its restore, which answers a stale form with the page of two
	// versions: none cross-origin isolated, as the pad they lead back to
	// is not, and each the account's alone, so no cache keeps it.
	s.Route(mux, "GET "+historyPattern, &SignedIn{}, httpx.NotIsolated, noBody,
		storeNothing(http.HandlerFunc(s.historyPage)))
	s.Route(mux, "GET "+comparePattern, &SignedIn{}, httpx.NotIsolated, noBody,
		storeNothing(http.HandlerFunc(s.comparePage)))
	s.Route(mux, "POST "+restorePattern, &SignedIn{}, httpx.NotIsolated, httpx.FormLimit,
		storeNothing(http.HandlerFunc(s.restoreRevision)))
	// A post in its blog's layout: the writer's preview, which no cache
	// keeps, and a share link's, whose token Route hides, each with a
	// limiter of its own, as each may draw maths. Neither is cross-origin
	// isolated, as a post embeds frames and media that cannot consent.
	s.Route(mux, "GET "+previewPattern, &SignedIn{}, httpx.NotIsolated, noBody,
		storeNothing(s.previewLimit(http.HandlerFunc(s.previewPage))))
	s.Route(mux, "GET "+sharePattern, &Public{}, httpx.NotIsolated, noBody, s.shareLimit(http.HandlerFunc(s.sharePage)))
	// The files a blog's page loads, each kept for good, as its name
	// changes with its bytes; a name that is no file's is the 404 page.
	s.Route(mux, blogCSSRoute, &Public{}, httpx.NotIsolated, noBody, keepsOwnCaching(http.HandlerFunc(s.blogCSSFile)))
	s.Route(mux, mathsRoute, &Public{}, httpx.NotIsolated, noBody,
		keepsOwnCaching(s.maths.handler(http.HandlerFunc(s.notFound))))
	// Public, as signing out signs out whether or not a session is live.
	s.Route(mux, "POST "+signOutPath, &Public{}, httpx.Isolated, httpx.FormLimit, http.HandlerFunc(s.signOut))
	s.Route(mux, staticRoute, &Public{}, httpx.NotIsolated, noBody, keepsOwnCaching(s.assets.Handler()))
	s.adminRoutes(mux)
	s.federationRoutes(mux)
	// Every other GET is a reading address, or finds no page. Other
	// methods to a path no route takes are the mux's own 405.
	s.Route(mux, pagesMissing, &Public{}, httpx.NotIsolated, noBody, http.HandlerFunc(s.reading))
}

// The routes that serve no page of their own: the static files, and
// every GET that no other route takes, which is answered with the 404
// page. isPage knows them by these patterns.
const (
	staticRoute  = "GET /static/"
	pagesMissing = "GET /"
)

// made panics unless NewSite made s.
func (s *Site) made() {
	if s == nil || s.handler == nil {
		panic("web.Site was used without web.NewSite, which is a bug in Pisati")
	}
}

// siteSettings returns the site's own settings for the answer to r, read
// once a request: settings that cannot be read are logged, once, and the
// defaults stand in for them, on an answer no cache keeps (markPrivate).
func (s *Site) siteSettings(r *http.Request) site.Settings {
	set, _ := s.siteSettingsChanged(r)
	return set
}

// siteSettingsChanged returns the site's own settings for the answer to
// r, as siteSettings does, and when they last changed: the zero time for
// the defaults that stand in for settings that cannot be read.
func (s *Site) siteSettingsChanged(r *http.Request) (site.Settings, time.Time) {
	served, inPolicy := servedFor(r)
	logged := inPolicy && served.siteRead
	set, changed, err := s.siteSettingsRead(r)
	if err != nil {
		if !logged && r.Context().Err() == nil {
			s.log.ErrorContext(r.Context(), "the site's settings could not be read, so the page shows the defaults",
				"error", err)
		}
		markPrivate(r)
		set, changed = site.DefaultSettings(), time.Time{}
	}
	return set, changed
}

// siteSettingsRead returns the site's own settings for the answer to r,
// and when they last changed, or the error that kept them from being
// read, for a page that decides who may read by them: it must not decide
// by the defaults that siteSettingsChanged stands in.
func (s *Site) siteSettingsRead(r *http.Request) (site.Settings, time.Time, error) {
	served, inPolicy := servedFor(r)
	if inPolicy && served.siteRead {
		return served.site, served.siteChanged, served.siteErr
	}
	set, changed, err := s.settings.SiteChanged(r.Context())
	if err != nil {
		if inPolicy {
			served.site, served.siteChanged, served.siteRead, served.siteErr = site.DefaultSettings(), time.Time{}, true, err
		}
		return site.Settings{}, time.Time{}, err
	}
	if inPolicy {
		served.site, served.siteChanged, served.siteRead = set, changed, true
	}
	return set, changed, nil
}

// render answers with status and the page content shows, inside the
// layout, titled title, as page titles it, as renderPage does.
func (s *Site) render(w http.ResponseWriter, r *http.Request, status int, title string, content templ.Component) {
	s.renderPage(w, r, status, s.page(r, title), content)
}

// renderPad answers as render does, for the pad, which loads the pad's
// script beside the page's own. It chooses the editor. For the rich
// editor it also loads that editor's script and the maths styles, and
// lets the page load https images, so that the writer's pictures show
// while editing as they do on the published page.
func (s *Site) renderPad(w http.ResponseWriter, r *http.Request, status int, v padView) {
	if !v.suspended {
		sess, _ := SessionFrom(r.Context())
		setting, err := s.writing.Editor(r.Context(), sess)
		if err != nil {
			s.WriteError(w, r, err)
			return
		}
		font, _ := render.ParseFont(v.values.font)
		v.rich = editorFor(setting, v.values.asked, font) == account.EditorRich
		v.codeLine = font == render.FontCode && (setting == account.EditorRich || v.values.asked == account.EditorRich.String())
	}
	p := s.page(r, v.heading)
	p.pad = assetOf(s.assets.PadTag)
	if v.rich {
		httpx.WithCSP(r.Context(), (*httpx.CSP).AllowHTTPSImages)
		p.rich = assetOf(s.assets.RichTag)
		p.styles = append(p.styles, s.maths.stylesheet())
	}
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.renderPage(w, r, status, p, padContent(msg.English, v))
}

// renderPage answers with status and the page content shows, inside the
// layout p names and describes, with the notices of an account page, as withNotices
// gives them: a failure to read them is answered as serverError does. It renders the page whole before it writes
// anything, so that a failure to render is answered 500 rather than sent
// as half a page. A failure is logged, but for a request whose client
// has gone.
func (s *Site) renderPage(w http.ResponseWriter, r *http.Request, status int, p page, content templ.Component) {
	if err := s.withNotices(r, status, &p); err != nil {
		// The 500 page reads no notices, as withNotices reads them for a
		// success alone.
		s.serverError(w, r, err)
		return
	}
	var b bytes.Buffer
	if err := s.draw(r.Context(), p, content, &b); err != nil {
		s.drawFailed(w, r, err)
		return
	}
	w.Header().Set("Content-Type", htmlType)
	w.WriteHeader(status)
	//nolint:errcheck // a failed write means the client has gone, and nothing is left to answer it
	w.Write(b.Bytes())
}

// page is what the layout shows around a page's content.
type page struct {
	lang  msg.Lang
	title string
	theme theme
	// next is the page's own path and query, which the theme form comes
	// back to, or / when parseLocalPath refuses them, as it refuses a
	// page's that holds a token.
	next                     localPath
	style, script, devClient asset
	// password is the script of a page that sets a password, which the
	// page loads beside script: none for any other page; passkey that
	// of a page with a passkey ceremony, while the site offers passkeys;
	// and pad and rich the writing page's.
	password, passkey, pad, rich asset
	// refresh is where a meta refresh sends the browser at once, as the
	// page that sends it to the OIDC provider does: "" for none.
	refresh string
	// signedIn is whether the request came with a session, which the
	// header then offers to sign out.
	signedIn bool
	// styles are the stylesheets a blog's page links after Pisati's own:
	// the maths stylesheet when its post draws maths, then the blog's CSS
	// file; relMe is the blog's verification link, "" for none; and
	// blogPage marks a blog's page, whose body the blog's width lays out.
	styles   []asset
	relMe    string
	blogPage bool
	// layout is the layout the page is drawn in: layout, or readingLayout
	// for a page readingPage made.
	layout pageLayout
	// siteName is the site's name, from its settings; chorus whether the
	// site is in Chorus, when a reading page shows the site bar.
	siteName string
	chorus   bool
	// meta is a reading page's meta, which readingLayout writes.
	meta pageMeta
	// notices are the notices the page shows at the top of its content,
	// as withNotices gives them: none on a page that is not the account's.
	notices []noticeItem
	// footer are the links the footer of the site's own pages holds, to
	// each of the site's pages that exists: none on a blog's page.
	footer []footerLink
}

// asset is one tag the layout writes for the front end. Its url is empty
// when there is none.
type asset struct {
	url, integrity string
	crossOrigin    bool
}

// assetOf returns the tag tagOf gives as the layout writes it, or the
// zero asset when there is none.
func assetOf(tagOf func() (AssetTag, bool)) asset {
	tag, ok := tagOf()
	if !ok {
		return asset{}
	}
	integrity, _ := tag.Integrity()
	return asset{url: tag.URL(), integrity: integrity, crossOrigin: tag.CrossOrigin()}
}

// pageLayout is the layout a page is drawn in. The zero pageLayout is
// layout.
type pageLayout uint8

// The layouts.
const (
	// The zero pageLayout, which has no name, is layout, with the site's
	// script.
	_ pageLayout = iota
	// scriptFree is readingLayout, which loads no script.
	scriptFree
)

// page returns what the layout shows around the answer to r, with the
// site's name and whether it is in Chorus from its settings
// (siteSettings): titled heading, the page's own name, with the site's
// name after it, or the site's name alone for an empty heading. Its
// theme form comes back to the page r asks for; for a post, which no GET
// of its path shows again, to the page the post came from, as
// returnPage gives it, or the home page.
func (s *Site) page(r *http.Request, heading string) page {
	// A path refused is the zero localPath: the home page.
	next, _ := parseLocalPath(r.URL.RequestURI())
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		next = s.returnPage(r, localPath{})
	}
	_, signedIn := SessionFrom(r.Context())
	set := s.siteSettings(r)
	l := msg.English
	title := set.Name.String()
	if heading != "" {
		title = msg.PageTitle(l, heading, title)
	}
	return page{
		signedIn:  signedIn,
		lang:      l,
		title:     title,
		theme:     themeOf(r),
		next:      next,
		style:     assetOf(s.assets.StyleTag),
		script:    assetOf(s.assets.ScriptTag),
		devClient: assetOf(s.assets.DevClient),
		siteName:  set.Name.String(),
		chorus:    set.Chorus == site.On,
		footer:    s.footerLinks(r),
	}
}
