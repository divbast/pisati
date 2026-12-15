// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package store_test

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/divbast/pisati/internal/core/search"
	"github.com/divbast/pisati/internal/store"
	"github.com/divbast/pisati/internal/store/storedb"
	"github.com/divbast/pisati/internal/testtier"
	"github.com/divbast/pisati/internal/tokenizer"
)

// parsed returns the query ParseQuery makes of text, failing the test if
// it refuses it.
func parsed(t *testing.T, text string) search.Query {
	t.Helper()
	q, err := search.ParseQuery(text)
	if err != nil {
		t.Fatalf("ParseQuery(%q): %v", text, err)
	}
	return q
}

// hitPosts returns the posts of hits, in their order.
func hitPosts(hits []store.SearchHit) []int64 {
	posts := make([]int64, len(hits))
	for i, h := range hits {
		posts[i] = h.PostID
	}
	return posts
}

// searchKinds are the two searches of one scope: whole words, then parts
// of words.
type searchKinds struct {
	words, substrings func(search.Query) ([]store.SearchHit, error)
}

// TestSearchesKeepToTheirDocuments: a blog's search finds that blog's
// public documents; the site-wide one, the public documents of public
// blogs of active accounts; the writer's, the writer's documents of all
// their blogs; and every search does so in both indexes.
func TestSearchesKeepToTheirDocuments(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, dbPath(t))
	addAuthor(t, s, 1, 1, "public")
	mustInsert(t, s, "blogs", blogRow(2, 1, "blog2").with(row{"visibility": "unlisted"}))
	addAuthor(t, s, 3, 3, "public")
	exec(t, s, `UPDATE users SET state = 'disabled' WHERE id = 3`)
	for post, blog := range map[int64]int64{1: 1, 2: 2, 3: 3} {
		mustInsert(t, s, "posts", postRow(post, blog, "p"+strconv.FormatInt(post, 10)))
		addDoc(t, s, post, blog, "public", "Lighthouse", "", "keeper")
		addDoc(t, s, post, blog, "writer", "Lighthouse", "", "keeper")
	}
	ctx := t.Context()
	searches := s.Searches()
	for name, tc := range map[string]struct {
		kinds    searchKinds
		posts    []int64
		audience string
	}{
		"blog 1": {searchKinds{
			func(q search.Query) ([]store.SearchHit, error) { return searches.SearchWordsInBlog(ctx, q, 1, 20) },
			func(q search.Query) ([]store.SearchHit, error) { return searches.SearchSubstringsInBlog(ctx, q, 1, 20) },
		}, []int64{1}, "public"},
		"unlisted blog 2": {searchKinds{
			func(q search.Query) ([]store.SearchHit, error) { return searches.SearchWordsInBlog(ctx, q, 2, 20) },
			func(q search.Query) ([]store.SearchHit, error) { return searches.SearchSubstringsInBlog(ctx, q, 2, 20) },
		}, []int64{2}, "public"},
		"listed": {searchKinds{
			func(q search.Query) ([]store.SearchHit, error) { return searches.SearchWordsListed(ctx, q, 20) },
			func(q search.Query) ([]store.SearchHit, error) { return searches.SearchSubstringsListed(ctx, q, 20) },
		}, []int64{1}, "public"},
		"own of account 1": {searchKinds{
			func(q search.Query) ([]store.SearchHit, error) { return searches.SearchWordsOwn(ctx, q, 1, 20) },
			func(q search.Query) ([]store.SearchHit, error) { return searches.SearchSubstringsOwn(ctx, q, 1, 20) },
		}, []int64{1, 2}, "writer"},
	} {
		t.Run(name, func(t *testing.T) {
			for kind, run := range map[string]func(search.Query) ([]store.SearchHit, error){
				"words": tc.kinds.words, "substrings": tc.kinds.substrings,
			} {
				hits, err := run(parsed(t, "keeper"))
				if err != nil {
					t.Fatalf("%s: %v", kind, err)
				}
				got := hitPosts(hits)
				slices.Sort(got)
				if !slices.Equal(got, tc.posts) {
					t.Errorf("%s found the posts %v, want %v", kind, got, tc.posts)
				}
				for _, h := range hits {
					if h.Audience != tc.audience {
						t.Errorf("%s found a document for %s, want only %s", kind, h.Audience, tc.audience)
					}
				}
			}
		})
	}
	t.Run("the trigram index finds part of a word, the words index does not", func(t *testing.T) {
		q := parsed(t, "ghthou")
		words, err := searches.SearchWordsListed(ctx, q, 20)
		if err != nil || len(words) != 0 {
			t.Errorf("SearchWordsListed: %v, %v; want nothing", hitPosts(words), err)
		}
		parts, err := searches.SearchSubstringsListed(ctx, q, 20)
		if err != nil || !slices.Equal(hitPosts(parts), []int64{1}) {
			t.Errorf("SearchSubstringsListed: %v, %v; want post 1", hitPosts(parts), err)
		}
	})
	t.Run("a query with no term of three characters searches no trigram", func(t *testing.T) {
		hits, err := searches.SearchSubstringsListed(ctx, parsed(t, "ke"), 20)
		if err != nil || hits != nil {
			t.Errorf("SearchSubstringsListed: %v, %v; want nothing", hitPosts(hits), err)
		}
	})
	t.Run("misuse is an error", func(t *testing.T) {
		if _, err := searches.SearchWordsListed(ctx, search.Query{}, 20); err == nil {
			t.Error("a search of the zero Query returned no error")
		}
		if _, err := searches.SearchSubstringsListed(ctx, search.Query{}, 20); err == nil {
			t.Error("a trigram search of the zero Query returned no error")
		}
		if _, err := searches.SearchWordsListed(ctx, parsed(t, "keeper"), 0); err == nil {
			t.Error("a search for no hits returned no error")
		}
		if _, err := (store.Searches{}).SearchWordsListed(ctx, parsed(t, "keeper"), 20); err == nil {
			t.Error("the zero Searches returned no error")
		}
	})
}

// TestTitleOutranksText: a word in a document's title counts for more
// than in its tags, and in its tags for more than in its text, in both
// indexes.
func TestTitleOutranksText(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, dbPath(t))
	addAuthor(t, s, 1, 1, "public")
	// The same words in each document, so that only where the word is
	// tells them apart; the text first, so that the order of the rows is
	// not the order wanted.
	for post, doc := range map[int64][3]string{
		1: {"Notes", "misc", "Notes on misc and the otter"},
		2: {"Notes", "otter", "Notes on misc"},
		3: {"Otter", "misc", "Notes on misc"},
	} {
		mustInsert(t, s, "posts", postRow(post, 1, "p"+strconv.FormatInt(post, 10)))
		addDoc(t, s, post, 1, "public", doc[0], doc[1], doc[2])
	}
	ctx := t.Context()
	q := parsed(t, "otter")
	words, err := s.Searches().SearchWordsInBlog(ctx, q, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	parts, err := s.Searches().SearchSubstringsInBlog(ctx, q, 1, 20)
	if err != nil {
		t.Fatal(err)
	}
	for kind, hits := range map[string][]store.SearchHit{"words": words, "substrings": parts} {
		if got := hitPosts(hits); !slices.Equal(got, []int64{3, 2, 1}) {
			t.Errorf("%s: the posts in the order %v, want title, tags, then text: [3 2 1]", kind, got)
		}
	}
}

// TestTiedHitsComeNewestFirst: documents that score the same come in one
// order, the newest post first (the highest post), whatever order their
// documents were written in, as the writer's are by jobs that run side by
// side, so that a search cut to a page by a limit, as a later page is,
// returns each exactly once.
func TestTiedHitsComeNewestFirst(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, dbPath(t))
	addAuthor(t, s, 1, 1, "public")
	const tied = 12
	for post := int64(1); post <= tied; post++ {
		mustInsert(t, s, "posts", postRow(post, 1, "p"+strconv.FormatInt(post, 10)))
	}
	// The documents are written out of the order of their posts.
	for _, post := range []int64{7, 2, 12, 5, 9, 1, 11, 3, 8, 10, 4, 6} {
		addDoc(t, s, post, 1, "public", "Notes", "", "the otter")
	}
	want := make([]int64, 0, tied)
	for post := int64(tied); post >= 1; post-- {
		want = append(want, post)
	}
	ctx := t.Context()
	q := parsed(t, "otter")
	for kind, run := range map[string]func(limit int) ([]store.SearchHit, error){
		"words": func(limit int) ([]store.SearchHit, error) { return s.Searches().SearchWordsInBlog(ctx, q, 1, limit) },
		"substrings": func(limit int) ([]store.SearchHit, error) {
			return s.Searches().SearchSubstringsInBlog(ctx, q, 1, limit)
		},
	} {
		for range 20 {
			all, err := run(tied)
			if err != nil {
				t.Fatal(err)
			}
			if got := hitPosts(all); !slices.Equal(got, want) {
				t.Fatalf("%s: the posts in the order %v, want %v", kind, got, want)
			}
			cut, err := run(5)
			if err != nil {
				t.Fatal(err)
			}
			if got := hitPosts(cut); !slices.Equal(got, want[:5]) {
				t.Fatalf("%s: the first 5 hits are %v, want %v", kind, got, want[:5])
			}
		}
	}
}

// TestSnippetCarriesTheMarks: a hit's snippet holds its matched word
// between the marks, in both indexes; a document gone since is "", and
// misuse is an error.
func TestSnippetCarriesTheMarks(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, dbPath(t))
	addAuthor(t, s, 1, 1, "public")
	mustInsert(t, s, "posts", postRow(1, 1, "p1"))
	addDoc(t, s, 1, 1, "public", "A walk", "", "We walked along the estuary at dawn, and the herons stood still.")
	ctx := t.Context()
	q := parsed(t, "estuary")
	words, err := s.Searches().SearchWordsInBlog(ctx, q, 1, 20)
	if err != nil || len(words) != 1 {
		t.Fatalf("SearchWordsInBlog: %v, %v; want one hit", words, err)
	}
	parts, err := s.Searches().SearchSubstringsInBlog(ctx, q, 1, 20)
	if err != nil || len(parts) != 1 {
		t.Fatalf("SearchSubstringsInBlog: %v, %v; want one hit", parts, err)
	}
	for kind, hit := range map[string]store.SearchHit{"words": words[0], "substrings": parts[0]} {
		snippet, err := s.Searches().Snippet(ctx, q, hit)
		if err != nil {
			t.Fatalf("%s: Snippet: %v", kind, err)
		}
		if !strings.Contains(snippet, search.MarkOpen+"estuary"+search.MarkClose) {
			t.Errorf("%s: the snippet %q does not hold the word between the marks", kind, snippet)
		}
		if strings.Count(snippet, search.MarkOpen) != 1 || strings.Count(snippet, search.MarkClose) != 1 {
			t.Errorf("%s: the snippet %q holds other marks", kind, snippet)
		}
	}
	if _, err := s.Searches().Snippet(ctx, search.Query{}, words[0]); err == nil {
		t.Error("a snippet of the zero Query returned no error")
	}
	if _, err := s.Searches().Snippet(ctx, q, store.SearchHit{DocID: words[0].DocID}); err == nil {
		t.Error("a snippet of a hit of no index returned no error")
	}
	if _, err := s.Searches().Snippet(ctx, parsed(t, "es"), parts[0]); err == nil {
		t.Error("a trigram snippet of a query with no term of three characters returned no error")
	}
	if _, err := (store.Searches{}).Snippet(ctx, q, words[0]); err == nil {
		t.Error("the zero Searches returned no error")
	}
	exec(t, s, `DELETE FROM search_docs`)
	if snippet, err := s.Searches().Snippet(ctx, q, words[0]); err != nil || snippet != "" {
		t.Errorf("the snippet of a document gone = %q, %v; want \"\"", snippet, err)
	}
}

// TestSearchesDrawNoSnippets: no search of search.go draws a snippet.
// FTS5 draws one for every document a query matches, before its ORDER
// BY and LIMIT keep the best, by cutting that document's text again, so
// a search that drew them would cost as many draws as there are matches.
// Only the two snippet queries draw one, each for the one document it is
// given by its rowid.
func TestSearchesDrawNoSnippets(t *testing.T) {
	t.Parallel()
	queries := searchQueries(t)
	for _, name := range []string{"SnippetOfWords", "SnippetOfSubstrings"} {
		query, ok := queries[name]
		if !ok {
			t.Errorf("search.go holds no %s", name)
			continue
		}
		if !strings.Contains(query, "snippet(") || !strings.Contains(query, "rowid = ?") {
			t.Errorf("%s does not draw the snippet of one document by its rowid:\n%s", name, query)
		}
	}
	for name, query := range queries {
		if !strings.HasPrefix(name, "SnippetOf") && strings.Contains(query, "snippet(") {
			t.Errorf("%s draws a snippet of every document it matches", name)
		}
	}
}

// TestHitsOfAReadersSearchHoldNoUnpublishedTitle: what a page of a
// reader's results reads of a post holds no display title of a revision
// newer than the public one, which only its writer has seen; the
// writer's results hold it.
func TestHitsOfAReadersSearchHoldNoUnpublishedTitle(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, dbPath(t))
	addAuthor(t, s, 1, 1, "public")
	mustInsert(t, s, "posts", postRow(1, 1, "p1").with(row{"state": "published", "first_public_at": 1}))
	mustInsert(t, s, "revisions", revisionRow(1, 1, "public").with(row{"display_title": "Out"}))
	mustInsert(t, s, "revisions", revisionRow(1, 2, "saved").with(row{"display_title": "Not yet out"}))
	addDoc(t, s, 1, 1, "public", "", "", "out")
	addDoc(t, s, 1, 1, "writer", "", "", "not yet out")
	q := storedb.New(s.DB())
	for audience, want := range map[string]string{"public": "", "writer": "Not yet out"} {
		rows, err := q.SearchHitsOf(t.Context(), storedb.SearchHitsOfParams{Audience: audience, Ids: []int64{1}})
		if err != nil || len(rows) != 1 {
			t.Fatalf("SearchHitsOf(%s): %+v, %v; want one row", audience, rows, err)
		}
		if got := rows[0].NewestDisplayTitle; got != want {
			t.Errorf("SearchHitsOf(%s) reads the newest display title %q, want %q", audience, got, want)
		}
	}
}

// TestSearchEverythingFindsDraftsAndPrivateBlogs: the search of every
// document, which names no account and no blog, finds a draft's writer's
// document and a private blog's public one, and reads only the documents
// that match.
func TestSearchEverythingFindsDraftsAndPrivateBlogs(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, dbPath(t))
	addAuthor(t, s, 1, 1, "public")
	addAuthor(t, s, 2, 2, "private")
	mustInsert(t, s, "posts", postRow(1, 1, "draft"))
	mustInsert(t, s, "posts", postRow(2, 2, "private"))
	addDoc(t, s, 1, 1, "writer", "Unfinished", "", "a draft about saffron")
	addDoc(t, s, 2, 2, "public", "Kept close", "", "a private note about saffron")
	ctx := t.Context()
	q := parsed(t, "saffron")
	words, err := s.Searches().SearchWordsEverything(ctx, q, 20)
	if err != nil {
		t.Fatal(err)
	}
	parts, err := s.Searches().SearchSubstringsEverything(ctx, q, 20)
	if err != nil {
		t.Fatal(err)
	}
	for kind, hits := range map[string][]store.SearchHit{"words": words, "substrings": parts} {
		got := map[int64]string{}
		for _, h := range hits {
			got[h.PostID] = h.Audience
		}
		if len(got) != 2 || got[1] != "writer" || got[2] != "public" {
			t.Errorf("%s found %v, want the draft's writer document and the private blog's public one", kind, got)
		}
	}
	queries := searchQueries(t)
	for _, name := range []string{"SearchWordsEverything", "SearchSubstringsEverything"} {
		query, ok := queries[name]
		if !ok {
			t.Fatalf("search.go holds no %s", name)
		}
		if refused := refusedScans(name, planOf(t, s, name, query)); len(refused) > 0 {
			t.Errorf("%s scans: %q", name, refused)
		}
	}
}

// hostileQueries are the texts the library survey ran through FTS5 as
// search-box text, and those TestParseQueryTable and FuzzParseQuery give
// ParseQuery in internal/core/search.
var hostileQueries = []string{
	// The survey's.
	"alpha", "alpha beta", "AND", "OR", "NOT", "(", ")", `"`, "*", "c++", "o'neil", "!!!", "foo-bar", "-alpha",
	"title:alpha", "NEAR(a b)", "alpha\x00beta", "", "   ", `"!!!" alpha`, "alp*", `"alp" *`, "^alpha", "alpha + beta",
	"{title body}:alpha", "東京",
	// TestParseQueryTable's and FuzzParseQuery's.
	"go lang", `"exact phrase" x`, `"unbalanced`, `"a b" "c d`, "a OR NOT b", "title:go", "title:", "{title body}:go",
	"-go", "go*", "^go", "a + b", "NEAR(", "(a OR b)", `a"b c"d`, "\"  spaced \u3000 phrase \"", `"" go`, `"!!!" go`,
	`""""`, "\x00\x01\x7f", "a\x00b", "a\x02b\x03c\x1bd\u0080e", "a\tb\nc\r\nd", "a\xffb", "e\u0301té", "京",
	"東京 tokyo", "שלום עולם", "مرحبا بالعالم", "a\u202eb", "42", "0\u035d\"\u0743", "\u0301", "a b c d e f g h i j",
	`"a""b"`, `"""a"`, "a\u2028b", `x"`, "NEAR(a b, 2)", "a:b:c", "\u0301\u0301",
}

// fuzzSeeds returns the texts of FuzzParseQuery's corpus files.
func fuzzSeeds(t *testing.T) []string {
	t.Helper()
	dir := os.DirFS(filepath.Join("..", "core", "search", "testdata", "fuzz", "FuzzParseQuery"))
	names, err := fs.Glob(dir, "*")
	if err != nil {
		t.Fatal(err)
	}
	var seeds []string
	for _, name := range names {
		b, err := fs.ReadFile(dir, name)
		if err != nil {
			t.Fatal(err)
		}
		lines := bufio.NewScanner(strings.NewReader(string(b)))
		for lines.Scan() {
			quoted, ok := strings.CutPrefix(lines.Text(), "string(")
			if !ok {
				continue
			}
			seed, err := strconv.Unquote(strings.TrimSuffix(quoted, ")"))
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			seeds = append(seeds, seed)
		}
	}
	if len(seeds) == 0 {
		t.Fatal("FuzzParseQuery has no corpus file, so the test reads none of its seeds")
	}
	return seeds
}

// hostileDocs are documents in which an operator, read as one, would
// find what the quoted terms do not: a title alone holding a word, words
// near each other without the operator's name, and the operators' names.
var hostileDocs = [][3]string{
	{"go", "", "lang"},
	{"alpha", "", "beta gamma"},
	{"Notes", "", "a b c d e f g h i j"},
	{"Words", "", "the title go here, and title x, and near a b"},
	{"Names", "", "and or not near"},
	{"Places", "", "東京 tokyo 京都"},
	{"Symbols", "", "c++ o'neil foo-bar"},
}

// wordPieces returns the runs of letters, marks and digits of s, in lower
// case.
func wordPieces(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.In(r, unicode.L, unicode.M, unicode.Nd)
	})
}

// isASCII reports whether s is ASCII alone.
func isASCII(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return r > unicode.MaxASCII })
}

// TestHostileQueriesRunInFTS5: every hostile text that ParseQuery accepts
// runs as a MATCH on both indexes without an error, and each hit holds
// every word of every term, so that no term was read as an operator.
func TestHostileQueriesRunInFTS5(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, dbPath(t))
	addAuthor(t, s, 1, 1, "public")
	texts := map[int64]string{}
	for i, doc := range hostileDocs {
		post := int64(i + 1)
		mustInsert(t, s, "posts", postRow(post, 1, "p"+strconv.FormatInt(post, 10)))
		addDoc(t, s, post, 1, "public", doc[0], doc[1], doc[2])
		texts[post] = strings.ToLower(strings.Join(doc[:], " "))
	}
	ctx := t.Context()
	searched := 0
	for _, text := range slices.Concat(hostileQueries, fuzzSeeds(t)) {
		q, err := search.ParseQuery(text)
		if err != nil {
			continue
		}
		searched++
		words, err := s.Searches().SearchWordsEverything(ctx, q, 20)
		if err != nil {
			t.Errorf("%q, as %s: %v", text, q.Words(), err)
		}
		for _, h := range words {
			have := wordPieces(texts[h.PostID])
			for _, term := range q.Terms() {
				for _, piece := range wordPieces(term.Text) {
					// A CJK run is cut into pairs, so it is held as part of
					// a longer run; every other piece is held as a word.
					if !slices.Contains(have, piece) && (isASCII(piece) || !strings.Contains(texts[h.PostID], piece)) {
						t.Errorf("%q, as %s, found post %d, which lacks %q", text, q.Words(), h.PostID, piece)
					}
				}
			}
		}
		parts, err := s.Searches().SearchSubstringsEverything(ctx, q, 20)
		if err != nil {
			t.Errorf("%q, by its parts: %v", text, err)
		}
		long, _ := q.Substrings()
		for _, h := range parts {
			for _, term := range q.Terms() {
				if len([]rune(term.Text)) >= 3 && !strings.Contains(texts[h.PostID], strings.ToLower(term.Text)) {
					t.Errorf("%q, as %s, found post %d, which lacks %q", text, long, h.PostID, term.Text)
				}
			}
		}
	}
	if searched < len(hostileQueries)/2 {
		t.Errorf("only %d of the texts were searched", searched)
	}
}

// TestSearchErrorQuotesNothing: a search the indexes refuse is an
// *IndexError holding SQLite's result code and none of its message, which
// can quote what was searched for, nor the index's name.
func TestSearchErrorQuotesNothing(t *testing.T) {
	t.Parallel()
	s := migratedStore(t, dbPath(t))
	addAuthor(t, s, 1, 1, "public")
	exec(t, s, `DROP TABLE search_trigram`)
	_, err := s.Searches().SearchSubstringsInBlog(t.Context(), parsed(t, "zanzibarquux"), 1, 20)
	ie, ok := errors.AsType[*store.IndexError](err)
	if !ok || ie.Code != 1 {
		t.Fatalf("a search of a dropped index = %v, want an *IndexError of code 1", err)
	}
	if text := err.Error(); strings.Contains(text, "search_trigram") || strings.Contains(text, "zanzibarquux") ||
		!strings.Contains(text, "1") {
		t.Errorf("the error reads %q, want the code and neither the index nor the query", text)
	}
}

// TestKeptTermsAreWhatTheIndexHolds: ParseQuery keeps a term exactly when
// the tokenizer gives it a token, for every character alone, so a search
// for one it cannot find shows the prompt rather than no results.
func TestKeptTermsAreWhatTheIndexHolds(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	// Every rune, in slices that run side by side.
	const parts = 16
	per := (unicode.MaxRune + parts) / parts
	for from := rune(0); from <= unicode.MaxRune; from += per {
		to := min(from+per-1, unicode.MaxRune)
		t.Run(fmt.Sprintf("%U-%U", from, to), func(t *testing.T) {
			t.Parallel()
			keptTermsAreWhatTheIndexHolds(t, from, to)
		})
	}
}

// keptTermsAreWhatTheIndexHolds is TestKeptTermsAreWhatTheIndexHolds for
// each rune from from to to.
func keptTermsAreWhatTheIndexHolds(t *testing.T, from, to rune) {
	t.Helper()
	for r := from; r <= to; r++ {
		if !utf8.ValidRune(r) {
			continue
		}
		text := string(r)
		q, err := search.ParseQuery(text)
		if err != nil && !errors.Is(err, search.ErrQueryEmpty) {
			t.Fatalf("ParseQuery(%q): %v", text, err)
		}
		if err != nil {
			if n := tokenCount(t, text); n != 0 {
				t.Errorf("ParseQuery(%q) keeps no term, but the tokenizer gives it %d tokens", text, n)
			}
			continue
		}
		for _, term := range q.Terms() {
			if tokenCount(t, term.Text) == 0 {
				t.Errorf("ParseQuery(%q) keeps the term %q, which the tokenizer gives no token", text, term.Text)
			}
		}
	}
}

// tokenCount returns how many tokens the tokenizer gives text.
func tokenCount(t *testing.T, text string) int {
	t.Helper()
	n := 0
	if err := tokenizer.Tokens(text, func(tokenizer.Token) error {
		n++
		return nil
	}); err != nil {
		t.Fatalf("Tokens(%q): %v", text, err)
	}
	return n
}
