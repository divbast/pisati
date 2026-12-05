// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package store_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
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
	s := migratedStore(t, filepath.Join(t.TempDir(), "pisati.db"))
	files, err := fs.Glob(os.DirFS("queries"), "*.sql")
	if err != nil || len(files) == 0 {
		t.Fatalf("the query files: %v, %v", files, err)
	}
	all := map[string]map[string]string{"search.go": searchQueries(t)}
	for _, file := range files {
		all[file] = queriesIn(t, file)
	}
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
	if n := len(searchQueries(t)); n != 10 {
		t.Errorf("search.go holds %d queries, want 10: 8 searches and 2 snippets", n)
	}
}

// scansAllowed are the scans a query may make, by its name, each for the
// reason beside it.
var scansAllowed = map[string][]string{
	// The names whose last failure is oldest are dropped first: the scan
	// reads the time index from its oldest end, and stops at the LIMIT.
	"DropOldestNames": {"SCAN old USING COVERING INDEX name_failures_by_time"},
	// The embed-host list is read whole, for it is the whole table, of
	// at most 50 rows: the key's order is the list's.
	"EmbedHosts": {"SCAN embed_hosts"},
	// pisati serve counts every account and every blog once as it starts,
	// to refuse a single site that holds more than one: a count reads the
	// whole of the smallest index, once.
	"CountAccountsAndBlogs": {
		"SCAN users USING COVERING INDEX users_by_invite", "SCAN blogs USING COVERING INDEX blogs_by_renderer",
	},
	// The reader and its feed walk every published post from the one that
	// went public last, by posts_by_first_public, and drop what is not
	// listed: the walk stops at the LIMIT, and the request's time limit
	// bounds it where few posts are listed.
	"ReaderPosts":     {"SCAN p USING INDEX posts_by_first_public"},
	"ReaderFeedPosts": {"SCAN p USING INDEX posts_by_first_public"},
}

// TestCursorQueriesNeverSort: each query a rerender job walks its rows
// with reads them in the order of an index, so that no batch sorts every
// row that matches; and the write transaction's re-reads take one row by
// its key.
func TestCursorQueriesNeverSort(t *testing.T) {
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

// TestBlogOrderNeverSorts: a blog's home, archive and a novel's
// neighbours walk its posts in the blog's order, by posts_by_blog_order,
// so that a page reads its own rows and sorts none, however many posts the
// blog has. A tag's pages sort the posts with that tag alone.
func TestBlogOrderNeverSorts(t *testing.T) {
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
