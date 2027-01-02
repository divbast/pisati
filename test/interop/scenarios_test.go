// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package interop_test

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/test/interop"
)

// The texts the scenarios publish. A titled post's text is longer than a
// summary, which is cut at 200 characters, so that its last word is in
// the full text alone.
const (
	articleTitle = "Rain on the square"
	articleStart = "The lamp was lit at dusk"
	articleText  = articleStart + ", and the street went quiet as the rain began to fall on the old stones of the " +
		"square. Nobody came by for an hour, and the baker closed his shutters one by one while the cat watched " +
		"from the step.\n\nThe last word of this post is " + articleLast + "."
	articleLast = "quince"
	noteText    = "A short note, sent whole: the kettle is on."
	editedText  = "A short note, sent whole: the kettle has boiled."
)

// expect is how a target shows what Pisati sends, where the two differ.
type expect struct {
	// article checks the status a titled post became.
	article func(s status, p post) error
	// rejectEndsFollow is whether a Reject of a follow the server's
	// account already made ends it there.
	rejectEndsFollow bool
	// captures picks the fixtures from the requests capture recorded at
	// its inbox from the reader's account, oldest first, and returns nil
	// until all are there.
	captures func(inbox []record) []fixture
	// keyDocument returns the document that lists the key keyID, of the
	// reader's account.
	keyDocument func(t *testing.T, x *world, keyID string) []byte
}

// expects holds each target's expectations, from its own file.
func expects(target interop.Target) expect {
	switch target {
	case interop.Mastodon:
		return mastodonExpect
	case interop.GoToSocial:
		return gotosocialExpect
	}
	return expect{}
}

// world is what every scenario of one target acts on: the lab, Pisati's
// writer, the reader on the target's server, the writer's blog, and the
// blog's account as the target's server holds it.
type world struct {
	lab    *interop.Lab
	w      *writer
	r      *reader
	blog   blog
	acct   remoteAccount
	expect expect
}

// scenario is one thing the lab proves against each target.
type scenario struct {
	name string
	run  func(t *testing.T, x *world)
}

// scenarios are run in this order on one lab, each leaving the reader
// following the blog, or saying why not.
var scenarios = []scenario{
	{"found by handle", foundByHandle},
	{"followed", followed},
	{"a titled post arrives as an article", titledPostArrives},
	{"an untitled post arrives as a note in full", untitledPostArrives},
	{"an edit arrives", editArrives},
	{"a removal arrives", removalArrives},
	{"a mention notifies", mentionNotifies},
	{"a like and a boost change the counts and back", reactionsCount},
	{"unfollowing takes effect", unfollowing},
	{"removing a follower takes effect", removingFollower},
	{"blocking an account takes effect", blockingAccount},
	{"a blocked server is refused", blockedServer},
	{"allow-list mode refuses a server not listed", allowList},
	{"a hidden blog cannot be fetched and keeps its followers", hiddenBlog},
	{"deleting a blog removes its account", deletingBlog},
	{"a report of the blog and a post reaches the admin", reportArrives},
	{"an unsigned fetch is refused", unsignedFetch},
	{"the signed requests are captured", captured},
}

// TestFederation brings the lab up for each target, in turn, and proves
// every scenario against it: Pisati's writer acts through the site's
// pages and command line, the reader through the target's client API,
// and each arrival is waited for by asking that API, for at most
// interop.ArriveWithin. IMAGE names Pisati's image; INTEROP_CAPTURE, when
// set, names the directory the captured requests are written to as
// fixtures.
func TestFederation(t *testing.T) {
	image := os.Getenv("IMAGE")
	if image == "" {
		t.Skip("IMAGE is unset, so there is no image to test: just interop sets it")
	}
	for _, target := range []interop.Target{interop.GoToSocial, interop.Mastodon} {
		t.Run(target.String(), func(t *testing.T) {
			lab := bringUp(t, image, target)
			t.Cleanup(func() {
				if t.Failed() {
					for _, service := range logged(target) {
						t.Logf("the end of %s's log:\n%s", service, lab.Logs(t.Context(), service, 400))
					}
				}
			})
			w := setUpWriter(t, lab)
			w.cli(t, "settings", "set", "blogs-per-account", "3")
			x := &world{lab: lab, w: w, r: newReader(t, lab), blog: w.blogNamed(t, ownerName), expect: expects(target)}
			w.setVisibility(t, x.blog, "public")
			for _, s := range scenarios {
				if !t.Run(s.name, func(t *testing.T) { s.run(t, x) }) && x.acct.ID == "" {
					t.Fatal("the blog was never found, so no later scenario can run")
				}
			}
		})
	}
}

// logged returns the services whose logs a failure shows.
func logged(target interop.Target) []string {
	if target == interop.Mastodon {
		return []string{"pisati", "capture", "mastodon-web", "mastodon-sidekiq"}
	}
	return []string{"pisati", "capture", "gotosocial"}
}

// readerHandle returns the reader's handle, as Pisati's followers page
// shows it.
func (x *world) readerHandle() string { return "@" + x.r.handle }

// listed reports whether the followers page of b lists the reader.
func (x *world) listed(t *testing.T, b blog) bool {
	t.Helper()
	ok, err := x.listedAt(t.Context(), b)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

// listedAt is listed, in ctx, and returns why it could not read the page.
func (x *world) listedAt(ctx context.Context, b blog) (bool, error) {
	rows, err := x.w.followersAt(ctx, b)
	_, ok := rows[x.readerHandle()]
	return ok, err
}

// follow has the reader follow the blog of the account acct, and waits
// until the follow is accepted and the followers page of b lists the
// reader.
func (x *world) follow(t *testing.T, b blog, acct remoteAccount) {
	t.Helper()
	x.r.act(t, "/api/v1/accounts/"+acct.ID+"/follow")
	await(t, "the follow of "+b.name+" is accepted", func(ctx context.Context) error {
		rel, err := x.r.relation(ctx, acct.ID)
		if err != nil {
			return err
		}
		if !rel.Following {
			return notYet("following %t, requested %t", rel.Following, rel.Requested)
		}
		listed, err := x.listedAt(ctx, b)
		switch {
		case err != nil:
			return err
		case !listed:
			return notYet("the followers page does not list %s", x.readerHandle())
		}
		return nil
	})
}

// ensureFollowing has the reader follow the blog, unless it does.
func (x *world) ensureFollowing(t *testing.T) {
	t.Helper()
	rel, err := x.r.relation(t.Context(), x.acct.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !rel.Following || !x.listed(t, x.blog) {
		x.follow(t, x.blog, x.acct)
	}
}

// awaitUnfollowed waits until the reader no longer follows nor asks to
// follow the blog, and the followers page no longer lists it.
func (x *world) awaitUnfollowed(t *testing.T, what string) {
	t.Helper()
	await(t, what, func(ctx context.Context) error {
		rel, err := x.r.relation(ctx, x.acct.ID)
		if err != nil {
			return err
		}
		if rel.Following || rel.Requested {
			return notYet("following %t, requested %t", rel.Following, rel.Requested)
		}
		listed, err := x.listedAt(ctx, x.blog)
		switch {
		case err != nil:
			return err
		case listed:
			return notYet("the followers page lists %s", x.readerHandle())
		}
		return nil
	})
}

// slug returns a new slug that starts with stem.
func slug(stem string) string { return stem + "-" + strings.ToLower(rand.Text()[:6]) }

func foundByHandle(t *testing.T, x *world) {
	acct, ok := x.r.findAccount(t, x.blog.handle())
	if !ok {
		t.Fatalf("%s finds no account %s", x.r.host, x.blog.handle())
	}
	x.acct = acct
}

func followed(t *testing.T, x *world) {
	x.follow(t, x.blog, x.acct)
}

func titledPostArrives(t *testing.T, x *world) {
	x.ensureFollowing(t)
	p := x.w.publish(t, x.blog, slug("rain"), articleTitle, articleText)
	x.r.arrived(t, "the titled post", x.acct.ID, p.object, func(s status) error { return x.expect.article(s, p) })
}

func untitledPostArrives(t *testing.T, x *world) {
	x.ensureFollowing(t)
	p := x.w.publish(t, x.blog, slug("note"), "", noteText)
	x.r.arrived(t, "the untitled post", x.acct.ID, p.object, func(s status) error {
		if !strings.Contains(s.Content, noteText) {
			return fmt.Errorf("the note's content is %q, want the whole text %q", s.Content, noteText)
		}
		return nil
	})
}

func editArrives(t *testing.T, x *world) {
	x.ensureFollowing(t)
	p := x.w.publish(t, x.blog, slug("kettle"), "", noteText)
	x.r.arrived(t, "the post", x.acct.ID, p.object, nil)
	x.w.edit(t, p, "", editedText)
	x.r.arrived(t, "the edit", x.acct.ID, p.object, func(s status) error {
		if !strings.Contains(s.Content, "has boiled") {
			return notYet("the content is still %q", s.Content)
		}
		return nil
	})
}

func removalArrives(t *testing.T, x *world) {
	x.ensureFollowing(t)
	p := x.w.publish(t, x.blog, slug("gone"), "", "This post is removed soon.")
	s := x.r.arrived(t, "the post", x.acct.ID, p.object, nil)
	x.w.deletePost(t, p)
	await(t, "the removal reaches "+x.r.host, func(ctx context.Context) error {
		code, err := x.r.call(ctx, http.MethodGet, "/api/v1/statuses/"+s.ID, nil, nil)
		switch {
		case err != nil:
			return err
		case code != http.StatusNotFound:
			return notYet("the status answers %d", code)
		}
		return nil
	})
}

func mentionNotifies(t *testing.T, x *world) {
	x.ensureFollowing(t)
	x.awaitMention(t, x.w.publish(t, x.blog, slug("hello"), "", "Hello "+x.readerHandle()+", the lamp is lit."))
}

// awaitMention waits until p, which mentions the reader, notifies it.
func (x *world) awaitMention(t *testing.T, p post) {
	t.Helper()
	await(t, "the mention notifies "+x.readerHandle(), func(ctx context.Context) error {
		list, err := x.r.notifications(ctx)
		if err != nil {
			return err
		}
		for _, n := range list {
			if n.Type == "mention" && n.Status != nil && n.Status.URI == p.object {
				return nil
			}
		}
		return notYet("no mention of %s among %d notifications", p.object, len(list))
	})
}

func reactionsCount(t *testing.T, x *world) {
	x.ensureFollowing(t)
	p := x.w.publish(t, x.blog, slug("lamp"), "", "Like this, or boost it.")
	s := x.r.arrived(t, "the post", x.acct.ID, p.object, nil)
	counts := func(what, likes, boosts string) {
		t.Helper()
		await(t, what, func(ctx context.Context) error {
			l, b, err := x.w.counts(ctx, p)
			if err != nil {
				return err
			}
			if l != likes || b != boosts {
				return notYet("the page shows likes %q and boosts %q", l, b)
			}
			return nil
		})
	}
	x.r.act(t, "/api/v1/statuses/"+s.ID+"/favourite")
	counts("the like is counted", "1 like", "")
	x.r.act(t, "/api/v1/statuses/"+s.ID+"/reblog")
	counts("the boost is counted", "1 like", "1 boost")
	x.r.act(t, "/api/v1/statuses/"+s.ID+"/unfavourite")
	counts("the like's undoing is counted", "", "1 boost")
	x.r.act(t, "/api/v1/statuses/"+s.ID+"/unreblog")
	counts("the boost's undoing is counted", "", "")
}

// unfollow has the reader unfollow the blog, and waits until Pisati
// answered the message that says so. A server may send a follow made right
// after it side by side with that message: when the follow arrives first,
// the message ends it. Pisati may hold no follow whose end would show the
// arrival, so its log does.
func (x *world) unfollow(t *testing.T) {
	t.Helper()
	received := func(ctx context.Context) int {
		n := 0
		for line := range strings.Lines(x.lab.Logs(ctx, "pisati", 10_000)) {
			if strings.Contains(line, `"method":"POST"`) && strings.Contains(line, `/inbox"`) {
				n++
			}
		}
		return n
	}
	before := received(t.Context())
	if before == 0 {
		t.Fatal("pisati's log shows no message received, not even the reader's follow")
	}
	x.r.act(t, "/api/v1/accounts/"+x.acct.ID+"/unfollow")
	await(t, "the unfollow is received", func(ctx context.Context) error {
		if received(ctx) <= before {
			return notYet("no message was received")
		}
		return nil
	})
}

func unfollowing(t *testing.T, x *world) {
	x.ensureFollowing(t)
	x.r.act(t, "/api/v1/accounts/"+x.acct.ID+"/unfollow")
	x.awaitUnfollowed(t, "the unfollow reaches Pisati")
	x.follow(t, x.blog, x.acct)
}

func removingFollower(t *testing.T, x *world) {
	x.ensureFollowing(t)
	row := x.w.followers(t, x.blog)[x.readerHandle()]
	x.w.sends(t, row[0], url.Values{"page": {"1"}}, "")
	if x.listed(t, x.blog) {
		t.Fatalf("the followers page still lists %s", x.readerHandle())
	}
	x.notDelivered(t)
	x.endFollow(t, "the removal reaches "+x.r.host)
	x.follow(t, x.blog, x.acct)
}

// notDelivered checks that a post published now does not reach the
// reader: a post that mentions the reader, published after it and sent
// to the reader for the mention, arrives, and the first has not.
func (x *world) notDelivered(t *testing.T) {
	t.Helper()
	p := x.w.publish(t, x.blog, slug("unsent"), "", "No follower of the reader's server is sent this.")
	m := x.w.publish(t, x.blog, slug("mention"), "", "Hello "+x.readerHandle()+", this one is for you.")
	x.awaitMention(t, m)
	x.absent(t, p)
}

// absent checks that the reader's server holds no copy of the post p, at
// the moment it asks. Callers ask once a post published after p has
// arrived: Pisati queues p's deliveries first, but runs deliveries side by
// side and retries them, so it does not promise p would have arrived
// first. A p sent by mistake is most often there by then, and the check
// may miss one that is slower.
func (x *world) absent(t *testing.T, p post) {
	t.Helper()
	list, err := x.r.statusesOf(t.Context(), x.acct.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range list {
		if s.URI == p.object {
			t.Fatalf("%s holds %s, which Pisati should not have sent it", x.r.host, p.object)
		}
	}
}

// endFollow waits until the reader's server no longer has its account
// follow the blog: by the Reject Pisati sent, on a server that ends a
// follow for it, or else once the reader unfollows, as it must on a
// server that keeps the follow.
func (x *world) endFollow(t *testing.T, what string) {
	t.Helper()
	if !x.expect.rejectEndsFollow {
		x.unfollow(t)
		what = "the reader unfollows, as its server kept the follow Pisati rejected"
	}
	x.awaitUnfollowed(t, what)
}

func blockingAccount(t *testing.T, x *world) {
	x.ensureFollowing(t)
	// A second blog the reader follows, which the block leaves alone: its
	// post shows when Pisati's deliveries to the reader's server have gone
	// past the blocked blog's.
	other := x.w.makeBlog(t, "lantern")
	// Deleted however the scenario ends, so that a failure here leaves the
	// scenarios after it, which share the lab, no blog of its own.
	t.Cleanup(func() {
		// The test's context has ended by now.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), interop.ArriveWithin)
		defer cancel()
		x.w.deleteBlogIn(ctx, t, other)
	})
	otherAcct, ok := x.r.findAccount(t, other.handle())
	if !ok {
		t.Fatalf("%s finds no account %s", x.r.host, other.handle())
	}
	x.follow(t, other, otherAcct)
	row := x.w.followers(t, x.blog)[x.readerHandle()]
	x.w.sends(t, row[1], url.Values{"page": {"1"}}, "")
	// Published while the reader's server still has it follow the blog,
	// as GoToSocial does until the reader unfollows: it would take the
	// post, had Pisati sent it.
	p := x.w.publish(t, x.blog, slug("blocked"), "", "A blocked reader is not sent this.")
	q := x.w.publish(t, other, slug("beside"), "", "The block of another blog leaves this one alone.")
	x.r.arrived(t, "a post of a blog the block leaves alone", otherAcct.ID, q.object, nil)
	x.absent(t, p)
	x.endFollow(t, "the block reaches "+x.r.host)
	unblock, ok := x.w.blocked(t, x.blog)[x.readerHandle()]
	if !ok {
		t.Fatalf("the followers page does not list %s as blocked", x.readerHandle())
	}
	x.r.act(t, "/api/v1/accounts/"+x.acct.ID+"/follow")
	x.awaitUnfollowed(t, "a later follow is refused")
	x.w.sends(t, unblock, url.Values{"page": {"1"}}, "")
	x.follow(t, x.blog, x.acct)
}

// awaitFetched waits until the reader's server finds the post p by its
// address, fetching it from Pisati.
func (x *world) awaitFetched(t *testing.T, what string, p post) {
	t.Helper()
	await(t, what, func(ctx context.Context) error {
		found, err := x.r.search(ctx, p.object, "statuses")
		if err != nil {
			return err
		}
		for _, s := range found.Statuses {
			if s.URI == p.object {
				return nil
			}
		}
		return notYet("%s finds no status %s", x.r.host, p.object)
	})
}

// refusedFetch checks that the reader's server cannot fetch the post p.
func (x *world) refusedFetch(t *testing.T, p post) {
	t.Helper()
	if _, ok := x.r.findStatus(t, p.object); ok {
		t.Fatalf("%s fetched %s", x.r.host, p.object)
	}
}

func blockedServer(t *testing.T, x *world) {
	x.ensureFollowing(t)
	x.w.cli(t, "federation", "block", x.r.host)
	unblocked := false
	t.Cleanup(func() {
		if !unblocked {
			x.w.cli(t, "federation", "unblock", x.r.host)
		}
	})
	if x.listed(t, x.blog) {
		t.Fatalf("the block left %s among the followers", x.readerHandle())
	}
	p := x.w.publish(t, x.blog, slug("blocked"), "", "A blocked server cannot fetch this.")
	x.refusedFetch(t, p)
	x.w.cli(t, "federation", "unblock", x.r.host)
	unblocked = true
	x.awaitFetched(t, "the post is fetched once the server is unblocked", p)
	// The block removed the follower on Pisati alone, and sent the server
	// nothing; it still has its account follow, so it unfollows first.
	x.unfollow(t)
	x.awaitUnfollowed(t, "the reader unfollows")
	x.follow(t, x.blog, x.acct)
}

func allowList(t *testing.T, x *world) {
	x.w.cli(t, "settings", "set", "federation-mode", "allow-list")
	t.Cleanup(func() {
		x.w.cli(t, "settings", "set", "federation-mode", "open")
		x.w.cli(t, "federation", "disallow", x.r.host)
	})
	p := x.w.publish(t, x.blog, slug("unlisted"), "", "A server not listed cannot fetch this.")
	x.refusedFetch(t, p)
	x.w.cli(t, "federation", "allow", x.r.host)
	x.awaitFetched(t, "the post is fetched once the server is listed", p)
}

func hiddenBlog(t *testing.T, x *world) {
	x.ensureFollowing(t)
	x.r.act(t, "/api/v1/accounts/"+x.acct.ID+"/unfollow")
	x.awaitUnfollowed(t, "the reader unfollows")
	// Published while the reader does not follow, so its server holds no
	// copy, and has to fetch it.
	p := x.w.publish(t, x.blog, slug("hidden"), "", "A hidden blog's post cannot be fetched.")
	x.follow(t, x.blog, x.acct)
	x.w.setVisibility(t, x.blog, "private")
	shown := false
	t.Cleanup(func() {
		if shown {
			return
		}
		// The test's context has ended by now.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), interop.ArriveWithin)
		defer cancel()
		x.w.setVisibilityIn(ctx, t, x.blog, "public")
	})
	x.refusedFetch(t, p)
	if !x.listed(t, x.blog) {
		t.Errorf("the hidden blog's followers page does not list %s", x.readerHandle())
	}
	x.w.setVisibility(t, x.blog, "public")
	shown = true
	x.awaitFetched(t, "the post is fetched once the blog is public again", p)
	q := x.w.publish(t, x.blog, slug("back"), "", "The blog is back, and its followers with it.")
	x.r.arrived(t, "a post of the blog, public again,", x.acct.ID, q.object, nil)
}

func deletingBlog(t *testing.T, x *world) {
	b := x.w.makeBlog(t, "ember")
	acct, ok := x.r.findAccount(t, b.handle())
	if !ok {
		t.Fatalf("%s finds no account %s", x.r.host, b.handle())
	}
	x.follow(t, b, acct)
	x.w.deleteBlog(t, b)
	await(t, "the deletion removes the account on "+x.r.host, func(ctx context.Context) error {
		// Mastodon removes the account; GoToSocial keeps its row,
		// suspended, with nothing in it.
		var got struct {
			Suspended bool `json:"suspended"`
		}
		code, err := x.r.call(ctx, http.MethodGet, "/api/v1/accounts/"+acct.ID, nil, &got)
		switch {
		case err != nil:
			return err
		case code == http.StatusNotFound || code == http.StatusGone || (code == http.StatusOK && got.Suspended):
			return nil
		}
		return notYet("the account answers %d, suspended %t", code, got.Suspended)
	})
}

func unsignedFetch(t *testing.T, x *world) {
	c := x.lab.Client(interop.PisatiHost)
	get := func(u string) answer {
		t.Helper()
		a, err := exchange(t.Context(), c, http.MethodGet, u, "", "", nil, http.Header{"Accept": {"application/activity+json"}})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	jrd := get(pisatiBase + "/.well-known/webfinger?resource=" + url.QueryEscape("acct:"+x.blog.handle()))
	var doc struct {
		Links []struct {
			Rel  string `json:"rel"`
			Type string `json:"type"`
			Href string `json:"href"`
		} `json:"links"`
	}
	if err := json.Unmarshal(jrd.body, &doc); err != nil {
		t.Fatalf("WebFinger answered %d, not JSON: %v", jrd.status, err)
	}
	actor := ""
	for _, l := range doc.Links {
		if l.Rel == "self" {
			actor = l.Href
		}
	}
	if actor == "" {
		t.Fatalf("WebFinger gives no actor: %s", jrd.body)
	}
	got := get(actor)
	missing := get(pisatiBase + "/users/" + strings.Repeat("a", 26))
	if got.status == http.StatusOK || strings.Contains(string(got.body), `"@context"`) {
		t.Errorf("an unsigned GET of the actor answered %d with its document: %s", got.status, clip(got.body))
	}
	if got.status != missing.status || string(got.body) != string(missing.body) {
		t.Errorf("an unsigned GET of the actor answered %d, a missing actor %d: the two must be the same", got.status, missing.status)
	}
}

func reportArrives(t *testing.T, x *world) {
	x.ensureFollowing(t)
	p := x.w.publish(t, x.blog, slug("reported"), articleTitle, articleText)
	s := x.r.arrived(t, "the post", x.acct.ID, p.object, nil)
	// A comment no other report of the lab holds, so that the report is
	// found among the others.
	comment := "Spam links in every post, " + strings.ToLower(rand.Text()[:8])
	x.r.must(t, http.MethodPost, "/api/v1/reports", url.Values{
		"account_id": {x.acct.ID}, "status_ids[]": {s.ID}, "comment": {comment}, "forward": {"true"},
	}, nil)
	var page []byte
	await(t, "the report reaches the site's admin", func(ctx context.Context) error {
		var err error
		page, err = x.w.reportWith(ctx, comment)
		return err
	})
	text := html.UnescapeString(string(page))
	for _, want := range []string{
		x.r.host + " reported the blog " + x.blog.name,
		x.r.host + " says:",
		comment,
		articleTitle,
		`href="/admin/blogs/` + x.blog.name + "/" + p.id + `"`,
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the report's page lacks %q: %s", want, clip(page))
		}
	}
}
