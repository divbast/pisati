// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/ncruces/go-sqlite3"

	"github.com/pisati-platform/pisati/internal/core/search"
)

// The searches of the two full-text indexes, written here rather than in
// a queries file: sqlc reads the index's name, which FTS5's MATCH,
// snippet() and bm25() take as their first argument, as a column, and
// refuses them. Each is named as sqlc names a query, so that the plan
// test reads them from this file as it reads the queries files.
//
// Every search binds, in order: the MATCH text, what the query filters
// by, if anything, the three weights, and the most hits. So the numbers
// are search's constants, and the SQL holds none of them. No search draws
// a snippet: FTS5 draws one for every document a query matches, before
// its LIMIT, so the snippets of the hits shown are drawn after, by the
// two SnippetOf… queries, one document at a time. Each binds the
// snippet's marks and its most tokens, the MATCH text and the document.
//
// Every one orders by score, then newest post first, then newest document:
// hits that score the same come in one order, and a page cut from the
// list holds each hit once. A post's number, not its document's, as the
// writer's documents are written by jobs that run side by side, in no
// order of their posts.
const (
	searchWordsInBlog = `-- name: SearchWordsInBlog :many
SELECT d.post_id, d.id, d.audience
FROM search_words
JOIN search_docs AS d ON d.id = search_words.rowid
WHERE search_words MATCH ? AND d.blog_id = ? AND d.audience = 'public'
ORDER BY bm25(search_words, ?, ?, ?), d.post_id DESC, d.id DESC
LIMIT ?`

	searchWordsListed = `-- name: SearchWordsListed :many
SELECT d.post_id, d.id, d.audience
FROM search_words
JOIN search_docs AS d ON d.id = search_words.rowid
JOIN blogs AS b ON b.id = d.blog_id
JOIN users AS u ON u.id = b.user_id
WHERE search_words MATCH ? AND d.audience = 'public' AND b.visibility = 'public' AND b.standing = 'normal'
    AND u.state = 'active'
ORDER BY bm25(search_words, ?, ?, ?), d.post_id DESC, d.id DESC
LIMIT ?`

	searchWordsGopher = `-- name: SearchWordsGopher :many
SELECT d.post_id, d.id, d.audience
FROM search_words
JOIN search_docs AS d ON d.id = search_words.rowid
JOIN blogs AS b ON b.id = d.blog_id
JOIN users AS u ON u.id = b.user_id
WHERE search_words MATCH ? AND d.audience = 'public' AND b.visibility = 'public' AND b.gopher_on = 1
    AND b.standing = 'normal' AND u.state = 'active'
ORDER BY bm25(search_words, ?, ?, ?), d.post_id DESC, d.id DESC
LIMIT ?`

	searchWordsOwn = `-- name: SearchWordsOwn :many
SELECT d.post_id, d.id, d.audience
FROM search_words
JOIN search_docs AS d ON d.id = search_words.rowid
JOIN blogs AS b ON b.id = d.blog_id
WHERE search_words MATCH ? AND d.audience = 'writer' AND b.user_id = ?
ORDER BY bm25(search_words, ?, ?, ?), d.post_id DESC, d.id DESC
LIMIT ?`

	searchWordsAdmin = `-- name: SearchWordsAdmin :many
SELECT d.post_id, d.id, d.audience
FROM search_words
JOIN search_docs AS d ON d.id = search_words.rowid
JOIN blogs AS b ON b.id = d.blog_id
WHERE search_words MATCH ? AND d.audience = 'public' AND b.visibility IN ('public', 'unlisted', 'password')
ORDER BY bm25(search_words, ?, ?, ?), d.post_id DESC, d.id DESC
LIMIT ?`

	searchSubstringsInBlog = `-- name: SearchSubstringsInBlog :many
SELECT d.post_id, d.id, d.audience
FROM search_trigram
JOIN search_docs AS d ON d.id = search_trigram.rowid
WHERE search_trigram MATCH ? AND d.blog_id = ? AND d.audience = 'public'
ORDER BY bm25(search_trigram, ?, ?, ?), d.post_id DESC, d.id DESC
LIMIT ?`

	searchSubstringsListed = `-- name: SearchSubstringsListed :many
SELECT d.post_id, d.id, d.audience
FROM search_trigram
JOIN search_docs AS d ON d.id = search_trigram.rowid
JOIN blogs AS b ON b.id = d.blog_id
JOIN users AS u ON u.id = b.user_id
WHERE search_trigram MATCH ? AND d.audience = 'public' AND b.visibility = 'public' AND b.standing = 'normal'
    AND u.state = 'active'
ORDER BY bm25(search_trigram, ?, ?, ?), d.post_id DESC, d.id DESC
LIMIT ?`

	searchSubstringsGopher = `-- name: SearchSubstringsGopher :many
SELECT d.post_id, d.id, d.audience
FROM search_trigram
JOIN search_docs AS d ON d.id = search_trigram.rowid
JOIN blogs AS b ON b.id = d.blog_id
JOIN users AS u ON u.id = b.user_id
WHERE search_trigram MATCH ? AND d.audience = 'public' AND b.visibility = 'public' AND b.gopher_on = 1
    AND b.standing = 'normal' AND u.state = 'active'
ORDER BY bm25(search_trigram, ?, ?, ?), d.post_id DESC, d.id DESC
LIMIT ?`

	searchSubstringsOwn = `-- name: SearchSubstringsOwn :many
SELECT d.post_id, d.id, d.audience
FROM search_trigram
JOIN search_docs AS d ON d.id = search_trigram.rowid
JOIN blogs AS b ON b.id = d.blog_id
WHERE search_trigram MATCH ? AND d.audience = 'writer' AND b.user_id = ?
ORDER BY bm25(search_trigram, ?, ?, ?), d.post_id DESC, d.id DESC
LIMIT ?`

	searchSubstringsAdmin = `-- name: SearchSubstringsAdmin :many
SELECT d.post_id, d.id, d.audience
FROM search_trigram
JOIN search_docs AS d ON d.id = search_trigram.rowid
JOIN blogs AS b ON b.id = d.blog_id
WHERE search_trigram MATCH ? AND d.audience = 'public' AND b.visibility IN ('public', 'unlisted', 'password')
ORDER BY bm25(search_trigram, ?, ?, ?), d.post_id DESC, d.id DESC
LIMIT ?`

	snippetOfWords = `-- name: SnippetOfWords :one
SELECT snippet(search_words, -1, ?, ?, '…', ?) FROM search_words WHERE search_words MATCH ? AND rowid = ?`

	snippetOfSubstrings = `-- name: SnippetOfSubstrings :one
SELECT snippet(search_trigram, -1, ?, ?, '…', ?) FROM search_trigram WHERE search_trigram MATCH ? AND rowid = ?`
)

// SearchIndex is the full-text index a search ran over. The zero
// SearchIndex is none.
type SearchIndex uint8

// The two indexes.
const (
	// SearchIndexWords is the words index, of whole words.
	SearchIndexWords SearchIndex = iota + 1
	// SearchIndexTrigram is the trigram index, of parts of words.
	SearchIndexTrigram
)

// SearchHit is one document a search found: its post, the document's own
// ID, its audience, public or writer, and the index that found it, which
// Snippet draws its snippet from.
type SearchHit struct {
	PostID   int64
	DocID    int64
	Audience string
	Index    SearchIndex
}

// Searches runs the searches of the two full-text indexes: the words
// index, for whole words, through the methods named SearchWords…, and the
// trigram index, for parts of words, through those named
// SearchSubstrings…. Each returns, best first, up to limit hits (the
// newest post first among those that score the same), a match
// in the title counting for search.WeightTitle, in the tags for
// search.WeightTags and in the text for search.WeightText, with no
// snippet: Snippet draws the snippet of each hit shown. A limit below 1 is a bug,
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
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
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

// SearchWordsListed searches the public documents of every public blog in
// normal standing of an active account.
func (q Searches) SearchWordsListed(ctx context.Context, query search.Query, limit int) ([]SearchHit, error) {
	return q.words(ctx, searchWordsListed, query, limit)
}

// SearchWordsGopher searches the public documents of every public blog
// in normal standing of an active account whose Gopher switch is on:
// Gopher's site-wide search, which so leaves out a blog switched off
// before the limit.
func (q Searches) SearchWordsGopher(ctx context.Context, query search.Query, limit int) ([]SearchHit, error) {
	return q.words(ctx, searchWordsGopher, query, limit)
}

// SearchWordsOwn searches the writer's documents of every blog of the
// account userID, whatever each post's state and each blog's visibility.
func (q Searches) SearchWordsOwn(ctx context.Context, query search.Query, userID int64, limit int) ([]SearchHit, error) {
	return q.words(ctx, searchWordsOwn, query, limit, userID)
}

// SearchWordsAdmin searches the public documents of every blog an admin
// may read: a public, unlisted or password blog, whatever its standing
// and its writer's state.
func (q Searches) SearchWordsAdmin(ctx context.Context, query search.Query, limit int) ([]SearchHit, error) {
	return q.words(ctx, searchWordsAdmin, query, limit)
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

// SearchSubstringsGopher is SearchWordsGopher over the trigram index.
func (q Searches) SearchSubstringsGopher(ctx context.Context, query search.Query, limit int) ([]SearchHit, error) {
	return q.substrings(ctx, searchSubstringsGopher, query, limit)
}

// SearchSubstringsOwn is SearchWordsOwn over the trigram index.
func (q Searches) SearchSubstringsOwn(ctx context.Context, query search.Query, userID int64,
	limit int,
) ([]SearchHit, error) {
	return q.substrings(ctx, searchSubstringsOwn, query, limit, userID)
}

// SearchSubstringsAdmin is SearchWordsAdmin over the trigram index.
func (q Searches) SearchSubstringsAdmin(ctx context.Context, query search.Query, limit int) ([]SearchHit, error) {
	return q.substrings(ctx, searchSubstringsAdmin, query, limit)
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
	return q.run(ctx, sqlText, match, limit, SearchIndexWords, filter)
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
	return q.run(ctx, sqlText, match, limit, SearchIndexTrigram, filter)
}

// run runs sqlText, a search of the index ix, with the arguments
// Searches' searches all bind.
func (q Searches) run(ctx context.Context, sqlText, match string, limit int, ix SearchIndex, filter []any,
) ([]SearchHit, error) {
	hits, err := q.query(ctx, sqlText, match, limit, ix, filter)
	if err != nil {
		return nil, indexError(err)
	}
	return hits, nil
}

// query is run, with SQLite's errors as SQLite gives them.
func (q Searches) query(ctx context.Context, sqlText, match string, limit int, ix SearchIndex, filter []any,
) (_ []SearchHit, err error) {
	if err := q.made(); err != nil {
		return nil, err
	}
	if limit < 1 {
		return nil, fmt.Errorf("a search was asked for %d hits, which is a bug in Pisati: it needs 1 or more", limit)
	}
	args := make([]any, 0, 6)
	args = append(args, match)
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
		h := SearchHit{Index: ix}
		if err := rows.Scan(&h.PostID, &h.DocID, &h.Audience); err != nil {
			return nil, err
		}
		hits = append(hits, h)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return hits, nil
}

// made returns an error for Searches that Store.Searches and SearchesIn
// did not return.
func (q Searches) made() error {
	if q.db == nil {
		return errors.New("a store.Searches was used that store.Store.Searches did not return, which is a bug " +
			"in Pisati")
	}
	return nil
}

// Snippet returns the snippet of the document of hit, which a search of
// query found: up to search.SnippetTokens tokens of its plain text, each
// match of query between search.MarkOpen and search.MarkClose, drawn from
// the index that found it. It is "" for a document that is gone. The zero
// Query, and a hit of no index, are bugs, and get an error; an error of
// SQLite's is an *IndexError.
func (q Searches) Snippet(ctx context.Context, query search.Query, hit SearchHit) (string, error) {
	if err := q.made(); err != nil {
		return "", err
	}
	if len(query.Terms()) == 0 {
		return "", errors.New("a snippet of the zero search.Query was drawn, which is a bug in Pisati: it draws " +
			"one only with a query search.ParseQuery gave")
	}
	var sqlText, match string
	switch hit.Index {
	case SearchIndexWords:
		sqlText, match = snippetOfWords, query.Words()
	case SearchIndexTrigram:
		sqlText = snippetOfSubstrings
		match, _ = query.Substrings()
	default:
		return "", fmt.Errorf("a snippet was asked of a hit of the index %d, which is none, a bug in Pisati", hit.Index)
	}
	if match == "" {
		return "", errors.New("a snippet was asked of a trigram hit of a query the trigram index cannot match, " +
			"which is a bug in Pisati")
	}
	var snippet string
	err := q.db.QueryRowContext(ctx, sqlText, search.MarkOpen, search.MarkClose, search.SnippetTokens, match,
		hit.DocID).Scan(&snippet)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", nil
	case err != nil:
		return "", indexError(err)
	}
	return snippet, nil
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
