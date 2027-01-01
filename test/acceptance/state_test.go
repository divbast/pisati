// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance_test

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ncruces/go-sqlite3/driver"
	"github.com/pisati-platform/ci/harness"
)

// The files Pisati keeps in the state directory, each of which it writes
// on its first start: the database, the lock a running Pisati holds, and
// the main key it generates when none is configured.
const (
	database = "pisati.db"
	lock     = "pisati.lock"
	mainKey  = "keys/main.key"
)

// written are those files.
var written = []string{database, lock, mainKey}

// TestStatePersists serves from a fresh volume, stops that container, and
// checks what Pisati wrote there is its user's alone: every file 0600,
// every directory 0700. It checks the modes once the container has
// stopped, not while it serves: a serving Pisati keeps writing its
// write-ahead log, and a copy of the live directory can catch the log
// in the middle of a write, which fails Podman's cp. It then runs pisati
// migrate on the volume in a second, and serves the volume again from a third, which it stops too. Nothing in
// a migrate with nothing to do writes to the database, so the second must
// leave it exactly as the first left it, byte for byte: a database made
// anew, as when the state did not persist, differs. A serve start with
// nothing due writes only River's records of its leader and its queue,
// for as long as it runs, so the third is compared table by table: the
// schema whole, River's job tables included, and every table but River's,
// row by row. The third must also start with the main key the first
// generated. The two that serve are given a setup token, with which the
// site serves its pages while it has no owner.
func TestStatePersists(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	ctx := t.Context()
	checks := harness.NewChecks(t)
	state := stateMount(t, e)
	tokened := withSetupToken(t, e, image, serving(image, state))

	first, err := e.Serve(ctx, t, &harness.ServeSpec{Run: tokened, AppPort: appPort})
	if err != nil {
		checks.True("the first container serves", false, err.Error())
		return
	}
	harness.StatusIs(t, first, "GET / from the first container answers 200", http.StatusOK, "/")
	left, ok := stopAndCopy(ctx, t, checks, e, first.C, "the first container")
	if !ok {
		return
	}
	for _, name := range written {
		_, ok := left[name]
		checks.True("the first start wrote "+name, ok, listed(left))
	}
	for _, name := range slices.Sorted(maps.Keys(left)) {
		f := left[name]
		want := fs.FileMode(0o600)
		if f.mode.IsDir() {
			want = fs.ModeDir | 0o700
		}
		harness.Equal(checks, "only Pisati's user may use "+name+" in the state directory", want.String(), f.mode.String())
	}

	spec := serving(image, state)
	spec.Network = "none"
	spec.Entrypoint = []string{binary, "migrate"}
	migrate, err := e.Start(ctx, t, &spec)
	if err != nil {
		checks.True("pisati migrate starts on the volume", false, err.Error())
		return
	}
	code, err := migrate.WaitExit(ctx, harness.ServeWithin)
	if err != nil {
		checks.True("pisati migrate exits", false, err.Error())
		return
	}
	harness.Equal(checks, "pisati migrate exits 0", 0, code)
	migrated, err := copyOut(ctx, e, migrate, stateDir)
	if err != nil {
		checks.True("the state directory pisati migrate left can be read", false, err.Error())
		return
	}
	same(checks, "pisati migrate leaves the database the first start left", database, left, migrated)

	third, err := e.Serve(ctx, t, &harness.ServeSpec{Run: tokened, AppPort: appPort})
	if err != nil {
		checks.True("a third container serves from the same volume", false, err.Error())
		return
	}
	harness.StatusIs(t, third, "GET / from the third container answers 200", http.StatusOK, "/")
	last, ok := stopAndCopy(ctx, t, checks, e, third.C, "the third container")
	if !ok {
		return
	}
	same(checks, "the third container starts with the main key the first generated", mainKey, left, last)
	sameTables(ctx, t, checks, "the third container", left, last)
}

// sameTables checks that the database in got, the copy of the state
// directory that the container what left, holds what the one in want
// holds: the same schema, River's job tables included, and the same rows,
// in an order fixed by every column, in each table but River's, and in
// sqlite_sequence but for River's tables' counters. River writes its
// records of its leader and its queue for as long as Pisati serves. Each copy is opened read-only and immutable, so that reading it
// writes nothing to it. Its details give counts alone, never a row.
func sameTables(ctx context.Context, tb testing.TB, checks *harness.Checks, what string, want, got map[string]copied) {
	tb.Helper()
	w, inWant := want[database]
	g, inGot := got[database]
	if !inWant || !inGot || len(w.data) == 0 || len(g.data) == 0 {
		checks.True(what+" leaves a database to compare", false, fmt.Sprintf("%s in the first: %t; in the second: %t",
			database, inWant, inGot))
		return
	}
	first, err := openCopy(tb, "first", w.data)
	if err != nil {
		checks.True("the first container's database opens", false, err.Error())
		return
	}
	second, err := openCopy(tb, "second", g.data)
	if err != nil {
		checks.True(what+"'s database opens", false, err.Error())
		return
	}
	schemaQuery := `SELECT type, name, tbl_name, rootpage, coalesce(sql, '') FROM sqlite_schema ORDER BY type, name`
	if !sameRows(ctx, checks, what+" leaves the schema as the first left it", first, second, schemaQuery) {
		return
	}
	tables, err := namesOf(ctx, first, `SELECT name FROM sqlite_schema WHERE type = 'table'
		AND name NOT LIKE 'river\_%' ESCAPE '\' ORDER BY name`)
	if err != nil {
		checks.True("the first container's tables can be listed", false, err.Error())
		return
	}
	virtual, err := namesOf(ctx, first, `SELECT name FROM sqlite_schema WHERE type = 'table'
		AND sql LIKE 'CREATE VIRTUAL TABLE%' ORDER BY name`)
	if err != nil {
		checks.True("the first container's virtual tables can be listed", false, err.Error())
		return
	}
	for _, name := range tables {
		if slices.Contains(virtual, name) {
			// This connection has no Pisati tokenizer, so SQLite cannot open
			// a full-text table here. Its content lives in its shadow
			// tables, compared below like any other; its definition is
			// compared in the schema above.
			for _, shadow := range []string{"_config", "_data", "_docsize", "_idx"} {
				checks.True("the shadow table "+name+shadow+" of the virtual table "+name+" is compared",
					slices.Contains(tables, name+shadow), "")
			}
			continue
		}
		columns, err := namesOf(ctx, first, `SELECT name FROM pragma_table_info(?) ORDER BY cid`, name)
		if err != nil || len(columns) == 0 {
			checks.True("the columns of "+name+" can be listed", false, fmt.Sprint(err))
			continue
		}
		order := make([]string, 0, len(columns))
		for _, c := range columns {
			order = append(order, quoted(c))
		}
		query := "SELECT * FROM " + quoted(name)
		if name == "sqlite_sequence" {
			// River's job and notification tables count their IDs here too,
			// which any job River queues moves.
			query += ` WHERE name NOT LIKE 'river\_%' ESCAPE '\'`
		}
		query += " ORDER BY " + strings.Join(order, ", ")
		sameRows(ctx, checks, what+" leaves the table "+name+" as the first left it", first, second, query)
	}
}

// sameRows checks, as what, that query returns the same rows from want
// and got, and reports whether it does.
func sameRows(ctx context.Context, checks *harness.Checks, what string, want, got *sql.DB, query string) bool {
	w, err := rowsOf(ctx, want, query)
	if err != nil {
		checks.True(what, false, err.Error())
		return false
	}
	g, err := rowsOf(ctx, got, query)
	if err != nil {
		checks.True(what, false, err.Error())
		return false
	}
	found := fmt.Sprintf("the same %d rows", len(g))
	ok := slices.Equal(w, g)
	if !ok {
		first := 0
		for first < min(len(w), len(g)) && w[first] == g[first] {
			first++
		}
		found = fmt.Sprintf("%d rows, against %d in the first; the first that differs is row %d", len(g), len(w), first+1)
	}
	checks.True(what, ok, found)
	return ok
}

// openCopy writes data, a copy of a database, to a file of its own named
// name, and opens it read-only and immutable: SQLite then takes no lock
// and writes nothing, not even a journal.
func openCopy(tb testing.TB, name string, data []byte) (*sql.DB, error) {
	tb.Helper()
	path := filepath.Join(tb.TempDir(), name+".db")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return nil, err
	}
	dsn := url.URL{Scheme: "file", Path: path, RawQuery: url.Values{"mode": {"ro"}, "immutable": {"1"}}.Encode()}
	db, err := driver.Open(dsn.String())
	if err != nil {
		return nil, err
	}
	tb.Cleanup(func() {
		if err := db.Close(); err != nil {
			tb.Errorf("close the copy %s: %v", path, err)
		}
	})
	return db, nil
}

// rowsOf returns each row query returns from db, as one string that
// holds each of its values, typed.
func rowsOf(ctx context.Context, db *sql.DB, query string, args ...any) (_ []string, err error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()
	columns, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	var all []string
	values := make([]any, len(columns))
	for rows.Next() {
		into := make([]any, len(columns))
		for i := range values {
			into[i] = &values[i]
		}
		if err := rows.Scan(into...); err != nil {
			return nil, err
		}
		parts := make([]string, 0, len(values))
		for _, v := range values {
			parts = append(parts, fmt.Sprintf("%#v", v))
		}
		all = append(all, strings.Join(parts, "\x00"))
	}
	return all, rows.Err()
}

// namesOf returns the one text column of each row query returns from db.
func namesOf(ctx context.Context, db *sql.DB, query string, args ...any) (_ []string, err error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

// quoted returns name as an SQL identifier, in double quotes.
func quoted(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

// stopAndCopy stops c, named what, checks that it exits 0, and returns
// what its state directory holds then, once everything Pisati holds open
// is closed: its write-ahead log is then in the database itself. It says
// whether there was a state directory to read.
func stopAndCopy(ctx context.Context, tb testing.TB, checks *harness.Checks, e harness.Engine, c *harness.Container, what string) (map[string]copied, bool) {
	tb.Helper()
	out, _, err := stop(ctx, e, c)
	checks.True(what+" stops", err == nil, string(out))
	code, err := c.WaitExit(ctx, time.Second)
	if err != nil {
		checks.True(what+" exits", false, err.Error())
		return nil, false
	}
	harness.Equal(checks, what+" exits 0", 0, code)
	files, err := copyOut(ctx, e, c, stateDir)
	if err != nil {
		checks.True("the state directory "+what+" left can be read", false, err.Error())
		return nil, false
	}
	return files, true
}

// same checks that the file name, in the state directory, is in both want
// and got, not empty, and the same bytes in each. Its detail gives sizes
// alone, never the content, which holds the main key.
func same(checks *harness.Checks, what, name string, want, got map[string]copied) {
	w, inWant := want[name]
	g, inGot := got[name]
	ok := inWant && inGot && len(w.data) > 0 && bytes.Equal(w.data, g.data)
	found := fmt.Sprintf("the same %d bytes", len(g.data))
	switch {
	case !inWant || !inGot:
		found = fmt.Sprintf("%s in the first: %t; in the second: %t", name, inWant, inGot)
	case !ok:
		found = fmt.Sprintf("%d bytes, which differ from the %d the first left", len(g.data), len(w.data))
	}
	checks.True(what, ok, found)
}

// listed returns the names files holds, sorted, for a check's detail.
func listed(files map[string]copied) string {
	return strings.Join(slices.Sorted(maps.Keys(files)), ", ")
}
