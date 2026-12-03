// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package store_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestNoQueryScans: no query of any query file scans a table, so that
// each reads the rows it is for however many others there are. The plan
// of a query that reads no table, as an INSERT's VALUES is, is a scan of
// a constant row, which is no table's. A query that reads an index in
// its order, from one end, for as many rows as its LIMIT asks, is named
// below with why.
func TestNoQueryScans(t *testing.T) {
	s := migratedStore(t, filepath.Join(t.TempDir(), "pisati.db"))
	files, err := fs.Glob(os.DirFS("queries"), "*.sql")
	if err != nil || len(files) == 0 {
		t.Fatalf("the query files: %v, %v", files, err)
	}
	for _, file := range files {
		queries := queriesIn(t, file)
		if len(queries) == 0 {
			t.Errorf("%s holds no query", file)
		}
		for name, query := range queries {
			for _, step := range planOf(t, s, name, query) {
				if strings.HasPrefix(step, "SCAN") && step != "SCAN CONSTANT ROW" && !slices.Contains(scansAllowed[name], step) {
					t.Errorf("%s: %s scans: %q", file, name, step)
				}
			}
		}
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
