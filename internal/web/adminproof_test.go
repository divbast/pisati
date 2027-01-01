// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"golang.org/x/net/html"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/admin"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/gophersite"
	"github.com/pisati-platform/pisati/internal/core/post"
	sitecfg "github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/gopher"
	"github.com/pisati-platform/pisati/internal/gopherview"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// actWords are the acts as testdata/may.txt spells them.
var actWords = map[admin.Act]string{
	admin.ActRead: "read", admin.ActSettings: "settings", admin.ActSignups: "signups", admin.ActInvites: "invites",
	admin.ActMessage: "message", admin.ActReport: "report", admin.ActTrust: "trust", admin.ActAccount: "account",
	admin.ActStanding: "standing", admin.ActAdmins: "admins", admin.ActOwnership: "ownership",
}

// mayAnswers returns the answers of the core's table of who may do what,
// by its line's first four fields joined by spaces: act, asker, thing
// acted on and self.
func mayAnswers(t *testing.T) map[string]string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "core", "admin", "testdata", "may.txt"))
	if err != nil {
		t.Fatalf("read the table: %v", err)
	}
	out := map[string]string{}
	for line := range strings.Lines(string(b)) {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Fields(line)
		if len(f) < 5 {
			t.Fatalf("the table's line %q has %d fields", line, len(f))
		}
		out[strings.Join(f[:4], " ")] = f[4]
	}
	return out
}

// proofCase is one change sent to the panel: the site, the account that
// sends it, and the account it is made to, the zero blogWriter for a
// change of the site; with the report or invite its preparation made.
type proofCase struct {
	p      *pisati
	by     blogWriter
	target blogWriter
	report account.PublicID
	invite account.PublicID
	// was is the target's role before the change.
	was account.Role
}

// panelChange is one of the panel's changes: its form's route, as
// Site.Patterns spells it, the history entry it leaves, and the act it is,
// made to an account of the role on, or the site.
type panelChange struct {
	name, pattern string
	kind          admin.Kind
	act           func(on account.Role) admin.Act
	// onAccount is whether the change is made to an account, the target.
	onAccount bool
	// skip reports the targets the change cannot be made to, for want of
	// a state to start from; nil for none.
	skip func(on account.Role, self bool) bool
	path func(c *proofCase) string
	// form is what the form posts; nil for nothing.
	form func(c *proofCase) url.Values
	// prepare puts the site in the state the change starts from; nil for
	// none.
	prepare func(c *proofCase)
	// made reports whether the change shows in the site's state.
	made func(c *proofCase) bool
}

// send posts ch's form as c.by, from the page it posts to.
func (ch panelChange) send(c *proofCase) *httptest.ResponseRecorder {
	form := url.Values{}
	if ch.form != nil {
		form = ch.form(c)
	}
	return c.p.adminPost(ch.path(c), ch.path(c), form, c.by.cookie)
}

// always returns act, whatever the role.
func always(act admin.Act) func(account.Role) admin.Act {
	return func(account.Role) admin.Act { return act }
}

// fixed returns path, whatever the case.
func fixed(path string) func(*proofCase) string {
	return func(*proofCase) string { return path }
}

// counts returns whether query, given args, counts n rows on c's site.
func counts(n int, query string, args ...any) func(*proofCase) bool {
	return func(c *proofCase) bool { return c.p.count(query, args...) == n }
}

// accountChanges are the panel's changes made to an account: every one
// but those of its role, which roleChanges makes.
func accountChanges() []panelChange {
	of := func(what string) func(*proofCase) string {
		return func(c *proofCase) string { return "/admin/accounts/" + c.target.acct.Username.String() + what }
	}
	inState := func(st account.State) func(*proofCase) bool {
		return func(c *proofCase) bool {
			_, got, _ := c.p.stateOf(c.target.acct.Username.String())
			return got == st
		}
	}
	report := func(c *proofCase) { c.report = c.p.report(c.target, "social.example", "Spam.") }
	reportIn := func(state string) func(*proofCase) bool {
		return func(c *proofCase) bool {
			return c.p.count(`SELECT count(*) FROM fed_reports WHERE public_id = ? AND state = ?`, c.report.String(), state) == 1
		}
	}
	reportPath := func(what string) func(*proofCase) string {
		return func(c *proofCase) string { return "/admin/reports/" + c.report.String() + what }
	}
	return []panelChange{
		{
			name: "disable", pattern: "POST /admin/accounts/{username}/disable", kind: admin.KindAccountDisabled,
			act: always(admin.ActAccount), path: of("/disable"), made: inState(account.StateDisabled),
		},
		{
			// The owner can't be turned off, nor can an asker who is off
			// send the form: neither has a state to turn on from.
			name: "enable", pattern: "POST /admin/accounts/{username}/enable", kind: admin.KindAccountEnabled,
			act: always(admin.ActAccount), path: of("/enable"), made: inState(account.StateActive),
			skip: func(on account.Role, self bool) bool { return self || on == account.RoleOwner },
			prepare: func(c *proofCase) {
				if err := c.p.accounts.Disable(c.p.t.Context(), app.ByOperator{}, c.target.acct.Username); err != nil {
					c.p.t.Fatalf("Disable: %v", err)
				}
			},
		},
		{
			name: "signout", pattern: "POST /admin/accounts/{username}/signout", kind: admin.KindSignedOut,
			act: always(admin.ActAccount), path: of("/signout"),
			made: func(c *proofCase) bool { return !c.p.loads(c.target.cookie.Value) },
		},
		{
			name: "allow-blogs", pattern: "POST /admin/accounts/{username}/allow-blogs", kind: admin.KindBlogsAllowed,
			act: always(admin.ActAccount), path: of("/allow-blogs"),
			prepare: func(c *proofCase) { c.p.exec(`UPDATE users SET blogs_held = 1 WHERE id = ?`, c.target.acct.ID) },
			made: func(c *proofCase) bool {
				return c.p.count(`SELECT count(*) FROM users WHERE id = ? AND blogs_held = 0`, c.target.acct.ID) == 1
			},
		},
		{
			name: "delete", pattern: "POST /admin/accounts/{username}/delete", kind: admin.KindAccountDeleted,
			act: always(admin.ActAccount), path: of("/delete"),
			form: func(c *proofCase) url.Values { return url.Values{"username": {c.target.acct.Username.String()}} },
			made: func(c *proofCase) bool {
				_, _, ok := c.p.stateOf(c.target.acct.Username.String())
				return !ok
			},
		},
		{
			name: "ownership", pattern: "POST /admin/ownership", kind: admin.KindOwnershipMoved,
			act: always(admin.ActOwnership), path: fixed("/admin/ownership"),
			form: func(c *proofCase) url.Values { return url.Values{"username": {c.target.acct.Username.String()}} },
			made: func(c *proofCase) bool {
				r, _, _ := c.p.stateOf(c.target.acct.Username.String())
				return c.was != account.RoleOwner && r == account.RoleOwner
			},
		},
		{
			name: "standing", pattern: "POST /admin/blogs/{name}/standing", kind: admin.KindBlogStanding,
			act:  always(admin.ActStanding),
			path: func(c *proofCase) string { return "/admin/blogs/" + c.target.blog.Name.String() + "/standing" },
			form: func(*proofCase) url.Values { return url.Values{"standing": {"hidden"}} },
			made: func(c *proofCase) bool {
				return c.p.count(`SELECT count(*) FROM blogs WHERE id = ? AND standing = 'hidden'`, int64(c.target.blog.ID)) == 1
			},
		},
		{
			name: "close", pattern: "POST /admin/reports/{id}/close", kind: admin.KindReportClosed,
			act: always(admin.ActReport), path: reportPath("/close"), prepare: report, made: reportIn("closed"),
		},
		{
			name: "reopen", pattern: "POST /admin/reports/{id}/reopen", kind: admin.KindReportReopened,
			act: always(admin.ActReport), path: reportPath("/reopen"), made: reportIn("open"),
			prepare: func(c *proofCase) {
				report(c)
				if err := c.p.adminReports.Close(c.p.t.Context(), app.ByOperator{}, c.report); err != nil {
					c.p.t.Fatalf("Close: %v", err)
				}
			},
		},
	}
}

// roleChanges are the changes of an account's role, to each role the
// panel offers: trust between trusted and user, and admins to or from an
// admin's role or the owner's. A role the account has already changes
// nothing.
func roleChanges() []panelChange {
	var out []panelChange
	for _, to := range []account.Role{account.RoleUser, account.RoleTrusted, account.RoleAdmin} {
		out = append(out, panelChange{
			name: "role to " + to.String(), pattern: "POST /admin/accounts/{username}/role", kind: admin.KindRoleChanged,
			act: func(on account.Role) admin.Act {
				if on.Privileged() || to.Privileged() {
					return admin.ActAdmins
				}
				return admin.ActTrust
			},
			skip: func(on account.Role, _ bool) bool { return on == to },
			path: func(c *proofCase) string { return "/admin/accounts/" + c.target.acct.Username.String() + "/role" },
			form: func(*proofCase) url.Values { return url.Values{"role": {to.String()}} },
			made: func(c *proofCase) bool {
				r, _, _ := c.p.stateOf(c.target.acct.Username.String())
				return r == to
			},
		})
	}
	return out
}

// siteChanges are the panel's changes made to the site.
func siteChanges() []panelChange {
	domain := func(path, d string, act func(*proofCase), n int, list string) panelChange {
		return panelChange{
			path: fixed(path), act: always(admin.ActSettings), prepare: act,
			form: func(*proofCase) url.Values { return url.Values{"domain": {d}} },
			made: counts(n, `SELECT count(*) FROM federation_domains WHERE domain = ? AND list = ?`, d, list),
		}
	}
	listed := func(d, list string) func(*proofCase) {
		return func(c *proofCase) {
			c.p.exec(`INSERT INTO federation_domains (domain, list, added_at) VALUES (?, ?, 1)`, d, list)
		}
	}
	embed := func(path, host string, prepare func(*proofCase), n int) panelChange {
		return panelChange{
			path: fixed(path), act: always(admin.ActSettings), prepare: prepare,
			form: func(*proofCase) url.Values { return url.Values{"host": {host}} },
			made: counts(n, `SELECT count(*) FROM embed_hosts WHERE host = ?`, host),
		}
	}
	named := func(ch panelChange, name, pattern string, kind admin.Kind) panelChange {
		ch.name, ch.pattern, ch.kind = name, pattern, kind
		return ch
	}
	return []panelChange{
		{
			name: "settings", pattern: "POST /admin/settings", kind: admin.KindSettingChanged, act: always(admin.ActSettings),
			path: fixed("/admin/settings"), form: func(*proofCase) url.Values { return url.Values{"invites": {"everyone"}} },
			made: func(c *proofCase) bool { return c.p.settingsOf()["invites"] == "everyone" },
		},
		named(embed("/admin/settings/embed-hosts/add", "add.example.net", nil, 1),
			"embed add", "POST /admin/settings/embed-hosts/add", admin.KindEmbedHostAdded),
		named(embed("/admin/settings/embed-hosts/remove", "remove.example.net", func(c *proofCase) {
			c.p.exec(`INSERT INTO embed_hosts (host) VALUES ('remove.example.net')`)
		}, 0), "embed remove", "POST /admin/settings/embed-hosts/remove", admin.KindEmbedHostRemoved),
		named(domain("/admin/federation/block", "block.example", nil, 1, "block"),
			"block", "POST /admin/federation/block", admin.KindServerBlocked),
		named(domain("/admin/federation/unblock", "unblock.example", listed("unblock.example", "block"), 0, "block"),
			"unblock", "POST /admin/federation/unblock", admin.KindServerUnblocked),
		named(domain("/admin/federation/allow", "allow.example", nil, 1, "allow"),
			"allow", "POST /admin/federation/allow", admin.KindServerAllowed),
		named(domain("/admin/federation/disallow", "disallow.example", listed("disallow.example", "allow"), 0, "allow"),
			"disallow", "POST /admin/federation/disallow", admin.KindServerDisallowed),
		{
			name: "message", pattern: "POST /admin/messages/send", kind: admin.KindMessageSent, act: always(admin.ActMessage),
			path: fixed("/admin/messages/send"), form: func(*proofCase) url.Values { return messageForm("Maintenance", "We stop at noon.") },
			prepare: func(c *proofCase) { c.p.giveAddress(c.p.account("rita", account.RoleUser), "rita@example.org") },
			made:    counts(1, `SELECT count(*) FROM admin_messages`),
		},
		{
			name: "approve", pattern: "POST /admin/signups/{username}/approve", kind: admin.KindSignupApproved,
			act: always(admin.ActSignups), path: fixed("/admin/signups/amy/approve"),
			prepare: func(c *proofCase) { c.p.applicant("amy") },
			made: func(c *proofCase) bool {
				_, st, _ := c.p.stateOf("amy")
				return st == account.StateActive
			},
		},
		{
			name: "decline", pattern: "POST /admin/signups/{username}/decline", kind: admin.KindSignupDeclined,
			act: always(admin.ActSignups), path: fixed("/admin/signups/ann/decline"),
			prepare: func(c *proofCase) { c.p.applicant("ann") },
			made: func(c *proofCase) bool {
				_, _, ok := c.p.stateOf("ann")
				return !ok
			},
		},
		{
			name: "withdraw", pattern: "POST /admin/invites/{id}/withdraw", kind: admin.KindInviteWithdrawn,
			act:     always(admin.ActInvites),
			path:    func(c *proofCase) string { return "/admin/invites/" + c.invite.String() + "/withdraw" },
			prepare: func(c *proofCase) { inv, _ := c.p.operatorInvite(1); c.invite = inv.ID },
			made: func(c *proofCase) bool {
				return c.p.count(`SELECT count(*) FROM invites WHERE public_id = ? AND revoked_at IS NOT NULL`, c.invite.String()) == 1
			},
		},
		{
			name: "page", pattern: "POST /admin/pages/{page}", kind: admin.KindPageSaved, act: always(admin.ActSettings),
			path: fixed("/admin/pages/about"),
			form: func(*proofCase) url.Values { return url.Values{"text": {"About this site."}, "version": {"0"}} },
			made: counts(1, `SELECT count(*) FROM site_pages`),
		},
	}
}

// panelChanges are every change the panel's forms make.
func panelChanges() []panelChange {
	out := accountChanges()
	for i := range out {
		out[i].onAccount = true
	}
	roles := roleChanges()
	for i := range roles {
		roles[i].onAccount = true
	}
	return slices.Concat(out, roles, siteChanges())
}

// notChanges are the panel's forms that change nothing: the search, and
// a message's preview.
var notChanges = []string{"POST /admin/search", "POST /admin/messages/preview"}

// wantEveryForm fails the test unless changes and notChanges name every
// form of the panel of p, a multi-user site that sends mail, and no other.
func wantEveryForm(t *testing.T, p *pisati, changes []panelChange) {
	t.Helper()
	named := slices.Clone(notChanges)
	for _, ch := range changes {
		named = append(named, ch.pattern)
	}
	var forms []string
	for _, pat := range p.site.Patterns() {
		if method, path := filled(pat); method == http.MethodPost && strings.HasPrefix(path, "/admin/") {
			forms = append(forms, pat)
		}
	}
	for _, f := range forms {
		if !slices.Contains(named, f) {
			t.Errorf("the panel's form %s is in no proof", f)
		}
	}
	for _, n := range named {
		if !slices.Contains(forms, n) {
			t.Errorf("the proofs name %s, which is no form of the panel", n)
		}
	}
}

// lastEntry returns the ID of the newest entry in the panel's history, 0
// for none.
func (p *pisati) lastEntry() int {
	p.t.Helper()
	return p.count(`SELECT coalesce(max(id), 0) FROM admin_history`)
}

// entriesAfter returns the kind of each entry in the panel's history
// after the entry id, oldest first.
func (p *pisati) entriesAfter(id int) []string {
	p.t.Helper()
	rows, err := p.store.DB().QueryContext(p.t.Context(), `SELECT kind FROM admin_history WHERE id > ? ORDER BY id`, id)
	if err != nil {
		p.t.Fatalf("the history: %v", err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			p.t.Errorf("close the history's rows: %v", err)
		}
	}()
	var out []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err != nil {
			p.t.Fatalf("an entry of the history: %v", err)
		}
		out = append(out, k)
	}
	if err := rows.Err(); err != nil {
		p.t.Fatalf("the history: %v", err)
	}
	return out
}

// powerTarget is what a case of the power table acts on: an account of a
// role, the asker's own or another's, or the site.
type powerTarget struct {
	role account.Role
	self bool
}

// String names t as the table's lines do.
func (t powerTarget) String() string {
	if t.role == 0 {
		return "site -"
	}
	if t.self {
		return t.role.String() + " yes"
	}
	return t.role.String() + " no"
}

// targetsOf returns what ch is sent at by an asker of the role by: the
// site, for a change of the site; else the owner, another admin, a
// trusted account, a user and the asker's own, those ch can't be made to
// left out. The site has one owner, so the owner's targets are the four
// others.
func targetsOf(ch panelChange, by account.Role) []powerTarget {
	if !ch.onAccount {
		return []powerTarget{{}}
	}
	var out []powerTarget
	for _, on := range []account.Role{account.RoleOwner, account.RoleAdmin, account.RoleTrusted, account.RoleUser} {
		if on == account.RoleOwner && by == account.RoleOwner {
			continue
		}
		out = append(out, powerTarget{role: on})
	}
	out = append(out, powerTarget{role: by, self: true})
	return slices.DeleteFunc(out, func(t powerTarget) bool { return ch.skip != nil && ch.skip(t.role, t.self) })
}

// TestPowerTable: each of the panel's changes, sent by the owner, an admin,
// a trusted account and a user, to the owner, another admin, a trusted
// account, a user and the asker's own account, those the pages never
// offer included: what the core's table of who may do what allows is
// made, with one entry of its kind in the history; what it refuses an
// admin or the owner is 403, and to anyone else the answer to the same
// request on a path no route takes; and a refusal changes nothing and
// leaves no entry.
func TestPowerTable(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()

	may := mayAnswers(t)
	changes := panelChanges()
	wantEveryForm(t, newPisati(t, options{mail: true}), changes)
	for _, ch := range changes {
		for _, by := range account.Roles() {
			for _, on := range targetsOf(ch, by) {
				line := actWords[ch.act(on.role)] + " " + by.String() + " " + on.String()
				t.Run(ch.name+"/"+line, func(t *testing.T) {
					t.Parallel()
					powerCase(t, ch, by, on, may[line])
				})
			}
		}
	}
}

// powerCase sends ch as an account of the role by, to on, on a site of
// its own, and fails the test unless the outcome is want, the table's
// answer.
func powerCase(t *testing.T, ch panelChange, by account.Role, on powerTarget, want string) {
	t.Helper()
	if want != "yes" && want != "no" {
		t.Fatalf("the table answers %q, want yes or no", want)
	}
	p := newPisati(t, options{mail: true})
	c := &proofCase{p: p, by: p.writer("asker", by)}
	switch {
	case on.self:
		c.target = c.by
	case ch.onAccount:
		c.target = p.writer("tess", on.role)
	}
	if ch.onAccount {
		c.was = c.target.acct.Role
		p.exec(`UPDATE users SET enrolled_at = created_at WHERE id = ?`, c.target.acct.ID)
	}
	if ch.prepare != nil {
		ch.prepare(c)
	}
	last := p.lastEntry()
	w := ch.send(c)
	switch {
	case want == "yes":
		if w.Code != http.StatusSeeOther {
			t.Errorf("allowed, and answered %d, want 303:\n%s", w.Code, w.Body)
		}
		if !ch.made(c) {
			t.Error("allowed, and not made")
		}
		if got := p.entriesAfter(last); !slices.Equal(got, []string{ch.kind.String()}) {
			t.Errorf("allowed, and the history gained %q, want one %s", got, ch.kind)
		}
		return
	case by.Privileged():
		if w.Code != http.StatusForbidden {
			t.Errorf("refused, and answered %d, want 403:\n%s", w.Code, w.Body)
		}
	default:
		form := url.Values{}
		if ch.form != nil {
			form = ch.form(c)
		}
		sameAnswer(t, "refused", unNonced(w), unNonced(p.adminPost("/.missing", ch.path(c), form, c.by.cookie)))
	}
	if ch.made(c) {
		t.Error("refused, and made all the same")
	}
	if got := p.entriesAfter(last); len(got) != 0 {
		t.Errorf("refused, and the history gained %q", got)
	}
}

// TestEveryPanelChangeInHistory: each of the panel's changes, sent once by
// the owner, leaves one new entry in the history, of its kind; between
// them they leave every kind but the three the command line alone makes.
func TestEveryPanelChangeInHistory(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()

	p := newPisati(t, options{mail: true})
	c := &proofCase{p: p, by: p.writer("olive", account.RoleOwner)}
	// The ownership last, as it leaves olive an admin.
	isOwnership := func(ch panelChange) bool { return ch.kind == admin.KindOwnershipMoved }
	every := panelChanges()
	changes := slices.Concat(slices.DeleteFunc(slices.Clone(every), isOwnership),
		slices.DeleteFunc(slices.Clone(every), func(ch panelChange) bool { return !isOwnership(ch) }))
	made := map[string]bool{}
	for i, ch := range changes {
		if ch.onAccount {
			role := account.RoleUser
			if ch.skip != nil && ch.skip(role, false) {
				role = account.RoleTrusted
			}
			c.target, c.was = p.writer(fmt.Sprintf("tess%d", i), role), role
			p.exec(`UPDATE users SET enrolled_at = created_at WHERE id = ?`, c.target.acct.ID)
		}
		if ch.prepare != nil {
			ch.prepare(c)
		}
		last := p.lastEntry()
		if w := ch.send(c); w.Code != http.StatusSeeOther {
			t.Errorf("%s = %d, want 303:\n%s", ch.name, w.Code, w.Body)
		}
		if got := p.entriesAfter(last); !slices.Equal(got, []string{ch.kind.String()}) {
			t.Errorf("%s: the history gained %q, want one %s", ch.name, got, ch.kind)
		}
		made[ch.kind.String()] = true
	}
	// The kinds are numbered from KindAccountCreated with no gap, and
	// String spells none past the last.
	cliOnly := []admin.Kind{admin.KindAccountCreated, admin.KindAccountReset, admin.KindEveryoneSignedOut}
	for k := admin.KindAccountCreated; k.String() != ""; k++ {
		if !slices.Contains(cliOnly, k) && !made[k.String()] {
			t.Errorf("no change of the panel leaves an entry of %s", k)
		}
	}
}

// hiddenWord is the word that only what an admin may not read holds.
const hiddenWord = "zephyrquill"

// hiddenWorld is a site whose owner, olive, signed in as owner, reads its
// panel, and in which only what an admin may not read holds hiddenWord: a
// draft's title, text and tag; a scheduled post; an older revision of
// a published post; and a private blog's title, post and tag. Each post is
// indexed, and named by a report. It returns the site, olive's cookie and
// the IDs of the posts and reports.
func hiddenWorld(t *testing.T) (*pisati, *http.Cookie, []account.PublicID) {
	t.Helper()
	const w = hiddenWord
	p := newPisati(t, options{})
	owner := p.signIn(p.account("olive", account.RoleOwner), auth.MethodPasskey, firefoxOnMac)
	wanda := p.writer("wanda", account.RoleUser)
	p.setBlog(wanda, "Wanda", nil)
	draft := p.newPost(wanda, app.Edit{Date: post.NoDate{}, Title: "Draft " + w, Text: "About " + w + ".\n\n#" + w, Lang: "en"}, app.HowSave)
	later := p.newPost(wanda, app.Edit{
		Title: "Later " + w, Text: "Soon " + w + ".", Lang: "en", Date: formDate("2099-01-01T09:00"),
	}, app.HowPublish)
	older := p.newPost(wanda, app.Edit{Date: post.NoDate{}, Title: "Notes " + w, Text: "First " + w + ".", Lang: "en"}, app.HowSave)
	p.save(wanda, older, 1, app.Edit{Date: post.NoDate{}, Title: "Notes", Text: "Public words.", Lang: "en"}, app.HowPublish)
	pia := p.writer("pia", account.RoleUser)
	p.setBlog(pia, "Pia "+w, func(f *app.SettingsForm) { f.Visibility = "private" })
	private := p.publish(pia, "mine", app.Edit{Date: post.NoDate{}, Title: "Mine " + w, Text: "Private " + w + ".\n\n#" + w})
	ids := []account.PublicID{draft, later, older, private}
	for _, id := range ids {
		p.indexed(id)
	}
	ids = append(ids, p.report(wanda, "social.example", "Spam.", draft, later, older),
		p.report(pia, "social.example", "Spam.", private))

	like, tag := "%"+w+"%", "%#"+w+"%"
	for what, n := range map[string]int{
		"a draft's title, text and tag": p.count(`SELECT count(*) FROM posts WHERE state = 'draft' AND title LIKE ?
			AND body LIKE ?`, like, tag),
		"a scheduled post": p.count(`SELECT count(*) FROM posts WHERE state = 'scheduled' AND body LIKE ?`, like),
		"an older revision of a published post": p.count(`SELECT count(*) FROM revisions AS r
			JOIN posts AS p ON p.id = r.post_id
			WHERE p.state = 'published' AND p.body NOT LIKE ? AND r.role = 'saved' AND r.body LIKE ?`, like, like),
		"a private blog's title": p.count(`SELECT count(*) FROM blogs WHERE visibility = 'private' AND title LIKE ?`, like),
		"a private blog's post and tag": p.count(`SELECT count(*) FROM posts AS p
			JOIN blogs AS b ON b.id = p.blog_id JOIN post_tags AS t ON t.post_id = p.id
			WHERE b.visibility = 'private' AND p.state = 'published' AND p.body LIKE ? AND t.written LIKE ?`, like, like),
		"the search's documents": p.count(`SELECT count(*) FROM search_docs WHERE body LIKE ?`, like),
	} {
		if n == 0 {
			t.Fatalf("the database holds the word in no %s, so the test proves nothing", what)
		}
	}
	return p, owner, ids
}

// hiddenWordsIn returns how many times w, an answer, holds hiddenWord, in
// its headers or its body, in any case.
func hiddenWordsIn(w *httptest.ResponseRecorder) int {
	var answer strings.Builder
	for k, vs := range w.Header() {
		answer.WriteString(k + ": " + strings.Join(vs, ", ") + "\n")
	}
	answer.WriteString(w.Body.String())
	return strings.Count(strings.ToLower(answer.String()), hiddenWord)
}

// wantNoHiddenWord fails the test unless w, the answer to what, holds
// hiddenWord nowhere.
func wantNoHiddenWord(t *testing.T, what string, w *httptest.ResponseRecorder) {
	t.Helper()
	if n := hiddenWordsIn(w); n != 0 {
		t.Errorf("%s holds the hidden word %d times", what, n)
	}
}

// searchKinds are the kinds of the panel's search.
var searchKinds = []string{"accounts", "blogs", "posts"}

// searchFor returns the panel's search of kind for the hidden word, as c,
// failing the test unless the answer holds the word once, as the value of
// the search field, which keeps what the owner typed, and nowhere else.
func (p *pisati) searchFor(kind string, c *http.Cookie) *httptest.ResponseRecorder {
	p.t.Helper()
	w := p.adminPost("/admin/search", "/admin/search", url.Values{"kind": {kind}, "q": {hiddenWord}}, c)
	if w.Code != http.StatusOK {
		p.t.Fatalf("a search of %s = %d, want 200", kind, w.Code)
	}
	fields := byAttr(parse(p.t, w), "input", "id", "admin-search-text")
	if len(fields) != 1 {
		p.t.Fatalf("a search of %s has %d search fields, want 1", kind, len(fields))
	}
	if v, _ := attr(fields[0], "value"); v != hiddenWord {
		p.t.Errorf("a search of %s: the search field holds %q, want what was typed", kind, v)
	}
	if n := hiddenWordsIn(w); n != 1 {
		p.t.Errorf("a search of %s holds the hidden word %d times, want once, in the search field", kind, n)
	}
	return w
}

// TestAdminNeverSeesHiddenWordFast: the owner reads the blog's page and
// its published post's in the panel, and searches posts for the word that
// only what an admin may not read holds, and sees it nowhere.
func TestAdminNeverSeesHiddenWordFast(t *testing.T) {
	t.Parallel()

	p, owner, ids := hiddenWorld(t)
	for _, target := range []string{"/admin/blogs/wanda", "/admin/blogs/wanda/" + ids[2].String()} {
		w, _ := p.page(target, http.StatusOK, owner)
		wantNoHiddenWord(t, "GET "+target, w)
	}
	p.searchFor("posts", owner)
}

// wildcard matches a wildcard of a route's pattern.
var wildcard = regexp.MustCompile(`\{([a-z]+)\}`)

// expanded returns path, a route's, once for each way of giving its
// wildcards a value of values, failing the test on a wildcard values has
// none for.
func expanded(t *testing.T, path string, values map[string][]string) []string {
	t.Helper()
	m := wildcard.FindStringSubmatchIndex(path)
	if m == nil {
		return []string{path}
	}
	vs, ok := values[path[m[2]:m[3]]]
	if !ok {
		t.Fatalf("no values for the wildcard of %s", path)
	}
	var out []string
	for _, v := range vs {
		out = append(out, expanded(t, path[:m[0]]+v+path[m[1]:], values)...)
	}
	return out
}

// linksOf returns the path and query of each link of w, an HTML page, to
// a page of the site.
func linksOf(t *testing.T, w *httptest.ResponseRecorder) []string {
	t.Helper()
	if !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
		return nil
	}
	doc, err := html.Parse(strings.NewReader(w.Body.String()))
	if err != nil {
		t.Fatalf("a page is not HTML: %v", err)
	}
	var out []string
	for _, a := range all(doc, "a") {
		href, _ := attr(a, "href")
		href, _, _ = strings.Cut(href, "#")
		if strings.HasPrefix(href, "/") && !strings.HasPrefix(href, "//") {
			out = append(out, href)
		}
	}
	return out
}

// mostRead is the most pages TestAdminNeverSeesHiddenWord reads, so that
// a page that links to ever more pages fails rather than runs on.
const mostRead = 2000

// TestAdminNeverSeesHiddenWord: the owner reads every page of the panel,
// as the router holds its routes, for every account, blog, post and
// report; searches for the word that only what an admin may not read
// holds, in every kind; and reads every page those link to, those of the
// panel in turn: and sees the word nowhere.
func TestAdminNeverSeesHiddenWord(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()

	p, owner, ids := hiddenWorld(t)
	values := map[string][]string{
		"username": {"olive", "wanda", "pia"}, "name": {"wanda", "pia"}, "page": {"about", "privacy"},
	}
	for _, id := range ids {
		values["id"] = append(values["id"], id.String())
	}
	// The block's page with no server sends the browser back to the
	// federation page; with one, it is the page that asks first.
	queries := map[string]string{"/admin/federation/block": "?domain=social.example"}
	var queue, routes []string
	// routeOf is the route of each path tried, and served each route that
	// gave a page.
	routeOf, served := map[string]string{}, map[string]bool{}
	for _, pat := range p.site.Patterns() {
		method, path := filled(pat)
		if method != http.MethodGet || (path != "/admin" && !strings.HasPrefix(path, "/admin/")) {
			continue
		}
		pattern := strings.TrimPrefix(pat, "GET ")
		routes = append(routes, pattern)
		for _, target := range expanded(t, pattern, values) {
			targets := []string{target}
			if q, ok := queries[pattern]; ok {
				targets = append(targets, target+q)
			}
			for _, tg := range targets {
				queue = append(queue, tg)
				routeOf[tg] = pattern
			}
		}
	}
	for _, kind := range searchKinds {
		queue = append(queue, linksOf(t, p.searchFor(kind, owner))...)
	}
	seen, pages := map[string]bool{}, 0
	for len(queue) > 0 {
		target := queue[0]
		queue = queue[1:]
		if seen[target] {
			continue
		}
		seen[target] = true
		if len(seen) > mostRead {
			t.Fatalf("more than %d pages read", mostRead)
		}
		w := p.do(request{target: target, cookies: []*http.Cookie{owner}})
		wantNoHiddenWord(t, "GET "+target, w)
		if w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
			continue
		}
		pages++
		served[routeOf[target]] = true
		if target == "/admin" || strings.HasPrefix(target, "/admin/") || strings.HasPrefix(target, "/admin?") {
			queue = append(queue, linksOf(t, w)...)
		}
	}
	for _, r := range routes {
		if !served[r] {
			t.Errorf("GET %s gave no page for any value tried, so none of it was read", r)
		}
	}
	// Every route gave a page; and the router held the panel's pages.
	if len(routes) < 16 {
		t.Errorf("%d pages of the panel in the router, want all of them: %q (%d pages read)", len(routes), routes, pages)
	}
}

// gopherOf returns a Gopher handler over p's use cases, wired as serve
// wires its own in cmd/pisati, which has no constructor to share.
func (p *pisati) gopherOf() *gopherview.Handler {
	p.t.Helper()
	lists, err := app.NewGopherLists(app.GopherListsDeps{Reading: p.reading})
	if err != nil {
		p.t.Fatalf("NewGopherLists: %v", err)
	}
	h, err := gopherview.New(gopherview.Deps{
		Reading: p.reading, Search: p.search, Lists: lists, Blogs: p.blogs, Settings: p.settings,
		Origin: gophersite.Origin{Host: "gopher.example", Port: 70, Contact: "ops@example.org"},
		Base:   &url.URL{Scheme: "https", Host: host}, Mode: sitecfg.ModeMulti, MaxSearches: 1, Busy: func() {}, Log: p.log,
	})
	if err != nil {
		p.t.Fatalf("gopherview.New: %v", err)
	}
	return h
}

// askGopher returns h's answer to the request line, as written.
func askGopher(t *testing.T, h *gopherview.Handler, line string) []byte {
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

// TestSuspendedEverywhere: a suspended blog answers at each of its web
// addresses, to a stranger and to its writer, at its feeds, its CSS file,
// its draft's share link and its subscribe form, at every fediverse
// address, and at every Gopher selector, exactly as on a site that never
// had it: the same status, headers and body, and the same bytes.
func TestSuspendedEverywhere(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()

	hidden, empty := newFedWorld(t, options{mail: true}), newEmptyFedWorld(t, options{mail: true})
	ann := hidden.ann
	hidden.publish(ann, "tagged", app.Edit{Date: post.NoDate{}, Title: "Tagged", Text: "About #rain."})
	hidden.publish(ann, "about", app.Edit{Date: post.NoDate{}, Title: "About", Text: "A page.", Kind: post.KindPage, Menu: "1"})
	moved := hidden.publish(ann, "old", app.Edit{Date: post.NoDate{}, Title: "Moved", Text: "Moved."})
	hidden.save(ann, moved, 1, app.Edit{Date: post.NoDate{}, Title: "Moved", Text: "Moved.", Slug: "new", Lang: "en"}, app.HowPublish)
	if err := hidden.blogs.SaveCSS(t.Context(), hidden.session(ann.cookie), ann.blog.PublicID, "p { color: oklch(50% 0.1 30) }"); err != nil {
		t.Fatalf("SaveCSS: %v", err)
	}
	draft := hidden.newPost(ann, edit("Shared."), app.HowSave)
	_, doc := hidden.page(previewPath(draft), http.StatusOK, ann.cookie)
	css, ok := cssLink(doc)
	if !ok {
		t.Fatal("the preview links no blog CSS")
	}
	shared := hidden.share(ann, draft)
	hidden.offerNewsletter(ann)

	web := []request{
		{target: "/ann"},
		{target: "/ann/"},
		{target: "/ann/page/2"},
		{target: "/ann/hello"},
		{target: "/ann/hello/"},
		{target: "/ann/about"},
		{target: "/ann/old"},
		{target: "/ann/tag/rain"},
		{target: "/ann/tag/rain/page/2"},
		{target: "/ann/archive"},
		{target: "/ann/search", rawQuery: "q=rain"},
		{target: "/ann/unlock"},
		{target: subscribePath(ann) + "/sent"},
		{method: http.MethodPost, target: "/_/unlock", body: url.Values{
			"blog": {"ann"}, "password": {"a long password for ann"}, "next": {"/ann/"},
		}.Encode()},
		{target: "/ann/feed/atom"},
		{target: "/ann/feed/rss"},
		{target: "/ann/tag/rain/feed/atom"},
		{target: css},
		{target: shared},
		{method: http.MethodPost, target: subscribePath(ann), body: url.Values{"email": {"reader@example.org"}}.Encode()},
	}
	gophers := []string{
		"", "\t+", "/ann/", "/ann/\t+", "/ann/\t!", "/ann/\t$", "/ann/hello", "/ann/hello\t+", "/ann/hello\t!",
		"/ann/hello\t$", "/ann/about", "/ann/tag/rain", "/ann/tags", "/ann/archive", "/ann/search\train", "/ann/old",
	}
	hg, eg := hidden.gopherOf(), empty.gopherOf()
	// Served before the suspension, so that what follows proves something.
	if a, b := hidden.do(request{target: "/ann/hello"}), empty.do(request{target: "/ann/hello"}); a.Code != http.StatusOK || b.Code != http.StatusNotFound {
		t.Fatalf("before the suspension /ann/hello = %d, and %d on the empty site, want 200 and 404", a.Code, b.Code)
	}
	if bytes.Equal(askGopher(t, hg, "/ann/hello"), askGopher(t, eg, "/ann/hello")) {
		t.Fatal("before the suspension Gopher's /ann/hello answers as on the empty site")
	}

	hidden.setStanding(ann, blog.StandingSuspended, "Spam links")
	writer := empty.signIn(empty.account("ann", account.RoleUser), auth.MethodPasskey, firefoxOnMac)
	for _, req := range web {
		what := req.method + " " + req.target
		sameAnswer(t, what+" as a stranger", unNonced(hidden.do(req)), unNonced(empty.do(req)))
		a, b := req, req
		a.cookies, b.cookies = []*http.Cookie{ann.cookie}, []*http.Cookie{writer}
		sameAnswer(t, what+" as its writer", unNonced(hidden.do(a)), unNonced(empty.do(b)))
	}
	wantAnswersAsMissing(t, hidden, empty)
	for _, line := range gophers {
		if a, b := askGopher(t, hg, line), askGopher(t, eg, line); !bytes.Equal(a, b) {
			t.Errorf("Gopher's %q = %q, and %q on a site that never had the blog", line, a, b)
		}
	}
}
