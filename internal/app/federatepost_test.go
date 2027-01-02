// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"database/sql"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/federation"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// sendWorld is a federating site with ann's public blog, whose changes
// queue what they send through the world's jobs, which record them.
type sendWorld struct {
	*fedDocsWorld
	ann blogWriter
}

// newSendWorld returns a sendWorld, its blog made before federation is
// turned on, so that nothing is queued yet.
func newSendWorld(t *testing.T) *sendWorld {
	t.Helper()
	w := &sendWorld{fedDocsWorld: newFedDocsWorld(t)}
	w.ann = w.blogOf(t, "ann", "blog")
	w.on(t)
	return w
}

// queuedRow is what the outbox holds of an activity.
type queuedRow struct {
	id, actor  int64
	kind       string
	post, num  sql.NullInt64
	object     sql.NullString
	created    int64
	recipients int
}

// outbox returns the activities waiting in the outbox, in order, each
// with how many inboxes it is to reach.
func (w *fedDocsWorld) outbox(t *testing.T) []queuedRow {
	t.Helper()
	rows, err := w.s.DB().QueryContext(t.Context(), `SELECT o.id, o.actor_id, o.kind, o.post_id, o.number, o.object_iri,
		o.created_at, (SELECT count(*) FROM outbox_inboxes AS i WHERE i.outbox_id = o.id) FROM outbox AS o ORDER BY o.id`)
	if err != nil {
		t.Fatal(err)
	}
	var out []queuedRow
	for rows.Next() {
		var r queuedRow
		if err := rows.Scan(&r.id, &r.actor, &r.kind, &r.post, &r.num, &r.object, &r.created, &r.recipients); err != nil {
			t.Fatal(errors.Join(err, rows.Close()))
		}
		out = append(out, r)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		t.Fatal(err)
	}
	return out
}

// kinds returns the kinds of rows, in order.
func outboxKinds(rows []queuedRow) []string {
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.kind)
	}
	return out
}

// postIDOf returns the row ID of the post id.
func (w *fedDocsWorld) postIDOf(t *testing.T, id account.PublicID) int64 {
	t.Helper()
	var n int64
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT id FROM posts WHERE public_id = ?`, id.String()).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// objectOf returns the object number of the post id and when it went
// public.
func (w *fedDocsWorld) objectOf(t *testing.T, id account.PublicID) (int64, sql.NullInt64) {
	t.Helper()
	var n int64
	var at sql.NullInt64
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT object_number, object_published_at FROM posts WHERE public_id = ?`,
		id.String()).Scan(&n, &at); err != nil {
		t.Fatal(err)
	}
	return n, at
}

// followedBy stores the account user on host, with its own inbox, as a
// follower of the blog b, and returns the account's row and its inbox.
func (w *fedDocsWorld) followedBy(t *testing.T, b blog.ID, host, user string) (int64, string) {
	t.Helper()
	actor := w.remoteAccount(t, host, user)
	if _, err := w.s.Queries().UpsertFollower(t.Context(), storedb.UpsertFollowerParams{
		PublicID: newPublicID(t).String(), BlogID: int64(b), ActorID: actor,
		FollowIri: "https://" + host + "/follows/" + newPublicID(t).String(), CreatedAt: 1,
	}); err != nil {
		t.Fatal(err)
	}
	return actor, "https://" + host + "/users/" + user + "/inbox"
}

// remoteAccount stores the account user on host, with its own inbox, and
// returns its row.
func (w *fedDocsWorld) remoteAccount(t *testing.T, host, user string) int64 {
	t.Helper()
	key, ok := federation.HostKey(host)
	if !ok {
		t.Fatalf("no host key for %q", host)
	}
	iri := "https://" + host + "/users/" + user
	return must[int64](t)(w.s.Queries().UpsertRemoteActor(t.Context(), storedb.UpsertRemoteActorParams{
		Iri: iri, Host: host, HostKey: key, Handle: user + "@" + host, Inbox: iri + "/inbox", KeyID: iri + "#main-key",
		PublicKey: "unused", FetchedAt: 1,
	}))
}

// federated counts the fan-outs queued through j.
func federated(j *queuedJobs) int {
	j.mu.Lock()
	defer j.mu.Unlock()
	n := 0
	for _, a := range j.args {
		if _, ok := a.(app.FederateArgs); ok {
			n++
		}
	}
	return n
}

// objectIRI is the address of the post p of the blog b, numbered 1.
func objectIRI(b, p account.PublicID) string {
	return httpsBase + "/users/" + b.String() + "/posts/" + p.String() + "/1"
}

// TestPublishSendsCreate: a post published now, and one published by its
// schedule, each start their object at number 1, at the time they went
// public, and queue its Create, with its fan-out, from their blog; the
// Create's body is built, a tag that is not ASCII among its addresses.
func TestPublishSendsCreate(t *testing.T) {
	t.Parallel()
	w := newSendWorld(t)
	id := w.create(t, w.ann, titled("Café", "A #café and a #東京 tour."), app.HowPublish)
	rows := w.outbox(t)
	if len(rows) != 1 || rows[0].kind != "create" || rows[0].post.Int64 != w.postIDOf(t, id) || rows[0].num.Int64 != 1 {
		t.Fatalf("the outbox holds %+v, want the post's Create of object 1", rows)
	}
	if n, at := w.objectOf(t, id); n != 1 || at.Int64 != w.now().UnixMilli() {
		t.Errorf("the object is %d, public at %v, want 1 at %d", n, at, w.now().UnixMilli())
	}
	if n := federated(w.postJobs); n != 1 {
		t.Errorf("%d fan-outs queued, want 1", n)
	}
	row := must[storedb.Outbox](t)(w.s.Queries().OutboxByID(t.Context(), rows[0].id))
	body := must[[]byte](t)(w.docs.Body(t.Context(), row, w.now()))
	if doc := fedDoc(t, body); fedMember(doc, "type") != "Create" ||
		fedMember(doc, "id") != objectIRI(w.ann.blog.PublicID, id)+"#create" {
		t.Errorf("the body is %s, want the object's Create", body)
	}

	// By its schedule: nothing until the publish job publishes it.
	later := text("Later.")
	later.Date = formDate(w.now().Add(time.Hour).UTC().Format("2006-01-02T15:04"))
	sched := w.create(t, w.ann, later, app.HowPublish)
	if n := len(w.outbox(t)); n != 1 {
		t.Fatalf("a scheduled post queued %d activities, want none yet", n-1)
	}
	w.clock.set(w.now().Add(2 * time.Hour))
	jobs := &queuedJobs{}
	pw := must[*app.PublishWorker](t)(app.NewPublishWorker(app.PublishDeps{
		Store: w.s, Renderer: w.renderer, Jobs: jobs, Base: baseURL(t, httpsBase), Clock: w.now, Log: slog.New(slog.DiscardHandler),
	}))
	if err := pw.Work(t.Context(), &river.Job[app.PublishArgs]{Args: app.PublishArgs{Post: post.ID(w.postIDOf(t, sched))}}); err != nil {
		t.Fatalf("publish: %v", err)
	}
	rows = w.outbox(t)
	if len(rows) != 2 || rows[1].kind != "create" || rows[1].post.Int64 != w.postIDOf(t, sched) || rows[1].num.Int64 != 1 {
		t.Fatalf("the outbox holds %+v, want the scheduled post's Create of object 1 too", rows)
	}
	if n, at := w.objectOf(t, sched); n != 1 || at.Int64 != w.now().UnixMilli() {
		t.Errorf("the scheduled object is %d, public at %v, want 1 at %d", n, at, w.now().UnixMilli())
	}
	if n := federated(jobs); n != 1 {
		t.Errorf("the publish job queued %d fan-outs, want 1", n)
	}
}

// TestUpdateSendsUpdate: a new public revision and a new slug of a
// published post each queue its Update, made at the save; a save of its
// working copy alone queues nothing.
func TestUpdateSendsUpdate(t *testing.T) {
	t.Parallel()
	w := newSendWorld(t)
	id := w.create(t, w.ann, titled("Hello", "Hello."), app.HowPublish)
	w.saved(t, w.ann, id, 1, titled("Hello", "Hello again."), app.HowPublish)
	moved := titled("Hello", "Hello again.")
	moved.Slug = "greetings"
	w.saved(t, w.ann, id, 2, moved, app.HowPublish)
	draft := titled("Hello", "Not yet.")
	draft.Slug = "greetings"
	w.saved(t, w.ann, id, 3, draft, app.HowSave)
	rows := w.outbox(t)
	if got := strings.Join(outboxKinds(rows), " "); got != "create update update" {
		t.Fatalf("the outbox holds %s, want a create and two updates", got)
	}
	for _, r := range rows[1:] {
		if r.post.Int64 != w.postIDOf(t, id) || r.num.Int64 != 1 || r.created != w.now().UnixMilli() {
			t.Errorf("an update is %+v, want object 1 of the post, made now", r)
		}
	}
}

// TestUnpublishSendsDelete: a published post returned to a draft queues
// the Delete of its object, by its address and no post, to its
// followers, and its Create that waits goes.
func TestUnpublishSendsDelete(t *testing.T) {
	t.Parallel()
	w := newSendWorld(t)
	w.followedBy(t, w.ann.blog.ID, "remote.example", "bob")
	id := w.create(t, w.ann, titled("Hello", "Hello."), app.HowPublish)
	w.saved(t, w.ann, id, 1, titled("Hello", "Hello."), app.HowUnpublish)
	rows := w.outbox(t)
	if len(rows) != 1 || rows[0].kind != "delete" || rows[0].post.Valid || rows[0].num.Int64 != 1 ||
		rows[0].object.String != objectIRI(w.ann.blog.PublicID, id) || rows[0].recipients != 1 {
		t.Fatalf("the outbox holds %+v, want the Delete of object 1 alone, to the follower", rows)
	}
}

// TestRepublishIsANewObject: a post published again after a draft is
// object 2, sent as a new Create, and the likes of object 1 are gone.
func TestRepublishIsANewObject(t *testing.T) {
	t.Parallel()
	w := newSendWorld(t)
	id := w.create(t, w.ann, titled("Hello", "Hello."), app.HowPublish)
	liker := w.remoteAccount(t, "remote.example", "liker")
	exec(t, w.s, `INSERT INTO reactions (post_id, number, kind, actor_id, activity_iri, created_at) VALUES (?, 1, 'like', ?, ?, 1)`,
		w.postIDOf(t, id), liker, "https://remote.example/likes/1")
	w.saved(t, w.ann, id, 1, titled("Hello", "Hello."), app.HowUnpublish)
	w.saved(t, w.ann, id, 2, titled("Hello", "Hello."), app.HowPublish)
	if n, _ := w.objectOf(t, id); n != 2 {
		t.Errorf("the object is %d, want 2", n)
	}
	rows := w.outbox(t)
	if got := strings.Join(outboxKinds(rows), " "); got != "delete create" || rows[1].num.Int64 != 2 {
		t.Fatalf("the outbox holds %+v, want object 1's Delete and object 2's Create", rows)
	}
	if n := w.count(t, `SELECT count(*) FROM reactions`); n != 0 {
		t.Errorf("%d likes left, want object 1's gone", n)
	}
}

// TestMoveIsDeleteAndCreate: a published post moved to its writer's
// other blog is the Delete of its object from the first blog, and the
// Create of a new object from the second; the Create that waited goes.
func TestMoveIsDeleteAndCreate(t *testing.T) {
	t.Parallel()
	w := newSendWorld(t)
	other := w.secondBlog(t, w.ann, "anntwo", "UTC")
	id := w.create(t, w.ann, titled("Hello", "Hello."), app.HowPublish)
	to := titled("Hello", "Hello.")
	to.Blog = other.PublicID
	w.saved(t, w.ann, id, 1, to, app.HowPublish)
	rows := w.outbox(t)
	if got := strings.Join(outboxKinds(rows), " "); got != "delete create" {
		t.Fatalf("the outbox holds %s, want a delete and a create", got)
	}
	from := must[app.ActorPublicKey](t)(w.fed.BlogPublicKey(t.Context(), w.ann.blog.ID))
	into := must[app.ActorPublicKey](t)(w.fed.BlogPublicKey(t.Context(), other.ID))
	if rows[0].actor != from.ID || rows[0].object.String != objectIRI(w.ann.blog.PublicID, id) {
		t.Errorf("the delete is %+v, want object 1 from the first blog", rows[0])
	}
	if rows[1].actor != into.ID || rows[1].num.Int64 != 2 {
		t.Errorf("the create is %+v, want object 2 from the second blog", rows[1])
	}
}

// TestNothingIsSentForAHiddenBlog: in a blog that is unlisted, while
// federation is off and on a members-only site, publishing, updating,
// unpublishing and deleting a post queue nothing; in one whose writer is
// disabled, all but the deleting, which says goodbye to the followers
// with the Delete of the post's object.
func TestNothingIsSentForAHiddenBlog(t *testing.T) {
	t.Parallel()
	for name, hide := range map[string]func(t *testing.T, w *sendWorld){
		"unlisted": func(t *testing.T, w *sendWorld) {
			t.Helper()
			w.settle(t, w.ann, func(f *app.SettingsForm) { f.Visibility = "unlisted" })
		},
		"disabled writer": func(t *testing.T, w *sendWorld) {
			t.Helper()
			exec(t, w.s, `UPDATE users SET state = 'disabled' WHERE id = ?`, int64(w.ann.acct.ID))
		},
		"federation off": func(t *testing.T, w *sendWorld) {
			t.Helper()
			if _, err := w.fed.Change(t.Context(), func(s *federation.Settings) error {
				s.Federation = site.Off
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		},
		"members-only": func(t *testing.T, w *sendWorld) { t.Helper(); w.membersOnly(t, site.On) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newSendWorld(t)
			w.followedBy(t, w.ann.blog.ID, "remote.example", "bob")
			sess := w.sess(t, w.ann)
			earlier := w.create(t, w.ann, titled("Before", "Before."), app.HowPublish)
			exec(t, w.s, `DELETE FROM outbox`)
			hide(t, w)
			save := func(id account.PublicID, base post.Version, e app.Edit, h app.How) {
				t.Helper()
				if _, err := w.posts.Save(t.Context(), sess, id, base, e, h); err != nil {
					t.Fatalf("Save(%s): %v", h, err)
				}
			}
			save(earlier, 1, titled("Before", "Changed."), app.HowPublish)
			save(earlier, 2, titled("Before", "Changed."), app.HowUnpublish)
			_, err := w.posts.Create(t.Context(), sess, w.ann.blog.PublicID, newKey(t), titled("New", "New."), app.HowPublish)
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			save(earlier, 3, titled("Before", "Again."), app.HowPublish)
			if err := w.posts.Delete(t.Context(), sess, earlier); err != nil {
				t.Fatalf("Delete: %v", err)
			}
			rows := w.outbox(t)
			if name == "disabled writer" {
				if len(rows) != 1 || rows[0].kind != "delete" {
					t.Errorf("the outbox holds %s, want the post's Delete alone", strings.Join(outboxKinds(rows), " "))
				}
				return
			}
			if len(rows) != 0 {
				t.Errorf("the outbox holds %s, want nothing", strings.Join(outboxKinds(rows), " "))
			}
		})
	}
}

// TestPagesAreNeverSent: a page published, updated, returned to a draft
// and deleted queues nothing.
func TestPagesAreNeverSent(t *testing.T) {
	t.Parallel()
	w := newSendWorld(t)
	page := func(text string) app.Edit {
		return app.Edit{Date: post.NoDate{}, Title: "About", Text: text, Lang: "en", Kind: post.KindPage, Menu: "1"}
	}
	id := w.create(t, w.ann, page("About me."), app.HowPublish)
	w.saved(t, w.ann, id, 1, page("About me, again."), app.HowPublish)
	w.saved(t, w.ann, id, 2, page("About me, again."), app.HowUnpublish)
	w.saved(t, w.ann, id, 3, page("About me."), app.HowPublish)
	if err := w.posts.Delete(t.Context(), w.sess(t, w.ann), id); err != nil {
		t.Fatal(err)
	}
	if rows := w.outbox(t); len(rows) != 0 {
		t.Errorf("the outbox holds %s, want nothing", strings.Join(outboxKinds(rows), " "))
	}
}

// TestDeleteReachesLikersAndMentions: a published post deleted queues
// the Delete of its object to its blog's followers, the accounts it
// mentions and those that liked it, their inboxes copied before the post
// and its likes go.
func TestDeleteReachesLikersAndMentions(t *testing.T) {
	t.Parallel()
	w := newSendWorld(t)
	_, follower := w.followedBy(t, w.ann.blog.ID, "follow.example", "f")
	id := w.create(t, w.ann, titled("Hello", "Hello @m@mention.example."), app.HowPublish)
	postRow := w.postIDOf(t, id)
	liker := w.remoteAccount(t, "like.example", "l")
	mentioned := w.remoteAccount(t, "mention.example", "m")
	exec(t, w.s, `INSERT INTO reactions (post_id, number, kind, actor_id, activity_iri, created_at) VALUES (?, 1, 'like', ?, ?, 1)`,
		postRow, liker, "https://like.example/likes/1")
	exec(t, w.s, `INSERT INTO post_mentions (post_id, written, actor_id, link, resolved_at) VALUES (?, '@m@mention.example', ?, ?, 1)`,
		postRow, mentioned, "https://mention.example/@m")
	if err := w.posts.Delete(t.Context(), w.sess(t, w.ann), id); err != nil {
		t.Fatal(err)
	}
	rows := w.outbox(t)
	if len(rows) != 1 || rows[0].kind != "delete" || rows[0].object.String != objectIRI(w.ann.blog.PublicID, id) {
		t.Fatalf("the outbox holds %+v, want object 1's Delete alone", rows)
	}
	var inboxes []string
	r, err := w.s.DB().QueryContext(t.Context(), `SELECT inbox FROM outbox_inboxes WHERE outbox_id = ? ORDER BY inbox`, rows[0].id)
	if err != nil {
		t.Fatal(err)
	}
	for r.Next() {
		var s string
		if err := r.Scan(&s); err != nil {
			t.Fatal(errors.Join(err, r.Close()))
		}
		inboxes = append(inboxes, s)
	}
	if err := errors.Join(r.Err(), r.Close()); err != nil {
		t.Fatal(err)
	}
	want := []string{follower, "https://like.example/users/l/inbox", "https://mention.example/users/m/inbox"}
	if strings.Join(inboxes, " ") != strings.Join(want, " ") {
		t.Errorf("the Delete reaches %v, want %v", inboxes, want)
	}
}

// TestPostDeletionErasesAccountsOnlyItNamed: deleting a post deletes, in
// its own transaction, each account of another server that only it named,
// a liker, a booster or a mention, after the post's Delete has copied
// their inboxes; an account that also follows the blog, or reacted to or
// is mentioned in another post, stays, and so does one the post never
// named.
func TestPostDeletionErasesAccountsOnlyItNamed(t *testing.T) {
	t.Parallel()
	w := newSendWorld(t)
	id := w.create(t, w.ann, titled("Hello", "Hello @m@mention.example."), app.HowPublish)
	other := w.create(t, w.ann, titled("Again", "Hello again."), app.HowPublish)
	postRow, otherRow := w.postIDOf(t, id), w.postIDOf(t, other)
	reacts := func(post, actor int64, kind string) {
		exec(t, w.s, `INSERT INTO reactions (post_id, number, kind, actor_id, activity_iri, created_at) VALUES (?, 1, ?, ?, ?, 1)`,
			post, kind, actor, "https://react.example/"+newPublicID(t).String())
	}
	mentions := func(post, actor int64, written string) {
		exec(t, w.s, `INSERT INTO post_mentions (post_id, written, actor_id, link, resolved_at) VALUES (?, ?, ?, ?, 1)`,
			post, written, actor, "https://mention.example/"+written)
	}
	liker := w.remoteAccount(t, "like.example", "liker")
	reacts(postRow, liker, "like")
	booster := w.remoteAccount(t, "like.example", "booster")
	reacts(postRow, booster, "boost")
	reacts(postRow, booster, "like")
	mentioned := w.remoteAccount(t, "mention.example", "m")
	mentions(postRow, mentioned, "@m@mention.example")
	follower, _ := w.followedBy(t, w.ann.blog.ID, "follow.example", "f")
	reacts(postRow, follower, "like")
	elsewhere := w.remoteAccount(t, "like.example", "elsewhere")
	reacts(postRow, elsewhere, "like")
	reacts(otherRow, elsewhere, "boost")
	mentionedTwice := w.remoteAccount(t, "mention.example", "twice")
	mentions(postRow, mentionedTwice, "@twice@mention.example")
	mentions(otherRow, mentionedTwice, "@twice@mention.example")
	unnamed := w.remoteAccount(t, "other.example", "unnamed")

	if err := w.posts.Delete(t.Context(), w.sess(t, w.ann), id); err != nil {
		t.Fatal(err)
	}
	for who, c := range map[string]struct {
		row  int64
		want int
	}{
		"a liker of the deleted post alone": {liker, 0}, "a booster of the deleted post alone": {booster, 0},
		"an account the deleted post alone mentions": {mentioned, 0}, "a liker that follows the blog": {follower, 1},
		"a liker that boosted another post": {elsewhere, 1}, "an account another post mentions too": {mentionedTwice, 1},
		"an account no post named": {unnamed, 1},
	} {
		if n := w.count(t, `SELECT count(*) FROM remote_actors WHERE id = ?`, c.row); n != c.want {
			t.Errorf("%s: %d rows of remote_actors, want %d", who, n, c.want)
		}
	}
	var deletes []queuedRow
	for _, r := range w.outbox(t) {
		if r.kind == "delete" {
			deletes = append(deletes, r)
		}
	}
	if len(deletes) != 1 || deletes[0].object.String != objectIRI(w.ann.blog.PublicID, id) {
		t.Fatalf("the outbox holds the Deletes %+v, want the post's alone", deletes)
	}
	for _, inbox := range []string{
		"https://like.example/users/liker/inbox", "https://like.example/users/booster/inbox",
		"https://mention.example/users/m/inbox",
	} {
		if n := w.count(t, `SELECT count(*) FROM outbox_inboxes WHERE outbox_id = ? AND inbox = ?`, deletes[0].id, inbox); n != 1 {
			t.Errorf("the Delete does not reach %s, whose account is gone", inbox)
		}
	}
}

// TestBlogSettingsSendActorUpdate: a new title, description or
// verification link of a blog that has followers queues its actor's
// Update, made when the blog changed; another setting queues nothing,
// and so does any change of a blog with no follower or one that is
// hidden.
func TestBlogSettingsSendActorUpdate(t *testing.T) {
	t.Parallel()
	w := newSendWorld(t)
	quiet := w.blogOf(t, "ben", "blog")
	w.settle(t, quiet, func(f *app.SettingsForm) { f.Title = "Ben's" })
	if rows := w.outbox(t); len(rows) != 0 {
		t.Fatalf("a blog with no follower queued %s", strings.Join(outboxKinds(rows), " "))
	}
	w.followedBy(t, w.ann.blog.ID, "remote.example", "bob")
	for i, change := range []func(*app.SettingsForm){
		func(f *app.SettingsForm) { f.Title = "Ann's notes" },
		func(f *app.SettingsForm) { f.Title, f.Description = "Ann's notes", "Short notes." },
		func(f *app.SettingsForm) {
			f.Title, f.Description, f.Verification = "Ann's notes", "Short notes.", "https://example.org/about"
		},
	} {
		w.clock.set(w.now().Add(time.Minute))
		w.settle(t, w.ann, change)
		rows := w.outbox(t)
		if len(rows) != i+1 || rows[i].kind != "actor-update" || rows[i].created != w.now().UnixMilli() || rows[i].recipients != 1 {
			t.Fatalf("change %d: the outbox holds %+v, want an actor's update, made now, to the follower", i, rows)
		}
	}
	w.settle(t, w.ann, func(f *app.SettingsForm) {
		f.Title, f.Description, f.Verification, f.Accent = "Ann's notes", "Short notes.", "https://example.org/about", "120"
	})
	w.settle(t, w.ann, func(f *app.SettingsForm) {
		f.Title, f.Visibility = "Hidden notes", "unlisted"
	})
	if n := len(w.outbox(t)); n != 3 {
		t.Errorf("%d activities, want the 3 updates alone", n)
	}
}

// keyed gives the blog b's actor its key, and returns the actor's row.
func (w *fedDocsWorld) keyed(t *testing.T, b blog.ID) int64 {
	t.Helper()
	return must[app.ActorPublicKey](t)(w.fed.BlogPublicKey(t.Context(), b)).ID
}

// actorRow is what local_actors holds of an actor.
type actorRow struct {
	public          string
	blog, departed  sql.NullInt64
	pub             sql.NullString
	priv            []byte
	made, rotatedAt int64
}

// actorRowOf returns the local actor whose public ID is public, and false
// when there is none.
func (w *fedDocsWorld) actorRowOf(t *testing.T, public account.PublicID) (actorRow, bool) {
	t.Helper()
	var r actorRow
	var rotated sql.NullInt64
	err := w.s.DB().QueryRowContext(t.Context(), `SELECT public_id, blog_id, departed_at, public_key, private_key, made_at,
		rotated_at FROM local_actors WHERE public_id = ?`, public.String()).
		Scan(&r.public, &r.blog, &r.departed, &r.pub, &r.priv, &r.made, &rotated)
	if errors.Is(err, sql.ErrNoRows) {
		return actorRow{}, false
	}
	if err != nil {
		t.Fatal(err)
	}
	r.rotatedAt = rotated.Int64
	return r, true
}

// TestBlogDeletionDeparts: a federating blog deleted departs: its actor
// keeps its address and its key, with no blog, and its Delete is queued
// to the followers it had; its address then answers as gone, and its key
// is erased once the Delete is delivered.
func TestBlogDeletionDeparts(t *testing.T) {
	t.Parallel()
	w := newDelivWorld(t)
	w.rig(t, nil, "remote.example")
	other := w.secondBlog(t, w.ann, "anntwo", "UTC")
	follower := w.verse.Account("remote.example", "bob")
	actor := w.remote(t, follower, ownInbox)
	if _, err := w.s.Queries().UpsertFollower(t.Context(), storedb.UpsertFollowerParams{
		PublicID: newPublicID(t).String(), BlogID: int64(other.ID), ActorID: actor,
		FollowIri: "https://remote.example/follows/1", CreatedAt: 1,
	}); err != nil {
		t.Fatal(err)
	}
	key := w.knownKey(t, other.ID)
	if err := w.blogs.Delete(t.Context(), w.sess(t, w.ann), other.PublicID, "anntwo"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	row, ok := w.actorRowOf(t, other.PublicID)
	if !ok || row.blog.Valid || !row.departed.Valid || !row.pub.Valid || len(row.priv) == 0 {
		t.Fatalf("the actor is %+v (%v), want it departed, with its key and no blog", row, ok)
	}
	rows := w.outbox(t)
	if len(rows) != 1 || rows[0].kind != "actor-delete" || rows[0].actor != key || rows[0].recipients != 1 {
		t.Fatalf("the outbox holds %+v, want the actor's Delete to its follower", rows)
	}
	if _, err := w.docs.BlogActor(t.Context(), other.PublicID); !isGone(err) {
		t.Errorf("BlogActor of the departed blog = %v, want *app.GoneError", err)
	}
	for _, d := range w.fanOut(t, rows[0].id) {
		if err := w.try(t, d, 1, 16); err != nil {
			t.Fatalf("deliver: %v", err)
		}
	}
	if got := w.posts(follower.Inbox()); len(got) != 1 ||
		activityID(t, got[0].Body) != httpsBase+"/users/"+other.PublicID.String()+"#delete" {
		t.Fatalf("the follower got %d deliveries, want the actor's Delete", len(got))
	}
	if row, _ := w.actorRowOf(t, other.PublicID); row.pub.Valid || row.priv != nil {
		t.Error("the key is kept once the Delete was delivered")
	}
}

// isGone reports whether err is *app.GoneError.
func isGone(err error) bool {
	_, ok := errors.AsType[*app.GoneError](err)
	return ok
}

// knownKey gives the blog b's actor its key, which the world's fediverse
// then knows, and returns the actor's row.
func (w *delivWorld) knownKey(t *testing.T, b blog.ID) int64 {
	t.Helper()
	key := must[app.ActorKey](t)(w.sender.BlogKey(t.Context(), b))
	w.verse.Know(key.KeyID, &key.Signer.Private.PublicKey)
	return key.ID
}

// TestAccountDeletionDepartsEachBlog: an account deleted departs each of
// its blogs in the deletion: one that federates keeps its key until its
// Delete, queued to its followers, is sent; one that is hidden has its
// key erased at once and sends nothing; one whose actor never signed
// leaves nothing.
func TestAccountDeletionDepartsEachBlog(t *testing.T) {
	t.Parallel()
	w := newSendWorld(t)
	hidden := w.secondBlog(t, w.ann, "annhidden", "UTC")
	w.settle(t, blogWriter{acct: w.ann.acct, value: w.ann.value, blog: hidden}, func(f *app.SettingsForm) {
		f.Visibility = "unlisted"
	})
	w.followedBy(t, w.ann.blog.ID, "remote.example", "bob")
	w.followedBy(t, hidden.ID, "remote.example", "carl")
	w.keyed(t, w.ann.blog.ID)
	w.keyed(t, hidden.ID)
	w.perAccount(t, "3")
	unsigned := must[blog.Blog](t)(w.blogs.Make(t.Context(), w.sess(t, w.ann), "annquiet"))
	exec(t, w.s, `INSERT INTO local_actors (public_id, blog_id, made_at) VALUES (?, ?, 1)`, unsigned.PublicID.String(),
		int64(unsigned.ID))
	if err := w.accounts.Delete(t.Context(), &app.DeleteByOperator{Username: w.ann.acct.Username}); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	fed, ok := w.actorRowOf(t, w.ann.blog.PublicID)
	if !ok || fed.blog.Valid || !fed.departed.Valid || !fed.pub.Valid {
		t.Errorf("the federating blog's actor is %+v (%v), want it departed with its key", fed, ok)
	}
	if hid, ok := w.actorRowOf(t, hidden.PublicID); !ok || !hid.departed.Valid || hid.pub.Valid || hid.priv != nil {
		t.Errorf("the hidden blog's actor is %+v (%v), want it departed with no key", hid, ok)
	}
	if _, ok := w.actorRowOf(t, unsigned.PublicID); ok {
		t.Error("the actor that never signed is kept")
	}
	rows := w.outbox(t)
	if len(rows) != 1 || rows[0].kind != "actor-delete" || rows[0].recipients != 1 {
		t.Errorf("the outbox holds %+v, want the federating blog's Delete to its follower alone", rows)
	}
}

// TestHiddenBlogDeletionLeavesOnlyTheAddress: a hidden blog deleted
// sends nothing, and its actor keeps its public ID and when it left
// alone, so that its address answers as gone.
func TestHiddenBlogDeletionLeavesOnlyTheAddress(t *testing.T) {
	t.Parallel()
	w := newSendWorld(t)
	other := w.secondBlog(t, w.ann, "anntwo", "UTC")
	w.followedBy(t, other.ID, "remote.example", "bob")
	w.keyed(t, other.ID)
	w.settle(t, blogWriter{acct: w.ann.acct, value: w.ann.value, blog: other}, func(f *app.SettingsForm) {
		f.Visibility = "private"
	})
	exec(t, w.s, `DELETE FROM outbox`)
	if err := w.blogs.Delete(t.Context(), w.sess(t, w.ann), other.PublicID, "anntwo"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	row, ok := w.actorRowOf(t, other.PublicID)
	if !ok || row.blog.Valid || row.departed.Int64 != w.now().UnixMilli() || row.pub.Valid || row.priv != nil || row.rotatedAt != 0 {
		t.Errorf("the actor is %+v (%v), want its public ID and when it left alone", row, ok)
	}
	if rows := w.outbox(t); len(rows) != 0 {
		t.Errorf("the outbox holds %s, want nothing", strings.Join(outboxKinds(rows), " "))
	}
	if _, err := w.docs.BlogActor(t.Context(), other.PublicID); !isGone(err) {
		t.Errorf("BlogActor of the departed blog = %v, want *app.GoneError", err)
	}
}

// TestDeleteSuspendedBlogSendsDelete: a blog deleted while suspended says
// goodbye as one that federates does: its actor's Delete is queued to its
// followers.
func TestDeleteSuspendedBlogSendsDelete(t *testing.T) {
	t.Parallel()
	w := newSendWorld(t)
	other := w.secondBlog(t, w.ann, "anntwo", "UTC")
	w.followedBy(t, other.ID, "remote.example", "bob")
	key := w.keyed(t, other.ID)
	exec(t, w.s, `UPDATE blogs SET standing = 'suspended' WHERE id = ?`, int64(other.ID))
	exec(t, w.s, `DELETE FROM outbox`)
	if err := w.blogs.Delete(t.Context(), w.sess(t, w.ann), other.PublicID, "anntwo"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	rows := w.outbox(t)
	if len(rows) != 1 || rows[0].kind != "actor-delete" || rows[0].actor != key || rows[0].recipients != 1 {
		t.Errorf("the outbox holds %+v, want the actor's Delete to its follower", rows)
	}
}

// TestDeleteTurnedOffAccountSendsDelete: an account turned off and then
// deleted says goodbye for each of its public blogs, one Delete each, and
// for none of its private ones.
func TestDeleteTurnedOffAccountSendsDelete(t *testing.T) {
	t.Parallel()
	w := newSendWorld(t)
	second := w.secondBlog(t, w.ann, "anntwo", "UTC")
	w.perAccount(t, "3")
	private := must[blog.Blog](t)(w.blogs.Make(t.Context(), w.sess(t, w.ann), "annprivate"))
	w.settle(t, blogWriter{acct: w.ann.acct, value: w.ann.value, blog: private}, func(f *app.SettingsForm) {
		f.Visibility = "private"
	})
	for i, b := range []blog.ID{w.ann.blog.ID, second.ID, private.ID} {
		w.followedBy(t, b, "remote.example", string(rune('a'+i)))
		w.keyed(t, b)
	}
	exec(t, w.s, `UPDATE users SET state = 'disabled' WHERE id = ?`, int64(w.ann.acct.ID))
	exec(t, w.s, `DELETE FROM outbox`)
	if err := w.accounts.Delete(t.Context(), &app.DeleteByOperator{Username: w.ann.acct.Username}); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	rows := w.outbox(t)
	if len(rows) != 2 || rows[0].kind != "actor-delete" || rows[1].kind != "actor-delete" {
		t.Errorf("the outbox holds %s, want one actor Delete for each public blog", strings.Join(outboxKinds(rows), " "))
	}
	if row, _ := w.actorRowOf(t, private.PublicID); row.pub.Valid || row.priv != nil {
		t.Error("the private blog's key is kept")
	}
}

// TestDeletePostOfSuspendedBlogSendsDelete: a post deleted from a
// suspended blog queues the Delete of its object to the blog's followers.
func TestDeletePostOfSuspendedBlogSendsDelete(t *testing.T) {
	t.Parallel()
	w := newSendWorld(t)
	w.followedBy(t, w.ann.blog.ID, "remote.example", "bob")
	id := w.create(t, w.ann, titled("Hello", "Hello."), app.HowPublish)
	exec(t, w.s, `DELETE FROM outbox`)
	exec(t, w.s, `UPDATE blogs SET standing = 'suspended' WHERE id = ?`, int64(w.ann.blog.ID))
	if err := w.posts.Delete(t.Context(), w.sess(t, w.ann), id); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	rows := w.outbox(t)
	if len(rows) != 1 || rows[0].kind != "delete" || rows[0].object.String != objectIRI(w.ann.blog.PublicID, id) ||
		rows[0].recipients != 1 {
		t.Errorf("the outbox holds %+v, want object 1's Delete to its follower", rows)
	}
}

// TestPrivateBlogStillSilent: a private blog deleted while suspended says
// nothing, nor does a post deleted from it.
func TestPrivateBlogStillSilent(t *testing.T) {
	t.Parallel()
	w := newSendWorld(t)
	other := w.secondBlog(t, w.ann, "anntwo", "UTC")
	w.followedBy(t, other.ID, "remote.example", "bob")
	w.keyed(t, other.ID)
	w.settle(t, blogWriter{acct: w.ann.acct, value: w.ann.value, blog: other}, func(f *app.SettingsForm) {
		f.Visibility = "private"
	})
	exec(t, w.s, `UPDATE blogs SET standing = 'suspended' WHERE id = ?`, int64(other.ID))
	exec(t, w.s, `DELETE FROM outbox`)
	if err := w.blogs.Delete(t.Context(), w.sess(t, w.ann), other.PublicID, "anntwo"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if rows := w.outbox(t); len(rows) != 0 {
		t.Errorf("the outbox holds %s, want nothing", strings.Join(outboxKinds(rows), " "))
	}
}

// TestModeChangeAnnouncesActors: serve queues the announcement once the
// mode differs from the one the actors were announced under, while
// federation is on; it queues each followed blog's actor Update that is
// on the fediverse, none for an unlisted or a suspended blog, and then
// records the mode, so that the next start queues none. Run again, it
// makes each Update at the same time, and so under the same ID.
func TestModeChangeAnnouncesActors(t *testing.T) {
	t.Parallel()
	w := newSendWorld(t)
	w.followedBy(t, w.ann.blog.ID, "remote.example", "bob")
	w.blogOf(t, "ben", "blog")
	carl := w.blogOf(t, "carl", "blog")
	w.followedBy(t, carl.blog.ID, "remote.example", "dan")
	w.settle(t, carl, func(f *app.SettingsForm) { f.Visibility = "unlisted" })
	dee := w.blogOf(t, "dee", "blog")
	w.followedBy(t, dee.blog.ID, "remote.example", "eve")
	exec(t, w.s, `UPDATE blogs SET standing = 'suspended' WHERE id = ?`, int64(dee.blog.ID))
	exec(t, w.s, `DELETE FROM outbox`)
	exec(t, w.s, `UPDATE site_settings SET federated_mode = 'single'`)
	queued := &queuedJobs{}
	if ok, err := app.QueueAnnounce(t.Context(), w.s, queued, site.ModeMulti); err != nil || !ok || len(queued.args) != 1 {
		t.Fatalf("QueueAnnounce = %v, %v with %d jobs, want the announcement queued", ok, err, len(queued.args))
	}
	if _, ok := queued.args[0].(app.AnnounceArgs); !ok {
		t.Errorf("queued %T, want AnnounceArgs", queued.args[0])
	}
	jobs := &queuedJobs{}
	worker := must[*app.AnnounceWorker](t)(app.NewAnnounceWorker(app.AnnounceDeps{
		Store: w.s, Jobs: jobs, Mode: site.ModeMulti, Log: slog.New(slog.DiscardHandler),
	}))
	made := w.now().Add(-time.Hour)
	job := &river.Job[app.AnnounceArgs]{JobRow: &rivertype.JobRow{CreatedAt: made}}
	if err := worker.Work(t.Context(), job); err != nil {
		t.Fatalf("Work: %v", err)
	}
	rows := w.outbox(t)
	ann := w.keyed(t, w.ann.blog.ID)
	if len(rows) != 1 || rows[0].kind != "actor-update" || rows[0].actor != ann || rows[0].recipients != 1 {
		t.Fatalf("the outbox holds %+v, want ann's actor's update alone", rows)
	}
	if n := federated(jobs); n != 1 {
		t.Errorf("%d fan-outs queued, want 1", n)
	}
	// Cut off before it recorded the mode, it runs again.
	exec(t, w.s, `UPDATE site_settings SET federated_mode = 'single'`)
	if err := worker.Work(t.Context(), job); err != nil {
		t.Fatalf("Work again: %v", err)
	}
	for _, r := range w.outbox(t) {
		if r.created != made.UnixMilli() {
			t.Errorf("an update is made at %d, want the job's time, %d, each time", r.created, made.UnixMilli())
		}
	}
	if n := w.count(t, `SELECT count(*) FROM site_settings WHERE federated_mode = 'multi'`); n != 1 {
		t.Error("the mode is not recorded")
	}
	if ok, err := app.QueueAnnounce(t.Context(), w.s, queued, site.ModeMulti); err != nil || ok {
		t.Errorf("QueueAnnounce once announced = %v, %v, want nothing queued", ok, err)
	}
	// With federation off, nothing is announced, whatever the mode.
	if _, err := w.fed.Change(t.Context(), func(s *federation.Settings) error {
		s.Federation = site.Off
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if ok, err := app.QueueAnnounce(t.Context(), w.s, queued, site.ModeSingle); err != nil || ok {
		t.Errorf("QueueAnnounce with federation off = %v, %v, want nothing queued", ok, err)
	}
}

// TestRotateKeyTellsFollowers: a blog's new key queues its actor's
// Update to its followers, made when the key was rotated.
func TestRotateKeyTellsFollowers(t *testing.T) {
	t.Parallel()
	w := newSendWorld(t)
	w.followedBy(t, w.ann.blog.ID, "remote.example", "bob")
	w.keyed(t, w.ann.blog.ID)
	jobs := &queuedJobs{}
	if err := w.fed.RotateKey(t.Context(), jobs, w.ann.blog.ID); err != nil {
		t.Fatalf("RotateKey: %v", err)
	}
	row, _ := w.actorRowOf(t, w.ann.blog.PublicID)
	rows := w.outbox(t)
	if len(rows) != 1 || rows[0].kind != "actor-update" || rows[0].created != row.rotatedAt || rows[0].recipients != 1 {
		t.Fatalf("the outbox holds %+v, want the actor's update, made at the rotation (%d)", rows, row.rotatedAt)
	}
	if n := federated(jobs); n != 1 {
		t.Errorf("%d fan-outs queued, want 1", n)
	}
}

// TestOutboxEntryTiesRecipientsToKind: an activity about a post reaches
// the post's audience, an actor's update or deletion its followers, and
// an answer one account; any other pairing stores nothing.
func TestOutboxEntryTiesRecipientsToKind(t *testing.T) {
	t.Parallel()
	w := newSendWorld(t)
	id := w.create(t, w.ann, titled("Hello", "Hello."), app.HowPublish)
	exec(t, w.s, `DELETE FROM outbox`)
	n := must[federation.ObjectNumber](t)(func() (federation.ObjectNumber, error) {
		n, ok := federation.ParseObjectNumber(1)
		if !ok {
			return n, errors.New("no number 1")
		}
		return n, nil
	}())
	audience := app.PostAudience{Post: post.ID(w.postIDOf(t, id)), Blog: w.ann.blog.ID}
	followers := app.Followers{Blog: w.ann.blog.ID}
	one := app.OneInbox{Actor: w.remoteAccount(t, "remote.example", "bob")}
	object := objectIRI(w.ann.blog.PublicID, id)
	for name, e := range map[string]app.OutboxEntry{
		"a create to followers":       {Kind: app.OutboxCreate, Post: audience.Post, Number: n, Recipients: followers},
		"an update to one":            {Kind: app.OutboxUpdate, Post: audience.Post, Number: n, Recipients: one},
		"a delete to followers":       {Kind: app.OutboxDelete, ObjectIRI: object, Number: n, Recipients: followers},
		"an actor's update to a post": {Kind: app.OutboxActorUpdate, Recipients: audience},
		"an actor's delete to one":    {Kind: app.OutboxActorDelete, Recipients: one},
		"an accept to followers": {
			Kind: app.OutboxAccept, FollowIRI: "https://remote.example/f/1", FollowerIRI: "https://remote.example/users/bob",
			Recipients: followers,
		},
		"a quote's reject to a post": {
			Kind: app.OutboxQuoteReject, FollowIRI: "https://remote.example/q/1", FollowerIRI: "https://remote.example/users/bob",
			ObjectIRI: object, Recipients: audience,
		},
	} {
		e.Actor, e.Made = app.FromBlog{Blog: w.ann.blog.ID}, w.now()
		if _, err := app.QueueOutbox(t.Context(), w.s, &queuedJobs{}, e); err == nil {
			t.Errorf("%s was queued", name)
		}
	}
	if rows := w.outbox(t); len(rows) != 0 {
		t.Errorf("the outbox holds %s, want nothing", strings.Join(outboxKinds(rows), " "))
	}
}

// TestRerenderAndReindexSendNothing: a post drawn again, and every post
// indexed again, write their public search documents and queue nothing:
// neither changes what the post's followers were sent.
func TestRerenderAndReindexSendNothing(t *testing.T) {
	t.Parallel()
	w := newSendWorld(t)
	w.followedBy(t, w.ann.blog.ID, "remote.example", "bob")
	id := w.create(t, w.ann, titled("Hello", "Hello $x^2$."), app.HowPublish)
	before := len(w.outbox(t))
	rw := must[*app.RerenderWorker](t)(app.NewRerenderWorker(w.renderer))
	if err := rw.Work(t.Context(), &river.Job[app.RerenderArgs]{
		JobRow: &rivertype.JobRow{Attempt: 1, MaxAttempts: 12},
		Args:   app.RerenderArgs{Scope: app.RerenderPost, ID: w.postIDOf(t, id)},
	}); err != nil {
		t.Fatalf("rerender: %v", err)
	}
	ix := must[*app.ReindexWorker](t)(app.NewReindexWorker(w.renderer))
	if err := ix.Work(t.Context(), &river.Job[app.ReindexArgs]{Args: app.ReindexArgs{Part: app.ReindexTexts}}); err != nil {
		t.Fatalf("reindex: %v", err)
	}
	if after := len(w.outbox(t)); after != before {
		t.Errorf("%d activities after, want the %d before", after, before)
	}
}
