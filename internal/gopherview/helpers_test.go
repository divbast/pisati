// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package gopherview_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/riverqueue/river"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/gophersite"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/gopher"
	"github.com/pisati-platform/pisati/internal/gopherview"
	"github.com/pisati-platform/pisati/internal/maths"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/throttle"
)

// The world's fixed facts: the site's web address, where its Gopher items
// are fetched from, and the time its clock holds.
const (
	webBase = "https://blog.example"
	host    = "gopher.example"
	port    = 7070
	contact = "ops@blog.example"
)

// worldNow is the time every world's clock holds.
var worldNow = time.Date(2026, time.December, 16, 12, 0, 0, 0, time.UTC)

// testEngine is the maths engine the worlds' renderers draw with, made
// once: compiling Temml is the slow part, and the engine holds nothing of
// a site.
var testEngine = sync.OnceValues(func() (*maths.Engine, error) {
	o := maths.DefaultOptions(2)
	o.CallTimeout, o.Budget = 30*time.Second, time.Minute
	return maths.NewEngine(o)
})

// world is a site with the web's use cases, and the Gopher handler over
// them, on a database of its own.
type world struct {
	t        *testing.T
	mode     site.Mode
	store    *store.Store
	sessions *app.Sessions
	accounts *app.Accounts
	settings *app.Settings
	blogs    *app.Blogs
	posts    *app.Posts
	unlocks  *app.Unlocks
	reading  *app.Reading
	search   *app.Search
	lists    *app.GopherLists
	h        *gopherview.Handler
	logs     *logBuffer
	// faults is the handler's own log.
	faults *logBuffer
	busy   atomic.Int64
}

// worldOptions change a world from its defaults: multi mode, and two
// searches at once.
type worldOptions struct {
	mode        site.Mode
	maxSearches int
}

func newWorld(t *testing.T) *world {
	t.Helper()
	return newWorldWith(t, worldOptions{})
}

func newWorldWith(t *testing.T, o worldOptions) *world {
	t.Helper()
	if o.maxSearches == 0 {
		o.maxSearches = 2
	}
	s, _ := templateDB.Store(t)
	w := &world{t: t, mode: o.mode, store: s, logs: &logBuffer{}, faults: &logBuffer{}}
	log := slog.New(slog.NewJSONHandler(w.logs, nil))
	clock := func() time.Time { return worldNow }
	base, err := config.ParseBaseURL(webBase)
	if err != nil {
		t.Fatal(err)
	}
	ways := app.SignInWays{}
	must := func(what string, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	w.sessions, err = app.NewSessions(s, clock, rand.Reader, base, ways, log)
	must("NewSessions", err)
	keys := newKeyring(t, s)
	logKey := newLogKey(t)
	securityLog, err := app.NewSecurityLog(app.SecurityLogDeps{Store: s, Key: logKey, Clock: clock, Rand: rand.Reader, Logger: log})
	must("NewSecurityLog", err)
	core, err := render.New(render.Config{MathsParser: maths.NewParser(), Clock: time.Now})
	must("render.New", err)
	w.accounts, err = app.NewAccounts(app.AccountsDeps{
		Store: s, Sessions: w.sessions, Log: securityLog, Clock: clock, Rand: rand.Reader, Logger: log, Ways: ways,
		Jobs: queuedJobs{}, Core: core, Keyring: keys, Mode: o.mode,
	})
	must("NewAccounts", err)
	w.settings, err = app.NewSettings(s, clock, log, o.mode, base)
	must("NewSettings", err)
	engine, err := testEngine()
	must("NewEngine", err)
	renderer, err := app.NewRenderer(app.RendererDeps{Store: s, Core: core, Engine: engine, Log: log, Clock: time.Now, Mode: o.mode})
	must("NewRenderer", err)
	verifier := newCheapVerifier(t)
	w.blogs, err = app.NewBlogs(app.BlogsDeps{
		Store: s, Renderer: renderer, Hasher: verifier, Jobs: queuedJobs{}, Zones: time.LoadLocation, Clock: clock,
		Rand: rand.Reader, Log: log, Mode: o.mode,
	})
	must("NewBlogs", err)
	shares, err := app.NewShares(app.SharesDeps{Store: s, Log: securityLog, Clock: clock, Rand: rand.Reader})
	must("NewShares", err)
	w.posts, err = app.NewPosts(app.PostsDeps{
		Store: s, Renderer: renderer, Blogs: w.blogs, Shares: shares, Jobs: queuedJobs{}, Clock: clock, Rand: rand.Reader,
		Base: base,
	})
	must("NewPosts", err)
	table, err := throttle.NewTable(app.UnlockTableSize)
	must("NewTable", err)
	w.unlocks, err = app.NewUnlocks(app.UnlockDeps{
		Store: s, Hasher: verifier, Clock: clock, Rand: rand.Reader, Table: table, Policy: app.UnlockPolicy(),
		Logger: slog.New(slog.DiscardHandler),
	})
	must("NewUnlocks", err)
	fed, err := app.NewFederation(app.FederationDeps{
		Store: s, Keyring: keys, Clock: clock, Rand: rand.Reader, Log: log, Base: base,
	})
	must("NewFederation", err)
	w.reading, err = app.NewReading(app.ReadingDeps{
		Store: s, Renderer: renderer, Unlocks: w.unlocks, Zones: time.LoadLocation, Started: worldNow.Add(-time.Hour),
		Federation: fed,
	})
	must("NewReading", err)
	t.Cleanup(func() {
		if err := w.reading.Close(context.WithoutCancel(t.Context())); err != nil {
			t.Errorf("Reading.Close: %v", err)
		}
	})
	w.search, err = app.NewSearch(app.SearchDeps{Reading: w.reading, Mode: o.mode})
	must("NewSearch", err)
	w.lists, err = app.NewGopherLists(app.GopherListsDeps{Reading: w.reading})
	must("NewGopherLists", err)
	w.h, err = gopherview.New(w.deps(o.maxSearches))
	must("gopherview.New", err)
	return w
}

// deps returns the Deps the world's handler is made from, with max
// searches at once.
func (w *world) deps(maxSearches int) gopherview.Deps {
	u, err := url.Parse(webBase)
	if err != nil {
		w.t.Fatal(err)
	}
	return gopherview.Deps{
		Reading: w.reading, Search: w.search, Lists: w.lists, Blogs: w.blogs, Settings: w.settings,
		Origin: gophersite.Origin{Host: host, Port: port, Contact: contact}, Base: u, Mode: w.mode,
		MaxSearches: maxSearches, Busy: func() { w.busy.Add(1) },
		Log: slog.New(slog.NewJSONHandler(w.faults, nil)),
	}
}

// ask sends the request line to the world's handler, as the server
// would, and returns the answer as written.
func (w *world) ask(line string) []byte {
	w.t.Helper()
	return askOf(w.t, w.h, line)
}

// askOf sends the request line to h, as the server would, and returns
// the answer as written.
func askOf(t *testing.T, h *gopherview.Handler, line string) []byte {
	t.Helper()
	r, err := gopher.ParseRequest(line)
	if err != nil {
		t.Fatalf("ParseRequest(%q): %v", line, err)
	}
	b, err := gopher.Encode(h.ServeGopher(t.Context(), r), r.Ask)
	if err != nil {
		t.Fatalf("Encode of the answer to %q: %v", line, err)
	}
	return b
}

// writer is an account the tests write as: its account, its session's
// cookie value, and its first blog.
type writer struct {
	acct  account.Account
	value string
	blog  blog.Blog
}

// writer makes the active account name, a user signed in with a passkey,
// and its first blog, named after it, public, titled title, in English,
// in UTC, as a blog in format. In single mode the account is the site's
// owner, whose blog the site serves.
func (w *world) writer(name, title, format string) writer {
	w.t.Helper()
	u, err := account.ParseUsername(name)
	if err != nil {
		w.t.Fatal(err)
	}
	role := account.RoleUser
	if w.mode == site.ModeSingle {
		role = account.RoleOwner
	}
	a, err := w.accounts.Create(w.t.Context(), app.ActorOperatorCLI, app.NewAccount{
		Username: u, Role: role, State: account.StateActive, Origin: app.OriginCLI,
	})
	if err != nil {
		w.t.Fatalf("Create(%s): %v", name, err)
	}
	c, err := w.sessions.Renew(w.t.Context(), a.ID, auth.MethodPasskey, auth.Agent{Browser: auth.BrowserFirefox, System: auth.SystemMacOS})
	if err != nil {
		w.t.Fatalf("Renew: %v", err)
	}
	wr := writer{acct: a, value: c.Value}
	if wr.blog, err = w.blogs.Make(w.t.Context(), w.session(wr), name); err != nil {
		w.t.Fatalf("Make(%s): %v", name, err)
	}
	w.settle(wr, wr.blog, func(f *app.SettingsForm) { f.Title, f.Format = title, format })
	return wr
}

// session returns wr's live session.
func (w *world) session(wr writer) app.Session {
	w.t.Helper()
	tok, ok := auth.ParseToken(wr.value)
	if !ok {
		w.t.Fatal("the session cookie holds no token")
	}
	s, live, err := w.sessions.Load(w.t.Context(), tok)
	if err != nil || !live {
		w.t.Fatalf("Load: %t, %v", live, err)
	}
	return s
}

// settle saves b's settings, wr's blog: a public blog in English, in
// UTC, as change leaves them.
func (w *world) settle(wr writer, b blog.Blog, change func(*app.SettingsForm)) {
	w.t.Helper()
	f := app.SettingsForm{
		Title: "Notes", Visibility: "public", Format: "blog", Lang: "en", Dir: "auto", Zone: "UTC",
		Maths: render.MathsOff, Accent: "250", Width: "medium", Scheme: "system", Feed: "full",
	}
	change(&f)
	if err := w.blogs.SaveSettings(w.t.Context(), w.session(wr), b.PublicID, f); err != nil {
		w.t.Fatalf("SaveSettings: %v", err)
	}
}

// publish publishes e in wr's first blog, in English unless e says
// otherwise, and returns its ID.
func (w *world) publish(wr writer, e app.Edit) account.PublicID {
	w.t.Helper()
	return w.publishIn(wr, wr.blog, e)
}

// publishIn publishes e in b, a blog of wr's.
func (w *world) publishIn(wr writer, b blog.Blog, e app.Edit) account.PublicID {
	w.t.Helper()
	if e.Lang == "" {
		e.Lang = "en"
	}
	var key app.CreateKey
	if _, err := rand.Read(key[:]); err != nil {
		w.t.Fatal(err)
	}
	made, err := w.posts.Create(w.t.Context(), w.session(wr), b.PublicID, key, e, app.HowPublish)
	id, res := made.ID, made.Result
	if err != nil {
		w.t.Fatalf("Create: %v", err)
	}
	if _, ok := res.(*app.Saved); !ok {
		w.t.Fatalf("Create = %#v, want *app.Saved", res)
	}
	return id
}

// save saves e over version 1 of the post id, wr's, as h.
func (w *world) save(wr writer, id account.PublicID, e app.Edit, h app.How) {
	w.t.Helper()
	if e.Lang == "" {
		e.Lang = "en"
	}
	res, err := w.posts.Save(w.t.Context(), w.session(wr), id, 1, e, h)
	if err != nil {
		w.t.Fatalf("Save: %v", err)
	}
	if _, ok := res.(*app.Saved); !ok {
		w.t.Fatalf("Save = %#v, want *app.Saved", res)
	}
}

// dated is a post titled title, with the text text, dated day, as
// 2026-12-14, at nine in the morning.
func dated(title, text, day string) app.Edit {
	return app.Edit{Title: title, Text: text, Date: formDate(day + "T09:00")}
}

// changeSite changes the site's own settings as change does.
func (w *world) changeSite(change func(*site.Settings)) {
	w.t.Helper()
	if _, err := w.settings.ChangeSite(w.t.Context(), w.mode, func(s *site.Settings) error {
		change(s)
		return nil
	}); err != nil {
		w.t.Fatalf("ChangeSite: %v", err)
	}
}

// readerOn turns the site's reader on.
func (w *world) readerOn() { w.changeSite(func(s *site.Settings) { s.Reader = site.On }) }

// perAccount lets each account have n blogs.
func (w *world) perAccount(n string) {
	w.t.Helper()
	if _, err := w.settings.ChangeBlogs(w.t.Context(), func(s *blog.SiteSettings) error {
		var err error
		s.PerAccount, err = blog.ParsePerAccount(n)
		return err
	}); err != nil {
		w.t.Fatalf("ChangeBlogs: %v", err)
	}
}

// exec runs a statement on the world's database.
func (w *world) exec(query string, args ...any) sql.Result {
	w.t.Helper()
	res, err := w.store.DB().ExecContext(w.t.Context(), query, args...)
	if err != nil {
		w.t.Fatalf("exec: %v", err)
	}
	return res
}

// newKeyring returns the keyring of s, opened with a main key of its own.
func newKeyring(t *testing.T, s *store.Store) *crypto.Keyring {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "main.key")
	if err := os.WriteFile(path, append(base64.StdEncoding.AppendEncode(nil, key), '\n'), 0o400); err != nil {
		t.Fatal(err)
	}
	m, err := crypto.LoadMainKey(t.Context(), config.FromFile{Path: path}, nil, nil, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("LoadMainKey: %v", err)
	}
	k, err := crypto.OpenKeyring(t.Context(), s, m, app.SealedFields()...)
	if err != nil {
		t.Fatalf("OpenKeyring: %v", err)
	}
	return k
}

// newLogKey returns a key of its own to chain a security log under.
func newLogKey(t *testing.T) auth.LogKey {
	t.Helper()
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	k, err := auth.NewLogKey(b)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// cheapParams are the least argon2id params ParseHash takes, so that a
// password blog's password is checked in microseconds.
var cheapParams = auth.Params{Memory: 8, Time: 1, Threads: 1}

// cheapVerifier hashes and checks passwords with cheapParams.
type cheapVerifier struct {
	pepper auth.Pepper
}

func newCheapVerifier(t *testing.T) cheapVerifier {
	t.Helper()
	p, err := auth.NewPepper(1, [32]byte([]byte("the gopher tests' pepper, 32 b!!")))
	if err != nil {
		t.Fatalf("NewPepper: %v", err)
	}
	return cheapVerifier{pepper: p}
}

func (v cheapVerifier) Verify(_ context.Context, p auth.Password, h auth.Hash) (auth.Verdict, error) {
	if _, ok := auth.Verify(p, v.pepper, h).(auth.Match); ok {
		return auth.Match{}, nil
	}
	return auth.Mismatch{}, nil
}

func (v cheapVerifier) Hash(_ context.Context, p auth.Password) (auth.Hash, error) {
	var salt auth.Salt
	if _, err := rand.Read(salt[:]); err != nil {
		return auth.Hash{}, err
	}
	return auth.HashPassword(p, v.pepper, salt, cheapParams)
}

// queuedJobs is a Jobs that queues nothing.
type queuedJobs struct{}

func (queuedJobs) InsertTx(context.Context, *sql.Tx, river.JobArgs) (bool, error) { return true, nil }

func (queuedJobs) InsertTxAt(context.Context, *sql.Tx, river.JobArgs, time.Time) (bool, error) {
	return true, nil
}

// logBuffer is a log the handler writes to, safe for concurrent use.
type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// selector is the line asking for selector with ask after a tab, or the
// selector alone for a plain request ("").
func selector(sel, ask string) string {
	if ask == "" {
		return sel
	}
	return sel + "\t" + ask
}

// formDate returns the date app.FormDate reads from s, and panics on one
// it refuses: a test's own date is always one it reads.
func formDate(s string) post.DateGiven {
	d, err := app.FormDate(s)
	if err != nil {
		panic(err)
	}
	return d
}
