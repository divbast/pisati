// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/admin"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/site"
)

// panelWorld is a post world with the admin panel's reads, on a site in
// the mode the panel is given.
type panelWorld struct {
	*postWorld
	panel *app.Panel
}

// newPanelWorld returns a panel world whose panel serves a site in mode
// m.
func newPanelWorld(t *testing.T, m site.Mode) *panelWorld {
	t.Helper()
	w := &panelWorld{postWorld: newPostWorld(t)}
	var err error
	if w.panel, err = app.NewPanel(app.PanelDeps{Store: w.s, Clock: w.now, Keyring: w.keys, Ways: w.ways, Mode: m}); err != nil {
		t.Fatalf("NewPanel: %v", err)
	}
	return w
}

// signedIn returns a session, signed in with m now, of a new active
// account name of role r.
func (w *panelWorld) signedIn(t *testing.T, name string, r account.Role, m auth.Method) app.Session {
	t.Helper()
	a := w.account(t, name, r, account.StateActive)
	return loaded(t, w.sessions, renewWith(t, w.sessions, a.ID, m, firefoxOnMac).Value, "the session of "+name)
}

// blogID returns the row of the blog b.
func blogID(b blogWriter) int64 {
	return int64(b.blog.ID)
}

func TestEnter(t *testing.T) {
	t.Parallel()
	w := newPanelWorld(t, site.ModeMulti)
	ctx := t.Context()
	for name, c := range map[string]struct {
		role account.Role
		want account.Role
	}{
		"olivia": {account.RoleOwner, account.RoleOwner},
		"ada":    {account.RoleAdmin, account.RoleAdmin},
	} {
		got, err := w.panel.Enter(ctx, w.signedIn(t, name, c.role, auth.MethodPasskey))
		if err != nil || got.Role != c.want || got.Username.String() != name || got.Mode != site.ModeMulti || got.ID == 0 {
			t.Errorf("Enter by %s = %+v, %v", name, got, err)
		}
	}
	tia := w.signedIn(t, "tia", account.RoleTrusted, auth.MethodPasskey)
	uma := w.signedIn(t, "uma", account.RoleUser, auth.MethodPasskey)
	// A password alone signs an admin in to set up a second factor only.
	enrolling := w.signedIn(t, "eve", account.RoleAdmin, auth.MethodPassword)
	off := w.signedIn(t, "otto", account.RoleAdmin, auth.MethodPasskey)
	if err := w.accounts.Disable(ctx, app.ByOperator{}, off.Account().Username); err != nil {
		t.Fatal(err)
	}
	for name, s := range map[string]app.Session{
		"no session": {}, "a trusted account": tia, "a user": uma, "an admin setting up": enrolling, "an admin turned off": off,
	} {
		if _, err := w.panel.Enter(ctx, s); !isNotFound(err) {
			t.Errorf("Enter by %s: %v, want *app.NotFoundError", name, err)
		}
	}
	stale := w.signedIn(t, "stan", account.RoleAdmin, auth.MethodPasskey)
	w.clock.set(w.now().Add(auth.StepUpWindow + time.Second))
	if _, err := w.panel.Enter(ctx, stale); !isStepUpRequired(err) {
		t.Errorf("Enter by a stale admin: %v, want *app.StepUpRequiredError", err)
	}
	if _, err := w.panel.Enter(ctx, uma); !isNotFound(err) {
		t.Errorf("Enter by a stale user: %v, want *app.NotFoundError", err)
	}
}

func TestOverviewCounts(t *testing.T) {
	t.Parallel()
	w := newPanelWorld(t, site.ModeMulti)
	ctx := t.Context()
	ada := w.signedIn(t, "ada", account.RoleAdmin, auth.MethodPasskey)
	alice := w.writer(t, "alice", account.RoleUser)
	w.create(t, alice, text("one"), app.HowPublish)
	w.create(t, alice, text("two"), app.HowPublish)
	w.create(t, alice, text("draft"), app.HowSave)
	w.account(t, "pam", account.RoleUser, account.StatePending)
	for _, state := range []string{"open", "open", "closed"} {
		exec(t, w.s, `INSERT INTO fed_reports (public_id, blog_id, host, state, made_at, closed_at)
			VALUES (?, ?, 'social.example', ?, 1, CASE ? WHEN 'closed' THEN 2 END)`,
			newPublicID(t).String(), blogID(alice), state, state)
	}
	exec(t, w.s, `INSERT INTO remote_hosts (host, failing_since, failing_days, last_failed_day) VALUES
		('late.example', 9000, 1, 1), ('early.example', 5000, 2, 1)`)
	exec(t, w.s, `INSERT INTO remote_hosts (host, delivered_at) VALUES ('fine.example', 1)`)
	got, err := w.panel.Overview(ctx, ada)
	want := app.Overview{
		Signups: 1, OpenReports: 2, Accounts: 3, Blogs: 1, Published: 2, FailingTotal: 2,
		FailingSince: time.UnixMilli(5000).UTC(),
	}
	if err != nil || got != want {
		t.Errorf("Overview = %+v, %v; want %+v", got, err, want)
	}
}

func TestAccountFilter(t *testing.T) {
	t.Parallel()
	w := newPanelWorld(t, site.ModeMulti)
	ctx := t.Context()
	ada := w.signedIn(t, "ada", account.RoleAdmin, auth.MethodPasskey)
	w.account(t, "bea", account.RoleAdmin, account.StateDisabled)
	w.account(t, "cal", account.RoleUser, account.StateDisabled)
	w.account(t, "dot", account.RoleUser, account.StateActive)
	names := func(f app.AccountFilter, after string) []string {
		t.Helper()
		rows, err := w.panel.Accounts(ctx, ada, f, after)
		if err != nil {
			t.Fatalf("Accounts(%+v, %q): %v", f, after, err)
		}
		var out []string
		for _, r := range rows {
			out = append(out, r.Username.String()+" "+r.Role.String()+" "+r.State.String())
		}
		return out
	}
	for _, c := range []struct {
		f     app.AccountFilter
		after string
		want  []string
	}{
		{app.AccountFilter{}, "", []string{"ada admin active", "bea admin disabled", "cal user disabled", "dot user active"}},
		{app.AccountFilter{}, "bea", []string{"cal user disabled", "dot user active"}},
		{app.AccountFilter{Role: account.RoleAdmin}, "", []string{"ada admin active", "bea admin disabled"}},
		{app.AccountFilter{State: account.StateDisabled}, "", []string{"bea admin disabled", "cal user disabled"}},
		{app.AccountFilter{Role: account.RoleUser, State: account.StateActive}, "", []string{"dot user active"}},
	} {
		if got := names(c.f, c.after); !slices.Equal(got, c.want) {
			t.Errorf("Accounts(%+v, %q) = %q, want %q", c.f, c.after, got, c.want)
		}
	}
	if _, err := w.panel.Accounts(ctx, ada, app.AccountFilter{Role: 9}, ""); err == nil || isNotFound(err) {
		t.Errorf("Accounts with a role that is none: %v, want an error", err)
	}
}

// panelSQL matches a query of the panel in a query file, by its name,
// and its text up to the next query.
var panelSQL = regexp.MustCompile(`(?s)-- name: (Panel\w+) :\w+\n(.*?)(?:\n\n|$)`)

func TestAccountViewShowsNoSessions(t *testing.T) {
	t.Parallel()
	w := newPanelWorld(t, site.ModeMulti)
	ctx := t.Context()
	owner := w.signedIn(t, "olga", account.RoleOwner, auth.MethodPasskey)
	ada := w.signedIn(t, "ada", account.RoleAdmin, auth.MethodPasskey)
	uma := w.writer(t, "uma", account.RoleUser)
	exec(t, w.s, `UPDATE blogs SET title = 'Uma writes', visibility = 'public' WHERE id = ?`, blogID(uma))
	w.mail.address(t, uma.acct.ID, "uma@example.org")
	// A second session and a security log the page never shows.
	renewWith(t, w.sessions, uma.acct.ID, auth.MethodPasswordTOTP, firefoxOnMac)

	got, err := w.panel.Account(ctx, ada, uma.acct.Username)
	if err != nil {
		t.Fatalf("Account: %v", err)
	}
	want := app.AccountView{
		Username: uma.acct.Username, PublicID: uma.acct.PublicID, Role: account.RoleUser, State: account.StateActive,
		Address: "uma@example.org", Confirmed: true, Made: uma.acct.Created, Origin: app.OriginCLI,
		Ways:  []app.SignInWay{app.WayPassword, app.WayAuthenticator},
		Blogs: []app.AdminBlogRow{{Name: uma.blog.Name, Title: "Uma writes", Visibility: blog.VisibilityPublic, Standing: blog.StandingNormal}},
		May:   []admin.Act{admin.ActReport, admin.ActTrust, admin.ActAccount, admin.ActStanding},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Account = %+v\nwant %+v", got, want)
	}
	// The acts each may do on an admin's account: the owner all but
	// ActTrust, another admin only close a report.
	for _, c := range []struct {
		by   app.Session
		on   string
		want []admin.Act
	}{
		{owner, "ada", []admin.Act{admin.ActReport, admin.ActAccount, admin.ActStanding, admin.ActAdmins, admin.ActOwnership}},
		{ada, "olga", nil},
		{ada, "ada", nil},
	} {
		v, err := w.panel.Account(ctx, c.by, username(t, c.on))
		if err != nil || !slices.Equal(v.May, c.want) {
			t.Errorf("Account(%s) by %s: May = %v, %v; want %v", c.on, c.by.Account().Username, v.May, err, c.want)
		}
	}
	// With no confirmed address: a change that waits to add one shows it
	// unconfirmed; one that waits to remove one shows none.
	for name, c := range map[string]struct {
		kind      string
		address   string
		confirmed bool
	}{
		"ann": {"add", "ann@example.org", false},
		"rex": {"remove", "", false},
	} {
		a := w.account(t, name, account.RoleUser, account.StateActive)
		id := int64(a.ID) * 100
		var sealed, lookup any
		if c.kind == "add" {
			sealed, lookup = w.mail.seal(t, c.address, app.NewAddressField(), id), bytes.Repeat([]byte{1}, 32)
		}
		exec(t, w.s, `INSERT INTO address_changes (id, public_id, user_id, kind, new_address, new_lookup, old_address,
			created_at, confirm_by, report_by) VALUES (?, ?, ?, ?, ?, ?, CASE ? WHEN 'remove' THEN x'00' END, 1, ?, ?)`,
			id, newPublicID(t).String(), a.ID, c.kind, sealed, lookup, c.kind, ms(w.now().Add(time.Hour)),
			ms(w.now().Add(time.Hour)))
		v, err := w.panel.Account(ctx, ada, a.Username)
		if err != nil || v.Address != c.address || v.Confirmed != c.confirmed {
			t.Errorf("Account(%s) with a pending %s: address %q, confirmed %t, %v; want %q, %t", name, c.kind, v.Address,
				v.Confirmed, err, c.address, c.confirmed)
		}
	}
	if _, err := w.panel.Account(ctx, ada, username(t, "nobody-here")); !isNotFound(err) {
		t.Errorf("Account of no account: %v, want *app.NotFoundError", err)
	}

	// The type holds no field of sessions, browsers or the security log,
	// and no query of the panel reads their tables.
	var fields []string
	for f := range reflect.TypeFor[app.AccountView]().Fields() {
		fields = append(fields, f.Name)
	}
	if want := []string{
		"Username", "PublicID", "Role", "State", "Address", "Confirmed", "Made", "Origin", "Ways", "Blogs", "BlogsHeld", "May",
	}; !slices.Equal(fields, want) {
		t.Errorf("AccountView's fields are %q, want %q", fields, want)
	}
	text, err := fs.ReadFile(os.DirFS(filepath.Join("..", "store", "queries")), "admin.sql")
	if err != nil {
		t.Fatal(err)
	}
	queries := panelSQL.FindAllStringSubmatch(string(text), -1)
	if len(queries) == 0 {
		t.Fatal("admin.sql holds no query of the panel")
	}
	for _, q := range queries {
		for line := range strings.Lines(q[2]) {
			if strings.HasPrefix(line, "--") {
				continue
			}
			for _, table := range []string{"sessions", "security_events", "device_cookies", "notice_dismissals"} {
				if strings.Contains(line, table) {
					t.Errorf("%s reads %s: %s", q[1], table, line)
				}
			}
		}
	}
}

func TestPrivateBlogCountsOnly(t *testing.T) {
	t.Parallel()
	w := newPanelWorld(t, site.ModeMulti)
	ctx := t.Context()
	ada := w.signedIn(t, "ada", account.RoleAdmin, auth.MethodPasskey)
	tomorrow := w.now().Add(24 * time.Hour).UTC().Format("2006-01-02T15:04")
	pia, ron := w.writer(t, "pia", account.RoleUser), w.writer(t, "ron", account.RoleUser)
	w.create(t, pia, titled("Shown", "one"), app.HowPublish)
	w.create(t, pia, titled("Draft", "two"), app.HowSave)
	later := titled("Later", "three")
	later.Date = formDate(tomorrow)
	w.create(t, pia, later, app.HowPublish)
	older := w.create(t, ron, titled("Older", "four"), app.HowPublish)
	newer := w.create(t, ron, titled("Newer", "five"), app.HowPublish)
	exec(t, w.s, `UPDATE blogs SET title = 'Secret', visibility = 'private' WHERE id = ?`, blogID(pia))
	exec(t, w.s, `UPDATE blogs SET title = 'Open', visibility = 'public' WHERE id = ?`, blogID(ron))

	rows, err := w.panel.Blogs(ctx, ada, "")
	want := []app.AdminBlogRow{
		{Name: pia.blog.Name, Visibility: blog.VisibilityPrivate, Standing: blog.StandingNormal, Published: 1, Drafts: 1, Scheduled: 1},
		{Name: ron.blog.Name, Title: "Open", Visibility: blog.VisibilityPublic, Standing: blog.StandingNormal, Published: 2},
	}
	if err != nil || !slices.Equal(rows, want) {
		t.Fatalf("Blogs = %+v, %v; want %+v", rows, err, want)
	}
	if rows[0].Unreadable() != 3 || rows[1].Unreadable() != 0 {
		t.Errorf("Unreadable = %d and %d, want 3 for the private blog and 0", rows[0].Unreadable(), rows[1].Unreadable())
	}
	private, err := w.panel.Blog(ctx, ada, pia.blog.Name, 0)
	if err != nil || private.Row != want[0] || len(private.Posts) != 0 || private.Next != 0 || private.Owner != pia.acct.Username {
		t.Errorf("Blog(private) = %+v, %v; want counts, its writer and no posts", private, err)
	}
	open, err := w.panel.Blog(ctx, ada, ron.blog.Name, 0)
	wantPosts := []app.PostRef{{ID: newer, Title: "Newer", Readable: true}, {ID: older, Title: "Older", Readable: true}}
	if err != nil || open.Row != want[1] || !slices.Equal(open.Posts, wantPosts) || open.Next != 0 {
		t.Errorf("Blog(public) = %+v, %v; want its two published posts, the newest first", open, err)
	}
	if _, err := w.panel.Blog(ctx, ada, blogName(t, "nothing"), 0); !isNotFound(err) {
		t.Errorf("Blog of no blog: %v, want *app.NotFoundError", err)
	}
}

func TestPostShowsPublishedTextOnly(t *testing.T) {
	t.Parallel()
	w := newPanelWorld(t, site.ModeMulti)
	ctx := t.Context()
	ada := w.signedIn(t, "ada", account.RoleAdmin, auth.MethodPasskey)
	alice, bob := w.writer(t, "alice", account.RoleUser), w.writer(t, "bob", account.RoleUser)
	edited := w.create(t, alice, titled("Hello", "The published words."), app.HowPublish)
	w.saved(t, alice, edited, 1, titled("Changed", "The newer saved words."), app.HowSave)
	draft := w.create(t, alice, titled("Draft", "Words for nobody."), app.HowSave)
	hidden := w.create(t, bob, titled("Private", "Private words."), app.HowPublish)
	exec(t, w.s, `UPDATE blogs SET visibility = 'unlisted' WHERE id = ?`, blogID(alice))
	exec(t, w.s, `UPDATE blogs SET visibility = 'private' WHERE id = ?`, blogID(bob))

	got, err := w.panel.Post(ctx, ada, alice.blog.Name, edited)
	if err != nil || got.Title != "Hello" || !strings.Contains(got.Render.Body.String(), "The published words.") ||
		strings.Contains(got.Render.Body.String(), "newer") || got.Blog != (app.BlogRef{Name: alice.blog.Name, PublicID: alice.blog.PublicID}) ||
		got.Published.IsZero() {
		t.Errorf("Post = %+v, %v; want the published text", got, err)
	}
	for name, c := range map[string]struct {
		b  blog.Name
		id account.PublicID
	}{
		"a draft":                   {alice.blog.Name, draft},
		"a private blog's post":     {bob.blog.Name, hidden},
		"a post under another blog": {bob.blog.Name, edited},
		"no post":                   {alice.blog.Name, newPublicID(t)},
	} {
		if _, err := w.panel.Post(ctx, ada, c.b, c.id); !isNotFound(err) {
			t.Errorf("Post of %s: %v, want *app.NotFoundError", name, err)
		}
	}
	exec(t, w.s, `UPDATE blogs SET standing = 'suspended' WHERE id = ?`, blogID(alice))
	if got, err := w.panel.Post(ctx, ada, alice.blog.Name, edited); err != nil || got.Title != "Hello" {
		t.Errorf("Post of a suspended blog's post = %+v, %v; want it shown", got, err)
	}
}

func TestSingleUserLeavesOut(t *testing.T) {
	t.Parallel()
	w := newPanelWorld(t, site.ModeSingle)
	ctx := t.Context()
	owner := w.signedIn(t, "olga", account.RoleOwner, auth.MethodPasskey)
	alice := w.writer(t, "alice", account.RoleUser)
	if a, err := w.panel.Enter(ctx, owner); err != nil || a.Mode != site.ModeSingle {
		t.Errorf("Enter = %+v, %v; want the single mode", a, err)
	}
	if _, err := w.panel.Overview(ctx, owner); err != nil {
		t.Errorf("Overview: %v", err)
	}
	for name, read := range map[string]func() error{
		"Accounts": func() error { return second(w.panel.Accounts(ctx, owner, app.AccountFilter{}, "")) },
		"Account":  func() error { return second(w.panel.Account(ctx, owner, alice.acct.Username)) },
		"Blogs":    func() error { return second(w.panel.Blogs(ctx, owner, "")) },
		"Blog":     func() error { return second(w.panel.Blog(ctx, owner, alice.blog.Name, 0)) },
	} {
		if err := read(); !isNotFound(err) {
			t.Errorf("%s on a single-user site: %v, want *app.NotFoundError", name, err)
		}
	}
}

func TestBlockCount(t *testing.T) {
	t.Parallel()
	w := newPanelWorld(t, site.ModeMulti)
	ada := w.signedIn(t, "ada", account.RoleAdmin, auth.MethodPasskey)
	alice, bob := w.writer(t, "alice", account.RoleUser), w.writer(t, "bob", account.RoleUser)
	one, two := remoteActor(t, w.s, "bad.example", "one"), remoteActor(t, w.s, "bad.example", "two")
	sub := remoteActor(t, w.s, "sub.bad.example", "three")
	other := remoteActor(t, w.s, "notbad.example", "four")
	for _, f := range [][2]int64{
		{blogID(alice), one},
		{blogID(bob), one},
		{blogID(alice), two},
		{blogID(alice), sub},
		{blogID(alice), other},
	} {
		follow(t, w.s, f[0], f[1])
	}
	if n, err := w.panel.BlockCount(t.Context(), ada, domain(t, "bad.example")); err != nil || n != 4 {
		t.Errorf("BlockCount(bad.example) = %d, %v; want 4", n, err)
	}
}
