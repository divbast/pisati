// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/search"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/mailkit"
)

// adminSearchWorld is a reading world with the panel and the admins'
// search on a site in multi mode.
type adminSearchWorld struct {
	*readingWorld
	panel  *panelWorld
	search *app.AdminSearch
	lookup app.MailKeys
}

func newAdminSearchWorld(t *testing.T) *adminSearchWorld {
	t.Helper()
	w := &adminSearchWorld{readingWorld: newReadingWorld(t)}
	p, err := app.NewPanel(app.PanelDeps{
		Store: w.s, Clock: w.now, Keyring: w.keys, Ways: w.ways, Mode: site.ModeMulti,
	})
	if err != nil {
		t.Fatalf("NewPanel: %v", err)
	}
	w.panel = &panelWorld{postWorld: w.postWorld, panel: p}
	s, err := app.NewSearch(app.SearchDeps{Reading: w.reading, Mode: site.ModeMulti})
	if err != nil {
		t.Fatalf("NewSearch: %v", err)
	}
	w.lookup = w.mail.mailKeys(t)
	if w.search, err = app.NewAdminSearch(app.AdminSearchDeps{Panel: p, Search: s, Keys: w.lookup}); err != nil {
		t.Fatalf("NewAdminSearch: %v", err)
	}
	return w
}

// confirmed gives the account user the confirmed address text, with the
// keyed hash the site finds it by.
func (w *adminSearchWorld) confirmed(t *testing.T, user auth.UserID, text string) {
	t.Helper()
	addr, err := mailkit.ParseAddress(text)
	if err != nil {
		t.Fatal(err)
	}
	w.mail.exec(t, `INSERT INTO account_addresses (user_id, address, lookup, confirmed_at) VALUES (?, ?, ?, 1)`, user,
		w.mail.seal(t, text, app.AccountAddressField(), int64(user)), w.lookup.AddressLookup(addr))
}

// accounts returns the usernames Accounts finds for text, for s.
func (w *adminSearchWorld) accounts(t *testing.T, s app.Session, text string) []string {
	t.Helper()
	rows, err := w.search.Accounts(t.Context(), s, text)
	if err != nil {
		t.Fatalf("Accounts(%q): %v", text, err)
	}
	var names []string
	for _, r := range rows {
		names = append(names, r.Username.String())
	}
	return names
}

// blogs returns the names Blogs finds for text, for s.
func (w *adminSearchWorld) blogs(t *testing.T, s app.Session, text string) []string {
	t.Helper()
	rows, err := w.search.Blogs(t.Context(), s, text)
	if err != nil {
		t.Fatalf("Blogs(%q): %v", text, err)
	}
	var names []string
	for _, r := range rows {
		names = append(names, r.Name.String())
	}
	return names
}

// posts returns the titles Posts finds for words, for s.
func (w *adminSearchWorld) posts(t *testing.T, s app.Session, words string) []string {
	t.Helper()
	r, err := w.search.Posts(t.Context(), s, query(t, words), address.PageNumber{})
	if err != nil {
		t.Fatalf("Posts(%q): %v", words, err)
	}
	return hitTitles(r)
}

func TestAccountSearch(t *testing.T) {
	t.Parallel()
	w := newAdminSearchWorld(t)
	root := w.panel.signedIn(t, "zed", account.RoleAdmin, auth.MethodPasskey)
	alice := w.writer(t, "alice", account.RoleUser)
	w.writer(t, "malik", account.RoleUser)
	w.writer(t, "bob", account.RoleUser)
	w.confirmed(t, alice.acct.ID, "Alice.Smith@Example.org")
	for text, want := range map[string][]string{
		"ali":                     {"alice", "malik"},
		"ALI":                     {"alice", "malik"},
		"alice.smith@example.org": {"alice"},
		"ALICE.SMITH@EXAMPLE.ORG": {"alice"},
		"alice.smith@":            nil,
		"alice.smith":             nil,
		"example.org":             nil,
		"someone@example.org":     nil,
		"%":                       nil,
		"a_ice":                   nil,
		"al%":                     nil,
		`\`:                       nil,
		"nobody":                  nil,
		"  ":                      nil,
	} {
		if got := w.accounts(t, root, text); !slices.Equal(got, want) {
			t.Errorf("Accounts(%q) = %v, want %v", text, got, want)
		}
	}
	long := strings.Repeat("a", search.MaxQueryRunes+1)
	if _, err := w.search.Accounts(t.Context(), root, long); !errors.Is(err, search.ErrQueryTooLong) {
		t.Errorf("Accounts of %d characters: %v, want search.ErrQueryTooLong", len(long), err)
	}
	user := w.panel.signedIn(t, "uma", account.RoleUser, auth.MethodPasskey)
	if _, err := w.search.Accounts(t.Context(), user, "ali"); !isNotFound(err) {
		t.Errorf("Accounts for a user who is no admin: %v, want *app.NotFoundError", err)
	}
	// Who is no admin learns nothing, not even that the text is too long.
	if _, err := w.search.Accounts(t.Context(), user, long); !isNotFound(err) {
		t.Errorf("Accounts of %d characters for a user who is no admin: %v, want *app.NotFoundError", len(long), err)
	}
	if _, err := w.search.Blogs(t.Context(), user, long); !isNotFound(err) {
		t.Errorf("Blogs of %d characters for a user who is no admin: %v, want *app.NotFoundError", len(long), err)
	}
}

func TestBlogSearchPrivateTitle(t *testing.T) {
	t.Parallel()
	w := newAdminSearchWorld(t)
	root := w.panel.signedIn(t, "zed", account.RoleAdmin, auth.MethodPasskey)
	open, shut := w.writer(t, "opal", account.RoleUser), w.writer(t, "shut", account.RoleUser)
	exec(t, w.s, `UPDATE blogs SET title = 'Saffron kitchen', visibility = 'public' WHERE id = ?`, blogID(open))
	exec(t, w.s, `UPDATE blogs SET title = 'Hidden saffron', visibility = 'private' WHERE id = ?`, blogID(shut))
	exec(t, w.s, `UPDATE blogs SET standing = 'suspended' WHERE id = ?`, blogID(open))
	for text, want := range map[string][]string{
		"SAFFRON":                   {open.blog.Name.String()},
		"hidden":                    nil,
		"kitchen":                   {open.blog.Name.String()},
		"100%":                      nil,
		"s_ffron":                   nil,
		shut.blog.Name.String()[:3]: {shut.blog.Name.String()},
	} {
		if got := w.blogs(t, root, text); !slices.Equal(got, want) {
			t.Errorf("Blogs(%q) = %v, want %v", text, got, want)
		}
	}
	rows, err := w.search.Blogs(t.Context(), root, shut.blog.Name.String())
	if err != nil || len(rows) != 1 || rows[0].Title != "" || rows[0].Visibility != blog.VisibilityPrivate {
		t.Errorf("Blogs by a private blog's name = %+v, %v; want the row with no title", rows, err)
	}
}

func TestPostSearchPublishedOnly(t *testing.T) {
	t.Parallel()
	w := newAdminSearchWorld(t)
	root := w.panel.signedIn(t, "zed", account.RoleAdmin, auth.MethodPasskey)
	open, shut := w.writer(t, "opal", account.RoleUser), w.writer(t, "shut", account.RoleUser)
	exec(t, w.s, `UPDATE blogs SET visibility = 'public' WHERE id = ?`, blogID(open))
	exec(t, w.s, `UPDATE blogs SET visibility = 'private' WHERE id = ?`, blogID(shut))
	tomorrow := w.now().Add(24 * time.Hour).UTC().Format("2006-01-02T15:04")
	w.create(t, open, titled("Shown", "alpha"), app.HowPublish)
	w.create(t, open, titled("Draft", "bravo"), app.HowSave)
	later := titled("Later", "charlie")
	later.Date = formDate(tomorrow)
	w.create(t, open, later, app.HowPublish)
	edited := w.create(t, open, titled("Edited", "delta"), app.HowPublish)
	w.saved(t, open, edited, 1, titled("Edited", "echo"), app.HowPublish)
	w.create(t, shut, titled("Private", "foxtrot"), app.HowPublish)
	for words, want := range map[string][]string{
		"alpha": {"Shown"}, "echo": {"Edited"}, "bravo": nil, "charlie": nil, "delta": nil, "foxtrot": nil,
	} {
		if got := w.posts(t, root, words); !slices.Equal(got, want) {
			t.Errorf("Posts(%q) = %v, want %v", words, got, want)
		}
	}
}

func TestPostSearchSuspendedAndTurnedOff(t *testing.T) {
	t.Parallel()
	w := newAdminSearchWorld(t)
	root := w.panel.signedIn(t, "zed", account.RoleAdmin, auth.MethodPasskey)
	held, off := w.writer(t, "held", account.RoleUser), w.writer(t, "off", account.RoleUser)
	w.create(t, held, titled("Held", "alpha"), app.HowPublish)
	w.create(t, off, titled("Off", "alpha"), app.HowPublish)
	exec(t, w.s, `UPDATE blogs SET standing = 'suspended' WHERE id = ?`, blogID(held))
	exec(t, w.s, `UPDATE users SET state = 'disabled' WHERE id = ?`, off.acct.ID)
	got := w.posts(t, root, "alpha")
	slices.Sort(got)
	if !slices.Equal(got, []string{"Held", "Off"}) {
		t.Errorf("Posts(alpha) = %v, want the posts of the suspended blog and of the turned-off writer", got)
	}
	user := w.panel.signedIn(t, "uma", account.RoleUser, auth.MethodPasskey)
	if _, err := w.search.Posts(t.Context(), user, query(t, "alpha"), address.PageNumber{}); !isNotFound(err) {
		t.Errorf("Posts for a user who is no admin: %v, want *app.NotFoundError", err)
	}
}
