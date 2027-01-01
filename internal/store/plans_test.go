// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package store_test

import (
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// TestNoQueryScans: no query of any query file, nor any search of
// search.go, scans a table, so that each reads the rows it is for however
// many others there are. The plan of a query that reads no table, as an
// INSERT's VALUES is, is a scan of a constant row, which is no table's. A
// query that reads an index in its order, from one end, for as many rows
// as its LIMIT asks, is named below with why. A full-text index is read
// through FTS5, whose plan step is always a SCAN of the virtual table: it
// reads only the documents it is asked for when the step shows a MATCH
// or a lookup by rowid.
func TestNoQueryScans(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, filepath.Join(t.TempDir(), "pisati.db"))
	files, err := fs.Glob(os.DirFS("queries"), "*.sql")
	if err != nil || len(files) == 0 {
		t.Fatalf("the query files: %v, %v", files, err)
	}
	all := map[string]map[string]string{"search.go": searchQueries(t)}
	for _, file := range files {
		all[file] = queriesIn(t, file)
	}
	// Mail's queries, every one of which later work names, are planned
	// here with the rest.
	for _, file := range []string{"mail.sql", "subscribers.sql", "mailings.sql", "addresses.sql", "apps.sql"} {
		if _, ok := all[file]; !ok {
			t.Errorf("no query file %s", file)
		}
	}
	wantPlans(t, s, "posts.sql", all["posts.sql"], map[string]string{"OwnedPostBySlug": "USING PRIMARY KEY (blog_id=? AND slug=?)"})
	for file, queries := range all {
		if len(queries) == 0 {
			t.Errorf("%s holds no query", file)
		}
		for name, query := range queries {
			for _, step := range refusedScans(name, planOf(t, s, name, query)) {
				t.Errorf("%s: %s scans: %q", file, name, step)
			}
		}
	}
}

// refusedScans returns the steps of plan, the plan of the query name,
// that TestNoQueryScans refuses: each SCAN of a table, but of a constant
// row, of a full-text index by a MATCH or a rowid, and those
// scansAllowed names.
func refusedScans(name string, plan []string) []string {
	var refused []string
	for _, step := range plan {
		if !strings.HasPrefix(step, "SCAN") || step == "SCAN CONSTANT ROW" || slices.Contains(scansAllowed[name], step) {
			continue
		}
		// FTS5 writes in the index string an M, and the column, for a
		// MATCH, and an = for a rowid, which reads one document; an L or
		// a G is a LIKE or a GLOB, which may read them all, and < or > a
		// range of rowids. Read from the bundled SQLite's
		// fts5BestIndexMethod.
		if m := ftsStep.FindStringSubmatch(step); m != nil && strings.ContainsAny(m[1], "M=") {
			continue
		}
		refused = append(refused, step)
	}
	return refused
}

// ftsStep matches the plan step of a full-text index read through FTS5,
// with the index string FTS5 chose.
var ftsStep = regexp.MustCompile(`^SCAN search_(?:words|trigram) VIRTUAL TABLE INDEX \d+:(.*)$`)

// searchQuery matches a search of search.go, by its name, as sqlc names a
// query, and its text.
var searchQuery = regexp.MustCompile("(?s)`-- name: (\\w+) :(?:many|one)\n(.*?)`")

// searchQueries returns each search of search.go, by its name.
func searchQueries(t *testing.T) map[string]string {
	t.Helper()
	b, err := fs.ReadFile(os.DirFS("."), "search.go")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, m := range searchQuery.FindAllStringSubmatch(string(b), -1) {
		out[m[1]] = m[2]
	}
	return out
}

// TestFullScanOfAnIndexIsRefused: the plan test refuses a full-text
// index read with no MATCH and no rowid, which reads every document, and
// a LIKE, which may; it accepts a MATCH and a rowid.
func TestFullScanOfAnIndexIsRefused(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, filepath.Join(t.TempDir(), "pisati.db"))
	for query, refused := range map[string]bool{
		"SELECT rowid FROM search_words":                                true,
		"SELECT rowid FROM search_words WHERE rowid > ?":                true,
		"SELECT rowid FROM search_trigram WHERE title LIKE ?":           true,
		"SELECT title FROM search_words ORDER BY rank":                  true,
		"SELECT rowid FROM search_words WHERE search_words MATCH ?":     false,
		"SELECT rowid FROM search_trigram WHERE title MATCH ?":          false,
		"SELECT rowid FROM search_words WHERE rowid = ?":                false,
		"SELECT rowid FROM search_trigram WHERE search_trigram MATCH ?": false,
	} {
		plan := planOf(t, s, "probe", query)
		if got := len(refusedScans("probe", plan)) > 0; got != refused {
			t.Errorf("%s, planned as %q: refused %t, want %t", query, plan, got, refused)
		}
	}
	if n := len(searchQueries(t)); n != 12 {
		t.Errorf("search.go holds %d queries, want 12: 10 searches and 2 snippets", n)
	}
}

// scansAllowed are the scans a query may make, by its name, each for the
// reason beside it.
var scansAllowed = map[string][]string{
	// The names whose last failure is oldest are dropped first: the scan
	// reads the time index from its oldest end, and stops at the LIMIT.
	"DropOldestNames": {"SCAN old USING COVERING INDEX name_failures_by_time"},
	// The earliest message waiting to be sent: the scan reads the time
	// index from its earliest end, and stops at the LIMIT of 1.
	"NextMailOutbox": {"SCAN mail_outbox USING COVERING INDEX mail_outbox_by_next"},
	// The embed-host list is read whole, for it is the whole table, of
	// at most 50 rows: the key's order is the list's.
	"EmbedHosts": {"SCAN embed_hosts"},
	// The mentions a post's text holds come as a JSON array, read whole:
	// it is the list given, not a table.
	"InsertPostRecipients": {"SCAN json_each VIRTUAL TABLE INDEX 1:"},
	// pisati serve counts every account and every blog once as it starts,
	// to refuse a single site that holds more than one: a count reads the
	// whole of the smallest index, once.
	"CountAccountsAndBlogs": {
		"SCAN users USING COVERING INDEX users_by_invite", "SCAN blogs USING COVERING INDEX blogs_by_renderer",
	},
	// The panel's overview counts, as an admin opens it, the waiting
	// applications, from the partial index that holds only them, and
	// every account and blog: a count reads the whole of the smallest
	// index, once.
	"PanelCounts": {
		"SCAN a USING COVERING INDEX users_applications", "SCAN users USING COVERING INDEX users_by_invite",
		"SCAN blogs USING COVERING INDEX blogs_by_renderer",
	},
	// The daily email to the admins counts the waiting applications, and
	// those that arrived since the last one, from the partial index that
	// holds only the applications: at most once a day for each admin.
	"DigestWaiting": {"SCAN a USING COVERING INDEX users_applications", "SCAN n USING INDEX users_applications"},
	// An admin's search by part of a username or of a blog's name or title
	// reads each name once, in the order of its index: an admin's search,
	// rare, bounded by its limit.
	"SearchAccountsByName": {"SCAN users USING INDEX sqlite_autoindex_users_2"},
	"SearchBlogsByName":    {"SCAN b USING INDEX sqlite_autoindex_blogs_2"},
	// pisati federation status counts every follow once, as the operator
	// asks: a count reads the whole of the smallest index, once.
	"CountFollowers": {"SCAN followers USING COVERING INDEX followers_by_actor"},
	// The same, for the servers they are on: each server once, from the
	// host index.
	"CountFollowerServers": {"SCAN a USING COVERING INDEX remote_actors_by_host"},
	// NodeInfo, with its usage on, counts the active accounts once every
	// half hour: an account table is the smallest a site holds, and no
	// index covers the state.
	"CountActiveAccounts": {"SCAN users"},
	// The reader and its feed walk every published post from the one that
	// went public last, by posts_by_first_public, and drop what is not
	// listed: the walk stops at the LIMIT, and the request's time limit
	// bounds it where few posts are listed.
	"ReaderPosts":     {"SCAN p USING INDEX posts_by_first_public"},
	"ReaderFeedPosts": {"SCAN p USING INDEX posts_by_first_public"},
	// Gopher's list of blogs walks blogs_for_gopher, which holds only the
	// blogs it may list, from A, and stops at the LIMIT past the OFFSET of
	// its page; the writer's state is the one filter the index leaves.
	"GopherBlogs": {"SCAN b USING INDEX blogs_for_gopher"},
}

// TestCursorQueriesNeverSort: each query a rerender job walks its rows
// with reads them in the order of an index, so that no batch sorts every
// row that matches; and the write transaction's re-reads take one row by
// its key.
func TestCursorQueriesNeverSort(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, filepath.Join(t.TempDir(), "pisati.db"))
	queries := queriesIn(t, "renders.sql")
	for _, name := range []string{
		"StaleRevisionInputs", "UserRevisionInputs", "BlogRevisionInputs", "SafeRevisionInputs", "PostRevisionInputs",
		"StaleBlogInputs", "UserBlogInputs", "BlogBlogInputs", "SafeBlogInputs", "RevisionInputByID", "BlogInputByID",
	} {
		query, ok := queries[name]
		if !ok {
			t.Errorf("renders.sql holds no %s", name)
			continue
		}
		for _, step := range planOf(t, s, name, query) {
			if strings.Contains(step, "TEMP B-TREE") {
				t.Errorf("%s sorts: %q", name, step)
			}
		}
	}
}

// TestReportPagesNeverSort: a page of the panel's reports reads the
// reports of one state in the order of fed_reports_by_state, from the
// page's cursor, so that no page sorts every report in that state.
func TestReportPagesNeverSort(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, filepath.Join(t.TempDir(), "pisati.db"))
	plan := planOf(t, s, "ReportsAfter", queriesIn(t, "reports.sql")["ReportsAfter"])
	if !slices.ContainsFunc(plan, func(step string) bool {
		return strings.HasPrefix(step, "SEARCH r USING INDEX fed_reports_by_state (state=? AND id>?)")
	}) || slices.ContainsFunc(plan, func(step string) bool { return strings.Contains(step, "TEMP B-TREE") }) {
		t.Errorf("ReportsAfter's plan: %q", plan)
	}
}

// TestPanelPagesNeverSort: the panel's lists of accounts, of blogs and of
// a blog's posts read a page from the last row shown in an index's
// order, so that no page sorts every row there is.
func TestPanelPagesNeverSort(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, filepath.Join(t.TempDir(), "pisati.db"))
	queries := queriesIn(t, "admin.sql")
	for _, name := range []string{"PanelAccounts", "PanelBlogs", "PanelPublishedBefore"} {
		plan := planOf(t, s, name, queries[name])
		if len(plan) == 0 || slices.ContainsFunc(plan, func(step string) bool { return strings.Contains(step, "TEMP B-TREE") }) {
			t.Errorf("%s's plan: %q", name, plan)
		}
	}
}

// TestAPIListsReadByKey: a page of the API's list of an account's blogs,
// and of a blog's posts, reads its rows from the page's cursor in the
// order of an index keyed by the owner, so that no page sorts or reads
// every row of the owner's.
func TestAPIListsReadByKey(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, filepath.Join(t.TempDir(), "pisati.db"))
	queries := queriesIn(t, "apilists.sql")
	for name, want := range map[string]string{
		"BlogsPage": "SEARCH blogs USING INDEX blogs_by_user (user_id=? AND rowid>?)",
		"PostsPage": "SEARCH p USING INDEX posts_by_blog_id (blog_id=? AND id<?)",
	} {
		plan := planOf(t, s, name, queries[name])
		if !slices.Contains(plan, want) ||
			slices.ContainsFunc(plan, func(step string) bool { return strings.Contains(step, "TEMP B-TREE") }) {
			t.Errorf("%s's plan is %q, want %q and no sort", name, plan, want)
		}
	}
}

// TestBlogOrderNeverSorts: a blog's home, archive and a novel's
// neighbours walk its posts in the blog's order, by posts_by_blog_order,
// so that a page reads its own rows and sorts none, however many posts the
// blog has. A tag's pages sort the posts with that tag alone.
func TestBlogOrderNeverSorts(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, filepath.Join(t.TempDir(), "pisati.db"))
	queries := queriesIn(t, "reading.sql")
	for _, name := range []string{
		"NewestPostsOfBlog", "OldestPostsOfBlog", "NewestArchiveOfBlog", "OldestArchiveOfBlog", "PostBefore", "PostAfter",
	} {
		query, ok := queries[name]
		if !ok {
			t.Errorf("reading.sql holds no %s", name)
			continue
		}
		plan := planOf(t, s, name, query)
		if joined := strings.Join(plan, "; "); !strings.Contains(joined, "posts_by_blog_order") {
			t.Errorf("%s's plan is %q, want it to walk posts_by_blog_order", name, joined)
		}
		for _, step := range plan {
			if strings.Contains(step, "TEMP B-TREE") {
				t.Errorf("%s sorts: %q", name, step)
			}
		}
	}
}

// TestOldSlugsNeverSort: a post's old slugs are read, oldest first and by
// slug among those made at one time, in the order of an index.
func TestOldSlugsNeverSort(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, filepath.Join(t.TempDir(), "pisati.db"))
	query, ok := queriesIn(t, "slugs.sql")["OldSlugsOfPost"]
	if !ok {
		t.Fatal("slugs.sql holds no OldSlugsOfPost")
	}
	if !strings.Contains(query, "ORDER BY made_at, slug") {
		t.Errorf("OldSlugsOfPost does not order by made_at, then slug: %s", query)
	}
	for _, step := range planOf(t, s, "OldSlugsOfPost", query) {
		if strings.Contains(step, "TEMP B-TREE") {
			t.Errorf("OldSlugsOfPost sorts: %q", step)
		}
	}
}

// TestReadingWalksNeverSort: the reader and its feed walk every published
// post in the order they went public, a blog's feed its own posts, and
// the sitemap each public blog and its posts, each by an index, so that
// none sorts every row it might read.
func TestReadingWalksNeverSort(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, filepath.Join(t.TempDir(), "pisati.db"))
	for file, names := range map[string][]string{
		"reader.sql":  {"ReaderPosts", "ReaderFeedPosts", "FeedPostsOfBlog"},
		"sitemap.sql": {"SitemapEntries"},
	} {
		queries := queriesIn(t, file)
		for _, name := range names {
			query, ok := queries[name]
			if !ok {
				t.Errorf("%s holds no %s", file, name)
				continue
			}
			for _, step := range planOf(t, s, name, query) {
				if strings.Contains(step, "TEMP B-TREE") {
					t.Errorf("%s sorts: %q", name, step)
				}
			}
		}
	}
}

// TestPostsListQueriesReadTheSameColumns: the four queries of a blog's
// posts list, one a group, read each post with the same text, from SELECT
// to their own WHERE, so that the columns and the subqueries that work
// out a post's newest title and whether it changed cannot drift apart.
func TestPostsListQueriesReadTheSameColumns(t *testing.T) {
	t.Parallel()

	queries := queriesIn(t, "posts.sql")
	var first, firstName string
	for _, name := range []string{"DraftsOfBlog", "ScheduledOfBlog", "PublishedOfBlog", "PagesOfBlog"} {
		query, ok := queries[name]
		if !ok {
			t.Fatalf("posts.sql holds no %s", name)
		}
		columns, _, found := strings.Cut(query, "\nWHERE ")
		if !strings.HasPrefix(query, "SELECT ") || !found {
			t.Fatalf("%s is no SELECT with a WHERE of its own: %s", name, query)
		}
		if first == "" {
			first, firstName = columns, name
			continue
		}
		if columns != first {
			t.Errorf("%s reads its posts with other text than %s:\n%s\n---\n%s", name, firstName, columns, first)
		}
	}
}

// TestFederationQueries: the queries of the federation tables do what
// their names say, over rows made by hand: an actor row is made with no key,
// and given one once; a departed actor keeps its public ID and when it left
// and no key, once what it was to send is sent; the recipients of an
// activity are the followers, the mentioned and the likers, one inbox for
// each server that shares one; a reaction is found by its activity and the
// account that made it; the sweeps leave what a row names.
func TestFederationQueries(t *testing.T) {
	t.Parallel()
	f := newFederationQueries(t)
	t.Run("the settings and the lists", f.settingsAndLists)
	t.Run("an actor is made with no key, given one once, and departs holding none", f.localActorKeys)
	f.makeRemoteActors()
	t.Run("a remote account is stored again as it is fetched", f.remoteAccountRefetched)
	t.Run("followers are paged, replaced and removed", f.followers)
	t.Run("the recipients are the followers, the mentioned and the likers, one inbox for each shared one", f.recipients)
	t.Run("reactions are counted once, found by their activity, and dropped by a block", f.reactions)
	t.Run("a post is found by its public ID, with the blog it is in now", f.postByPublicID)
	t.Run("the blocks are kept once and lifted by their public ID", f.blocks)
	t.Run("a server's failing days are counted once each, and a delivery starts them again", f.failingServerDays)
	t.Run("the sweep deletes the accounts no row names, the longest unused first", f.accountSweep)
}

// federationQueries is what the cases of TestFederationQueries share.
type federationQueries struct {
	s      *store.Store
	q      *storedb.Queries
	must   func(n int64, err error) int64
	str    func(v string) sql.NullString
	num    func(v int64) sql.NullInt64
	want   func(t *testing.T, what string, got, want int64)
	noRow  func(t *testing.T, what string, err error)
	remote func(host, name string, shared string) int64
	a1     int64
	a2     int64
	a3     int64
	a4     int64
	a5     int64
	a6     int64
	a7     int64
}

// newFederationQueries makes the fixture of TestFederationQueries.
func newFederationQueries(t *testing.T) *federationQueries {
	t.Helper()

	s := migratedStore(t, dbPath(t))
	q := s.Queries()
	must := func(n int64, err error) int64 {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	str := func(v string) sql.NullString { return sql.NullString{String: v, Valid: true} }
	num := func(v int64) sql.NullInt64 { return sql.NullInt64{Int64: v, Valid: true} }
	want := func(t *testing.T, what string, got, want int64) {
		t.Helper()
		if got != want {
			t.Errorf("%s = %d, want %d", what, got, want)
		}
	}
	noRow := func(t *testing.T, what string, err error) {
		t.Helper()
		if !errors.Is(err, sql.ErrNoRows) {
			t.Errorf("%s: %v, want no row", what, err)
		}
	}
	remote := func(host, name string, shared string) int64 {
		t.Helper()
		id, err := q.UpsertRemoteActor(t.Context(), storedb.UpsertRemoteActorParams{
			Iri: "https://" + host + "/users/" + name, Host: host, HostKey: hostKey(host), Handle: name + "@" + host,
			Inbox: "https://" + host + "/users/" + name + "/inbox", KeyID: "https://" + host + "/users/" + name + "#main-key",
			PublicKey: "pem", FetchedAt: 10, SharedInbox: sql.NullString{String: shared, Valid: shared != ""},
		})
		if err != nil {
			t.Fatalf("UpsertRemoteActor(%s): %v", name, err)
		}
		return id
	}
	addAuthor(t, s, 1, 1, "public")
	addAuthor(t, s, 2, 2, "public")
	mustInsert(t, s, "posts", postRow(1, 1, "first"))
	mustInsert(t, s, "posts", postRow(2, 2, "second"))
	return &federationQueries{s: s, q: q, must: must, str: str, num: num, want: want, noRow: noRow, remote: remote}
}

// settingsAndLists checks that the federation settings are saved and read
// back, and that a domain list holds each domain once, and is counted,
// paged, looked up and deleted from.
func (f *federationQueries) settingsAndLists(t *testing.T) {
	q, must := f.q, f.must

	if n, err := q.SetFederationSettings(t.Context(), storedb.SetFederationSettingsParams{Federation: 1, FederationMode: "allow-list", NodeinfoUsage: 1}); err != nil || n != 1 {
		t.Fatalf("SetFederationSettings = %d, %v", n, err)
	}
	if n, err := q.SetFederatedMode(t.Context(), "multi"); err != nil || n != 1 {
		t.Fatalf("SetFederatedMode = %d, %v", n, err)
	}
	if got, err := q.FederationSettings(t.Context()); err != nil || got != (storedb.FederationSettingsRow{Federation: 1, FederationMode: "allow-list", NodeinfoUsage: 1, FederatedMode: "multi"}) {
		t.Errorf("FederationSettings = %+v, %v", got, err)
	}
	for _, d := range []string{"a.example", "b.example", "c.example"} {
		if n, err := q.InsertFederationDomain(t.Context(), storedb.InsertFederationDomainParams{Domain: d, List: "block", AddedAt: 1}); err != nil || n != 1 {
			t.Fatalf("InsertFederationDomain(%s) = %d, %v", d, n, err)
		}
	}
	if n := must(q.InsertFederationDomain(t.Context(), storedb.InsertFederationDomainParams{Domain: "a.example", List: "block", AddedAt: 2})); n != 0 {
		t.Errorf("a domain put on a list twice was stored: %d", n)
	}
	if n := must(q.CountFederationDomainsOfList(t.Context(), "block")); n != 3 {
		t.Errorf("CountFederationDomainsOfList(block) = %d, want 3", n)
	}
	if n := must(q.CountFederationDomainsOfList(t.Context(), "allow")); n != 0 {
		t.Errorf("CountFederationDomainsOfList(allow) = %d, want 0", n)
	}
	page, err := q.FederationDomainsOfList(t.Context(), storedb.FederationDomainsOfListParams{List: "block", After: "a.example", Max: 1})
	if err != nil || len(page) != 1 || page[0].Domain != "b.example" {
		t.Errorf("FederationDomainsOfList = %+v, %v; want b.example alone", page, err)
	}
	if n := must(q.FederationDomainListed(t.Context(), storedb.FederationDomainListedParams{Domain: "a.example", List: "allow"})); n != 0 {
		t.Error("a domain is listed on the list it is not on")
	}
	if n := must(q.FederationDomainListed(t.Context(), storedb.FederationDomainListedParams{Domain: "a.example", List: "block"})); n != 1 {
		t.Error("a domain is not listed on its list")
	}
	if n, err := q.DeleteFederationDomain(t.Context(), storedb.DeleteFederationDomainParams{Domain: "a.example", List: "block"}); err != nil || n != 1 {
		t.Errorf("DeleteFederationDomain = %d, %v", n, err)
	}
}

// localActorKeys checks that an actor is made with no key, given one once,
// and departs holding none.
func (f *federationQueries) localActorKeys(t *testing.T) {
	id := f.actorKeyedOnce(t)
	f.actorDepartsHoldingNone(t, id)
	f.actorsThatNeverSigned(t)
}

// actorKeyedOnce makes the actor of blog 1 with no key, gives it one
// once, rotates its key, and returns its ID.
func (f *federationQueries) actorKeyedOnce(t *testing.T) int64 {
	q, must, str, num, want := f.q, f.must, f.str, f.num, f.want

	for i := range 2 {
		n, err := q.InsertLocalActor(t.Context(), storedb.InsertLocalActorParams{PublicID: "blog-blog1", BlogID: num(1), MadeAt: 5})
		if err != nil {
			t.Fatal(err)
		}
		want(t, "InsertLocalActor", n, int64(1-min(i, 1)))
	}
	if n := must(q.InsertLocalActor(t.Context(), storedb.InsertLocalActorParams{PublicID: "other-name", BlogID: num(1), MadeAt: 5})); n != 0 {
		t.Error("a second actor of one blog was made")
	}
	a, err := q.LocalActorOfBlog(t.Context(), num(1))
	if err != nil || a.PublicKey.Valid || a.PrivateKey != nil || a.DepartedAt.Valid || a.MadeAt != 5 {
		t.Fatalf("LocalActorOfBlog = %+v, %v; want a row with no key", a, err)
	}
	set := storedb.SetLocalActorKeyParams{PublicKey: str("pem"), PrivateKey: []byte("sealed"), ID: a.ID}
	if n, err := q.SetLocalActorKey(t.Context(), set); err != nil || n != 1 {
		t.Fatalf("SetLocalActorKey = %d, %v", n, err)
	}
	set.PrivateKey = []byte("other")
	if n := must(q.SetLocalActorKey(t.Context(), set)); n != 0 {
		t.Error("a key pair was set over one")
	}
	if n, err := q.RotateLocalActorKey(t.Context(), storedb.RotateLocalActorKeyParams{PublicKey: str("pem2"), PrivateKey: []byte("sealed2"), RotatedAt: num(8), ID: a.ID}); err != nil || n != 1 {
		t.Fatalf("RotateLocalActorKey = %d, %v", n, err)
	}
	got, err := q.LocalActorByPublicID(t.Context(), "blog-blog1")
	if err != nil || got.PublicKey.String != "pem2" || string(got.PrivateKey) != "sealed2" || got.RotatedAt.Int64 != 8 {
		t.Errorf("LocalActorByPublicID = %+v, %v", got, err)
	}
	if n := must(q.DeleteLocalActor(t.Context(), a.ID)); n != 0 {
		t.Error("an actor with a key was deleted as one that never signed")
	}
	users, err := q.LocalActorsOfUser(t.Context(), 1)
	if err != nil || len(users) != 1 || users[0].HasKey != 1 {
		t.Errorf("LocalActorsOfUser = %+v, %v; want the one actor, with a key", users, err)
	}
	return a.ID
}

// actorDepartsHoldingNone departs the actor id, which keeps its key until
// the Delete it has to send is gone.
func (f *federationQueries) actorDepartsHoldingNone(t *testing.T, id int64) {
	q, must, str, num := f.q, f.must, f.str, f.num

	// A departed actor with a Delete to send keeps its key until the
	// Delete is gone.
	if n, err := q.DepartLocalActor(t.Context(), storedb.DepartLocalActorParams{DepartedAt: num(20), ID: id}); err != nil || n != 1 {
		t.Fatalf("DepartLocalActor = %d, %v", n, err)
	}
	if n := must(q.DepartLocalActor(t.Context(), storedb.DepartLocalActorParams{DepartedAt: num(21), ID: id})); n != 0 {
		t.Error("an actor departed twice")
	}
	if n := must(q.SetLocalActorKey(t.Context(), storedb.SetLocalActorKeyParams{PublicKey: str("x"), PrivateKey: []byte("x"), ID: id})); n != 0 {
		t.Error("a departed actor was given a key")
	}
	out, err := q.InsertOutbox(t.Context(), storedb.InsertOutboxParams{
		ActorID: id, Kind: "actor-delete", CreatedAt: 20,
	})
	if err != nil {
		t.Fatal(err)
	}
	if n := must(q.EraseDepartedActorKey(t.Context(), id)); n != 0 {
		t.Error("the key of an actor with an activity left was erased")
	}
	if n, err := q.DeleteOutbox(t.Context(), out); err != nil || n != 1 {
		t.Fatalf("DeleteOutbox = %d, %v", n, err)
	}
	if n, err := q.EraseDepartedActorKey(t.Context(), id); err != nil || n != 1 {
		t.Fatalf("EraseDepartedActorKey = %d, %v", n, err)
	}
	got, err := q.LocalActorByID(t.Context(), id)
	if err != nil || got.PublicKey.Valid || got.PrivateKey != nil || got.DepartedAt.Int64 != 20 || got.PublicID != "blog-blog1" {
		t.Errorf("a departed actor = %+v, %v; want its public ID and when it left alone", got, err)
	}
	if n := must(q.DeleteLocalActor(t.Context(), id)); n != 0 {
		t.Error("a departed actor's row was deleted, and with it its address's answer")
	}
}

// actorsThatNeverSigned checks that an actor that never signed leaves
// nothing, and that one with a key that is not federating has it erased at
// once.
func (f *federationQueries) actorsThatNeverSigned(t *testing.T) {
	s, q, must, str, num := f.s, f.q, f.must, f.str, f.num

	if n := must(q.InsertLocalActor(t.Context(), storedb.InsertLocalActorParams{PublicID: "blog-blog2", BlogID: num(2), MadeAt: 5})); n != 1 {
		t.Fatal("no actor of blog 2")
	}
	b, err := q.LocalActorOfBlog(t.Context(), num(2))
	if err != nil {
		t.Fatal(err)
	}
	if n, err := q.DeleteLocalActor(t.Context(), b.ID); err != nil || n != 1 {
		t.Errorf("DeleteLocalActor of an actor that never signed = %d, %v", n, err)
	}
	if n := must(q.InsertLocalActor(t.Context(), storedb.InsertLocalActorParams{PublicID: "site", MadeAt: 5})); n != 1 {
		t.Fatal("no actor of the site")
	}
	site, err := q.LocalActorByPublicID(t.Context(), "site")
	if err != nil || site.BlogID.Valid {
		t.Fatalf("the site's actor = %+v, %v", site, err)
	}
	if n := must(q.SetLocalActorKey(t.Context(), storedb.SetLocalActorKeyParams{PublicKey: str("pem"), PrivateKey: []byte("sealed"), ID: site.ID})); n != 1 {
		t.Fatal("no key for the site's actor")
	}
	if n, err := q.DepartLocalActorUnsigned(t.Context(), storedb.DepartLocalActorUnsignedParams{DepartedAt: num(30), ID: site.ID}); err != nil || n != 1 {
		t.Fatalf("DepartLocalActorUnsigned = %d, %v", n, err)
	}
	if got, err := q.LocalActorByID(t.Context(), site.ID); err != nil || got.PublicKey.Valid || got.PrivateKey != nil || got.DepartedAt.Int64 != 30 {
		t.Errorf("an actor that left unsigned = %+v, %v", got, err)
	}
	exec(t, s, `DELETE FROM local_actors WHERE public_id = 'site'`)
}

// makeRemoteActors makes the remote accounts a1 to a7, which the cases after it use.
func (f *federationQueries) makeRemoteActors() {
	remote := f.remote
	f.a1 = remote("far.example", "a1", "https://far.example/inbox")
	f.a2 = remote("far.example", "a2", "https://far.example/inbox")
	f.a3 = remote("near.example", "a3", "")
	f.a4 = remote("mentioned.example", "a4", "")
	f.a5 = remote("liked.example", "a5", "")
	f.a6 = remote("liked.example", "a6", "")
	f.a7 = remote("quiet.example", "a7", "")
}

// remoteAccountRefetched checks that a remote account is stored again as it
// is fetched.
func (f *federationQueries) remoteAccountRefetched(t *testing.T) {
	s, q, must, remote, a1, a2 := f.s, f.q, f.must, f.remote, f.a1, f.a2

	if again := remote("far.example", "a1", "https://far.example/shared"); again != a1 {
		t.Errorf("UpsertRemoteActor made %d for the account %d", again, a1)
	}
	exec(t, s, `UPDATE remote_actors SET refetch = 1 WHERE id = ?`, a1)
	if again := remote("far.example", "a1", "https://far.example/inbox"); again != a1 {
		t.Errorf("UpsertRemoteActor made %d for the account %d", again, a1)
	}
	got, err := q.RemoteActorByIRI(t.Context(), "https://far.example/users/a1")
	if err != nil || got.Refetch != 0 || got.SharedInbox.String != "https://far.example/inbox" || got.FetchedAt != 10 {
		t.Errorf("RemoteActorByIRI = %+v, %v; want the fetched account, with no refetch", got, err)
	}
	if n := must(q.MarkRemoteActorRefetch(t.Context(), got.Iri)); n != 1 {
		t.Error("no account was marked")
	}
	if n := must(q.MarkRemoteActorRefetch(t.Context(), "https://nobody.example/x")); n != 0 {
		t.Error("an account Pisati holds nothing of was marked")
	}
	if byKey, err := q.RemoteActorByKeyID(t.Context(), got.KeyID); err != nil || byKey.ID != a1 {
		t.Errorf("RemoteActorByKeyID = %+v, %v", byKey, err)
	}
	if n := must(q.TouchRemoteActor(t.Context(), storedb.TouchRemoteActorParams{UsedAt: 5, ID: a1})); n != 1 {
		t.Error("TouchRemoteActor changed no row")
	}
	if got, err := q.RemoteActorByID(t.Context(), a1); err != nil || got.UsedAt != 10 {
		t.Errorf("used_at moved back to %d, %v", got.UsedAt, err)
	}
	if ids, err := q.RemoteActorIDsOfDomain(t.Context(), storedb.RemoteActorIDsOfDomainParams{KeyFrom: "example.far.", KeyTo: "example.far/", AfterKey: "example.far.", AfterID: a1, Max: 5}); err != nil || len(ids) != 1 || ids[0].ID != a2 {
		t.Errorf("RemoteActorIDsOfDomain = %v, %v; want %d", ids, err, a2)
	}
}

// followers checks that followers are paged, replaced and removed.
func (f *federationQueries) followers(t *testing.T) {
	f.followersPagedAndReplaced(t)
	f.followersFoundAndRemoved(t)
}

// followersPagedAndReplaced makes three followers of blog 1, follows
// again, and pages through them.
func (f *federationQueries) followersPagedAndReplaced(t *testing.T) {
	q, want, a1, a2, a3 := f.q, f.want, f.a1, f.a2, f.a3

	var ids []int64
	for i, a := range []int64{a1, a2, a3} {
		row, err := q.UpsertFollower(t.Context(), storedb.UpsertFollowerParams{
			PublicID: "f" + strconv.Itoa(i+1), BlogID: 1, ActorID: a, FollowIri: "https://x.example/follow/1", CreatedAt: 1,
		})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, row.ID)
	}
	again, err := q.UpsertFollower(t.Context(), storedb.UpsertFollowerParams{PublicID: "other", BlogID: 1, ActorID: a1, FollowIri: "https://x.example/follow/2", CreatedAt: 2})
	if err != nil || again.ID != ids[0] || again.PublicID != "f1" {
		t.Errorf("a follow again = %+v, %v; want the first row, with its public ID", again, err)
	}
	if f, err := q.FollowerByActor(t.Context(), storedb.FollowerByActorParams{BlogID: 1, ActorID: a1}); err != nil || f.FollowIri != "https://x.example/follow/2" {
		t.Errorf("FollowerByActor = %+v, %v; want the new follow", f, err)
	}
	want(t, "CountFollowersOfBlog", mustCount(q.CountFollowersOfBlog(t.Context(), 1)), 3)
	page, err := q.FollowersOfBlog(t.Context(), storedb.FollowersOfBlogParams{BlogID: 1, After: ids[0], Max: 1})
	if err != nil || len(page) != 1 || page[0].ID != ids[1] || page[0].Handle != "a2@far.example" || page[0].Host != "far.example" {
		t.Errorf("FollowersOfBlog = %+v, %v; want the second follower", page, err)
	}
	if rows, err := q.FollowersOfBlogPage(t.Context(), storedb.FollowersOfBlogPageParams{BlogID: 1, Skip: 1, Max: 1}); err != nil ||
		len(rows) != 1 || rows[0].PublicID != "f2" || rows[0].Handle != "a2@far.example" || rows[0].Host != "far.example" {
		t.Errorf("FollowersOfBlogPage = %+v, %v; want the second follower alone", rows, err)
	}
	if rows, err := q.FollowersOfBlogPage(t.Context(), storedb.FollowersOfBlogPageParams{BlogID: 1, Skip: 3, Max: 1}); err != nil || len(rows) != 0 {
		t.Errorf("FollowersOfBlogPage past the last = %+v, %v; want none", rows, err)
	}
}

// followersFoundAndRemoved finds the followers made by
// followersPagedAndReplaced, and removes them one at a time and by host.
func (f *federationQueries) followersFoundAndRemoved(t *testing.T) {
	q, must, want, noRow, a2, a3 := f.q, f.must, f.want, f.noRow, f.a2, f.a3

	_, err := q.FollowerOfBlogByPublicID(t.Context(), storedb.FollowerOfBlogByPublicIDParams{PublicID: "f2", BlogID: 2})
	noRow(t, "FollowerOfBlogByPublicID of another blog's follower", err)
	if f, err := q.FollowerOfBlogByPublicID(t.Context(), storedb.FollowerOfBlogByPublicIDParams{PublicID: "f2", BlogID: 1}); err != nil ||
		f.ActorID != a2 || f.Iri != "https://far.example/users/a2" || f.Handle != "a2@far.example" || f.FollowIri == "" {
		t.Errorf("FollowerOfBlogByPublicID = %+v, %v; want the second follower", f, err)
	}
	want(t, "CountFollowersOfHost", mustCount(q.CountFollowersOfHost(t.Context(), "far.example")), 2)
	_, err = q.DeleteFollowerOfBlog(t.Context(), storedb.DeleteFollowerOfBlogParams{PublicID: "f2", BlogID: 2})
	noRow(t, "DeleteFollowerOfBlog of another blog's follower", err)
	if got, err := q.DeleteFollowerOfBlog(t.Context(), storedb.DeleteFollowerOfBlogParams{PublicID: "f2", BlogID: 1}); err != nil || got.ActorID != a2 {
		t.Errorf("DeleteFollowerOfBlog = %+v, %v", got, err)
	}
	if iri, err := q.DeleteFollowerOfBlogByActor(t.Context(), storedb.DeleteFollowerOfBlogByActorParams{BlogID: 1, ActorID: a3}); err != nil || iri == "" {
		t.Errorf("DeleteFollowerOfBlogByActor = %q, %v", iri, err)
	}
	_, err = q.DeleteFollowerOfBlogByActor(t.Context(), storedb.DeleteFollowerOfBlogByActorParams{BlogID: 1, ActorID: a3})
	noRow(t, "DeleteFollowerOfBlogByActor again", err)
	for _, a := range []int64{a2, a3} {
		if _, err := q.UpsertFollower(t.Context(), storedb.UpsertFollowerParams{PublicID: "g" + strconv.FormatInt(a, 10), BlogID: 1, ActorID: a, FollowIri: "https://x.example/follow/3", CreatedAt: 3}); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := q.DeleteFollowersOfHost(t.Context(), storedb.DeleteFollowersOfHostParams{Host: "far.example", Max: 1}); err != nil || n != 1 {
		t.Errorf("DeleteFollowersOfHost = %d, %v; want a batch of 1", n, err)
	}
	if n := must(q.DeleteFollowersOfHost(t.Context(), storedb.DeleteFollowersOfHostParams{Host: "far.example", Max: 10})); n != 1 {
		t.Errorf("DeleteFollowersOfHost, the rest = %d, want 1", n)
	}
}

// recipients checks that the recipients are the followers, the mentioned
// and the likers, one inbox for each shared one.
func (f *federationQueries) recipients(t *testing.T) {
	f.followersAndMentions(t)
	actorID, out := f.reactionsAndActivity(t)
	inboxes := f.postRecipients(t, actorID, out)
	f.followerInboxesAndDeparture(t, actorID, out)
	f.activityDone(t, out, inboxes)
	f.activitiesOfADraft(t, actorID)
}

// followersAndMentions makes the followers of blogs 1 and 2, and the mentions of post 1.
func (f *federationQueries) followersAndMentions(t *testing.T) {
	q, num, a1, a2, a3, a4, a7 := f.q, f.num, f.a1, f.a2, f.a3, f.a4, f.a7

	for _, a := range []int64{a1, a2, a3} {
		if _, err := q.UpsertFollower(t.Context(), storedb.UpsertFollowerParams{PublicID: "h" + strconv.FormatInt(a, 10), BlogID: 1, ActorID: a, FollowIri: "https://x.example/f", CreatedAt: 3}); err != nil {
			t.Fatal(err)
		}
	}
	// The follower of another blog is no recipient.
	if _, err := q.UpsertFollower(t.Context(), storedb.UpsertFollowerParams{PublicID: "i7", BlogID: 2, ActorID: a7, FollowIri: "https://x.example/f", CreatedAt: 3}); err != nil {
		t.Fatal(err)
	}
	if err := q.UpsertPostMention(t.Context(), storedb.UpsertPostMentionParams{PostID: 1, Written: "@a4@mentioned.example", ActorID: num(a4), Link: "l", ResolvedAt: 1}); err != nil {
		t.Fatal(err)
	}
	if err := q.UpsertPostMention(t.Context(), storedb.UpsertPostMentionParams{PostID: 1, Written: "@blog2", BlogID: num(2), Link: "/blog2", ResolvedAt: 1}); err != nil {
		t.Fatal(err)
	}
	// Updating a mention replaces it.
	if err := q.UpsertPostMention(t.Context(), storedb.UpsertPostMentionParams{PostID: 1, Written: "@blog2", BlogID: num(2), Link: "/blog-two", ResolvedAt: 2}); err != nil {
		t.Fatal(err)
	}
	if ms, err := q.PostMentions(t.Context(), 1); err != nil || len(ms) != 2 || ms[1].Link != "/blog-two" {
		t.Errorf("PostMentions = %+v, %v", ms, err)
	}
}

// reactionsAndActivity makes the reactions to post 1, and an update of it by the actor of
// blog 2, and returns the actor's ID and the update's.
func (f *federationQueries) reactionsAndActivity(t *testing.T) (int64, int64) {
	q, must, num, a5, a6 := f.q, f.must, f.num, f.a5, f.a6

	for _, r := range []struct {
		actor, number int64
		kind          string
	}{{a5, 1, "like"}, {a5, 1, "boost"}, {a6, 2, "like"}} {
		if n, err := q.InsertReaction(t.Context(), storedb.InsertReactionParams{
			PostID: 1, Number: r.number, Kind: r.kind, ActorID: r.actor, ActivityIri: "https://x.example/" + r.kind + "/" + strconv.FormatInt(r.actor, 10), CreatedAt: 1,
		}); err != nil || n != 1 {
			t.Fatalf("InsertReaction = %d, %v", n, err)
		}
	}
	if n := must(q.InsertLocalActor(t.Context(), storedb.InsertLocalActorParams{PublicID: "blog-blog2", BlogID: num(2), MadeAt: 5})); n != 1 {
		t.Fatal("no actor for blog 2")
	}
	actor, err := q.LocalActorOfBlog(t.Context(), num(2))
	if err != nil {
		t.Fatal(err)
	}
	out, err := q.InsertOutbox(t.Context(), storedb.InsertOutboxParams{ActorID: actor.ID, Kind: "update", PostID: num(1), Number: num(1), CreatedAt: 1})
	if err != nil {
		t.Fatal(err)
	}
	return actor.ID, out
}

// postRecipients makes the recipients of the update out, which the actor actorID sends, and
// returns the inboxes they reach.
func (f *federationQueries) postRecipients(t *testing.T, actorID, out int64) []storedb.OutboxInbox {
	q, num, want := f.q, f.num, f.want

	// A mention the text no longer holds reaches no one; nor does any
	// with no list.
	for _, held := range []string{`[]`, `["@a5@mentioned.example"]`} {
		other, err := q.InsertOutbox(t.Context(), storedb.InsertOutboxParams{ActorID: actorID, Kind: "update", PostID: num(1), Number: num(1), CreatedAt: 1})
		if err != nil {
			t.Fatal(err)
		}
		n, err := q.InsertPostRecipients(t.Context(), storedb.InsertPostRecipientsParams{
			OutboxID: other, BlogID: 1, PostID: 1, Number: 1, Mentions: held,
		})
		if err != nil {
			t.Fatal(err)
		}
		want(t, "InsertPostRecipients without the mention", n, 3)
		if _, err := q.DeleteOutbox(t.Context(), other); err != nil {
			t.Fatal(err)
		}
	}
	n, err := q.InsertPostRecipients(t.Context(), storedb.InsertPostRecipientsParams{
		OutboxID: out, BlogID: 1, PostID: 1, Number: 1, Mentions: `["@a4@mentioned.example"]`,
	})
	if err != nil {
		t.Fatal(err)
	}
	want(t, "InsertPostRecipients", n, 4)
	inboxes, err := q.OutboxInboxesOf(t.Context(), storedb.OutboxInboxesOfParams{OutboxID: out, After: 0, Max: 10})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, i := range inboxes {
		got = append(got, i.Host+" "+i.Inbox)
	}
	slices.Sort(got)
	wantInboxes := []string{
		"far.example https://far.example/inbox", "liked.example https://liked.example/users/a5/inbox",
		"mentioned.example https://mentioned.example/users/a4/inbox", "near.example https://near.example/users/a3/inbox",
	}
	if !slices.Equal(got, wantInboxes) {
		t.Errorf("the inboxes = %q, want %q", got, wantInboxes)
	}
	return inboxes
}

// followerInboxesAndDeparture adds a follower's inbox to the update out, and makes the recipients of
// the departure the actor actorID sends.
func (f *federationQueries) followerInboxesAndDeparture(t *testing.T, actorID, out int64) {
	q, must, a7 := f.q, f.must, f.a7

	if n := must(q.InsertPostRecipients(t.Context(), storedb.InsertPostRecipientsParams{
		OutboxID: out, BlogID: 1, PostID: 1, Number: 1, Mentions: `[]`, EveryMention: 1,
	})); n != 0 {
		t.Errorf("the same recipients were made again: %d", n)
	}
	if n, err := q.InsertFollowerInbox(t.Context(), storedb.InsertFollowerInboxParams{OutboxID: out, ActorID: a7}); err != nil || n != 1 {
		t.Errorf("InsertFollowerInbox = %d, %v", n, err)
	}
	if n, err := q.InsertFollowerInbox(t.Context(), storedb.InsertFollowerInboxParams{OutboxID: out, ActorID: 9999}); err != nil || n != 0 {
		t.Errorf("InsertFollowerInbox of an account that is not there = %d, %v", n, err)
	}
	dep, err := q.InsertOutbox(t.Context(), storedb.InsertOutboxParams{ActorID: actorID, Kind: "actor-delete", CreatedAt: 1})
	if err != nil {
		t.Fatal(err)
	}
	if n, err := q.InsertDepartureRecipients(t.Context(), storedb.InsertDepartureRecipientsParams{OutboxID: dep, BlogID: 1}); err != nil || n != 2 {
		t.Errorf("InsertDepartureRecipients = %d, %v; want 2: the followers' inboxes, the shared one once", n, err)
	}
}

// activityDone checks that the update out is done only when it is fanned out and no
// inbox is left; inboxes are the ones it was made with.
func (f *federationQueries) activityDone(t *testing.T, out int64, inboxes []storedb.OutboxInbox) {
	q, must, num := f.q, f.must, f.num

	// An activity is done when it is fanned out and no inbox is left.
	if n := must(q.DeleteOutboxIfDone(t.Context(), out)); n != 0 {
		t.Error("an activity that is not fanned out was deleted as done")
	}
	if n, err := q.SetOutboxBody(t.Context(), storedb.SetOutboxBodyParams{Body: []byte("{}"), FannedAt: num(7), ID: out}); err != nil || n != 1 {
		t.Fatalf("SetOutboxBody = %d, %v", n, err)
	}
	if n := must(q.DeleteOutboxIfDone(t.Context(), out)); n != 0 {
		t.Error("an activity with inboxes left was deleted as done")
	}
	if n, err := q.DeleteOutboxInboxesOfHost(t.Context(), storedb.DeleteOutboxInboxesOfHostParams{Host: "far.example", Max: 5}); err != nil || n != 2 {
		t.Errorf("DeleteOutboxInboxesOfHost = %d, %v; want its inbox of both activities", n, err)
	}
	for _, i := range inboxes {
		if i.Host == "far.example" {
			continue
		}
		if one, err := q.OutboxInboxByID(t.Context(), i.ID); err != nil || one.Inbox != i.Inbox {
			t.Errorf("OutboxInboxByID = %+v, %v", one, err)
		}
		if n, err := q.DeleteOutboxInbox(t.Context(), i.ID); err != nil || n != 1 {
			t.Errorf("DeleteOutboxInbox = %d, %v", n, err)
		}
	}
	rest, err := q.OutboxInboxesOf(t.Context(), storedb.OutboxInboxesOfParams{OutboxID: out, After: 0, Max: 10})
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range rest {
		if _, err := q.DeleteOutboxInbox(t.Context(), i.ID); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := q.DeleteOutboxIfDone(t.Context(), out); err != nil || n != 1 {
		t.Errorf("DeleteOutboxIfDone of a done activity = %d, %v", n, err)
	}
	if _, err := q.OutboxByID(t.Context(), out); !errors.Is(err, sql.ErrNoRows) {
		t.Errorf("a done activity is still there: %v", err)
	}
}

// activitiesOfADraft checks that a post returned to a draft takes its waiting activities of
// the actor actorID with it, but not one that tells of a deletion.
func (f *federationQueries) activitiesOfADraft(t *testing.T, actorID int64) {
	q, must, str, num := f.q, f.must, f.str, f.num

	// A post returned to a draft takes its waiting activities with it,
	// but not one that tells of a deletion.
	if _, err := q.InsertOutbox(t.Context(), storedb.InsertOutboxParams{ActorID: actorID, Kind: "create", PostID: num(1), Number: num(2), CreatedAt: 9}); err != nil {
		t.Fatal(err)
	}
	if _, err := q.InsertOutbox(t.Context(), storedb.InsertOutboxParams{ActorID: actorID, Kind: "delete", ObjectIri: str("https://x.example/o"), CreatedAt: 9}); err != nil {
		t.Fatal(err)
	}
	if n, err := q.DeleteOutboxOfPost(t.Context(), num(1)); err != nil || n != 1 {
		t.Errorf("DeleteOutboxOfPost = %d, %v; want the create alone", n, err)
	}
	if n := must(q.DeleteOldOutbox(t.Context(), storedb.DeleteOldOutboxParams{MadeBefore: 20, Max: 1})); n != 1 {
		t.Errorf("DeleteOldOutbox = %d, want 1 of the 2 left (the departure's and the delete)", n)
	}
	if n := must(q.OutboxOfActorExists(t.Context(), actorID)); n != 1 {
		t.Error("the actor's last activity is gone before the sweep reached it")
	}
}

// reactions checks that reactions are counted once, found by their
// activity, and dropped by a block.
func (f *federationQueries) reactions(t *testing.T) {
	q, must, noRow, a5, a6 := f.q, f.must, f.noRow, f.a5, f.a6

	counts, err := q.ReactionCounts(t.Context(), storedb.ReactionCountsParams{PostID: 1, Number: 1})
	if err != nil || len(counts) != 2 || counts[0].Total != 1 || counts[1].Total != 1 {
		t.Errorf("ReactionCounts = %+v, %v; want one like and one boost", counts, err)
	}
	if n := must(q.InsertReaction(t.Context(), storedb.InsertReactionParams{PostID: 1, Number: 1, Kind: "like", ActorID: a5, ActivityIri: "https://x.example/like2", CreatedAt: 2})); n != 0 {
		t.Error("an account's second like of one object was stored")
	}
	if n := must(q.ReactionsFull(t.Context(), storedb.ReactionsFullParams{PostID: 1, Number: 1, Kind: "like", Max: 1})); n != 1 {
		t.Error("an object with one like is not full at 1")
	}
	if n := must(q.ReactionsFull(t.Context(), storedb.ReactionsFullParams{PostID: 1, Number: 1, Kind: "like", Max: 2})); n != 0 {
		t.Error("an object with one like is full at 2")
	}
	if r, err := q.ReactionByActivity(t.Context(), storedb.ReactionByActivityParams{ActivityIri: "https://x.example/like/" + strconv.FormatInt(a5, 10), ActorID: a5}); err != nil || r.Kind != "like" {
		t.Errorf("ReactionByActivity = %+v, %v", r, err)
	}
	_, err = q.DeleteReactionByActivity(t.Context(), storedb.DeleteReactionByActivityParams{ActivityIri: "https://x.example/like/" + strconv.FormatInt(a5, 10), ActorID: a6})
	noRow(t, "an Undo by another account", err)
	if r, err := q.DeleteReactionByActivity(t.Context(), storedb.DeleteReactionByActivityParams{ActivityIri: "https://x.example/like/" + strconv.FormatInt(a5, 10), ActorID: a5}); err != nil || r.Kind != "like" || r.PostID != 1 || r.Number != 1 {
		t.Errorf("DeleteReactionByActivity = %+v, %v", r, err)
	}
	if n, err := q.SetCountsChangedOfActorReactionsInBlog(t.Context(), storedb.SetCountsChangedOfActorReactionsInBlogParams{
		ChangedAt: 25, BlogID: 2, ActorIri: "https://liked.example/users/a5",
	}); err != nil || n != 0 {
		t.Errorf("SetCountsChangedOfActorReactionsInBlog for another blog changed %d posts, %v", n, err)
	}
	if n, err := q.SetCountsChangedOfActorReactionsInBlog(t.Context(), storedb.SetCountsChangedOfActorReactionsInBlogParams{
		ChangedAt: 25, BlogID: 1, ActorIri: "https://liked.example/users/a5",
	}); err != nil || n != 1 {
		t.Errorf("SetCountsChangedOfActorReactionsInBlog = %d, %v; want the one post a5 reacted to", n, err)
	}
	if n, err := q.DeleteReactionsOfActorInBlog(t.Context(), storedb.DeleteReactionsOfActorInBlogParams{ActorIri: "https://liked.example/users/a5", BlogID: 2}); err != nil || n != 0 {
		t.Errorf("a block by another blog dropped %d reactions, %v", n, err)
	}
	if n, err := q.DeleteReactionsOfActorInBlog(t.Context(), storedb.DeleteReactionsOfActorInBlogParams{ActorIri: "https://liked.example/users/a5", BlogID: 1}); err != nil || n != 1 {
		t.Errorf("DeleteReactionsOfActorInBlog = %d, %v; want the boost", n, err)
	}
	if n, err := q.DeleteReactionsOfDomain(t.Context(), storedb.DeleteReactionsOfDomainParams{KeyFrom: "example.liked.", KeyTo: "example.liked/", Max: 5}); err != nil || n != 1 {
		t.Errorf("DeleteReactionsOfDomain = %d, %v; want a6's like", n, err)
	}
	if n, err := q.SetPostCountsChanged(t.Context(), storedb.SetPostCountsChangedParams{ChangedAt: 40, ID: 1}); err != nil || n != 1 {
		t.Errorf("SetPostCountsChanged = %d, %v", n, err)
	}
	if n := must(q.SetPostCountsChanged(t.Context(), storedb.SetPostCountsChangedParams{ChangedAt: 30, ID: 1})); n != 1 {
		t.Error("SetPostCountsChanged changed no row")
	}
	if p, err := q.PostObject(t.Context(), 1); err != nil || p.CountsChangedAt != 40 {
		t.Errorf("PostObject = %+v, %v; want counts_changed_at not moved back", p, err)
	}
}

// postByPublicID checks that a post is found by its public ID, with the
// blog it is in now.
func (f *federationQueries) postByPublicID(t *testing.T) {
	s, q, num, noRow := f.s, f.q, f.num, f.noRow

	p, err := q.PostByPublicID(t.Context(), "first")
	if err != nil || p.ID != 1 || p.BlogID != 1 || p.BlogPublicID != "blog-blog1" || p.ObjectNumber != 0 {
		t.Fatalf("PostByPublicID = %+v, %v", p, err)
	}
	exec(t, s, `UPDATE posts SET blog_id = 2 WHERE id = 1`)
	if p, err := q.PostByPublicID(t.Context(), "first"); err != nil || p.BlogPublicID != "blog-blog2" {
		t.Errorf("PostByPublicID after a move: the blog is %s, want blog-blog2", p.BlogPublicID)
	}
	_, err = q.PostByPublicID(t.Context(), "nobody")
	noRow(t, "PostByPublicID of a post that is not there", err)
	for i := int64(1); i <= 2; i++ {
		if got, err := q.NewPostObject(t.Context(), storedb.NewPostObjectParams{ObjectPublishedAt: num(50 + i), ID: 1}); err != nil || got != i {
			t.Errorf("NewPostObject = %d, %v; want %d", got, err, i)
		}
	}
	if p, err := q.PostObject(t.Context(), 1); err != nil || p.ObjectPublishedAt.Int64 != 52 {
		t.Errorf("object_published_at = %d, want 52", p.ObjectPublishedAt.Int64)
	}
	exec(t, s, `UPDATE posts SET blog_id = 1 WHERE id = 1`)
}

// blocks checks that the blocks are kept once and lifted by their public
// ID.
func (f *federationQueries) blocks(t *testing.T) {
	q, must, want, noRow := f.q, f.must, f.want, f.noRow

	add := storedb.InsertBlogBlockParams{PublicID: "k1", BlogID: 1, ActorIri: "https://far.example/users/a1", Handle: "a1@far.example", CreatedAt: 1}
	if n, err := q.InsertBlogBlock(t.Context(), add); err != nil || n != 1 {
		t.Fatalf("InsertBlogBlock = %d, %v", n, err)
	}
	add.PublicID = "k2"
	if n := must(q.InsertBlogBlock(t.Context(), add)); n != 0 {
		t.Error("an account was blocked twice")
	}
	want(t, "CountBlocksOfBlog", mustCount(q.CountBlocksOfBlog(t.Context(), 1)), 1)
	if b, err := q.BlockOfBlog(t.Context(), storedb.BlockOfBlogParams{BlogID: 1, ActorIri: add.ActorIri}); err != nil || b.PublicID != "k1" {
		t.Errorf("BlockOfBlog = %+v, %v", b, err)
	}
	if bs, err := q.BlocksOfBlog(t.Context(), storedb.BlocksOfBlogParams{BlogID: 1, After: 0, Max: 5}); err != nil || len(bs) != 1 {
		t.Errorf("BlocksOfBlog = %+v, %v", bs, err)
	}
	_, err := q.BlockOfBlogByPublicID(t.Context(), storedb.BlockOfBlogByPublicIDParams{PublicID: "k1", BlogID: 2})
	noRow(t, "BlockOfBlogByPublicID of another blog's block", err)
	if k, err := q.BlockOfBlogByPublicID(t.Context(), storedb.BlockOfBlogByPublicIDParams{PublicID: "k1", BlogID: 1}); err != nil ||
		k.ActorIri != add.ActorIri || k.Handle != add.Handle {
		t.Errorf("BlockOfBlogByPublicID = %+v, %v; want the block", k, err)
	}
	if n := must(q.DeleteBlogBlock(t.Context(), storedb.DeleteBlogBlockParams{PublicID: "k1", BlogID: 2})); n != 0 {
		t.Error("another blog lifted the block")
	}
	if n := must(q.DeleteBlogBlock(t.Context(), storedb.DeleteBlogBlockParams{PublicID: "k1", BlogID: 1})); n != 1 {
		t.Error("the block was not lifted")
	}
}

// failingServerDays checks that a server's failing days are counted once
// each, and a delivery starts them again.
func (f *federationQueries) failingServerDays(t *testing.T) {
	q, num := f.q, f.num

	fail := func(host string, at, day int64) {
		t.Helper()
		if err := q.RecordFailed(t.Context(), storedb.RecordFailedParams{Host: host, FailedAt: num(at), FailedDay: num(day)}); err != nil {
			t.Fatal(err)
		}
	}
	// Three failures on day 1, one on day 3, and one late, on day 2.
	for _, f := range [][2]int64{{10, 1}, {20, 1}, {30, 1}, {40, 3}, {50, 2}} {
		fail("dead.example", f[0], f[1])
	}
	if h, err := q.RemoteHost(t.Context(), "dead.example"); err != nil || h.FailingSince.Int64 != 10 ||
		h.FailingDays.Int64 != 2 || h.LastFailedDay.Int64 != 3 {
		t.Errorf("RemoteHost = %+v, %v; want failing since 10, on 2 days, the last day 3", h, err)
	}
	fail("late.example", 60, 4)
	dead := func(days int64) []string {
		t.Helper()
		hosts, err := q.DeadHosts(t.Context(), storedb.DeadHostsParams{Days: num(days), Max: 5})
		if err != nil {
			t.Fatal(err)
		}
		return hosts
	}
	if got := dead(2); !slices.Equal(got, []string{"dead.example"}) {
		t.Errorf("DeadHosts of 2 days = %v, want dead.example alone", got)
	}
	if got := dead(3); len(got) != 0 {
		t.Errorf("DeadHosts of 3 days = %v, want none", got)
	}
	if failing, err := q.FailingHosts(t.Context(), 5); err != nil || len(failing) != 2 || failing[0].Host != "dead.example" {
		t.Errorf("FailingHosts = %+v, %v; want both, the longest first", failing, err)
	}
	if err := q.RecordDelivered(t.Context(), storedb.RecordDeliveredParams{Host: "dead.example", DeliveredAt: num(70)}); err != nil {
		t.Fatal(err)
	}
	if h, err := q.RemoteHost(t.Context(), "dead.example"); err != nil || h.FailingSince.Valid || h.FailingDays.Valid ||
		h.LastFailedDay.Valid || h.DeliveredAt.Int64 != 70 {
		t.Errorf("RemoteHost after a delivery = %+v, %v; want it no longer failing", h, err)
	}
	// Failing again on day 4 counts from one.
	fail("dead.example", 80, 4)
	if h, err := q.RemoteHost(t.Context(), "dead.example"); err != nil || h.FailingSince.Int64 != 80 || h.FailingDays.Int64 != 1 {
		t.Errorf("RemoteHost failing again = %+v, %v; want failing since 80, on 1 day", h, err)
	}
	for _, h := range []string{"dead.example", "late.example"} {
		if n, err := q.DeleteRemoteHost(t.Context(), h); err != nil || n != 1 {
			t.Errorf("DeleteRemoteHost(%s) = %d, %v", h, n, err)
		}
	}
}

// accountSweep checks that the sweep deletes the accounts no row names, the
// longest unused first.
func (f *federationQueries) accountSweep(t *testing.T) {
	s, q, must, want, a1, a2, a3, a4, a7 := f.s, f.q, f.must, f.want, f.a1, f.a2, f.a3, f.a4, f.a7

	exec(t, s, `UPDATE remote_actors SET used_at = 1`)
	exec(t, s, `UPDATE remote_actors SET used_at = 2 WHERE id = ?`, a7)
	// a1, a2 and a3 follow blog 1; a4 is mentioned; a7 follows blog 2; the
	// reactions of a5 and a6 are gone.
	if n, err := q.DeleteUnusedRemoteActors(t.Context(), storedb.DeleteUnusedRemoteActorsParams{UsedBefore: 100, Max: 1}); err != nil || n != 1 {
		t.Fatalf("DeleteUnusedRemoteActors = %d, %v; want a batch of 1", n, err)
	}
	if n := must(q.DeleteUnusedRemoteActors(t.Context(), storedb.DeleteUnusedRemoteActorsParams{UsedBefore: 100, Max: 10})); n != 1 {
		t.Errorf("the rest of the sweep deleted %d accounts, want 1: a5 and a6 are the two no row names", n)
	}
	for _, a := range []int64{a1, a2, a3, a4, a7} {
		if _, err := q.RemoteActorByID(t.Context(), a); err != nil {
			t.Errorf("an account a row names was swept: %v", err)
		}
	}
	if n, err := q.DeleteRemoteActorByIRI(t.Context(), "https://far.example/users/a1"); err != nil || n != 1 {
		t.Errorf("DeleteRemoteActorByIRI = %d, %v", n, err)
	}
	want(t, "followers of far.example left", mustCount(q.CountFollowersOfHost(t.Context(), "far.example")), 1)
}

// mustCount returns n, and panics on an error, for a count a test reads
// beside others.
func mustCount(n int64, err error) int64 {
	if err != nil {
		panic(err)
	}
	return n
}

// TestFederationQueryPlans: the walks federation makes read the rows they
// are for, in an index's order and sorting none: a blog's followers a page
// at a time, an activity's inboxes a batch at a time, the servers that
// have failed longest, and a post's reactions; an Undo finds its reaction
// by the activity's index, and the inbox's post is found by its public ID.
// The query files are read by TestNoQueryScans whole, which this names
// the queries of.
func TestFederationQueryPlans(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, filepath.Join(t.TempDir(), "pisati.db"))
	for file, want := range map[string]map[string]string{
		"remote.sql": {
			"FollowersOfBlog":                   "followers_by_blog (blog_id=? AND id>?)",
			"FollowersOfBlogPage":               "followers_by_blog (blog_id=?)",
			"FollowerOfBlogByPublicID":          "sqlite_autoindex_followers_1 (public_id=?)",
			"BlockOfBlogByPublicID":             "sqlite_autoindex_blog_blocks_1 (public_id=?)",
			"PostByPublicID":                    "sqlite_autoindex_posts_1 (public_id=?)",
			"ReactionCounts":                    "PRIMARY KEY (post_id=? AND number=?)",
			"ReactionsFull":                     "PRIMARY KEY (post_id=? AND number=? AND kind=?)",
			"DeleteFollowersOfDomain":           "remote_actors_by_host_key (host_key>? AND host_key<?)",
			"DeleteReactionsOfDomain":           "remote_actors_by_host_key (host_key>? AND host_key<?)",
			"SetCountsChangedOfDomainReactions": "remote_actors_by_host_key (host_key>? AND host_key<?)",
			"CountFollowersOfBlog":              "followers_by_blog (blog_id=?)",
		},
		"outbox.sql": {
			"OutboxInboxesOf":           "outbox_inboxes_by_outbox (outbox_id=? AND id>?)",
			"DeleteOutboxInboxesOfHost": "outbox_inboxes_by_host (host=?)",
			"DeleteOutboxOfPost":        "outbox_by_post (post_id=?)",
		},
		"federation.sql": {
			"DeadHosts":                "remote_hosts_by_failing_days (failing_days>?)",
			"FederationDomainsOfList":  "federation_domains_by_list (list=? AND domain>?)",
			"DeleteUnusedRemoteActors": "remote_actors_by_used (used_at<?)",
			"RemoteActorIDsOfDomain":   "remote_actors_by_host_key (host_key>? AND host_key<?)",
			"EraseDepartedKeys":        "local_actors_departed_keyed",
		},
	} {
		queries := queriesIn(t, file)
		for name, index := range want {
			query, ok := queries[name]
			if !ok {
				t.Errorf("%s holds no %s", file, name)
				continue
			}
			plan := planOf(t, s, name, query)
			if joined := strings.Join(plan, "; "); !strings.Contains(joined, index) {
				t.Errorf("%s's plan is %q, want it to use %s", name, joined, index)
			}
			for _, step := range plan {
				if strings.Contains(step, "TEMP B-TREE") {
					t.Errorf("%s sorts: %q", name, step)
				}
			}
		}
	}
}
