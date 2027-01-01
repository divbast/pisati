// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package storetest_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/storetest"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// freshStore returns a store in a new state directory that Migrate has
// brought to Pisati's schema from empty, as every test did before there
// was a template.
func freshStore(t *testing.T) *store.Store {
	t.Helper()
	state, err := config.ParseStateDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	lock, err := store.AcquireLock(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(t.Context(), store.DatabasePath(state))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	_, _, err = s.Migrate(t.Context(), lock)
	if err := errors.Join(err, lock.Release()); err != nil {
		t.Fatal(err)
	}
	return s
}

// rows returns every row query reads from s, each as its columns' text
// joined by a tab.
func rows(t *testing.T, s *store.Store, query string) []string {
	t.Helper()
	rs, err := s.DB().QueryContext(t.Context(), query)
	if err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	defer func() {
		if err := rs.Close(); err != nil {
			t.Error(err)
		}
	}()
	cols, err := rs.Columns()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for rs.Next() {
		vals := make([]any, len(cols))
		texts := make([]*string, len(cols))
		for i := range vals {
			vals[i] = &texts[i]
		}
		if err := rs.Scan(vals...); err != nil {
			t.Fatal(err)
		}
		line := make([]string, len(cols))
		for i, s := range texts {
			if s == nil {
				line[i] = "NULL"
			} else {
				line[i] = *s
			}
		}
		out = append(out, strings.Join(line, "\t"))
	}
	if err := rs.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// What a migrated database holds that the tests may rely on: its schema,
// the versions of both schemas, and the rows the migrations write.
var sameQueries = []string{
	`SELECT type, name, tbl_name, sql FROM sqlite_schema ORDER BY type, name`,
	`SELECT version_id, is_applied FROM goose_db_version ORDER BY id`,
	`SELECT line, version FROM river_migration ORDER BY line, version`,
	`SELECT * FROM site_settings`,
	`SELECT * FROM name_failure_count`,
	`SELECT * FROM embed_hosts ORDER BY host`,
	`PRAGMA journal_mode`,
	`PRAGMA foreign_keys`,
}

func TestStoreIsAFreshMigration(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	var tmpl storetest.Template
	fresh := freshStore(t)
	copied, dir := tmpl.Store(t)
	if err := copied.CheckSchema(t.Context()); err != nil {
		t.Errorf("CheckSchema of the copy: %v", err)
	}
	for _, q := range sameQueries {
		if got, want := rows(t, copied, q), rows(t, fresh, q); !slices.Equal(got, want) {
			t.Errorf("%s on the copy:\n%s\nwant, as on a fresh migration:\n%s", q, strings.Join(got, "\n"),
				strings.Join(want, "\n"))
		}
	}
	if got, want := copied.Path(), filepath.Join(dir, "pisati.db"); got != want {
		t.Errorf("the copy's path = %s, want %s", got, want)
	}
}

func TestStoresAreTheirOwn(t *testing.T) {
	t.Parallel()
	var tmpl storetest.Template
	a, dirA := tmpl.Store(t)
	b, dirB := tmpl.Store(t)
	if dirA == dirB {
		t.Fatalf("two stores share the directory %s", dirA)
	}
	if _, err := a.DB().ExecContext(t.Context(), `CREATE TABLE only_in_a (x)`); err != nil {
		t.Fatal(err)
	}
	if got := rows(t, b, `SELECT name FROM sqlite_schema WHERE name = 'only_in_a'`); len(got) != 0 {
		t.Errorf("a table made in one store shows in the other: %v", got)
	}
	// The template is copied, never handed out: a third store is as the
	// first two began.
	c, _ := tmpl.Store(t)
	if got := rows(t, c, `SELECT name FROM sqlite_schema WHERE name = 'only_in_a'`); len(got) != 0 {
		t.Errorf("a table made in one store shows in a later one: %v", got)
	}
}

func TestOpenWritesAtThePath(t *testing.T) {
	t.Parallel()
	var tmpl storetest.Template
	path := filepath.Join(t.TempDir(), "pisati.db")
	s := tmpl.Open(t, path)
	if err := s.CheckSchema(t.Context()); err != nil {
		t.Errorf("CheckSchema: %v", err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Errorf("the copy's mode = %v, want -rw-------", mode)
	}
	// The state directory holds the lock file, as one Migrate ran in does.
	if _, err := os.Stat(filepath.Join(filepath.Dir(path), "pisati.lock")); errors.Is(err, fs.ErrNotExist) {
		t.Error("no pisati.lock beside the copy")
	}
}

// TestWriteLeavesTheCopyClosed: Write leaves only the copy and the lock
// file in the state directory, nothing holding either, and the copy opens
// at Pisati's schema.
func TestWriteLeavesTheCopyClosed(t *testing.T) {
	t.Parallel()
	var tmpl storetest.Template
	dir := t.TempDir()
	path := filepath.Join(dir, "pisati.db")
	tmpl.Write(t, path)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if !slices.Equal(names, []string{"pisati.db", "pisati.lock"}) {
		t.Errorf("the state directory holds %v, want the copy and the lock file alone", names)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Errorf("the copy's mode = %v, want -rw-------", mode)
	}
	state, err := config.ParseStateDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := store.AcquireLock(t.Context(), state)
	if err != nil {
		t.Fatalf("the lock is still held once Write returned: %v", err)
	}
	t.Cleanup(func() {
		if err := lock.Release(); err != nil {
			t.Error(err)
		}
	})
	s, err := store.Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := s.CheckSchema(t.Context()); err != nil {
		t.Errorf("CheckSchema of the copy: %v", err)
	}
}

func TestBulkPutsTheCacheBack(t *testing.T) {
	t.Parallel()
	var tmpl storetest.Template
	s, _ := tmpl.Store(t)
	c, err := s.DB().Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	var was int64
	if err := c.QueryRowContext(t.Context(), "PRAGMA cache_size").Scan(&was); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	storetest.Bulk(t, s, `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < 3)
		INSERT INTO embed_hosts (host) SELECT 'bulk' || i || '.example' FROM n`)
	if n := rows(t, s, `SELECT count(*) FROM embed_hosts WHERE host LIKE 'bulk%'`); len(n) != 1 || n[0] != "3" {
		t.Errorf("Bulk stored %v rows, want 3", n)
	}
	if st := s.DB().Stats(); st.OpenConnections != 1 {
		t.Fatalf("%d connections open, want the one Bulk used", st.OpenConnections)
	}
	if got := rows(t, s, `PRAGMA cache_size`); len(got) != 1 || got[0] != strconv.FormatInt(was, 10) {
		t.Errorf("the cache size after Bulk is %v, want %d as before", got, was)
	}
}
