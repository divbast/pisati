// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package tokenizer_test

import (
	"database/sql"
	"slices"
	"testing"

	"github.com/ncruces/go-sqlite3/driver"

	"github.com/pisati-platform/pisati/internal/tokenizer"
)

// The rows of the table openDocs makes, by their rowid.
const (
	english = iota + 1
	persian
	chinese
	japanese
	fullWidth
	korean
	variant
)

// openDocs opens an in-memory database whose connections have the
// tokenizer registered, with a table of documents in several scripts.
func openDocs(t *testing.T) *sql.DB {
	t.Helper()
	db, err := driver.Open("file::memory:", tokenizer.Register)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	// Each connection to :memory: is a database of its own.
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(t.Context(),
		`CREATE VIRTUAL TABLE docs USING fts5(body, tokenize='`+tokenizer.Name+`')`); err != nil {
		t.Fatal(err)
	}
	for id, body := range map[int]string{
		english:   "The café on the Straße",
		persian:   "کتابخانهٔ ملی ایران",
		chinese:   "我在東京都工作",
		japanese:  "日本語を話す",
		fullWidth: "Ｆｕｌｌ width",
		korean:    "한국어 검색",
		variant:   "葛\U000E0100城に住む",
	} {
		if _, err := db.ExecContext(t.Context(), `INSERT INTO docs(rowid, body) VALUES (?, ?)`, id, body); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

// match returns the rowids of the documents query matches, in order.
func match(t *testing.T, db *sql.DB, query string) []int {
	t.Helper()
	rows, err := db.QueryContext(t.Context(), `SELECT rowid FROM docs WHERE docs MATCH ? ORDER BY rowid`, query)
	if err != nil {
		t.Fatalf("MATCH %s: %v", query, err)
	}
	var ids []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	return ids
}

func TestRegisterMakesFTS5Work(t *testing.T) {
	db := openDocs(t)
	for query, want := range map[string][]int{
		`"京"`:       {chinese},
		`"東京"`:      {chinese},
		`"東京都"`:     {chinese},
		`"cafe"`:    {english},
		`"STRASSE"`: {english},
		`"ملی"`:     {persian},
		`"話す"`:      {japanese},
		`"full"`:    {fullWidth},
		`"한국어"`:     {korean},
		`"葛城"`:      {variant},
		`"住む"`:      {variant},
	} {
		if got := match(t, db, query); !slices.Equal(got, want) {
			t.Errorf("MATCH %s found rows %v, want %v", query, got, want)
		}
	}

	for query, want := range map[string]string{
		`"東京都"`:  "我在[東京都]工作",
		`"京"`:    "我在東[京]都工作",
		`"full"`: "[Ｆｕｌｌ] width",
		`"cafe"`: "The [café] on the Straße",
	} {
		var got string
		if err := db.QueryRowContext(t.Context(),
			`SELECT highlight(docs, 0, '[', ']') FROM docs WHERE docs MATCH ?`, query).Scan(&got); err != nil {
			t.Fatalf("highlight for %s: %v", query, err)
		}
		if got != want {
			t.Errorf("highlight for %s = %q, want %q", query, got, want)
		}
	}
}

func TestRegisterRefusesArguments(t *testing.T) {
	db := openDocs(t)
	if _, err := db.ExecContext(t.Context(),
		`CREATE VIRTUAL TABLE other USING fts5(body, tokenize='`+tokenizer.Name+` x')`); err == nil {
		t.Error("a tokenizer given an argument was accepted")
	}
}

// TestQueryOfOneCJKRuneMatches checks that a query of one CJK rune finds
// it anywhere in a run, the last rune of a run included.
func TestQueryOfOneCJKRuneMatches(t *testing.T) {
	db := openDocs(t)
	for query, want := range map[string]int{
		`"我"`: chinese, `"東"`: chinese, `"京"`: chinese, `"作"`: chinese,
		`"日"`: japanese, `"す"`: japanese,
		`"한"`: korean, `"어"`: korean, `"검"`: korean,
		`"葛"`: variant, `"城"`: variant, `"む"`: variant,
	} {
		if got := match(t, db, query); !slices.Equal(got, []int{want}) {
			t.Errorf("MATCH %s found rows %v, want [%d]", query, got, want)
		}
	}
}

// TestQueryPhraseOfCJKMatchesInOrder checks that a phrase of CJK runes
// matches only those runes, in that order.
func TestQueryPhraseOfCJKMatchesInOrder(t *testing.T) {
	db := openDocs(t)
	for query, want := range map[string][]int{
		`"京東"`:  nil,
		`"東都"`:  nil,
		`"京都工"`: {chinese},
		`"国語"`:  nil,
	} {
		if got := match(t, db, query); !slices.Equal(got, want) {
			t.Errorf("MATCH %s found rows %v, want %v", query, got, want)
		}
	}
}
