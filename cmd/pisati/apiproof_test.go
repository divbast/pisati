// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	apidoc "github.com/pisati-platform/pisati/api"
	"github.com/pisati-platform/pisati/internal/api"
	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/apitoken"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/testtier"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// The proofs here run every operation of the API through the whole chain
// pisati serve puts in front of it, on a site of their own.

// apiPaths is each operation of the API, by its operationId: its method,
// its path under api.Prefix, with {blog} or {post} for the blog or post
// it names, and its act, as testdata/may.txt of apitoken spells it.
// apiOperations fails on an operation of the document that is not here;
// a row with the wrong path or act fails TestScopeTable.
var apiPaths = map[string]struct{ method, at, act string }{
	"getToken":   {http.MethodGet, "/token", "self"},
	"listBlogs":  {http.MethodGet, "/blogs", "read"},
	"getBlog":    {http.MethodGet, "/blogs/{blog}", "read"},
	"listPosts":  {http.MethodGet, "/blogs/{blog}/posts", "read"},
	"createPost": {http.MethodPost, "/blogs/{blog}/posts", "create"},
	"getPost":    {http.MethodGet, "/posts/{post}", "read"},
	"savePost":   {http.MethodPut, "/posts/{post}", "update"},
	"deletePost": {http.MethodDelete, "/posts/{post}", "delete"},
}

// apiOperation is one operation of the API: its operationId, method and
// path under api.Prefix; what its path names, "blog", "post" or "" for
// nothing; and its act.
type apiOperation struct {
	name, method, at string
	names, act       string
}

// operationID finds each operation's name in the API's document.
var operationID = regexp.MustCompile(`(?m)^\s+operationId:\s*(\S+)\s*$`)

// apiOperations returns every operation of the API's document, which the
// generated server is generated from, in the document's order, failing
// the test for one apiPaths has no row for.
func apiOperations(t *testing.T) []apiOperation {
	t.Helper()
	var ops []apiOperation
	for _, m := range operationID.FindAllSubmatch(apidoc.Document(), -1) {
		name := string(m[1])
		row, ok := apiPaths[name]
		if !ok {
			t.Fatalf("the operation %s has no row in apiPaths, so no proof calls it", name)
		}
		op := apiOperation{name: name, method: row.method, at: row.at, act: row.act}
		for _, n := range []string{"blog", "post"} {
			if strings.Contains(row.at, "{"+n+"}") {
				op.names = n
			}
		}
		ops = append(ops, op)
	}
	if len(ops) != len(apiPaths) {
		t.Fatalf("apiPaths has %d rows, but the document %d operations", len(apiPaths), len(ops))
	}
	return ops
}

// on returns op's path under no prefix, naming id.
func (op apiOperation) on(id string) string {
	return strings.NewReplacer("{blog}", id, "{post}", id).Replace(op.at)
}

// path returns op's address on the site, naming id.
func (op apiOperation) path(id string) string {
	return api.Prefix + op.on(id)
}

// writes reports whether op changes anything.
func (op apiOperation) writes() bool {
	return op.method != http.MethodGet
}

// success returns the status op answers with when it is done.
func (op apiOperation) success() int {
	switch op.method {
	case http.MethodPost:
		return http.StatusCreated
	case http.MethodDelete:
		return http.StatusNoContent
	}
	return http.StatusOK
}

// The bodies the proofs send: a new post's, and a save of a post at its
// first version.
const (
	createBody = `{"kind": "post", "title": "T", "text": "x"}`
	saveBody   = `{"version": 1, "kind": "post", "title": "T", "text": "y", "action": "save"}`
)

// body returns the body a call of op sends.
func (op apiOperation) body() string {
	switch op.method {
	case http.MethodPost:
		if op.act == "draft" {
			return `{"kind":"post","title":"T","text":"x","action":"save"}`
		}
		return `{"kind":"post","title":"T","text":"x","action":"publish"}`
	case http.MethodPut:
		return saveBody
	}
	return ""
}

// apiBlog and apiPost are what the proofs read of a blog and a post the
// API answers with.
type (
	apiBlog struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	apiPost struct {
		ID   string `json:"id"`
		Blog string `json:"blog"`
	}
)

// apiList is a page of a list the API answers with.
type apiList[T any] struct {
	Items []T `json:"items"`
}

// everything is a token's form that may do everything to every blog of
// its account.
func everything() app.TokenRequest {
	return app.TokenRequest{
		Name: "script", Scopes: []string{"read", "create", "update", "delete"}, AllBlogs: true,
		Life: "90",
	}
}

// proof is a site whose pisati serve the test calls, each request from
// an address of its own, through the proxy the test is, so that no
// limiter by address refuses one.
type proof struct {
	t *testing.T
	s *site
	v *serving
	n int
	// owner owns the site, and has set up how it signs in, so the site
	// is set up.
	owner account.Account
}

// newProof returns a proof of a site that a first pisati serve has made
// the data keys of, and its owner olga set up, where an account may have
// three blogs, with no serve running.
func newProof(t *testing.T) *proof {
	t.Helper()
	s := newAPISite(t)
	s.env["PISATI_SERVER_TRUSTED_PROXIES"] = "127.0.0.1/32"
	owner := makeAccount(t, s, "olga", account.RoleOwner, account.StateActive)
	execIn(t, s.state, `UPDATE users SET enrolled_at = 1 WHERE id = ?`, owner.ID)
	s.mustRun(t, "settings", "set", "blogs-per-account", "3")
	return &proof{t: t, s: s, owner: owner}
}

// serve starts pisati serve.
func (p *proof) serve() {
	p.t.Helper()
	p.v = p.s.serve(p.t)
}

// do sends c, from an address of its own.
func (p *proof) do(c apiCall) answer {
	p.t.Helper()
	p.n++
	h := maps.Clone(c.header)
	if h == nil {
		h = map[string]string{}
	}
	h["X-Forwarded-For"] = fmt.Sprintf("10.2.%d.%d", p.n/250, p.n%250+1)
	c.header = h
	return call(p.t, p.s, c)
}

// api calls op with token, on the blog or post id, with op's body.
func (p *proof) api(op apiOperation, token, id string) answer {
	p.t.Helper()
	c := apiCall{method: op.method, path: op.path(id), body: op.body(), header: map[string]string{}}
	if token != "" {
		c.header["Authorization"] = "Bearer " + token
	}
	if c.body != "" {
		c.header["Content-Type"] = "application/json"
	}
	return p.do(c)
}

// page sends a browser's request of method for path with cookie, with
// the form's body, which is "" for none.
func (p *proof) page(method, path string, cookie *http.Cookie, form url.Values) answer {
	p.t.Helper()
	c := apiCall{method: method, path: path, cookie: cookie, header: map[string]string{"Sec-Fetch-Site": "same-origin"}}
	if form != nil {
		c.body, c.header["Content-Type"] = form.Encode(), "application/x-www-form-urlencoded"
	}
	return p.do(c)
}

// makeBlogs makes each blog names names, through the website with
// cookie, and returns their public IDs by name, as the API lists them
// with token, which reaches every blog of the account.
func (p *proof) makeBlogs(cookie *http.Cookie, token string, names ...string) map[string]string {
	p.t.Helper()
	for _, name := range names {
		if a := p.page(http.MethodPost, "/blogs", cookie, url.Values{"blog-name": {name}}); a.status != http.StatusOK {
			p.t.Fatalf("making the blog %s: %d", name, a.status)
		}
	}
	a := p.do(apiCall{method: http.MethodGet, path: api.Prefix + "/blogs", header: map[string]string{
		"Authorization": "Bearer " + token,
	}})
	var list apiList[apiBlog]
	if err := json.Unmarshal([]byte(a.body), &list); a.status != http.StatusOK || err != nil {
		p.t.Fatalf("listBlogs: %d %s: %v", a.status, a.body, err)
	}
	ids := map[string]string{}
	for _, b := range list.Items {
		ids[b.Name] = b.ID
	}
	for _, name := range names {
		if ids[name] == "" {
			p.t.Fatalf("the blog %s is not among the account's, %v", name, ids)
		}
	}
	return ids
}

// create makes a post in the blog with token, through the API, and
// returns its public ID.
func (p *proof) create(token, blog string) string {
	p.t.Helper()
	a := p.do(apiCall{
		method: http.MethodPost, path: api.Prefix + "/blogs/" + blog + "/posts", body: createBody,
		header: map[string]string{"Authorization": "Bearer " + token, "Content-Type": "application/json"},
	})
	var made apiPost
	if err := json.Unmarshal([]byte(a.body), &made); a.status != http.StatusCreated || err != nil {
		p.t.Fatalf("createPost: %d %s: %v", a.status, a.body, err)
	}
	return made.ID
}

// publicIDOfText returns id, the text of a public ID, as one.
func publicIDOfText(t *testing.T, id string) account.PublicID {
	t.Helper()
	p, ok := account.ParsePublicID(id)
	if !ok {
		t.Fatalf("%q is no public ID", id)
	}
	return p
}

// scopeSet is a set of scopes a token may have: its letters, as
// testdata/may.txt of apitoken spells them, and its scopes, as a token's
// form names them.
type scopeSet struct {
	letters string
	scopes  []string
}

// scopeSets returns every set of scopes a token may have: the 31 that
// hold at least one.
func scopeSets() []scopeSet {
	names := []string{"read", "create", "update", "delete", "draft"}
	var sets []scopeSet
	for mask := 1; mask < 1<<len(names); mask++ {
		letters := []byte("-----")
		var scopes []string
		for i, n := range names {
			if mask&(1<<i) != 0 {
				letters[i] = "rcudf"[i]
				scopes = append(scopes, n)
			}
		}
		sets = append(sets, scopeSet{letters: string(letters), scopes: scopes})
	}
	return sets
}

// mayKey is a line of testdata/may.txt but its answer: an act, a set of
// scopes and what is acted on.
type mayKey struct{ act, scopes, on string }

// readMay returns the answers of apitoken's testdata/may.txt, by their
// act, scopes and what is acted on.
func readMay(t *testing.T) map[mayKey]string {
	t.Helper()
	b := readFile(t, filepath.Join("..", "..", "internal", "core", "apitoken", "testdata", "may.txt"))
	out := map[mayKey]string{}
	for line := range strings.Lines(string(b)) {
		f := strings.Fields(line)
		if len(f) == 0 || strings.HasPrefix(f[0], "#") {
			continue
		}
		if len(f) != 4 {
			t.Fatalf("may.txt: the line %q is not four fields", line)
		}
		out[mayKey{f[0], f[1], f[2]}] = f[3]
	}
	return out
}

// statusOf returns the status op answers with when may.txt's answer is
// verdict.
func statusOf(t *testing.T, op apiOperation, verdict string) int {
	t.Helper()
	switch verdict {
	case "allowed":
		return op.success()
	case "no-scope":
		return http.StatusForbidden
	case "out-of-reach":
		return http.StatusNotFound
	}
	t.Fatalf("may.txt answers %q for a call of %s", verdict, op.name)
	return 0
}

// writtenQueries read every row a write of a post can change, and the
// jobs it can queue.
var writtenQueries = []string{
	`SELECT * FROM blogs ORDER BY id`,
	`SELECT * FROM posts ORDER BY id`,
	`SELECT * FROM revisions ORDER BY id`,
	`SELECT * FROM post_slugs ORDER BY blog_id, slug`,
	`SELECT * FROM post_tags ORDER BY post_id, tag_key`,
	// A job's state moves as it runs, so only what was queued.
	`SELECT kind, args FROM river_job ORDER BY id`,
}

// written returns, as text, every row of db a write of a post can change.
func written(t *testing.T, db *store.Store) string {
	t.Helper()
	var out strings.Builder
	for _, q := range writtenQueries {
		for _, row := range rowsOf(t, db, q) {
			fmt.Fprintln(&out, row)
		}
	}
	return out.String()
}

// rowsOf returns each row q reads from db, as its columns' values by
// their names.
func rowsOf(t *testing.T, db *store.Store, q string, args ...any) []map[string]any {
	t.Helper()
	rows, err := db.DB().QueryContext(t.Context(), q, args...)
	if err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	defer func() {
		if err := rows.Close(); err != nil {
			t.Error(err)
		}
	}()
	cols, err := rows.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			t.Fatal(err)
		}
		row := map[string]any{}
		for i, c := range cols {
			row[c] = vals[i]
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// openStore opens the database at state beside the running pisati
// serve, until the test ends.
func openStore(t *testing.T, state string) *store.Store {
	t.Helper()
	db, err := store.Open(t.Context(), store.DatabasePath(stateDir(t, state)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return db
}

// TestScopeTable: every operation, by each of the 31 sets of scopes a
// token may have, on a blog the token reaches, one of its account's it
// does not, and another account's, answers as apitoken's testdata/may.txt
// says: done, 403 without the scope, whatever the blog, and 404 for a
// blog out of reach and another account's alike. A refused write changes
// nothing in the database; a list holds only the blogs and posts the
// token reaches.
func TestScopeTable(t *testing.T) {
	testtier.Slow(t)
	// Each half fits under the account's limit of 25 live tokens.
	for sets := range slices.Chunk(scopeSets(), 16) {
		t.Run(sets[0].letters, func(t *testing.T) { checkScopeTable(t, sets) })
	}
}

func checkScopeTable(t *testing.T, sets []scopeSet) {
	p := newProof(t)
	alice := makeAccount(t, p.s, "alice", account.RoleUser, account.StateActive)
	bob := makeAccount(t, p.s, "bob", account.RoleUser, account.StateActive)
	var aliceCookie, bobCookie *http.Cookie
	var aliceAll, bobAll string
	withTokenDesk(t, p.s, alice, func(d tokenDesk) { aliceCookie, aliceAll = d.cookie, d.make(everything()) })
	withTokenDesk(t, p.s, bob, func(d tokenDesk) { bobCookie, bobAll = d.cookie, d.make(everything()) })
	p.serve()
	aliceBlogs := p.makeBlogs(aliceCookie, aliceAll, "alice-in", "alice-out")
	blogs := map[string]string{
		"in": aliceBlogs["alice-in"], "out": aliceBlogs["alice-out"],
		"other": p.makeBlogs(bobCookie, bobAll, "bob-blog")["bob-blog"],
	}
	// A token of every blog of alice's lists hers alone.
	if listed := p.makeBlogs(aliceCookie, aliceAll); len(listed) != 2 || listed["bob-blog"] != "" {
		t.Errorf("alice's token of every blog lists %v, want her two blogs alone", listed)
	}
	tokens := map[string]string{}
	withTokenDesk(t, p.s, alice, func(d tokenDesk) {
		for _, set := range sets {
			tokens[set.letters] = d.make(app.TokenRequest{
				Name: "script " + set.letters, Scopes: set.scopes, Blogs: []account.PublicID{publicIDOfText(t, blogs["in"])},
				Life: "90",
			})
		}
	})
	posts := map[string]string{
		"in": p.create(aliceAll, blogs["in"]), "out": p.create(aliceAll, blogs["out"]),
		"other": p.create(bobAll, blogs["other"]),
	}
	may := readMay(t)
	db := openStore(t, p.s.state)
	calls := 0
	ops := apiOperations(t)
	for _, op := range ops {
		if op.name == "createPost" {
			op.act = "draft"
			ops = append(ops, op)
		}
	}
	for _, op := range ops {
		for _, set := range sets {
			targets := []string{"in", "out", "other"}
			if op.names == "" {
				targets = []string{"any"}
			}
			for _, where := range targets {
				on := where
				if where == "other" {
					// Another account's blog is out of the token's reach.
					on = "out"
				}
				verdict, ok := may[mayKey{op.act, set.letters, on}]
				if !ok {
					t.Fatalf("may.txt has no line for %s %s %s", op.act, set.letters, on)
				}
				want := statusOf(t, op, verdict)
				id := blogs[where]
				if op.names == "post" {
					id = posts[where]
					if op.writes() && want == op.success() {
						// Saved or deleted, a post of its own.
						id = p.create(aliceAll, blogs["in"])
					}
				}
				refusedWrite := op.writes() && want != op.success()
				var before string
				if refusedWrite {
					before = written(t, db)
				}
				what := fmt.Sprintf("%s (%s) with %s on %s", op.name, op.act, set.letters, where)
				a := p.api(op, tokens[set.letters], id)
				calls++
				if a.status != want {
					t.Errorf("%s: %d %s, want %d", what, a.status, a.body, want)
				}
				if want >= http.StatusBadRequest {
					wantProblemAnswer(t, what, a, want)
				}
				if refusedWrite && written(t, db) != before {
					t.Errorf("%s: refused, but the database changed", what)
				}
				if a.status == http.StatusOK {
					wantOnlyReached(t, what, op, a, blogs["in"], posts["in"])
				}
			}
		}
		if op.names == "" {
			continue
		}
		// A token of every blog of alice's reaches none of bob's: only the
		// account's own blogs and posts are looked at.
		id := blogs["other"]
		if op.names == "post" {
			id = posts["other"]
		}
		what := op.name + " with a token of every blog on another account's"
		before := written(t, db)
		wantProblemAnswer(t, what, p.api(op, aliceAll, id), http.StatusNotFound)
		if written(t, db) != before {
			t.Errorf("%s: refused, but the database changed", what)
		}
	}
	if calls == 0 {
		t.Fatal("no operation was called")
	}
}

// wantOnlyReached fails the test unless a, op's answer, lists only the
// blog in and its posts, the post post among them, when op is a list.
func wantOnlyReached(t *testing.T, what string, op apiOperation, a answer, in, post string) {
	t.Helper()
	switch op.name {
	case "listBlogs":
		var list apiList[apiBlog]
		if err := json.Unmarshal([]byte(a.body), &list); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if len(list.Items) != 1 || list.Items[0].ID != in {
			t.Errorf("%s: lists %+v, want the one blog the token reaches", what, list.Items)
		}
	case "listPosts":
		var list apiList[apiPost]
		if err := json.Unmarshal([]byte(a.body), &list); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if !slices.ContainsFunc(list.Items, func(p apiPost) bool { return p.ID == post }) {
			t.Errorf("%s: lists %+v, without the post %s", what, list.Items, post)
		}
		for _, item := range list.Items {
			if item.Blog != in {
				t.Errorf("%s: lists the post %s of the blog %s", what, item.ID, item.Blog)
			}
		}
	}
}

// newSecretText returns a token no site made, drawn now, as a program
// sends one.
func newSecretText(t *testing.T) string {
	t.Helper()
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	s, err := apitoken.NewSecret(b)
	if err != nil {
		t.Fatal(err)
	}
	return s.Reveal()
}

// TestTokenLife: on every operation, a token that has expired, one
// revoked, one ended by the operator's reset of its account, one whose
// account is turned off and one whose account is deleted are each
// answered 401 with the same bytes as a token no site made; with the
// blog suspended, a live token reads it and deletes its posts, as its
// writer may on the website, but creates and saves nothing, 409; and with
// the API off, every operation is the site's missing page.
func TestTokenLife(t *testing.T) {
	testtier.Slow(t)
	p := newProof(t)
	alice := makeAccount(t, p.s, "alice", account.RoleUser, account.StateActive)
	dead := map[string]string{"unknown": newSecretText(t)}
	// Made 91 days ago for 90 days.
	p.s.clock = func() time.Time { return time.Now().Add(-91 * 24 * time.Hour) }
	withTokenDesk(t, p.s, alice, func(d tokenDesk) { dead["expired"] = d.make(everything()) })
	p.s.clock = nil
	var cookie *http.Cookie
	var live string
	withTokenDesk(t, p.s, alice, func(d tokenDesk) {
		cookie, live = d.cookie, d.make(everything())
		doomed := everything()
		doomed.Name = "doomed"
		dead["revoked"] = d.make(doomed)
		d.revoke("doomed")
	})
	for why, name := range map[string]string{"reset": "rita", "turned off": "otto", "deleted": "dora"} {
		withTokenDesk(t, p.s, makeAccount(t, p.s, name, account.RoleUser, account.StateActive), func(d tokenDesk) {
			dead[why] = d.make(everything())
		})
	}
	p.s.mustRun(t, "user", "reset", "rita", "--now", "--methods")
	p.s.mustRun(t, "user", "disable", "otto")
	p.s.mustRun(t, "user", "delete", "dora")
	p.serve()
	blog := p.makeBlogs(cookie, live, "alice")["alice"]
	post := p.create(live, blog)
	targets := map[string]string{"": "", "blog": blog, "post": post}

	var first answer
	for _, op := range apiOperations(t) {
		for _, why := range slices.Sorted(maps.Keys(dead)) {
			what := fmt.Sprintf("%s with a token %s", op.name, why)
			a := p.api(op, dead[why], targets[op.names])
			wantProblemAnswer(t, what, a, http.StatusUnauthorized)
			if first.status == 0 {
				first = a
				continue
			}
			sameServed(t, what, a, first)
		}
	}

	// A suspended blog's writer still deletes its posts, as on the
	// website: a post of its own, so that the others still read.
	doomed := p.create(live, blog)
	execIn(t, p.s.state, `UPDATE blogs SET standing = 'suspended' WHERE public_id = ?`, blog)
	for _, op := range apiOperations(t) {
		what := op.name + " on a suspended blog"
		id := targets[op.names]
		switch {
		case !op.writes():
			if a := p.api(op, live, id); a.status != http.StatusOK {
				t.Errorf("%s: %d %s, want 200", what, a.status, a.body)
			}
		case op.method == http.MethodDelete:
			if a := p.api(op, live, doomed); a.status != http.StatusNoContent {
				t.Errorf("%s: %d %s, want 204", what, a.status, a.body)
			}
		default:
			a := p.api(op, live, id)
			wantProblemAnswer(t, what, a, http.StatusConflict)
			wantTitle(t, what, a, msg.ProblemSuspended(msg.English))
		}
	}

	p.s.mustRun(t, "settings", "set", "api", "off")
	for _, op := range apiOperations(t) {
		what := op.name + " with the API off"
		browser := map[string]string{"Sec-Fetch-Site": "same-origin", "Authorization": "Bearer " + live}
		got := p.do(apiCall{method: op.method, path: op.path(targets[op.names]), header: browser})
		want := p.do(apiCall{method: op.method, path: "/.missing", header: browser})
		if got.status != http.StatusNotFound && got.status != http.StatusMethodNotAllowed {
			t.Errorf("%s: %d, want a missing page's 404 or 405", what, got.status)
		}
		sameServed(t, what, got, want)
	}
}

// wantTitle fails the test unless a is a problem titled title.
func wantTitle(t *testing.T, what string, a answer, title string) {
	t.Helper()
	var p struct {
		Title string `json:"title"`
	}
	if err := json.Unmarshal([]byte(a.body), &p); err != nil || p.Title != title {
		t.Errorf("%s: titled %q (%v), want %q", what, p.Title, err, title)
	}
}

// TestOneNotFound: every operation that names a blog or a post answers
// another account's, one out of the token's reach and one that does not
// exist with the same bytes; and so does a token of every blog, on
// another account's and on none.
func TestOneNotFound(t *testing.T) {
	testtier.Slow(t)
	p := newProof(t)
	alice := makeAccount(t, p.s, "alice", account.RoleUser, account.StateActive)
	bob := makeAccount(t, p.s, "bob", account.RoleUser, account.StateActive)
	var aliceCookie, bobCookie *http.Cookie
	var aliceAll, bobAll string
	withTokenDesk(t, p.s, alice, func(d tokenDesk) { aliceCookie, aliceAll = d.cookie, d.make(everything()) })
	withTokenDesk(t, p.s, bob, func(d tokenDesk) { bobCookie, bobAll = d.cookie, d.make(everything()) })
	p.serve()
	aliceBlogs := p.makeBlogs(aliceCookie, aliceAll, "alice-in", "alice-out")
	other := p.makeBlogs(bobCookie, bobAll, "bob-blog")["bob-blog"]
	var reaching string
	withTokenDesk(t, p.s, alice, func(d tokenDesk) {
		r := everything()
		r.AllBlogs, r.Blogs = false, []account.PublicID{publicIDOfText(t, aliceBlogs["alice-in"])}
		reaching = d.make(r)
	})
	targets := map[string][]string{
		"blog": {other, aliceBlogs["alice-out"], someID},
		"post": {p.create(bobAll, other), p.create(aliceAll, aliceBlogs["alice-out"]), someID},
	}
	for _, op := range apiOperations(t) {
		if op.names == "" {
			continue
		}
		var first answer
		ids := targets[op.names]
		for i, c := range []struct{ token, id string }{
			{reaching, ids[0]}, {reaching, ids[1]}, {reaching, ids[2]}, {aliceAll, ids[0]}, {aliceAll, ids[2]},
		} {
			what := fmt.Sprintf("%s on %s %d", op.name, op.names, i)
			a := p.api(op, c.token, c.id)
			wantProblemAnswer(t, what, a, http.StatusNotFound)
			if i == 0 {
				first = a
				continue
			}
			sameServed(t, what, a, first)
		}
	}
}

// TestNoCORS: OPTIONS from another origin, asking for each method, on
// every route of the API, is answered with no Access-Control header.
func TestNoCORS(t *testing.T) {
	testtier.Slow(t)
	p := newProof(t)
	p.serve()
	for _, r := range apiRoutes(t) {
		for _, m := range []string{r.method, http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete} {
			a := p.do(apiCall{method: http.MethodOptions, path: r.path, header: map[string]string{
				"Origin": "https://elsewhere.example", "Access-Control-Request-Method": m,
				"Access-Control-Request-Headers": "authorization, content-type",
			}})
			for name := range a.header {
				if strings.HasPrefix(name, "Access-Control-") {
					t.Errorf("OPTIONS %s asking for %s: the answer carries %s", r.path, m, name)
				}
			}
			wantAPIAnswer(t, "OPTIONS "+r.path, a)
		}
	}
}

// TestAPIAndWebsiteAgree: a post published through the API and one
// published through the pad, from the same input, each in a blog made
// alike, are stored alike in every column but their IDs and times, and
// queue the same jobs of a site that neither federates nor sends mail.
func TestAPIAndWebsiteAgree(t *testing.T) {
	testtier.Slow(t)
	p := newProof(t)
	alice := makeAccount(t, p.s, "alice", account.RoleUser, account.StateActive)
	var cookie *http.Cookie
	var token string
	withTokenDesk(t, p.s, alice, func(d tokenDesk) { cookie, token = d.cookie, d.make(everything()) })
	p.serve()
	blogs := p.makeBlogs(cookie, token, "by-api", "by-pad")
	db := openStore(t, p.s.state)
	const title, text = "Same input", "Some *text*, and a [link](https://example.org)."

	jobsFrom := lastJob(t, db)
	a := p.do(apiCall{
		method: http.MethodPost, path: api.Prefix + "/blogs/" + blogs["by-api"] + "/posts",
		body: `{"kind": "post", "title": "` + title + `", "text": "` + text + `", "lang": "fr", "dir": "auto", ` +
			`"font": "serif", "action": "publish"}`,
		header: map[string]string{"Authorization": "Bearer " + token, "Content-Type": "application/json"},
	})
	var byAPI apiPost
	if err := json.Unmarshal([]byte(a.body), &byAPI); a.status != http.StatusCreated || err != nil {
		t.Fatalf("createPost: %d %s: %v", a.status, a.body, err)
	}
	apiJobs := jobsSince(t, db, jobsFrom)

	var key [16]byte
	if _, err := rand.Read(key[:]); err != nil {
		t.Fatal(err)
	}
	jobsFrom = lastJob(t, db)
	if a := p.page(http.MethodPost, "/blogs/"+blogs["by-pad"]+"/write", cookie, url.Values{
		"post-title": {title}, "text": {text}, "kind": {"post"}, "font": {"serif"}, "dir": {"auto"}, "lang": {"fr"},
		"slug": {""}, "date": {""}, "menu": {""}, "blog": {""}, "draft": {hex.EncodeToString(key[:])},
		"do": {"publish"},
	}); a.status != http.StatusOK {
		t.Fatalf("the pad: %d %s", a.status, a.body)
	}
	padJobs := jobsSince(t, db, jobsFrom)
	var byPad string
	if err := db.DB().QueryRowContext(t.Context(), `SELECT p.public_id FROM posts p JOIN blogs b ON b.id = p.blog_id
		WHERE b.public_id = ?`, blogs["by-pad"]).Scan(&byPad); err != nil {
		t.Fatal(err)
	}

	got, want := storedOf(t, db, byPad), storedOf(t, db, byAPI.ID)
	if got != want {
		t.Errorf("the pad's post is stored as\n%s\nthe API's as\n%s", got, want)
	}
	if len(apiJobs) == 0 {
		t.Error("the API's post queued no job, so the test proves nothing of the jobs")
	}
	if !slices.Equal(padJobs, apiJobs) {
		t.Errorf("the pad's post queued %q, the API's %q", padJobs, apiJobs)
	}
}

// storedOf returns, as text, every row stored of the post id, in every
// column but those of IDs and times.
func storedOf(t *testing.T, db *store.Store, id string) string {
	t.Helper()
	var row int64
	if err := db.DB().QueryRowContext(t.Context(), `SELECT id FROM posts WHERE public_id = ?`, id).Scan(&row); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	for _, q := range []string{
		`SELECT * FROM posts WHERE id = ?`,
		`SELECT * FROM revisions WHERE post_id = ? ORDER BY number, role`,
		`SELECT * FROM post_slugs WHERE post_id = ? ORDER BY slug`,
		`SELECT * FROM post_tags WHERE post_id = ? ORDER BY tag_key`,
	} {
		for _, r := range rowsOf(t, db, q, row) {
			for _, col := range slices.Sorted(maps.Keys(r)) {
				// create_key is the send-once key, an ID: the pad's draft
				// key, which the API has no field for.
				if col == "id" || strings.HasSuffix(col, "_id") || strings.HasSuffix(col, "_at") || col == "create_key" {
					continue
				}
				fmt.Fprintf(&out, "%s=%v ", col, r[col])
			}
			out.WriteString("\n")
		}
	}
	return out.String()
}

// lastJob returns the ID of the last job queued in db, 0 for none.
func lastJob(t *testing.T, db *store.Store) int64 {
	t.Helper()
	var id sql.NullInt64
	if err := db.DB().QueryRowContext(t.Context(), `SELECT max(id) FROM river_job`).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id.Int64
}

// jobsSince returns the kind of each job queued in db after the job
// from, in the order they were queued.
func jobsSince(t *testing.T, db *store.Store, from int64) []string {
	t.Helper()
	var kinds []string
	for _, r := range rowsOf(t, db, `SELECT kind FROM river_job WHERE id > ? ORDER BY id`, from) {
		kinds = append(kinds, fmt.Sprint(r["kind"]))
	}
	return kinds
}

// needles returns the spellings of token searched for: the token as a
// program sends it, its 43 characters alone, and its digest in hex and
// in each base64.
func needles(t *testing.T, token string) map[string]string {
	t.Helper()
	secret, ok := apitoken.ParseSecret(token)
	if !ok {
		t.Fatal("the token does not read back")
	}
	d := secret.Digest()
	look := digestForms(d)
	look["the token"] = token
	look["its 43 characters"] = strings.TrimPrefix(token, apitoken.Prefix)
	return look
}

func digestForms(d [32]byte) map[string]string {
	return map[string]string{
		"its digest in hex":           hex.EncodeToString(d[:]),
		"its digest in upper hex":     strings.ToUpper(hex.EncodeToString(d[:])),
		"its digest in base64":        base64.StdEncoding.EncodeToString(d[:]),
		"its digest in raw base64":    base64.RawStdEncoding.EncodeToString(d[:]),
		"its digest in base64url":     base64.URLEncoding.EncodeToString(d[:]),
		"its digest in raw base64url": base64.RawURLEncoding.EncodeToString(d[:]),
	}
}

// found returns the names of the needles text holds.
func found(text string, needles map[string]string) []string {
	var in []string
	for name, n := range needles {
		if strings.Contains(text, n) {
			in = append(in, name)
		}
	}
	slices.Sort(in)
	return in
}

// panelLink is a link to a page of the account or the admin panel.
var panelLink = regexp.MustCompile(`href="(/(?:account|admin)(?:[/?][^"#]*)?)"`)

// TestTokenNeverShown: a token made and used on every operation, and once
// refused, is in no log line, the access
// log among them, in no trace or metric, in no file of the account's
// export, and on no page of the account or the admin panel: neither the
// token, nor its 43 characters, nor its digest in hex or base64.
func TestTokenNeverShown(t *testing.T) {
	testtier.Slow(t)
	collector := &otlpCollector{}
	srv := httptest.NewServer(collector)
	t.Cleanup(srv.Close)
	p := newProof(t)
	p.s.env["PISATI_TELEMETRY_OTLP_ENDPOINT"] = srv.URL
	p.s.env["PISATI_LOG_LEVEL"] = "debug"
	olga := p.owner
	var cookie *http.Cookie
	var token string
	withTokenDesk(t, p.s, olga, func(d tokenDesk) { cookie, token = d.cookie, d.make(everything()) })
	look := needles(t, token)
	// The search finds each spelling, so a 0 below means none is there.
	for name, n := range look {
		if got := found("planted: "+n+"\n", look); !slices.Contains(got, name) {
			t.Fatalf("the search does not find %s on a planted line", name)
		}
	}

	p.serve()
	blog := p.makeBlogs(cookie, token, "olga")["olga"]
	for _, op := range apiOperations(t) {
		id := blog
		if op.names == "post" {
			id = p.create(token, blog)
		}
		if a := p.api(op, token, id); a.status != op.success() {
			t.Errorf("%s: %d %s, want %d", op.name, a.status, a.body, op.success())
		}
	}
	wantProblemAnswer(t, "a token in a header of another shape", p.do(apiCall{
		method: http.MethodGet, path: api.Prefix + "/token", header: map[string]string{"Authorization": "bearer " + token},
	}), http.StatusUnauthorized)

	checkOutputs(p, cookie, collector, look, api.Prefix+"/token")
}

func checkOutputs(p *proof, cookie *http.Cookie, collector *otlpCollector, look map[string]string, route string) {
	p.t.Helper()
	t := p.t
	where := map[string]string{"/metrics": scrapeMetrics(t, p.s)}
	exported := p.page(http.MethodPost, "/account/export", cookie, url.Values{})
	files, err := zip.NewReader(bytes.NewReader([]byte(exported.body)), int64(len(exported.body)))
	if exported.status != http.StatusOK || err != nil {
		t.Fatalf("the export: %d: %v", exported.status, err)
	}
	for _, f := range files.File {
		where["the export's "+f.Name] = readZipped(t, f)
	}
	if _, ok := where["the export's account.json"]; !ok {
		t.Error("the export holds no account.json")
	}
	maps.Copy(where, crawl(p, cookie))
	for _, page := range []string{"/account", "/account/tokens", "/admin"} {
		if _, ok := where[page]; !ok {
			t.Errorf("the page %s was not read", page)
		}
	}
	if code := p.v.stop(); code != 0 {
		t.Fatalf("serve exited %d", code)
	}
	where["the log"] = p.v.stdout.String() + p.v.stderr.String()
	traces, exports := collector.sent()
	if exports == 0 {
		t.Fatal("serve sent no traces, so the test proves nothing of them")
	}
	where["the traces"] = traces
	// Each holds the calls, so a 0 below is not of a record of something
	// else.
	for _, name := range []string{"the log", "the traces"} {
		if !strings.Contains(where[name], route) {
			t.Fatalf("%s holds no call of %s, so the test proves nothing of it", name, route)
		}
	}
	for name, text := range where {
		if in := found(text, look); len(in) != 0 {
			t.Errorf("%s holds %s", name, strings.Join(in, ", "))
		}
	}
}

// readZipped returns the text of f.
func readZipped(t *testing.T, f *zip.File) string {
	t.Helper()
	r, err := f.Open()
	if err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(io.LimitReader(r, 1<<20))
	if err := errors.Join(err, r.Close()); err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// crawl reads every page of the account and the admin panel a link
// reaches from /account and /admin, with cookie, and returns each body,
// with its headers, by its path.
func crawl(p *proof, cookie *http.Cookie) map[string]string {
	p.t.Helper()
	const most = 400
	pages := map[string]string{}
	queue := []string{"/account", "/admin"}
	for len(queue) > 0 && len(pages) < most {
		path := queue[0]
		queue = queue[1:]
		if _, seen := pages[path]; seen {
			continue
		}
		a := p.page(http.MethodGet, path, cookie, nil)
		if a.status != http.StatusOK {
			p.t.Errorf("GET %s: %d, want the page", path, a.status)
		}
		var head strings.Builder
		if err := a.header.Write(&head); err != nil {
			p.t.Fatal(err)
		}
		pages[path] = head.String() + a.body
		for _, m := range panelLink.FindAllStringSubmatch(a.body, -1) {
			queue = append(queue, html.UnescapeString(m[1]))
		}
	}
	if len(queue) > 0 {
		p.t.Fatalf("more than %d pages of the account and the panel", most)
	}
	return pages
}
