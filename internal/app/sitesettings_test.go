// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// siteChangedAt returns when the site's own settings last changed, as the
// database holds it.
func siteChangedAt(ctx context.Context, t *testing.T, w *signupWorld) int64 {
	t.Helper()
	var at int64
	if err := w.s.DB().QueryRowContext(ctx, `SELECT changed_at FROM site_settings WHERE id = 1`).Scan(&at); err != nil {
		t.Fatal(err)
	}
	return at
}

// siteNow returns the site's own settings, failing the test on an error.
func siteNow(ctx context.Context, t *testing.T, w *signupWorld) site.Settings {
	t.Helper()
	got, err := w.settings.Site(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// setSwitches turns the reader, Chorus and members-only reading to r, c
// and mo in mode m, failing the test on an error.
func setSwitches(t *testing.T, w *signupWorld, m site.Mode, r, c, mo site.Switch) {
	t.Helper()
	if _, err := w.settings.ChangeSite(t.Context(), m, func(s *site.Settings) error {
		s.Reader, s.Chorus, s.MembersOnly = r, c, mo
		return nil
	}); err != nil {
		t.Fatalf("ChangeSite(%v, reader %v, chorus %v): %v", m, r, c, err)
	}
}

// TestChangeSiteRunsTheCheck: ChangeSite saves what change leaves when
// it keeps the rules of the mode, and refuses, changing nothing, what
// breaks one the settings did not break before: Chorus without the
// reader, the reader off under Chorus, and in single mode either turned
// on. Settings a multi site left breaking the single rules can still be
// turned off, one at a time.
func TestChangeSiteRunsTheCheck(t *testing.T) {
	t.Parallel()
	w := newSignupWorld(t)
	ctx := t.Context()
	got, err := w.settings.Site(ctx)
	if err != nil || got != site.DefaultSettings() {
		t.Fatalf("Site on a new site = %+v, %v; want the defaults", got, err)
	}
	name, err := site.ParseName("Our notes")
	if err != nil {
		t.Fatal(err)
	}
	desc, err := site.ParseDescription("Things we write")
	if err != nil {
		t.Fatal(err)
	}
	saved, err := w.settings.ChangeSite(ctx, site.ModeMulti, func(s *site.Settings) error {
		s.Name, s.Description, s.MembersOnly = name, desc, site.On
		return nil
	})
	want := site.DefaultSettings()
	want.Name, want.Description, want.MembersOnly = name, desc, site.On
	if err != nil || saved != want {
		t.Fatalf("ChangeSite = %+v, %v; want %+v", saved, err, want)
	}
	if got, err := w.settings.Site(ctx); err != nil || got != want {
		t.Fatalf("Site = %+v, %v; want %+v", got, err, want)
	}

	refused := func(what string, m site.Mode, sentinel error, change func(*site.Settings)) {
		t.Helper()
		before := siteNow(ctx, t, w)
		at := siteChangedAt(ctx, t, w)
		w.clock.set(w.now().Add(time.Minute))
		_, err = w.settings.ChangeSite(ctx, m, func(s *site.Settings) error {
			change(s)
			return nil
		})
		if !errors.Is(err, sentinel) {
			t.Errorf("%s: %v, want %v", what, err, sentinel)
		}
		if after := siteNow(ctx, t, w); after != before || siteChangedAt(ctx, t, w) != at {
			t.Errorf("%s changed the settings from %+v to %+v", what, before, after)
		}
	}
	refused("Chorus on with the reader off", site.ModeMulti, site.ErrChorusNeedsReader,
		func(s *site.Settings) { s.Chorus = site.On })
	refused("the reader on in single mode", site.ModeSingle, site.ErrSingleHasNoReader,
		func(s *site.Settings) { s.Reader = site.On })
	refused("Chorus on in single mode", site.ModeSingle, site.ErrSingleHasNoChorus,
		func(s *site.Settings) { s.Chorus = site.On })
	setSwitches(t, w, site.ModeMulti, site.On, site.On, site.Off)
	refused("the reader off under Chorus", site.ModeMulti, site.ErrChorusNeedsReader,
		func(s *site.Settings) { s.Reader = site.Off })
	// The site restarted in single mode with both on: its name still
	// changes, and each switch goes off; Chorus does not come back on
	// while the reader is, and is the one rule said.
	setSwitches(t, w, site.ModeSingle, site.On, site.Off, site.Off)
	if _, err := w.settings.ChangeSite(ctx, site.ModeSingle, func(s *site.Settings) error {
		s.Chorus = site.On
		return nil
	}); !errors.Is(err, site.ErrSingleHasNoChorus) || errors.Is(err, site.ErrSingleHasNoReader) {
		t.Errorf("Chorus on in single mode beside the reader: %v, want ErrSingleHasNoChorus alone", err)
	}
	setSwitches(t, w, site.ModeMulti, site.On, site.On, site.Off)
	refused("the reader off under Chorus in single mode", site.ModeSingle, site.ErrChorusNeedsReader,
		func(s *site.Settings) { s.Reader = site.Off })
	if _, err := w.settings.ChangeSite(ctx, site.ModeSingle, func(s *site.Settings) error {
		s.Name = site.DefaultName()
		return nil
	}); err != nil {
		t.Errorf("a new name in single mode with the reader and Chorus on: %v", err)
	}
	setSwitches(t, w, site.ModeSingle, site.On, site.Off, site.Off)
	setSwitches(t, w, site.ModeSingle, site.Off, site.Off, site.Off)

	cause := errors.New("the change's own refusal")
	before := siteNow(ctx, t, w)
	if _, err := w.settings.ChangeSite(ctx, site.ModeMulti, func(s *site.Settings) error {
		s.MembersOnly = site.Off
		return cause
	}); !errors.Is(err, cause) {
		t.Errorf("a change that fails: %v, want its error", err)
	}
	if after := siteNow(ctx, t, w); after != before {
		t.Errorf("a change that failed saved %+v", after)
	}
}

// TestChangeSiteStampsChangedAt: a saved change records when it was made,
// and never moves the record back.
func TestChangeSiteStampsChangedAt(t *testing.T) {
	t.Parallel()
	w := newSignupWorld(t)
	if at := siteChangedAt(t.Context(), t, w); at != 0 {
		t.Fatalf("a new site's settings changed at %d", at)
	}
	at := w.now().Add(time.Minute).Truncate(time.Millisecond)
	w.clock.set(at)
	setSwitches(t, w, site.ModeMulti, site.On, site.Off, site.Off)
	if got := siteChangedAt(t.Context(), t, w); got != at.UnixMilli() {
		t.Errorf("changed_at = %d, want %d", got, at.UnixMilli())
	}
	// A change saved by a clock behind the last one, as another
	// process's, never moves changed_at back.
	w.clock.set(at.Add(-time.Minute))
	setSwitches(t, w, site.ModeMulti, site.On, site.On, site.Off)
	if got := siteChangedAt(t.Context(), t, w); got != at.UnixMilli() {
		t.Errorf("after a change at an earlier time changed_at = %d, want %d still", got, at.UnixMilli())
	}
	w.mode(t, account.SignupOpen, account.InvitesByAdmins)
	if got := siteChangedAt(t.Context(), t, w); got != at.UnixMilli() {
		t.Errorf("after a sign-up mode set at an earlier time changed_at = %d, want %d still", got, at.UnixMilli())
	}
}

// TestSiteChangedSaysWhenTheSettingsChanged: SiteChanged returns the
// settings Site returns, and when they last changed, in UTC.
func TestSiteChangedSaysWhenTheSettingsChanged(t *testing.T) {
	t.Parallel()
	w := newSignupWorld(t)
	at := w.now().Add(time.Hour).Truncate(time.Millisecond)
	w.clock.set(at)
	setSwitches(t, w, site.ModeMulti, site.On, site.Off, site.Off)
	set, changed, err := w.settings.SiteChanged(t.Context())
	if err != nil {
		t.Fatalf("SiteChanged: %v", err)
	}
	if set != siteNow(t.Context(), t, w) {
		t.Errorf("SiteChanged's settings = %+v, want Site's", set)
	}
	if !changed.Equal(at) || changed.Location() != time.UTC {
		t.Errorf("SiteChanged's time = %v, want %v in UTC", changed, at)
	}
	var none app.Settings
	if _, _, err := none.SiteChanged(t.Context()); err == nil {
		t.Error("the zero Settings' SiteChanged = nil error")
	}
}

// TestCheckStart: in single mode a database of more than one account or
// blog is refused, with the counts; one of each, none, and any count in
// multi mode are not.
func TestCheckStart(t *testing.T) {
	t.Parallel()
	w := newBlogWorld(t)
	ctx := t.Context()
	for _, m := range []site.Mode{site.ModeMulti, site.ModeSingle} {
		if err := app.CheckStart(ctx, w.s, m); err != nil {
			t.Errorf("CheckStart(%v) on an empty site: %v", m, err)
		}
	}
	alice := w.writer(t, "alice", account.RoleOwner)
	if err := app.CheckStart(ctx, w.s, site.ModeSingle); err != nil {
		t.Errorf("CheckStart(single) with one account and its blog: %v", err)
	}
	w.perAccount(t, "2")
	if _, err := w.blogs.Make(ctx, w.sess(t, alice), "second"); err != nil {
		t.Fatal(err)
	}
	wantMany := func(what string, accounts, blogs int) {
		t.Helper()
		err := app.CheckStart(ctx, w.s, site.ModeSingle)
		many, ok := errors.AsType[*app.SingleHoldsManyError](err)
		if !ok || !errors.Is(err, site.ErrSingleHoldsMany) || many.Accounts != accounts || many.Blogs != blogs {
			t.Errorf("CheckStart(single) %s: %v, want %d accounts and %d blogs", what, err, accounts, blogs)
		}
		if err := app.CheckStart(ctx, w.s, site.ModeMulti); err != nil {
			t.Errorf("CheckStart(multi) %s: %v", what, err)
		}
	}
	wantMany("with two blogs", 1, 2)
	w.writer(t, "bob", account.RoleUser)
	wantMany("with two accounts", 2, 3)
}

// TestSingleNamesTheOwnersBlog: Single names the owner's one blog,
// whatever its name, never another account's; it is false before the
// owner exists, and while the owner has no blog.
func TestSingleNamesTheOwnersBlog(t *testing.T) {
	t.Parallel()
	w := newBlogWorld(t)
	ctx := t.Context()
	w.writer(t, "bob", account.RoleAdmin)
	none := func(what string) {
		t.Helper()
		if name, ok, err := w.blogs.Single(ctx); err != nil || ok {
			t.Errorf("Single %s = %q, %t, %v; want none", what, name, ok, err)
		}
	}
	none("with no owner")
	a := w.account(t, "olive", account.RoleOwner, account.StateActive)
	w.password(t, a.ID, alicePhrase)
	w.totp(t, a.ID)
	olive := blogWriter{acct: a, value: renewWith(t, w.sessions, a.ID, auth.MethodPasswordTOTP, firefoxOnMac).Value}
	none("while the owner has no blog")
	if _, err := w.blogs.Make(ctx, w.sess(t, olive), "diary"); err != nil {
		t.Fatal(err)
	}
	if name, ok, err := w.blogs.Single(ctx); err != nil || !ok || name.String() != "diary" {
		t.Errorf("Single with the owner's blog named diary = %q, %t, %v; want diary", name, ok, err)
	}
}

// TestSingleModeMakesOneAccount: in single mode the operator makes the
// first account, the owner, and no other once one exists.
func TestSingleModeMakesOneAccount(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	d := app.AccountsDeps{
		Store: w.store, Sessions: w.sessions, Log: w.log, Clock: w.clock.now, Rand: rand.Reader,
		Logger: slog.New(slog.DiscardHandler), Core: newCore(t), Keyring: w.keys,
	}
	multi, err := app.NewAccounts(d)
	if err != nil {
		t.Fatal(err)
	}
	d.Mode = site.ModeSingle
	single, err := app.NewAccounts(d)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	newAccount := func(name string, r account.Role) app.NewAccount {
		u, err := account.ParseUsername(name)
		if err != nil {
			t.Fatal(err)
		}
		return app.NewAccount{Username: u, Role: r, State: account.StateActive, Origin: app.OriginCLI}
	}
	if _, _, err := single.CreateWithLink(ctx, app.ActorOperatorCLI, newAccount("olive", account.RoleOwner)); err != nil {
		t.Fatalf("the first account in single mode: %v", err)
	}
	_, _, err = single.CreateWithLink(ctx, app.ActorOperatorCLI, newAccount("alice", account.RoleUser))
	if !errors.Is(err, app.ErrSingleHasAccount) {
		t.Errorf("a second account in single mode: %v, want ErrSingleHasAccount", err)
	}
	if n := countRows(t, w.store, `SELECT count(*) FROM users`); n != 1 {
		t.Errorf("single mode holds %d accounts, want 1", n)
	}
	if _, _, err := multi.CreateWithLink(ctx, app.ActorOperatorCLI, newAccount("alice", account.RoleUser)); err != nil {
		t.Errorf("a second account in multi mode: %v", err)
	}
}

// TestSingleModeAllowsOneBlog: in single mode an account has one blog,
// whatever blogs-per-account says.
func TestSingleModeAllowsOneBlog(t *testing.T) {
	t.Parallel()
	w := newBlogWorldIn(t, site.ModeSingle)
	w.perAccount(t, "3")
	olive := w.writer(t, "olive", account.RoleOwner)
	_, err := w.blogs.Make(t.Context(), w.sess(t, olive), "second")
	wantRefused(t, "a second blog in single mode", err, blog.ErrBlogLimit)
}

// TestSingleModeClosesSignUp: in single mode no one signs up, whatever
// the sign-up mode says, not even with an invite a multi site made.
func TestSingleModeClosesSignUp(t *testing.T) {
	t.Parallel()
	w := newSignupWorld(t)
	w.mode(t, account.SignupOpen, account.InvitesByAdmins)
	_, tok, err := w.invites.Make(t.Context(), &app.MakerOperator{}, app.InviteSpec{Expiry: app.Expiry1Day, Uses: 1})
	if err != nil {
		t.Fatal(err)
	}
	d := w.signupDeps()
	d.Mode = site.ModeSingle
	single, err := app.NewSignups(d)
	if err != nil {
		t.Fatal(err)
	}
	_, err = single.Begin(t.Context(), form("sam", "", auth.Token{}))
	wantForbidden(t, "an open sign-up in single mode", err)
	_, err = single.Begin(t.Context(), form("ivy", "", tok))
	wantForbidden(t, "an invite in single mode", err)
	if n := countRows(t, w.s, `SELECT count(*) FROM users`); n != 0 {
		t.Errorf("single mode made %d accounts", n)
	}
	if _, err := w.signups.Begin(t.Context(), form("sam", "", auth.Token{})); err != nil {
		t.Errorf("an open sign-up in multi mode: %v", err)
	}
}

// TestSingleModeRefusesInvites: in single mode no invite is made, by the
// operator or the owner, and the owner's page offers none.
func TestSingleModeRefusesInvites(t *testing.T) {
	t.Parallel()
	w := newBlogWorld(t)
	olive := w.writer(t, "olive", account.RoleOwner)
	d := w.invitesDeps()
	d.Mode = site.ModeSingle
	single, err := app.NewInvites(d)
	if err != nil {
		t.Fatal(err)
	}
	spec := app.InviteSpec{Expiry: app.Expiry1Day, Uses: 1}
	if _, _, err := single.Make(t.Context(), &app.MakerOperator{}, spec); !errors.Is(err, app.ErrSingleMode) {
		t.Errorf("the operator's invite in single mode: %v, want ErrSingleMode", err)
	}
	_, _, err = single.Make(t.Context(), &app.MakerSession{Session: w.sess(t, olive)}, spec)
	if _, forbidden := errors.AsType[*app.ForbiddenError](err); !forbidden || !errors.Is(err, app.ErrSingleMode) {
		t.Errorf("the owner's invite in single mode: %v, want a *app.ForbiddenError that wraps ErrSingleMode", err)
	}
	if may, err := single.MayMake(t.Context(), w.sess(t, olive)); err != nil || may {
		t.Errorf("MayMake for the owner in single mode = %t, %v; want false", may, err)
	}
	if n := countRows(t, w.s, `SELECT count(*) FROM invites`); n != 0 {
		t.Errorf("single mode made %d invites", n)
	}
}

// TestModeChangeMakesRendersStale: the site's mode is part of the
// fingerprint (main's own test holds that), so after a change QueueStale
// queues the job that draws every render again, and the job links a
// single site's tags from its root, and records when the blog it drew
// again changed.
func TestModeChangeMakesRendersStale(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	multi := render.NewFingerprint([]string{"the tests' libraries", "base=multi"})
	single := render.NewFingerprint([]string{"the tests' libraries", "base=single"})
	s, _ := newStore(t)
	kit := addWriter(t, s, "kit", account.RoleUser, render.MathsOff)
	post := addPost(t, s, kit)
	revs := addRevisions(t, s, post, 1, "About #go", int(render.CurrentVersion), account.RoleUser)
	stamp := app.RenderStamp(multi, render.TrustSafe, render.MathsOff, starterHosts(t))
	exec(t, s, `UPDATE revisions SET renderer_fingerprint = ?, render_stamp = ?`, multi.String(), stamp.String())
	exec(t, s, `UPDATE blogs SET renderer_version = ?, renderer_fingerprint = ?, render_stamp = ?`,
		render.CurrentVersion, multi.String(), app.BlogTextsStamp(multi, render.TrustSafe, starterHosts(t)).String())

	exec(t, s, `UPDATE blogs SET changed_at = 0`)
	synctest.Test(t, func(t *testing.T) {
		r, _ := newRendererIn(t, s, single, testEngineOptions(), site.ModeSingle)
		c := newRerenderJobs(t, s, r)
		if err := r.QueueStale(t.Context(), c); err != nil {
			t.Fatal(err)
		}
		if all := storedJobs[app.RerenderArgs](t, s, "rerender"); len(all) != 1 || all[0].args != (app.RerenderArgs{Scope: app.RerenderStale}) {
			t.Fatalf("after the mode changed, jobs %+v, want one stale job", all)
		}
		runJobs(t, c, 5*time.Second)
	})
	if got := revisionRender(t, s, revs[0]); !strings.Contains(got.html, `href="/tag/go"`) {
		t.Errorf("the revision drawn again in single mode is %q, want its tag linked at /tag/go", got.html)
	}
	if n := countRows(t, s, `SELECT count(*) FROM blogs WHERE changed_at = 0`); n != 0 {
		t.Errorf("%d blogs drawn again record no change", n)
	}
}

// TestSingleModeLinksStartAtRoot: in single mode a post's hashtag links to
// the tag's page at the site's root, its blog's home.
func TestSingleModeLinksStartAtRoot(t *testing.T) {
	t.Parallel()
	w := newPostWorldIn(t, site.ModeSingle)
	olive := w.writer(t, "olive", account.RoleOwner)
	id := w.create(t, olive, text("About #go"), app.HowSave)
	revs := w.revisions(t, id)
	if len(revs) != 1 || !strings.Contains(revs[0].html, `href="/tag/go"`) || strings.Contains(revs[0].html, "/olive/") {
		t.Errorf("revisions %+v, want one whose tag links to /tag/go", revs)
	}
}

// blogChangedAt returns when what readers see of the blog id last
// changed.
func blogChangedAt(t *testing.T, w *blogWorld, id account.PublicID) int64 {
	t.Helper()
	var at int64
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT changed_at FROM blogs WHERE public_id = ?`,
		id.String()).Scan(&at); err != nil {
		t.Fatal(err)
	}
	return at
}

// TestFeedSettingSaves: the settings form saves what the blog's feeds
// hold, refuses any other value as a malformed choice, and each save of
// the settings or of the CSS records when the blog changed.
func TestFeedSettingSaves(t *testing.T) {
	t.Parallel()
	w := newBlogWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := alice.blog.PublicID
	if alice.blog.Settings.Feed != blog.FeedFull {
		t.Errorf("a new blog's feeds hold %v, want whole posts", alice.blog.Settings.Feed)
	}
	at := w.now().Add(time.Minute).Truncate(time.Millisecond)
	w.clock.set(at)
	f := validForm()
	f.Feed = "excerpt"
	if err := w.blogs.SaveSettings(t.Context(), w.sess(t, alice), id, f); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	v, err := w.blogs.Get(t.Context(), w.sess(t, alice), id)
	if err != nil || v.Blog.Settings.Feed != blog.FeedExcerpt {
		t.Errorf("after the save the feeds hold %v, %v; want excerpts", v.Blog.Settings.Feed, err)
	}
	if got := blogChangedAt(t, w, id); got != at.UnixMilli() {
		t.Errorf("the settings saved changed_at = %d, want %d", got, at.UnixMilli())
	}
	for _, bad := range []string{"", "Full", "summary"} {
		f.Feed = bad
		err := w.blogs.SaveSettings(t.Context(), w.sess(t, alice), id, f)
		wantInvalids(t, "the feed setting "+bad, err, refusedAs(app.FieldFeed, app.Malformed))
	}
	w.clock.set(at.Add(time.Minute))
	if err := w.blogs.SaveCSS(t.Context(), w.sess(t, alice), id, "p { color: red }"); err != nil {
		t.Fatalf("SaveCSS: %v", err)
	}
	if got := blogChangedAt(t, w, id); got != at.Add(time.Minute).UnixMilli() {
		t.Errorf("the CSS saved changed_at = %d, want %d", got, at.Add(time.Minute).UnixMilli())
	}
}

// TestSiteSwitchSaves: the site's switch for subscriptions is on on a
// new site, is saved by ChangeSite alone, and leaves the other settings
// as they were.
func TestSiteSwitchSaves(t *testing.T) {
	t.Parallel()
	w := newSignupWorld(t)
	ctx := t.Context()
	if got, err := w.settings.Site(ctx); err != nil || got.Subscriptions != site.On {
		t.Fatalf("Site on a new site = %+v, %v; want subscriptions on", got, err)
	}
	saved, err := w.settings.ChangeSite(ctx, site.ModeMulti, func(s *site.Settings) error {
		s.Subscriptions = site.Off
		return nil
	})
	want := site.DefaultSettings()
	want.Subscriptions = site.Off
	if err != nil || saved != want {
		t.Fatalf("ChangeSite = %+v, %v; want %+v", saved, err, want)
	}
	if got, err := w.settings.Site(ctx); err != nil || got != want {
		t.Fatalf("Site = %+v, %v; want %+v", got, err, want)
	}
	if _, err := w.settings.ChangeSite(ctx, site.ModeMulti, func(s *site.Settings) error {
		s.Subscriptions = site.Switch(9)
		return nil
	}); err == nil {
		t.Error("ChangeSite saved a subscriptions switch that is neither on nor off")
	}
	if got, err := w.settings.Site(ctx); err != nil || got != want {
		t.Errorf("Site after a refused change = %+v, %v; want %+v", got, err, want)
	}
}
