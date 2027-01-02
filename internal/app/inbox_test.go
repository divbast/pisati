// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json/v2"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/activitypub/httpsig"
	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/federation"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/fedtest"
	"github.com/pisati-platform/pisati/internal/outbound"
	"github.com/pisati-platform/pisati/internal/store/storedb"
	"github.com/pisati-platform/pisati/internal/storetest"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// inboxWorld is a delivWorld whose site receives activities through its
// Inbox, from the accounts of its fake fediverse: ann's blog federates,
// with one published post at object number 1.
type inboxWorld struct {
	*delivWorld
	inbox   *app.Inbox
	reports *app.Reports
	addrs   federation.Addresses
	// ids numbers the activities the tests make, so that each has its own
	// ID.
	ids atomic.Int64
}

// newInboxWorld returns an inboxWorld reaching a fediverse of hosts.
func newInboxWorld(t *testing.T, hosts ...string) *inboxWorld {
	t.Helper()
	d := newDelivWorld(t)
	d.rig(t, nil, hosts...)
	client := func(o outbound.Options) *outbound.Client {
		c, err := outbound.New(d.verse.Options(o))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(c.CloseIdleConnections)
		return c
	}
	fetcher := must[*app.Fetcher](t)(app.NewFetcher(app.FetcherDeps{
		Docs: client(app.DocumentOptions()), WebFinger: client(app.WebFingerOptions()), Store: d.s, Federation: d.sender,
		Clock: time.Now,
	}))
	ver := must[*app.Verifier](t)(app.NewVerifier(app.VerifierDeps{
		Fetcher: fetcher, Federation: d.sender, Base: baseURL(t, httpsBase), Clock: time.Now,
	}))
	addrs := must[federation.Addresses](t)(federation.NewAddresses(httpsBase))
	log := slog.New(slog.NewJSONHandler(d.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	reports := must[*app.Reports](t)(app.NewReports(app.ReportsDeps{Store: d.s, Clock: d.now, Rand: rand.Reader, Logger: log}))
	inbox := must[*app.Inbox](t)(app.NewInbox(app.InboxDeps{
		Store: d.s, Federation: d.sender, Verifier: ver, Jobs: d.queued, Clock: time.Now, Rand: rand.Reader,
		Log: log, Addresses: addrs, Reports: reports,
	}))
	return &inboxWorld{delivWorld: d, inbox: inbox, addrs: addrs, reports: reports}
}

// activity is an activity as JSON members.
type activity map[string]any

// id returns a new activity ID on a's server.
func (w *inboxWorld) id(a *fedtest.Account) string {
	return a.ID() + "/activities/" + strconv.FormatInt(w.ids.Add(1), 10)
}

// act returns the activity typ by a of object, with a new ID.
func (w *inboxWorld) act(a *fedtest.Account, typ string, object any) activity {
	return activity{
		"@context": "https://www.w3.org/ns/activitystreams", "id": w.id(a), "type": typ, "actor": a.ID(), "object": object,
	}
}

// undo returns a's Undo of inner, which it embeds.
func (w *inboxWorld) undo(a *fedtest.Account, inner activity) activity {
	delete(inner, "@context")
	return w.act(a, "Undo", map[string]any(inner))
}

// blogActor is the actor of ann's blog.
func (w *inboxWorld) blogActor() string { return w.addrs.Actor(w.ann.blog.PublicID) }

// object is the address of the world's post at number 1.
func (w *inboxWorld) object(t *testing.T) string {
	t.Helper()
	return w.addrs.Object(w.ann.blog.PublicID, w.post, one(t))
}

// body encodes act.
func body(t *testing.T, act activity) []byte {
	t.Helper()
	b, err := json.Marshal(map[string]any(act))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// post returns a POST of b to path, as an inbox receives it, signed by
// signer when it is not nil.
func inboxRequest(t *testing.T, path string, b []byte, signer *fedtest.Account) *http.Request {
	t.Helper()
	r := request(t, http.MethodPost, httpsBase+path, b)
	r.Header.Set("Content-Type", "application/activity+json")
	if signer != nil {
		signAs(t, r, b, signer.Key(), httpsig.Cavage, time.Now())
	}
	return r
}

// receive gives the inbox r, carrying b, and returns its answer.
func (w *inboxWorld) receive(t *testing.T, r *http.Request, b []byte) app.InboxAnswer {
	t.Helper()
	got, err := w.inbox.Receive(t.Context(), r, b, nil)
	if err != nil {
		t.Fatalf("Receive: %v", err)
	}
	return got
}

// send posts act, signed by a, to the shared inbox.
func (w *inboxWorld) send(t *testing.T, a *fedtest.Account, act activity) app.InboxAnswer {
	t.Helper()
	return w.sendTo(t, "/inbox", a, act)
}

// sendTo posts act, signed by a, to the inbox at path.
func (w *inboxWorld) sendTo(t *testing.T, path string, a *fedtest.Account, act activity) app.InboxAnswer {
	t.Helper()
	b := body(t, act)
	return w.receive(t, inboxRequest(t, path, b, a), b)
}

// wantAnswer fails the test unless got is want.
func wantAnswer(t *testing.T, what string, got, want app.InboxAnswer) {
	t.Helper()
	if got != want {
		t.Errorf("%s: answered %#v, want %#v", what, got, want)
	}
}

// fetches returns how many GETs the fediverse received.
func (w *inboxWorld) fetches() int {
	n := 0
	for _, r := range w.verse.Requests() {
		if r.Method == http.MethodGet {
			n++
		}
	}
	return n
}

// followers returns how many follows the account at iri holds.
func (w *inboxWorld) followsOf(t *testing.T, iri string) int {
	t.Helper()
	return w.count(t, `SELECT count(*) FROM followers AS f JOIN remote_actors AS a ON a.id = f.actor_id WHERE a.iri = ?`, iri)
}

// reactionsOf returns how many likes and boosts the account at iri holds.
func (w *inboxWorld) reactionsOf(t *testing.T, iri string) int {
	t.Helper()
	return w.count(t, `SELECT count(*) FROM reactions AS r JOIN remote_actors AS a ON a.id = r.actor_id WHERE a.iri = ?`, iri)
}

// nothingStored fails the test unless no follow, like, boost or outbox
// row is stored and no job queued.
func (w *inboxWorld) nothingStored(t *testing.T, what string) {
	t.Helper()
	for _, table := range []string{"followers", "reactions", "outbox"} {
		if n := w.count(t, `SELECT count(*) FROM `+table); n != 0 {
			t.Errorf("%s: %d rows in %s, want none", what, n, table)
		}
	}
	w.queued.mu.Lock()
	defer w.queued.mu.Unlock()
	if len(w.queued.args) != 0 {
		t.Errorf("%s: %d jobs queued, want none", what, len(w.queued.args))
	}
}

// outboxOf returns the ID of the one outbox row of kind, with its follow
// and its follower, failing the test unless there is exactly one.
func (w *inboxWorld) outboxOf(t *testing.T, kind app.OutboxKind) (id, actor int64, follow, follower string) {
	t.Helper()
	if n := w.count(t, `SELECT count(*) FROM outbox WHERE kind = ?`, string(kind)); n != 1 {
		t.Fatalf("%d outbox rows of kind %s, want 1", n, kind)
	}
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT id, actor_id, follow_iri, follower_iri FROM outbox WHERE kind = ?`,
		string(kind)).Scan(&id, &actor, &follow, &follower); err != nil {
		t.Fatal(err)
	}
	return id, actor, follow, follower
}

// countsChangedAt returns the world's post's counts_changed_at.
func (w *inboxWorld) countsChangedAt(t *testing.T) int {
	t.Helper()
	return w.count(t, `SELECT counts_changed_at FROM posts WHERE id = ?`, w.postID)
}

// hide makes the blog of bw unlisted, so that it does not federate.
func (w *inboxWorld) hide(t *testing.T, bw blogWriter) {
	t.Helper()
	w.settle(t, bw, func(f *app.SettingsForm) { f.Visibility = "unlisted" })
}

// TestFollowIsAcceptedAndStored: a follow of a blog that federates is
// stored, and the follower's server gets an Accept naming the follow; a
// second account's Undo naming that follow by its ID leaves it.
func TestFollowIsAcceptedAndStored(t *testing.T) {
	t.Parallel()

	w := newInboxWorld(t, "social.example")
	alice := w.verse.Account("social.example", "alice")
	follow := w.act(alice, "Follow", w.blogActor())
	wantAnswer(t, "the follow", w.send(t, alice, follow), app.InboxAccepted{})
	if n := w.followsOf(t, alice.ID()); n != 1 {
		t.Fatalf("alice holds %d follows, want 1", n)
	}
	id, _, gotFollow, gotFollower := w.outboxOf(t, app.OutboxAccept)
	if gotFollow != follow["id"] || gotFollower != alice.ID() {
		t.Errorf("the accept names %q by %q, want alice's follow", gotFollow, gotFollower)
	}
	if err := w.try(t, w.fanOne(t, id), 1, 16); err != nil {
		t.Fatalf("deliver: %v", err)
	}
	got := w.posts(alice.SharedInbox())
	if len(got) != 1 || !got[0].Verified {
		t.Fatalf("alice's server got %d signed posts, want 1: %+v", len(got), got)
	}
	m := fedDoc(t, got[0].Body)
	if fedMember(m, "type") != "Accept" || fedMember(m, "object", "id") != follow["id"] {
		t.Errorf("alice's server got %s, want an Accept of her follow", got[0].Body)
	}

	bob := w.verse.Account("social.example", "bob")
	wantAnswer(t, "bob's undo of alice's follow", w.send(t, bob, w.act(bob, "Undo", follow["id"])), app.InboxAccepted{})
	if n := w.followsOf(t, alice.ID()); n != 1 {
		t.Errorf("after bob's undo of her follow, alice holds %d follows, want 1", n)
	}
	wantAnswer(t, "an undo of a follow no one holds", w.send(t, alice, w.act(alice, "Undo", w.id(alice))), app.InboxAccepted{})
	if n := w.followsOf(t, alice.ID()); n != 1 {
		t.Errorf("after an undo of a follow no one holds, alice holds %d follows, want 1", n)
	}
	wantAnswer(t, "alice's undo of her follow", w.send(t, alice, w.act(alice, "Undo", follow["id"])), app.InboxAccepted{})
	if n := w.followsOf(t, alice.ID()); n != 0 {
		t.Errorf("after her undo, alice holds %d follows, want none", n)
	}
}

// TestSuspendedRefusesFollow: a follow of a suspended blog is not stored
// and gets no Accept, as for a blog that does not exist.
func TestSuspendedRefusesFollow(t *testing.T) {
	t.Parallel()

	w := newInboxWorld(t, "social.example")
	alice := w.verse.Account("social.example", "alice")
	exec(t, w.s, `UPDATE blogs SET standing = 'suspended' WHERE id = ?`, int64(w.ann.blog.ID))
	wantAnswer(t, "the follow", w.send(t, alice, w.act(alice, "Follow", w.blogActor())), app.InboxAccepted{})
	w.nothingStored(t, "a follow of a suspended blog")
}

// TestHiddenBlogKeepsLeavingButNotJoining: for a blog that does not
// federate, an unfollow, a block and an undo of a like are carried out,
// and a follow and a like are not.
func TestHiddenBlogKeepsLeavingButNotJoining(t *testing.T) {
	t.Parallel()

	w := newInboxWorld(t, "social.example")
	alice := w.verse.Account("social.example", "alice")
	carol := w.verse.Account("social.example", "carol")
	bob := w.verse.Account("social.example", "bob")
	follow := w.act(alice, "Follow", w.blogActor())
	like := w.act(alice, "Like", w.object(t))
	for _, a := range []activity{follow, like, w.act(carol, "Follow", w.blogActor())} {
		signer := alice
		if a["actor"] == carol.ID() {
			signer = carol
		}
		wantAnswer(t, "before hiding", w.send(t, signer, a), app.InboxAccepted{})
	}
	if w.followsOf(t, alice.ID()) != 1 || w.followsOf(t, carol.ID()) != 1 || w.reactionsOf(t, alice.ID()) != 1 {
		t.Fatal("the follows and the like before hiding were not stored")
	}
	w.hide(t, w.ann)
	outbox := w.count(t, `SELECT count(*) FROM outbox`)

	wantAnswer(t, "bob's follow", w.send(t, bob, w.act(bob, "Follow", w.blogActor())), app.InboxAccepted{})
	wantAnswer(t, "bob's like", w.send(t, bob, w.act(bob, "Like", w.object(t))), app.InboxAccepted{})
	if w.followsOf(t, bob.ID()) != 0 || w.reactionsOf(t, bob.ID()) != 0 {
		t.Error("a hidden blog took bob's follow or like")
	}
	if n := w.count(t, `SELECT count(*) FROM outbox`); n != outbox {
		t.Errorf("a hidden blog queued %d activities, want none", n-outbox)
	}
	wantAnswer(t, "alice's undo of her like", w.send(t, alice, w.undo(alice, like)), app.InboxAccepted{})
	wantAnswer(t, "alice's undo of her follow", w.send(t, alice, w.undo(alice, follow)), app.InboxAccepted{})
	wantAnswer(t, "carol's block", w.send(t, carol, w.act(carol, "Block", w.blogActor())), app.InboxAccepted{})
	if w.reactionsOf(t, alice.ID()) != 0 || w.followsOf(t, alice.ID()) != 0 || w.followsOf(t, carol.ID()) != 0 {
		t.Error("a hidden blog kept a follow or a like its account left")
	}
}

// TestInboxAnswersAlikeForEveryBlog: the shared inbox and the inboxes of
// a public, a hidden and a missing blog answer the same, whichever blog
// the activity names, and only the public blog's follow is stored.
func TestInboxAnswersAlikeForEveryBlog(t *testing.T) {
	t.Parallel()

	w := newInboxWorld(t, "social.example")
	bea := w.blogOf(t, "bea", "blog")
	w.hide(t, bea)
	missing := newPublicID(t)
	alice := w.verse.Account("social.example", "alice")
	for _, path := range []string{
		"/inbox", "/users/" + w.ann.blog.PublicID.String() + "/inbox", "/users/" + bea.blog.PublicID.String() + "/inbox",
		"/users/" + missing.String() + "/inbox",
	} {
		for _, target := range []account.PublicID{w.ann.blog.PublicID, bea.blog.PublicID, missing} {
			got := w.sendTo(t, path, alice, w.act(alice, "Follow", w.addrs.Actor(target)))
			wantAnswer(t, "a follow posted to "+path, got, app.InboxAccepted{})
		}
	}
	if all, anns := w.count(t, `SELECT count(*) FROM followers`),
		w.count(t, `SELECT count(*) FROM followers WHERE blog_id = ?`, int64(w.ann.blog.ID)); all != 1 || anns != 1 {
		t.Errorf("%d followers stored, %d of them ann's, want ann's one alone", all, anns)
	}
	if n := w.count(t, `SELECT count(*) FROM outbox WHERE kind <> 'accept' OR actor_id NOT IN
		(SELECT id FROM local_actors WHERE blog_id = ?)`, int64(w.ann.blog.ID)); n != 0 {
		t.Errorf("%d activities queued that are not ann's Accepts, want none", n)
	}
}

// TestVanishedAccountIsAskedToSendAgain: an account deleted between its
// signature's check and its activity is asked to send again, and nothing
// is queued for it; the next try gets its Reject.
func TestVanishedAccountIsAskedToSendAgain(t *testing.T) {
	t.Parallel()

	w := newInboxWorld(t, "social.example")
	alice := w.verse.Account("social.example", "alice")
	follow := w.act(alice, "Follow", w.addrs.SiteActor())
	b := body(t, follow)
	got, err := w.inbox.Receive(t.Context(), inboxRequest(t, "/inbox", b, alice), b, func(string) (time.Duration, bool) {
		exec(t, w.s, `DELETE FROM remote_actors WHERE iri = ?`, alice.ID())
		return 0, true
	})
	if err != nil {
		t.Fatalf("Receive: %v", err)
	}
	if _, ok := got.(app.InboxUnavailable); !ok {
		t.Errorf("answered %#v, want InboxUnavailable", got)
	}
	w.nothingStored(t, "a follow by an account that vanished")

	wantAnswer(t, "the follow sent again", w.send(t, alice, follow), app.InboxAccepted{})
	id, _, _, _ := w.outboxOf(t, app.OutboxReject)
	if n := w.count(t, `SELECT count(*) FROM outbox_inboxes WHERE outbox_id = ?`, id); n != 1 {
		t.Errorf("the Reject reaches %d inboxes, want alice's", n)
	}
}

// TestInboxBoundsBeforeParsing: a body that is not JSON, or not of an
// ActivityPub type, or hostile, is refused or dropped before any key is
// fetched.
func TestInboxBoundsBeforeParsing(t *testing.T) {
	t.Parallel()

	deep := strings.Repeat("[", 10000) + strings.Repeat("]", 10000)
	many := `{"type":"Follow","to":[` + strings.TrimSuffix(strings.Repeat(`"https://a.example/x",`, 100000), ",") + `]}`
	cases := []struct {
		name        string
		body        string
		contentType string
		want        app.InboxAnswer
	}{
		{"not JSON", `this is not JSON`, "", app.InboxMalformed{}},
		{"an HTML body", `<p>hello</p>`, "text/html", app.InboxUnsupported{}},
		{"JSON as text/html", `{"type":"Follow"}`, "text/html", app.InboxUnsupported{}},
		{"10,000 levels of [", deep, "", app.InboxMalformed{}},
		{"100,000 array items", many, "", app.InboxMalformed{}},
		{
			"a duplicate key at depth", `{"type":"Undo","object":{"type":"Follow","id":"https://a.example/1","id":"https://a.example/2"}}`,
			"",
			app.InboxMalformed{},
		},
		{"a number past int64", `{"type":"Follow","n":123456789012345678901234567890}`, "", app.InboxAccepted{}},
		{"invalid UTF-8", "{\"type\":\"Follow\",\"x\":\"\xff\"}", "", app.InboxMalformed{}},
		{"type as an object", `{"type":{"a":1}}`, "", app.InboxMalformed{}},
		{"object as an array of 2", `{"id":"https://social.example/1","type":"Follow","actor":"https://social.example/users/alice",` +
			`"object":["https://a.example/1","https://a.example/2"]}`, "", app.InboxMalformed{}},
		{"an unknown type with an embedded Create", `{"id":"https://social.example/1","type":"Wrap",` +
			`"actor":"https://social.example/users/alice","object":{"type":"Create"}}`, "", app.InboxAccepted{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			w := newInboxWorld(t, "social.example")
			alice := w.verse.Account("social.example", "alice")
			b := []byte(tc.body)
			r := inboxRequest(t, "/inbox", b, alice)
			if tc.contentType != "" {
				r.Header.Set("Content-Type", tc.contentType)
			}
			got, err := w.inbox.Receive(t.Context(), r, b, nil)
			if err != nil {
				t.Fatalf("Receive: %v", err)
			}
			wantAnswer(t, tc.name, got, tc.want)
			if n := w.fetches(); n != 0 {
				t.Errorf("%d fetches, want none", n)
			}
			w.nothingStored(t, tc.name)
		})
	}
}

// signedForBlogWithoutDigest returns a POST of b to the shared inbox
// whose Digest the signature, by a, does not cover.
func signedForBlogWithoutDigest(t *testing.T, a *fedtest.Account, b []byte) *http.Request {
	t.Helper()
	r := inboxRequest(t, "/inbox", b, nil)
	date := time.Now().UTC().Format(http.TimeFormat)
	r.Header.Set("Date", date)
	r.Header.Set("Digest", httpsig.LegacyDigest(b))
	sum := sha256.Sum256([]byte("(request-target): post /inbox\nhost: blog.example\ndate: " + date))
	k := a.Key()
	sig, err := rsa.SignPKCS1v15(nil, k.Private, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Signature", `keyId="`+k.ID+`",algorithm="rsa-sha256",headers="(request-target) host date",signature="`+
		base64.StdEncoding.EncodeToString(sig)+`"`)
	return r
}

// TestInboxChangesNothingOnForgery: each forged, replayed or misattributed
// activity is answered with its status, and nothing is stored or queued;
// an account that another account's activity names keeps its follow.
func TestInboxChangesNothingOnForgery(t *testing.T) {
	t.Parallel()

	type forged struct {
		r *http.Request
		b []byte
	}
	signedBy := func(t *testing.T, signer *fedtest.Account, act activity) forged {
		t.Helper()
		b := body(t, act)
		return forged{inboxRequest(t, "/inbox", b, signer), b}
	}
	cases := []struct {
		name  string
		forge func(t *testing.T, w *inboxWorld, alice, mallory *fedtest.Account) forged
		want  app.InboxAnswer
		// noFetch says that nothing may be fetched.
		noFetch bool
	}{
		{
			name: "a signature by another account, naming alice's key",
			forge: func(t *testing.T, w *inboxWorld, alice, mallory *fedtest.Account) forged {
				b := body(t, w.act(alice, "Follow", w.blogActor()))
				r := inboxRequest(t, "/inbox", b, nil)
				signAs(t, r, b, httpsig.Key{ID: alice.KeyID(), Private: mallory.Key().Private}, httpsig.Cavage, time.Now())
				return forged{r, b}
			},
			want: app.InboxUnauthorized{},
		},
		{
			name: "a key its owner does not list back",
			forge: func(t *testing.T, w *inboxWorld, alice, _ *fedtest.Account) forged {
				alice.NoKeyBackLink()
				return signedBy(t, alice, w.act(alice, "Follow", w.blogActor()))
			},
			want: app.InboxUnauthorized{},
		},
		{
			name: "another body than the one signed",
			forge: func(t *testing.T, w *inboxWorld, alice, _ *fedtest.Account) forged {
				f := signedBy(t, alice, w.act(alice, "Follow", w.blogActor()))
				return forged{f.r, body(t, w.act(alice, "Follow", w.blogActor()))}
			},
			want: app.InboxUnauthorized{},
		},
		{
			name: "a Digest the signature does not cover",
			forge: func(t *testing.T, w *inboxWorld, alice, _ *fedtest.Account) forged {
				b := body(t, w.act(alice, "Follow", w.blogActor()))
				return forged{signedForBlogWithoutDigest(t, alice, b), b}
			},
			want: app.InboxUnauthorized{},
		},
		{
			name: "a date 2 hours old",
			forge: func(t *testing.T, w *inboxWorld, alice, _ *fedtest.Account) forged {
				b := body(t, w.act(alice, "Follow", w.blogActor()))
				r := inboxRequest(t, "/inbox", b, nil)
				signAs(t, r, b, alice.Key(), httpsig.Cavage, time.Now().Add(-2*time.Hour))
				return forged{r, b}
			},
			want: app.InboxUnauthorized{},
		},
		{
			name: "no signature",
			forge: func(t *testing.T, w *inboxWorld, alice, _ *fedtest.Account) forged {
				b := body(t, w.act(alice, "Follow", w.blogActor()))
				return forged{inboxRequest(t, "/inbox", b, nil), b}
			},
			want: app.InboxUnauthorized{}, noFetch: true,
		},
		{
			name: "a blocked key's server",
			forge: func(t *testing.T, w *inboxWorld, alice, _ *fedtest.Account) forged {
				if _, err := w.sender.Block(t.Context(), app.ByOperator{}, domain(t, "social.example")); err != nil {
					t.Fatal(err)
				}
				return signedBy(t, alice, w.act(alice, "Follow", w.blogActor()))
			},
			want: app.InboxForbidden{}, noFetch: true,
		},
		{
			name: "a key's server allowed and the actor's server blocked",
			forge: func(t *testing.T, w *inboxWorld, alice, _ *fedtest.Account) forged {
				if _, err := w.sender.Block(t.Context(), app.ByOperator{}, domain(t, "blocked.example")); err != nil {
					t.Fatal(err)
				}
				other := w.verse.Account("blocked.example", "eve")
				return signedBy(t, alice, w.act(other, "Follow", w.blogActor()))
			},
			want: app.InboxForbidden{}, noFetch: true,
		},
		{
			name: "an actor that is not the key's owner",
			forge: func(t *testing.T, w *inboxWorld, alice, mallory *fedtest.Account) forged {
				return signedBy(t, mallory, w.act(alice, "Follow", w.blogActor()))
			},
			want: app.InboxUnauthorized{},
		},
		{
			name: "an id on another origin",
			forge: func(t *testing.T, w *inboxWorld, alice, _ *fedtest.Account) forged {
				act := w.act(alice, "Follow", w.blogActor())
				act["id"] = "https://other.example/activities/1"
				return signedBy(t, alice, act)
			},
			want: app.InboxAccepted{}, noFetch: true,
		},
		{
			name: "a delete of another account",
			forge: func(t *testing.T, w *inboxWorld, alice, _ *fedtest.Account) forged {
				return signedBy(t, alice, w.act(alice, "Delete", "https://social.example/users/bob"))
			},
			want: app.InboxAccepted{}, noFetch: true,
		},
		{
			name: "an update of a post of this site",
			forge: func(t *testing.T, w *inboxWorld, alice, _ *fedtest.Account) forged {
				return signedBy(t, alice, w.act(alice, "Update", map[string]any{"id": w.object(t), "type": "Note"}))
			},
			want: app.InboxAccepted{}, noFetch: true,
		},
		{
			name: "a like of a post in a hidden blog",
			forge: func(t *testing.T, w *inboxWorld, alice, _ *fedtest.Account) forged {
				w.hide(t, w.ann)
				return signedBy(t, alice, w.act(alice, "Like", w.object(t)))
			},
			want: app.InboxAccepted{},
		},
		{
			name: "a duplicate id",
			forge: func(t *testing.T, w *inboxWorld, alice, _ *fedtest.Account) forged {
				b := []byte(`{"id":"` + w.id(alice) + `","id":"` + w.id(alice) + `","type":"Follow","actor":"` + alice.ID() +
					`","object":"` + w.blogActor() + `"}`)
				return forged{inboxRequest(t, "/inbox", b, alice), b}
			},
			want: app.InboxMalformed{}, noFetch: true,
		},
		{
			name: "a signed follow while federation is off",
			forge: func(t *testing.T, w *inboxWorld, alice, _ *fedtest.Account) forged {
				turnInboxOff(t, w)
				return signedBy(t, alice, w.act(alice, "Follow", w.blogActor()))
			},
			want: app.InboxMissing{}, noFetch: true,
		},
		{
			name: "a body that is not JSON while federation is off",
			forge: func(t *testing.T, w *inboxWorld, alice, _ *fedtest.Account) forged {
				turnInboxOff(t, w)
				b := []byte("this is not JSON")
				return forged{inboxRequest(t, "/inbox", b, alice), b}
			},
			want: app.InboxMissing{}, noFetch: true,
		},
		{
			name: "an HTML body while federation is off",
			forge: func(t *testing.T, w *inboxWorld, alice, _ *fedtest.Account) forged {
				turnInboxOff(t, w)
				f := signedBy(t, alice, w.act(alice, "Follow", w.blogActor()))
				f.r.Header.Set("Content-Type", "text/html")
				return f
			},
			want: app.InboxMissing{}, noFetch: true,
		},
		{
			name: "a failed signature while federation is off",
			forge: func(t *testing.T, w *inboxWorld, alice, mallory *fedtest.Account) forged {
				turnInboxOff(t, w)
				return signedBy(t, mallory, w.act(alice, "Follow", w.blogActor()))
			},
			want: app.InboxMissing{}, noFetch: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			w := newInboxWorld(t, "social.example", "blocked.example")
			alice := w.verse.Account("social.example", "alice")
			mallory := w.verse.Account("social.example", "mallory")
			bob := w.verse.Account("social.example", "bob")
			bobRow := w.remote(t, bob, sharedInbox)
			f := tc.forge(t, w, alice, mallory)
			wantAnswer(t, tc.name, w.receive(t, f.r, f.b), tc.want)
			if tc.noFetch && w.fetches() != 0 {
				t.Errorf("%d fetches, want none", w.fetches())
			}
			if n := w.count(t, `SELECT count(*) FROM remote_actors WHERE id = ?`, bobRow); n != 1 {
				t.Error("bob's account is gone")
			}
			w.nothingStored(t, tc.name)
		})
	}
}

// turnInboxOff turns federation off for w's site.
func turnInboxOff(t *testing.T, w *inboxWorld) {
	t.Helper()
	if _, err := w.sender.Change(t.Context(), func(s *federation.Settings) error {
		s.Federation = site.Off
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// TestUnknownAccountsDeleteIsDropped: an account the site never held
// deleting itself is dropped, and nothing is fetched.
func TestUnknownAccountsDeleteIsDropped(t *testing.T) {
	t.Parallel()

	w := newInboxWorld(t, "social.example")
	dave := w.verse.Account("social.example", "dave")
	wantAnswer(t, "dave's delete", w.send(t, dave, w.act(dave, "Delete", dave.ID())), app.InboxAccepted{})
	wantAnswer(t, "dave's update", w.send(t, dave, w.act(dave, "Update", map[string]any{
		"id": dave.ID(), "type": "Person", "inbox": dave.Inbox(), "preferredUsername": "dave",
	})), app.InboxAccepted{})
	if n := w.fetches(); n != 0 {
		t.Errorf("%d fetches, want none", n)
	}
	if n := w.count(t, `SELECT count(*) FROM remote_actors`); n != 0 {
		t.Errorf("%d accounts stored, want none", n)
	}
}

// TestGoneKeyCarriesOutTheDelete: when an account's key answers 410, its
// Delete of itself removes it with its follows and likes, and anything
// else it sends is dropped; another account keeps its follow.
func TestGoneKeyCarriesOutTheDelete(t *testing.T) {
	t.Parallel()

	for _, shape := range []string{"mastodon", "gotosocial"} {
		t.Run(shape, func(t *testing.T) {
			t.Parallel()

			w := newInboxWorld(t, "social.example")
			alice := w.verse.Account("social.example", "alice")
			if shape == "gotosocial" {
				alice.GoToSocialKey()
			}
			bob := w.follower(t, "social.example", "bob", sharedInbox)
			wantAnswer(t, "alice's follow", w.send(t, alice, w.act(alice, "Follow", w.blogActor())), app.InboxAccepted{})
			wantAnswer(t, "alice's like", w.send(t, alice, w.act(alice, "Like", w.object(t))), app.InboxAccepted{})
			exec(t, w.s, `UPDATE remote_actors SET refetch = 1 WHERE iri = ?`, alice.ID())
			exec(t, w.s, `UPDATE posts SET counts_changed_at = 0 WHERE id = ?`, w.postID)
			alice.KeyGone()

			wantAnswer(t, "alice's boost once gone", w.send(t, alice, w.act(alice, "Announce", w.object(t))), app.InboxAccepted{})
			wantAnswer(t, "alice's delete of bob once gone", w.send(t, alice, w.act(alice, "Delete", bob.ID())), app.InboxAccepted{})
			if w.reactionsOf(t, alice.ID()) != 1 || w.followsOf(t, alice.ID()) != 1 || w.followsOf(t, bob.ID()) != 1 {
				t.Fatal("an activity from a gone key, not its own delete, changed something")
			}
			wantAnswer(t, "alice's delete of herself", w.send(t, alice, w.act(alice, "Delete", alice.ID())), app.InboxAccepted{})
			if n := w.count(t, `SELECT count(*) FROM remote_actors WHERE iri = ?`, alice.ID()); n != 0 {
				t.Error("alice's account is still held")
			}
			if w.reactionsOf(t, alice.ID()) != 0 || w.followsOf(t, alice.ID()) != 0 {
				t.Error("alice's follows or likes are still held")
			}
			if w.followsOf(t, bob.ID()) != 1 {
				t.Error("bob's follow went with alice")
			}
			if w.countsChangedAt(t) == 0 {
				t.Error("the post's counts_changed_at did not move when alice's like went")
			}
		})
	}
}

// TestLikeAndUndoChangeTheCount: a like is counted once for its account,
// and an undo takes it away, by the like's ID, and by the account and the
// object when the undone like has no ID; each change moves the post's
// counts_changed_at; another account's undo takes nothing.
func TestLikeAndUndoChangeTheCount(t *testing.T) {
	t.Parallel()

	w := newInboxWorld(t, "social.example")
	alice := w.verse.Account("social.example", "alice")
	bob := w.verse.Account("social.example", "bob")
	step := func(what string, a *fedtest.Account, act activity, want int, moves bool) {
		t.Helper()
		exec(t, w.s, `UPDATE posts SET counts_changed_at = 0 WHERE id = ?`, w.postID)
		wantAnswer(t, what, w.send(t, a, act), app.InboxAccepted{})
		if n := w.reactionsOf(t, alice.ID()); n != want {
			t.Errorf("after %s, alice holds %d likes, want %d", what, n, want)
		}
		if moved := w.countsChangedAt(t) != 0; moved != moves {
			t.Errorf("after %s, counts_changed_at moved %t, want %t", what, moved, moves)
		}
	}
	like := w.act(alice, "Like", w.object(t))
	step("a like", alice, like, 1, true)
	step("the same like again", alice, like, 1, false)
	step("a second like of the same object", alice, w.act(alice, "Like", w.object(t)), 1, false)
	bobUndo := w.act(bob, "Undo", map[string]any{"id": like["id"], "type": "Like", "actor": bob.ID(), "object": w.object(t)})
	step("bob's undo of alice's like", bob, bobUndo, 1, false)
	step("an undo by the like's ID", alice, w.undo(alice, like), 0, true)
	step("a like again", alice, w.act(alice, "Like", w.object(t)), 1, true)
	step("an undo with no ID", alice, w.act(alice, "Undo", map[string]any{"type": "Like", "actor": alice.ID(), "object": w.object(t)}),
		0, true)
	// An undo may name what it undoes by its ID alone, with nothing
	// embedded: a like's or a boost's, as a follow's.
	like = w.act(alice, "Like", w.object(t))
	step("a like once more", alice, like, 1, true)
	step("bob's undo of alice's like by its ID alone", bob, w.act(bob, "Undo", like["id"]), 1, false)
	step("an undo naming the like by its ID alone", alice, w.act(alice, "Undo", like["id"]), 0, true)
	boost := w.act(alice, "Announce", w.object(t))
	step("a boost", alice, boost, 1, true)
	step("an undo naming the boost by its ID alone", alice, w.act(alice, "Undo", boost["id"]), 0, true)
	if n := w.count(t, `SELECT count(*) FROM reactions`); n != 0 {
		t.Errorf("%d likes and boosts held, want none", n)
	}
}

// fill stores n accounts on filler.example and gives each the row that
// insert makes of it, $1 being the account's row. The accounts' IRIs, key
// IDs and handles count up, zero-padded, so that each index on them grows
// at its end as the rows go in, and both statements run through
// storetest.Bulk.
func fill(t *testing.T, w *inboxWorld, n int, insert string) {
	t.Helper()
	key, ok := federation.HostKey("filler.example")
	if !ok {
		t.Fatal("no host key")
	}
	storetest.Bulk(t, w.s, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
		INSERT INTO remote_actors (iri, host, host_key, handle, inbox, key_id, public_key, fetched_at, used_at)
		SELECT 'https://filler.example/users/u' || format('%06d', i), 'filler.example', ?, 'u' || format('%06d', i) || '@filler.example',
			'https://filler.example/users/u' || format('%06d', i) || '/inbox', 'https://filler.example/users/u' || format('%06d', i) || '#main-key', '', 1, 1 FROM n`,
		n, key)
	storetest.Bulk(t, w.s, insert)
}

// TestFollowerCapRejects: a blog with 50,000 followers answers a new
// follow with a Reject and does not store it; a follower that follows
// again is accepted again.
func TestFollowerCapRejects(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()

	w := newInboxWorld(t, "social.example")
	alice := w.verse.Account("social.example", "alice")
	bob := w.verse.Account("social.example", "bob")
	wantAnswer(t, "alice's follow", w.send(t, alice, w.act(alice, "Follow", w.blogActor())), app.InboxAccepted{})
	exec(t, w.s, `DELETE FROM outbox`)
	fill(t, w, federation.MaxFollowers-1, `INSERT INTO followers (public_id, blog_id, actor_id, follow_iri, created_at)
		SELECT 'filler' || id, `+strconv.FormatInt(int64(w.ann.blog.ID), 10)+`, id, iri || '#follow', 1
		FROM remote_actors WHERE host = 'filler.example'`)
	if n := w.count(t, `SELECT count(*) FROM followers`); n != federation.MaxFollowers {
		t.Fatalf("%d followers, want %d", n, federation.MaxFollowers)
	}

	follow := w.act(bob, "Follow", w.blogActor())
	wantAnswer(t, "bob's follow", w.send(t, bob, follow), app.InboxAccepted{})
	if w.followsOf(t, bob.ID()) != 0 {
		t.Error("a blog with 50,000 followers took a new one")
	}
	_, _, gotFollow, gotFollower := w.outboxOf(t, app.OutboxReject)
	if gotFollow != follow["id"] || gotFollower != bob.ID() {
		t.Errorf("the reject names %q by %q, want bob's follow", gotFollow, gotFollower)
	}

	again := w.act(alice, "Follow", w.blogActor())
	wantAnswer(t, "alice's second follow", w.send(t, alice, again), app.InboxAccepted{})
	_, _, gotFollow, _ = w.outboxOf(t, app.OutboxAccept)
	if gotFollow != again["id"] {
		t.Errorf("the accept names %q, want alice's second follow", gotFollow)
	}
	if n := w.count(t, `SELECT count(*) FROM followers`); n != federation.MaxFollowers {
		t.Errorf("%d followers, want %d", n, federation.MaxFollowers)
	}
}

// TestReactionCapDropsTheRest: an object with 100,000 likes takes no
// more, though the like is accepted; its boosts are counted apart.
func TestReactionCapDropsTheRest(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()

	w := newInboxWorld(t, "social.example")
	alice := w.verse.Account("social.example", "alice")
	fill(t, w, federation.MaxReactions, `INSERT INTO reactions (post_id, number, kind, actor_id, activity_iri, created_at)
		SELECT `+strconv.FormatInt(w.postID, 10)+`, 1, 'like', id, iri || '#like', 1
		FROM remote_actors WHERE host = 'filler.example'`)
	wantAnswer(t, "the 100,001st like", w.send(t, alice, w.act(alice, "Like", w.object(t))), app.InboxAccepted{})
	if n := w.count(t, `SELECT count(*) FROM reactions WHERE kind = 'like'`); n != federation.MaxReactions {
		t.Errorf("%d likes, want %d", n, federation.MaxReactions)
	}
	wantAnswer(t, "a boost", w.send(t, alice, w.act(alice, "Announce", w.object(t))), app.InboxAccepted{})
	if n := w.count(t, `SELECT count(*) FROM reactions WHERE kind = 'boost'`); n != 1 {
		t.Errorf("%d boosts, want 1", n)
	}
}

// TestReportLogNamesNoComment: a report naming a blog is logged with the
// reporting server's host and the blog's public ID, and nothing else of
// it, the comment and the account included; nothing is sent back.
func TestReportLogNamesNoComment(t *testing.T) {
	t.Parallel()

	w := newInboxWorld(t, "social.example")
	alice := w.verse.Account("social.example", "alice")
	const comment = "a comment only the operator may read elsewhere"
	report := w.act(alice, "Flag", []any{w.blogActor(), w.object(t)})
	report["content"] = comment
	wantAnswer(t, "the report", w.send(t, alice, report), app.InboxAccepted{})
	var found bool
	for line := range strings.Lines(w.logs.String()) {
		if strings.Contains(line, comment) || strings.Contains(line, alice.ID()) || strings.Contains(line, "alice") {
			t.Errorf("a log line names the report's comment or account: %s", line)
		}
		m := fedDoc(t, []byte(line))
		if fedMember(m, "msg") == "a server reported one or more blogs" {
			found = true
			blogs, ok := m["blogs"].([]any)
			if !ok || fedMember(m, "host") != "social.example" || !slices.Equal(blogs, []any{w.ann.blog.PublicID.String()}) {
				t.Errorf("the report's record is %s, want the host and ann's blog", line)
			}
		}
	}
	if !found {
		t.Errorf("no record of the report in the log:\n%s", w.logs.String())
	}
	if n := w.count(t, `SELECT count(*) FROM outbox`); n != 0 {
		t.Errorf("the report queued %d activities, want none", n)
	}
}

// TestQuoteRequestIsRejected: a request to quote a post is answered with
// a Reject from the post's blog, naming the request.
func TestQuoteRequestIsRejected(t *testing.T) {
	t.Parallel()

	w := newInboxWorld(t, "social.example")
	alice := w.verse.Account("social.example", "alice")
	quote := w.act(alice, "QuoteRequest", w.object(t))
	wantAnswer(t, "the quote request", w.send(t, alice, quote), app.InboxAccepted{})
	if n := w.count(t, `SELECT count(*) FROM outbox`); n != 1 {
		t.Fatalf("%d outbox rows, want the one reject", n)
	}
	ctx := t.Context()
	row := must[storedb.Outbox](t)(w.s.Queries().OutboxByID(ctx, int64(w.count(t, `SELECT id FROM outbox`))))
	if row.ActorID != w.actor {
		t.Errorf("the reject is from actor %d, want ann's blog's, %d", row.ActorID, w.actor)
	}
	// The Reject embeds the request itself, so that no server reads it as
	// the Reject of a follow.
	b := fedDoc(t, must[[]byte](t)(w.docs.Body(ctx, row, time.Now())))
	if fedMember(b, "type") != "Reject" || fedMember(b, "actor") != w.blogActor() ||
		fedMember(b, "object", "type") != "QuoteRequest" || fedMember(b, "object", "id") != quote["id"] ||
		fedMember(b, "object", "actor") != alice.ID() || fedMember(b, "object", "object") != w.object(t) {
		t.Errorf("the reject = %v, want ann's blog's Reject embedding alice's QuoteRequest of the post", b)
	}
	if to := fedList(b, "to"); len(to) != 1 || to[0] != alice.ID() {
		t.Errorf("the reject is addressed to %v, want alice alone", to)
	}
}

// TestSiteActorRefusesFollows: a follow of the site's own actor is
// answered with a Reject from it, and not stored.
func TestSiteActorRefusesFollows(t *testing.T) {
	t.Parallel()

	w := newInboxWorld(t, "social.example")
	alice := w.verse.Account("social.example", "alice")
	follow := w.act(alice, "Follow", w.addrs.SiteActor())
	wantAnswer(t, "the follow", w.send(t, alice, follow), app.InboxAccepted{})
	_, actor, gotFollow, gotBy := w.outboxOf(t, app.OutboxReject)
	site := w.count(t, `SELECT id FROM local_actors WHERE public_id = 'site'`)
	if actor != int64(site) || gotFollow != follow["id"] || gotBy != alice.ID() {
		t.Errorf("the reject is from actor %d of %q by %q, want the site's of alice's follow", actor, gotFollow, gotBy)
	}
	if n := w.count(t, `SELECT count(*) FROM followers`); n != 0 {
		t.Errorf("%d followers, want none", n)
	}
}
