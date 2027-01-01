// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"golang.org/x/net/html"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	sitecfg "github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// noticeCookie is the name of the cookie that carries a followers page's
// notice, as the site sets it over https.
const noticeCookie = "__Host-pisati-followers-notice"

// addFollower stores the account name on host as following bw's blog, and
// returns the follower's public ID.
func (p *pisati) addFollower(bw blogWriter, name, host string) string {
	p.t.Helper()
	iri := "https://" + host + "/users/" + name
	var actor int64
	if err := p.store.DB().QueryRowContext(p.t.Context(), `INSERT INTO remote_actors (iri, host, host_key, handle, inbox,
		key_id, public_key, fetched_at, used_at) VALUES (?, ?, ?, ?, ?, ?, 'key', 1, 1) RETURNING id`, iri, host,
		reverseKey(host), name+"@"+host, iri+"/inbox", iri+"#main-key").Scan(&actor); err != nil {
		p.t.Fatalf("store the account %s: %v", name, err)
	}
	public := newPublicID(p.t).String()
	p.exec(`INSERT INTO followers (public_id, blog_id, actor_id, follow_iri, created_at) VALUES (?, ?, ?, ?, 1)`, public,
		bw.blog.ID, actor, iri+"/follows/1")
	return public
}

// addBlock stores that bw's blog blocks the account name on host, and
// returns the block's public ID.
func (p *pisati) addBlock(bw blogWriter, name, host string) string {
	p.t.Helper()
	public := newPublicID(p.t).String()
	p.exec(`INSERT INTO blog_blocks (public_id, blog_id, actor_iri, handle, created_at) VALUES (?, ?, ?, ?, 1)`, public,
		bw.blog.ID, "https://"+host+"/users/"+name, name+"@"+host)
	return public
}

// reverseKey returns the host key of a host of two labels, as the store
// keeps it: its labels reversed, each followed by a dot.
func reverseKey(host string) string {
	labels := strings.Split(host, ".")
	var b strings.Builder
	for _, label := range slices.Backward(labels) {
		b.WriteString(label + ".")
	}
	return b.String()
}

// followersPath is the address of the followers page of the blog id.
func followersPath(id account.PublicID) string { return blogPath(id, "/followers") }

// formsOf returns the forms under n whose action is path.
func formsOf(n *html.Node, path string) []*html.Node { return byAttr(n, "form", "action", path) }

// TestFollowersPageLists: the page is the writer's alone, kept by no
// cache; it lists each follower's handle and server in a table, each with
// a Remove and a Block button named by the follower, the blocked accounts
// below with an Unblock, and says how many follow.
func TestFollowersPageLists(t *testing.T) {
	t.Parallel()

	w := newFedWorld(t, options{})
	w.addFollower(w.ann, "bob", "other.example")
	alice := w.addFollower(w.ann, "alice", "social.example")
	blk := w.addBlock(w.ann, "m", "far.example")
	rec, doc := w.page(followersPath(w.ann.blog.PublicID), http.StatusOK, w.ann.cookie)
	wantWriterPage(t, rec, isolatedPage, "the followers page")
	m := mainOf(t, doc)
	l := msg.English
	if got := text(one(t, all(m, "h1"), "headings")); got != msg.FollowersTitle(l, "Ann") {
		t.Errorf("the heading = %q, want %q", got, msg.FollowersTitle(l, "Ann"))
	}
	if !strings.Contains(text(m), msg.FollowersCount(l, 2)) {
		t.Errorf("the page does not say %q:\n%s", msg.FollowersCount(l, 2), text(m))
	}
	rows := all(one(t, all(m, "tbody"), "table bodies"), "tr")
	if len(rows) != 2 {
		t.Fatalf("%d rows, want 2", len(rows))
	}
	if got := text(rows[0]); !strings.Contains(got, "@alice@social.example") || !strings.Contains(got, "social.example") {
		t.Errorf("the first row = %q, want alice, the newest, and her server", got)
	}
	remove := formsOf(rows[0], followersPath(w.ann.blog.PublicID)+"/"+alice+"/remove")
	block := formsOf(rows[0], followersPath(w.ann.blog.PublicID)+"/"+alice+"/block")
	if len(remove) != 1 || len(block) != 1 {
		t.Fatalf("the first row has %d remove and %d block forms, want 1 each", len(remove), len(block))
	}
	if label, _ := attr(one(t, all(remove[0], "button"), "buttons"), "aria-label"); label != msg.FollowerRemoveLabel(l, "@alice@social.example") {
		t.Errorf("the remove button's label = %q", label)
	}
	if label, _ := attr(one(t, all(block[0], "button"), "buttons"), "aria-label"); label != msg.FollowerBlockLabel(l, "@alice@social.example") {
		t.Errorf("the block button's label = %q", label)
	}
	heads := all(one(t, all(m, "thead"), "table heads"), "th")
	if len(heads) != 3 || text(heads[0]) != msg.FollowerAccount(l) || text(heads[1]) != msg.FollowerServer(l) || text(heads[2]) != msg.FollowerActions(l) {
		t.Errorf("the table's headings are %d, want Account, Server and Actions", len(heads))
	}
	unblock := formsOf(m, blogPath(w.ann.blog.PublicID, "/blocked/"+blk+"/unblock"))
	if len(unblock) != 1 {
		t.Fatalf("%d unblock forms, want 1", len(unblock))
	}
	if label, _ := attr(one(t, all(unblock[0], "button"), "buttons"), "aria-label"); label != msg.FollowerUnblockLabel(l, "@m@far.example") {
		t.Errorf("the unblock button's label = %q", label)
	}
	if len(all(m, "table")) != 1 || strings.Contains(text(m), msg.FollowersEmpty(l)) || strings.Contains(text(m), msg.BlockedEmpty(l)) {
		t.Error("a page with followers and a block says it has none")
	}
}

// TestFollowersPageEmpty: with no follower and no block the page says so,
// with no table.
func TestFollowersPageEmpty(t *testing.T) {
	t.Parallel()

	w := newFedWorld(t, options{})
	_, doc := w.page(followersPath(w.ann.blog.PublicID), http.StatusOK, w.ann.cookie)
	m, l := mainOf(t, doc), msg.English
	got := text(m)
	if !strings.Contains(got, msg.FollowersEmpty(l)) || !strings.Contains(got, msg.BlockedEmpty(l)) || len(all(m, "table")) != 0 {
		t.Errorf("an empty page = %q, want both empty lines and no table", got)
	}
}

// TestFollowersPaging: 100 followers show on a page, the rest on the next,
// with the links between them; a page the address names that does not
// exist is the 404 page.
func TestFollowersPaging(t *testing.T) {
	t.Parallel()

	w := newFedWorld(t, options{})
	for i := range 101 {
		w.addFollower(w.ann, fmt.Sprintf("u%03d", i), "far.example")
	}
	base, l := followersPath(w.ann.blog.PublicID), msg.English
	_, doc := w.page(base, http.StatusOK, w.ann.cookie)
	if n := len(all(one(t, all(doc, "tbody"), "table bodies"), "tr")); n != 100 {
		t.Errorf("page 1 has %d rows, want 100", n)
	}
	if links := linkTo(doc, base+"?page=2"); len(links) != 1 || text(links[0]) != msg.FollowersOlder(l) {
		t.Errorf("page 1 links to page 2 by %d links, want one, Older", len(links))
	}
	_, doc = w.page(base+"?page=2", http.StatusOK, w.ann.cookie)
	if n := len(all(one(t, all(doc, "tbody"), "table bodies"), "tr")); n != 1 {
		t.Errorf("page 2 has %d rows, want 1", n)
	}
	if links := byAttr(doc, "a", "href", base); len(links) != 1 || text(links[0]) != msg.FollowersNewer(l) {
		t.Errorf("page 2 links to page 1 by %v, want one, Newer", links)
	}
	if forms := byAttr(doc, "input", "name", "page"); len(forms) == 0 || func() bool { v, _ := attr(forms[0], "value"); return v != "2" }() {
		t.Error("page 2's forms do not carry page 2")
	}
	for _, target := range []string{base + "?page=3", base + "?page=0", base + "?page=x", base + "?page=-1"} {
		w.page(target, http.StatusNotFound, w.ann.cookie)
	}
}

// followerForm posts the form of path, from page, as ann.
func (w *fedWorld) followerForm(path, page string) *httptest.ResponseRecorder {
	w.t.Helper()
	form := url.Values{}
	if page != "" {
		form.Set("page", page)
	}
	return w.pisati.post(path, form, w.ann.cookie)
}

// TestRemoveBlockUnblockAnswer: each form does its work and answers 303
// back to the followers page it was posted from, with its notice, shown
// once and no more.
func TestRemoveBlockUnblockAnswer(t *testing.T) {
	t.Parallel()

	w := newFedWorld(t, options{})
	base, l := followersPath(w.ann.blog.PublicID), msg.English
	alice := w.addFollower(w.ann, "alice", "social.example")
	bob := w.addFollower(w.ann, "bob", "social.example")

	rec := w.followerForm(base+"/"+alice+"/remove", "")
	wantRedirect(t, rec, base, "removing a follower")
	cookie, ok := setCookie(t, rec, noticeCookie)
	if !ok || !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteLaxMode || cookie.Path != "/" || cookie.Domain != "" || cookie.MaxAge <= 0 {
		t.Fatalf("the notice cookie = %+v, %t; want HttpOnly, Secure, Lax, Path=/, no Domain, a short life", cookie, ok)
	}
	rec, doc := w.page(base, http.StatusOK, w.ann.cookie, cookie)
	if got := text(one(t, byAttr(doc, "p", "role", "status"), "status lines")); got != msg.FollowerRemoved(l, "@alice@social.example") {
		t.Errorf("the notice = %q, want %q", got, msg.FollowerRemoved(l, "@alice@social.example"))
	}
	if gone, ok := setCookie(t, rec, noticeCookie); !ok || gone.MaxAge >= 0 {
		t.Errorf("the page left the notice cookie as %+v, want it taken away", gone)
	}
	_, doc = w.page(base, http.StatusOK, w.ann.cookie)
	if len(byAttr(doc, "p", "role", "status")) != 0 {
		t.Error("a notice was shown twice")
	}

	rec = w.followerForm(base+"/"+bob+"/block", "2")
	wantRedirect(t, rec, base, "blocking the last follower from page 2, which is gone")
	cookie, _ = setCookie(t, rec, noticeCookie)
	_, doc = w.page(base, http.StatusOK, w.ann.cookie, cookie)
	if got := text(one(t, byAttr(doc, "p", "role", "status"), "status lines")); got != msg.FollowerBlocked(l, "@bob@social.example") {
		t.Errorf("the notice = %q", got)
	}
	var block string
	if err := w.store.DB().QueryRowContext(t.Context(), `SELECT public_id FROM blog_blocks`).Scan(&block); err != nil {
		t.Fatal(err)
	}
	rec = w.followerForm(blogPath(w.ann.blog.PublicID, "/blocked/"+block+"/unblock"), "")
	wantRedirect(t, rec, base, "unblocking")
	cookie, _ = setCookie(t, rec, noticeCookie)
	_, doc = w.page(base, http.StatusOK, w.ann.cookie, cookie)
	if got := text(one(t, byAttr(doc, "p", "role", "status"), "status lines")); got != msg.FollowerUnblocked(l, "@bob@social.example") {
		t.Errorf("the notice = %q", got)
	}
}

// TestBlocksFullNotice: a block past the cap answers with the notice that
// says the blog blocks as many as it may, and changes nothing.
func TestBlocksFullNotice(t *testing.T) {
	t.Parallel()

	w := newFedWorld(t, options{})
	for i := range app.MaxBlocks {
		w.exec(`INSERT INTO blog_blocks (public_id, blog_id, actor_iri, handle, created_at) VALUES (?, ?, ?, ?, 1)`,
			newPublicID(t).String(), w.ann.blog.ID, fmt.Sprintf("https://far.example/users/%d", i), fmt.Sprintf("u%d@far.example", i))
	}
	alice := w.addFollower(w.ann, "alice", "social.example")
	base := followersPath(w.ann.blog.PublicID)
	rec := w.followerForm(base+"/"+alice+"/block", "")
	wantRedirect(t, rec, base, "a block past the cap")
	cookie, _ := setCookie(t, rec, noticeCookie)
	_, doc := w.page(base, http.StatusOK, w.ann.cookie, cookie)
	if got := text(one(t, byAttr(doc, "p", "role", "status"), "status lines")); got != msg.BlocksFull(msg.English) {
		t.Errorf("the notice = %q, want %q", got, msg.BlocksFull(msg.English))
	}
	if len(all(one(t, all(doc, "tbody"), "table bodies"), "tr")) != 1 {
		t.Error("alice is no longer a follower after a refused block")
	}
}

// TestNoticeCookieIsOnlyOurs: a cookie that names another blog, or is no
// notice this site wrote, shows nothing.
func TestNoticeCookieIsOnlyOurs(t *testing.T) {
	t.Parallel()

	w := newFedWorld(t, options{})
	base := followersPath(w.ann.blog.PublicID)
	for name, value := range map[string]string{
		"another blog":  "removed." + newPublicID(t).String() + ".YUBiLmV4YW1wbGU",
		"no kind":       "nope." + w.ann.blog.PublicID.String() + ".YUBiLmV4YW1wbGU",
		"no base64":     "removed." + w.ann.blog.PublicID.String() + ".!!!",
		"too few parts": "removed",
		"too long":      "removed." + w.ann.blog.PublicID.String() + "." + strings.Repeat("QQ", 400),
	} {
		_, doc := w.page(base, http.StatusOK, w.ann.cookie, &http.Cookie{Name: noticeCookie, Value: value, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
		if len(byAttr(doc, "p", "role", "status")) != 0 {
			t.Errorf("a notice cookie for %s showed a notice", name)
		}
	}
}

// TestOtherWritersCannotTouchPages: another account's blog is the 404
// page, for the page and for each form, and no one signed out sees any of
// them; nothing changes. A cross-site post is refused.
func TestOtherWritersCannotTouchPages(t *testing.T) {
	t.Parallel()

	w := newFedWorld(t, options{})
	alice := w.addFollower(w.ann, "alice", "social.example")
	base := followersPath(w.ann.blog.PublicID)
	blk := w.addBlock(w.ann, "m", "far.example")
	bob := w.writer("bob", account.RoleUser)
	w.page(base, http.StatusNotFound, bob.cookie)
	for _, path := range []string{
		base + "/" + alice + "/remove", base + "/" + alice + "/block", blogPath(w.ann.blog.PublicID, "/blocked/"+blk+"/unblock"),
	} {
		if rec := w.pisati.post(path, url.Values{}, bob.cookie); rec.Code != http.StatusNotFound {
			t.Errorf("bob's POST %s = %d, want 404", path, rec.Code)
		}
		if rec := w.pisati.post(path, url.Values{}); rec.Code != http.StatusSeeOther || !strings.HasPrefix(rec.Header().Get("Location"), "/login") {
			t.Errorf("a POST %s signed out = %d to %q, want the sign-in page", path, rec.Code, rec.Header().Get("Location"))
		}
		rec := w.do(request{
			method: http.MethodPost, target: path, cookies: []*http.Cookie{w.ann.cookie},
			header: map[string]string{"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"},
		})
		if rec.Code != http.StatusForbidden {
			t.Errorf("a cross-site POST %s = %d, want 403", path, rec.Code)
		}
	}
	if rec := w.do(request{target: base}); rec.Code != http.StatusSeeOther {
		t.Errorf("the page signed out = %d, want a redirect to sign in", rec.Code)
	}
	if n := w.countRows(`SELECT count(*) FROM followers`); n != 1 {
		t.Errorf("%d followers, want 1", n)
	}
	if n := w.countRows(`SELECT count(*) FROM blog_blocks`); n != 1 {
		t.Errorf("%d blocks, want 1", n)
	}
}

// countRows returns the number a counting query reads.
func (p *pisati) countRows(query string) int {
	p.t.Helper()
	var n int
	if err := p.store.DB().QueryRowContext(p.t.Context(), query).Scan(&n); err != nil {
		p.t.Fatal(err)
	}
	return n
}

// TestHiddenBlogShowsWhy: a blog that is not on the fediverse still lists
// its followers, and says why it is off, a suspension first, and that it
// keeps them.
func TestHiddenBlogShowsWhy(t *testing.T) {
	t.Parallel()

	w := newFedWorld(t, options{})
	w.addFollower(w.ann, "alice", "social.example")
	base, l := followersPath(w.ann.blog.PublicID), msg.English
	_, doc := w.page(base, http.StatusOK, w.ann.cookie)
	if got := text(mainOf(t, doc)); strings.Contains(got, msg.FediverseOffSite(l)) || strings.Contains(got, msg.FediverseOffVisibility(l)) {
		t.Errorf("a blog on the fediverse says it is off: %q", got)
	}
	w.setBlog(w.ann, "Ann", func(f *app.SettingsForm) { f.Visibility = "unlisted" })
	_, doc = w.page(base, http.StatusOK, w.ann.cookie)
	got := text(mainOf(t, doc))
	if !strings.Contains(got, msg.FediverseOffVisibility(l)) || !strings.Contains(got, msg.FediverseHidden(l)) || !strings.Contains(got, "@alice@social.example") {
		t.Errorf("an unlisted blog's page = %q, want why it is off, that it keeps its followers, and alice", got)
	}
	w.federate(sitecfg.Off)
	_, doc = w.page(base, http.StatusOK, w.ann.cookie)
	if got := text(mainOf(t, doc)); !strings.Contains(got, msg.FediverseOffSite(l)) || !strings.Contains(got, msg.FediverseHidden(l)) {
		t.Errorf("a page with federation off = %q, want that the site is off and the followers kept", got)
	}
	w.exec(`UPDATE blogs SET standing = 'suspended' WHERE id = ?`, int64(w.ann.blog.ID))
	_, doc = w.page(base, http.StatusOK, w.ann.cookie)
	if got := text(mainOf(t, doc)); !strings.Contains(got, msg.BlogSuspended(l)) || strings.Contains(got, msg.FediverseOffSite(l)) {
		t.Errorf("a suspended blog's page = %q, want that it is suspended, before any other reason", got)
	}
}

// TestSettingsAndListLinkToFollowers: the blog's settings say its fediverse
// address, or why it has none, a suspension first, and link to the
// followers page; the blogs list links to it with the count.
func TestSettingsAndListLinkToFollowers(t *testing.T) {
	t.Parallel()

	w := newFedWorld(t, options{})
	w.addFollower(w.ann, "alice", "social.example")
	w.addFollower(w.ann, "bob", "social.example")
	base, l := followersPath(w.ann.blog.PublicID), msg.English
	_, doc := w.page(blogPath(w.ann.blog.PublicID, "/settings"), http.StatusOK, w.ann.cookie)
	m := mainOf(t, doc)
	if got := text(m); !strings.Contains(got, msg.FediverseHeading(l)) || !strings.Contains(got, msg.FediverseAddress(l, "@ann@"+host)) {
		t.Errorf("the settings say %q, want the heading and the address", got)
	}
	if links := linkTo(m, base); len(links) != 1 || text(links[0]) != msg.FollowersLink(l, 2) {
		t.Errorf("the settings link to the followers by %d links, want one, %q", len(links), msg.FollowersLink(l, 2))
	}
	_, doc = w.page("/blogs", http.StatusOK, w.ann.cookie)
	if links := linkTo(mainOf(t, doc), base); len(links) != 1 || text(links[0]) != msg.FollowersLink(l, 2) {
		t.Errorf("the blogs list links to the followers by %d links, want one, %q", len(links), msg.FollowersLink(l, 2))
	}
	w.setBlog(w.ann, "Ann", func(f *app.SettingsForm) { f.Visibility = "private" })
	_, doc = w.page(blogPath(w.ann.blog.PublicID, "/settings"), http.StatusOK, w.ann.cookie)
	got := text(mainOf(t, doc))
	if !strings.Contains(got, msg.FediverseOffVisibility(l)) || !strings.Contains(got, msg.FediverseHidden(l)) || strings.Contains(got, "@ann@") {
		t.Errorf("a private blog's settings say %q, want that it is off for its visibility, keeping its followers, with no address", got)
	}
	w.federate(sitecfg.Off)
	_, doc = w.page(blogPath(w.ann.blog.PublicID, "/settings"), http.StatusOK, w.ann.cookie)
	if got := text(mainOf(t, doc)); !strings.Contains(got, msg.FediverseOffSite(l)) {
		t.Errorf("the settings with federation off say %q, want that the site has it off", got)
	}
	w.exec(`UPDATE blogs SET standing = 'suspended' WHERE id = ?`, int64(w.ann.blog.ID))
	_, doc = w.page(blogPath(w.ann.blog.PublicID, "/settings"), http.StatusOK, w.ann.cookie)
	if got := text(mainOf(t, doc)); !strings.Contains(got, msg.BlogSuspended(l)) || strings.Contains(got, msg.FediverseOffSite(l)) {
		t.Errorf("a suspended blog's settings say %q, want that it is suspended, before any other reason", got)
	}
	bob := w.writer("bob", account.RoleUser)
	_, doc = w.page("/blogs", http.StatusOK, bob.cookie)
	if links := linkTo(mainOf(t, doc), followersPath(bob.blog.PublicID)); len(links) != 0 {
		t.Errorf("a blog off the fediverse with no followers links to its followers page")
	}
}

// TestLastFollowerOfALaterPage: with 101 followers, removing or blocking
// the oldest, the one on page 2 leaves no page 2, so the browser is sent to the last
// page that exists, which answers 200, shows the notice, and takes the
// notice's cookie away. A page that never existed is still the 404 page.
func TestLastFollowerOfALaterPage(t *testing.T) {
	t.Parallel()

	for _, action := range []string{"remove", "block"} {
		t.Run(action, func(t *testing.T) {
			t.Parallel()

			w := newFedWorld(t, options{})
			last := w.addFollower(w.ann, "zed", "far.example")
			for i := range 100 {
				w.addFollower(w.ann, fmt.Sprintf("u%03d", i), "far.example")
			}
			base, l := followersPath(w.ann.blog.PublicID), msg.English
			rec := w.followerForm(base+"/"+last+"/"+action, "2")
			wantRedirect(t, rec, base, action+" of the one follower on page 2")
			cookie, ok := setCookie(t, rec, noticeCookie)
			if !ok {
				t.Fatal("no notice cookie")
			}
			rec, doc := w.page(rec.Header().Get("Location"), http.StatusOK, w.ann.cookie, cookie)
			want := msg.FollowerRemoved(l, "@zed@far.example")
			if action == "block" {
				want = msg.FollowerBlocked(l, "@zed@far.example")
			}
			if got := text(one(t, byAttr(doc, "p", "role", "status"), "status lines")); got != want {
				t.Errorf("the notice = %q, want %q", got, want)
			}
			if gone, ok := setCookie(t, rec, noticeCookie); !ok || gone.MaxAge >= 0 {
				t.Errorf("the page left the notice cookie as %+v, want it taken away", gone)
			}
			w.page(base+"?page=2", http.StatusNotFound, w.ann.cookie)
		})
	}
}
