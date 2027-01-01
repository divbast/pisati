// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package api_test

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	apidoc "github.com/pisati-platform/pisati/api"
	"github.com/pisati-platform/pisati/internal/api/apigen"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// The documented examples of the two operations that take a body.
const (
	createExample = `{"kind": "post", "title": "A first post", "text": "Hello, #world."}`
	saveExample   = `{"version": 1, "kind": "post", "title": "A first post", "text": "Hello, #world.", "action": "publish"}`
)

// TestEveryOperationHappyPath: each operation, sent its documented
// example, answers what the document says, which the generated types
// decode strictly.
func TestEveryOperationHappyPath(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newWorld(t)
	alice := w.writer("alice")
	tok := w.token(alice, every...)
	blogID := alice.blog.PublicID.String()

	var info apigen.TokenInfo
	wantDecoded(t, "getToken", w.do(request{method: http.MethodGet, target: "/api/v1/token", token: tok}),
		http.StatusOK, &info)
	if info.Name != "script" || !info.AllBlogs || !slices.Equal(info.Scopes, apigen.Scope("").AllValues()) {
		t.Errorf("getToken = %+v", info)
	}
	var blogs apigen.BlogList
	wantDecoded(t, "listBlogs", w.do(request{method: http.MethodGet, target: "/api/v1/blogs", token: tok}),
		http.StatusOK, &blogs)
	if len(blogs.Items) != 1 || string(blogs.Items[0].ID) != blogID || !blogs.Next.Null {
		t.Errorf("listBlogs = %+v", blogs)
	}
	var b apigen.Blog
	wantDecoded(t, "getBlog", w.do(request{method: http.MethodGet, target: "/api/v1/blogs/" + blogID, token: tok}),
		http.StatusOK, &b)
	if b.Name != "alice" || b.URL.String() != webBase+"/alice/" || b.Standing != apigen.BlogStandingNormal {
		t.Errorf("getBlog = %+v", b)
	}

	rec := w.do(request{
		method: http.MethodPost, target: "/api/v1/blogs/" + blogID + "/posts", token: tok,
		body: createExample,
	})
	var made apigen.Post
	wantDecoded(t, "createPost", rec, http.StatusCreated, &made)
	if got, want := rec.Header().Get("Location"), "/api/v1/posts/"+string(made.ID); got != want {
		t.Errorf("createPost: Location %q, want %q", got, want)
	}
	if made.Title != "A first post" || made.State != apigen.StateDraft || made.Version != 1 || !made.URL.Null ||
		string(made.Blog) != blogID {
		t.Errorf("createPost = %+v", made)
	}
	var list apigen.PostList
	wantDecoded(t, "listPosts", w.do(request{
		method: http.MethodGet, target: "/api/v1/blogs/" + blogID + "/posts",
		token: tok,
	}), http.StatusOK, &list)
	if len(list.Items) != 1 || list.Items[0].ID != made.ID {
		t.Errorf("listPosts = %+v", list)
	}
	var got apigen.Post
	wantDecoded(t, "getPost", w.do(request{
		method: http.MethodGet, target: "/api/v1/posts/" + string(made.ID),
		token: tok,
	}), http.StatusOK, &got)
	if got.ID != made.ID || got.Text != "Hello, #world." {
		t.Errorf("getPost = %+v", got)
	}
	var saved apigen.Post
	wantDecoded(t, "savePost", w.do(request{
		method: http.MethodPut, target: "/api/v1/posts/" + string(made.ID),
		token: tok, body: saveExample,
	}), http.StatusOK, &saved)
	if saved.State != apigen.StatePublished || saved.Version != 2 || saved.Published.Null ||
		saved.URL.Value.String() != webBase+"/alice/"+saved.Slug {
		t.Errorf("savePost = %+v", saved)
	}
	rec = w.do(request{method: http.MethodDelete, target: "/api/v1/posts/" + string(made.ID), token: tok})
	wantAPIHeaders(t, "deletePost", rec)
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Errorf("deletePost: %d %q, want 204 and no body", rec.Code, rec.Body.String())
	}
	wantProblem(t, "getPost of the post deleted", w.do(request{
		method: http.MethodGet,
		target: "/api/v1/posts/" + string(made.ID), token: tok,
	}), http.StatusNotFound, "Not found")
}

// TestSaveActions: save changes the working copy alone and says it
// differs from the readers'; publish makes it live; publish with a future
// date schedules it; unpublish makes it a draft.
func TestSaveActions(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newWorld(t)
	alice := w.writer("alice")
	tok := w.token(alice, every...)
	p := w.create(alice, tok, `{"kind": "post", "title": "T", "text": "one", "action": "publish"}`)
	if p.State != apigen.StatePublished || p.Changed {
		t.Fatalf("created published = %+v", p)
	}
	save := func(what, body string) apigen.Post {
		t.Helper()
		var out apigen.Post
		wantDecoded(t, what, w.do(request{
			method: http.MethodPut, target: "/api/v1/posts/" + string(p.ID), token: tok,
			body: body,
		}), http.StatusOK, &out)
		return out
	}
	s := save("save", `{"version": 1, "kind": "post", "title": "T", "text": "two", "action": "save"}`)
	if s.State != apigen.StatePublished || !s.Changed || s.Text != "two" || s.URL.Null {
		t.Errorf("save = %+v, want published, changed, text two", s)
	}
	s = save("publish", `{"version": 2, "kind": "post", "title": "T", "text": "two", "action": "publish"}`)
	if s.State != apigen.StatePublished || s.Changed {
		t.Errorf("publish = %+v, want published, unchanged", s)
	}
	s = save("unpublish", `{"version": 3, "kind": "post", "title": "T", "text": "two", "action": "unpublish"}`)
	if s.State != apigen.StateDraft || !s.URL.Null {
		t.Errorf("unpublish = %+v, want a draft with no address", s)
	}
	future := worldStart.Add(48 * time.Hour).Format(time.RFC3339)
	s = save("schedule", `{"version": 4, "kind": "post", "title": "T", "text": "two", "action": "publish", "date": "`+
		future+`"}`)
	if s.State != apigen.StateScheduled || !s.URL.Null {
		t.Errorf("publish with a future date = %+v, want scheduled with no address", s)
	}
}

// TestStaleSaveCarriesTheVersion: a save on a version the post has moved
// past is 409, with the post's current version.
func TestStaleSaveCarriesTheVersion(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newWorld(t)
	alice := w.writer("alice")
	tok := w.token(alice, every...)
	p := w.create(alice, tok, createExample)
	put := func(body string) *httptest.ResponseRecorder {
		return w.do(request{method: http.MethodPut, target: "/api/v1/posts/" + string(p.ID), token: tok, body: body})
	}
	if rec := put(`{"version": 1, "kind": "post", "title": "T", "text": "mine", "action": "save"}`); rec.Code != 200 {
		t.Fatalf("first save: %d %s", rec.Code, rec.Body.String())
	}
	got := wantProblem(t, "stale save", put(`{"version": 1, "kind": "post", "title": "T", "text": "theirs", "action": "save"}`),
		http.StatusConflict, "The post has changed since that version")
	if v, ok := got.Version.Get(); !ok || v != 2 {
		t.Errorf("stale save: version %v, want 2", got.Version)
	}
}

// TestIdempotencyKey: without a key each call makes a post; with one
// key, the first call makes a post (201) and the second answers it as it
// is (200), whatever its body says, even a value the post's rules refuse;
// another token's call with the same key makes a post of its own.
func TestIdempotencyKey(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newWorld(t)
	alice := w.writer("alice")
	tok := w.token(alice, "create")
	target := "/api/v1/blogs/" + alice.blog.PublicID.String() + "/posts"
	a := w.create(alice, tok, createExample)
	b := w.create(alice, tok, createExample)
	if a.ID == b.ID {
		t.Errorf("two calls with no key made one post, %s", a.ID)
	}
	key := http.Header{"Idempotency-Key": {"sync-" + strconv.Itoa(42)}}
	var first, again apigen.Post
	wantDecoded(t, "first with the key", w.do(request{
		method: http.MethodPost, target: target, token: tok,
		body: `{"kind": "post", "title": "First", "text": "x"}`, header: key,
	}), http.StatusCreated, &first)
	wantDecoded(t, "again with the key", w.do(request{
		method: http.MethodPost, target: target, token: tok,
		body: `{"kind": "post", "title": "Second", "text": "y"}`, header: key,
	}), http.StatusOK, &again)
	if again.ID != first.ID || again.Title != "First" {
		t.Errorf("again with the key = %s %q, want %s \"First\"", again.ID, again.Title, first.ID)
	}
	var same apigen.Post
	wantDecoded(t, "again with the key and the same body", w.do(request{
		method: http.MethodPost, target: target, token: tok,
		body: `{"kind": "post", "title": "First", "text": "x"}`, header: key,
	}), http.StatusOK, &same)
	if same.ID != first.ID {
		t.Errorf("again with the key and the same body = %s, want %s", same.ID, first.ID)
	}
	var refused apigen.Post
	wantDecoded(t, "again with the key and a body its rules refuse", w.do(request{
		method: http.MethodPost, target: target, token: tok,
		body: `{"kind": "post", "title": "Third", "text": "w", "lang": "not a tag"}`, header: key,
	}), http.StatusOK, &refused)
	if refused.ID != first.ID || refused.Title != "First" {
		t.Errorf("again with the key and a body its rules refuse = %s %q, want %s \"First\"", refused.ID, refused.Title,
			first.ID)
	}
	// Another token of the same account, sending the same key, makes a
	// post of its own and never sees the first one.
	var theirs apigen.Post
	wantDecoded(t, "another token with the key", w.do(request{
		method: http.MethodPost, target: target, token: w.token(alice, "create"),
		body: `{"kind": "post", "title": "Theirs", "text": "z"}`, header: key,
	}), http.StatusCreated, &theirs)
	if theirs.ID == first.ID || theirs.Title != "Theirs" {
		t.Errorf("another token with the key = %s %q, want a new post titled Theirs", theirs.ID, theirs.Title)
	}
	var n int
	if err := w.s.DB().QueryRowContext(t.Context(), `SELECT count(*) FROM posts`).Scan(&n); err != nil || n != 4 {
		t.Errorf("posts made: %d, %v; want 4", n, err)
	}
}

// TestDateRoundTrip: a date with a fraction of a second and an offset
// that is not UTC, in a create and in a save, keeps its instant to the
// second, and reads back in UTC.
func TestDateRoundTrip(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newWorld(t)
	alice := w.writer("alice")
	tok := w.token(alice, every...)
	p := w.create(alice, tok, `{"kind": "post", "title": "T", "text": "x", "date": "2026-12-01T09:30:15.75+05:30"}`)
	want := time.Date(2026, 12, 1, 4, 0, 15, 0, time.UTC)
	if !p.Date.Value.Equal(want) || p.Date.Value.Location() != time.UTC {
		t.Errorf("create: date %v, want %v", p.Date.Value, want)
	}
	var s apigen.Post
	wantDecoded(t, "save", w.do(request{
		method: http.MethodPut, target: "/api/v1/posts/" + string(p.ID), token: tok,
		body: `{"version": 1, "kind": "post", "title": "T", "text": "x", "action": "save", ` +
			`"date": "2026-11-30T20:00:59.999-08:00"}`,
	}), http.StatusOK, &s)
	want = time.Date(2026, 12, 1, 4, 0, 59, 0, time.UTC)
	var read apigen.Post
	wantDecoded(t, "read back", w.do(request{
		method: http.MethodGet, target: "/api/v1/posts/" + string(p.ID),
		token: tok,
	}), http.StatusOK, &read)
	for what, got := range map[string]time.Time{"save": s.Date.Value, "read back": read.Date.Value} {
		if !got.Equal(want) || got.Location() != time.UTC {
			t.Errorf("%s: date %v, want %v", what, got, want)
		}
	}
	if !strings.Contains(w.do(request{
		method: http.MethodGet, target: "/api/v1/posts/" + string(p.ID),
		token: tok,
	}).Body.String(), `"date":"2026-12-01T04:00:59Z"`) {
		t.Error("the date is not written in UTC to the second")
	}
}

// TestUnknownFieldRefused: a body with a field the document does not
// name is 400, and changes nothing; a blog in a save among them.
func TestUnknownFieldRefused(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newWorld(t)
	alice := w.writer("alice")
	other := w.writer("other")
	tok := w.token(alice, every...)
	p := w.create(alice, tok, createExample)
	wantProblem(t, "create with evil", w.do(request{
		method: http.MethodPost,
		target: "/api/v1/blogs/" + alice.blog.PublicID.String() + "/posts", token: tok,
		body: `{"kind": "post", "title": "T", "text": "x", "evil": 1}`,
	}), http.StatusBadRequest, "The request is not valid")
	wantProblem(t, "save with a blog", w.do(request{
		method: http.MethodPut, target: "/api/v1/posts/" + string(p.ID),
		token: tok, body: `{"version": 1, "kind": "post", "title": "T", "text": "x", "action": "save", "blog": "` +
			other.blog.PublicID.String() + `"}`,
	}), http.StatusBadRequest, "The request is not valid")
	var read apigen.Post
	wantDecoded(t, "read back", w.do(request{
		method: http.MethodGet, target: "/api/v1/posts/" + string(p.ID),
		token: tok,
	}), http.StatusOK, &read)
	if read.Version != 1 || string(read.Blog) != alice.blog.PublicID.String() {
		t.Errorf("after refused saves the post is %+v", read)
	}
}

// TestBodyTooLarge: a body over 1 MiB is 413, whether its
// Content-Length says so or it comes in chunks.
func TestBodyTooLarge(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newWorld(t)
	alice := w.writer("alice")
	tok := w.token(alice, every...)
	big := `{"kind": "post", "title": "T", "text": "` + strings.Repeat("a", 1<<20) + `"}`
	target := "/api/v1/blogs/" + alice.blog.PublicID.String() + "/posts"
	for _, chunked := range []bool{false, true} {
		wantProblem(t, "chunked "+strconv.FormatBool(chunked), w.do(request{
			method: http.MethodPost, target: target,
			token: tok, body: big, chunked: chunked,
		}), http.StatusRequestEntityTooLarge, "The request is too large")
	}
	// By its Content-Length alone, the body is refused before the token is
	// looked at.
	wantProblem(t, "no token", w.do(request{method: http.MethodPost, target: target, body: big}),
		http.StatusRequestEntityTooLarge, "The request is too large")
}

// TestOpenAPIServedWithoutToken: the document is served as it is
// embedded, with no token; with the API off, it is the missing page.
func TestOpenAPIServedWithoutToken(t *testing.T) {
	t.Parallel()
	w := newLightWorld(t)
	rec := w.do(request{method: http.MethodGet, target: "/api/v1/openapi.yaml"})
	wantAPIHeaders(t, "openapi.yaml", rec)
	if rec.Code != http.StatusOK || rec.Body.String() != string(apidoc.Document()) {
		t.Errorf("openapi.yaml: %d, %d bytes, want 200 and the document", rec.Code, rec.Body.Len())
	}
	if got := rec.Header().Get("Content-Type"); got != "application/yaml" {
		t.Errorf("openapi.yaml: Content-Type %q, want application/yaml", got)
	}
	if _, err := w.settings.ChangeSite(t.Context(), site.ModeMulti, func(s *site.Settings) error {
		s.API = site.Off
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"/api/v1/openapi.yaml", "/api/v1/token", "/api/v1"} {
		rec := w.do(request{method: http.MethodGet, target: target})
		if rec.Code != http.StatusNotFound || rec.Body.String() != missingPage {
			t.Errorf("%s with the API off: %d %q, want the missing page", target, rec.Code, rec.Body.String())
		}
	}
}
