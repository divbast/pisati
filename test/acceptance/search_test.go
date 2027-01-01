// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"github.com/pisati-platform/ci/harness"
)

// What the search tests ask for: a Latin word and one Han character of
// the post's text, and a word it has none of.
const (
	latinWord  = "lamp"
	hanWord    = "灯"
	absentWord = "zzyzx"
)

// checkSearch checks the blog sc's search, as a stranger gets it: it finds
// the post by a Latin word and by one Han character, and not by a word
// the post has none of.
func checkSearch(ctx context.Context, tb testing.TB, get fetcher, sc scene) {
	tb.Helper()
	for _, q := range []struct {
		what, word string
		found      bool
	}{
		{"a Latin word", latinWord, true},
		{"one Han character", hanWord, true},
		{"a word the post lacks", absentWord, false},
	} {
		path := sc.path("/search?q=" + url.QueryEscape(q.word))
		what := "GET " + path + ", the search for " + q.what + ","
		resp, err := get(ctx, path, nil)
		harness.Answers(tb, what+" answers 200", http.StatusOK, resp, err)
		if err != nil || resp.Status != http.StatusOK {
			answered(tb, what, resp, err)
			continue
		}
		hit := `href="` + sc.post() + `"`
		if q.found {
			harness.Contains(tb, what+" finds the post", hit, string(resp.Body))
		} else {
			harness.Lacks(tb, what+" finds nothing", hit, string(resp.Body))
		}
	}
}

// TestSearchWorksInTheImage has a writer publish a post in a public blog:
// the blog's search finds it by a Latin word and by one Han character,
// which shows FTS5 and the tokenizer are in the binary, and finds nothing
// for a word it lacks.
func TestSearchWorksInTheImage(t *testing.T) {
	t.Parallel()
	e, image := underTest(t)
	ctx := t.Context()

	s, err := e.Serve(ctx, t, &harness.ServeSpec{Run: serving(image, stateMount(t, e)), AppPort: appPort})
	checks := harness.NewChecks(t)
	if err != nil {
		checks.True("the container serves", false, err.Error())
		return
	}
	sc, _, ok := publishPost(ctx, t, checks, s, "sela", modeMulti)
	if !ok {
		return
	}
	checkSearch(ctx, t, fromHost(s), sc)
	harness.LogLacks(t, s.C, "serve's log finds every security log as Pisati wrote it", chainBroken)
}
