// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/riverqueue/river"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// blogWorld is a sign-up world with the blog use cases: its blogs'
// records go to blogLogs, and the jobs they queue to jobs.
type blogWorld struct {
	*signupWorld
	blogs    *app.Blogs
	jobs     *queuedJobs
	blogLogs *logBuffer
	// blogRenderer is the Renderer blogs draws with, which a post world
	// shares rather than compile a second maths engine, and rendererLogs
	// what it logs.
	blogRenderer *app.Renderer
	rendererLogs *logBuffer
}

func newBlogWorld(t *testing.T) *blogWorld {
	t.Helper()
	return newBlogWorldIn(t, site.ModeMulti)
}

// newBlogWorldIn returns a blog world on a site in mode m, whose
// renderer draws for that mode.
func newBlogWorldIn(t *testing.T, m site.Mode) *blogWorld {
	t.Helper()
	w := &blogWorld{signupWorld: newSignupWorld(t), jobs: &queuedJobs{}, blogLogs: &logBuffer{}}
	r, logs := newRendererIn(t, w.s, testFingerprint(), testEngineOptions(), m)
	w.blogRenderer, w.rendererLogs = r, logs
	var err error
	if w.blogs, err = app.NewBlogs(app.BlogsDeps{
		Store: w.s, Renderer: r, Hasher: w.verifier, Jobs: w.jobs, Zones: time.LoadLocation, Clock: w.now,
		Rand: rand.Reader, Log: slog.New(slog.NewJSONHandler(w.blogLogs, nil)), Mode: m,
	}); err != nil {
		t.Fatalf("NewBlogs: %v", err)
	}
	return w
}

// blogWriter is an account the tests write as: its account, the value of
// its full session's cookie, and its first blog.
type blogWriter struct {
	acct  account.Account
	value string
	blog  blog.Blog
}

// writer makes the account name, of role r, active and set up with a
// password and an app, signs it in fully, and makes its first blog, named
// after it.
func (w *blogWorld) writer(t *testing.T, name string, r account.Role) blogWriter {
	t.Helper()
	a := w.account(t, name, r, account.StateActive)
	w.password(t, a.ID, alicePhrase)
	w.totp(t, a.ID)
	bw := blogWriter{acct: a, value: renewWith(t, w.sessions, a.ID, auth.MethodPasswordTOTP, firefoxOnMac).Value}
	b, err := w.blogs.Make(t.Context(), w.sess(t, bw), name)
	if err != nil {
		t.Fatalf("Make(%s): %v", name, err)
	}
	bw.blog = b
	return bw
}

// sess returns bw's session, as it is now.
func (w *blogWorld) sess(t *testing.T, bw blogWriter) app.Session {
	t.Helper()
	return loaded(t, w.sessions, bw.value, "the writer's session")
}

// perAccount sets how many blogs an account may have to n.
func (w *blogWorld) perAccount(t *testing.T, n string) {
	t.Helper()
	if _, err := w.settings.ChangeBlogs(t.Context(), func(s *blog.SiteSettings) error {
		var err error
		s.PerAccount, err = blog.ParsePerAccount(n)
		return err
	}); err != nil {
		t.Fatalf("ChangeBlogs: %v", err)
	}
}

// blogRow is what the blogs table holds of a blog.
type blogRow struct {
	id                                     int64
	name, title, visibility, desc, descRaw string
	sig, sigRaw, stamp, role, zone         string
	hash                                   sql.NullString
	maths, hue                             int64
}

// blogRows returns the blogs of the account user, oldest first.
func blogRows(t *testing.T, w *signupWorld, user auth.UserID) []blogRow {
	t.Helper()
	rows, err := w.s.DB().QueryContext(t.Context(), `SELECT id, name, title, visibility, description_html, description,
		signature_html, signature, render_stamp, rendered_role, time_zone, password_hash, maths, accent_hue
		FROM blogs WHERE user_id = ? ORDER BY id`, user)
	if err != nil {
		t.Fatal(err)
	}
	var all []blogRow
	for rows.Next() {
		var b blogRow
		if err := rows.Scan(&b.id, &b.name, &b.title, &b.visibility, &b.desc, &b.descRaw, &b.sig, &b.sigRaw, &b.stamp,
			&b.role, &b.zone, &b.hash, &b.maths, &b.hue); err != nil {
			t.Fatal(errors.Join(err, rows.Close()))
		}
		all = append(all, b)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		t.Fatal(err)
	}
	return all
}

// cssOf returns the CSS file row of the blog id: its source, rewritten
// CSS, hash, remote fonts and role; false when it has none.
type cssStored struct {
	source, rewritten, hash, role string
	remote                        int64
}

func cssOf(t *testing.T, w *signupWorld, id int64) (cssStored, bool) {
	t.Helper()
	var c cssStored
	err := w.s.DB().QueryRowContext(t.Context(), `SELECT source, rewritten, hash, rewritten_role, remote_fonts
		FROM blog_css WHERE blog_id = ?`, id).Scan(&c.source, &c.rewritten, &c.hash, &c.role, &c.remote)
	if errors.Is(err, sql.ErrNoRows) {
		return cssStored{}, false
	}
	if err != nil {
		t.Fatal(err)
	}
	return c, true
}

// fileHash returns the hash of the CSS file of hue and rewritten, as the
// served bytes are named.
func fileHash(hue int, rewritten string) string {
	sum := sha256.Sum256([]byte(".blog-area{--accent-hue:" + strconv.Itoa(hue) + "}" + rewritten))
	return hex.EncodeToString(sum[:])
}

// wantFirstBlog fails the test unless the account a has exactly one blog,
// its first: named after it, titled so, of visibility v, with its CSS
// file of the default hue and no custom CSS.
func wantFirstBlog(t *testing.T, w *signupWorld, a account.Account, v string) {
	t.Helper()
	got := blogRows(t, w, a.ID)
	if len(got) != 1 {
		t.Fatalf("%s has %d blogs, want its first", a.Username, len(got))
	}
	b := got[0]
	if b.name != a.Username.String() || b.title != a.Username.String() || b.visibility != v || b.hue != 250 {
		t.Errorf("%s's blog is %+v, want named and titled after it, %s, hue 250", a.Username, b, v)
	}
	c, ok := cssOf(t, w, b.id)
	if !ok || c.source != "" || c.rewritten != "" || c.hash != fileHash(250, "") || c.role != a.Role.String() {
		t.Errorf("%s's blog's CSS file is %+v, %t; want the hue's rule alone, for %s", a.Username, c, ok, a.Role)
	}
}

// wantNoBlog fails the test unless the account user has no blog.
func wantNoBlog(t *testing.T, w *signupWorld, user auth.UserID, when string) {
	t.Helper()
	if got := blogRows(t, w, user); len(got) != 0 {
		t.Errorf("%s: %d blogs, want none", when, len(got))
	}
}

// enrolNewcomer makes the account name active, as the operator does with
// the CLI, sets up its password and app through the enrolment, checking
// before the finish that it has no blog, and returns it and the cookie
// value of the full session the finish gives.
func enrolNewcomer(t *testing.T, w *manageWorld, name string) (account.Account, string) {
	t.Helper()
	ctx := t.Context()
	a, err := w.accounts.Create(ctx, app.ActorOperatorCLI, app.NewAccount{
		Username: username(t, name), Role: account.RoleUser, State: account.StateActive, Origin: app.OriginCLI,
	})
	if err != nil {
		t.Fatalf("Create(%s): %v", name, err)
	}
	value := renewWith(t, w.sessions, a.ID, auth.MethodEnrolment, firefoxOnMac).Value
	sess := func() app.Session { return loaded(t, w.sessions, value, "the enrolling session") }
	if _, err := w.enrol.SetPassword(ctx, sess(), newPhrase, newPhrase); err != nil {
		t.Fatalf("SetPassword: %v", err)
	}
	setup, c, err := w.enrol.StartTOTP(ctx, sess(), auth.Token{})
	if err != nil {
		t.Fatalf("StartTOTP: %v", err)
	}
	flow := token(t, c.Value)
	if err := w.enrol.ConfirmTOTP(ctx, sess(), flow, codeAt(t, keyOf(t, setup), w.now()), newPhrase,
		app.DeviceCookie{}); err != nil {
		t.Fatalf("ConfirmTOTP: %v", err)
	}
	if _, err := w.enrol.Codes(ctx, sess(), flow); err != nil {
		t.Fatalf("Codes: %v", err)
	}
	wantNoBlog(t, &signupWorld{enrolWorld: &enrolWorld{signInWorld: w.signInWorld}}, a.ID, "before the finish")
	r, err := w.enrol.Finish(ctx, sess(), flow, app.CodesSavedTicked, app.DeviceCookie{})
	if err != nil {
		t.Fatalf("Finish: %v", err)
	}
	in, ok := r.(*app.SignedIn)
	if !ok {
		t.Fatalf("Finish = %T, want *app.SignedIn", r)
	}
	return a, in.Session.Value
}

// TestFirstBlogAtActivation: an account gets its first blog in the step
// that first leaves it both active and set up, and never before: a CLI
// account at its enrolment's finish, an applicant at its approval after
// it set up, a first sign-in with the provider that needs no more set-up
// at that sign-in; a declined applicant never; a second finish adds none.
// The blog is named and titled after the account, unlisted unless the
// site says otherwise.
func TestFirstBlogAtActivation(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	t.Run("a CLI account at its finish, and a second finish adds none", func(t *testing.T) {
		w := newManageWorld(t)
		sw := &signupWorld{enrolWorld: &enrolWorld{signInWorld: w.signInWorld}}
		a, value := enrolNewcomer(t, w, "cleo")
		wantFirstBlog(t, sw, a, "unlisted")

		sess := loaded(t, w.sessions, value, "cleo's session")
		c, err := w.manage.SetUpTOTP(t.Context(), sess, newPhrase, auth.Token{}, app.DeviceCookie{})
		if err != nil {
			t.Fatalf("SetUpTOTP: %v", err)
		}
		flow := token(t, c.Value)
		setup, _, err := w.enrol.StartTOTP(t.Context(), sess, flow)
		if err != nil {
			t.Fatalf("StartTOTP: %v", err)
		}
		w.clock.set(w.now().Add(totpStep))
		if err := w.enrol.ConfirmTOTP(t.Context(), sess, flow, codeAt(t, keyOf(t, setup), w.now()), "",
			app.DeviceCookie{}); err != nil {
			t.Fatalf("ConfirmTOTP: %v", err)
		}
		if _, err := w.enrol.Codes(t.Context(), sess, flow); err != nil {
			t.Fatalf("Codes: %v", err)
		}
		if _, err := w.enrol.Finish(t.Context(), sess, flow, app.CodesSavedTicked, app.DeviceCookie{}); err != nil {
			t.Fatalf("the second Finish: %v", err)
		}
		wantFirstBlog(t, sw, a, "unlisted")
	})

	t.Run("an applicant once approved after it set up, as the site's default says", func(t *testing.T) {
		w := newBlogWorld(t)
		w.mode(t, account.SignupApproval, account.InvitesByAdmins)
		if _, err := w.settings.ChangeBlogs(t.Context(), func(s *blog.SiteSettings) error {
			s.DefaultVisibility = blog.VisibilityPublic
			return nil
		}); err != nil {
			t.Fatalf("ChangeBlogs: %v", err)
		}
		pat, value := w.signUp(t, form("pat", "I write", auth.Token{}))
		wantNoBlog(t, w.signupWorld, pat.ID, "an applicant signed up")
		w.enrolFully(t, value)
		wantNoBlog(t, w.signupWorld, pat.ID, "an applicant set up, waiting")
		if err := w.signups.Approve(t.Context(), app.ByOperator{}, pat.Username); err != nil {
			t.Fatalf("Approve: %v", err)
		}
		pat.State = account.StateActive
		wantFirstBlog(t, w.signupWorld, pat, "public")
	})

	t.Run("a declined applicant never", func(t *testing.T) {
		w := newBlogWorld(t)
		w.mode(t, account.SignupApproval, account.InvitesByAdmins)
		ned, value := w.signUp(t, form("ned", "I write", auth.Token{}))
		w.enrolFully(t, value)
		if err := w.signups.Decline(t.Context(), app.ByOperator{}, ned.Username); err != nil {
			t.Fatalf("Decline: %v", err)
		}
		if n := count(t, w.s, `SELECT count(*) FROM blogs`); n != 0 {
			t.Errorf("%d blogs after a decline, want none", n)
		}
	})

	t.Run("a first sign-in with the provider that sets the account up", func(t *testing.T) {
		w := newOIDCWorld(t, nil)
		w.mode(t, account.SignupOpen)
		sess, _ := w.signedIn(t, w.providerSignIn(t, map[string]any{"amr": []string{trustMFA}, "preferred_username": "rae"}))
		wantFirstBlog(t, &signupWorld{enrolWorld: &enrolWorld{signInWorld: w.signInWorld}}, sess.Account(), "unlisted")
	})

	t.Run("a first sign-in with the provider that must still set up gets none yet", func(t *testing.T) {
		w := newOIDCWorld(t, nil)
		w.mode(t, account.SignupOpen)
		sess, _ := w.signedIn(t, w.providerSignIn(t, map[string]any{"amr": []string{"pwd"}, "preferred_username": "tia"}))
		wantNoBlog(t, &signupWorld{enrolWorld: &enrolWorld{signInWorld: w.signInWorld}}, sess.Account().ID,
			"a provider's account still to set up")
	})
}

// TestOneNamespace: usernames and blog names are one namespace. With
// alice's blog notes, the account notes, made by the operator or signed
// up, and bob's blog notes are each refused as taken; and still once the
// blog is deleted, which leaves the name's tombstone.
func TestOneNamespace(t *testing.T) {
	t.Parallel()
	w := newBlogWorld(t)
	w.mode(t, account.SignupOpen, account.InvitesByAdmins)
	w.perAccount(t, "2")
	alice := w.writer(t, "alice", account.RoleUser)
	bob := w.writer(t, "bob", account.RoleUser)
	notes, err := w.blogs.Make(t.Context(), w.sess(t, alice), "notes")
	if err != nil {
		t.Fatalf("Make(notes): %v", err)
	}
	refused := func(when string) {
		t.Helper()
		_, err := w.accounts.Create(t.Context(), app.ActorOperatorCLI, app.NewAccount{
			Username: username(t, "notes"), Role: account.RoleUser, State: account.StateActive, Origin: app.OriginCLI,
		})
		wantInvalid(t, err, app.FieldUsername, app.Taken)
		_, err = w.signups.Begin(t.Context(), form("notes", "", auth.Token{}))
		wantInvalid(t, err, app.FieldUsername, app.Taken)
		_, err = w.blogs.Make(t.Context(), w.sess(t, bob), "notes")
		wantInvalid(t, err, app.FieldBlogName, app.Taken)
		_, err = w.blogs.Make(t.Context(), w.sess(t, bob), "alice")
		wantInvalid(t, err, app.FieldBlogName, app.Taken)
		if t.Failed() {
			t.Fatalf("%s: a name in use was given again", when)
		}
	}
	refused("with the blog")
	if err := w.blogs.Delete(t.Context(), w.sess(t, alice), notes.PublicID, "notes"); err != nil {
		t.Fatalf("Delete(notes): %v", err)
	}
	refused("after the blog's deletion")
	_, err = w.blogs.Make(t.Context(), w.sess(t, alice), "notes")
	wantInvalid(t, err, app.FieldBlogName, app.Taken)
}

// TestMakeBlogLimit: an account makes blogs up to the site's limit, and
// one more is a *ConflictError wrapping blog.ErrBlogLimit, until the limit is
// raised; a reserved name is NotAllowed, and one the username rules
// refuse Malformed.
func TestMakeBlogLimit(t *testing.T) {
	t.Parallel()
	w := newBlogWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	_, err := w.blogs.Make(t.Context(), w.sess(t, alice), "second")
	wantRefused(t, "a second blog with the limit 1", err, blog.ErrBlogLimit)
	w.perAccount(t, "2")
	_, err = w.blogs.Make(t.Context(), w.sess(t, alice), "share")
	wantInvalid(t, err, app.FieldBlogName, app.NotAllowed)
	_, err = w.blogs.Make(t.Context(), w.sess(t, alice), "Not_A_Name")
	wantInvalid(t, err, app.FieldBlogName, app.Malformed)
	second, err := w.blogs.Make(t.Context(), w.sess(t, alice), "Second")
	if err != nil {
		t.Fatalf("a second blog with the limit 2: %v", err)
	}
	if second.Name.String() != "second" || second.Settings.Title.String() != "second" ||
		second.Settings.Visibility != blog.VisibilityUnlisted {
		t.Errorf("the second blog is %+v, want second, titled so, unlisted", second)
	}
	_, err = w.blogs.Make(t.Context(), w.sess(t, alice), "third")
	wantRefused(t, "a third blog with the limit 2", err, blog.ErrBlogLimit)
	list, err := w.blogs.List(t.Context(), w.sess(t, alice))
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	var names []string
	for _, b := range list {
		names = append(names, b.Name.String())
	}
	if !slices.Equal(names, []string{"alice", "second"}) {
		t.Errorf("List = %q, want alice and second, oldest first", names)
	}
}

// validForm is a settings form every rule takes.
func validForm() app.SettingsForm {
	return app.SettingsForm{
		Title: "Alice writes", Description: "A *short* line", Visibility: "public", Format: "novel", Lang: "fa",
		Dir: "rtl", Zone: "Europe/Zagreb", Maths: render.MathsOff, Signature: "With **love**", Accent: "120",
		Width: "wide", Scheme: "dark", Verification: "https://mastodon.example/@alice", Feed: "full",
	}
}

// TestForeignBlogIsMissing: every Blogs method given bob's blog from
// another account's session, a user's, an admin's or the owner's, and
// given an ID no blog has from bob's own, is *app.NotFoundError, each the same
// error; and bob's blog is left as it was.
func TestForeignBlogIsMissing(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newBlogWorld(t)
	bob := w.writer(t, "bob", account.RoleUser)
	sessions := []blogWriter{
		w.writer(t, "alice", account.RoleUser), w.writer(t, "ada", account.RoleAdmin),
		w.writer(t, "olga", account.RoleOwner),
	}
	type call struct {
		name string
		do   func(app.Session, account.PublicID) error
	}
	calls := []call{
		{"Get", func(s app.Session, id account.PublicID) error {
			_, err := w.blogs.Get(t.Context(), s, id)
			return err
		}},
		{"SaveSettings", func(s app.Session, id account.PublicID) error {
			return w.blogs.SaveSettings(t.Context(), s, id, validForm())
		}},
		{"SaveCSS", func(s app.Session, id account.PublicID) error {
			return w.blogs.SaveCSS(t.Context(), s, id, "p{color:red}")
		}},
		{"Delete", func(s app.Session, id account.PublicID) error {
			return w.blogs.Delete(t.Context(), s, id, "bob")
		}},
	}
	var first string
	for _, c := range calls {
		for _, other := range sessions {
			err := c.do(w.sess(t, other), bob.blog.PublicID)
			if _, ok := errors.AsType[*app.NotFoundError](err); !ok {
				t.Errorf("%s of bob's blog by %s: %v, want *app.NotFoundError", c.name, other.acct.Username, err)
				continue
			}
			if first == "" {
				first = err.Error()
			} else if err.Error() != first {
				t.Errorf("%s by %s: %q, want the same error as every other, %q", c.name, other.acct.Username, err, first)
			}
		}
		err := c.do(w.sess(t, bob), newPublicID(t))
		if _, ok := errors.AsType[*app.NotFoundError](err); !ok || err.Error() != first {
			t.Errorf("%s of an ID no blog has: %v, want the same *app.NotFoundError", c.name, err)
		}
	}
	got := blogRows(t, w.signupWorld, bob.acct.ID)
	if len(got) != 1 || got[0].title != "bob" || got[0].visibility != "unlisted" {
		t.Errorf("bob's blogs are %+v, want his one, as it was", got)
	}
	if c, _ := cssOf(t, w.signupWorld, got[0].id); c.source != "" {
		t.Errorf("bob's CSS is %q, want none", c.source)
	}
}

// wantInvalids fails the test unless err joins exactly the *app.InvalidError
// of each field in want, with its reason.
func wantInvalids(t *testing.T, what string, err error, want map[app.Field]app.Reason) {
	t.Helper()
	got := map[app.Field]app.Reason{}
	for _, inv := range invalidsOf(err) {
		got[inv.Field] = inv.Reason
	}
	if len(got) != len(want) || err == nil {
		t.Errorf("%s: %v, want the *app.Invalids %v", what, err, want)
		return
	}
	for f, r := range want {
		if got[f] != r {
			t.Errorf("%s: %s %s, want it to be refused as %s", what, f, got[f], r)
		}
	}
}

// TestSaveSettings: each field is parsed by its rule, and every refusal
// of one save is an *app.InvalidError of its own, joined; a refused save
// changes nothing. A save every rule takes stores each setting, the
// description and signature rendered for the writer now.
func TestSaveSettings(t *testing.T) {
	t.Parallel()
	w := newBlogWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	long := func(n int) string { return strings.Repeat("é", n) }
	for _, c := range []struct {
		name   string
		change func(*app.SettingsForm)
		want   map[app.Field]app.Reason
	}{
		{"no title", func(f *app.SettingsForm) { f.Title = "  " }, map[app.Field]app.Reason{app.FieldTitle: app.Required}},
		{
			"a title too long", func(f *app.SettingsForm) { f.Title = long(101) },
			map[app.Field]app.Reason{app.FieldTitle: app.TooLong},
		},
		{
			"a title of two lines", func(f *app.SettingsForm) { f.Title = "one\ntwo" },
			map[app.Field]app.Reason{app.FieldTitle: app.Malformed},
		},
		{
			"a description too long", func(f *app.SettingsForm) { f.Description = long(301) },
			map[app.Field]app.Reason{app.FieldDescription: app.TooLong},
		},
		{
			"no such visibility", func(f *app.SettingsForm) { f.Visibility = "secret" },
			map[app.Field]app.Reason{app.FieldVisibility: app.Malformed},
		},
		{
			"no such format", func(f *app.SettingsForm) { f.Format = "zine" },
			map[app.Field]app.Reason{app.FieldFormat: app.Malformed},
		},
		{
			"no language tag", func(f *app.SettingsForm) { f.Lang = "not a tag" },
			map[app.Field]app.Reason{app.FieldLang: app.Malformed},
		},
		{
			"no such direction", func(f *app.SettingsForm) { f.Dir = "up" },
			map[app.Field]app.Reason{app.FieldDir: app.Malformed},
		},
		{
			"no such zone", func(f *app.SettingsForm) { f.Zone = "Mars/Olympus_Mons" },
			map[app.Field]app.Reason{app.FieldZone: app.Malformed},
		},
		{
			"the machine's zone", func(f *app.SettingsForm) { f.Zone = "Local" },
			map[app.Field]app.Reason{app.FieldZone: app.Malformed},
		},
		{
			"no zone", func(f *app.SettingsForm) { f.Zone = "" },
			map[app.Field]app.Reason{app.FieldZone: app.Malformed},
		},
		{
			"a signature too long", func(f *app.SettingsForm) { f.Signature = long(2001) },
			map[app.Field]app.Reason{app.FieldSignature: app.TooLong},
		},
		{
			"a hue past 359", func(f *app.SettingsForm) { f.Accent = "360" },
			map[app.Field]app.Reason{app.FieldAccent: app.Malformed},
		},
		{
			"a hue with a leading zero", func(f *app.SettingsForm) { f.Accent = "07" },
			map[app.Field]app.Reason{app.FieldAccent: app.Malformed},
		},
		{
			"no such width", func(f *app.SettingsForm) { f.Width = "huge" },
			map[app.Field]app.Reason{app.FieldWidth: app.Malformed},
		},
		{
			"no such scheme", func(f *app.SettingsForm) { f.Scheme = "sepia" },
			map[app.Field]app.Reason{app.FieldScheme: app.Malformed},
		},
		{
			"a plain http link", func(f *app.SettingsForm) { f.Verification = "http://mastodon.example/@alice" },
			map[app.Field]app.Reason{app.FieldVerification: app.Malformed},
		},
		{
			"several at once", func(f *app.SettingsForm) { f.Title, f.Accent, f.Zone = "", "400", "Nowhere" },
			map[app.Field]app.Reason{app.FieldTitle: app.Required, app.FieldAccent: app.Malformed, app.FieldZone: app.Malformed},
		},
	} {
		f := validForm()
		c.change(&f)
		err := w.blogs.SaveSettings(t.Context(), w.sess(t, alice), alice.blog.PublicID, f)
		wantInvalids(t, c.name, err, c.want)
	}
	if got := blogRows(t, w.signupWorld, alice.acct.ID)[0]; got.title != "alice" || got.visibility != "unlisted" {
		t.Fatalf("after refused saves the blog is %+v, want it as it was made", got)
	}

	if err := w.blogs.SaveSettings(t.Context(), w.sess(t, alice), alice.blog.PublicID, validForm()); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	v, err := w.blogs.Get(t.Context(), w.sess(t, alice), alice.blog.PublicID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	s := v.Blog.Settings
	link, _ := s.Verification.URL()
	if s.Title.String() != "Alice writes" || s.Description.String() != "A *short* line" ||
		s.Visibility != blog.VisibilityPublic || s.Format != blog.FormatNovel || s.Lang.String() != "fa" ||
		s.Dir != render.DirRTL || s.Zone.Name() != "Europe/Zagreb" || s.Signature.String() != "With **love**" ||
		s.Look.Accent.Degrees() != 120 || s.Look.Width != blog.WidthWide || s.Look.Scheme != blog.SchemeDark ||
		link != "https://mastodon.example/@alice" || v.PasswordSet || !v.AccountBlog {
		t.Errorf("Get = %+v, want every setting saved", v)
	}
	row := blogRows(t, w.signupWorld, alice.acct.ID)[0]
	if !strings.Contains(row.desc, "<em>short</em>") || !strings.Contains(row.sig, "<strong>love</strong>") {
		t.Errorf("the rendered description %q and signature %q, want them drawn", row.desc, row.sig)
	}
	if want := app.BlogTextsStamp(testFingerprint(), render.TrustSafe, starterHosts(t)); row.stamp != want.String() || row.role != "user" {
		t.Errorf("the texts are stamped %q for %s, want %q for user: fresh for the writer now", row.stamp, row.role, want)
	}
}

// refusedAs returns the refusals of f alone, for r.
func refusedAs(f app.Field, r app.Reason) map[app.Field]app.Reason {
	return map[app.Field]app.Reason{f: r}
}

// TestPasswordVisibility: a password blog needs a password, which is
// hashed with the pepper; switching away clears it; switching back with
// none is FieldBlogPassword Required; an empty password keeps the one
// set.
func TestPasswordVisibility(t *testing.T) {
	t.Parallel()
	w := newBlogWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	save := func(visibility, raw string) error {
		f := validForm()
		f.Visibility = visibility
		f.Password = raw
		return w.blogs.SaveSettings(t.Context(), w.sess(t, alice), alice.blog.PublicID, f)
	}
	hash := func() sql.NullString {
		t.Helper()
		return blogRows(t, w.signupWorld, alice.acct.ID)[0].hash
	}
	wantInvalids(t, "a password blog with none", save("password", ""),
		refusedAs(app.FieldBlogPassword, app.Required))
	wantInvalids(t, "a short password", save("password", "too short"),
		refusedAs(app.FieldBlogPassword, app.TooShort))
	wantInvalids(t, "a long password", save("password", strings.Repeat("p", auth.MaxPasswordBytes+1)),
		refusedAs(app.FieldBlogPassword, app.TooLong))
	const phrase = "the readers' long password"
	if err := save("password", phrase); err != nil {
		t.Fatalf("a password blog with a password: %v", err)
	}
	stored, err := auth.ParseHash(hash().String)
	if err != nil {
		t.Fatalf("the stored hash %v: %v", hash(), err)
	}
	if _, ok := auth.Verify(password(t, phrase), testPepper(t), stored).(auth.Match); !ok {
		t.Error("the stored hash does not match the password under the pepper")
	}
	if err := save("password", ""); err != nil {
		t.Fatalf("a password blog saved with the password left empty: %v", err)
	}
	if hash().String != stored.PHC() {
		t.Error("an empty password changed the one set")
	}
	if v, err := w.blogs.Get(t.Context(), w.sess(t, alice), alice.blog.PublicID); err != nil || !v.PasswordSet {
		t.Errorf("Get = %t, %v; want a password set", v.PasswordSet, err)
	}
	if err := save("unlisted", phrase); err != nil {
		t.Fatalf("switching to unlisted: %v", err)
	}
	if hash().Valid {
		t.Error("an unlisted blog keeps a password")
	}
	wantInvalids(t, "back to a password blog with none", save("password", ""),
		refusedAs(app.FieldBlogPassword, app.Required))
}

// rerenders returns the rerender jobs j was given, in order.
func rerenders(j *queuedJobs) []app.RerenderArgs {
	j.mu.Lock()
	defer j.mu.Unlock()
	var out []app.RerenderArgs
	for _, a := range j.args {
		if r, ok := a.(app.RerenderArgs); ok {
			out = append(out, r)
		}
	}
	return out
}

// TestMathsSwitchQueuesRerender: a save that turns a blog's maths on, or
// off, queues the job that draws the blog's posts again; a save that
// leaves it queues none.
func TestMathsSwitchQueuesRerender(t *testing.T) {
	t.Parallel()
	w := newBlogWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := blogRows(t, w.signupWorld, alice.acct.ID)[0].id
	save := func(m render.MathsSwitch) {
		t.Helper()
		f := validForm()
		f.Maths = m
		if err := w.blogs.SaveSettings(t.Context(), w.sess(t, alice), alice.blog.PublicID, f); err != nil {
			t.Fatalf("SaveSettings: %v", err)
		}
	}
	save(render.MathsOff)
	if got := rerenders(w.jobs); len(got) != 0 {
		t.Errorf("a save that leaves maths off queued %v", got)
	}
	save(render.MathsOn)
	want := []app.RerenderArgs{{Scope: app.RerenderBlog, ID: id}}
	if got := rerenders(w.jobs); !slices.Equal(got, want) {
		t.Errorf("turning maths on queued %v, want %v", got, want)
	}
	save(render.MathsOn)
	save(render.MathsOff)
	want = append(want, app.RerenderArgs{Scope: app.RerenderBlog, ID: id})
	if got := rerenders(w.jobs); !slices.Equal(got, want) {
		t.Errorf("after leaving maths on and turning it off: %v, want %v", got, want)
	}
}

// TestEmbedHostsQueueRerender: each change of the embed hosts queues the
// job that draws every safe-set render again, in its transaction; a host
// added twice, or removed when not there, queues none; a list of 50 takes
// no more.
func TestEmbedHostsQueueRerender(t *testing.T) {
	t.Parallel()
	w := newBlogWorld(t)
	host := func(s string) render.EmbedHost {
		t.Helper()
		h, err := render.ParseEmbedHost(s)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	embeds := app.RerenderArgs{Scope: app.RerenderEmbeds}
	list, changed, err := w.settings.AddEmbedHost(t.Context(), app.ByOperator{}, w.jobs, host("player.example.org"))
	if err != nil || !changed || !list.Has("player.example.org") || len(list.All()) != 5 {
		t.Fatalf("AddEmbedHost = %v, %t, %v; want the starter hosts and the new one", list.All(), changed, err)
	}
	if got := rerenders(w.jobs); !slices.Equal(got, []app.RerenderArgs{embeds}) {
		t.Errorf("adding a host queued %v, want %v", got, embeds)
	}
	if _, changed, err := w.settings.AddEmbedHost(t.Context(), app.ByOperator{}, w.jobs, host("player.example.org")); err != nil || changed {
		t.Errorf("adding it again = %t, %v; want no change", changed, err)
	}
	list, changed, err = w.settings.RemoveEmbedHost(t.Context(), app.ByOperator{}, w.jobs, host("player.example.org"))
	if err != nil || !changed || list.Has("player.example.org") {
		t.Errorf("RemoveEmbedHost = %v, %t, %v; want it gone", list.All(), changed, err)
	}
	if _, changed, err := w.settings.RemoveEmbedHost(t.Context(), app.ByOperator{}, w.jobs, host("player.example.org")); err != nil || changed {
		t.Errorf("removing it again = %t, %v; want no change", changed, err)
	}
	if got := rerenders(w.jobs); !slices.Equal(got, []app.RerenderArgs{embeds, embeds}) {
		t.Errorf("after an add and a remove: %v, want two jobs", got)
	}
	for i := len(list.All()); i < render.MaxEmbedHosts; i++ {
		if _, _, err := w.settings.AddEmbedHost(t.Context(), app.ByOperator{}, w.jobs, host("h"+strconv.Itoa(i)+".example.org")); err != nil {
			t.Fatalf("adding host %d: %v", i, err)
		}
	}
	queued := len(rerenders(w.jobs))
	_, _, err = w.settings.AddEmbedHost(t.Context(), app.ByOperator{}, w.jobs, host("one-too-many.example.org"))
	wantRefused(t, "a 51st host", err, render.ErrTooManyEmbedHosts)
	got, err := w.settings.EmbedHosts(t.Context())
	if err != nil || len(got.All()) != render.MaxEmbedHosts || got.Has("one-too-many.example.org") {
		t.Errorf("after the 51st: %d hosts, %v; want %d", len(got.All()), err, render.MaxEmbedHosts)
	}
	if got := len(rerenders(w.jobs)); got != queued {
		t.Errorf("a refused 51st host queued %d jobs", got-queued)
	}
}

// TestSaveCSS: a safe writer's CSS is stored rewritten, without url(); a
// syntax error is *app.InvalidError of FieldCSS with its line and stores
// nothing; CSS too long is TooLong; CSSFile serves the file by its hash;
// a trusted writer's remote fonts are recorded.
func TestSaveCSS(t *testing.T) {
	t.Parallel()
	w := newBlogWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := blogRows(t, w.signupWorld, alice.acct.ID)[0].id
	const src = "body { color: red; background-image: url(https://img.example/a.png) }"
	if err := w.blogs.SaveCSS(t.Context(), w.sess(t, alice), alice.blog.PublicID, src); err != nil {
		t.Fatalf("SaveCSS: %v", err)
	}
	c, ok := cssOf(t, w.signupWorld, id)
	if !ok || c.source != src || strings.Contains(c.rewritten, "url(") || !strings.Contains(c.rewritten, "color:red") ||
		c.hash != fileHash(250, c.rewritten) || c.role != "user" || c.remote != 0 {
		t.Fatalf("the stored CSS is %+v, want src rewritten without url(, named by the served bytes' hash", c)
	}
	file, found, err := w.blogs.CSSFile(t.Context(), c.hash)
	if err != nil || !found || file != ".blog-area{--accent-hue:250}"+c.rewritten {
		t.Errorf("CSSFile = %q, %t, %v; want the hue's rule and the rewritten CSS", file, found, err)
	}
	if v, err := w.blogs.Get(t.Context(), w.sess(t, alice), alice.blog.PublicID); err != nil || v.CSS != src ||
		v.CSSTrust != render.TrustSafe {
		t.Errorf("Get's CSS = %q for %v, %v; want the source for the safe set", v.CSS, v.CSSTrust, err)
	}
	err = w.blogs.SaveCSS(t.Context(), w.sess(t, alice), alice.blog.PublicID, "p { color: red }\n\na { color: blue")
	if inv, ok := errors.AsType[*app.InvalidError](err); !ok || inv.Field != app.FieldCSS || inv.Reason != app.Malformed ||
		inv.Line != 3 {
		t.Errorf("CSS never closed: %v, want *app.InvalidError of css, Malformed, at line 3", err)
	}
	err = w.blogs.SaveCSS(t.Context(), w.sess(t, alice), alice.blog.PublicID, strings.Repeat("a", render.MaxCSSBytes+1))
	wantInvalid(t, err, app.FieldCSS, app.TooLong)
	if after, _ := cssOf(t, w.signupWorld, id); after != c {
		t.Errorf("refused CSS changed what is stored: %+v, want %+v", after, c)
	}
	for _, h := range []string{"", "zz", strings.Repeat("0", 64), strings.ToUpper(c.hash)} {
		if _, found, err := w.blogs.CSSFile(t.Context(), h); found || err != nil {
			t.Errorf("CSSFile(%q) = %t, %v; want no file", h, found, err)
		}
	}

	tess := w.writer(t, "tess", account.RoleTrusted)
	const font = "@font-face { font-family: X; src: url(https://fonts.example/x.woff2) } p { font-family: X }"
	if err := w.blogs.SaveCSS(t.Context(), w.sess(t, tess), tess.blog.PublicID, font); err != nil {
		t.Fatalf("SaveCSS of a trusted writer: %v", err)
	}
	if c, _ := cssOf(t, w.signupWorld, blogRows(t, w.signupWorld, tess.acct.ID)[0].id); c.remote != 1 ||
		!strings.Contains(c.rewritten, "url(") || c.role != "trusted" {
		t.Errorf("a trusted writer's font CSS is stored as %+v, want its remote font kept and recorded", c)
	}
}

// TestCSSAfterDemotion: CSS rewritten for more trust than its writer has
// now is rewritten for the writer's trust before any of it is served:
// the richer file is never served again, before any job has run, and the
// blog records that it changed.
func TestCSSAfterDemotion(t *testing.T) {
	t.Parallel()
	w := newBlogWorld(t)
	tess := w.writer(t, "tess", account.RoleTrusted)
	id := blogRows(t, w.signupWorld, tess.acct.ID)[0].id
	const src = "p { background-image: url(https://img.example/a.png); color: red }"
	if err := w.blogs.SaveCSS(t.Context(), w.sess(t, tess), tess.blog.PublicID, src); err != nil {
		t.Fatalf("SaveCSS: %v", err)
	}
	rich, _ := cssOf(t, w.signupWorld, id)
	if !strings.Contains(rich.rewritten, "url(") {
		t.Fatalf("the trusted writer's CSS is %q, want its url() kept", rich.rewritten)
	}
	exec(t, w.s, `UPDATE users SET role = 'user' WHERE id = ?`, tess.acct.ID)
	exec(t, w.s, `UPDATE blogs SET changed_at = 1 WHERE id = ?`, id)
	if file, found, err := w.blogs.CSSFile(t.Context(), rich.hash); err != nil || found || strings.Contains(file, "url(") {
		t.Errorf("the rich file after a demotion = %q, %t, %v; want it no longer served", file, found, err)
	}
	if at := countRows(t, w.s, `SELECT changed_at FROM blogs WHERE id = `+strconv.FormatInt(id, 10)); at != int(
		w.now().UnixMilli()) {
		t.Errorf("the blog whose CSS was rewritten changed at %d, want %d", at, w.now().UnixMilli())
	}
	safe, _ := cssOf(t, w.signupWorld, id)
	if strings.Contains(safe.rewritten, "url(") || safe.role != "user" || safe.source != src ||
		safe.hash != fileHash(250, safe.rewritten) {
		t.Errorf("after the demotion the stored CSS is %+v, want it rewritten for the safe set", safe)
	}
	if file, found, err := w.blogs.CSSFile(t.Context(), safe.hash); err != nil || !found || strings.Contains(file, "url(") {
		t.Errorf("the safe file = %q, %t, %v; want it served", file, found, err)
	}
}

// TestBlogRenderInputsConverge: each save of what a blog's renders are
// made from leaves them fresh for it in its own transaction: the
// description and signature drawn and stamped, the CSS file named for the
// hue and the CSS saved; or queues the job that draws them (the maths
// switch and the embed hosts, tested on their own).
func TestBlogRenderInputsConverge(t *testing.T) {
	t.Parallel()
	w := newBlogWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := blogRows(t, w.signupWorld, alice.acct.ID)[0].id
	if err := w.blogs.SaveCSS(t.Context(), w.sess(t, alice), alice.blog.PublicID, "p { color: red }"); err != nil {
		t.Fatalf("SaveCSS: %v", err)
	}
	f := validForm()
	f.Description, f.Signature, f.Accent = "Now *new*", "Signed **anew**", "33"
	if err := w.blogs.SaveSettings(t.Context(), w.sess(t, alice), alice.blog.PublicID, f); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	row := blogRows(t, w.signupWorld, alice.acct.ID)[0]
	if !strings.Contains(row.desc, "<em>new</em>") || !strings.Contains(row.sig, "<strong>anew</strong>") ||
		row.stamp != app.BlogTextsStamp(testFingerprint(), render.TrustSafe, starterHosts(t)).String() {
		t.Errorf("after the save the texts are %q, %q, stamped %q; want them drawn fresh", row.desc, row.sig, row.stamp)
	}
	c, _ := cssOf(t, w.signupWorld, id)
	if c.hash != fileHash(33, c.rewritten) || !strings.Contains(c.rewritten, "color:red") {
		t.Errorf("after the hue changed the CSS file is %+v, want it named for hue 33 and the CSS kept", c)
	}
	if file, found, err := w.blogs.CSSFile(t.Context(), c.hash); err != nil || !found ||
		!strings.HasPrefix(file, ".blog-area{--accent-hue:33}") {
		t.Errorf("CSSFile of the new hash = %q, %t, %v; want the new hue's rule first", file, found, err)
	}
	if got := rerenders(w.jobs); len(got) != 0 {
		t.Errorf("saves stored fresh renders but queued %v", got)
	}
}

// TestDeleteBlog: deleting a blog needs a step-up and its name typed,
// without case; the blog named after its account is a *ConflictError wrapping
// blog.ErrAccountBlog; the deletion takes everything of the blog in one
// transaction, keeps its name's tombstone, and leaves one operator record
// that names it by public IDs alone.
func TestDeleteBlog(t *testing.T) {
	t.Parallel()
	w := newBlogWorld(t)
	w.perAccount(t, "2")
	alice := w.writer(t, "alice", account.RoleUser)
	notes, err := w.blogs.Make(t.Context(), w.sess(t, alice), "notes")
	if err != nil {
		t.Fatalf("Make: %v", err)
	}
	if err := w.blogs.SaveCSS(t.Context(), w.sess(t, alice), notes.PublicID, "p { color: red }"); err != nil {
		t.Fatalf("SaveCSS: %v", err)
	}
	post := addPost(t, w.s, writer{user: int64(alice.acct.ID), blog: int64(notes.ID)})
	addRevisions(t, w.s, post, 2, "text", 1, account.RoleUser)

	w.clock.set(w.now().Add(auth.StepUpWindow))
	_, isStepUp := errors.AsType[*app.StepUpRequiredError](w.blogs.Delete(t.Context(), w.sess(t, alice), notes.PublicID, "notes"))
	if !isStepUp {
		t.Error("a deletion by a session past its step-up's window is not *app.StepUpRequiredError")
	}
	alice.value = renewWith(t, w.sessions, alice.acct.ID, auth.MethodPasswordTOTP, firefoxOnMac).Value
	wantInvalid(t, w.blogs.Delete(t.Context(), w.sess(t, alice), notes.PublicID, "note"), app.FieldBlogName, app.Mismatch)
	wantRefused(t, "the account's blog", w.blogs.Delete(t.Context(), w.sess(t, alice), alice.blog.PublicID, "alice"),
		blog.ErrAccountBlog)
	if n := count(t, w.s, `SELECT count(*) FROM blogs`); n != 2 {
		t.Fatalf("%d blogs after refused deletions, want 2", n)
	}
	if err := w.blogs.Delete(t.Context(), w.sess(t, alice), notes.PublicID, " Notes "); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	for table, query := range map[string]string{
		"blogs":     `SELECT count(*) FROM blogs WHERE id = ?`,
		"blog_css":  `SELECT count(*) FROM blog_css WHERE blog_id = ?`,
		"posts":     `SELECT count(*) FROM posts WHERE blog_id = ?`,
		"revisions": `SELECT count(*) FROM revisions WHERE post_id IN (SELECT id FROM posts WHERE blog_id = ?)`,
	} {
		if n := count(t, w.s, query, int64(notes.ID)); n != 0 {
			t.Errorf("%d rows of %s left of the deleted blog", n, table)
		}
	}
	if n := count(t, w.s, `SELECT count(*) FROM revisions WHERE post_id = ?`, post); n != 0 {
		t.Errorf("%d revisions of the deleted blog's post left", n)
	}
	if n := count(t, w.s, `SELECT count(*) FROM username_tombstones WHERE username = 'notes'`); n != 1 {
		t.Errorf("%d tombstones of notes, want 1", n)
	}
	recs := logRecords(t, w.blogLogs, "a blog was deleted")
	if len(recs) != 1 || recs[0]["blog"] != notes.PublicID.String() || recs[0]["account"] != alice.acct.PublicID.String() ||
		recs[0]["by"] != "account" || recs[0]["level"] != "INFO" {
		t.Errorf("the operator's records %v, want one naming the blog and account by public ID, by the account", recs)
	}
	if strings.Contains(w.blogLogs.String(), "notes") {
		t.Errorf("the operator's log names the blog: %s", w.blogLogs.String())
	}
}

// TestGoneOnlyForTheAccountsOwnDeletion: Gone answers true for a name
// of a blog the account deleted, so that its deletion sent again answers
// as the first did, and false for any other: a blog another account
// deleted, a deleted account's username and a name never used alike, so
// that no account learns which names another account's deletions keep.
func TestGoneOnlyForTheAccountsOwnDeletion(t *testing.T) {
	t.Parallel()
	w := newBlogWorld(t)
	w.perAccount(t, "2")
	alice := w.writer(t, "alice", account.RoleUser)
	bob := w.writer(t, "bob", account.RoleUser)
	notes, err := w.blogs.Make(t.Context(), w.sess(t, alice), "notes")
	if err != nil {
		t.Fatalf("Make: %v", err)
	}
	alice.value = renewWith(t, w.sessions, alice.acct.ID, auth.MethodPasswordTOTP, firefoxOnMac).Value
	if err := w.blogs.Delete(t.Context(), w.sess(t, alice), notes.PublicID, "notes"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	exec(t, w.s, `INSERT INTO username_tombstones (username) VALUES ('carol')`)
	for _, c := range []struct {
		name  string
		who   blogWriter
		typed string
		want  bool
	}{
		{"the account's own deleted blog", alice, " Notes ", true},
		{"another account's deleted blog", bob, "notes", false},
		{"a deleted account's username", alice, "carol", false},
		{"a name never used", alice, "diary", false},
	} {
		n, gone, err := w.blogs.Gone(t.Context(), w.sess(t, c.who), c.typed)
		if err != nil || gone != c.want || n.String() != strings.ToLower(strings.TrimSpace(c.typed)) {
			t.Errorf("Gone, %s = %q, %t, %v; want %t", c.name, n.String(), gone, err, c.want)
		}
	}
}

// TestNewBlogsRefusesMissing: NewBlogs names each dependency it is not
// given, and the zero Blogs and zero Settings do nothing but say so.
func TestNewBlogsRefusesMissing(t *testing.T) {
	t.Parallel()
	_, err := app.NewBlogs(app.BlogsDeps{})
	for _, name := range []string{"store", "Renderer", "Hasher", "Jobs", "Zones", "clock", "random source", "logger"} {
		if err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("NewBlogs with nothing: %v, want it to name %s", err, name)
		}
	}
	var zero app.Blogs
	ctx := t.Context()
	var s app.Session
	if _, err := zero.List(ctx, s); err == nil {
		t.Error("the zero Blogs lists blogs")
	}
	if _, err := zero.Make(ctx, s, "notes"); err == nil {
		t.Error("the zero Blogs makes a blog")
	}
	if _, err := zero.Get(ctx, s, account.PublicID{}); err == nil {
		t.Error("the zero Blogs reads a blog")
	}
	if err := zero.SaveSettings(ctx, s, account.PublicID{}, validForm()); err == nil {
		t.Error("the zero Blogs saves settings")
	}
	if err := zero.SaveCSS(ctx, s, account.PublicID{}, ""); err == nil {
		t.Error("the zero Blogs saves CSS")
	}
	if _, _, err := zero.CSSFile(ctx, ""); err == nil {
		t.Error("the zero Blogs serves CSS")
	}
	if err := zero.Delete(ctx, s, account.PublicID{}, ""); err == nil {
		t.Error("the zero Blogs deletes a blog")
	}
	var settings app.Settings
	if _, err := settings.Blogs(ctx); err == nil {
		t.Error("the zero Settings reads the blogs' settings")
	}
	if _, err := settings.ChangeBlogs(ctx, func(*blog.SiteSettings) error { return nil }); err == nil {
		t.Error("the zero Settings changes the blogs' settings")
	}
	if _, err := settings.EmbedHosts(ctx); err == nil {
		t.Error("the zero Settings reads the embed hosts")
	}
	if _, _, err := settings.AddEmbedHost(ctx, app.ByOperator{}, &queuedJobs{}, render.EmbedHost{}); err == nil {
		t.Error("the zero Settings adds an embed host")
	}
}

// TestBlogsNeedAFullSession: the zero Session is *app.UnauthenticatedError,
// and one that may only enrol *app.ForbiddenError, before any blog is read.
func TestBlogsNeedAFullSession(t *testing.T) {
	t.Parallel()
	w := newBlogWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	enrolling := loaded(t, w.sessions, renewWith(t, w.sessions, alice.acct.ID, auth.MethodEnrolment, firefoxOnMac).Value,
		"an enrolling session")
	for name, err := range map[string]error{
		"List":         second(w.blogs.List(t.Context(), app.Session{})),
		"Make":         second(w.blogs.Make(t.Context(), app.Session{}, "notes")),
		"Get":          second(w.blogs.Get(t.Context(), app.Session{}, alice.blog.PublicID)),
		"SaveSettings": w.blogs.SaveSettings(t.Context(), app.Session{}, alice.blog.PublicID, validForm()),
		"SaveCSS":      w.blogs.SaveCSS(t.Context(), app.Session{}, alice.blog.PublicID, ""),
		"Delete":       w.blogs.Delete(t.Context(), app.Session{}, alice.blog.PublicID, "alice"),
	} {
		if _, ok := errors.AsType[*app.UnauthenticatedError](err); !ok {
			t.Errorf("%s with no session: %v, want *app.UnauthenticatedError", name, err)
		}
	}
	for name, err := range map[string]error{
		"List":         second(w.blogs.List(t.Context(), enrolling)),
		"Make":         second(w.blogs.Make(t.Context(), enrolling, "notes")),
		"Get":          second(w.blogs.Get(t.Context(), enrolling, alice.blog.PublicID)),
		"SaveSettings": w.blogs.SaveSettings(t.Context(), enrolling, alice.blog.PublicID, validForm()),
		"SaveCSS":      w.blogs.SaveCSS(t.Context(), enrolling, alice.blog.PublicID, ""),
	} {
		if _, ok := errors.AsType[*app.ForbiddenError](err); !ok {
			t.Errorf("%s by a session that may only enrol: %v, want *app.ForbiddenError", name, err)
		}
	}
}

// second returns the error of a call's two results.
func second[T any](_ T, err error) error { return err }

// TestDamagedBlogIsAnError: a blog whose row holds what this Pisati never
// writes is the server's error, never a blog read wrong; and a change of
// the site's blog settings to a visibility that is none, or that its
// function refuses, saves nothing.
func TestDamagedBlogIsAnError(t *testing.T) {
	t.Parallel()
	w := newBlogWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	exec(t, w.s, `UPDATE blogs SET title = '', time_zone = 'Nowhere/Zone', verification_url = 'http://x.example',
		description = ?, signature = ? WHERE user_id = ?`, strings.Repeat("d", 301), strings.Repeat("s", 2001), alice.acct.ID)
	if _, err := w.blogs.Get(t.Context(), w.sess(t, alice), alice.blog.PublicID); err == nil || isAppError(err) {
		t.Errorf("Get of a damaged blog: %v, want the server's error", err)
	}
	if _, err := w.blogs.List(t.Context(), w.sess(t, alice)); err == nil || isAppError(err) {
		t.Errorf("List with a damaged blog: %v, want the server's error", err)
	}
	if _, err := w.settings.ChangeBlogs(t.Context(), func(s *blog.SiteSettings) error {
		s.DefaultVisibility = 0
		return nil
	}); err == nil {
		t.Error("a default visibility that is none was saved")
	}
	if _, err := w.settings.ChangeBlogs(t.Context(), func(s *blog.SiteSettings) error {
		s.DefaultVisibility = blog.VisibilityPassword
		return nil
	}); err == nil {
		t.Error("a default visibility of password was saved, which no new blog can start as")
	}
	refused := errors.New("refused")
	if _, err := w.settings.ChangeBlogs(t.Context(), func(*blog.SiteSettings) error { return refused }); !errors.Is(err, refused) {
		t.Errorf("ChangeBlogs whose change refuses: %v, want its error", err)
	}
	if got, err := w.settings.Blogs(t.Context()); err != nil || got.StartVisibility() != blog.VisibilityUnlisted ||
		got.PerAccount.Count() != 1 {
		t.Errorf("the blogs' settings after refused changes: %+v, %v; want the defaults", got, err)
	}
	if _, _, err := w.settings.AddEmbedHost(t.Context(), app.ByOperator{}, w.jobs, render.EmbedHost{}); err == nil {
		t.Error("no host was added to the embed hosts")
	}
	h, err := render.ParseEmbedHost("player.example.org")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := w.settings.AddEmbedHost(t.Context(), app.ByOperator{}, nil, h); err == nil {
		t.Error("a host was added with nothing to queue the job its change needs")
	}
	if list, err := w.settings.EmbedHosts(t.Context()); err != nil || list.Has("player.example.org") {
		t.Errorf("an add that could queue no job: the list after it holds it, or %v", err)
	}
}

// TestCSSFileKeptThroughRenames: a blog with no CSS file row gets one
// when its hue changes; and the file of a demoted writer whose CSS
// rewrites to the same bytes is still served, once rewritten for them.
func TestCSSFileKeptThroughRenames(t *testing.T) {
	t.Parallel()
	w := newBlogWorld(t)
	tess := w.writer(t, "tess", account.RoleTrusted)
	id := blogRows(t, w.signupWorld, tess.acct.ID)[0].id
	before, _ := cssOf(t, w.signupWorld, id)
	exec(t, w.s, `UPDATE users SET role = 'user' WHERE id = ?`, tess.acct.ID)
	if file, found, err := w.blogs.CSSFile(t.Context(), before.hash); err != nil || !found ||
		file != ".blog-area{--accent-hue:250}" {
		t.Errorf("the plain file after a demotion = %q, %t, %v; want it served, as it rewrites the same", file, found, err)
	}
	if after, _ := cssOf(t, w.signupWorld, id); after.role != "user" || after.hash != before.hash {
		t.Errorf("after the demotion the file is %+v, want it rewritten for user under the same name", after)
	}
	exec(t, w.s, `DELETE FROM blog_css WHERE blog_id = ?`, id)
	f := validForm()
	f.Accent = "10"
	if err := w.blogs.SaveSettings(t.Context(), w.sess(t, tess), tess.blog.PublicID, f); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	if c, ok := cssOf(t, w.signupWorld, id); !ok || c.hash != fileHash(10, "") || c.role != "user" {
		t.Errorf("the CSS file made by a new hue is %+v, %t; want the hue's rule alone, for user", c, ok)
	}
}

// isAppError reports whether err is, or wraps, an app.Error: one the
// caller caused or can act on.
func isAppError(err error) bool {
	_, ok := errors.AsType[app.Error](err)
	return ok
}

// TestCSSFileRewritesTheDemotedFirst: of two blogs whose files share a
// name, the one rewritten for more trust than its owner has now is
// rewritten when the file is asked for, whichever row the database would
// find first; the other's file, still its owner's, is served.
func TestCSSFileRewritesTheDemotedFirst(t *testing.T) {
	t.Parallel()
	w := newBlogWorld(t)
	const src = "p { background-image: url(https://img.example/a.png) }"
	tess := w.writer(t, "tess", account.RoleTrusted)
	troy := w.writer(t, "troy", account.RoleTrusted)
	for _, bw := range []blogWriter{tess, troy} {
		if err := w.blogs.SaveCSS(t.Context(), w.sess(t, bw), bw.blog.PublicID, src); err != nil {
			t.Fatalf("SaveCSS: %v", err)
		}
	}
	tessID := blogRows(t, w.signupWorld, tess.acct.ID)[0].id
	troyID := blogRows(t, w.signupWorld, troy.acct.ID)[0].id
	shared, _ := cssOf(t, w.signupWorld, tessID)
	if c, _ := cssOf(t, w.signupWorld, troyID); c.hash != shared.hash {
		t.Fatalf("the two files are named %s and %s, want one name", shared.hash, c.hash)
	}
	// The later blog's owner is demoted: the earlier row is the one an
	// index on the name finds first.
	exec(t, w.s, `UPDATE users SET role = 'user' WHERE id = ?`, troy.acct.ID)
	file, found, err := w.blogs.CSSFile(t.Context(), shared.hash)
	if err != nil || !found || file != ".blog-area{--accent-hue:250}"+shared.rewritten {
		t.Errorf("the shared file = %q, %t, %v; want tess's, still hers, served", file, found, err)
	}
	if c, _ := cssOf(t, w.signupWorld, troyID); strings.Contains(c.rewritten, "url(") || c.role != "user" {
		t.Errorf("troy's CSS after the file was asked for is %+v, want it rewritten for the safe set", c)
	}
}

// TestBlogStoreFailuresAreErrors: each Blogs method whose database fails,
// as a table hidden or a write refused makes it, returns an error that is
// none of app's refusals, which a transport answers as the server's fault.
func TestBlogStoreFailuresAreErrors(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	hide := func(table string) string { return `ALTER TABLE ` + table + ` RENAME TO ` + table + `_gone` }
	refuse := func(kind, table string) string {
		return `CREATE TRIGGER refuse_it BEFORE ` + kind + ` ON ` + table + ` BEGIN SELECT RAISE(ABORT, 'refused'); END`
	}
	type call func(w *blogWorld, s app.Session, notes account.PublicID) error
	list := func(w *blogWorld, s app.Session, _ account.PublicID) error {
		return second(w.blogs.List(t.Context(), s))
	}
	get := func(w *blogWorld, s app.Session, id account.PublicID) error {
		return second(w.blogs.Get(t.Context(), s, id))
	}
	mk := func(w *blogWorld, s app.Session, _ account.PublicID) error {
		return second(w.blogs.Make(t.Context(), s, "diary"))
	}
	save := func(w *blogWorld, s app.Session, id account.PublicID) error {
		return w.blogs.SaveSettings(t.Context(), s, id, validForm())
	}
	css := func(w *blogWorld, s app.Session, id account.PublicID) error {
		return w.blogs.SaveCSS(t.Context(), s, id, "p { color: red }")
	}
	del := func(w *blogWorld, s app.Session, id account.PublicID) error {
		return w.blogs.Delete(t.Context(), s, id, "notes")
	}
	for name, tc := range map[string]struct {
		breaks string
		call   call
	}{
		"List, the blogs":              {hide("blogs"), list},
		"List, the posts":              {hide("posts"), list},
		"Get, the CSS":                 {hide("blog_css"), get},
		"Get, the posts":               {hide("posts"), get},
		"Make, the site's settings":    {hide("site_settings"), mk},
		"Make, the names":              {hide("username_tombstones"), mk},
		"Make, the embed hosts":        {hide("embed_hosts"), mk},
		"Make, the blog":               {refuse("INSERT", "blogs"), mk},
		"Make, its CSS":                {refuse("INSERT", "blog_css"), mk},
		"SaveSettings, the embeds":     {hide("embed_hosts"), save},
		"SaveSettings, the blog":       {refuse("UPDATE", "blogs"), save},
		"SaveSettings, the CSS file":   {hide("blog_css"), save},
		"SaveCSS, the CSS":             {hide("blog_css"), css},
		"Delete, the blog":             {refuse("DELETE", "blogs"), del},
		"Delete, the name kept":        {refuse("INSERT", "username_tombstones"), del},
		"SaveSettings, the blog's CSS": {refuse("UPDATE", "blog_css"), save},
		"Get, the writer's role":       {hide("users"), get},
		"Make, the writer's role":      {hide("users"), mk},
		"SaveSettings, the role":       {hide("users"), save},
		"SaveCSS, the writer's role":   {hide("users"), css},
		"CSSFile, the CSS": {hide("blog_css"), func(w *blogWorld, _ app.Session, _ account.PublicID) error {
			_, _, err := w.blogs.CSSFile(t.Context(), strings.Repeat("a", 64))
			return err
		}},
	} {
		t.Run(name, func(t *testing.T) {
			w := newBlogWorld(t)
			alice := w.writer(t, "alice", account.RoleUser)
			w.perAccount(t, "3")
			notes, err := w.blogs.Make(t.Context(), w.sess(t, alice), "notes")
			if err != nil {
				t.Fatalf("Make: %v", err)
			}
			if err := w.blogs.SaveCSS(t.Context(), w.sess(t, alice), notes.PublicID, "a { color: blue }"); err != nil {
				t.Fatal(err)
			}
			sess := w.sess(t, alice)
			exec(t, w.s, tc.breaks)
			err = tc.call(w, sess, notes.PublicID)
			if err == nil || isAppError(err) {
				t.Errorf("%s with its database failing = %v, want an error that is none of app's refusals", name, err)
			}
		})
	}
}

// TestPostReadStoreFailuresAreErrors: reading a blog's posts, a post, or a
// post's preview, whose database fails as a table hidden makes it, returns
// an error that is none of app's refusals.
func TestPostReadStoreFailuresAreErrors(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	for name, tc := range map[string]struct {
		table string
		call  func(w *postWorld, s app.Session, b, p account.PublicID) error
	}{
		"ListBlog, the revisions": {"revisions", func(w *postWorld, s app.Session, b, _ account.PublicID) error {
			return second(w.posts.ListBlog(t.Context(), s, b, app.GroupPages{}))
		}},
		"ListBlog, the posts": {"posts", func(w *postWorld, s app.Session, b, _ account.PublicID) error {
			return second(w.posts.ListBlog(t.Context(), s, b, app.GroupPages{}))
		}},
		"Get, the revisions": {"revisions", func(w *postWorld, s app.Session, _, p account.PublicID) error {
			return second(w.posts.Get(t.Context(), s, p))
		}},
		"Preview, the working renders": {"working_renders", func(w *postWorld, s app.Session, _, p account.PublicID) error {
			return second(w.posts.Preview(t.Context(), s, p))
		}},
		"Preview, the blog's CSS": {"blog_css", func(w *postWorld, s app.Session, _, p account.PublicID) error {
			return second(w.posts.Preview(t.Context(), s, p))
		}},
		"Preview, users": {"users", func(w *postWorld, s app.Session, _, p account.PublicID) error {
			return second(w.posts.Preview(t.Context(), s, p))
		}},
		"Preview, posts": {"posts", func(w *postWorld, s app.Session, _, p account.PublicID) error {
			return second(w.posts.Preview(t.Context(), s, p))
		}},
		"Preview, blogs": {"blogs", func(w *postWorld, s app.Session, _, p account.PublicID) error {
			return second(w.posts.Preview(t.Context(), s, p))
		}},
		"Preview, revisions": {"revisions", func(w *postWorld, s app.Session, _, p account.PublicID) error {
			return second(w.posts.Preview(t.Context(), s, p))
		}},
		"Get, blogs": {"blogs", func(w *postWorld, s app.Session, _, p account.PublicID) error {
			return second(w.posts.Get(t.Context(), s, p))
		}},
		"ListBlog, blogs": {"blogs", func(w *postWorld, s app.Session, b, _ account.PublicID) error {
			return second(w.posts.ListBlog(t.Context(), s, b, app.GroupPages{}))
		}},
		"Preview, the embed hosts": {"embed_hosts", func(w *postWorld, s app.Session, _, p account.PublicID) error {
			return second(w.posts.Preview(t.Context(), s, p))
		}},
	} {
		t.Run(name, func(t *testing.T) {
			w := newPostWorld(t)
			alice := w.writer(t, "alice", account.RoleUser)
			id := w.create(t, alice, titled("Hello", "x"), app.HowPublish)
			sess := w.sess(t, alice)
			exec(t, w.s, `ALTER TABLE `+tc.table+` RENAME TO `+tc.table+`_gone`)
			if err := tc.call(w, sess, alice.blog.PublicID, id); err == nil || isAppError(err) {
				t.Errorf("%s with its database failing = %v, want an error that is none of app's refusals", name, err)
			}
		})
	}
}

// TestPreviewNeedsItsMakingAndAFullSession: the zero Posts previews
// nothing, a shared preview included; a session that may only set up how
// its account signs in previews nothing either.
func TestPreviewNeedsItsMakingAndAFullSession(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, titled("Hello", "x"), app.HowSave)
	var zero app.Posts
	if _, err := zero.Preview(t.Context(), w.sess(t, alice), id); err == nil || isAppError(err) {
		t.Errorf("the zero Posts' Preview = %v, want an error that is none of app's refusals", err)
	}
	if _, err := zero.SharedPreview(t.Context(), auth.Token{}); err == nil || isAppError(err) {
		t.Errorf("the zero Posts' SharedPreview = %v, want an error that is none of app's refusals", err)
	}
	enrolling := loaded(t, w.sessions, renewWith(t, w.sessions, alice.acct.ID, auth.MethodEnrolment, firefoxOnMac).Value,
		"alice's enrolment session")
	if _, err := w.posts.Preview(t.Context(), enrolling, id); !isAppError(err) {
		t.Errorf("Preview with an enrolment session = %v, want one of app's refusals", err)
	}
}

// TestSaveSettingsDrawsBeforeItsTransaction: a settings save draws the
// blog's texts before its write transaction, as highlighting may take a
// second; a writer's role changed between keeps the texts stamped as
// drawn, for the role they were drawn for, and queues the job that draws
// the blog again, so no page serves them past the serve-time check.
func TestSaveSettingsDrawsBeforeItsTransaction(t *testing.T) {
	t.Parallel()
	w := newBlogWorld(t)
	tess := w.writer(t, "tess", account.RoleTrusted)
	app.SetBlogsAfterDraw(w.blogs, func() {
		exec(t, w.s, `UPDATE users SET role = 'user' WHERE id = ?`, int64(tess.acct.ID))
	})
	form := validForm()
	form.Signature = `With <span style="color: red">love</span>`
	if err := w.blogs.SaveSettings(t.Context(), w.sess(t, tess), tess.blog.PublicID, form); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	var role, stamp, sig string
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT rendered_role, render_stamp, signature_html FROM blogs
		WHERE public_id = ?`, tess.blog.PublicID.String()).Scan(&role, &stamp, &sig); err != nil {
		t.Fatal(err)
	}
	if want := app.BlogTextsStamp(testFingerprint(), render.TrustRich, starterHosts(t)).String(); role != "trusted" ||
		stamp != want || !strings.Contains(sig, "color: red") {
		t.Errorf("the texts are stored for %s, stamped %q: %q; want as drawn, for trusted", role, stamp, sig)
	}
	w.jobs.mu.Lock()
	queued := slices.Clone(w.jobs.args)
	w.jobs.mu.Unlock()
	blogID := int64(count(t, w.s, `SELECT id FROM blogs WHERE public_id = ?`, tess.blog.PublicID.String()))
	if !slices.Contains(queued, river.JobArgs(app.RerenderArgs{Scope: app.RerenderBlog, ID: blogID})) {
		t.Errorf("jobs %+v, want the blog drawn again", queued)
	}
}

// TestMakeSentTwiceAnswersAsTheFirst: Make sent again with the name of a
// blog the account has, as a second click on Make the blog sends it,
// answers with that blog, as the first did, even at the account's limit,
// and makes no other.
func TestMakeSentTwiceAnswersAsTheFirst(t *testing.T) {
	t.Parallel()
	w := newBlogWorld(t)
	w.perAccount(t, "2")
	alice := w.writer(t, "alice", account.RoleUser)
	first, err := w.blogs.Make(t.Context(), w.sess(t, alice), "notes")
	if err != nil {
		t.Fatalf("Make: %v", err)
	}
	again, err := w.blogs.Make(t.Context(), w.sess(t, alice), " Notes ")
	if err != nil || again.PublicID != first.PublicID {
		t.Errorf("Make sent again = %s, %v; want the first, %s", again.PublicID, err, first.PublicID)
	}
	if n := count(t, w.s, `SELECT count(*) FROM blogs WHERE user_id = ?`, int64(alice.acct.ID)); n != 2 {
		t.Errorf("the account has %d blogs, want 2", n)
	}
	// Another account's blog, or a name its own blogs never had, is still
	// taken.
	bob := w.writer(t, "bob", account.RoleUser)
	_, err = w.blogs.Make(t.Context(), w.sess(t, bob), "notes")
	wantInvalid(t, err, app.FieldBlogName, app.Taken)
}
