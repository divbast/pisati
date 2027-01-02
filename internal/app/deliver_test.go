// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"context"
	"crypto/rsa"
	"crypto/x509"
	"database/sql"
	"encoding/json/v2"
	"encoding/pem"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/pisati-platform/pisati/internal/activitypub/httpsig"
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

// delivWorld is a federating site with ann's blog and one published post
// of it, at object number 1, and a fake fediverse its deliveries go to.
// Its workers are run by hand, the fan-out's deliveries recorded in
// queued, or by a jobs Client.
type delivWorld struct {
	*fedDocsWorld
	ann    blogWriter
	post   account.PublicID
	postID int64

	clock   func() time.Time
	verse   *fedtest.Fediverse
	sender  *app.Federation
	docs    *app.FedDocs
	queued  *queuedJobs
	fan     *app.FederateWorker
	deliver *app.DeliverWorker
	logs    *logBuffer
	opts    outbound.Options
	actor   int64
	// connects counts the connections the delivery client made.
	connects atomic.Int64
}

// newDelivWorld returns the site of a delivWorld, with no fediverse yet:
// rig makes it, in the bubble a test runs in when it has one.
func newDelivWorld(t *testing.T) *delivWorld {
	t.Helper()
	w := &delivWorld{fedDocsWorld: newFedDocsWorld(t)}
	w.ann = w.blogOf(t, "ann", "blog")
	w.post = w.published(t, w.ann, titled("Hello", "Hello, everyone."))
	// On only now, so that the post's publishing queued nothing.
	w.on(t)
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT id FROM posts WHERE public_id = ?`, w.post.String()).Scan(&w.postID); err != nil {
		t.Fatal(err)
	}
	return w
}

// rig makes the fediverse of hosts, and the workers that deliver to it,
// reading time.Now, the bubble's inside one. change, when not nil,
// changes the delivery client's options.
func (w *delivWorld) rig(t *testing.T, change func(*outbound.Options), hosts ...string) {
	t.Helper()
	w.clock = time.Now
	w.verse = fedKeys.New(t, hosts...)
	w.logs = &logBuffer{}
	log := slog.New(slog.NewJSONHandler(w.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	var err error
	w.sender, err = app.NewFederation(app.FederationDeps{
		Store: w.s, Keyring: w.keys, Clock: w.clock, Rand: deterministicRand{}, Log: log, Base: baseURL(t, httpsBase),
		NewKey: fedDocsKey,
	})
	if err != nil {
		t.Fatal(err)
	}
	w.docs, err = app.NewFedDocs(app.FedDocsDeps{
		Store: w.s, Federation: w.sender, Reading: w.reading, Base: baseURL(t, httpsBase), Mode: site.ModeMulti,
		Clock: w.clock, Version: fedDocsVersion, ReadTheRest: testReadTheRest,
	})
	if err != nil {
		t.Fatal(err)
	}
	w.opts = w.verse.Options(app.DeliveryOptions())
	inner := w.opts.Connect
	w.opts.Connect = func(ctx context.Context, network string, to netip.AddrPort) (net.Conn, error) {
		w.connects.Add(1)
		return inner(ctx, network, to)
	}
	if change != nil {
		change(&w.opts)
	}
	client, err := outbound.New(w.opts)
	if err != nil {
		t.Fatal(err)
	}
	w.queued = &queuedJobs{}
	w.fan = must[*app.FederateWorker](t)(app.NewFederateWorker(app.FederateDeps{
		Store: w.s, Docs: w.docs, Jobs: w.queued, Clock: w.clock, Log: log,
	}))
	w.deliver = must[*app.DeliverWorker](t)(app.NewDeliverWorker(app.DeliverDeps{
		Store: w.s, Federation: w.sender, Client: client, Clock: w.clock, Log: log,
	}))
	key := must[app.ActorPublicKey](t)(w.sender.BlogPublicKey(t.Context(), w.ann.blog.ID))
	w.actor = key.ID
	block, _ := pem.Decode([]byte(key.PEM))
	pub, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	rsaPub, ok := pub.(*rsa.PublicKey)
	if !ok {
		t.Fatalf("the blog's key is %T, not RSA", pub)
	}
	w.verse.Know(key.KeyID, rsaPub)
}

// deterministicRand is no source of randomness at all: the tests' keys
// come from fedDocsKey, so the Federation reads none.
type deterministicRand struct{}

func (deterministicRand) Read(p []byte) (int, error) { return len(p), nil }

// inboxes says which inboxes a remote account has: its own alone, or the
// server's shared inbox too.
type inboxes int

const (
	ownInbox inboxes = iota
	sharedInbox
)

// remote stores a, as a fetch would have, with the inboxes in says, and
// returns its row.
func (w *delivWorld) remote(t *testing.T, a *fedtest.Account, in inboxes) int64 {
	t.Helper()
	host := strings.Split(a.ID(), "/")[2]
	key, ok := federation.HostKey(host)
	if !ok {
		t.Fatalf("no host key for %q", host)
	}
	p := storedb.UpsertRemoteActorParams{
		Iri: a.ID(), Host: host, HostKey: key, Handle: a.Handle(), Inbox: a.Inbox(), KeyID: a.KeyID(),
		PublicKey: "unused", FetchedAt: time.Now().UnixMilli(),
	}
	if in == sharedInbox {
		p.SharedInbox = sql.NullString{String: a.SharedInbox(), Valid: true}
	}
	return must[int64](t)(w.s.Queries().UpsertRemoteActor(t.Context(), p))
}

// follow makes the remote account actor follow ann's blog.
func (w *delivWorld) follow(t *testing.T, actor int64) {
	t.Helper()
	if _, err := w.s.Queries().UpsertFollower(t.Context(), storedb.UpsertFollowerParams{
		PublicID: newPublicID(t).String(), BlogID: int64(w.ann.blog.ID), ActorID: actor,
		FollowIri: "https://remote.example/follows/" + newPublicID(t).String(), CreatedAt: 1,
	}); err != nil {
		t.Fatal(err)
	}
}

// follower makes an account user on host, stored and following ann's blog.
func (w *delivWorld) follower(t *testing.T, host, user string, in inboxes) *fedtest.Account {
	t.Helper()
	a := w.verse.Account(host, user)
	w.follow(t, w.remote(t, a, in))
	return a
}

// one returns object number 1.
func one(t *testing.T) federation.ObjectNumber {
	t.Helper()
	n, ok := federation.ParseObjectNumber(1)
	if !ok {
		t.Fatal("no object number 1")
	}
	return n
}

// createEntry is the Create of the world's post to its audience.
func (w *delivWorld) createEntry(t *testing.T) app.OutboxEntry {
	t.Helper()
	return app.OutboxEntry{
		Actor: app.FromBlog{Blog: w.ann.blog.ID}, Kind: app.OutboxCreate, Post: post.ID(w.postID), Number: one(t),
		Recipients: app.PostAudience{Post: post.ID(w.postID), Blog: w.ann.blog.ID}, Made: w.clock(),
	}
}

// queue queues e through w.queued, and returns the activity's ID.
func (w *delivWorld) queue(t *testing.T, e app.OutboxEntry) int64 {
	t.Helper()
	return must[int64](t)(app.QueueOutbox(t.Context(), w.s, w.queued, e))
}

// fanOut runs the fan-out of the activity id by hand, and returns the
// deliveries it queued.
func (w *delivWorld) fanOut(t *testing.T, id int64) []app.DeliverArgs {
	t.Helper()
	before := len(w.recorded())
	if err := w.fan.Work(t.Context(), &river.Job[app.FederateArgs]{
		JobRow: &rivertype.JobRow{Attempt: 1, MaxAttempts: 12}, Args: app.FederateArgs{Outbox: id},
	}); err != nil {
		t.Fatalf("fan-out: %v", err)
	}
	return w.recorded()[before:]
}

// fanOne runs the fan-out of the activity id by hand, and returns the one
// delivery it queued, failing the test unless it queued one.
func (w *delivWorld) fanOne(t *testing.T, id int64) app.DeliverArgs {
	t.Helper()
	d := w.fanOut(t, id)
	if len(d) != 1 {
		t.Fatalf("the fan-out queued %d deliveries, want 1", len(d))
	}
	return d[0]
}

// recorded returns the deliveries queued through w.queued, in order.
func (w *delivWorld) recorded() []app.DeliverArgs {
	w.queued.mu.Lock()
	defer w.queued.mu.Unlock()
	var out []app.DeliverArgs
	for _, a := range w.queued.args {
		if d, ok := a.(app.DeliverArgs); ok {
			out = append(out, d)
		}
	}
	return out
}

// try runs the delivery a by hand, as its attempt of max, and returns
// what Work returned.
func (w *delivWorld) try(t *testing.T, a app.DeliverArgs, attempt, most int) error {
	t.Helper()
	return w.deliver.Work(t.Context(), &river.Job[app.DeliverArgs]{
		JobRow: &rivertype.JobRow{Attempt: attempt, MaxAttempts: most}, Args: a,
	})
}

// posts returns the POSTs the fediverse received at url.
func (w *delivWorld) posts(url string) []fedtest.Request {
	var out []fedtest.Request
	for _, r := range w.verse.Requests() {
		if r.Method == http.MethodPost && r.URL == url {
			out = append(out, r)
		}
	}
	return out
}

// count returns the result of the counting query.
func (w *delivWorld) count(t *testing.T, query string, args ...any) int {
	t.Helper()
	var n int
	if err := w.s.DB().QueryRowContext(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// activityID returns the id member of the activity body.
func activityID(t *testing.T, body []byte) string {
	t.Helper()
	var m struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatalf("a delivered body is not JSON: %v", err)
	}
	return m.ID
}

// wantCancelled fails the test unless err cancels its job.
func wantCancelled(t *testing.T, what string, err error) {
	t.Helper()
	if _, ok := errors.AsType[*rivertype.JobCancelError](err); !ok {
		t.Errorf("%s: %v, want the job cancelled", what, err)
	}
}

// wantRetried fails the test unless err tries its job again: an error
// that neither cancels nor snoozes it.
func wantRetried(t *testing.T, what string, err error) {
	t.Helper()
	_, cancelled := errors.AsType[*rivertype.JobCancelError](err)
	_, snoozed := errors.AsType[*rivertype.JobSnoozeError](err)
	if err == nil || cancelled || snoozed {
		t.Errorf("%s: %v, want the job tried again", what, err)
	}
}

// TestFanOutReachesEachSharedInboxOnce: three followers on a server with
// a shared inbox get one delivery there, and a follower on a server
// without one gets its own.
func TestFanOutReachesEachSharedInboxOnce(t *testing.T) {
	t.Parallel()
	w := newDelivWorld(t)
	w.rig(t, nil, "big.example", "small.example")
	for _, u := range []string{"a", "b", "c"} {
		w.follower(t, "big.example", u, sharedInbox)
	}
	solo := w.follower(t, "small.example", "solo", ownInbox)
	id := w.queue(t, w.createEntry(t))
	deliveries := w.fanOut(t, id)
	if len(deliveries) != 2 {
		t.Fatalf("%d deliveries queued, want 2", len(deliveries))
	}
	for _, d := range deliveries {
		if err := w.try(t, d, 1, 16); err != nil {
			t.Errorf("deliver %+v: %v", d, err)
		}
	}
	if n := len(w.posts("https://big.example/inbox")); n != 1 {
		t.Errorf("the shared inbox got %d deliveries, want 1", n)
	}
	if n := len(w.posts(solo.Inbox())); n != 1 {
		t.Errorf("the account's own inbox got %d deliveries, want 1", n)
	}
	// The activity is gone once both are delivered: a fan-out run again
	// queues nothing.
	if again := w.fanOut(t, id); len(again) != 0 {
		t.Errorf("a fan-out of a finished activity queued %d deliveries", len(again))
	}
}

// TestDeliveryIsSignedAndVerifies: a delivery is a draft-cavage signed
// POST, by the blog's key, that the receiving server verifies, of the
// Create the fan-out built.
func TestDeliveryIsSignedAndVerifies(t *testing.T) {
	t.Parallel()
	w := newDelivWorld(t)
	w.rig(t, nil, "remote.example")
	bob := w.follower(t, "remote.example", "bob", ownInbox)
	for _, d := range w.fanOut(t, w.queue(t, w.createEntry(t))) {
		if err := w.try(t, d, 1, 16); err != nil {
			t.Fatalf("deliver: %v", err)
		}
	}
	got := w.posts(bob.Inbox())
	if len(got) != 1 {
		t.Fatalf("%d deliveries, want 1", len(got))
	}
	r := got[0]
	wantKey := httpsBase + "/users/" + w.ann.blog.PublicID.String() + "#main-key"
	if !r.Verified || r.Scheme != httpsig.Cavage || r.KeyID != wantKey {
		t.Errorf("the delivery is verified %v, scheme %v, key %q; want verified, draft-cavage, %q", r.Verified, r.Scheme,
			r.KeyID, wantKey)
	}
	if id := activityID(t, r.Body); !strings.HasSuffix(id, "/posts/"+w.post.String()+"/1#create") {
		t.Errorf("the delivered activity is %q, want the post's Create", id)
	}
	if n := w.count(t, `SELECT count(*) FROM remote_hosts WHERE host = 'remote.example' AND failing_since IS NULL AND delivered_at IS NOT NULL`); n != 1 {
		t.Error("the server's delivery is not recorded")
	}
}

// TestFinalAnswersCancel: an inbox that answers 400, 404 or 410 refuses
// the delivery for good, and its job is cancelled; one that answers 401,
// 429 or 500 may take it later, and its job is tried again, the server
// marked failing.
func TestFinalAnswersCancel(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	for _, c := range []struct {
		status int
		final  bool
	}{
		{400, true}, {404, true}, {410, true}, {401, false}, {429, false}, {500, false},
	} {
		t.Run(strconv.Itoa(c.status), func(t *testing.T) {
			w := newDelivWorld(t)
			w.rig(t, nil, "remote.example")
			bob := w.follower(t, "remote.example", "bob", ownInbox)
			bob.InboxStatus(c.status)
			d := w.fanOne(t, w.queue(t, w.createEntry(t)))
			err := w.try(t, d, 1, 16)
			left := w.count(t, `SELECT count(*) FROM outbox_inboxes`)
			failing := w.count(t, `SELECT count(*) FROM remote_hosts WHERE failing_since IS NOT NULL`)
			if c.final {
				wantCancelled(t, "a final answer", err)
				if left != 0 || failing != 0 {
					t.Errorf("after a final answer %d inboxes are left and %d servers failing, want none", left, failing)
				}
				return
			}
			wantRetried(t, "an answer that may pass", err)
			if left != 1 || failing != 1 {
				t.Errorf("after an answer that may pass %d inboxes are left and %d servers failing, want 1 and 1", left, failing)
			}
			if err != nil && (strings.Contains(err.Error(), bob.Inbox()) || strings.Contains(err.Error(), bob.ID())) {
				t.Errorf("the error names the account: %q", err)
			}
			// The last attempt gives up, and the activity goes.
			if err := w.try(t, d, 16, 16); err == nil {
				t.Error("the last attempt succeeded")
			}
			if n := w.count(t, `SELECT count(*) FROM outbox`); n != 0 {
				t.Errorf("%d activities left after the last attempt, want none", n)
			}
		})
	}
}

// TestUntrustedCertificateIsRetried: an inbox whose certificate does not
// verify is tried again, as an expired certificate is often renewed soon.
func TestUntrustedCertificateIsRetried(t *testing.T) {
	t.Parallel()
	w := newDelivWorld(t)
	w.rig(t, func(o *outbound.Options) { o.RootCAs = x509.NewCertPool() }, "remote.example")
	w.follower(t, "remote.example", "bob", ownInbox)
	d := w.fanOne(t, w.queue(t, w.createEntry(t)))
	wantRetried(t, "an untrusted certificate", w.try(t, d, 1, 16))
	if n := w.count(t, `SELECT count(*) FROM outbox_inboxes`); n != 1 {
		t.Errorf("%d inboxes left, want 1", n)
	}
}

// TestDeletedPostIsNeverSent: a post deleted between its Create's
// queueing and its fan-out, or between the fan-out and the delivery, is
// sent to no one.
func TestDeletedPostIsNeverSent(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	t.Run("before the fan-out", func(t *testing.T) {
		w := newDelivWorld(t)
		w.rig(t, nil, "remote.example")
		w.follower(t, "remote.example", "bob", ownInbox)
		id := w.queue(t, w.createEntry(t))
		exec(t, w.s, `DELETE FROM posts WHERE id = ?`, w.postID)
		if d := w.fanOut(t, id); len(d) != 0 {
			t.Errorf("the fan-out of a deleted post queued %d deliveries", len(d))
		}
		if n := len(w.verse.Requests()); n != 0 {
			t.Errorf("%d requests sent", n)
		}
	})
	t.Run("before the delivery", func(t *testing.T) {
		w := newDelivWorld(t)
		w.rig(t, nil, "remote.example")
		w.follower(t, "remote.example", "bob", ownInbox)
		d := w.fanOne(t, w.queue(t, w.createEntry(t)))
		exec(t, w.s, `DELETE FROM posts WHERE id = ?`, w.postID)
		if err := w.try(t, d, 1, 16); err != nil {
			t.Errorf("deliver: %v", err)
		}
		if n := len(w.verse.Requests()); n != 0 {
			t.Errorf("%d requests sent", n)
		}
	})
	t.Run("unpublished before the fan-out", func(t *testing.T) {
		w := newDelivWorld(t)
		w.rig(t, nil, "remote.example")
		w.follower(t, "remote.example", "bob", ownInbox)
		id := w.queue(t, w.createEntry(t))
		exec(t, w.s, `UPDATE posts SET state = 'draft' WHERE id = ?`, w.postID)
		if d := w.fanOut(t, id); len(d) != 0 {
			t.Errorf("the fan-out of a draft queued %d deliveries", len(d))
		}
		if n := w.count(t, `SELECT count(*) FROM outbox`); n != 0 {
			t.Errorf("%d activities left, want the Create deleted", n)
		}
	})
}

// TestDeletingAPublishedPostSendsItsDelete: a Delete queued with the
// post's deletion, its inboxes copied first, reaches them after the post
// is gone, as a Tombstone of the object.
func TestDeletingAPublishedPostSendsItsDelete(t *testing.T) {
	t.Parallel()
	w := newDelivWorld(t)
	w.rig(t, nil, "remote.example")
	bob := w.follower(t, "remote.example", "bob", ownInbox)
	object := httpsBase + "/users/" + w.ann.blog.PublicID.String() + "/posts/" + w.post.String() + "/1"
	if err := w.fedDocsWorld.posts.Delete(t.Context(), w.sess(t, w.ann), w.post); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	rows := w.outbox(t)
	if len(rows) != 1 || rows[0].kind != "delete" {
		t.Fatalf("the outbox holds %+v, want the post's Delete", rows)
	}
	for _, d := range w.fanOut(t, rows[0].id) {
		if err := w.try(t, d, 1, 16); err != nil {
			t.Fatalf("deliver: %v", err)
		}
	}
	got := w.posts(bob.Inbox())
	if len(got) != 1 || activityID(t, got[0].Body) != object+"#delete" || !strings.Contains(string(got[0].Body), "Tombstone") {
		t.Fatalf("deliveries %d, want the object's Delete with a Tombstone", len(got))
	}
}

// TestGoodbyeOfSuspendedBlogIsSent: the Delete of a post deleted from a
// suspended blog reaches the follower, as that of a blog that federates
// does.
func TestGoodbyeOfSuspendedBlogIsSent(t *testing.T) {
	t.Parallel()
	w := newDelivWorld(t)
	w.rig(t, nil, "remote.example")
	bob := w.follower(t, "remote.example", "bob", ownInbox)
	exec(t, w.s, `UPDATE blogs SET standing = 'suspended' WHERE id = ?`, int64(w.ann.blog.ID))
	if err := w.fedDocsWorld.posts.Delete(t.Context(), w.sess(t, w.ann), w.post); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	rows := w.outbox(t)
	if len(rows) != 1 || rows[0].kind != "delete" {
		t.Fatalf("the outbox holds %+v, want the post's Delete", rows)
	}
	for _, d := range w.fanOut(t, rows[0].id) {
		if err := w.try(t, d, 1, 16); err != nil {
			t.Fatalf("deliver: %v", err)
		}
	}
	if got := w.posts(bob.Inbox()); len(got) != 1 {
		t.Fatalf("deliveries %d, want the object's Delete", len(got))
	}
}

// TestDeliveryNeverReachesAPrivateAddress: an inbox at a private address,
// written as one or as a name that resolves to one, is refused for good,
// and nothing connects.
func TestDeliveryNeverReachesAPrivateAddress(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newDelivWorld(t)
	w.rig(t, func(o *outbound.Options) {
		inner := o.Lookup
		o.Lookup = func(ctx context.Context, host string) ([]netip.Addr, error) {
			if host == "inside.example" {
				return []netip.Addr{netip.MustParseAddr("10.0.0.1")}, nil
			}
			return inner(ctx, host)
		}
	}, "remote.example")
	for i, inbox := range []struct{ host, url string }{
		{"inside.example", "https://inside.example/inbox"},
		{"10.0.0.1", "https://10.0.0.1/inbox"},
	} {
		hostKey, ok := federation.HostKey(inbox.host)
		if !ok {
			hostKey = "1.0.0.10."
		}
		actor := must[int64](t)(w.s.Queries().UpsertRemoteActor(t.Context(), storedb.UpsertRemoteActorParams{
			Iri: "https://" + inbox.host + "/users/x" + string(rune('0'+i)), Host: inbox.host, HostKey: hostKey,
			Handle: "x@" + inbox.host, Inbox: inbox.url, KeyID: "https://" + inbox.host + "/k" + string(rune('0'+i)),
			PublicKey: "unused", FetchedAt: 1,
		}))
		w.follow(t, actor)
	}
	for _, d := range w.fanOut(t, w.queue(t, w.createEntry(t))) {
		err := w.try(t, d, 1, 16)
		if _, retried := errors.AsType[*rivertype.JobSnoozeError](err); retried {
			t.Errorf("a private inbox was snoozed: %v", err)
		}
		if err != nil {
			wantCancelled(t, "a private inbox", err)
		}
	}
	if n := w.connects.Load(); n != 0 {
		t.Errorf("%d connections made, want none", n)
	}
	if n := w.count(t, `SELECT count(*) FROM outbox_inboxes`); n != 0 {
		t.Errorf("%d inboxes left, want none", n)
	}
}

// TestBlockedOrOffDropsAtRunTime: a delivery queued while all was well is
// dropped, nothing sent and its inbox deleted, when it runs while
// federation is off, the server is blocked, the site is in allow-list
// mode and the server is not listed, the blog is hidden, or the blog is
// suspended; and a departed blog's, sent whatever its blog was, while
// federation is off.
func TestBlockedOrOffDropsAtRunTime(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	for name, change := range map[string]func(t *testing.T, w *delivWorld){
		"federation off": func(t *testing.T, w *delivWorld) {
			exec(t, w.s, `UPDATE site_settings SET federation = 0`)
		},
		"server blocked": func(t *testing.T, w *delivWorld) {
			d, err := federation.ParseDomain("remote.example")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := w.fed.Block(t.Context(), app.ByOperator{}, d); err != nil {
				t.Fatal(err)
			}
		},
		"server not on the allow list": func(t *testing.T, w *delivWorld) {
			exec(t, w.s, `UPDATE site_settings SET federation_mode = 'allow-list'`)
		},
		// A departed blog's last activities are sent whatever its blog
		// was, but not while federation is off.
		"federation off, the blog departed": func(t *testing.T, w *delivWorld) {
			exec(t, w.s, `UPDATE local_actors SET departed_at = 5 WHERE id = ?`, w.actor)
			exec(t, w.s, `UPDATE site_settings SET federation = 0`)
		},
		"blog hidden": func(t *testing.T, w *delivWorld) {
			exec(t, w.s, `UPDATE blogs SET visibility = 'unlisted' WHERE id = ?`, int64(w.ann.blog.ID))
		},
		"blog suspended": func(t *testing.T, w *delivWorld) {
			exec(t, w.s, `UPDATE blogs SET standing = 'suspended' WHERE id = ?`, int64(w.ann.blog.ID))
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newDelivWorld(t)
			w.rig(t, nil, "remote.example")
			w.follower(t, "remote.example", "bob", ownInbox)
			d := w.fanOne(t, w.queue(t, w.createEntry(t)))
			change(t, w)
			if err := w.try(t, d, 1, 16); err != nil {
				t.Errorf("a dropped delivery: %v, want it done", err)
			}
			if n := len(w.verse.Requests()); n != 0 {
				t.Errorf("%d requests sent", n)
			}
			if n := w.count(t, `SELECT count(*) FROM outbox`); n != 0 {
				t.Errorf("%d activities left, want none", n)
			}
		})
	}
}

// TestBlockedMentionGetsNothing: an account the post mentions that the
// blog blocked, or that is on a blocked domain, gets nothing; the
// account mentioned beside it does.
func TestBlockedMentionGetsNothing(t *testing.T) {
	t.Parallel()
	w := newDelivWorld(t)
	w.rig(t, nil, "remote.example", "blocked.example")
	ok := w.verse.Account("remote.example", "ok")
	blocked := w.verse.Account("remote.example", "blocked")
	far := w.verse.Account("blocked.example", "far")
	e := w.mentionAll(t, ownInbox, ok, blocked, far)
	if _, err := w.s.Queries().InsertBlogBlock(t.Context(), storedb.InsertBlogBlockParams{
		PublicID: newPublicID(t).String(), BlogID: int64(w.ann.blog.ID), ActorIri: blocked.ID(), Handle: blocked.Handle(),
		CreatedAt: 1,
	}); err != nil {
		t.Fatal(err)
	}
	d, err := federation.ParseDomain("blocked.example")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.fed.Block(t.Context(), app.ByOperator{}, d); err != nil {
		t.Fatal(err)
	}
	for _, d := range w.fanOut(t, w.queue(t, e)) {
		if err := w.try(t, d, 1, 16); err != nil {
			t.Errorf("deliver: %v", err)
		}
	}
	if n := len(w.posts(ok.Inbox())); n != 1 {
		t.Errorf("the mentioned account got %d deliveries, want 1", n)
	}
	for _, a := range []*fedtest.Account{blocked, far} {
		if n := len(w.posts(a.Inbox())); n != 0 {
			t.Errorf("%s got %d deliveries, want none", a.Handle(), n)
		}
	}
}

// TestOutboxBodyGoesWhenDone: the activity's body, which holds the post's
// text, stays only while a delivery waits; once the last is done the
// activity is gone, and a departed actor's key is erased with it.
func TestOutboxBodyGoesWhenDone(t *testing.T) {
	t.Parallel()
	w := newDelivWorld(t)
	w.rig(t, nil, "a.example", "b.example")
	w.follower(t, "a.example", "one", ownInbox)
	w.follower(t, "b.example", "two", ownInbox)
	id := w.queue(t, w.createEntry(t))
	d := w.fanOut(t, id)
	if len(d) != 2 {
		t.Fatalf("%d deliveries, want 2", len(d))
	}
	if n := w.count(t, `SELECT count(*) FROM outbox WHERE id = ? AND instr(CAST(body AS TEXT), 'Hello, everyone.') > 0`, id); n != 1 {
		t.Fatal("the fan-out stored no body that holds the post's text")
	}
	if err := w.try(t, d[0], 1, 16); err != nil {
		t.Fatal(err)
	}
	if n := w.count(t, `SELECT count(*) FROM outbox WHERE id = ?`, id); n != 1 {
		t.Fatal("the activity went while a delivery waits")
	}
	if err := w.try(t, d[1], 1, 16); err != nil {
		t.Fatal(err)
	}
	if n := w.count(t, `SELECT count(*) FROM outbox`); n != 0 {
		t.Errorf("%d activities left once every delivery is done, want none", n)
	}

	// A departed actor's deletion: its key goes once it is delivered.
	exec(t, w.s, `UPDATE local_actors SET departed_at = 5 WHERE id = ?`, w.actor)
	id = w.queue(t, app.OutboxEntry{
		Actor: app.FromRow{ID: w.actor}, Kind: app.OutboxActorDelete, Recipients: app.Followers{Blog: w.ann.blog.ID},
		Made: w.clock(),
	})
	for _, d := range w.fanOut(t, id) {
		if err := w.try(t, d, 1, 16); err != nil {
			t.Fatal(err)
		}
	}
	if n := w.count(t, `SELECT count(*) FROM local_actors WHERE id = ? AND public_key IS NULL AND private_key IS NULL`, w.actor); n != 1 {
		t.Error("the departed actor's key is kept after its last activity was delivered")
	}
}

// TestDepartedKeyGoesWithNoRecipients: a departed actor's deletion with
// no follower to reach is deleted by its fan-out, the key with it, and
// the sweep erases the key of one whose outbox emptied otherwise.
func TestDepartedKeyGoesWithNoRecipients(t *testing.T) {
	t.Parallel()
	w := newDelivWorld(t)
	w.rig(t, nil, "remote.example")
	exec(t, w.s, `UPDATE local_actors SET departed_at = 5 WHERE id = ?`, w.actor)
	id := w.queue(t, app.OutboxEntry{
		Actor: app.FromRow{ID: w.actor}, Kind: app.OutboxActorDelete, Recipients: app.Followers{Blog: w.ann.blog.ID},
		Made: w.clock(),
	})
	if d := w.fanOut(t, id); len(d) != 0 {
		t.Fatalf("%d deliveries, want none", len(d))
	}
	if n := w.count(t, `SELECT count(*) FROM local_actors WHERE id = ? AND public_key IS NULL`, w.actor); n != 1 {
		t.Error("the key is kept")
	}
	// One whose key was left: the sweep erases it.
	other := w.blogOf(t, "ben", "blog")
	key := must[app.ActorPublicKey](t)(w.sender.BlogPublicKey(t.Context(), other.blog.ID))
	exec(t, w.s, `UPDATE local_actors SET departed_at = 5 WHERE id = ?`, key.ID)
	if n, err := w.sender.SweepDepartedKeys(t.Context()); err != nil || n != 1 {
		t.Errorf("SweepDepartedKeys = %d, %v, want 1", n, err)
	}
}

// TestOldActivitiesAreSweptWithADepartedKey: an activity still not
// delivered 30 days after it was made is swept with its recipients, and
// the key of its departed actor goes in the next sweep; a later one stays.
func TestOldActivitiesAreSweptWithADepartedKey(t *testing.T) {
	t.Parallel()
	w := newDelivWorld(t)
	ben := w.blogOf(t, "ben", "blog")
	inBubbleWith(t, func(t *testing.T) {
		w.rig(t, nil, "remote.example")
		w.follower(t, "remote.example", "one", ownInbox)
		exec(t, w.s, `UPDATE local_actors SET departed_at = 5 WHERE id = ?`, w.actor)
		old := w.queue(t, app.OutboxEntry{
			Actor: app.FromRow{ID: w.actor}, Kind: app.OutboxActorDelete, Recipients: app.Followers{Blog: w.ann.blog.ID},
			Made: w.clock(),
		})
		time.Sleep(30*24*time.Hour - time.Minute)
		recent := w.queue(t, app.OutboxEntry{
			Actor: app.FromBlog{Blog: ben.blog.ID}, Kind: app.OutboxActorUpdate, Recipients: app.Followers{Blog: ben.blog.ID},
			Made: w.clock(),
		})
		if n, err := w.sender.SweepOldOutbox(t.Context()); err != nil || n != 0 {
			t.Fatalf("a sweep a minute early = %d, %v, want nothing", n, err)
		}
		time.Sleep(time.Minute)
		if n, err := w.sender.SweepOldOutbox(t.Context()); err != nil || n != 1 {
			t.Fatalf("SweepOldOutbox = %d, %v, want 1", n, err)
		}
		if n, err := w.sender.SweepDepartedKeys(t.Context()); err != nil || n != 1 {
			t.Errorf("SweepDepartedKeys = %d, %v, want 1", n, err)
		}
		for id, want := range map[int64]int{old: 0, recent: 1} {
			if got := w.count(t, `SELECT count(*) FROM outbox WHERE id = ?`, id); got != want {
				t.Errorf("activity %d: %d rows, want %d", id, got, want)
			}
		}
		if n := w.count(t, `SELECT count(*) FROM outbox_inboxes WHERE outbox_id = ?`, old); n != 0 {
			t.Errorf("%d recipients of the old activity left, want none", n)
		}
		if n := w.count(t, `SELECT count(*) FROM local_actors WHERE id = ? AND private_key IS NULL`, w.actor); n != 1 {
			t.Error("the departed actor's key is kept")
		}
	})
}

// TestQueueOutboxMakesTheActorRow: a blog that never signed gets its actor
// row, with no key, when its first activity is queued.
func TestQueueOutboxMakesTheActorRow(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newDelivWorld(t)
	w.rig(t, nil, "remote.example")
	ben := w.blogOf(t, "ben", "blog")
	_ = w.queue(t, app.OutboxEntry{
		Actor: app.FromBlog{Blog: ben.blog.ID}, Kind: app.OutboxActorUpdate, Recipients: app.Followers{Blog: ben.blog.ID},
		Made: w.clock(),
	})
	if n := w.count(t, `SELECT count(*) FROM local_actors WHERE blog_id = ? AND public_key IS NULL`, int64(ben.blog.ID)); n != 1 {
		t.Error("no keyless actor row was made")
	}
	if n := len(w.queued.args); n != 1 {
		t.Errorf("%d jobs queued, want the fan-out", n)
	}
	// An entry that breaks its rules stores nothing.
	if _, err := app.QueueOutbox(t.Context(), w.s, w.queued, app.OutboxEntry{
		Actor: app.FromBlog{Blog: ben.blog.ID}, Kind: app.OutboxCreate, Recipients: app.Followers{Blog: ben.blog.ID},
		Made: w.clock(),
	}); err == nil {
		t.Error("a create with no post was queued")
	}
	if _, err := app.QueueOutbox(t.Context(), w.s, w.queued, app.OutboxEntry{
		Actor: app.FromBlog{Blog: ben.blog.ID}, Kind: app.OutboxQuoteReject, FollowIRI: "https://remote.example/q/1",
		FollowerIRI: "https://remote.example/users/bob", Recipients: app.Followers{Blog: ben.blog.ID}, Made: w.clock(),
	}); err == nil {
		t.Error("a quote's reject with no object was queued")
	}
}

// TestDeadHostLosesFollowersOnce: a server whose deliveries failed on 7
// days loses its followers and the deliveries waiting for it, logged once;
// one that failed on 6 keeps them; and the next sweep does nothing again.
func TestDeadHostLosesFollowersOnce(t *testing.T) {
	t.Parallel()
	w := newDelivWorld(t)
	w.rig(t, nil, "dead.example", "ill.example")
	w.follower(t, "dead.example", "a", ownInbox)
	w.follower(t, "dead.example", "b", ownInbox)
	w.follower(t, "ill.example", "c", ownInbox)
	_ = w.fanOut(t, w.queue(t, w.createEntry(t)))
	for host, days := range map[string]int{"dead.example": federation.DeadDays, "ill.example": federation.DeadDays - 1} {
		exec(t, w.s, `INSERT INTO remote_hosts (host, failing_since, failing_days, last_failed_day) VALUES (?, 1, ?, 20)`, host, days)
	}
	n, err := w.sender.SweepDeadHosts(t.Context())
	if err != nil || n != 2 {
		t.Fatalf("SweepDeadHosts = %d, %v, want 2", n, err)
	}
	if got := w.count(t, `SELECT count(*) FROM followers`); got != 1 {
		t.Errorf("%d followers left, want the ill server's 1", got)
	}
	if got := w.count(t, `SELECT count(*) FROM outbox_inboxes WHERE host = 'dead.example'`); got != 0 {
		t.Errorf("%d deliveries left for the dead server", got)
	}
	recs := logRecords(t, w.logs, deadHostMsgText)
	if len(recs) != 1 || recs[0]["host"] != "dead.example" || recs[0]["level"] != "WARN" {
		t.Errorf("logged %v, want one warning naming dead.example", recs)
	}
	if n, err := w.sender.SweepDeadHosts(t.Context()); err != nil || n != 0 {
		t.Errorf("a second sweep = %d, %v, want nothing", n, err)
	}
	if recs := logRecords(t, w.logs, deadHostMsgText); len(recs) != 1 {
		t.Errorf("logged %d times, want once", len(recs))
	}
}

// TestDeadHostCountsFailingDays: a server loses its followers once its
// deliveries have failed on 7 different UTC days with none arriving
// between, however far apart those days are. One that failed on 6 days
// keeps them; so does one that failed on 7 days with a delivery arriving
// between them, and one that failed many times on a single day. The
// warning names the server's host alone.
func TestDeadHostCountsFailingDays(t *testing.T) {
	t.Parallel()
	w := newDelivWorld(t)
	inBubbleWith(t, func(t *testing.T) {
		hosts := []string{"seven.example", "six.example", "reset.example", "oneday.example"}
		w.rig(t, nil, hosts...)
		for _, h := range hosts {
			w.follower(t, h, "f", ownInbox).InboxStatus(http.StatusServiceUnavailable)
		}
		// A second account on reset.example, whose inbox takes deliveries.
		w.follower(t, "reset.example", "g", ownInbox)
		of := map[string]app.DeliverArgs{}
		for _, d := range w.fanOut(t, w.queue(t, w.createEntry(t))) {
			var inbox string
			if err := w.s.DB().QueryRowContext(t.Context(), `SELECT inbox FROM outbox_inboxes WHERE id = ?`, d.Inbox).Scan(&inbox); err != nil {
				t.Fatal(err)
			}
			of[strings.Split(inbox, "/")[2]+"/"+strings.Split(inbox, "/")[4]] = d
		}
		attempt := 0
		try := func(h string, arrives bool) {
			t.Helper()
			attempt++
			err := w.try(t, of[h], attempt, 1000)
			if !arrives {
				wantRetried(t, h+"'s failing delivery", err)
			} else if err != nil {
				t.Fatalf("the delivery to %s = %v, want it arrived", h, err)
			}
		}
		// The bubble's clock starts at midnight UTC. On each even day, from
		// day 0 to day 12, deliveries fail; the odd days are quiet.
		for d := range 13 {
			if d > 0 {
				time.Sleep(24 * time.Hour)
			}
			if d%2 != 0 {
				continue
			}
			try("seven.example/f", false)
			if d < 12 {
				try("six.example/f", false)
			}
			if d == 6 {
				// A delivery to reset.example arrives between its failures:
				// 3 failing days before it, then 4 after.
				try("reset.example/g", true)
			}
			try("reset.example/f", false)
		}
		// oneday.example fails 12 times within day 12.
		for range 12 {
			try("oneday.example/f", false)
			time.Sleep(10 * time.Minute)
		}
		n, err := w.sender.SweepDeadHosts(t.Context())
		if err != nil || n != 1 {
			t.Fatalf("SweepDeadHosts = %d, %v, want seven.example's 1 follower", n, err)
		}
		for h, want := range map[string]int{"seven.example": 0, "six.example": 1, "reset.example": 2, "oneday.example": 1} {
			if got := w.count(t, `SELECT count(*) FROM followers AS f JOIN remote_actors AS a ON a.id = f.actor_id WHERE a.host = ?`, h); got != want {
				t.Errorf("%s has %d followers left, want %d", h, got, want)
			}
		}
		recs := logRecords(t, w.logs, deadHostMsgText)
		if len(recs) != 1 || recs[0]["host"] != "seven.example" || recs[0]["level"] != "WARN" {
			t.Fatalf("logged %v, want one warning naming seven.example", recs)
		}
		for k, v := range recs[0] {
			if s, ok := v.(string); ok && strings.Contains(s, "/users/") {
				t.Errorf("the warning's %s names an account: %q", k, s)
			}
		}
	})
}

// TestDeadHostRecheckedWhenRemoved: a server the sweep found dead, whose
// delivery arrived before its followers were removed, keeps them: the
// removal checks its failing days again, in its own transaction.
func TestDeadHostRecheckedWhenRemoved(t *testing.T) {
	t.Parallel()
	w := newDelivWorld(t)
	w.rig(t, nil, "back.example")
	w.follower(t, "back.example", "f", ownInbox)
	exec(t, w.s, `INSERT INTO remote_hosts (host, failing_since, failing_days, last_failed_day) VALUES ('back.example', 1, ?, 20)`,
		federation.DeadDays)
	// The sweep's selection, before the delivery.
	hosts, err := w.s.Queries().DeadHosts(t.Context(), storedb.DeadHostsParams{
		Days: sql.NullInt64{Int64: federation.DeadDays, Valid: true}, Max: 10,
	})
	if err != nil || len(hosts) != 1 || hosts[0] != "back.example" {
		t.Fatalf("DeadHosts = %v, %v; want back.example", hosts, err)
	}
	if err := w.s.Queries().RecordDelivered(t.Context(), storedb.RecordDeliveredParams{
		Host: "back.example", DeliveredAt: sql.NullInt64{Int64: w.clock().UnixMilli(), Valid: true},
	}); err != nil {
		t.Fatal(err)
	}
	if n, err := w.sender.DropHost(t.Context(), hosts[0]); err != nil || n != 0 {
		t.Errorf("DropHost of a server whose delivery arrived = %d, %v; want nothing removed", n, err)
	}
	if got := w.count(t, `SELECT count(*) FROM followers`); got != 1 {
		t.Errorf("%d followers left, want back.example's 1", got)
	}
	if recs := logRecords(t, w.logs, deadHostMsgText); len(recs) != 0 {
		t.Errorf("logged %v, want no warning", recs)
	}
	if got := w.count(t, `SELECT count(*) FROM remote_hosts WHERE host = 'back.example' AND delivered_at IS NOT NULL`); got != 1 {
		t.Error("the server's delivery was forgotten")
	}
}

// deadHostMsgText is the warning a dead server's sweep logs.
const deadHostMsgText = "a server that failed on 7 different days lost its followers"

// TestUnusedRemoteAccountsAreSwept: an account no row names, last used 30
// days ago, is deleted; one used since, and a follower, stay.
func TestUnusedRemoteAccountsAreSwept(t *testing.T) {
	t.Parallel()
	w := newDelivWorld(t)
	inBubbleWith(t, func(t *testing.T) {
		w.rig(t, nil, "remote.example")
		old := w.remote(t, w.verse.Account("remote.example", "old"), ownInbox)
		follower := w.remote(t, w.verse.Account("remote.example", "follower"), ownInbox)
		w.follow(t, follower)
		time.Sleep(30*24*time.Hour - time.Minute)
		recent := w.remote(t, w.verse.Account("remote.example", "recent"), ownInbox)
		if n, err := w.sender.SweepUnusedAccounts(t.Context()); err != nil || n != 0 {
			t.Fatalf("a sweep a minute early = %d, %v, want nothing", n, err)
		}
		time.Sleep(time.Minute)
		if n, err := w.sender.SweepUnusedAccounts(t.Context()); err != nil || n != 1 {
			t.Fatalf("SweepUnusedAccounts = %d, %v, want 1", n, err)
		}
		for id, want := range map[int64]int{old: 0, follower: 1, recent: 1} {
			if got := w.count(t, `SELECT count(*) FROM remote_actors WHERE id = ?`, id); got != want {
				t.Errorf("account %d: %d rows, want %d", id, got, want)
			}
		}
	})
}

// jobsClient returns a jobs Client of the world's store with the real
// fan-out and delivery workers, and whatever more add registers.
func (w *delivWorld) jobsClient(t *testing.T, add func(*river.Workers) error) *jobs.Client {
	t.Helper()
	fan := must[*app.FederateWorker](t)(app.NewFederateWorker(app.FederateDeps{
		Store: w.s, Docs: w.docs, Jobs: jobs.Running{}, Clock: w.clock, Log: slog.New(slog.DiscardHandler),
	}))
	workers := river.NewWorkers()
	if err := errors.Join(river.AddWorkerSafely(workers, fan), river.AddWorkerSafely(workers, w.deliver)); err != nil {
		t.Fatal(err)
	}
	if add != nil {
		if err := add(workers); err != nil {
			t.Fatal(err)
		}
	}
	c, err := jobs.New(jobs.Deps{
		Store: w.s, Workers: workers, Clock: time.Now, Rand: deterministicRand{}, Log: slog.New(slog.NewJSONHandler(w.logs, nil)),
		Options: jobs.DefaultOptions(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// running runs c until the function it returns is called, which waits
// for Run to return.
func running(t *testing.T, c *jobs.Client) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	return func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Run: %v", err)
		}
	}
}

// queueWith queues e through c, and returns the activity's ID.
func (w *delivWorld) queueWith(t *testing.T, c *jobs.Client, e app.OutboxEntry) int64 {
	t.Helper()
	return must[int64](t)(app.QueueOutbox(t.Context(), w.s, c, e))
}

// inBubbleWith runs f in a synctest bubble.
func inBubbleWith(t *testing.T, f func(t *testing.T)) {
	t.Helper()
	synctest.Test(t, f)
}

// TestSlowHostDelaysNoOther: a server that takes 15 s to answer holds up
// no delivery to any other: theirs arrive at once.
func TestSlowHostDelaysNoOther(t *testing.T) {
	t.Parallel()
	w := newDelivWorld(t)
	inBubbleWith(t, func(t *testing.T) {
		w.rig(t, nil, "slow.example", "a.example", "b.example", "c.example")
		slow := w.follower(t, "slow.example", "s", ownInbox)
		slow.Slow(15 * time.Second)
		var fast []*fedtest.Account
		for _, h := range []string{"a.example", "b.example", "c.example"} {
			fast = append(fast, w.follower(t, h, "f", ownInbox))
		}
		c := w.jobsClient(t, nil)
		_ = w.queueWith(t, c, w.createEntry(t))
		stop := running(t, c)
		time.Sleep(3 * time.Second)
		for _, a := range fast {
			if n := len(w.posts(a.Inbox())); n != 1 {
				t.Errorf("%s got %d deliveries 3 s in, want 1", a.Handle(), n)
			}
		}
		if n := w.count(t, `SELECT count(*) FROM outbox_inboxes WHERE host = 'slow.example'`); n != 1 {
			t.Errorf("the slow server's delivery is done 3 s in: %d left", n)
		}
		stop()
	})
}

// TestHostSlotsSnooze: three deliveries due at once to one server run two
// at a time; the third waits 5 s, and is sent once a slot is free.
func TestHostSlotsSnooze(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newDelivWorld(t)
	inBubbleWith(t, func(t *testing.T) {
		w.rig(t, nil, "remote.example")
		var accounts []*fedtest.Account
		for _, u := range []string{"a", "b", "c"} {
			a := w.follower(t, "remote.example", u, ownInbox)
			a.Slow(10 * time.Second)
			accounts = append(accounts, a)
		}
		c := w.jobsClient(t, nil)
		_ = w.queueWith(t, c, w.createEntry(t))
		stop := running(t, c)
		inboxPosts := func() int {
			n := 0
			for _, a := range accounts {
				n += len(w.posts(a.Inbox()))
			}
			return n
		}
		time.Sleep(4 * time.Second)
		if n := inboxPosts(); n != 2 {
			t.Errorf("%d deliveries began 4 s in, want 2", n)
		}
		// A snoozed job is due later, its attempt given back.
		if n := w.count(t, `SELECT count(*) FROM river_job WHERE kind = 'deliver' AND attempt = 0 AND scheduled_at > ?`,
			time.Now().UTC().Format("2006-01-02 15:04:05.000")); n != 1 {
			t.Errorf("%d deliveries wait for a slot, want 1", n)
		}
		time.Sleep(30 * time.Second)
		if n := inboxPosts(); n != 3 {
			t.Errorf("%d deliveries began in all, want 3", n)
		}
		if n := w.count(t, `SELECT count(*) FROM river_job WHERE kind = 'deliver' AND state = 'completed'`); n != 3 {
			t.Errorf("%d deliveries completed, want 3", n)
		}
		stop()
	})
}

// TestRestartSendsTheSameActivity: a delivery cut off by a stop is sent
// again after the next start, with the same activity.
func TestRestartSendsTheSameActivity(t *testing.T) {
	t.Parallel()
	w := newDelivWorld(t)
	inBubbleWith(t, func(t *testing.T) {
		w.rig(t, nil, "remote.example")
		bob := w.follower(t, "remote.example", "bob", ownInbox)
		bob.Slow(time.Minute)
		c := w.jobsClient(t, nil)
		_ = w.queueWith(t, c, w.createEntry(t))
		stop := running(t, c)
		time.Sleep(3 * time.Second)
		stop()
		if n := len(w.posts(bob.Inbox())); n != 1 {
			t.Fatalf("%d deliveries before the stop, want 1", n)
		}
		bob.Slow(0)
		stop = running(t, w.jobsClient(t, nil))
		time.Sleep(3 * time.Second)
		stop()
		got := w.posts(bob.Inbox())
		if len(got) != 2 {
			t.Fatalf("%d deliveries, want 2", len(got))
		}
		if a, b := activityID(t, got[0].Body), activityID(t, got[1].Body); a != b || string(got[0].Body) != string(got[1].Body) {
			t.Errorf("the second delivery sent %q, the first %q: want the same activity", b, a)
		}
		if n := w.count(t, `SELECT count(*) FROM outbox`); n != 0 {
			t.Errorf("%d activities left, want none", n)
		}
	})
}

// TestDeliveriesDoNotStarveTheDefaultQueue: a scheduled post due while
// 1,000 deliveries wait to a server that does not answer is published at
// once.
func TestDeliveriesDoNotStarveTheDefaultQueue(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newDelivWorld(t)
	ed := text("Later.")
	ed.Date = formDate(at.Add(time.Hour).Format("2006-01-02T15:04"))
	later := w.create(t, w.ann, ed, app.HowPublish)
	w.clock2(t).set(at.Add(2 * time.Hour))
	inBubbleWith(t, func(t *testing.T) {
		w.rig(t, nil, "remote.example")
		slow := w.follower(t, "remote.example", "s", ownInbox)
		slow.Slow(time.Minute)
		id := w.queue(t, w.createEntry(t))
		_ = w.fanOut(t, id)
		if err := w.s.InSQLTx(t.Context(), func(tx *sql.Tx, q *storedb.Queries) error {
			for i := range 999 {
				if _, err := tx.ExecContext(t.Context(), `INSERT INTO outbox_inboxes (outbox_id, inbox, host) VALUES (?, ?, 'remote.example')`,
					id, slow.Inbox()+"?n="+strconv.Itoa(i)); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		pw := must[*app.PublishWorker](t)(app.NewPublishWorker(app.PublishDeps{
			Store: w.s, Renderer: w.renderer, Jobs: jobs.Running{}, Base: baseURL(t, httpsBase), Clock: w.now,
			Log: slog.New(slog.DiscardHandler),
		}))
		c := w.jobsClient(t, func(ws *river.Workers) error { return river.AddWorkerSafely(ws, pw) })
		if err := w.s.InSQLTx(t.Context(), func(tx *sql.Tx, q *storedb.Queries) error {
			inboxes, err := q.OutboxInboxesOf(t.Context(), storedb.OutboxInboxesOfParams{OutboxID: id, After: 0, Max: 2000})
			if err != nil {
				return err
			}
			for _, in := range inboxes {
				if _, err := c.InsertTx(t.Context(), tx, app.DeliverArgs{Outbox: id, Inbox: in.ID}); err != nil {
					return err
				}
			}
			_, err = c.InsertTx(t.Context(), tx, app.PublishArgs{Post: post.ID(w.idOfPost(t, later))})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if n := w.count(t, `SELECT count(*) FROM river_job WHERE kind = 'deliver'`); n != 1000 {
			t.Fatalf("%d deliveries wait, want 1,000", n)
		}
		stop := running(t, c)
		time.Sleep(3 * time.Second)
		state := ""
		if err := w.s.DB().QueryRowContext(t.Context(), `SELECT state FROM posts WHERE public_id = ?`, later.String()).Scan(&state); err != nil {
			t.Fatal(err)
		}
		if state != "published" {
			t.Errorf("the scheduled post is %s 3 s in, want published", state)
		}
		stop()
	})
}

// idOfPost returns the row of the post id.
func (w *delivWorld) idOfPost(t *testing.T, id account.PublicID) int64 {
	t.Helper()
	var n int64
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT id FROM posts WHERE public_id = ?`, id.String()).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// clock2 returns the world's fake clock.
func (w *delivWorld) clock2(t *testing.T) *fakeClock {
	t.Helper()
	if w.signInWorld.clock == nil {
		t.Fatal("the world has no fake clock")
	}
	return w.signInWorld.clock
}

// TestTwoActivitiesReachTheSameInbox: a second activity to an inbox that
// had one delivered reaches it too, though the first's rows are gone and
// its delivery is kept as done, and the outbox empties after each.
func TestTwoActivitiesReachTheSameInbox(t *testing.T) {
	t.Parallel()
	w := newDelivWorld(t)
	inBubbleWith(t, func(t *testing.T) {
		w.rig(t, nil, "remote.example")
		bob := w.follower(t, "remote.example", "bob", ownInbox)
		c := w.jobsClient(t, nil)
		stop := running(t, c)
		first := w.queueWith(t, c, w.createEntry(t))
		time.Sleep(3 * time.Second)
		if n := w.count(t, `SELECT count(*) FROM outbox`); n != 0 {
			t.Fatalf("%d activities left after the first, want none", n)
		}
		firstInbox := w.count(t, `SELECT json_extract(args, '$.inbox') FROM river_job WHERE kind = 'deliver'`)
		update := w.createEntry(t)
		update.Kind = app.OutboxUpdate
		// An activity's ID, and its inboxes', is never given again.
		if second := w.queueWith(t, c, update); second == first {
			t.Errorf("the second activity has the first's ID %d", first)
		}
		if n := w.count(t, `SELECT count(*) FROM outbox_inboxes WHERE id = ?`, firstInbox); n != 0 {
			t.Errorf("the second activity's inbox has the first's ID %d", firstInbox)
		}
		time.Sleep(3 * time.Second)
		stop()
		if n := len(w.posts(bob.Inbox())); n != 2 {
			t.Errorf("the inbox got %d deliveries, want 2", n)
		}
		if n := w.count(t, `SELECT count(*) FROM outbox`); n != 0 {
			t.Errorf("%d activities left after the second, want none", n)
		}
	})
}

// skippingJobs queues nothing, and reports each job as queued already.
type skippingJobs struct{}

func (skippingJobs) InsertTx(context.Context, *sql.Tx, river.JobArgs) (bool, error) {
	return false, nil
}

func (skippingJobs) InsertTxAt(context.Context, *sql.Tx, river.JobArgs, time.Time) (bool, error) {
	return false, nil
}

// TestFanOutNotesDeliveriesQueuedAlready: a fan-out whose deliveries were
// queued already says how many, at debug, naming no inbox.
func TestFanOutNotesDeliveriesQueuedAlready(t *testing.T) {
	t.Parallel()
	w := newDelivWorld(t)
	w.rig(t, nil, "remote.example")
	bob := w.follower(t, "remote.example", "bob", ownInbox)
	w.follower(t, "remote.example", "ann", ownInbox)
	fan := must[*app.FederateWorker](t)(app.NewFederateWorker(app.FederateDeps{
		Store: w.s, Docs: w.docs, Jobs: skippingJobs{}, Clock: w.clock,
		Log: slog.New(slog.NewJSONHandler(w.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
	}))
	id := w.queue(t, w.createEntry(t))
	if err := fan.Work(t.Context(), &river.Job[app.FederateArgs]{
		JobRow: &rivertype.JobRow{Attempt: 1, MaxAttempts: 12}, Args: app.FederateArgs{Outbox: id},
	}); err != nil {
		t.Fatal(err)
	}
	recs := logRecords(t, w.logs, "a fan-out found deliveries queued already")
	if len(recs) != 1 || recs[0]["level"] != "DEBUG" || recs[0]["deliveries"] != float64(2) {
		t.Errorf("logged %v, want one debug record of 2 deliveries", recs)
	}
	if strings.Contains(w.logs.String(), bob.Inbox()) {
		t.Error("the log names an inbox")
	}
}

// TestBlockedMentionIsLeftOutOfTheBody: an account the post mentions that
// the blog blocked, or that is on a blocked domain, is neither tagged nor
// addressed in the body that reaches a server it shares with a follower,
// so that server does not show it the post; the account mentioned beside
// it is.
func TestBlockedMentionIsLeftOutOfTheBody(t *testing.T) {
	t.Parallel()
	w := newDelivWorld(t)
	w.rig(t, nil, "remote.example", "blocked.example")
	w.follower(t, "remote.example", "fan", sharedInbox)
	ok := w.verse.Account("remote.example", "ok")
	blocked := w.verse.Account("remote.example", "blocked")
	far := w.verse.Account("blocked.example", "far")
	e := w.mentionAll(t, sharedInbox, ok, blocked, far)
	if _, err := w.s.Queries().InsertBlogBlock(t.Context(), storedb.InsertBlogBlockParams{
		PublicID: newPublicID(t).String(), BlogID: int64(w.ann.blog.ID), ActorIri: blocked.ID(), Handle: blocked.Handle(),
		CreatedAt: 1,
	}); err != nil {
		t.Fatal(err)
	}
	d, err := federation.ParseDomain("blocked.example")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.fed.Block(t.Context(), app.ByOperator{}, d); err != nil {
		t.Fatal(err)
	}
	for _, d := range w.fanOut(t, w.queue(t, e)) {
		if err := w.try(t, d, 1, 16); err != nil {
			t.Errorf("deliver: %v", err)
		}
	}
	got := w.posts("https://remote.example/inbox")
	if len(got) != 1 {
		t.Fatalf("the shared inbox got %d deliveries, want 1", len(got))
	}
	body := string(got[0].Body)
	if !strings.Contains(body, ok.ID()) {
		t.Error("the body leaves out the account mentioned beside them")
	}
	for _, a := range []*fedtest.Account{blocked, far} {
		if strings.Contains(body, a.ID()) {
			t.Errorf("the body names %s", a.Handle())
		}
	}
}

// TestDoneDeliveryDoesNotHoldItsArguments: a delivery kept as done does
// not stop a later one of the same arguments from being queued and sent.
func TestDoneDeliveryDoesNotHoldItsArguments(t *testing.T) {
	t.Parallel()
	w := newDelivWorld(t)
	inBubbleWith(t, func(t *testing.T) {
		w.rig(t, nil, "remote.example")
		bob := w.follower(t, "remote.example", "bob", ownInbox)
		c := w.jobsClient(t, nil)
		stop := running(t, c)
		id := w.queueWith(t, c, w.createEntry(t))
		time.Sleep(3 * time.Second)
		inbox := w.count(t, `SELECT json_extract(args, '$.inbox') FROM river_job WHERE kind = 'deliver' AND state = 'completed'`)
		// The same rows again, as a store that gave IDs again would make.
		if err := w.s.InSQLTx(t.Context(), func(tx *sql.Tx, _ *storedb.Queries) error {
			if _, err := tx.ExecContext(t.Context(), `INSERT INTO outbox (id, actor_id, kind, post_id, number, created_at)
				VALUES (?, ?, 'create', ?, 1, ?)`, id, w.actor, w.postID, w.clock().UnixMilli()); err != nil {
				return err
			}
			if _, err := tx.ExecContext(t.Context(), `INSERT INTO outbox_inboxes (id, outbox_id, inbox, host)
				VALUES (?, ?, ?, 'remote.example')`, inbox, id, bob.Inbox()); err != nil {
				return err
			}
			_, err := c.InsertTx(t.Context(), tx, app.FederateArgs{Outbox: id})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(3 * time.Second)
		stop()
		if n := len(w.posts(bob.Inbox())); n != 2 {
			t.Errorf("the inbox got %d deliveries, want 2", n)
		}
		if n := w.count(t, `SELECT count(*) FROM outbox`); n != 0 {
			t.Errorf("%d activities left, want none", n)
		}
	})
}

// failOnceJobs queues through queued, but fails the first delivery it is
// asked to queue.
type failOnceJobs struct {
	queued *queuedJobs
	failed bool
}

func (j *failOnceJobs) InsertTx(ctx context.Context, tx *sql.Tx, args river.JobArgs) (bool, error) {
	if _, ok := args.(app.DeliverArgs); ok && !j.failed {
		j.failed = true
		return false, errors.New("the job queue is not there")
	}
	return j.queued.InsertTx(ctx, tx, args)
}

func (j *failOnceJobs) InsertTxAt(ctx context.Context, tx *sql.Tx, args river.JobArgs, at time.Time) (bool, error) {
	return j.queued.InsertTxAt(ctx, tx, args, at)
}

// TestHeldFanOutRetryQueuesEveryDelivery: a held fan-out that builds the
// activity's body, then fails to queue its deliveries, queues every one
// of them when it runs again, and the activity is finished once they are
// delivered.
func TestHeldFanOutRetryQueuesEveryDelivery(t *testing.T) {
	t.Parallel()
	w := newDelivWorld(t)
	w.rig(t, nil, "remote.example")
	bob := w.follower(t, "remote.example", "bob", ownInbox)
	ann := w.follower(t, "remote.example", "ann", ownInbox)
	e := w.createEntry(t)
	e.FanOutAt = w.clock().Add(30 * time.Second)
	id := w.queue(t, e)
	fan := must[*app.FederateWorker](t)(app.NewFederateWorker(app.FederateDeps{
		Store: w.s, Docs: w.docs, Jobs: &failOnceJobs{queued: w.queued}, Clock: w.clock, Log: slog.New(slog.DiscardHandler),
	}))
	held := func(attempt int) error {
		return fan.Work(t.Context(), &river.Job[app.FederateArgs]{
			JobRow: &rivertype.JobRow{Attempt: attempt, MaxAttempts: 12}, Args: app.FederateArgs{Outbox: id, Held: true},
		})
	}
	if err := held(1); err == nil {
		t.Fatal("the held fan-out whose deliveries could not be queued did not fail")
	}
	if err := held(2); err != nil {
		t.Fatalf("the held fan-out run again: %v", err)
	}
	deliveries := w.recorded()
	if len(deliveries) != 2 {
		t.Fatalf("the held fan-out run again queued %d deliveries, want 2", len(deliveries))
	}
	for _, d := range deliveries {
		if err := w.try(t, d, 1, 16); err != nil {
			t.Errorf("deliver: %v", err)
		}
	}
	for _, a := range []*fedtest.Account{bob, ann} {
		if n := len(w.posts(a.Inbox())); n != 1 {
			t.Errorf("%s got %d deliveries, want 1", a.Handle(), n)
		}
	}
	if n := w.count(t, `SELECT count(*) FROM outbox WHERE id = ?`, id); n != 0 {
		t.Errorf("the activity is still in the outbox (%d rows), want it finished", n)
	}
}

// mentionAll makes the world's post mention each of accounts, stored with
// their inboxes in, and found, and returns the Create of the post to its
// audience with those mentions.
func (w *delivWorld) mentionAll(t *testing.T, in inboxes, accounts ...*fedtest.Account) app.OutboxEntry {
	t.Helper()
	var written []string
	for _, a := range accounts {
		m := "@" + a.Handle()
		if err := w.s.Queries().UpsertPostMention(t.Context(), storedb.UpsertPostMentionParams{
			PostID: w.postID, Written: m,
			ActorID: sql.NullInt64{Int64: w.remote(t, a, in), Valid: true}, Link: a.ID(), ResolvedAt: 1,
		}); err != nil {
			t.Fatal(err)
		}
		written = append(written, m)
	}
	exec(t, w.s, `UPDATE revisions SET body = ? WHERE post_id = ?`, "Hello "+strings.Join(written, " ")+".", w.postID)
	e := w.createEntry(t)
	e.Recipients = app.PostAudience{Post: post.ID(w.postID), Blog: w.ann.blog.ID, Mentions: written}
	return e
}
