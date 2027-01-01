// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/federation"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/fedtest"
)

// followWorld is an inboxWorld with the writer's controls of followers:
// ann's blog federates, and her post is at object number 1.
type followWorld struct {
	*inboxWorld
	fc   *app.FollowerControls
	logs *logBuffer
}

// newFollowWorld returns a followWorld reaching a fediverse of hosts.
func newFollowWorld(t *testing.T, hosts ...string) *followWorld {
	t.Helper()
	w := &followWorld{inboxWorld: newInboxWorld(t, hosts...), logs: &logBuffer{}}
	var err error
	if w.fc, err = app.NewFollowerControls(app.FollowerControlsDeps{
		Store: w.s, Federation: w.sender, Jobs: w.queued, Zones: time.LoadLocation, Clock: time.Now, Rand: rand.Reader,
		Log: slog.New(slog.NewJSONHandler(w.logs, nil)),
	}); err != nil {
		t.Fatalf("NewFollowerControls: %v", err)
	}
	return w
}

// page returns the first page of the followers page of bw's blog.
func (w *followWorld) page(t *testing.T, bw blogWriter) app.FollowersPage {
	t.Helper()
	return w.pageAt(t, bw, address.PageNumber{})
}

// pageAt returns page of the followers page of bw's blog.
func (w *followWorld) pageAt(t *testing.T, bw blogWriter, page address.PageNumber) app.FollowersPage {
	t.Helper()
	p, err := w.fc.Page(t.Context(), w.sess(t, bw), bw.blog.PublicID, page)
	if err != nil {
		t.Fatalf("Page: %v", err)
	}
	return p
}

// followerID returns the public ID of the follow of ann's blog by the
// account a.
func (w *followWorld) followerID(t *testing.T, a *fedtest.Account) account.PublicID {
	t.Helper()
	var raw string
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT f.public_id FROM followers AS f JOIN remote_actors AS r ON r.id = f.actor_id
		WHERE r.iri = ?`, a.ID()).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	id, ok := account.ParsePublicID(raw)
	if !ok {
		t.Fatalf("%q is no public ID", raw)
	}
	return id
}

// blockID returns the public ID of ann's blog's block of the account a.
func (w *followWorld) blockID(t *testing.T, a *fedtest.Account) account.PublicID {
	t.Helper()
	var raw string
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT public_id FROM blog_blocks WHERE actor_iri = ?`, a.ID()).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	id, ok := account.ParsePublicID(raw)
	if !ok {
		t.Fatalf("%q is no public ID", raw)
	}
	return id
}

// likes stores a like and a boost by the account a of the post id.
func (w *followWorld) likes(t *testing.T, a *fedtest.Account, post int64) {
	t.Helper()
	actor := w.count(t, `SELECT id FROM remote_actors WHERE iri = ?`, a.ID())
	react(t, w.s, post, int64(actor))
}

// TestFollowersPageLists: the page shows each follower's handle and
// server, 100 to a page, the newest follower first, how many follow in
// all, and every account the blog blocks; a page past the last is not
// found.
func TestFollowersPageLists(t *testing.T) {
	t.Parallel()

	w := newFollowWorld(t, "social.example")
	if p := w.page(t, w.ann); len(p.Followers) != 0 || p.Count != 0 || p.Older || p.Newer {
		t.Errorf("a blog with no followers: %+v, want an empty first page", p)
	}
	first := w.verse.Account("social.example", "first")
	w.follow(t, w.remote(t, first, ownInbox))
	for i := range app.FollowersPerPage {
		w.follow(t, remoteActor(t, w.s, "far.example", fmt.Sprintf("u%03d", i)))
	}
	blocked := w.verse.Account("social.example", "mallory")
	if _, err := w.s.DB().ExecContext(t.Context(), `INSERT INTO blog_blocks (public_id, blog_id, actor_iri, handle, created_at)
		VALUES (?, ?, ?, ?, 1)`, newPublicID(t).String(), w.ann.blog.ID, blocked.ID(), blocked.Handle()); err != nil {
		t.Fatal(err)
	}

	p := w.page(t, w.ann)
	if p.Count != 101 || len(p.Followers) != 100 || !p.Older || p.Newer {
		t.Fatalf("page 1: count %d, %d followers, older %t, newer %t; want 101, 100, true, false", p.Count,
			len(p.Followers), p.Older, p.Newer)
	}
	if got := p.Followers[0]; got.Handle != "@u099@far.example" || got.Host != "far.example" {
		t.Errorf("the first follower = %+v, want the newest, @u099@far.example on far.example", got)
	}
	if got := p.Followers[1]; got.Handle != "@u098@far.example" || got.Host != "far.example" {
		t.Errorf("the second follower = %+v, want @u098@far.example on far.example", got)
	}
	if p.Fediverse != app.FediverseOn || p.Blog.Name.String() != "ann" {
		t.Errorf("the page is %v, for %q; want on the fediverse, for ann", p.Fediverse, p.Blog.Name.String())
	}
	if len(p.Blocked) != 1 || p.Blocked[0].Handle != "@mallory@social.example" {
		t.Errorf("the blocked list = %+v, want @mallory@social.example", p.Blocked)
	}
	two, ok := address.PageNumberOf(2)
	if !ok {
		t.Fatal("no page 2")
	}
	p = w.pageAt(t, w.ann, two)
	if len(p.Followers) != 1 || p.Older || !p.Newer || p.Followers[0].Handle != "@first@social.example" {
		t.Errorf("page 2 = %d followers, older %t, newer %t, first %+v; want the oldest alone, with a newer page",
			len(p.Followers), p.Older, p.Newer, p.Followers)
	}
	three, _ := address.PageNumberOf(3)
	if _, err := w.fc.Page(t.Context(), w.sess(t, w.ann), w.ann.blog.PublicID, three); !isNotFound(err) {
		t.Errorf("page 3 = %v, want *NotFoundError", err)
	}
}

// TestHiddenBlogShowsWhy: a blog that is not on the fediverse still lists
// its followers, and says why it is off: the site's federation is off, or
// the blog is not public.
func TestHiddenBlogShowsWhy(t *testing.T) {
	t.Parallel()

	w := newFollowWorld(t, "social.example")
	w.follower(t, "social.example", "alice", ownInbox)
	if got := w.page(t, w.ann).Fediverse; got != app.FediverseOn {
		t.Errorf("a public blog, federation on = %v, want on", got)
	}
	w.hide(t, w.ann)
	p := w.page(t, w.ann)
	if p.Fediverse != app.FediverseOffVisibility || len(p.Followers) != 1 || p.Followers[0].Host != "social.example" {
		t.Errorf("an unlisted blog = %v with %+v, want off for its visibility, still with alice", p.Fediverse, p.Followers)
	}
	w.settle(t, w.ann, func(*app.SettingsForm) {})
	if _, err := w.sender.Change(t.Context(), func(s *federation.Settings) error {
		s.Federation = site.Off
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if got := w.page(t, w.ann).Fediverse; got != app.FediverseOffSite {
		t.Errorf("a public blog, federation off = %v, want off for the site", got)
	}
	w.hide(t, w.ann)
	if got := w.page(t, w.ann).Fediverse; got != app.FediverseOffSite {
		t.Errorf("an unlisted blog, federation off = %v, want off for the site, which comes first", got)
	}
}

// TestRemoveSendsReject: removing a follower deletes the follow and sends
// that account, and no one else, a Reject of it, signed by the blog; a
// blog that is not on the fediverse sends nothing. The log names the
// account's server alone.
func TestRemoveSendsReject(t *testing.T) {
	t.Parallel()

	w := newFollowWorld(t, "social.example", "other.example")
	alice := w.follower(t, "social.example", "alice", ownInbox)
	bob := w.follower(t, "other.example", "bob", ownInbox)
	handle, err := w.fc.Remove(t.Context(), w.sess(t, w.ann), w.ann.blog.PublicID, w.followerID(t, alice))
	if err != nil || !strings.EqualFold(handle, "@alice@social.example") {
		t.Fatalf("Remove = %q, %v; want @alice@social.example", handle, err)
	}
	if n := w.followsOf(t, alice.ID()); n != 0 {
		t.Errorf("alice holds %d follows, want none", n)
	}
	if n := w.followsOf(t, bob.ID()); n != 1 {
		t.Errorf("bob holds %d follows, want 1", n)
	}
	id, actor, follow, follower := w.outboxOf(t, app.OutboxReject)
	if actor != w.actor || follower != alice.ID() || follow == "" {
		t.Errorf("the reject is from actor %d, of %q by %q; want the blog's actor %d, alice's follow", actor, follow, follower, w.actor)
	}
	if n := w.count(t, `SELECT count(*) FROM outbox_inboxes WHERE outbox_id = ? AND inbox = ?`, id, alice.Inbox()); n != 1 {
		t.Errorf("the reject has %d of alice's inbox, want 1", n)
	}
	if n := w.count(t, `SELECT count(*) FROM outbox_inboxes WHERE outbox_id = ?`, id); n != 1 {
		t.Errorf("the reject has %d inboxes, want alice's alone", n)
	}
	if err := w.try(t, w.fanOne(t, id), 1, 16); err != nil {
		t.Fatalf("deliver: %v", err)
	}
	got := w.posts(alice.Inbox())
	if len(got) != 1 || !got[0].Verified || fedMember(fedDoc(t, got[0].Body), "type") != "Reject" ||
		fedMember(fedDoc(t, got[0].Body), "object", "id") != follow {
		t.Errorf("alice's server got %+v, want one signed Reject of her follow", got)
	}
	if n := len(w.posts(bob.Inbox())); n != 0 {
		t.Errorf("bob's server got %d posts, want none", n)
	}
	logged := w.logs.String()
	if !strings.Contains(logged, `"host":"social.example"`) || strings.Contains(logged, "alice") {
		t.Errorf("the log names the account by more than its host, or not by that:\n%s", logged)
	}
	if _, err := w.fc.Remove(t.Context(), w.sess(t, w.ann), w.ann.blog.PublicID, w.followerID(t, bob)); err != nil {
		t.Fatal(err)
	}
	w.hide(t, w.ann)
	carol := w.follower(t, "social.example", "carol", ownInbox)
	before := w.count(t, `SELECT count(*) FROM outbox`)
	carolID := w.followerID(t, carol)
	if _, err := w.fc.Remove(t.Context(), w.sess(t, w.ann), w.ann.blog.PublicID, carolID); err != nil {
		t.Fatal(err)
	}
	if n := w.followsOf(t, carol.ID()); n != 0 {
		t.Errorf("a hidden blog still holds carol's follow")
	}
	if n := w.count(t, `SELECT count(*) FROM outbox`); n != before {
		t.Errorf("a hidden blog queued %d activities, want none", n-before)
	}
	if _, err := w.fc.Remove(t.Context(), w.sess(t, w.ann), w.ann.blog.PublicID, carolID); !isNotFound(err) {
		t.Errorf("removing a follower twice = %v, want *NotFoundError", err)
	}
}

// TestBlockDropsReactionsAndRefusesLaterFollows: blocking a follower
// removes its follow, with a Reject; removes its likes and boosts on the
// blog's posts, and no other blog's, and marks those posts' counts
// changed; and then refuses its follows, which the Reject answers.
func TestBlockDropsReactionsAndRefusesLaterFollows(t *testing.T) {
	t.Parallel()

	w := newFollowWorld(t, "social.example")
	alice := w.follower(t, "social.example", "alice", ownInbox)
	bob := w.follower(t, "social.example", "bob", ownInbox)
	other := publicBlog(t, w.s, "other")
	otherPost := addPost(t, w.s, other)
	w.likes(t, alice, w.postID)
	w.likes(t, alice, otherPost)
	w.likes(t, bob, w.postID)
	exec(t, w.s, `UPDATE posts SET counts_changed_at = 0`)

	handle, err := w.fc.Block(t.Context(), w.sess(t, w.ann), w.ann.blog.PublicID, w.followerID(t, alice))
	if err != nil || !strings.EqualFold(handle, "@alice@social.example") {
		t.Fatalf("Block = %q, %v; want @alice@social.example", handle, err)
	}
	if n := w.followsOf(t, alice.ID()); n != 0 {
		t.Errorf("alice holds %d follows, want none", n)
	}
	if n := w.count(t, `SELECT count(*) FROM blog_blocks WHERE actor_iri = ?`, alice.ID()); n != 1 {
		t.Errorf("%d blocks of alice, want 1", n)
	}
	if n := w.reactionsOf(t, alice.ID()); n != 2 {
		t.Errorf("alice holds %d reactions, want the 2 on the other blog's post", n)
	}
	if n := w.count(t, `SELECT count(*) FROM reactions WHERE post_id = ?`, w.postID); n != 2 {
		t.Errorf("ann's post holds %d reactions, want bob's 2", n)
	}
	if n := w.count(t, `SELECT counts_changed_at FROM posts WHERE id = ?`, w.postID); n == 0 {
		t.Error("ann's post's counts were not marked changed")
	}
	if n := w.count(t, `SELECT counts_changed_at FROM posts WHERE id = ?`, otherPost); n != 0 {
		t.Error("another blog's post's counts were marked changed")
	}
	w.outboxOf(t, app.OutboxReject)
	if n := w.count(t, `SELECT count(*) FROM outbox_inboxes`); n != 1 {
		t.Errorf("the reject has %d inboxes, want alice's alone", n)
	}
	if n := w.followsOf(t, bob.ID()); n != 1 {
		t.Errorf("bob holds %d follows, want 1", n)
	}

	wantAnswer(t, "alice's follow after the block", w.send(t, alice, w.act(alice, "Follow", w.blogActor())), app.InboxAccepted{})
	if n := w.followsOf(t, alice.ID()); n != 0 {
		t.Errorf("a blocked alice holds %d follows, want none", n)
	}
	if n := w.count(t, `SELECT count(*) FROM outbox WHERE kind = 'reject'`); n != 2 {
		t.Errorf("%d rejects queued, want the block's and the refused follow's", n)
	}
	if _, err := w.fc.Block(t.Context(), w.sess(t, w.ann), w.ann.blog.PublicID, newPublicID(t)); !isNotFound(err) {
		t.Errorf("blocking a follower no one holds = %v, want *NotFoundError", err)
	}
}

// TestUnblock: a block lifted lets the account follow again, and the
// blocked list no longer names it; a block of another blog, or none, is
// not found.
func TestUnblock(t *testing.T) {
	t.Parallel()

	w := newFollowWorld(t, "social.example")
	alice := w.follower(t, "social.example", "alice", ownInbox)
	ctx, sess := t.Context(), w.sess(t, w.ann)
	if _, err := w.fc.Block(ctx, sess, w.ann.blog.PublicID, w.followerID(t, alice)); err != nil {
		t.Fatal(err)
	}
	if p := w.page(t, w.ann); len(p.Blocked) != 1 || p.Blocked[0].ID != w.blockID(t, alice) {
		t.Fatalf("the blocked list = %+v, want alice's block", p.Blocked)
	}
	block := w.blockID(t, alice)
	bob := w.writer(t, "bob", account.RoleUser)
	if _, err := w.fc.Unblock(ctx, w.sess(t, bob), bob.blog.PublicID, block); !isNotFound(err) {
		t.Errorf("another blog's Unblock = %v, want *NotFoundError", err)
	}
	handle, err := w.fc.Unblock(ctx, sess, w.ann.blog.PublicID, block)
	if err != nil || !strings.EqualFold(handle, "@alice@social.example") {
		t.Fatalf("Unblock = %q, %v; want @alice@social.example", handle, err)
	}
	if p := w.page(t, w.ann); len(p.Blocked) != 0 {
		t.Errorf("the blocked list = %+v after the unblock, want none", p.Blocked)
	}
	if _, err := w.fc.Unblock(ctx, sess, w.ann.blog.PublicID, block); !isNotFound(err) {
		t.Errorf("a second Unblock = %v, want *NotFoundError", err)
	}
	wantAnswer(t, "alice's follow after the unblock", w.send(t, alice, w.act(alice, "Follow", w.blogActor())), app.InboxAccepted{})
	if n := w.followsOf(t, alice.ID()); n != 1 {
		t.Errorf("alice holds %d follows after the unblock, want 1", n)
	}
}

// TestBlocksAreCapped: the blog blocks app.MaxBlocks accounts and no
// more: the next block is refused with ErrBlocksFull, changing nothing,
// and is made once one is lifted.
func TestBlocksAreCapped(t *testing.T) {
	t.Parallel()

	w := newFollowWorld(t, "social.example")
	tx, err := w.s.DB().BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := range app.MaxBlocks {
		if _, err := tx.ExecContext(t.Context(), `INSERT INTO blog_blocks (public_id, blog_id, actor_iri, handle, created_at)
			VALUES (?, ?, ?, ?, 1)`, newPublicID(t).String(), w.ann.blog.ID, fmt.Sprintf("https://far.example/users/%d", i),
			fmt.Sprintf("@u%d@far.example", i)); err != nil {
			t.Fatal(errors.Join(err, tx.Rollback()))
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	alice := w.follower(t, "social.example", "alice", ownInbox)
	ctx, sess := t.Context(), w.sess(t, w.ann)
	id := w.followerID(t, alice)
	if _, err := w.fc.Block(ctx, sess, w.ann.blog.PublicID, id); !errors.Is(err, app.ErrBlocksFull) {
		t.Fatalf("the 1,001st Block = %v, want ErrBlocksFull", err)
	}
	if n := w.followsOf(t, alice.ID()); n != 1 {
		t.Errorf("a refused block left alice with %d follows, want 1", n)
	}
	if n := w.count(t, `SELECT count(*) FROM blog_blocks`); n != app.MaxBlocks {
		t.Errorf("%d blocks, want %d", n, app.MaxBlocks)
	}
	if n := w.count(t, `SELECT count(*) FROM outbox`); n != 0 {
		t.Errorf("a refused block queued %d activities, want none", n)
	}
	exec(t, w.s, `DELETE FROM blog_blocks WHERE actor_iri = 'https://far.example/users/0'`)
	if _, err := w.fc.Block(ctx, sess, w.ann.blog.PublicID, id); err != nil {
		t.Errorf("Block after an unblock = %v, want it made", err)
	}
}

// TestOtherWritersCannotTouch: another account's blog, and a follower or a
// block of another blog, are *NotFoundError whatever is asked, a request
// with no session is *UnauthenticatedError, and nothing changes.
func TestOtherWritersCannotTouch(t *testing.T) {
	t.Parallel()

	w := newFollowWorld(t, "social.example")
	alice := w.follower(t, "social.example", "alice", ownInbox)
	ctx := t.Context()
	id := w.followerID(t, alice)
	if _, err := w.fc.Block(ctx, w.sess(t, w.ann), w.ann.blog.PublicID, id); err != nil {
		t.Fatal(err)
	}
	carol := w.follower(t, "social.example", "carol", ownInbox)
	carolID := w.followerID(t, carol)
	block := w.blockID(t, alice)
	bob := w.writer(t, "bob", account.RoleUser)
	sess := w.sess(t, bob)
	for name, err := range map[string]error{
		"Page of ann's blog":                  second(w.fc.Page(ctx, sess, w.ann.blog.PublicID, address.PageNumber{})),
		"Page of no blog":                     second(w.fc.Page(ctx, sess, newPublicID(t), address.PageNumber{})),
		"Remove through ann's blog":           second(w.fc.Remove(ctx, sess, w.ann.blog.PublicID, carolID)),
		"Remove ann's follower through bob's": second(w.fc.Remove(ctx, sess, bob.blog.PublicID, carolID)),
		"Block through ann's blog":            second(w.fc.Block(ctx, sess, w.ann.blog.PublicID, carolID)),
		"Block ann's follower through bob's":  second(w.fc.Block(ctx, sess, bob.blog.PublicID, carolID)),
		"Unblock through ann's blog":          second(w.fc.Unblock(ctx, sess, w.ann.blog.PublicID, block)),
		"Unblock ann's block through bob's":   second(w.fc.Unblock(ctx, sess, bob.blog.PublicID, block)),
		"Remove a follower no blog holds":     second(w.fc.Remove(ctx, sess, bob.blog.PublicID, newPublicID(t))),
	} {
		if !isNotFound(err) {
			t.Errorf("%s = %v, want *NotFoundError", name, err)
		}
	}
	if _, err := w.fc.Remove(ctx, app.Session{}, w.ann.blog.PublicID, carolID); err == nil {
		t.Error("Remove with no session was no error")
	} else if _, ok := errors.AsType[*app.UnauthenticatedError](err); !ok {
		t.Errorf("Remove with no session = %v, want *UnauthenticatedError", err)
	}
	if n := w.followsOf(t, carol.ID()); n != 1 {
		t.Errorf("carol holds %d follows, want 1", n)
	}
	if n := w.count(t, `SELECT count(*) FROM blog_blocks`); n != 1 {
		t.Errorf("%d blocks, want 1", n)
	}
}

// TestFollowerControlsNeedEveryDependency: NewFollowerControls names each
// dependency it lacks, and the zero value refuses to run.
func TestFollowerControlsNeedEveryDependency(t *testing.T) {
	t.Parallel()

	_, err := app.NewFollowerControls(app.FollowerControlsDeps{})
	if err == nil {
		t.Fatal("NewFollowerControls with nothing was no error")
	}
	for _, want := range []string{"store", "Federation", "Jobs", "Zones", "clock", "random source", "logger"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error %q does not name %s", err, want)
		}
	}
	var zero *app.FollowerControls
	if _, err := zero.Remove(t.Context(), app.Session{}, newPublicID(t), newPublicID(t)); err == nil {
		t.Error("a nil FollowerControls ran")
	}
}

// TestBlogsReportFollowersAndFediverse: the blogs list and a blog's
// settings view say how many accounts follow the blog and whether it is
// on the fediverse, and why not.
func TestBlogsReportFollowersAndFediverse(t *testing.T) {
	t.Parallel()

	w := newFollowWorld(t, "social.example")
	w.follower(t, "social.example", "alice", ownInbox)
	w.follower(t, "social.example", "bob", ownInbox)
	ctx, sess := t.Context(), w.sess(t, w.ann)
	check := func(what string, want app.FediverseState) {
		t.Helper()
		list, err := w.blogs.List(ctx, sess)
		if err != nil || len(list) != 1 || list[0].Followers != 2 || list[0].Fediverse != want {
			t.Errorf("%s: List = %+v, %v; want 2 followers, %v", what, list, err, want)
		}
		v, err := w.blogs.Get(ctx, sess, w.ann.blog.PublicID)
		if err != nil || v.Followers != 2 || v.Fediverse != want {
			t.Errorf("%s: Get = %d followers, %v, %v; want 2, %v", what, v.Followers, v.Fediverse, err, want)
		}
	}
	check("public", app.FediverseOn)
	w.hide(t, w.ann)
	check("unlisted", app.FediverseOffVisibility)
	if _, err := w.sender.Change(ctx, func(s *federation.Settings) error {
		s.Federation = site.Off
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	check("federation off", app.FediverseOffSite)
}

// TestExistingPageClamps: ExistingPage keeps a page the followers reach,
// takes one past the last back to the last, and never answers below the
// first; Page still refuses a page past the last.
func TestExistingPageClamps(t *testing.T) {
	t.Parallel()

	w := newFollowWorld(t, "social.example")
	sess := w.sess(t, w.ann)
	at := func(n int) address.PageNumber {
		p, ok := address.PageNumberOf(n)
		if !ok {
			t.Fatalf("%d is no page", n)
		}
		return p
	}
	want := func(when string, asked, got int) {
		t.Helper()
		p, err := w.fc.ExistingPage(t.Context(), sess, w.ann.blog.PublicID, at(asked))
		if err != nil || p.Number() != got {
			t.Errorf("%s: ExistingPage(%d) = %d, %v; want %d", when, asked, p.Number(), err, got)
		}
	}
	want("no followers", 2, 1)
	for i := range app.FollowersPerPage + 1 {
		w.follow(t, remoteActor(t, w.s, "far.example", fmt.Sprintf("u%03d", i)))
	}
	want("101 followers", 2, 2)
	want("101 followers", 3, 2)
	want("101 followers", 1, 1)
	if _, err := w.fc.ExistingPage(t.Context(), w.sess(t, w.writer(t, "bob", account.RoleUser)), w.ann.blog.PublicID, at(1)); !isNotFound(err) {
		t.Errorf("another account's ExistingPage = %v, want *NotFoundError", err)
	}
	if _, err := w.fc.Page(t.Context(), sess, w.ann.blog.PublicID, at(3)); !isNotFound(err) {
		t.Errorf("Page(3) = %v, want *NotFoundError", err)
	}
}
