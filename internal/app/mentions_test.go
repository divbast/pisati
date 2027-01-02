// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"context"
	"database/sql"
	"errors"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/federation"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/fedtest"
	"github.com/pisati-platform/pisati/internal/jobs"
	"github.com/pisati-platform/pisati/internal/outbound"
	"github.com/pisati-platform/pisati/internal/store/storedb"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// mentionWorld is a delivWorld whose posts' mentions are looked up in its
// fediverse by the worker that resolves them, run by hand, queueing what
// it queues through w.queued.
type mentionWorld struct {
	*delivWorld
	resolve *app.ResolveMentionsWorker
	fetcher *app.Fetcher
	// names gives a host of the fediverse another address, as a server
	// whose name leads to a private address.
	names map[string]netip.Addr
	// onLookup, when set before a lookup starts, is called with each host
	// a request is about to go to, before its address is found: a test
	// holds a lookup there to change the post while it runs.
	onLookup func(host string)
}

// newMentionWorld returns a mentionWorld with no fediverse yet: rig makes
// it, in the bubble a test runs in when it has one.
func newMentionWorld(t *testing.T) *mentionWorld {
	t.Helper()
	return &mentionWorld{delivWorld: newDelivWorld(t), names: map[string]netip.Addr{}}
}

// rig makes the fediverse of hosts, the workers that deliver to it, and
// the worker that looks mentions up in it.
func (w *mentionWorld) rig(t *testing.T, hosts ...string) {
	t.Helper()
	w.delivWorld.rig(t, nil, hosts...)
	client := func(o outbound.Options) *outbound.Client {
		o = w.verse.Options(o)
		lookup := o.Lookup
		o.Lookup = func(ctx context.Context, host string) ([]netip.Addr, error) {
			if w.onLookup != nil {
				w.onLookup(host)
			}
			if a, ok := w.names[host]; ok {
				return []netip.Addr{a}, nil
			}
			return lookup(ctx, host)
		}
		c, err := outbound.New(o)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(c.CloseIdleConnections)
		return c
	}
	w.fetcher = must[*app.Fetcher](t)(app.NewFetcher(app.FetcherDeps{
		Docs: client(app.DocumentOptions()), WebFinger: client(app.WebFingerOptions()), Store: w.s, Federation: w.sender,
		Clock: w.clock,
	}))
	w.resolve = w.resolverWith(t, w.queued)
}

// resolverWith returns the worker that looks mentions up in the world's
// fediverse, queueing through j.
func (w *mentionWorld) resolverWith(t *testing.T, j app.Jobs) *app.ResolveMentionsWorker {
	t.Helper()
	return must[*app.ResolveMentionsWorker](t)(app.NewResolveMentionsWorker(app.ResolveMentionsDeps{
		Store: w.s, Fetcher: w.fetcher, Renderer: w.renderer, Base: baseURL(t, httpsBase), Jobs: j, Clock: w.clock,
	}))
}

// mentioning publishes a post of ann's blog with the text s, and returns
// its ID and its row.
func (w *mentionWorld) mentioning(t *testing.T, s string) (account.PublicID, int64) {
	t.Helper()
	id := w.create(t, w.ann, titled("Hi", s), app.HowPublish)
	return id, w.idOfPost(t, id)
}

// resolveNow runs the job that looks up the mentions of the post row by
// hand, and fails the test on an error.
func (w *mentionWorld) resolveNow(t *testing.T, row int64) {
	t.Helper()
	if err := w.resolve.Work(t.Context(), &river.Job[app.ResolveMentionsArgs]{
		JobRow: &rivertype.JobRow{Attempt: 1, MaxAttempts: 12}, Args: app.ResolveMentionsArgs{Post: post.ID(row)},
	}); err != nil {
		t.Fatalf("resolve: %v", err)
	}
}

// createOf returns the outbox row of the Create of the post row.
func (w *mentionWorld) createOf(t *testing.T, row int64) int64 {
	t.Helper()
	var id int64
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT id FROM outbox WHERE post_id = ? AND kind = 'create'`, row).
		Scan(&id); err != nil {
		t.Fatalf("the post's Create: %v", err)
	}
	return id
}

// sendNow fans the activity id out by hand and delivers each of its
// deliveries.
func (w *mentionWorld) sendNow(t *testing.T, id int64) {
	t.Helper()
	for _, d := range w.fanOut(t, id) {
		if err := w.try(t, d, 1, 16); err != nil {
			t.Errorf("deliver: %v", err)
		}
	}
}

// fannedAtOnce returns the fan-outs queued through w.queued that run at
// once, not held.
func (w *mentionWorld) fannedAtOnce() []app.FederateArgs {
	w.queued.mu.Lock()
	defer w.queued.mu.Unlock()
	var out []app.FederateArgs
	for _, a := range w.queued.args {
		if f, ok := a.(app.FederateArgs); ok && !f.Held {
			out = append(out, f)
		}
	}
	return out
}

// page returns the HTML of the post id's page, as a stranger reads it.
func (w *mentionWorld) page(t *testing.T, id account.PublicID) string {
	t.Helper()
	return w.postPage(t, stranger(), w.ann, w.slugOf(t, id)).Post.Render.Body.String()
}

// linkTo returns how a mention written as written, linked to href,
// renders in a post of a writer with the safe set.
func linkTo(href, written string) string {
	return `<a class="u-url mention" href="` + href + `" rel="ugc nofollow">` + written + `</a>`
}

// spanOf returns how a mention written as written, not found, renders.
func spanOf(written string) string { return `<span class="mention">` + written + `</span>` }

// mentionTags returns the hrefs of the Mention tags of the Create body.
func mentionTags(t *testing.T, body []byte) []string {
	t.Helper()
	doc := fedDoc(t, body)
	obj, ok := doc["object"].(map[string]any)
	if !ok {
		t.Fatalf("the activity has no object: %s", body)
	}
	tags, ok := obj["tag"].([]any)
	if !ok {
		return nil
	}
	var out []string
	for _, tag := range tags {
		m, ok := tag.(map[string]any)
		if !ok || m["type"] != "Mention" {
			continue
		}
		href, ok := m["href"].(string)
		if !ok {
			t.Fatalf("a Mention tag has no href: %s", body)
		}
		out = append(out, href)
	}
	return out
}

// TestPublishWithMentionsHoldsTheCopy: a post published with a mention
// queues the job that looks it up, and its Create's fan-out 30 s later; a
// post with none queues its fan-out at once and no lookup; a mention in
// code is none.
func TestPublishWithMentionsHoldsTheCopy(t *testing.T) {
	t.Parallel()
	w := newSendWorld(t)
	w.create(t, w.ann, titled("Plain", "No one here, `@a@e.org` in code."), app.HowPublish)
	id := w.create(t, w.ann, titled("Hi", "Hello @alice@social.example."), app.HowPublish)
	rows := w.outbox(t)
	if len(rows) != 2 {
		t.Fatalf("the outbox holds %+v, want two Creates", rows)
	}
	w.postJobs.mu.Lock()
	defer w.postJobs.mu.Unlock()
	var resolves []app.ResolveMentionsArgs
	var atOnce []app.FederateArgs
	for _, a := range w.postJobs.args {
		switch a := a.(type) {
		case app.ResolveMentionsArgs:
			resolves = append(resolves, a)
		case app.FederateArgs:
			if !a.Held {
				atOnce = append(atOnce, a)
			}
		}
	}
	if want := []app.ResolveMentionsArgs{{Post: post.ID(w.postIDOf(t, id))}}; len(resolves) != 1 || resolves[0] != want[0] {
		t.Errorf("lookups queued: %+v, want %+v", resolves, want)
	}
	if len(atOnce) != 1 || atOnce[0].Outbox != rows[0].id {
		t.Errorf("fan-outs queued at once: %+v, want the plain post's, %d", atOnce, rows[0].id)
	}
	var held []timedJob
	for _, j := range w.postJobs.at {
		if _, ok := j.args.(app.FederateArgs); ok {
			held = append(held, j)
		}
	}
	if len(held) != 1 || held[0].args != (app.FederateArgs{Outbox: rows[1].id, Held: true}) ||
		!held[0].at.Equal(w.now().Add(30*time.Second)) {
		t.Errorf("fan-outs held: %+v, want the mentioning post's at %v", held, w.now().Add(30*time.Second))
	}
}

// TestResolveLinksAndNotifies: the job finds the mentioned account,
// stores it, draws the post again with its link, adds its inbox to the
// Create, which has not fanned out, and queues the fan-out at once; the
// account's inbox gets the Create, whose tag holds its mention; the page
// shows the link. The drawing again sends nothing of its own; and the
// held fan-out, run after, finds the Create fanned out and stops.
func TestResolveLinksAndNotifies(t *testing.T) {
	t.Parallel()
	w := newMentionWorld(t)
	w.rig(t, "social.example")
	alice := w.verse.Account("social.example", "alice")
	id, row := w.mentioning(t, "Hello @Alice@social.example, and @alice@social.example again.")
	create := w.createOf(t, row)
	if n := w.count(t, `SELECT count(*) FROM outbox_inboxes WHERE outbox_id = ?`, create); n != 0 {
		t.Fatalf("the Create reaches %d inboxes before the lookup, want none", n)
	}
	w.resolveNow(t, row)

	page := w.page(t, id)
	for _, want := range []string{linkTo(alice.ID(), "@Alice@social.example"), linkTo(alice.ID(), "@alice@social.example")} {
		if !strings.Contains(page, want) {
			t.Errorf("the page is %q, want it to hold %q", page, want)
		}
	}
	if n := w.count(t, `SELECT count(*) FROM post_mentions WHERE post_id = ? AND written = '@Alice@social.example' AND link = ?`,
		row, alice.ID()); n != 1 {
		t.Errorf("%d mentions stored, want the one as first written", n)
	}
	if n := len(w.outbox(t)); n != 1 {
		t.Errorf("the outbox holds %d activities, want the one Create: drawing again sends nothing", n)
	}
	if got := w.fannedAtOnce(); len(got) != 1 || got[0].Outbox != create {
		t.Fatalf("fan-outs queued at once: %+v, want the Create's", got)
	}
	deliveries := w.fanOut(t, create)
	// The held fan-out, run while those deliveries wait, finds the Create
	// fanned out and queues none of its own.
	if err := w.fan.Work(t.Context(), &river.Job[app.FederateArgs]{
		JobRow: &rivertype.JobRow{Attempt: 1, MaxAttempts: 12}, Args: app.FederateArgs{Outbox: create, Held: true},
	}); err != nil {
		t.Fatalf("the held fan-out: %v", err)
	}
	if n := len(w.recorded()) - len(deliveries); n != 0 {
		t.Errorf("the held fan-out queued %d deliveries after the Create fanned out, want none", n)
	}
	for _, d := range deliveries {
		if err := w.try(t, d, 1, 16); err != nil {
			t.Errorf("deliver: %v", err)
		}
	}
	got := w.posts(alice.SharedInbox())
	if len(got) != 1 {
		t.Fatalf("alice's server's inbox got %d deliveries, want 1", len(got))
	}
	if tags := mentionTags(t, got[0].Body); len(tags) != 1 || tags[0] != alice.ID() {
		t.Errorf("the Create's mentions are %v, want alice's", tags)
	}
	if !strings.Contains(string(got[0].Body), "u-url mention") {
		t.Errorf("the Create's content does not link the mention: %s", got[0].Body)
	}
}

// TestLocalMentionNeedsNoNetwork: a mention of a blog of this site on the
// fediverse is found with no request, linked to the blog's page and named
// in the Create; one of a hidden blog, or of no blog, stays text.
func TestLocalMentionNeedsNoNetwork(t *testing.T) {
	t.Parallel()
	w := newMentionWorld(t)
	w.rig(t, "social.example")
	bob := w.blogOf(t, "bob", "blog")
	hid := w.blogOf(t, "hid", "blog")
	w.settle(t, hid, func(f *app.SettingsForm) { f.Visibility = "unlisted" })
	id, row := w.mentioning(t, "Hi @bob@blog.example, @hid@blog.example and @nobody@blog.example.")
	w.resolveNow(t, row)
	if n := len(w.verse.Requests()); n != 0 {
		t.Errorf("%d requests to other servers, want none", n)
	}
	page := w.page(t, id)
	if want := linkTo(httpsBase+"/bob/", "@bob@blog.example"); !strings.Contains(page, want) {
		t.Errorf("the page is %q, want it to hold %q", page, want)
	}
	for _, m := range []string{"@hid@blog.example", "@nobody@blog.example"} {
		if !strings.Contains(page, spanOf(m)) {
			t.Errorf("the page is %q, want %s as text", page, m)
		}
	}
	create := w.createOf(t, row)
	if n := w.count(t, `SELECT count(*) FROM outbox_inboxes WHERE outbox_id = ?`, create); n != 0 {
		t.Errorf("the Create reaches %d inboxes, want none: the blog is on this site", n)
	}
	body := must[[]byte](t)(w.docs.Body(t.Context(), must[storedb.Outbox](t)(w.s.Queries().OutboxByID(t.Context(), create)), w.now()))
	if tags := mentionTags(t, body); len(tags) != 1 || tags[0] != httpsBase+"/users/"+bob.blog.PublicID.String() {
		t.Errorf("the Create's mentions are %v, want bob's blog's actor", tags)
	}
}

// TestFailedLookupLeavesText: a lookup that takes longer than 5 s, its
// WebFinger answered at once but its account's document slow, one the
// server answers 404, and one of a server whose name leads to a private
// address each leave the mention text, reach no inbox, and fail nothing;
// the mention found beside them is linked.
func TestFailedLookupLeavesText(t *testing.T) {
	t.Parallel()
	w := newMentionWorld(t)
	inBubbleWith(t, func(t *testing.T) {
		w.names["private.example"] = netip.MustParseAddr("10.0.0.7")
		w.rig(t, "social.example", "slow.example", "private.example")
		alice := w.verse.Account("social.example", "alice")
		slow := w.verse.Account("slow.example", "slow")
		slow.Slow(time.Minute)
		w.verse.Account("social.example", "pointer").SelfLink(slow.ID())
		w.verse.Account("private.example", "inside")
		id, row := w.mentioning(t, "@alice@social.example @pointer@social.example @nobody@social.example @inside@private.example")
		start := time.Now()
		w.resolveNow(t, row)
		if took := time.Since(start); took > 6*time.Second {
			t.Errorf("the lookups took %v, want at most about 5 s", took)
		}
		page := w.page(t, id)
		if !strings.Contains(page, linkTo(alice.ID(), "@alice@social.example")) {
			t.Errorf("the page is %q, want alice linked", page)
		}
		for _, m := range []string{"@pointer@social.example", "@nobody@social.example", "@inside@private.example"} {
			if !strings.Contains(page, spanOf(m)) {
				t.Errorf("the page is %q, want %s as text", page, m)
			}
		}
		if n := w.count(t, `SELECT count(*) FROM post_mentions WHERE post_id = ?`, row); n != 1 {
			t.Errorf("%d mentions stored, want alice's alone", n)
		}
		if n := w.count(t, `SELECT count(*) FROM outbox_inboxes WHERE outbox_id = ?`, w.createOf(t, row)); n != 1 {
			t.Errorf("the Create reaches %d inboxes, want alice's alone", n)
		}
		for _, r := range w.verse.Requests() {
			if strings.Contains(r.URL, "private.example") {
				t.Errorf("a request reached the server at a private address: %s", r.URL)
			}
		}
	})
}

// TestEleventhMentionStaysText: of eleven mentions, the first ten are
// looked up and linked; the eleventh is not looked up, stays text and is
// not notified.
func TestEleventhMentionStaysText(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newMentionWorld(t)
	w.rig(t, "social.example")
	var accounts []*fedtest.Account
	var words []string
	for _, u := range []string{"a1", "a2", "a3", "a4", "a5", "a6", "a7", "a8", "a9", "a10", "a11"} {
		accounts = append(accounts, w.verse.Account("social.example", u))
		words = append(words, "@"+u+"@social.example")
	}
	id, row := w.mentioning(t, strings.Join(words, " "))
	w.resolveNow(t, row)
	page := w.page(t, id)
	for i, a := range accounts[:10] {
		if !strings.Contains(page, linkTo(a.ID(), words[i])) {
			t.Errorf("the page is %q, want %s linked", page, words[i])
		}
	}
	if !strings.Contains(page, spanOf(words[10])) {
		t.Errorf("the page is %q, want the eleventh mention as text", page)
	}
	for _, r := range accounts[10].Requests() {
		t.Errorf("the eleventh account was asked %s %s", r.Method, r.URL)
	}
	if n := w.count(t, `SELECT count(*) FROM post_mentions WHERE post_id = ?`, row); n != 10 {
		t.Errorf("%d mentions stored, want 10", n)
	}
}

// TestNoLookupWhileFederationIsOff: a post published while federation is
// off queues no lookup; a lookup queued before federation was turned off
// asks no server, stores nothing, leaves the mentions text, and keeps the
// links of a post whose mentions were found before.
func TestNoLookupWhileFederationIsOff(t *testing.T) {
	t.Parallel()
	w := newMentionWorld(t)
	w.rig(t, "social.example")
	w.verse.Account("social.example", "alice")
	_, found := w.mentioning(t, "Found @alice@social.example.")
	w.resolveNow(t, found)
	asked := len(w.verse.Requests())
	id, row := w.mentioning(t, "Hi @alice@social.example and @ann@blog.example.")
	if _, err := w.fed.Change(t.Context(), func(s *federation.Settings) error {
		s.Federation = site.Off
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	w.resolveNow(t, row)
	w.resolveNow(t, found)
	if n := len(w.verse.Requests()) - asked; n != 0 {
		t.Errorf("%d requests to other servers, want none", n)
	}
	if n := w.count(t, `SELECT count(*) FROM post_mentions WHERE post_id = ?`, row); n != 0 {
		t.Errorf("%d mentions stored, want none", n)
	}
	if n := w.count(t, `SELECT count(*) FROM post_mentions WHERE post_id = ?`, found); n != 1 {
		t.Errorf("the post found before keeps %d mentions, want 1", n)
	}
	if page := w.page(t, id); !strings.Contains(page, spanOf("@alice@social.example")) || !strings.Contains(page, spanOf("@ann@blog.example")) {
		t.Errorf("the page is %q, want both mentions as text", page)
	}

	w.postJobs.mu.Lock()
	queued := len(w.postJobs.args)
	w.postJobs.mu.Unlock()
	w.create(t, w.ann, titled("Off", "Hi @alice@social.example."), app.HowPublish)
	w.postJobs.mu.Lock()
	defer w.postJobs.mu.Unlock()
	for _, a := range w.postJobs.args[queued:] {
		if _, ok := a.(app.ResolveMentionsArgs); ok {
			t.Errorf("a post published while federation is off queued %+v", a)
		}
	}
}

// TestNoLookupForAHiddenBlog: a lookup queued before the blog was hidden
// asks no server and stores nothing.
func TestNoLookupForAHiddenBlog(t *testing.T) {
	t.Parallel()
	w := newMentionWorld(t)
	w.rig(t, "social.example")
	w.verse.Account("social.example", "alice")
	_, row := w.mentioning(t, "Hi @alice@social.example.")
	w.settle(t, w.ann, func(f *app.SettingsForm) { f.Visibility = "unlisted" })
	w.resolveNow(t, row)
	if n := len(w.verse.Requests()); n != 0 {
		t.Errorf("%d requests to other servers, want none", n)
	}
	if n := w.count(t, `SELECT count(*) FROM post_mentions WHERE post_id = ?`, row); n != 0 {
		t.Errorf("%d mentions stored, want none", n)
	}
}

// TestBlockedMentionIsNotNotified: an account the blog blocks is not
// fetched, and its mention stays text, without an inbox or a tag; an
// account on a blocked server, and one on a server the allow-list leaves
// out, are not looked up and stay text.
func TestBlockedMentionIsNotNotified(t *testing.T) {
	t.Parallel()
	w := newMentionWorld(t)
	w.rig(t, "social.example", "shun.example", "blocked.example", "other.example")
	ok := w.verse.Account("social.example", "ok")
	shunned := w.verse.Account("shun.example", "shunned")
	moved := w.verse.Account("shun.example", "moved")
	w.verse.Account("blocked.example", "far")
	w.verse.Account("other.example", "away")
	for iri, handle := range map[string]string{shunned.ID(): shunned.Handle(), moved.ID(): "old@shun.example"} {
		exec(t, w.s, `INSERT INTO blog_blocks (public_id, blog_id, actor_iri, handle, created_at) VALUES (?, ?, ?, ?, 1)`,
			newPublicID(t).String(), int64(w.ann.blog.ID), iri, handle)
	}
	if _, err := w.fed.Block(t.Context(), app.ByOperator{}, must[federation.Domain](t)(federation.ParseDomain("blocked.example"))); err != nil {
		t.Fatal(err)
	}
	id, row := w.mentioning(t, "@ok@social.example @shunned@shun.example @moved@shun.example @far@blocked.example @away@other.example")
	// The allow-list mode, listing social.example and shun.example, from
	// now on.
	for _, d := range []string{"social.example", "shun.example"} {
		if _, err := w.fed.Allow(t.Context(), app.ByOperator{}, must[federation.Domain](t)(federation.ParseDomain(d))); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := w.fed.Change(t.Context(), func(s *federation.Settings) error {
		s.Mode = federation.ModeAllowList
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	w.resolveNow(t, row)
	for _, r := range w.verse.Requests() {
		if strings.Contains(r.URL, "blocked.example") || strings.Contains(r.URL, "other.example") {
			t.Errorf("a server the lists refuse was asked %s %s", r.Method, r.URL)
		}
	}
	if n := len(shunned.Requests()); n != 0 {
		t.Errorf("the blocked account's server was asked %d times about it, want none", n)
	}
	for _, r := range w.verse.Requests() {
		if r.URL == moved.ID() {
			t.Error("an account blocked under another handle was fetched")
		}
	}
	page := w.page(t, id)
	for _, m := range []string{"@shunned@shun.example", "@moved@shun.example", "@far@blocked.example", "@away@other.example"} {
		if !strings.Contains(page, spanOf(m)) {
			t.Errorf("the page is %q, want %s as text", page, m)
		}
	}
	create := w.createOf(t, row)
	inboxes := w.count(t, `SELECT count(*) FROM outbox_inboxes WHERE outbox_id = ?`, create)
	if n := w.count(t, `SELECT count(*) FROM outbox_inboxes WHERE outbox_id = ? AND host = 'shun.example'`, create); n != 0 || inboxes != 1 {
		t.Errorf("the Create reaches %d inboxes, %d of them the blocked account's, want ok's alone", inboxes, n)
	}
	w.sendNow(t, create)
	got := w.posts(ok.SharedInbox())
	if len(got) != 1 {
		t.Fatalf("ok's server's inbox got %d deliveries, want 1", len(got))
	}
	if tags := mentionTags(t, got[0].Body); len(tags) != 1 || tags[0] != ok.ID() {
		t.Errorf("the Create's mentions are %v, want ok's alone", tags)
	}
	if n := len(w.posts(shunned.SharedInbox())) + len(w.posts(shunned.Inbox())); n != 0 {
		t.Errorf("the blocked account got %d deliveries, want none", n)
	}
}

// TestLateMentionsGetNothingMore: a lookup that ends after the Create has
// fanned out, its follower's delivery still waiting, links the mention on
// the page, but adds no inbox to the
// Create and queues no fan-out: the account found late is not notified.
func TestLateMentionsGetNothingMore(t *testing.T) {
	t.Parallel()
	w := newMentionWorld(t)
	w.rig(t, "social.example", "other.example")
	alice := w.verse.Account("social.example", "alice")
	// A follower elsewhere, whose delivery still waits when the lookup
	// ends.
	w.follower(t, "other.example", "fan", ownInbox)
	id, row := w.mentioning(t, "Hi @alice@social.example.")
	create := w.createOf(t, row)
	if n := w.count(t, `SELECT count(*) FROM outbox_inboxes WHERE outbox_id = ?`, create); n != 1 {
		t.Fatalf("the Create reaches %d inboxes, want the follower's", n)
	}
	// The held fan-out runs first, 30 s on.
	if err := w.fan.Work(t.Context(), &river.Job[app.FederateArgs]{
		JobRow: &rivertype.JobRow{Attempt: 1, MaxAttempts: 12}, Args: app.FederateArgs{Outbox: create, Held: true},
	}); err != nil {
		t.Fatalf("the held fan-out: %v", err)
	}
	w.resolveNow(t, row)
	if page := w.page(t, id); !strings.Contains(page, linkTo(alice.ID(), "@alice@social.example")) {
		t.Errorf("the page is %q, want alice linked", page)
	}
	if n := w.count(t, `SELECT count(*) FROM outbox_inboxes WHERE host = 'social.example'`); n != 0 {
		t.Errorf("%d inboxes of alice added, want none", n)
	}
	if got := w.fannedAtOnce(); len(got) != 0 {
		t.Errorf("fan-outs queued at once: %+v, want none", got)
	}
	if n := len(w.outbox(t)); n > 1 {
		t.Errorf("the outbox holds %d activities, want no new one", n)
	}
	if n := len(w.posts(alice.SharedInbox())); n != 0 {
		t.Errorf("alice got %d deliveries, want none", n)
	}
}

// TestMentionLinksOutliveDrawingAgain: a post drawn again by a rerender
// job, and a post edited, keep the links of the mentions found.
func TestMentionLinksOutliveDrawingAgain(t *testing.T) {
	t.Parallel()
	w := newMentionWorld(t)
	w.rig(t, "social.example")
	alice := w.verse.Account("social.example", "alice")
	id, row := w.mentioning(t, "Hi @alice@social.example.")
	w.resolveNow(t, row)
	want := linkTo(alice.ID(), "@alice@social.example")

	w.staleAll(t)
	rw := must[*app.RerenderWorker](t)(app.NewRerenderWorker(w.renderer))
	if err := rw.Work(t.Context(), &river.Job[app.RerenderArgs]{
		JobRow: &rivertype.JobRow{Attempt: 1, MaxAttempts: 12}, Args: app.RerenderArgs{Scope: app.RerenderPost, ID: row},
	}); err != nil {
		t.Fatalf("rerender: %v", err)
	}
	if n := w.count(t, `SELECT count(*) FROM revisions WHERE post_id = ? AND html LIKE ?`, row, "%"+want+"%"); n == 0 {
		t.Error("the post drawn again by a rerender job lost its link")
	}

	w.staleAll(t)
	if page := w.page(t, id); !strings.Contains(page, want) {
		t.Errorf("the page drawn again as it is read is %q, want it to hold %q", page, want)
	}

	// Made, then published: version 1.
	w.saved(t, w.ann, id, post.Version(1), titled("Hi", "Hi again @alice@social.example."), app.HowPublish)
	if page := w.page(t, id); !strings.Contains(page, want) {
		t.Errorf("the edited page is %q, want it to hold %q", page, want)
	}
}

// TestCreateGoesOnceLookupsFinish: run by the job queue, a post's Create
// reaches the account it mentions as soon as the lookup is done, well
// before the 30 s its fan-out is held for.
func TestCreateGoesOnceLookupsFinish(t *testing.T) {
	t.Parallel()
	w := newMentionWorld(t)
	_, row := w.mentioning(t, "Hi @alice@social.example.")
	inBubbleWith(t, func(t *testing.T) {
		w.rig(t, "social.example")
		alice := w.verse.Account("social.example", "alice")
		c := w.jobsClient(t, func(ws *river.Workers) error {
			return river.AddWorkerSafely(ws, w.resolverWith(t, jobs.Running{}))
		})
		w.replay(t, c)
		stop := running(t, c)
		time.Sleep(10 * time.Second)
		got := w.posts(alice.SharedInbox())
		stop()
		if len(got) != 1 {
			t.Fatalf("alice got %d deliveries 10 s in, want 1", len(got))
		}
		if tags := mentionTags(t, got[0].Body); len(tags) != 1 || tags[0] != alice.ID() {
			t.Errorf("the Create's mentions are %v, want alice's", tags)
		}
		if n := w.count(t, `SELECT count(*) FROM post_mentions WHERE post_id = ?`, row); n != 1 {
			t.Errorf("%d mentions stored, want 1", n)
		}
	})
}

// TestCopyWaitsAtMostThirtySeconds: a lookup that never ends holds the
// post's Create back 30 s, and no longer: it then goes to the blog's
// follower without the mention.
func TestCopyWaitsAtMostThirtySeconds(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newMentionWorld(t)
	_, row := w.mentioning(t, "Hi @alice@social.example.")
	inBubbleWith(t, func(t *testing.T) {
		w.rig(t, "social.example")
		w.verse.Account("social.example", "alice")
		fan := w.follower(t, "social.example", "fan", ownInbox)
		// The follower joins the Create's inboxes as the publish copied them.
		exec(t, w.s, `INSERT INTO outbox_inboxes (outbox_id, inbox, host) VALUES (?, ?, 'social.example')`,
			w.createOf(t, row), fan.Inbox())
		c := w.jobsClient(t, func(ws *river.Workers) error { return river.AddWorkerSafely(ws, hangingResolve{}) })
		w.replay(t, c)
		stop := running(t, c)
		time.Sleep(25 * time.Second)
		if n := len(w.posts(fan.Inbox())); n != 0 {
			t.Errorf("the follower got %d deliveries 25 s in, want none yet", n)
		}
		time.Sleep(20 * time.Second)
		got := w.posts(fan.Inbox())
		stop()
		if len(got) != 1 {
			t.Fatalf("the follower got %d deliveries 45 s in, want 1", len(got))
		}
		if tags := mentionTags(t, got[0].Body); len(tags) != 0 {
			t.Errorf("the Create's mentions are %v, want none", tags)
		}
	})
}

// hangingResolve is a job that looks up a post's mentions and never ends
// until its context does.
type hangingResolve struct {
	river.WorkerDefaults[app.ResolveMentionsArgs]
}

func (hangingResolve) Work(ctx context.Context, _ *river.Job[app.ResolveMentionsArgs]) error {
	<-ctx.Done()
	return ctx.Err()
}

// replay queues through c, at the same offsets from now, what the post's
// publication queued through w.postJobs: the lookup, and the held
// fan-out.
func (w *mentionWorld) replay(t *testing.T, c app.Jobs) {
	t.Helper()
	w.postJobs.mu.Lock()
	args := append([]river.JobArgs(nil), w.postJobs.args...)
	at := append([]timedJob(nil), w.postJobs.at...)
	w.postJobs.mu.Unlock()
	if err := w.s.InSQLTx(t.Context(), func(tx *sql.Tx, _ *storedb.Queries) error {
		for _, a := range args {
			if _, ok := a.(app.ResolveMentionsArgs); ok {
				if _, err := c.InsertTx(t.Context(), tx, a); err != nil {
					return err
				}
			}
		}
		for _, j := range at {
			if _, ok := j.args.(app.FederateArgs); ok {
				if _, err := c.InsertTxAt(t.Context(), tx, j.args, time.Now().Add(j.at.Sub(w.now()))); err != nil {
					return err
				}
			}
		}
		return nil
	}); err != nil {
		t.Fatal(errors.Join(errors.New("replay"), err))
	}
}

// TestRemovedMentionGetsNoUpdate: after an edit takes a mention out of a
// post, its Update neither reaches the account no longer mentioned nor
// tags it, and the object served names it no more; a mention that stays,
// written in other case, is still tagged and still reached.
func TestRemovedMentionGetsNoUpdate(t *testing.T) {
	t.Parallel()
	w := newMentionWorld(t)
	w.rig(t, "social.example", "other.example")
	alice := w.verse.Account("social.example", "alice")
	bob := w.verse.Account("other.example", "bob")
	id, row := w.mentioning(t, "Hi @alice@social.example and @bob@other.example.")
	w.resolveNow(t, row)
	w.sendNow(t, w.createOf(t, row))
	if n := len(w.posts(bob.SharedInbox())); n != 1 {
		t.Fatalf("bob got %d Creates, want 1", n)
	}

	// Made, then published: version 1.
	w.saved(t, w.ann, id, post.Version(1), titled("Hi", "Hi again @Alice@social.example."), app.HowPublish)
	var update int64
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT id FROM outbox WHERE post_id = ? AND kind = 'update'`, row).Scan(&update); err != nil {
		t.Fatalf("the edit queued no Update: %v", err)
	}
	if n := w.count(t, `SELECT count(*) FROM outbox_inboxes WHERE outbox_id = ? AND host = 'other.example'`, update); n != 0 {
		t.Errorf("the Update reaches %d inboxes of bob's server, want none", n)
	}
	if n := w.count(t, `SELECT count(*) FROM outbox_inboxes WHERE outbox_id = ? AND host = 'social.example'`, update); n != 1 {
		t.Errorf("the Update reaches %d inboxes of alice's server, want 1", n)
	}
	body := must[[]byte](t)(w.docs.Body(t.Context(), must[storedb.Outbox](t)(w.s.Queries().OutboxByID(t.Context(), update)), w.now()))
	if tags := mentionTags(t, body); len(tags) != 1 || tags[0] != alice.ID() {
		t.Errorf("the Update's mentions are %v, want alice's alone", tags)
	}
	obj := must[[]byte](t)(w.docs.Object(t.Context(), ref(t, w.ann, id, 1)))
	if tags := mentionTags(t, []byte(`{"object":`+string(obj)+`}`)); len(tags) != 1 || tags[0] != alice.ID() {
		t.Errorf("the served object's mentions are %v, want alice's alone", tags)
	}
	w.sendNow(t, update)
	if n := len(w.posts(bob.SharedInbox())); n != 1 {
		t.Errorf("bob got %d deliveries, want the Create alone", n)
	}
	if n := len(w.posts(alice.SharedInbox())); n != 2 {
		t.Errorf("alice got %d deliveries, want the Create and the Update", n)
	}
}

// postQueued returns what the post's saves queued through w.postJobs so
// far: the lookups of mentions, and the fan-outs held.
func (w *mentionWorld) postQueued() ([]app.ResolveMentionsArgs, []timedJob) {
	w.postJobs.mu.Lock()
	defer w.postJobs.mu.Unlock()
	var resolves []app.ResolveMentionsArgs
	for _, a := range w.postJobs.args {
		if r, ok := a.(app.ResolveMentionsArgs); ok {
			resolves = append(resolves, r)
		}
	}
	var held []timedJob
	for _, j := range w.postJobs.at {
		if f, ok := j.args.(app.FederateArgs); ok && f.Held {
			held = append(held, j)
		}
	}
	return resolves, held
}

// postFannedAtOnce reports whether the post's saves queued the fan-out
// of the activity outbox at once, not held.
func (w *mentionWorld) postFannedAtOnce(outbox int64) bool {
	w.postJobs.mu.Lock()
	defer w.postJobs.mu.Unlock()
	return slices.Contains(w.postJobs.args, river.JobArgs(app.FederateArgs{Outbox: outbox}))
}

// updateOf returns the outbox row of the newest Update of the post row.
func (w *mentionWorld) updateOf(t *testing.T, row int64) int64 {
	t.Helper()
	var id int64
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT id FROM outbox WHERE post_id = ? AND kind = 'update'
		ORDER BY id DESC LIMIT 1`, row).Scan(&id); err != nil {
		t.Fatalf("the post's Update: %v", err)
	}
	return id
}

// requestsTo returns how many requests the world's fediverse got for the
// host.
func (w *mentionWorld) requestsTo(host string) int {
	n := 0
	for _, r := range w.verse.Requests() {
		if strings.Contains(r.URL, "://"+host+"/") {
			n++
		}
	}
	return n
}

// TestEditAddingAMentionLooksItUp: an edit of a public post that adds a
// mention queues the lookup the first publication queues, and holds the
// Update's fan-out as the Create's is held; the lookup finds the new
// account without looking up the one found before, adds its inbox to the
// Update and queues the fan-out at once; the Update tags both accounts,
// and the new one's inbox gets it.
func TestEditAddingAMentionLooksItUp(t *testing.T) {
	t.Parallel()
	w := newMentionWorld(t)
	w.rig(t, "social.example", "other.example")
	alice := w.verse.Account("social.example", "alice")
	bob := w.verse.Account("other.example", "bob")
	id, row := w.mentioning(t, "Hi @alice@social.example.")
	w.resolveNow(t, row)
	w.sendNow(t, w.createOf(t, row))
	resolves, held := w.postQueued()

	// Made, then published: version 1.
	w.saved(t, w.ann, id, post.Version(1), titled("Hi", "Hi @alice@social.example and @bob@other.example."),
		app.HowPublish)
	update := w.updateOf(t, row)
	nowResolves, nowHeld := w.postQueued()
	if len(nowResolves) != len(resolves)+1 || nowResolves[len(nowResolves)-1] != (app.ResolveMentionsArgs{Post: post.ID(row)}) {
		t.Fatalf("lookups queued: %+v, want one more for the post", nowResolves)
	}
	if len(nowHeld) != len(held)+1 || nowHeld[len(nowHeld)-1].args != (app.FederateArgs{Outbox: update, Held: true}) ||
		!nowHeld[len(nowHeld)-1].at.Equal(w.now().Add(30*time.Second)) {
		t.Fatalf("fan-outs held: %+v, want the Update's at %v", nowHeld, w.now().Add(30*time.Second))
	}

	aliceAsked := w.requestsTo("social.example")
	w.resolveNow(t, row)
	if n := w.requestsTo("social.example") - aliceAsked; n != 0 {
		t.Errorf("%d requests to alice's server after the edit, want none: she was found before", n)
	}
	if page := w.page(t, id); !strings.Contains(page, linkTo(bob.ID(), "@bob@other.example")) ||
		!strings.Contains(page, linkTo(alice.ID(), "@alice@social.example")) {
		t.Errorf("the page is %q, want alice and bob linked", page)
	}
	if got := w.fannedAtOnce(); len(got) == 0 || got[len(got)-1].Outbox != update {
		t.Fatalf("fan-outs queued at once: %+v, want the Update's last", got)
	}
	if n := w.count(t, `SELECT count(*) FROM outbox_inboxes WHERE outbox_id = ? AND host = 'other.example'`, update); n != 1 {
		t.Errorf("the Update reaches %d inboxes of bob's server, want 1", n)
	}
	w.sendNow(t, update)
	got := w.posts(bob.SharedInbox())
	if len(got) != 1 {
		t.Fatalf("bob got %d deliveries, want the Update", len(got))
	}
	if typ := fedDoc(t, got[0].Body)["type"]; typ != "Update" {
		t.Errorf("bob got a %v, want an Update", typ)
	}
	if tags := mentionTags(t, got[0].Body); len(tags) != 2 || !slices.Contains(tags, alice.ID()) ||
		!slices.Contains(tags, bob.ID()) {
		t.Errorf("the Update's mentions are %v, want alice's and bob's", tags)
	}
	if n := len(w.posts(alice.SharedInbox())); n != 2 {
		t.Errorf("alice got %d deliveries, want the Create and the Update", n)
	}
}

// TestEditKeepingMentionsLooksNothingUp: an edit of a public post whose
// mentions are those it had, one written in other case, and one that was
// not found before, queues no lookup and sends its Update at once.
func TestEditKeepingMentionsLooksNothingUp(t *testing.T) {
	t.Parallel()
	w := newMentionWorld(t)
	w.rig(t, "social.example")
	w.verse.Account("social.example", "alice")
	id, row := w.mentioning(t, "Hi @alice@social.example and @nobody@social.example.")
	w.resolveNow(t, row)
	resolves, held := w.postQueued()
	before := len(w.verse.Requests())

	// Made, then published: version 1.
	w.saved(t, w.ann, id, post.Version(1), titled("Hi", "Hello @Alice@social.example and @nobody@social.example."),
		app.HowPublish)
	update := w.updateOf(t, row)
	nowResolves, nowHeld := w.postQueued()
	if len(nowResolves) != len(resolves) {
		t.Errorf("lookups queued: %+v, want none after the edit", nowResolves[len(resolves):])
	}
	if len(nowHeld) != len(held) {
		t.Errorf("fan-outs held: %+v, want none after the edit", nowHeld[len(held):])
	}
	if !w.postFannedAtOnce(update) {
		t.Errorf("the Update's fan-out is not queued at once")
	}
	if n := len(w.verse.Requests()) - before; n != 0 {
		t.Errorf("%d requests to other servers after the edit, want none", n)
	}
}

// TestEditAddingAMentionNotFound: a mention an edit adds that is not
// found stays text, the mentions found before stay linked and stored,
// the job fails nothing, and the Update goes to the accounts found.
func TestEditAddingAMentionNotFound(t *testing.T) {
	t.Parallel()
	w := newMentionWorld(t)
	w.rig(t, "social.example")
	alice := w.verse.Account("social.example", "alice")
	id, row := w.mentioning(t, "Hi @alice@social.example.")
	w.resolveNow(t, row)

	// Made, then published: version 1.
	w.saved(t, w.ann, id, post.Version(1), titled("Hi", "Hi @alice@social.example and @nobody@social.example."),
		app.HowPublish)
	update := w.updateOf(t, row)
	w.resolveNow(t, row)
	page := w.page(t, id)
	if !strings.Contains(page, linkTo(alice.ID(), "@alice@social.example")) || !strings.Contains(page, spanOf("@nobody@social.example")) {
		t.Errorf("the page is %q, want alice linked and nobody as text", page)
	}
	if n := w.count(t, `SELECT count(*) FROM post_mentions WHERE post_id = ?`, row); n != 1 {
		t.Errorf("%d mentions stored, want alice's alone", n)
	}
	w.sendNow(t, update)
	got := w.posts(alice.SharedInbox())
	if len(got) != 1 {
		t.Fatalf("alice got %d deliveries, want the Update", len(got))
	}
	if tags := mentionTags(t, got[0].Body); len(tags) != 1 || tags[0] != alice.ID() {
		t.Errorf("the Update's mentions are %v, want alice's alone", tags)
	}
}

// TestEditDuringALookupIsLookedUpAgain: a lookup that began on the post
// as it was published, and ends after an edit removed one of its mentions
// and added another, stores nothing and releases nothing: it queues the
// lookup again. That lookup, of the edited post, stores and notifies its
// mentions alone: the account the edit removed gets neither the Create nor
// the Update, and the one it added gets both.
func TestEditDuringALookupIsLookedUpAgain(t *testing.T) {
	t.Parallel()
	w := newMentionWorld(t)
	w.rig(t, "social.example", "carol.example", "other.example")
	alice := w.verse.Account("social.example", "alice")
	carol := w.verse.Account("carol.example", "carol")
	bob := w.verse.Account("other.example", "bob")
	id, row := w.mentioning(t, "Hi @alice@social.example and @carol@carol.example.")
	create := w.createOf(t, row)

	held, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	w.onLookup = func(host string) {
		if host == "carol.example" {
			once.Do(func() {
				close(held)
				<-release
			})
		}
	}
	done := make(chan error, 1)
	go func() {
		done <- w.resolve.Work(t.Context(), &river.Job[app.ResolveMentionsArgs]{
			JobRow: &rivertype.JobRow{Attempt: 1, MaxAttempts: 12}, Args: app.ResolveMentionsArgs{Post: post.ID(row)},
		})
	}()
	<-held
	// Made, then published: version 1.
	w.saved(t, w.ann, id, post.Version(1), titled("Hi", "Hi @alice@social.example and @bob@other.example."),
		app.HowPublish)
	update := w.updateOf(t, row)
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("the first lookup: %v", err)
	}
	if n := w.count(t, `SELECT count(*) FROM post_mentions WHERE post_id = ?`, row); n != 0 {
		t.Errorf("the lookup of the old text stored %d mentions, want none", n)
	}
	if n := w.count(t, `SELECT count(*) FROM outbox_inboxes WHERE host = 'carol.example'`); n != 0 {
		t.Errorf("%d inboxes of the removed account in the outbox, want none", n)
	}
	if got := w.fannedAtOnce(); len(got) != 0 {
		t.Errorf("fan-outs queued at once: %+v, want none", got)
	}
	var again []app.ResolveMentionsArgs
	w.queued.mu.Lock()
	for _, a := range w.queued.args {
		if r, ok := a.(app.ResolveMentionsArgs); ok {
			again = append(again, r)
		}
	}
	w.queued.mu.Unlock()
	if len(again) != 1 || again[0] != (app.ResolveMentionsArgs{Post: post.ID(row)}) {
		t.Fatalf("lookups queued again: %+v, want the post's", again)
	}

	w.onLookup = nil
	w.resolveNow(t, row)
	if n := w.count(t, `SELECT count(*) FROM post_mentions WHERE post_id = ?`, row); n != 2 {
		t.Errorf("%d mentions stored, want alice's and bob's", n)
	}
	w.sendNow(t, create)
	w.sendNow(t, update)
	if n := len(w.posts(carol.SharedInbox())); n != 0 {
		t.Errorf("the removed account got %d deliveries, want none", n)
	}
	for who, a := range map[string]*fedtest.Account{"alice": alice, "bob": bob} {
		got := w.posts(a.SharedInbox())
		if len(got) != 2 {
			t.Errorf("%s got %d deliveries, want the Create and the Update", who, len(got))
			continue
		}
		for _, d := range got {
			if tags := mentionTags(t, d.Body); len(tags) != 2 || !slices.Contains(tags, alice.ID()) ||
				!slices.Contains(tags, bob.ID()) {
				t.Errorf("%s got an activity whose mentions are %v, want alice's and bob's", who, tags)
			}
		}
	}
}

// TestBlogThatLeftIsNotLinkedAgain: a mention of a blog of this site found
// before is checked again at each lookup, with no request: once the blog
// is no longer on the fediverse, the mention is text again.
func TestBlogThatLeftIsNotLinkedAgain(t *testing.T) {
	t.Parallel()
	w := newMentionWorld(t)
	w.rig(t, "social.example")
	bob := w.blogOf(t, "bob", "blog")
	id, row := w.mentioning(t, "Hi @bob@blog.example.")
	w.resolveNow(t, row)
	if page := w.page(t, id); !strings.Contains(page, linkTo(httpsBase+"/bob/", "@bob@blog.example")) {
		t.Fatalf("the page is %q, want bob's blog linked", page)
	}
	w.settle(t, bob, func(f *app.SettingsForm) { f.Visibility = "unlisted" })
	w.resolveNow(t, row)
	if page := w.page(t, id); !strings.Contains(page, spanOf("@bob@blog.example")) {
		t.Errorf("the page is %q, want the mention of the blog that left as text", page)
	}
	if n := w.count(t, `SELECT count(*) FROM post_mentions WHERE post_id = ?`, row); n != 0 {
		t.Errorf("%d mentions stored, want none", n)
	}
	if n := len(w.verse.Requests()); n != 0 {
		t.Errorf("%d requests to other servers, want none", n)
	}
}
