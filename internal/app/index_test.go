// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"
	"unicode"

	"github.com/riverqueue/river"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/search"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// searchDoc is a search document as search_docs holds it.
type searchDoc struct {
	blog              int64
	title, tags, body string
}

// docOf returns the search document of the post post for audience, and
// false when it has none.
func docOf(t testing.TB, s *store.Store, postID int64, audience string) (searchDoc, bool) {
	t.Helper()
	var d searchDoc
	err := s.DB().QueryRowContext(t.Context(), `SELECT blog_id, title, tags, body FROM search_docs
		WHERE post_id = ? AND audience = ?`, postID, audience).Scan(&d.blog, &d.title, &d.tags, &d.body)
	if errors.Is(err, sql.ErrNoRows) {
		return searchDoc{}, false
	}
	if err != nil {
		t.Fatalf("read the %s document of the post %d: %v", audience, postID, err)
	}
	return d, true
}

// query returns s parsed as a search query.
func query(t testing.TB, s string) search.Query {
	t.Helper()
	q, err := search.ParseQuery(s)
	if err != nil {
		t.Fatalf("ParseQuery(%q): %v", s, err)
	}
	return q
}

// foundInBlog returns the posts a whole-word search of the public
// documents of the blog blogID for words finds.
func foundInBlog(t testing.TB, s *store.Store, blogID int64, words string) []int64 {
	t.Helper()
	hits, err := s.Searches().SearchWordsInBlog(t.Context(), query(t, words), blogID, 10)
	if err != nil {
		t.Fatalf("SearchWordsInBlog(%q): %v", words, err)
	}
	var out []int64
	for _, h := range hits {
		out = append(out, h.PostID)
	}
	return out
}

// foundOwn returns the posts a whole-word search of the writer's
// documents of the account userID for words finds.
func foundOwn(t testing.TB, s *store.Store, userID int64, words string) []int64 {
	t.Helper()
	hits, err := s.Searches().SearchWordsOwn(t.Context(), query(t, words), userID, 10)
	if err != nil {
		t.Fatalf("SearchWordsOwn(%q): %v", words, err)
	}
	var out []int64
	for _, h := range hits {
		out = append(out, h.PostID)
	}
	return out
}

// indexJobs returns the index-post jobs j was given, in order.
func indexJobs(j *queuedJobs) []app.IndexPostArgs {
	j.mu.Lock()
	defer j.mu.Unlock()
	var out []app.IndexPostArgs
	for _, a := range j.args {
		if a, ok := a.(app.IndexPostArgs); ok {
			out = append(out, a)
		}
	}
	return out
}

// runIndexJob runs the index-post job of the post postID with r's
// worker, failing the test on an error.
func runIndexJob(t *testing.T, r *app.Renderer, postID int64) {
	t.Helper()
	w, err := app.NewIndexWorker(r)
	if err != nil {
		t.Fatalf("NewIndexWorker: %v", err)
	}
	if err := w.Work(t.Context(), &river.Job[app.IndexPostArgs]{Args: app.IndexPostArgs{Post: post.ID(postID)}}); err != nil {
		t.Fatalf("the index job of the post %d: %v", postID, err)
	}
}

// failingIndexJobs is a Jobs that queues every job as queuedJobs does but
// refuses an index-post job.
type failingIndexJobs struct {
	queuedJobs
}

var errNoIndexJob = errors.New("the test refuses an index-post job")

func (j *failingIndexJobs) InsertTx(ctx context.Context, tx *sql.Tx, args river.JobArgs) (bool, error) {
	if _, ok := args.(app.IndexPostArgs); ok {
		return false, errNoIndexJob
	}
	return j.queuedJobs.InsertTx(ctx, tx, args)
}

// TestPublishIndexesInItsTransaction: a publish writes the post's public
// document in its own transaction, so a publish that fails after it
// leaves no document, and the post as it was.
func TestPublishIndexesInItsTransaction(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, titled("Draft", "Nothing public yet"), app.HowSave)
	pid := w.row(t, id).id

	failing := w.newPosts(t, &failingIndexJobs{})
	if _, err := failing.Save(t.Context(), w.sess(t, alice), id, 1, titled("Out", "Published words"),
		app.HowPublish); !errors.Is(err, errNoIndexJob) {
		t.Fatalf("a publish whose job is refused: %v, want the refusal", err)
	}
	if d, ok := docOf(t, w.s, pid, "public"); ok {
		t.Errorf("a failed publish left the public document %+v", d)
	}
	if r := w.row(t, id); r.state != "draft" || r.version != 1 {
		t.Errorf("a failed publish left the post %s at %d, want a draft at 1", r.state, r.version)
	}

	w.saved(t, alice, id, 1, titled("Out", "Published words"), app.HowPublish)
	d, ok := docOf(t, w.s, pid, "public")
	if !ok || d.title != "Out" || d.body != "Published words" || d.blog != int64(alice.blog.ID) {
		t.Errorf("after the publish the public document is %+v (%v), want Out, Published words, in alice's blog", d, ok)
	}
	if got := foundInBlog(t, w.s, int64(alice.blog.ID), "published"); len(got) != 1 || got[0] != pid {
		t.Errorf("a search of alice's blog found %v, want the post %d", got, pid)
	}
}

// TestUntitledPostIndexesItsDisplayTitle: the public document of a post
// with no title has the title readers see, its display title.
func TestUntitledPostIndexesItsDisplayTitle(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, text("Its first sentence. And more words."), app.HowPublish)
	d, ok := docOf(t, w.s, w.row(t, id).id, "public")
	if !ok || d.title != "Its first sentence." {
		t.Errorf("the public document is %+v (%v), want the title %q", d, ok, "Its first sentence.")
	}
}

// TestUpdateReplacesThePublicDocument: updating a published post writes
// its public document again, so its old words are found no more.
func TestUpdateReplacesThePublicDocument(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, titled("First", "Alpha words #Old"), app.HowPublish)
	pid, blog := w.row(t, id).id, int64(alice.blog.ID)
	w.saved(t, alice, id, 1, titled("Second", "Beta words #New"), app.HowPublish)
	d, ok := docOf(t, w.s, pid, "public")
	if !ok || d.title != "Second" || d.tags != "New" || !strings.Contains(d.body, "Beta") || strings.Contains(d.body,
		"Alpha") {
		t.Errorf("after the update the public document is %+v (%v), want the second copy alone", d, ok)
	}
	if got := foundInBlog(t, w.s, blog, "alpha"); len(got) != 0 {
		t.Errorf("the old words are still found: %v", got)
	}
	if got := foundInBlog(t, w.s, blog, "beta"); len(got) != 1 || got[0] != pid {
		t.Errorf("the new words found %v, want the post %d", got, pid)
	}
	if n := w.count(t, `SELECT count(*) FROM search_docs WHERE post_id = ? AND audience = 'public'`, pid); n != 1 {
		t.Errorf("%d public documents, want 1", n)
	}
}

// TestUnpublishRemovesThePublicDocument: unpublishing a post deletes its
// public document in the same transaction, so a reader's search finds
// it no more.
func TestUnpublishRemovesThePublicDocument(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, titled("Out", "Gamma words"), app.HowPublish)
	pid := w.row(t, id).id
	if _, ok := docOf(t, w.s, pid, "public"); !ok {
		t.Fatal("the published post has no public document")
	}
	w.saved(t, alice, id, 1, titled("Out", "Gamma words"), app.HowUnpublish)
	if d, ok := docOf(t, w.s, pid, "public"); ok {
		t.Errorf("the unpublished post still has the public document %+v", d)
	}
	if got := foundInBlog(t, w.s, int64(alice.blog.ID), "gamma"); len(got) != 0 {
		t.Errorf("a reader's search still finds %v", got)
	}
}

// TestWorkingCopyNeverReachesThePublicDocument: a published post's
// working copy goes to its writer's document alone: a reader's search
// never finds a word that only the working copy holds.
func TestWorkingCopyNeverReachesThePublicDocument(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, titled("Out", "Public words"), app.HowPublish)
	pid := w.row(t, id).id
	w.saved(t, alice, id, 1, titled("Out", "Public words and zebra"), app.HowAutosave)
	w.saved(t, alice, id, 2, titled("Out", "Public words and zebra"), app.HowSave)
	runIndexJob(t, w.renderer, pid)

	if got := foundInBlog(t, w.s, int64(alice.blog.ID), "zebra"); len(got) != 0 {
		t.Errorf("a reader's search found the working copy's word in %v", got)
	}
	if d, _ := docOf(t, w.s, pid, "public"); strings.Contains(d.body, "zebra") {
		t.Errorf("the public document holds the working copy's word: %+v", d)
	}
	if got := foundOwn(t, w.s, int64(alice.acct.ID), "zebra"); len(got) != 1 || got[0] != pid {
		t.Errorf("the writer's search found %v, want the post %d", got, pid)
	}
}

// TestScheduledPostIsIndexedWhenItsJobPublishes: a scheduled post has no
// public document until its job publishes it, in the job's transaction.
func TestScheduledPostIsIndexedWhenItsJobPublishes(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	synctest.Test(t, func(t *testing.T) {
		e := newPubEnv(t, w, alice)
		id := e.schedule(t, alice.blog.PublicID, "Scheduled omega words")
		pid := w.row(t, id).id
		if d, ok := docOf(t, w.s, pid, "public"); ok {
			t.Errorf("the scheduled post has the public document %+v", d)
		}
		e.around(t, due, nil, func() {})
		e.wantPublishedAt(t, "after its time", id, due)
		d, ok := docOf(t, w.s, pid, "public")
		if !ok || d.body != "Scheduled omega words" {
			t.Errorf("the published post's public document is %+v (%v)", d, ok)
		}
		if got := foundInBlog(t, w.s, int64(alice.blog.ID), "omega"); len(got) != 1 || got[0] != pid {
			t.Errorf("a reader's search found %v, want the post %d", got, pid)
		}
	})
}

// TestMoveFollowsTheBlog: a published post moved to another blog has its
// public document move with it, in the move's transaction: the blog it
// left finds it no more.
func TestMoveFollowsTheBlog(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	second := w.secondBlog(t, alice, "second", "UTC")
	id := w.create(t, alice, titled("Out", "Moving kappa words"), app.HowPublish)
	pid := w.row(t, id).id
	w.saved(t, alice, id, 1, e2(titled("Out", "Moving kappa words"), second.PublicID), app.HowSave)

	d, ok := docOf(t, w.s, pid, "public")
	if !ok || d.blog != int64(second.ID) {
		t.Errorf("the moved post's public document is %+v (%v), want it in the blog %d", d, ok, second.ID)
	}
	if got := foundInBlog(t, w.s, int64(alice.blog.ID), "kappa"); len(got) != 0 {
		t.Errorf("the blog the post left still finds %v", got)
	}
	if got := foundInBlog(t, w.s, int64(second.ID), "kappa"); len(got) != 1 || got[0] != pid {
		t.Errorf("the blog the post moved to found %v, want the post %d", got, pid)
	}
}

// TestEveryWorkingCopyWriteQueuesTheJob: a create, an autosave, a save
// and a restore each write the working copy, and each queues the job
// that writes the writer's document, naming the post alone.
func TestEveryWorkingCopyWriteQueuesTheJob(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	want := func(when string, id account.PublicID, n int) {
		t.Helper()
		pid := w.row(t, id).id
		got := indexJobs(w.postJobs)
		if len(got) != n {
			t.Fatalf("after %s: %d index jobs, want %d", when, len(got), n)
		}
		if got[n-1] != (app.IndexPostArgs{Post: post.ID(pid)}) {
			t.Errorf("after %s: the job %+v, want one for the post %d", when, got[n-1], pid)
		}
	}
	id := w.create(t, alice, titled("One", "one"), app.HowSave)
	want("a create", id, 1)
	w.saved(t, alice, id, 1, titled("One", "one and two"), app.HowAutosave)
	want("an autosave", id, 2)
	w.saved(t, alice, id, 2, titled("Two", "two"), app.HowSave)
	want("a save", id, 3)
	if _, _, err := w.posts.Restore(t.Context(), w.sess(t, alice), id, 1, 3); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	want("a restore", id, 4)
}

// TestManyAutosavesQueueOneJob: autosaves made while a post's index job
// waits queue no second one.
func TestManyAutosavesQueueOneJob(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	c := newPostJobs(t, w.s, w.renderer)
	posts := w.newPosts(t, c)
	id, _, err := created(posts.Create(t.Context(), w.sess(t, alice), alice.blog.PublicID, newKey(t), text("Start"),
		app.HowAutosave))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	for v := range post.Version(5) {
		if _, err := posts.Save(t.Context(), w.sess(t, alice), id, v+1, text("More words"), app.HowAutosave); err != nil {
			t.Fatalf("autosave %d: %v", v+1, err)
		}
	}
	if n := w.count(t, `SELECT count(*) FROM river_job WHERE kind = 'index-post'`); n != 1 {
		t.Errorf("%d index jobs after six writes of the working copy, want 1", n)
	}
}

// TestIndexJobWritesTheWritersDocument: the index job writes the post's
// writer's document from its working copy, whatever its state, which
// the writer's search then finds.
func TestIndexJobWritesTheWritersDocument(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	bob := w.writer(t, "bob", account.RoleUser)
	id := w.create(t, alice, titled("Plan", "Some **draft** lambda words"), app.HowSave)
	pid := w.row(t, id).id
	if _, ok := docOf(t, w.s, pid, "writer"); ok {
		t.Fatal("the writer's document was written before its job ran")
	}
	runIndexJob(t, w.renderer, pid)
	d, ok := docOf(t, w.s, pid, "writer")
	if !ok || d.title != "Plan" || d.body != "Some draft lambda words" || d.blog != int64(alice.blog.ID) {
		t.Errorf("the writer's document is %+v (%v), want Plan, Some draft lambda words, in alice's blog", d, ok)
	}
	if _, ok := docOf(t, w.s, pid, "public"); ok {
		t.Error("the draft has a public document")
	}
	if got := foundOwn(t, w.s, int64(alice.acct.ID), "lambda"); len(got) != 1 || got[0] != pid {
		t.Errorf("alice's search found %v, want the post %d", got, pid)
	}
	if got := foundOwn(t, w.s, int64(bob.acct.ID), "lambda"); len(got) != 0 {
		t.Errorf("bob's search found alice's draft: %v", got)
	}
	// The job run again, on the next copy, writes the document again.
	w.saved(t, alice, id, 1, titled("Plan", "Other mu words"), app.HowAutosave)
	runIndexJob(t, w.renderer, pid)
	if got := foundOwn(t, w.s, int64(alice.acct.ID), "lambda"); len(got) != 0 {
		t.Errorf("the old copy's words are still found: %v", got)
	}
	if n := w.count(t, `SELECT count(*) FROM search_docs WHERE post_id = ?`, pid); n != 1 {
		t.Errorf("%d documents, want 1", n)
	}
}

// TestIndexJobForADeletedPostSucceeds: the job of a post deleted before
// it ran succeeds, and writes nothing; deleting a post deletes its
// documents.
func TestIndexJobForADeletedPostSucceeds(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, titled("Gone", "Soon gone"), app.HowPublish)
	pid := w.row(t, id).id
	runIndexJob(t, w.renderer, pid)
	if n := w.count(t, `SELECT count(*) FROM search_docs WHERE post_id = ?`, pid); n != 2 {
		t.Fatalf("%d documents before the delete, want 2", n)
	}
	if err := w.posts.Delete(t.Context(), w.sess(t, alice), id); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if n := w.count(t, `SELECT count(*) FROM search_docs WHERE post_id = ?`, pid); n != 0 {
		t.Errorf("%d documents after the delete, want 0", n)
	}
	runIndexJob(t, w.renderer, pid)
	if n := w.count(t, `SELECT count(*) FROM search_docs`); n != 0 {
		t.Errorf("the job of a deleted post wrote %d documents", n)
	}
	iw, err := app.NewIndexWorker(w.renderer)
	if err != nil {
		t.Fatal(err)
	}
	err = iw.Work(t.Context(), &river.Job[app.IndexPostArgs]{Args: app.IndexPostArgs{}})
	if _, ok := errors.AsType[*river.JobCancelError](err); !ok {
		t.Errorf("a job that names no post: %v, want it cancelled", err)
	}
	if _, err := app.NewIndexWorker(nil); err == nil {
		t.Error("NewIndexWorker with no Renderer: no error")
	}
}

// TestJobArgumentsHoldOnlyAnID: an index job's arguments are the post's
// ID alone, and a reindex job's its part and cursor: never a title or a
// word of a post.
func TestJobArgumentsHoldOnlyAnID(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	c := newPostJobs(t, w.s, w.renderer)
	posts := w.newPosts(t, c)
	id, _, err := created(posts.Create(t.Context(), w.sess(t, alice), alice.blog.PublicID, newKey(t),
		titled("Secret title", "Secret text"), app.HowSave))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	var args string
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT json(args) FROM river_job WHERE kind = 'index-post'`).
		Scan(&args); err != nil {
		t.Fatal(err)
	}
	if want := `{"post":` + itoa(w.row(t, id).id) + `}`; args != want {
		t.Errorf("the index job's arguments are %s, want %s", args, want)
	}
	if strings.Contains(strings.ToLower(args), "secret") {
		t.Errorf("the index job's arguments hold the post's words: %s", args)
	}
	if got := jsonOf(t, app.ReindexArgs{Part: app.ReindexTexts, After: 7}); got != `{"part":"texts","after":7}` {
		t.Errorf("a reindex job's arguments are %s", got)
	}
}

// TestIndexedTextHasNoMarkupOrControlCharacters: a document holds the
// plain text of its post, with no markup, no link address, no line
// break and no control character: the text's lines are joined by spaces.
func TestIndexedTextHasNoMarkupOrControlCharacters(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	body := "# Heading\n\nFirst *line*\nsecond **line** with [a link](https://example.com/x) and <b>raw</b>.\n\n" +
		"- item one\n- item two\n\n```\ncode\tblock\n```\n\n#Go #Rust"
	id := w.create(t, alice, titled("Title", body), app.HowPublish)
	pid := w.row(t, id).id
	runIndexJob(t, w.renderer, pid)
	for _, audience := range []string{"public", "writer"} {
		d, ok := docOf(t, w.s, pid, audience)
		if !ok {
			t.Fatalf("no %s document", audience)
		}
		for name, s := range map[string]string{"title": d.title, "tags": d.tags, "body": d.body} {
			if i := strings.IndexFunc(s, unicode.IsControl); i >= 0 {
				t.Errorf("the %s document's %s holds the control character %q: %q", audience, name, s[i], s)
			}
			for _, markup := range []string{"*", "<", ">", "](", "https://", "```"} {
				if strings.Contains(s, markup) {
					t.Errorf("the %s document's %s holds %q: %q", audience, name, markup, s)
				}
			}
		}
		for _, words := range []string{
			"Heading First line second line with a link and", "item one item two",
			"code block",
		} {
			if !strings.Contains(d.body, words) {
				t.Errorf("the %s document's body %q lacks %q", audience, d.body, words)
			}
		}
	}
	if d, _ := docOf(t, w.s, pid, "public"); d.tags != "Go Rust" {
		t.Errorf("the public document's tags are %q, want them as written, joined by a space", d.tags)
	}
}

// itoa returns n in decimal.
func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// jsonOf returns v as JSON.
func jsonOf(t testing.TB, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestRedrawUpdatesThePublicDocument: a rerender that stores a post's
// public revision again writes its public document again in the same
// transaction, so the display title search shows follows the page.
func TestRedrawUpdatesThePublicDocument(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, text("Its first sentence. And more words."), app.HowPublish)
	pid := w.row(t, id).id
	exec(t, w.s, `UPDATE search_docs SET title = 'An older title.' WHERE post_id = ? AND audience = 'public'`, pid)
	synctest.Test(t, func(t *testing.T) {
		c := newRerenderJobs(t, w.s, w.renderer)
		queue(t, w.s, c, app.RerenderArgs{Scope: app.RerenderPost, ID: pid})
		runJobs(t, c, 5*time.Second)
	})
	if d, ok := docOf(t, w.s, pid, "public"); !ok || d.title != "Its first sentence." {
		t.Errorf("after the redraw the public document is %+v (%v), want the title %q", d, ok, "Its first sentence.")
	}
}

// TestRedrawUpdatesTheTags: a rerender that stores a post's public
// revision again records its tags again, so the page's link to a tag's
// page, whose key a new renderer may make otherwise, finds the post there.
func TestRedrawUpdatesTheTags(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	id := w.create(t, alice, text("About #می\u200Cخواهم."), app.HowPublish)
	pid := w.row(t, id).id
	exec(t, w.s, `UPDATE post_tags SET tag_key = 'می', written = 'می' WHERE post_id = ?`, pid)
	synctest.Test(t, func(t *testing.T) {
		c := newRerenderJobs(t, w.s, w.renderer)
		queue(t, w.s, c, app.RerenderArgs{Scope: app.RerenderPost, ID: pid})
		runJobs(t, c, 5*time.Second)
	})
	if got := w.tags(t, id); !slices.Equal(got, []string{"میخواهم"}) {
		t.Errorf("after the redraw the post's tags are %q, want %q alone", got, "میخواهم")
	}
}
