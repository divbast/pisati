// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/ncruces/go-sqlite3"

	"github.com/divbast/pisati/internal/core/search"
)

// The searches of the two full-text indexes, written here rather than in
// a queries file: sqlc reads the index's name, which FTS5's MATCH,
// snippet() and bm25() take as their first argument, as a column, and
// refuses them. Each is named as sqlc names a query, so that the plan
// test reads them from this file as it reads the queries files.
//
// Every one binds, in order: the snippet's marks and its most tokens, the
// MATCH text, what the query filters by, if anything, the three weights,
// and the most hits. So the numbers are search's constants, and the SQL
// holds none of them.
//
// Every one orders by score, then newest post first, then newest document:
// hits that score the same come in one order, and a page cut from the
// list holds each hit once. A post's number, not its document's, as the
// writer's documents are written by jobs that run side by side, in no
// order of their posts.
const (
	searchWordsInBlog = `-- name: SearchWordsInBlog :many
SELECT d.post_id, d.audience, snippet(search_words, -1, ?, ?, '…', ?)
FROM search_words
JOIN search_docs AS d ON d.id = search_words.rowid
WHERE search_words MATCH ? AND d.blog_id = ? AND d.audience = 'public'
ORDER BY bm25(search_words, ?, ?, ?), d.post_id DESC, d.id DESC
LIMIT ?`

	searchWordsListed = `-- name: SearchWordsListed :many
SELECT d.post_id, d.audience, snippet(search_words, -1, ?, ?, '…', ?)
FROM search_words
JOIN search_docs AS d ON d.id = search_words.rowid
JOIN blogs AS b ON b.id = d.blog_id
JOIN users AS u ON u.id = b.user_id
WHERE search_words MATCH ? AND d.audience = 'public' AND b.visibility = 'public' AND u.state = 'active'
ORDER BY bm25(search_words, ?, ?, ?), d.post_id DESC, d.id DESC
LIMIT ?`

	searchWordsOwn = `-- name: SearchWordsOwn :many
SELECT d.post_id, d.audience, snippet(search_words, -1, ?, ?, '…', ?)
FROM search_words
JOIN search_docs AS d ON d.id = search_words.rowid
JOIN blogs AS b ON b.id = d.blog_id
WHERE search_words MATCH ? AND d.audience = 'writer' AND b.user_id = ?
ORDER BY bm25(search_words, ?, ?, ?), d.post_id DESC, d.id DESC
LIMIT ?`

	searchWordsEverything = `-- name: SearchWordsEverything :many
SELECT d.post_id, d.audience, snippet(search_words, -1, ?, ?, '…', ?)
FROM search_words
JOIN search_docs AS d ON d.id = search_words.rowid
WHERE search_words MATCH ?
ORDER BY bm25(search_words, ?, ?, ?), d.post_id DESC, d.id DESC
LIMIT ?`

	searchSubstringsInBlog = `-- name: SearchSubstringsInBlog :many
SELECT d.post_id, d.audience, snippet(search_trigram, -1, ?, ?, '…', ?)
FROM search_trigram
JOIN search_docs AS d ON d.id = search_trigram.rowid
WHERE search_trigram MATCH ? AND d.blog_id = ? AND d.audience = 'public'
ORDER BY bm25(search_trigram, ?, ?, ?), d.post_id DESC, d.id DESC
LIMIT ?`

	searchSubstringsListed = `-- name: SearchSubstringsListed :many
SELECT d.post_id, d.audience, snippet(search_trigram, -1, ?, ?, '…', ?)
FROM search_trigram
JOIN search_docs AS d ON d.id = search_trigram.rowid
JOIN blogs AS b ON b.id = d.blog_id
JOIN users AS u ON u.id = b.user_id
WHERE search_trigram MATCH ? AND d.audience = 'public' AND b.visibility = 'public' AND u.state = 'active'
ORDER BY bm25(search_trigram, ?, ?, ?), d.post_id DESC, d.id DESC
LIMIT ?`

	searchSubstringsOwn = `-- name: SearchSubstringsOwn :many
SELECT d.post_id, d.audience, snippet(search_trigram, -1, ?, ?, '…', ?)
FROM search_trigram
JOIN search_docs AS d ON d.id = search_trigram.rowid
JOIN blogs AS b ON b.id = d.blog_id
WHERE search_trigram MATCH ? AND d.audience = 'writer' AND b.user_id = ?
ORDER BY bm25(search_trigram, ?, ?, ?), d.post_id DESC, d.id DESC
LIMIT ?`

	searchSubstringsEverything = `-- name: SearchSubstringsEverything :many
SELECT d.post_id, d.audience, snippet(search_trigram, -1, ?, ?, '…', ?)
FROM search_trigram
JOIN search_docs AS d ON d.id = search_trigram.rowid
WHERE search_trigram MATCH ?
ORDER BY bm25(search_trigram, ?, ?, ?), d.post_id DESC, d.id DESC
LIMIT ?`
)

// SearchHit is one document a search found: its post, its audience,
// public or writer, and a snippet of its plain text in which each match
// is between search.MarkOpen and search.MarkClose.
type SearchHit struct {
	PostID   int64
	Audience string
	Snippet  string
}

// Searches runs the searches of the two full-text indexes: the words
// index, for whole words, through the methods named SearchWords…, and the
// trigram index, for parts of words, through those named
// SearchSubstrings…. Each returns, best first, up to limit hits (the
// newest post first among those that score the same), a match
// in the title counting for search.WeightTitle, in the tags for
// search.WeightTags and in the text for search.WeightText, each with a
// snippet of up to search.SnippetTokens tokens. A limit below 1 is a bug,
// and gets an error, as does the zero Query; a SearchSubstrings… search
// of a query with no term of three characters or more, which the trigram
// index cannot match, finds nothing. An error of SQLite's is an
// *IndexError. The zero Searches returns an error.
type Searches struct {
	db searchDB
}

// searchDB is where Searches run: the pool, or a transaction.
type searchDB interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// Searches returns the searches, each run outside any transaction on a
// connection from the pool.
func (s *Store) Searches() Searches {
	if s == nil {
		return Searches{}
	}
	return Searches{db: s.db}
}

// SearchesIn returns the searches, each run in tx, so that they read what
// the transaction's other reads see; the zero Searches for a nil tx.
func SearchesIn(tx *sql.Tx) Searches {
	if tx == nil {
		return Searches{}
	}
	return Searches{db: tx}
}

// SearchWordsInBlog searches the public documents of the blog blogID.
func (q Searches) SearchWordsInBlog(ctx context.Context, query search.Query, blogID int64, limit int) ([]SearchHit, error) {
	return q.words(ctx, searchWordsInBlog, query, limit, blogID)
}

// SearchWordsListed searches the public documents of every public blog of
// an active account.
func (q Searches) SearchWordsListed(ctx context.Context, query search.Query, limit int) ([]SearchHit, error) {
	return q.words(ctx, searchWordsListed, query, limit)
}

// SearchWordsOwn searches the writer's documents of every blog of the
// account userID, whatever each post's state and each blog's visibility.
func (q Searches) SearchWordsOwn(ctx context.Context, query search.Query, userID int64, limit int) ([]SearchHit, error) {
	return q.words(ctx, searchWordsOwn, query, limit, userID)
}

// SearchWordsEverything searches every document, of every audience, blog
// and account.
func (q Searches) SearchWordsEverything(ctx context.Context, query search.Query, limit int) ([]SearchHit, error) {
	return q.words(ctx, searchWordsEverything, query, limit)
}

// SearchSubstringsInBlog is SearchWordsInBlog over the trigram index.
func (q Searches) SearchSubstringsInBlog(ctx context.Context, query search.Query, blogID int64,
	limit int,
) ([]SearchHit, error) {
	return q.substrings(ctx, searchSubstringsInBlog, query, limit, blogID)
}

// SearchSubstringsListed is SearchWordsListed over the trigram index.
func (q Searches) SearchSubstringsListed(ctx context.Context, query search.Query, limit int) ([]SearchHit, error) {
	return q.substrings(ctx, searchSubstringsListed, query, limit)
}

// SearchSubstringsOwn is SearchWordsOwn over the trigram index.
func (q Searches) SearchSubstringsOwn(ctx context.Context, query search.Query, userID int64,
	limit int,
) ([]SearchHit, error) {
	return q.substrings(ctx, searchSubstringsOwn, query, limit, userID)
}

// SearchSubstringsEverything is SearchWordsEverything over the trigram
// index.
func (q Searches) SearchSubstringsEverything(ctx context.Context, query search.Query, limit int) ([]SearchHit, error) {
	return q.substrings(ctx, searchSubstringsEverything, query, limit)
}

// words runs the search sqlText of the words index for query.
func (q Searches) words(ctx context.Context, sqlText string, query search.Query, limit int,
	filter ...any,
) ([]SearchHit, error) {
	match := query.Words()
	if match == "" {
		return nil, errors.New("a search of the zero search.Query was run, which is a bug in Pisati: it searches " +
			"only with a query search.ParseQuery gave")
	}
	return q.run(ctx, sqlText, match, limit, filter)
}

// substrings runs the search sqlText of the trigram index for query.
func (q Searches) substrings(ctx context.Context, sqlText string, query search.Query, limit int,
	filter ...any,
) ([]SearchHit, error) {
	if len(query.Terms()) == 0 {
		return nil, errors.New("a search of the zero search.Query was run, which is a bug in Pisati: it searches " +
			"only with a query search.ParseQuery gave")
	}
	match, ok := query.Substrings()
	if !ok {
		return nil, nil
	}
	return q.run(ctx, sqlText, match, limit, filter)
}

// run runs sqlText with the arguments Searches' searches all bind.
func (q Searches) run(ctx context.Context, sqlText, match string, limit int, filter []any) ([]SearchHit, error) {
	hits, err := q.query(ctx, sqlText, match, limit, filter)
	if err != nil {
		return nil, indexError(err)
	}
	return hits, nil
}

// query is run, with SQLite's errors as SQLite gives them.
func (q Searches) query(ctx context.Context, sqlText, match string, limit int, filter []any) (_ []SearchHit, err error) {
	if q.db == nil {
		return nil, errors.New("a store.Searches was used that store.Store.Searches did not return, which is a bug " +
			"in Pisati")
	}
	if limit < 1 {
		return nil, fmt.Errorf("a search was asked for %d hits, which is a bug in Pisati: it needs 1 or more", limit)
	}
	args := make([]any, 0, 9)
	args = append(args, search.MarkOpen, search.MarkClose, search.SnippetTokens, match)
	args = append(args, filter...)
	args = append(args, search.WeightTitle, search.WeightTags, search.WeightText, limit)
	rows, err := q.db.QueryContext(ctx, sqlText, args...)
	if err != nil {
		return nil, err
	}
	defer func() {
		err = errors.Join(err, rows.Close())
	}()
	var hits []SearchHit
	for rows.Next() {
		var h SearchHit
		if err := rows.Scan(&h.PostID, &h.Audience, &h.Snippet); err != nil {
			return nil, err
		}
		hits = append(hits, h)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return hits, nil
}

// IndexError is a search the full-text indexes refused: its SQLite result
// code, primary or extended, as SQLite numbers them, with none of SQLite's
// message, which can quote the MATCH text, and so what was searched for.
type IndexError struct {
	Code int
}

// Error names the result code, and says why SQLite's message is left out.
func (e *IndexError) Error() string {
	return fmt.Sprintf("the search indexes answered SQLite's result code %d; SQLite's message is left out, as it can "+
		"quote what was searched for", e.Code)
}

// indexError returns err, which a search ended with, as an *IndexError
// when it is SQLite's, and as it is otherwise: database/sql's own errors
// and a context's quote nothing.
func indexError(err error) error {
	if se, ok := errors.AsType[*sqlite3.Error](err); ok {
		return &IndexError{Code: int(se.ExtendedCode())}
	}
	return err
}
