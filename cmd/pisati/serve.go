// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/riverqueue/river"
	"go.opentelemetry.io/otel"
	"golang.org/x/sync/errgroup"

	"github.com/pisati-platform/pisati/internal/api"
	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/federation"
	"github.com/pisati-platform/pisati/internal/core/gophersite"
	"github.com/pisati-platform/pisati/internal/core/render"
	coresite "github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/embed"
	"github.com/pisati-platform/pisati/internal/explain"
	"github.com/pisati-platform/pisati/internal/gopher/gopherserver"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/indieweb"
	"github.com/pisati-platform/pisati/internal/jobs"
	"github.com/pisati-platform/pisati/internal/outbound"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/telemetry"
	"github.com/pisati-platform/pisati/internal/web"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

const (
	// drain is the one deadline a stop has, from the signal: the
	// listeners, the jobs and the sweeps finish what they have within it,
	// and telemetry sends what it holds in the time left. River ends the
	// contexts of the jobs still running a second before it, and keeps
	// that second to record their outcomes (jobs.Options.Reserve).
	drain = 8 * time.Second
	// sweepEvery is how often serve deletes what has run out: the
	// sessions that have expired, the security log's events past their
	// retention, and the accounts never set up in time. Each sweep runs a
	// first time as serve starts, before it serves anything.
	sweepEvery = 10 * time.Minute
	// checkWithin bounds /healthz's read of the database.
	checkWithin = 2 * time.Second
)

// serveCmd is pisati serve.
type serveCmd struct{}

// Run serves until ctx ends, and stops at once, whatever serve is doing,
// when h.Halt closes, as a second SIGTERM or SIGINT does: see life.halt.
// serve then goes on without Run, and ends with the process, which exits
// just after.
func (serveCmd) Run(ctx context.Context, h Host) error {
	l := &life{}
	done := make(chan error, 1)
	go func() { done <- serve(ctx, h, l) }()
	select {
	case err := <-done:
		return err
	case <-h.Halt:
		return l.halt(ctx)
	}
}

// serve checks and wires everything, and then serves the public listener,
// the internal listener, the Gopher listener while Gopher is on, the jobs
// and the sweeps together
// until ctx ends or one of them fails. Nothing listens or runs until every
// check has passed, so a refusal never leaves Pisati half started. A stop
// during the start is no failure: serve returns nil then. It records in l
// what it opens, as it opens it, for a halt to close.
//
// Once ctx ends it stops: see running.serve. Then it closes the database
// and releases the state directory's lock.
func serve(ctx context.Context, h Host, l *life) (err error) {
	cfg, creds, err := loadConfig(ctx, h)
	if err != nil {
		return ignoreStop(ctx, err)
	}
	if err := sameAddress(listeners(cfg)); err != nil {
		return err
	}
	log := l.logger(telemetry.NewLogger(h.Stdout, cfg.Log).Handler())
	// The SDK's own errors go to log rather than to Go's log package, and
	// so to stderr in another format. It is the one global setting Pisati
	// makes, and it makes it here alone.
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) {
		log.WarnContext(ctx, "OpenTelemetry reported an error", "error", err)
	}))

	warnWithoutProxy(ctx, cfg.Server, log)
	// Read before the state directory is touched, so that a token refused
	// leaves nothing done; and the OIDC provider's client secret, the zero
	// Secret with no provider, beside it, so that one start reports what is
	// wrong with both.
	token, tokenErr := loadSetupToken(ctx, cfg.Setup.Token, creds, log)
	secret, secretErr := loadClientSecret(ctx, cfg.OIDC.ClientSecret, creds, log)
	// The mail relay's password and the roots its certificate may chain to
	// are read there too, the zero Secret and no roots with mail off.
	relayPassword, passwordErr := loadSMTPPassword(ctx, cfg.SMTP.Password, creds, log)
	var roots *x509.CertPool
	var rootsErr error
	if cfg.SMTP.On() {
		roots, rootsErr = loadRelayRoots(ctx, cfg.SMTP.CAFile)
	}
	if err := errors.Join(tokenErr, secretErr, passwordErr, rootsErr); err != nil {
		return ignoreStop(ctx, err)
	}

	st, err := openServingState(ctx, cfg.Storage.StateDir, l)
	if err != nil {
		return ignoreStop(ctx, err)
	}
	var r *running
	defer func() {
		err = errors.Join(err, st.close())
		if r != nil {
			log.InfoContext(ctx, "stopped")
		}
	}()
	r, err = start(ctx, h, cfg, creds, secrets{token: token, client: secret, relayPassword: relayPassword, relayRoots: roots}, st, log, l)
	if err != nil {
		return ignoreStop(ctx, err)
	}
	return r.serve(ctx, h, l)
}

// What the warning without a trusted proxy says.
const (
	noProxyEffect = "server.base_url is an https URL. Pisati serves only http, so a proxy in front of Pisati takes " +
		"the visitors' https connections, and sends their requests on to Pisati. Without a trusted proxy, Pisati " +
		"sees the proxy's address as the address of every visitor. Every visitor then shares the rate limit that " +
		"Pisati sets for one visitor: once the visitors together send more requests than one visitor may, Pisati " +
		"answers them all with status 429, Too Many Requests"
	noProxyFix = "Set server.trusted_proxies to the proxy's address, such as 192.0.2.1, or to the range of " +
		"addresses it sends from, such as 192.0.2.0/24"
)

// warnWithoutProxy logs one warning when srv's base URL is https and it
// trusts no proxy: Pisati serves no https itself, so every visitor comes
// through a proxy that Pisati does not believe.
func warnWithoutProxy(ctx context.Context, srv config.Server, log *slog.Logger) {
	if srv.BaseURL.IsHTTPS() && len(srv.TrustedProxies) == 0 {
		log.WarnContext(ctx, "no trusted proxy is set", "setting", "server.trusted_proxies (PISATI_SERVER_TRUSTED_PROXIES)",
			"effect", noProxyEffect, "fix", noProxyFix)
	}
}

// openServingState opens the state directory dir as openState does, and
// records the lock and the database in l as soon as each is taken, so that
// a halt releases the lock explicitly whatever serve is doing.
func openServingState(ctx context.Context, dir config.StateDir, l *life) (_ *state, err error) {
	if err := checkStateDir(ctx, dir); err != nil {
		return nil, err
	}
	lock, err := lockState(ctx, dir)
	if err != nil {
		return nil, err
	}
	l.opened(lock.Release)
	db, err := store.Open(ctx, store.DatabasePath(dir))
	if err != nil {
		return nil, errors.Join(err, lock.Release())
	}
	l.opened(db.Close)
	st := &state{dir: dir, lock: lock, db: db}
	if _, _, err := db.Migrate(ctx, lock); err != nil {
		return nil, errors.Join(err, st.close())
	}
	return st, nil
}

// listener is one address serve listens on, and the setting, with its
// variable, that gives it.
type listener struct {
	addr    config.ListenAddr
	setting string
}

// listeners returns the addresses cfg has serve listen on: the public
// listener's, the internal listener's and, while Gopher is on, the Gopher
// listener's, in that order.
func listeners(cfg config.Config) []listener {
	ls := []listener{{cfg.Server.Listen, publicSetting}, {cfg.Server.InternalListen, internalSetting}}
	if cfg.Gopher.On() {
		ls = append(ls, listener{cfg.Gopher.Listen, gopherListenSetting})
	}
	return ls
}

// sameAddress refuses each two of ls on the same port whose hosts, as
// written, are the same, or one of which stands for every address. It
// refuses them before anything is opened, the same on every system,
// though some would let both listen. It looks no host name up, so two
// names of one address are not refused here: the second listener then
// finds the address in use, and listen says so.
func sameAddress(ls []listener) error {
	var errs []error
	for i, a := range ls {
		for _, b := range ls[i+1:] {
			errs = append(errs, samePair(a, b))
		}
	}
	return errors.Join(errs...)
}

// samePair refuses a and b, as sameAddress refuses each two listeners.
func samePair(a, b listener) error {
	if a.addr.Port() != b.addr.Port() {
		return nil
	}
	if listenHost(a.addr) == listenHost(b.addr) {
		return fmt.Errorf("%s and %s are both %s. Pisati needs a different address for each. Set one of them to "+
			"another port", a.setting, b.setting, a.addr)
	}
	var every []string
	for _, l := range []config.ListenAddr{a.addr, b.addr} {
		if scope := addressScope(listenHost(l)); scope != "" {
			every = append(every, fmt.Sprintf("%s stands for %s", l, scope))
		}
	}
	switch len(every) {
	case 0:
		return nil
	case 2:
		// The second without its verb: "and [::]:8080 for every address".
		every[1] = strings.Replace(every[1], " stands for ", " for ", 1)
	}
	// The rule, not an overlap: 0.0.0.0 and [::1] share no address, and
	// are refused all the same, the same on every system.
	return fmt.Errorf("%s is %s and %s is %s, both on port %d. %s. When one of the two stands for every address or "+
		"every IPv4 address, Pisati needs them on different ports. Set one of them to another port", a.setting,
		a.addr, b.setting, b.addr, a.addr.Port(), strings.Join(every, ", and "))
}

// addressScope says which addresses of this machine host stands for when
// it names none of them: every address for none, or for [::], which
// listens on IPv4 too, and every IPv4 address for 0.0.0.0. It is "" for a
// host that names an address or a name.
func addressScope(host string) string {
	ip, err := netip.ParseAddr(host)
	switch {
	case host == "", err == nil && ip.IsUnspecified() && ip.Is6():
		return "every address of this machine"
	case err == nil && ip.IsUnspecified():
		return "every IPv4 address of this machine"
	}
	return ""
}

// listenHost returns the host a listens on: "" for none.
func listenHost(a config.ListenAddr) string {
	host, _, err := net.SplitHostPort(a.String())
	if err != nil {
		return ""
	}
	return host
}

// life is what serve has opened so far, so that a halt can close it from
// outside serve's goroutine, whatever serve is doing then, and the
// logger serve logs through, which a halt shuts. Its methods are safe for
// concurrent use.
type life struct {
	mu sync.Mutex
	// log is serve's logger, through gate; direct is the same handler
	// without it, for the halt's own record. Both are nil until serve has
	// read its configuration.
	log, direct *slog.Logger
	shut        *atomic.Bool
	// closers close what serve has opened, in the order it opened it.
	closers  []func() error
	stopOnce sync.Once
}

// logger returns the logger serve logs through, to h, until a halt, after
// which it drops every record.
func (l *life) logger(h slog.Handler) *slog.Logger {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.shut = &atomic.Bool{}
	l.direct = slog.New(h)
	l.log = slog.New(gate{inner: h, shut: l.shut})
	return l.log
}

// opened records closer, which closes what serve has just opened, for a
// halt to call. Each close must be safe to call again, and alongside
// serve's own call: serve closes all it opened as well.
func (l *life) opened(closer func() error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closers = append(l.closers, closer)
}

// stopping logs "stopping", once, as the stop begins: from the first
// signal, or a failure among serve's goroutines, whichever comes first.
// A halt logs none: its own record says why serve stops.
func (l *life) stopping(ctx context.Context) {
	l.stopOnce.Do(func() {
		l.mu.Lock()
		log := l.log
		l.mu.Unlock()
		if log != nil {
			log.InfoContext(ctx, "stopping")
		}
	})
}

// halt stops serve at once, whatever it is doing. It logs its one record,
// and no "stopping" of its own, after which the log takes no record more.
// It then closes everything serve has opened,
// in the reverse order: the servers, cutting their connections, telemetry,
// without waiting for it to send what it holds, the database, and the
// state directory's lock, released explicitly. It returns a *haltError
// that says whether the halt was logged, and holds every failure in
// closing.
func (l *life) halt(ctx context.Context) error {
	l.mu.Lock()
	direct, shut, closers := l.direct, l.shut, slices.Clone(l.closers)
	l.mu.Unlock()
	if direct != nil {
		shut.Store(true)
		direct.ErrorContext(ctx, "stop cut short: a second SIGTERM or SIGINT signal arrived, so Pisati stops at once, "+
			"without waiting for the work it was doing to finish")
	}
	errs := make([]error, 0, len(closers))
	for _, closeIt := range slices.Backward(closers) {
		errs = append(errs, closeIt())
	}
	return &haltError{logged: direct != nil, closing: errors.Join(errs...)}
}

// gate is a slog.Handler that passes each record to inner until shut is
// set, and drops it after.
type gate struct {
	inner slog.Handler
	shut  *atomic.Bool
}

func (g gate) Enabled(ctx context.Context, level slog.Level) bool {
	return !g.shut.Load() && g.inner.Enabled(ctx, level)
}

func (g gate) Handle(ctx context.Context, r slog.Record) error {
	if g.shut.Load() {
		return nil
	}
	return g.inner.Handle(ctx, r)
}

func (g gate) WithAttrs(attrs []slog.Attr) slog.Handler {
	return gate{inner: g.inner.WithAttrs(attrs), shut: g.shut}
}

func (g gate) WithGroup(name string) slog.Handler {
	return gate{inner: g.inner.WithGroup(name), shut: g.shut}
}

// ignoreStop returns nil when err is only ctx's own, ctx having ended:
// serve was stopped while it started, which changes nothing on disk.
func ignoreStop(ctx context.Context, err error) error {
	if stopped(ctx, err) {
		return nil
	}
	return err
}

// group runs functions on goroutines of their own, under one
// errgroup.Group, and keeps every error they return, not only the first:
// independent failures are reported together. The first error ends the
// group's context, as errgroup's does. Go is called from one goroutine.
type group struct {
	eg *errgroup.Group
	// errs holds a slot for each function, in the order Go was called,
	// so that the joined errors come in that order whichever failed
	// first. Each goroutine writes its own slot alone.
	errs []*error
}

// newGroup returns a group, and the context that ends with ctx or with
// the group's first error.
func newGroup(ctx context.Context) (*group, context.Context) {
	eg, gctx := errgroup.WithContext(ctx)
	return &group{eg: eg}, gctx
}

// Go runs f on a goroutine of its own.
func (g *group) Go(f func() error) {
	slot := new(error)
	g.errs = append(g.errs, slot)
	g.eg.Go(func() error {
		*slot = f()
		return *slot
	})
}

// Wait waits for every function Go ran to return, and returns all their
// errors, joined in the order Go ran them, or nil when none failed.
func (g *group) Wait() error {
	first := g.eg.Wait()
	errs := make([]error, 0, len(g.errs))
	for _, slot := range g.errs {
		errs = append(errs, *slot)
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	// Every error is in a slot: first is one of them, and nil here.
	return first
}

// running is everything serve runs, once start has made it.
type running struct {
	log *slog.Logger
	tel telemetry.Providers
	// collector is where tel sends traces, telemetry.otlp_endpoint: none,
	// when it is not set, and tel then holds metrics alone.
	collector config.OptionalURL
	// telStopping is taken by whichever stops tel first: the flush, or a
	// halt.
	telStopping          *atomic.Bool
	public, internal     *http.Server
	publicLn, internalLn net.Listener
	// gopher serves Gopher on gopherLn while it is on; both are nil while
	// it is off.
	gopher   *gopherserver.Server
	gopherLn net.Listener
	// jobs runs the jobs queued in the database, on River.
	jobs *jobs.Client
	// reading reads a blog's pages, drawing again the stale renders they
	// show, which serve waits for as it stops.
	reading *app.Reading
	// sweeps are what serve sweeps, in the order it sweeps them.
	sweeps []app.Sweep
}

// secrets are the secrets serve reads before it touches the state
// directory: the setup token, the zero SetupToken for none, and the OIDC
// provider's client secret, the zero Secret for no provider; and the mail
// relay's password, the zero Secret with mail off, with the roots its
// certificate may chain to: the system's, and those of smtp.ca_file.
type secrets struct {
	token         auth.SetupToken
	client        config.Secret
	relayPassword config.Secret
	relayRoots    *x509.CertPool
}

// start makes everything serve runs, in the database st has open: the
// keyring, the renderer, the jobs Client, with the job that draws again
// the renders an older renderer made queued when there are any, the
// sessions, the key the security log is chained under and the security
// log, the accounts,
// the settings, which it logs as they are at start, the flows, the
// credentials, the sign-in throttle, the password pepper and hasher, the
// sign-in, the notices, the one-time links, the setup page's use case,
// given token, the sign-up and the invites, the share links, the blogs
// and posts, and the count of session cookies that name no session,
// with a first round of their sweeps; then it logs what the operator
// should know of the setup page (setupLine), and makes telemetry, both
// web listeners' handlers, the Gopher server while Gopher is on, which it
// logs, and, last, the listeners. On an error it leaves nothing open but
// st.
func start(ctx context.Context, h Host, cfg config.Config, creds fs.FS, given secrets, st *state, log *slog.Logger,
	l *life,
) (_ *running, err error) {
	if err := startCheckMode(ctx, st, cfg); err != nil {
		return nil, err
	}
	base, err := startBase(ctx, h, cfg, creds, given, st, log)
	if err != nil {
		return nil, err
	}
	if err := startQueue(ctx, cfg, st, base); err != nil {
		return nil, err
	}
	uc := accountUseCases{
		reading: base.snd.reading, unlocks: base.snd.unlocks, fed: base.snd.fed, mode: cfg.Site.Mode,
		started: base.started, mail: base.sendMail.opts.On, writing: app.NewWriting(st.db),
	}
	if err := startAccounts(ctx, h, cfg, st, base, log, &uc); err != nil {
		return nil, err
	}
	if err := startSignInWays(ctx, h, cfg, given, st, base, log, l, &uc); err != nil {
		return nil, err
	}
	if err := startPublishing(ctx, h, cfg, st, base, log, &uc); err != nil {
		return nil, err
	}
	if err := startApps(h, cfg, st, log, l, &uc); err != nil {
		return nil, err
	}
	if err := startFederation(h, cfg, st, base, log, &uc); err != nil {
		return nil, err
	}
	clientIP := httpx.NewClientIP(cfg.Server.TrustedProxies)
	if uc.badCookies, err = web.NewBadCookies(clientIP, h.Clock, log); err != nil {
		return nil, err
	}
	sweeps, err := startSweeps(ctx, h, cfg, st, base, uc, log)
	if err != nil {
		return nil, err
	}

	tel, err := telemetry.NewProviders(ctx, cfg.Telemetry, version, log)
	if err != nil {
		return nil, err
	}
	// Whichever stops telemetry first, the flush or a halt, takes this:
	// Shutdown runs once, and a second call waits for the first, which a
	// halt must not.
	telStopping := &atomic.Bool{}
	l.opened(haltTelemetry(ctx, tel, telStopping))
	defer func() {
		if err != nil {
			stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), drain)
			defer cancel()
			err = errors.Join(err, tel.Shutdown(stop))
		}
	}()
	run, err := startServers(ctx, h, cfg, st, tel, clientIP, uc, log)
	if err != nil {
		return nil, err
	}
	run.telStopping, run.jobs, run.sweeps = telStopping, base.queue, sweeps
	return run, nil
}

// serveBase is what start makes below every use case: the keyring, the
// renderer, when Pisati started, the senders, the mail serve sends, and
// the queues of jobs and of mail.
type serveBase struct {
	keyring   *crypto.Keyring
	renderer  *app.Renderer
	started   time.Time
	snd       senders
	sendMail  serveMail
	queue     *jobs.Client
	mailQueue app.MailQueue
}

// startCheckMode refuses a single site with more than one account or
// blog, before anything is made.
func startCheckMode(ctx context.Context, st *state, cfg config.Config) error {
	err := app.CheckStart(ctx, st.db, cfg.Site.Mode)
	if err == nil {
		return nil
	}
	if many, ok := errors.AsType[*app.SingleHoldsManyError](err); ok {
		return explain.New(err, "site.mode is single, but the database holds %s and %s. Single mode serves "+
			"one account's one blog. Set site.mode to multi, or delete the others, then start Pisati again.",
			explain.Count(int64(many.Accounts), "account", "accounts"), explain.Count(int64(many.Blogs), "blog", "blogs"))
	}
	return err
}

// startBase makes, in order, the keyring, the renderer, the senders, the
// mail serve sends, the jobs Client and the queue of mail.
func startBase(ctx context.Context, h Host, cfg config.Config, creds fs.FS, given secrets, st *state,
	log *slog.Logger,
) (serveBase, error) {
	var b serveBase
	key, origin, err := loadMainKey(ctx, cfg.Keys.MainKey, creds, st.dir, log)
	if err != nil {
		return b, err
	}
	if b.keyring, err = openKeyring(ctx, st.db, st.dir, cfg.Keys.MainKey, key, origin); err != nil {
		return b, err
	}
	// The maths engine and the renderer, made once: compiling Temml is
	// the costly part.
	if b.renderer, err = newRenderer(st.db, h.Clock, log, cfg.Site.Mode); err != nil {
		return b, err
	}
	// When Pisati started, read once: a reading page is never older, as
	// this Pisati may draw it differently from the last.
	b.started = h.Clock()
	if b.snd, err = newSenders(ctx, st.db, b.keyring, b.renderer, cfg, h, log, b.started); err != nil {
		return b, err
	}
	if b.sendMail, err = newServeMail(ctx, cfg, given, st.db, b.keyring, h, log); err != nil {
		return b, err
	}
	b.queue, err = newJobs(st.db, b.keyring, b.renderer, cfg.Server.BaseURL, b.sendMail.opts.On, h, log,
		b.sendMail.and(b.snd.register))
	if err != nil {
		return b, err
	}
	b.mailQueue, err = app.NewMailQueue(app.MailQueueDeps{
		On: b.sendMail.opts.On, Store: st.db, Jobs: b.queue, Clock: h.Clock, Log: log,
	})
	return b, err
}

// startQueue queues the jobs a start owes: the mail that waits in the
// outbox, the announcement of a changed mode, and the stale renders and
// search index an older renderer made.
func startQueue(ctx context.Context, cfg config.Config, st *state, b serveBase) error {
	// What waits in the outbox from before this start is sent at once.
	if b.sendMail.opts.On {
		if err := app.QueueMailDispatch(ctx, st.db, b.queue); err != nil {
			return err
		}
	}
	// A change of the site's mode changes every actor's addresses, which
	// their followers' servers are told once.
	if _, err := app.QueueAnnounce(ctx, st.db, b.queue, cfg.Site.Mode); err != nil {
		return err
	}
	if err := b.renderer.QueueStale(ctx, b.queue); err != nil {
		return err
	}
	return b.renderer.QueueReindex(ctx, b.queue)
}

// startAccounts makes, in order, into uc, the sign-in ways, the sessions,
// the security log, chained under its key, the accounts, the settings,
// which it logs as they are at start, the flows, the credentials, the
// sign-in throttle and the sign-in.
func startAccounts(ctx context.Context, h Host, cfg config.Config, st *state, b serveBase, log *slog.Logger,
	uc *accountUseCases,
) (err error) {
	uc.ways = signInWays(cfg)
	if uc.sessions, err = app.NewSessions(st.db, h.Clock, h.Rand, cfg.Server.BaseURL, uc.ways, log); err != nil {
		return err
	}
	// The key every account's security log is chained under, made on the
	// first start.
	logKey, err := app.LoadLogKey(ctx, st.db, b.keyring, h.Rand)
	if err != nil {
		return err
	}
	uc.securityLog, err = app.NewSecurityLog(app.SecurityLogDeps{
		Store: st.db, Key: logKey, Clock: h.Clock, Rand: h.Rand, Logger: log, Provider: providerName(cfg),
		Mail: b.mailQueue,
	})
	if err != nil {
		return err
	}
	core, err := newCore(h.Clock, cfg.Site.Mode)
	if err != nil {
		return err
	}
	uc.core = core
	uc.accounts, err = app.NewAccounts(app.AccountsDeps{
		Store: st.db, Sessions: uc.sessions, Log: uc.securityLog, Clock: h.Clock, Rand: h.Rand, Logger: log,
		Provider: cfg.OIDC, Ways: uc.ways, Jobs: b.queue, Core: core, Keyring: b.keyring, Mode: cfg.Site.Mode,
		Base: cfg.Server.BaseURL,
	})
	if err != nil {
		return err
	}
	if uc.settings, err = app.NewSettings(st.db, h.Clock, log, cfg.Site.Mode, cfg.Server.BaseURL); err != nil {
		return err
	}
	// The admin panel's reads, and its changes of blogs' standing.
	uc.panel, err = app.NewPanel(app.PanelDeps{
		Store: st.db, Clock: h.Clock, Keyring: b.keyring, Ways: uc.ways, Mode: cfg.Site.Mode,
	})
	if err != nil {
		return err
	}
	if uc.moderation, err = app.NewModeration(app.ModerationDeps{Accounts: uc.accounts, Mail: b.mailQueue}); err != nil {
		return err
	}
	// The admin panel's history page, and the sweep that deletes what it
	// has kept long enough.
	if uc.adminHistory, err = app.NewAdminHistory(app.AdminHistoryDeps{Store: st.db, Clock: h.Clock, Logger: log}); err != nil {
		return err
	}
	// The site's pages, drawn again by any change to the embed hosts the
	// settings make.
	uc.sitePages, err = app.NewSitePages(app.SitePagesDeps{
		Store: st.db, Clock: h.Clock, Renderer: b.renderer, Settings: uc.settings, Logger: log, Mode: cfg.Site.Mode,
	})
	if err != nil {
		return err
	}
	if err := logSettingsAtStart(ctx, uc.settings, log); err != nil {
		return err
	}
	return startCredentials(h, cfg, st, b, log, uc)
}

// logSettingsAtStart logs the site's settings as they are at start, named
// as pisati settings names them.
func logSettingsAtStart(ctx context.Context, settings *app.Settings, log *slog.Logger) error {
	live, err := settings.Values(ctx)
	if err != nil {
		return err
	}
	keys := app.SiteKeys()
	inForce := make([]any, 0, 2*len(keys))
	for _, k := range keys {
		inForce = append(inForce, k.Name, live[k.Name])
	}
	log.InfoContext(ctx, "the site's settings at start", inForce...)
	return nil
}

// startCredentials makes, in order, into uc, the flows, the credentials,
// the sign-in throttle and the sign-in.
func startCredentials(h Host, cfg config.Config, st *state, b serveBase, log *slog.Logger, uc *accountUseCases) (err error) {
	if uc.flows, err = app.NewFlows(st.db, b.keyring, uc.securityLog, cfg.Server.BaseURL, h.Clock, h.Rand); err != nil {
		return err
	}
	if uc.credentials, err = app.NewCredentials(st.db, b.keyring, cfg.Server.BaseURL, h.Clock, h.Rand); err != nil {
		return err
	}
	uc.throttle, err = app.NewThrottle(st.db, b.keyring, cfg.Server.BaseURL, h.Clock, h.Rand, app.DefaultThrottleOptions())
	if err != nil {
		return err
	}
	uc.signIn, err = app.NewSignIn(app.SignInDeps{
		Store: st.db, Accounts: uc.accounts, Credentials: uc.credentials, Flows: uc.flows, Sessions: uc.sessions,
		Log: uc.securityLog, Throttle: uc.throttle, Hasher: b.snd.hasher, Logger: log,
	})
	return err
}

// startSignInWays makes, in order, into uc, the notices, the enrolment,
// the step-up, the management of an account's methods, the one-time
// links, the setup page's use case, given its token, the sign-up, the
// invites, the passkeys, which it logs when they are not offered, and the
// OIDC provider's use case, the zero app.OIDC, which offers none, with no
// provider.
func startSignInWays(ctx context.Context, h Host, cfg config.Config, given secrets, st *state, b serveBase,
	log *slog.Logger, l *life, uc *accountUseCases,
) (err error) {
	if uc.notices, err = app.NewNotices(st.db, h.Clock); err != nil {
		return err
	}
	if err := startSecondFactors(h, cfg, st, b, uc); err != nil {
		return err
	}
	uc.links, err = app.NewLinks(app.LinksDeps{
		Store: st.db, Sessions: uc.sessions, Log: uc.securityLog, Throttle: uc.throttle, Logger: log, Clock: h.Clock,
		Ways: uc.ways,
	})
	if err != nil {
		return err
	}
	if err := startNewAccounts(h, cfg, given.token, st, log, uc); err != nil {
		return err
	}
	uc.passkeys, err = app.NewPasskeys(app.PasskeyDeps{
		Store: st.db, Credentials: uc.credentials, Flows: uc.flows, Sessions: uc.sessions, Log: uc.securityLog,
		Throttle: uc.throttle, SignIn: uc.signIn, Base: cfg.Server.BaseURL, Clock: h.Clock, Rand: h.Rand, Ways: uc.ways,
	})
	if err != nil {
		return err
	}
	if !uc.passkeys.Offered() {
		log.InfoContext(ctx, "passkeys not offered", "setting", "server.base_url (PISATI_SERVER_BASE_URL)",
			"reason", "its host is an IP address, and a browser refuses a passkey there",
			"fix", "serve the site at a domain name, such as localhost on this machine, to offer passkeys")
	}
	uc.oidc, err = newProvider(ctx, cfg, given.client, oidcUseCases{
		store: st.db, accounts: uc.accounts, flows: uc.flows, sessions: uc.sessions, log: uc.securityLog,
		signIn: uc.signIn, passkeys: uc.passkeys,
	}, h, log, l)
	return err
}

// startSecondFactors makes, in order, into uc, the enrolment, the step-up
// and the management of an account's methods.
func startSecondFactors(h Host, cfg config.Config, st *state, b serveBase, uc *accountUseCases) (err error) {
	uc.enrolment, err = app.NewEnrolment(app.EnrolDeps{
		Store: st.db, Credentials: uc.credentials, Flows: uc.flows, Sessions: uc.sessions, Log: uc.securityLog,
		Throttle: uc.throttle, SignIn: uc.signIn, Hasher: b.snd.hasher, Base: cfg.Server.BaseURL, Clock: h.Clock,
		Ways: uc.ways,
	})
	if err != nil {
		return err
	}
	if uc.stepUp, err = app.NewStepUp(app.StepUpDeps{SignIn: uc.signIn}); err != nil {
		return err
	}
	uc.manage, err = app.NewManage(app.ManageDeps{
		Store: st.db, Credentials: uc.credentials, Flows: uc.flows, Sessions: uc.sessions, Log: uc.securityLog,
		Throttle: uc.throttle, SignIn: uc.signIn, Hasher: b.snd.hasher, Clock: h.Clock,
	})
	return err
}

// startNewAccounts makes, in order, into uc, the setup page's use case,
// given token, the sign-up and the invites.
func startNewAccounts(h Host, cfg config.Config, token auth.SetupToken, st *state, log *slog.Logger,
	uc *accountUseCases,
) (err error) {
	uc.setup, err = app.NewSetup(app.SetupDeps{
		Store: st.db, Accounts: uc.accounts, Sessions: uc.sessions, Token: token, Logger: log,
	})
	if err != nil {
		return err
	}
	uc.signups, err = app.NewSignups(app.SignupDeps{
		Store: st.db, Accounts: uc.accounts, Sessions: uc.sessions, Logger: log, Clock: h.Clock, Mode: cfg.Site.Mode,
	})
	if err != nil {
		return err
	}
	uc.invites, err = app.NewInvites(app.InvitesDeps{
		Store: st.db, Logger: log, Clock: h.Clock, Rand: h.Rand, Flows: uc.flows, Mode: cfg.Site.Mode,
	})
	return err
}

// startApps shares a guarded client with no exempt hosts across consent requests.
func startApps(h Host, cfg config.Config, st *state, log *slog.Logger, l *life, uc *accountUseCases) error {
	opts := app.IndieAuthClientOptions()
	if h.appTransport != nil {
		h.appTransport(&opts)
	}
	client, err := outbound.New(opts)
	if err != nil {
		return err
	}
	l.opened(func() error {
		client.CloseIdleConnections()
		return nil
	})
	uc.apps, err = app.NewApps(app.AppsDeps{
		Store: st.db, Tokens: uc.tokens, Settings: uc.settings, Log: uc.securityLog, Clients: client,
		Base: cfg.Server.BaseURL, Mode: cfg.Site.Mode, Clock: h.Clock, Rand: h.Rand, Logger: log, Version: version,
	})
	return err
}

// startPublishing makes, in order, into uc, the share links, the tokens,
// the blogs and posts, the reader, the search, the use cases that send mail, the
// feeds and the sitemaps.
func startPublishing(ctx context.Context, h Host, cfg config.Config, st *state, b serveBase, log *slog.Logger,
	uc *accountUseCases,
) (err error) {
	uc.shares, err = app.NewShares(app.SharesDeps{Store: st.db, Log: uc.securityLog, Clock: h.Clock, Rand: h.Rand})
	if err != nil {
		return err
	}
	// A token's lines are logged as the API's calls run, so each carries
	// its call's request ID, as the API's own lines do.
	uc.tokens, err = app.NewTokens(app.TokensDeps{
		Store: st.db, Log: uc.securityLog, Clock: h.Clock, Rand: h.Rand,
		Logger: slog.New(httpx.LogRequestIDs(log.Handler())),
	})
	if err != nil {
		return err
	}
	// A blog's time zone is loaded by its name from the zone database
	// built into Pisati.
	uc.blogs, err = app.NewBlogs(app.BlogsDeps{
		Store: st.db, Renderer: b.renderer, Hasher: b.snd.hasher, Jobs: b.queue, Zones: time.LoadLocation,
		Clock: h.Clock, Rand: h.Rand, Log: log, Mode: cfg.Site.Mode,
	})
	if err != nil {
		return err
	}
	uc.posts, err = app.NewPosts(app.PostsDeps{
		Store: st.db, Renderer: b.renderer, Blogs: uc.blogs, Shares: uc.shares, Jobs: b.queue, Clock: h.Clock,
		Rand: h.Rand, Base: cfg.Server.BaseURL, MailOn: b.sendMail.opts.On,
	})
	if err != nil {
		return err
	}
	if uc.imports, err = app.NewImport(app.ImportDeps{Store: st.db, Posts: uc.posts}); err != nil {
		return err
	}
	if uc.reader, err = app.NewReader(app.ReaderDeps{Reading: uc.reading, Mode: cfg.Site.Mode}); err != nil {
		return err
	}
	if uc.search, err = app.NewSearch(app.SearchDeps{Reading: uc.reading, Mode: cfg.Site.Mode}); err != nil {
		return err
	}
	if err := startMailUses(ctx, h, st, b, log, uc); err != nil {
		return err
	}
	uc.feeds, err = app.NewFeeds(app.FeedsDeps{
		Reading: uc.reading, Mode: cfg.Site.Mode, Base: cfg.Server.BaseURL, ReadTheRest: msg.FeedReadTheRest(msg.English),
		ReaderTitle: func(siteName string) string { return msg.ReaderFeedTitle(msg.English, siteName) },
	})
	if err != nil {
		return err
	}
	uc.sitemaps, err = app.NewSitemaps(app.SitemapsDeps{
		Reading: uc.reading, Mode: cfg.Site.Mode, Base: cfg.Server.BaseURL, Log: log,
	})
	return err
}

// startMailUses makes, into uc, the use cases that send mail.
func startMailUses(ctx context.Context, h Host, st *state, b serveBase, log *slog.Logger, uc *accountUseCases) error {
	mailUC, err := newMailUses(ctx, mailDeps{
		opts: b.sendMail.opts, db: st.db, keyring: b.keyring, sessions: uc.sessions, credentials: uc.credentials,
		signIn: uc.signIn, passkeys: uc.passkeys, securityLog: uc.securityLog, hasher: b.snd.hasher, queue: b.mailQueue,
	}, h, log)
	if err != nil {
		return err
	}
	uc.addresses, uc.resets, uc.news, uc.postEmail = mailUC.addresses, mailUC.resets, mailUC.news, mailUC.postEmail
	uc.replyTo, uc.subs, uc.owner, uc.unsub = mailUC.replyTo, mailUC.subs, mailUC.owner, mailUC.unsub
	uc.adminDigest, err = app.NewAdminDigest(app.AdminDigestDeps{Store: st.db, Clock: h.Clock, Mail: b.mailQueue})
	if err != nil {
		return err
	}
	// The admin panel's messages: sent when the site sends mail, and
	// refused otherwise.
	uc.jobs = b.queue
	uc.adminMail, err = app.NewAdminMail(app.AdminMailDeps{
		On: b.sendMail.opts.On, Store: st.db, Jobs: b.queue, Clock: h.Clock, Rand: h.Rand, Log: log,
	})
	if err != nil {
		return err
	}
	// The admins' search finds an account by a whole address under the
	// mail keys, which a site that sends no mail does not have.
	uc.adminSearch, err = app.NewAdminSearch(app.AdminSearchDeps{Panel: uc.panel, Search: uc.search, Keys: mailUC.keys})
	return err
}

// startFederation makes, in order, into uc, the federation's use cases,
// the controls of a blog's followers and the Follow form.
func startFederation(h Host, cfg config.Config, st *state, b serveBase, log *slog.Logger, uc *accountUseCases) error {
	var err error
	if uc.reports, err = app.NewReports(app.ReportsDeps{Store: st.db, Clock: h.Clock, Rand: h.Rand, Logger: log}); err != nil {
		return err
	}
	fedUses, err := newFederationUseCases(st.db, uc.fed, uc.reading, uc.reports, b.snd.fetcher, b.queue, cfg, h, log)
	if err != nil {
		return err
	}
	uc.fedDocs, uc.verifier, uc.inbox = fedUses.docs, fedUses.verifier, fedUses.inbox
	uc.followers, err = app.NewFollowerControls(app.FollowerControlsDeps{
		Store: st.db, Federation: uc.fed, Jobs: b.queue, Zones: time.LoadLocation, Clock: h.Clock, Rand: h.Rand, Log: log,
	})
	if err != nil {
		return err
	}
	// The Follow form's limit by the reader's server, apart from its limit
	// by the reader's address, which the site's limiters hold.
	followHosts, err := httpx.NewLimiter(httpx.FollowHostLimiterOptions(), h.Clock)
	if err != nil {
		return err
	}
	uc.followForm, err = app.NewFollowForm(app.FollowFormDeps{
		Federation: uc.fed, Fetcher: b.snd.fetcher, Limit: followHosts.AdmitKey, Log: log,
	})
	return err
}

// startSweeps returns what serve sweeps, in the order it sweeps them, and
// runs their first round, before anything listens, so that it runs beside
// no request; SweepEvery runs the next ones. After the sweep, which takes
// an owner the setup page made and that was never set up, it logs what
// the operator should know of the setup page.
func startSweeps(ctx context.Context, h Host, cfg config.Config, st *state, b serveBase, uc accountUseCases,
	log *slog.Logger,
) ([]app.Sweep, error) {
	sweeps := []app.Sweep{
		{What: "expired sessions", Run: uc.sessions.Sweep},
		{What: "ended sessions' IDs past their cookies' life", Run: uc.sessions.SweepEnded},
		{What: "security events past their retention", Run: uc.securityLog.Sweep},
		{What: "the daily check of every account's security log", Run: uc.securityLog.CheckChains, Counts: app.SweepCountsBroken},
		{What: "accounts never set up", Run: uc.accounts.SweepUnenrolled},
		{What: "expired flows", Run: uc.flows.Sweep},
		{What: "forgotten sign-in failures", Run: uc.throttle.SweepFailures},
		{What: "expired device cookies", Run: uc.throttle.SweepDevices},
		{What: "expired one-time links", Run: uc.links.Sweep},
		{What: "expired notices", Run: uc.notices.Sweep},
		{What: "invites ended 30 days ago", Run: uc.invites.Sweep},
		{What: "expired share links", Run: uc.shares.Sweep},
		{What: "app codes older than a day", Run: uc.apps.Sweep},
		{What: "tokens ended 30 days ago", Run: uc.tokens.Sweep},
		{What: "expired unlocks of password blogs", Run: uc.unlocks.Sweep},
		{What: "counts of session cookies that name no session", Run: uc.badCookies.Flush},
		{What: "followers of servers that failed on 7 different days", Run: uc.fed.SweepDeadHosts},
		{What: "remote accounts unused for 30 days", Run: uc.fed.SweepUnusedAccounts},
		{What: "activities not delivered within 30 days", Run: uc.fed.SweepOldOutbox},
		{What: "keys of departed blogs with nothing left to send", Run: uc.fed.SweepDepartedKeys},
		{What: "admin emails for waiting sign-ups and reports", Run: uc.adminDigest.Send},
		{What: "closed reports past 90 days", Run: uc.reports.Sweep},
		{What: "admin history past its retention", Run: uc.adminHistory.Sweep},
	}
	mailSweeps, err := app.NewMailSweeps(app.MailSweepsDeps{
		On: b.sendMail.opts.On, Store: st.db, Jobs: b.queue, Clock: h.Clock, Log: log,
	})
	if err != nil {
		return nil, err
	}
	sweeps = append(sweeps, mailSweeps.Sweeps()...)
	if err := app.SweepNow(ctx, log, sweeps...); err != nil {
		return nil, err
	}
	if err := setupLine(ctx, uc.setup, cfg.Setup.Token, log); err != nil {
		return nil, err
	}
	return sweeps, nil
}

// haltTelemetry returns what stops tel on a halt, unless the flush took
// stopping first: at once, without waiting for an export.
func haltTelemetry(ctx context.Context, tel telemetry.Providers, stopping *atomic.Bool) func() error {
	return func() error {
		if !stopping.CompareAndSwap(false, true) {
			return nil
		}
		// An ended context: Shutdown stops both providers at once,
		// without waiting for an export.
		now, cancel := context.WithCancel(context.WithoutCancel(ctx))
		cancel()
		if err := tel.Shutdown(now); !errors.Is(err, context.Canceled) {
			return err
		}
		return nil
	}
}

// startServers makes both web listeners' handlers, the Gopher server while
// Gopher is on, which it logs, and, last, the listeners, and returns what
// serve runs of them, with tel, the collector and the reading; the caller
// fills in the rest.
func startServers(ctx context.Context, h Host, cfg config.Config, st *state, tel telemetry.Providers,
	clientIP httpx.ClientIP, uc accountUseCases, log *slog.Logger,
) (*running, error) {
	public, err := publicHandler(ctx, h, cfg, tel, clientIP, uc, log)
	if err != nil {
		return nil, err
	}
	internal := internalHandler(st.db, tel, cfg.Telemetry.Pprof, h.Clock, log)
	var gopherSrv *gopherserver.Server
	if cfg.Gopher.On() {
		uses := gopherUseCases{reading: uc.reading, search: uc.search, blogs: uc.blogs, settings: uc.settings}
		gopherSrv, err = newGopher(cfg, uses, tel, h, log)
		if err != nil {
			return nil, err
		}
	}
	lns, err := listenAll(ctx, listeners(cfg))
	if err != nil {
		return nil, err
	}
	// Once its listener is open, so that a refused port is not first
	// logged as on.
	logGopher(ctx, cfg.Gopher, log)
	publicLn, internalLn := lns[0], lns[1]
	var gopherLn net.Listener
	if gopherSrv != nil {
		gopherLn = lns[2]
	}
	return &running{
		log:        log,
		tel:        tel,
		collector:  cfg.Telemetry.OTLPEndpoint,
		public:     httpx.NewServer(cfg.Server.Listen, public, httpx.DefaultTimeouts(), log),
		internal:   httpx.NewServer(cfg.Server.InternalListen, internal, httpx.DefaultTimeouts(), log),
		publicLn:   publicLn,
		internalLn: internalLn,
		gopher:     gopherSrv,
		gopherLn:   gopherLn,
		reading:    uc.reading,
	}, nil
}

// readersDrawn is the record serve logs once the posts still being drawn
// for readers as it stopped are drawn.
const readersDrawn = "drawing for readers finished"

// The settings the web's two listeners' addresses come from, and their
// variables, for the errors that name them.
const (
	publicSetting   = "server.listen (PISATI_SERVER_LISTEN)"
	internalSetting = "server.internal_listen (PISATI_SERVER_INTERNAL_LISTEN)"
)

// listenAll listens on each of ls, and returns the listeners in ls's
// order. When any cannot be used, it returns every refusal, and closes the
// listeners it did open.
func listenAll(ctx context.Context, ls []listener) ([]net.Listener, error) {
	var lc net.ListenConfig
	lns := make([]net.Listener, len(ls))
	all, _ := newGroup(ctx)
	for i, l := range ls {
		others := slices.Delete(slices.Clone(ls), i, i+1)
		all.Go(func() (err error) {
			lns[i], err = listen(ctx, &lc, l, others)
			return err
		})
	}
	if err := all.Wait(); err != nil {
		for _, ln := range lns {
			if ln != nil {
				err = errors.Join(err, ln.Close())
			}
		}
		return nil, err
	}
	return lns, nil
}

// listen listens on l. others are serve's other listeners: one on the
// same port may hold l's address itself, under another name.
func listen(ctx context.Context, lc *net.ListenConfig, l listener, others []listener) (net.Listener, error) {
	addr, setting := l.addr, l.setting
	ln, err := lc.Listen(ctx, "tcp", addr.String())
	samePort := slices.IndexFunc(others, func(o listener) bool { return o.addr.Port() == addr.Port() })
	switch {
	case errors.Is(err, syscall.EADDRINUSE) && samePort >= 0:
		// Pisati's own listener there may hold addr under another name,
		// which no lookup at start would show: the advice holds either way.
		other := others[samePort]
		return nil, explain.New(err, "Pisati cannot listen on %[1]s, the address that %[2]s sets, because that address is in "+
			"use already. %[4]s is %[3]s, on the same port, and Pisati's own listener there may be what uses it. Set "+
			"one of the two settings to another port. If Pisati still cannot listen on %[1]s after that change, "+
			"another process uses it: stop that process, or set %[2]s to another address", addr, setting, other.addr,
			other.setting)
	case errors.Is(err, syscall.EADDRINUSE):
		return nil, explain.New(err, "Pisati cannot listen on %s, the address that %s sets, because another process already "+
			"uses it. Stop that process, or set %s to another address", addr, setting, setting)
	case errors.Is(err, syscall.EACCES):
		return nil, explain.New(err, "Pisati cannot listen on %s, the address that %s sets, because the operating "+
			"system does not let the user that runs Pisati listen there. Set %s to an address and port that this user "+
			"may listen on. On most systems, only privileged users may listen on a port below 1024, and a security "+
			"policy such as SELinux or AppArmor can refuse others", addr, setting, setting)
	case errors.Is(err, syscall.EADDRNOTAVAIL):
		return nil, explain.New(err, "Pisati cannot listen on %s, the address that %s sets, because this machine has "+
			"no such address. Set %s to an address of this machine, or leave its host out, as in :%d, to listen on "+
			"every address", addr, setting, setting, addr.Port())
	case err != nil:
		return nil, explain.New(err, "Pisati cannot listen on %s, the address that %s sets: %s. Check that the host in "+
			"%s is a name or an address of this machine", addr, setting, reason(err), setting)
	}
	return ln, nil
}

// accountUseCases are the use cases of the accounts that serve's site
// serves.
type accountUseCases struct {
	core        *render.Renderer
	sessions    *app.Sessions
	accounts    *app.Accounts
	settings    *app.Settings
	sitePages   *app.SitePages
	panel       *app.Panel
	moderation  *app.Moderation
	adminSearch *app.AdminSearch
	// adminMail queues the panel's messages, and adminHistory reads its
	// history and sweeps it.
	adminMail    *app.AdminMail
	adminHistory *app.AdminHistory
	// jobs queues the jobs a change of the embed hosts needs.
	jobs        app.Jobs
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
	blogs       *app.Blogs
	posts       *app.Posts
	imports     *app.Import
	shares      *app.Shares
	tokens      *app.Tokens
	apps        *app.Apps
	reading     *app.Reading
	reader      *app.Reader
	feeds       *app.Feeds
	sitemaps    *app.Sitemaps
	unlocks     *app.Unlocks
	search      *app.Search
	// addresses keeps each account's email address, resets resets a
	// password by a mailed link, and mail is whether the site sends mail,
	// as both were made with.
	addresses *app.Addresses
	resets    *app.Resets
	news      *app.Newsletter
	postEmail *app.PostEmail
	replyTo   *app.ReplyTo
	subs      *app.Subscriptions
	owner     *app.Subscribers
	unsub     *app.Unsubscribe
	// adminDigest emails the owner and the admins once a day while
	// sign-ups or reports wait, and keeps each one's switch for it.
	adminDigest *app.AdminDigest
	mail        bool
	// mode is the site's mode, and started when Pisati started.
	mode    coresite.Mode
	started time.Time
	// oidc is the OIDC provider's use case: nil with none.
	oidc *app.OIDC
	// badCookies counts the session cookies that name no session.
	badCookies *web.BadCookies
	// ways is how the site lets an account sign in, which the use cases
	// were built with.
	ways app.SignInWays
	// followers lists a blog's followers and removes, blocks and unblocks
	// them.
	followers *app.FollowerControls
	// followForm sends a reader to their own server to follow a blog.
	followForm *app.FollowForm
	// fed, fedDocs, verifier and inbox are the federation's use cases,
	// which its routes serve: inbox is nil for a site whose address cannot
	// federate.
	fed      *app.Federation
	fedDocs  *app.FedDocs
	verifier *app.Verifier
	inbox    *app.Inbox
	// reports keeps the reports other servers send, which the inbox
	// stores.
	reports *app.Reports
}

// federationUseCases are what the federation's routes serve: the
// documents, the verifier of signatures, and the inbox, nil for a site
// whose address cannot federate.
type federationUseCases struct {
	docs     *app.FedDocs
	verifier *app.Verifier
	inbox    *app.Inbox
}

// newFederationUseCases returns the use cases the federation's routes
// serve from fed and reading: the documents; the verifier of signatures,
// which fetches keys with fetcher, the process's one; and the inbox, which
// queues what it sends with queue and stores reports in reports. A site whose address is not https at
// a host name can never turn federation on, so it gets no inbox, and its
// inboxes answer as routes that are not there.
func newFederationUseCases(db *store.Store, fed *app.Federation, reading *app.Reading, reports *app.Reports,
	fetcher *app.Fetcher, queue app.Jobs, cfg config.Config, h Host, log *slog.Logger,
) (federationUseCases, error) {
	base := cfg.Server.BaseURL
	docs, err := app.NewFedDocs(app.FedDocsDeps{
		Store: db, Federation: fed, Reading: reading, Base: base, Mode: cfg.Site.Mode, Clock: h.Clock,
		Version: version, ReadTheRest: msg.FeedReadTheRest(msg.English),
	})
	if err != nil {
		return federationUseCases{}, err
	}
	verifier, err := app.NewVerifier(app.VerifierDeps{Fetcher: fetcher, Federation: fed, Base: base, Clock: h.Clock})
	if err != nil {
		return federationUseCases{}, err
	}
	uses := federationUseCases{docs: docs, verifier: verifier}
	addrs, err := federation.NewAddresses(base.String())
	if err != nil {
		return uses, nil //nolint:nilerr // an address that cannot federate has no inbox, as its doc comment says
	}
	if uses.inbox, err = app.NewInbox(app.InboxDeps{
		Store: db, Federation: fed, Verifier: verifier, Jobs: queue, Clock: h.Clock, Rand: h.Rand, Log: log, Addresses: addrs,
		Reports: reports,
	}); err != nil {
		return federationUseCases{}, err
	}
	return uses, nil
}

// publicHandler returns the public listener's handler: the site, inside
// the chain every request passes, outermost first, finding each client
// with clientIP.
func publicHandler(ctx context.Context, h Host, cfg config.Config, tel telemetry.Providers, clientIP httpx.ClientIP,
	uc accountUseCases, log *slog.Logger,
) (http.Handler, error) {
	base := cfg.Server.BaseURL
	assets, err := web.NewAssets(ctx, web.Dist(), base, cfg.Dev)
	if err != nil {
		return nil, err
	}
	pages, err := httpx.NewLimiter(httpx.PageLimiterOptions(), h.Clock)
	if err != nil {
		return nil, err
	}
	reports, err := httpx.NewLimiter(httpx.CSPReportLimiterOptions(), h.Clock)
	if err != nil {
		return nil, err
	}
	limiters, err := accountLimiters(h.Clock)
	if err != nil {
		return nil, err
	}
	site, err := web.NewSite(web.Deps{
		Assets: assets, Base: base, Reports: reports, IP: clientIP, Limiters: limiters, Log: log, SignIns: tel.SignIns(),
		Sessions: uc.sessions, Accounts: uc.accounts, Settings: uc.settings, SecurityLog: uc.securityLog,
		Flows: uc.flows, Credentials: uc.credentials, Throttle: uc.throttle, SignIn: uc.signIn, Notices: uc.notices,
		Enrolment: uc.enrolment, StepUp: uc.stepUp, Manage: uc.manage, Writing: uc.writing, Links: uc.links, Setup: uc.setup,
		Signups: uc.signups, Invites: uc.invites, Passkeys: uc.passkeys, Tokens: uc.tokens, Apps: uc.apps, Blogs: uc.blogs, Followers: uc.followers, FollowForm: uc.followForm, Posts: uc.posts, Shares: uc.shares, Import: uc.imports,
		Federation: uc.fed, FedDocs: uc.fedDocs, Verifier: uc.verifier, Inbox: uc.inbox,
		OIDC: uc.oidc, Ways: uc.ways, Reading: uc.reading, Reader: uc.reader, Feeds: uc.feeds, Sitemaps: uc.sitemaps, Unlocks: uc.unlocks, Mode: uc.mode, Started: uc.started, Clock: h.Clock,
		Search: uc.search, SitePages: uc.sitePages, Panel: uc.panel, Moderation: uc.moderation, Version: version, AdminReports: uc.reports, AdminSearch: uc.adminSearch,
		AdminMail: uc.adminMail, AdminHistory: uc.adminHistory, AdminDigest: uc.adminDigest, Jobs: uc.jobs,
		Addresses: uc.addresses, Resets: uc.resets, Newsletter: uc.news, PostEmail: uc.postEmail, ReplyTo: uc.replyTo, Subscriptions: uc.subs, Subscribers: uc.owner, Unsubscribe: uc.unsub, Mail: uc.mail,
		Gopher: gopherOrigin(cfg.Gopher),
	})
	if err != nil {
		return nil, err
	}
	programs, err := newProgramHandlers(h, cfg, clientIP, uc, site.Missing(), assets, log)
	if err != nil {
		return nil, err
	}
	// A path that holds a token is logged as its route's pattern, whatever
	// answers it, a refusal before the site's routes included. No path of
	// the API holds one: its token comes in a header.
	tokens, err := httpx.NewPathMask(web.TokenPaths()...)
	if err != nil {
		return nil, err
	}
	// Refusals before dispatch still use the endpoint's own error form.
	refuse := embed.Refusals(indieweb.Refusals(api.Refusals(site)))
	// Only website requests may read or renew a session.
	website := web.SessionMiddleware(uc.sessions, uc.badCookies, log)(site.Handler())
	cardStyle, built := assets.CardTag()
	files := assets.Handler()
	split := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if embed.Under(r) {
			programs.embeds.ServeHTTP(w, r)
			return
		}
		if built && r.URL.Path == cardStyle.URL() {
			files.ServeHTTP(w, r)
			return
		}
		if api.Under(r) {
			programs.api.ServeHTTP(w, r)
			return
		}
		if indieweb.Under(r) {
			programs.apps.ServeHTTP(w, r)
			return
		}
		website.ServeHTTP(w, r)
	})
	return httpx.Chain(split,
		httpx.RequestID(),
		httpx.Recover(log, tokens),
		tel.HTTP(h.Clock, cfg.Server.TrustedProxies),
		httpx.AccessLog(log, h.Clock, tokens),
		httpx.SecurityHeaders(base, cfg.Server.HSTS, cfg.Dev),
		httpx.CrossOrigin(base, refuse, headerless),
		pages.MiddlewareSkipping(clientIP, refuse, web.FederationRoute),
	), nil
}

// headerless reports whether r may come with neither Sec-Fetch-Site nor
// Origin, as a program sends it: other servers' posts to the inboxes and
// mail clients' servers' to an unsubscribe link (RFC 8058), by POST
// alone, and calls of the API and app endpoints. These programs need no
// session cookie. They are still subject to the site's page limiter.
func headerless(r *http.Request) bool {
	return (r.Method == http.MethodPost && web.HeaderlessPost(r)) || api.Under(r) || indieweb.Under(r)
}

type programHandlers struct {
	api, apps, embeds http.Handler
}

// A token and an address presenting bad tokens each have one budget
// across the API and Micropub. Exchanges and revocations have their own.
func newProgramHandlers(h Host, cfg config.Config, clientIP httpx.ClientIP, uc accountUseCases, missing http.Handler, assets *web.Assets,
	log *slog.Logger,
) (programHandlers, error) {
	byToken, err := httpx.NewLimiter(httpx.APITokenLimiterOptions(), h.Clock)
	if err != nil {
		return programHandlers{}, err
	}
	byBadToken, err := httpx.NewLimiter(httpx.APIBadTokenLimiterOptions(), h.Clock)
	if err != nil {
		return programHandlers{}, err
	}
	byAddress, err := httpx.NewLimiter(httpx.AppEndpointLimiterOptions(), h.Clock)
	if err != nil {
		return programHandlers{}, err
	}
	apiHandler, err := api.New(api.Deps{
		Posts: uc.posts, Blogs: uc.blogs, Tokens: uc.tokens, Settings: uc.settings, Base: cfg.Server.BaseURL,
		Mode: cfg.Site.Mode, ByToken: byToken, ByAddress: byBadToken, ClientIP: clientIP, Log: log, Missing: missing,
	})
	if err != nil {
		return programHandlers{}, err
	}
	apps, err := indieweb.New(indieweb.Deps{
		Tags: uc.core.Tags, Apps: uc.apps, Posts: uc.posts, Tokens: uc.tokens, Base: cfg.Server.BaseURL,
		Mode: cfg.Site.Mode, ByToken: byToken, ByBadToken: byBadToken, ByAddress: byAddress,
		ClientIP: clientIP, Log: log, Missing: missing,
	})
	if err != nil {
		return programHandlers{}, err
	}
	embeds, err := embed.New(embed.Deps{
		Reading: uc.reading, Mode: cfg.Site.Mode, Base: cfg.Server.BaseURL, Single: uc.blogs.Single, Log: log,
		Style: func() (embed.Style, bool) {
			tag, ok := assets.CardTag()
			sri, has := tag.Integrity()
			return embed.Style{URL: tag.URL(), Integrity: sri}, ok && has
		},
	})
	if err != nil {
		return programHandlers{}, err
	}
	return programHandlers{api: apiHandler, apps: apps, embeds: embeds}, nil
}

// gopherOrigin returns where g has Pisati serve Gopher, as its items and
// gopher:// addresses name it: the public host and port, and the contact
// address; the zero Origin while Gopher is off.
func gopherOrigin(g config.Gopher) gophersite.Origin {
	if !g.On() {
		return gophersite.Origin{}
	}
	return gophersite.Origin{Host: g.Host.String(), Port: g.Port, Contact: g.Contact.String()}
}

// accountLimiters returns the site's own limiters, each made with its
// presets, reading the time from clock: the sign-in's of its 5 minutes'
// and its day's; the reset form's; the invites form's, of the new-account limiter's values,
// its own; the previews', the share links', the pad's saves', the
// tries at a password blog's password and the searches'; and the
// federation's: the inboxes', by address and by the signing server's
// host, the documents', WebFinger's and NodeInfo's, and the follows';
// and the imports', by account.
func accountLimiters(clock func() time.Time) (web.Limiters, error) {
	var ls web.Limiters
	var err error
	if ls.SignIn, err = httpx.NewLimiterOf(clock, httpx.SignInLimiterOptions(), httpx.SignInDailyLimiterOptions()); err != nil {
		return web.Limiters{}, err
	}
	for _, l := range []struct {
		to   **httpx.Limiter
		opts httpx.LimiterOptions
	}{
		{&ls.NewAccount, httpx.NewAccountLimiterOptions()},
		{&ls.Setup, httpx.SetupLimiterOptions()},
		{&ls.Reset, httpx.ResetLimiterOptions()},
		// Of the new-account limiter's values, but a limiter of its own, so
		// that making invites and signing up count apart.
		{&ls.Invites, httpx.NewAccountLimiterOptions()},
		{&ls.Preview, httpx.PreviewLimiterOptions()},
		{&ls.Share, httpx.ShareLimiterOptions()},
		{&ls.Autosave, httpx.AutosaveLimiterOptions()},
		{&ls.Unlock, httpx.UnlockLimiterOptions()},
		{&ls.Search, httpx.SearchLimiterOptions()},
		{&ls.Inbox, httpx.InboxLimiterOptions()},
		{&ls.InboxHost, httpx.InboxHostLimiterOptions()},
		{&ls.Documents, httpx.DocumentLimiterOptions()},
		{&ls.WebFinger, httpx.WebFingerLimiterOptions()},
		{&ls.Follow, httpx.FollowLimiterOptions()},
		{&ls.Subscribe, httpx.SubscribeLimiterOptions()},
		{&ls.Import, httpx.ImportLimiterOptions()},
		{&ls.EditorOpen, httpx.EditorOpenLimiterOptions()},
		{&ls.EditorDraw, httpx.EditorDrawLimiterOptions()},
	} {
		if *l.to, err = httpx.NewLimiter(l.opts, clock); err != nil {
			return web.Limiters{}, err
		}
	}
	return ls, nil
}

// internalHandler returns the internal listener's handler: /healthz,
// /metrics and, when pprof is on, the profiler, on a mux of their own,
// which answers everything else 404 with no body.
func internalHandler(db *store.Store, tel telemetry.Providers, pprof config.Switch, clock func() time.Time, log *slog.Logger) http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /healthz", healthz(db, log))
	mux.Handle("GET /metrics", tel.Metrics())
	telemetry.Pprof(mux, pprof)
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	})
	// The health probe asks every few seconds, and a scraper about as
	// often: their records are at debug level, so that the log at info
	// level shows the rest.
	// No path of the internal listener holds a secret: the zero PathMask
	// masks none.
	return httpx.Chain(mux, httpx.RequestID(), httpx.Recover(log, httpx.PathMask{}),
		httpx.AccessLog(log, clock, httpx.PathMask{}, "/healthz", "/metrics"))
}

// healthz answers 200 ok while Pisati reads its database from disk within
// checkWithin (store.Check), and otherwise 503 unavailable, logging why:
// the reason goes to the log alone, never into the answer.
func healthz(db *store.Store, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		status, body := http.StatusOK, "ok"
		if err := db.Check(ctx, checkWithin); err != nil {
			if r.Context().Err() == nil {
				log.ErrorContext(ctx, "health check: the database did not answer", "error", err)
			}
			status, body = http.StatusServiceUnavailable, "unavailable"
		}
		w.WriteHeader(status)
		io.WriteString(w, body) //nolint:errcheck // the status is sent, and a failed write means the client has gone: no one is left to answer
	})
}

// serve runs the listeners, the jobs and the sweeps under one group,
// until ctx ends or one of them fails. Then each stops taking work, and
// they finish what they have together, within one deadline set as the
// stop begins: drain from h.Clock's time. The servers' Shutdown and the
// jobs Client's own drain both run to it, and a server still busy at the
// deadline is closed, cutting its connections. Then telemetry sends what
// it holds, within what is left of the deadline.
//
// It records the servers in l, and the end of the group's work, for a halt
// to close: the halt does not wait for the jobs, whose tries still running
// River gives back after a later start, once they are older than
// jobs.Options.RescueAfter.
//
// It returns nil once stopped, even when the deadline cut work off, and
// every error of a listener that failed, joined.
func (r *running) serve(ctx context.Context, h Host, l *life) error {
	// Ended by a halt too, so that the jobs and the sweeps stop taking work
	// then, even had no signal ended ctx first.
	serving, stopServing := context.WithCancel(ctx)
	defer stopServing()
	l.opened(r.public.Close)
	l.opened(r.internal.Close)
	if r.gopher != nil {
		l.opened(func() error {
			// An ended context: Shutdown cuts every exchange at once.
			now, cancel := context.WithCancel(context.WithoutCancel(ctx))
			cancel()
			return without(r.gopher.Shutdown(now), context.Canceled)
		})
	}
	l.opened(func() error {
		stopServing()
		return nil
	})
	g, gctx := newGroup(serving)
	stopAt := sync.OnceValue(func() time.Time {
		l.stopping(ctx)
		return h.Clock().Add(drain)
	})
	started := []any{"public", r.publicLn.Addr().String(), "internal", r.internalLn.Addr().String()}
	if r.gopher != nil {
		started = append(started, "gopher", r.gopherLn.Addr().String())
	}
	r.log.InfoContext(ctx, "serving started", append(started, "version", version)...)
	for _, l := range []struct {
		srv     *http.Server
		ln      net.Listener
		setting string
	}{
		{r.public, r.publicLn, publicSetting},
		{r.internal, r.internalLn, internalSetting},
	} {
		g.Go(func() error {
			return serveOn(l.srv, l.ln, l.setting)
		})
		g.Go(func() error {
			<-gctx.Done()
			deadline, cancel := context.WithDeadline(context.WithoutCancel(ctx), stopAt())
			defer cancel()
			return shutdown(deadline, l.srv, l.setting, r.log)
		})
	}
	if r.gopher != nil {
		g.Go(func() error { //nolint:contextcheck // Serve takes no context, as http.Server's does not: shutdownGopher ends it, and each exchange's context starts at its own deadline
			return serveGopher(r.gopher, r.gopherLn)
		})
		g.Go(func() error {
			<-gctx.Done()
			deadline, cancel := context.WithDeadline(context.WithoutCancel(ctx), stopAt())
			defer cancel()
			return shutdownGopher(deadline, r.gopher, r.log)
		})
	}
	g.Go(func() error { return r.jobs.Run(gctx) })
	g.Go(func() error { return app.SweepEvery(gctx, r.log, sweepEvery, r.sweeps...) })

	err := g.Wait()
	deadline, cancel := context.WithDeadline(context.WithoutCancel(ctx), stopAt())
	defer cancel()
	// No request is left to start a draw: wait for those still running,
	// so none is cut off as the database closes.
	if rerr := r.reading.Close(deadline); rerr != nil {
		r.log.WarnContext(deadline, "the posts still being drawn for readers did not finish before Pisati stopped",
			"error", rerr)
	} else {
		r.log.InfoContext(deadline, readersDrawn)
	}
	if !r.telStopping.CompareAndSwap(false, true) {
		return err // a halt stopped it
	}
	if ferr := r.tel.Shutdown(deadline); ferr != nil {
		// Only traces leave Pisati, and only for a collector: without one,
		// nothing waited to be sent.
		if _, ok := r.collector.Get(); ok {
			r.log.WarnContext(deadline, "telemetry's traces and metrics not both shut down, so traces still held may not "+
				"have reached the collector that telemetry.otlp_endpoint names", "error", ferr)
		} else {
			r.log.WarnContext(deadline, "telemetry's metrics did not shut down", "error", ferr)
		}
	}
	return err
}

// serveOn serves srv on ln until srv is shut down, and returns why it
// stopped otherwise: ln, the address setting gives, failed.
func serveOn(srv *http.Server, ln net.Listener, setting string) error {
	err := srv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return explain.New(err, "Pisati stopped serving on %s, the address that %s sets, because accepting connections there failed: %s",
		ln.Addr(), setting, reason(err))
}

// shutdown shuts srv down within ctx's deadline, and closes the
// connections still open when it passes, which is no failure.
func shutdown(ctx context.Context, srv *http.Server, setting string, log *slog.Logger) error {
	err := srv.Shutdown(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	log.WarnContext(ctx, "connections still open at the stop deadline were closed", "listener", setting, "waited", drain.String())
	return srv.Close()
}

// oidcUseCases are the use cases a sign-in with the OIDC provider reads
// and writes.
type oidcUseCases struct {
	store    *store.Store
	accounts *app.Accounts
	flows    *app.Flows
	sessions *app.Sessions
	log      *app.SecurityLog
	signIn   *app.SignIn
	passkeys *app.Passkeys
}

// signInWays returns how cfg lets an account sign in: with a password
// unless auth.password_sign_in turns it off, and with the OIDC provider
// at the issuer oidc.issuer names, if any. serve and the account commands
// each build it once and give it to every use case that reads an
// account, so that each judges an account's links to providers alike.
func signInWays(cfg config.Config) app.SignInWays {
	return app.SignInWays{Passwords: cfg.Auth.PasswordSignIn, Provider: cfg.OIDC.Issuer}
}

// providerName returns the name the site's OIDC provider goes by, as cfg
// sets it, which the security log's events of the provider record; ""
// when cfg names no provider.
func providerName(cfg config.Config) string {
	if _, set := cfg.OIDC.Issuer.Get(); !set {
		return ""
	}
	return cfg.OIDC.Name
}

// newProvider returns the OIDC provider's use case, with secret, its
// client secret; or the zero OIDC when cfg names no provider, which
// offers none, as web.Deps.OIDC takes it: then nothing is made
// that could reach the network, so that the default settings open no
// connection out. With one, every request to it goes through outbound's
// guarded client, with the issuer's host and port alone exempt from its
// address check, and the client's idle connections are closed as serve
// stops. It logs one line that says the provider is offered.
func newProvider(ctx context.Context, cfg config.Config, secret config.Secret, uc oidcUseCases, h Host, log *slog.Logger,
	l *life,
) (*app.OIDC, error) {
	issuer, set := cfg.OIDC.Issuer.Get()
	if !set {
		return new(app.OIDC), nil
	}
	exempt, err := outbound.NewExemptHost(&issuer)
	if err != nil {
		return nil, err
	}
	opts := outbound.DefaultOptions()
	opts.Exempt = exempt
	client, err := outbound.New(opts)
	if err != nil {
		return nil, err
	}
	l.opened(func() error {
		client.CloseIdleConnections()
		return nil
	})
	provider, err := app.NewOIDC(ctx, app.OIDCDeps{
		Config: cfg.OIDC, Secret: secret, Base: cfg.Server.BaseURL, Client: client.HTTPClient(), Store: uc.store,
		Accounts: uc.accounts, Flows: uc.flows, Sessions: uc.sessions, Log: uc.log, SignIn: uc.signIn,
		Passkeys: uc.passkeys, Logger: log,
		Clock: h.Clock, Rand: h.Rand, Mode: cfg.Site.Mode,
	})
	if err != nil {
		return nil, err
	}
	log.InfoContext(ctx, "sign-in with an OIDC provider offered", "name", cfg.OIDC.Name,
		"setting", "oidc.issuer (PISATI_OIDC_ISSUER)", "exempt", "the provider's host and port, "+exempt.String()+
			", may be at a private address; every other address stays refused")
	return provider, nil
}

// newDeliveryWorkers returns what registers the workers that fan out and
// deliver activities: the fan-out, which builds each activity's body with
// the documents of fed and reading, and the delivery, which sends through
// a client of its own, made from app.DeliveryOptions; and, with a
// renderer, the lookup of a post's mentions, which fetches with fetcher,
// the process's one, and draws the post again with renderer. A nil
// renderer leaves the lookup out, for a command that changes no post.
func newDeliveryWorkers(db *store.Store, fed *app.Federation, reading *app.Reading, renderer *app.Renderer,
	fetcher *app.Fetcher, cfg config.Config, h Host, log *slog.Logger,
) (func(*river.Workers) error, error) {
	docs, err := app.NewFedDocs(app.FedDocsDeps{
		Store: db, Federation: fed, Reading: reading, Base: cfg.Server.BaseURL, Mode: cfg.Site.Mode, Clock: h.Clock,
		Version: version, ReadTheRest: msg.FeedReadTheRest(msg.English),
	})
	if err != nil {
		return nil, err
	}
	client, err := outbound.New(app.DeliveryOptions())
	if err != nil {
		return nil, explain.Wrap(err, "Pisati cannot make the client that delivers activities, which is a bug in Pisati")
	}
	fan, err := app.NewFederateWorker(app.FederateDeps{Store: db, Docs: docs, Jobs: jobs.Running{}, Clock: h.Clock, Log: log})
	if err != nil {
		return nil, err
	}
	deliver, err := app.NewDeliverWorker(app.DeliverDeps{Store: db, Federation: fed, Client: client, Clock: h.Clock, Log: log})
	if err != nil {
		return nil, err
	}
	announce, err := app.NewAnnounceWorker(app.AnnounceDeps{Store: db, Jobs: jobs.Running{}, Mode: cfg.Site.Mode, Log: log})
	if err != nil {
		return nil, err
	}
	var resolve *app.ResolveMentionsWorker
	if renderer != nil {
		if resolve, err = newResolveWorker(db, fetcher, renderer, cfg, h); err != nil {
			return nil, err
		}
	}
	return func(workers *river.Workers) error {
		errs := []error{
			river.AddWorkerSafely(workers, fan), river.AddWorkerSafely(workers, deliver),
			river.AddWorkerSafely(workers, announce),
		}
		if resolve != nil {
			errs = append(errs, river.AddWorkerSafely(workers, resolve))
		}
		if err := errors.Join(errs...); err != nil {
			return explain.Wrap(err, "Pisati cannot register the workers that deliver activities, which is a bug in Pisati")
		}
		return nil
	}, nil
}

// newFetcher returns the process's one Fetcher, which fetches through
// clients made from app.DocumentOptions and app.WebFingerOptions, as fed's
// settings and lists allow.
func newFetcher(db *store.Store, fed *app.Federation, h Host) (*app.Fetcher, error) {
	docs, err := outbound.New(app.DocumentOptions())
	if err != nil {
		return nil, explain.Wrap(err, "Pisati cannot make the client that fetches documents, which is a bug in Pisati")
	}
	finger, err := outbound.New(app.WebFingerOptions())
	if err != nil {
		return nil, explain.Wrap(err, "Pisati cannot make the client that looks accounts up, which is a bug in Pisati")
	}
	return app.NewFetcher(app.FetcherDeps{Docs: docs, WebFinger: finger, Store: db, Federation: fed, Clock: h.Clock})
}

// newResolveWorker returns the worker that looks up a post's mentions,
// fetching with fetcher, and drawing the post again with renderer.
func newResolveWorker(db *store.Store, fetcher *app.Fetcher, renderer *app.Renderer, cfg config.Config, h Host,
) (*app.ResolveMentionsWorker, error) {
	return app.NewResolveMentionsWorker(app.ResolveMentionsDeps{
		Store: db, Fetcher: fetcher, Renderer: renderer, Base: cfg.Server.BaseURL, Jobs: jobs.Running{}, Clock: h.Clock,
	})
}
