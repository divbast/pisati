// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package gopherview_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/gopher/gophertest"
	"github.com/pisati-platform/pisati/internal/gopherview"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// shown returns what each line of the plain menu b shows, its type before
// it, failing the test unless the strict reader reads it.
func shown(t *testing.T, b []byte) []string {
	t.Helper()
	l, err := gophertest.ReadMenu(b)
	if err != nil {
		t.Fatalf("the strict reader refuses %q: %v", b, err)
	}
	out := make([]string, len(l))
	for i, line := range l {
		out[i] = string(line.Type) + line.Display
	}
	return out
}

// TestSearch: a blog's search and the site's give their best results in
// one menu, each post with its date, its blog in the site's, and a
// snippet; say when nothing matches, when there are more than the menu
// shows, and how to search when nothing usable was typed; take "and" as
// a word and a phrase in quotes whole; answer $ with the results'
// attributes; and, over the cap of searches at once, ask the reader to
// try again later.
func TestSearch(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newWorld(t)
	w.readerOn()
	mia := w.writer("mia", "Mia's Notes", "blog")
	w.publish(mia, dated("The Lighthouse Keeper", "The lighthouse keeper wrote back.", "2026-12-14"))
	w.publish(mia, dated("Rocks", "Rocks and tides.", "2026-12-01"))
	w.publish(mia, dated("Tides", "Rocks, tides.", "2026-12-02"))
	w.publish(mia, dated("Apart", "A keeper of the old lighthouse.", "2026-12-03"))
	many := w.writer("many", "Many", "blog")
	for i := range gopherview.MaxResults + 1 {
		w.publish(many, dated(fmt.Sprintf("Kestrel %d", i), "A kestrel.", "2026-11-01"))
	}

	keeper := shown(t, w.ask("/mia/search\tkeeper"))
	want := []string{
		"02026-12-14  The Lighthouse Keeper", "iThe Lighthouse Keeper", "02026-12-03  Apart", "iA keeper of the old lighthouse.",
	}
	if !slices.Equal(keeper, want) {
		t.Errorf("keeper found %q, want each post with its date and snippet, %q", keeper, want)
	}
	site := shown(t, w.ask("/read/search\tkeeper"))
	if !slices.Contains(site, "iin Mia's Notes") {
		t.Errorf("the site's search for keeper found %q, want the post's blog named", site)
	}
	for words, want := range map[string][]string{
		"zzqqx":                  {"iNo posts match your search."},
		"":                       {`iType one or more words. Put a phrase in "double quotes".`},
		"???":                    {`iType one or more words. Put a phrase in "double quotes".`},
		strings.Repeat("w ", 11): {"iThat search is too long. Use at most 10 words and 200 characters."},
	} {
		line := "/mia/search\t" + words
		if words == "" {
			line = "/mia/search"
		}
		if got := shown(t, w.ask(line)); !slices.Equal(got, want) {
			t.Errorf("%q = %q, want %q", words, got, want)
		}
	}
	if got := titlesOf(shown(t, w.ask("/mia/search\trocks and tides"))); !slices.Equal(got, []string{"Rocks"}) {
		t.Errorf("rocks and tides found %q, want Rocks alone: and is a word", got)
	}
	if got := titlesOf(shown(t, w.ask("/mia/search\t\"lighthouse keeper\""))); !slices.Equal(got, []string{"The Lighthouse Keeper"}) {
		t.Errorf("the phrase found %q, want The Lighthouse Keeper alone", got)
	}
	lots := shown(t, w.ask("/many/search\tkestrel"))
	if n := len(titlesOf(lots)); n != gopherview.MaxResults || lots[len(lots)-1] != "iThere are more results. Add a word to narrow the search." {
		t.Errorf("%d kestrels gave %d results, ending %q; want %d and the line saying there are more",
			gopherview.MaxResults+1, n, lots[len(lots)-1], gopherview.MaxResults)
	}
	all, err := gophertest.ReadAttributes(w.ask("/mia/search\tkeeper\t$"))
	if err != nil || len(all) != len(keeper) {
		t.Errorf("keeper's $ = %d sets (%v), want one for each of the %d lines", len(all), err, len(keeper))
	}

	release := gopherview.FillSearches(w.h)
	p, err := gophertest.ReadPlus(w.ask("/mia/search\tkeeper\t+"))
	release()
	if err != nil || !p.Failed || p.Failure.Code != 2 || strings.Join(p.Failure.Message, "\n") != "The server is busy. Try again in a minute." {
		t.Errorf("a search over the cap = %+v (%v), want error 2, busy", p, err)
	}
	if n := w.busy.Load(); n != 1 {
		t.Errorf("Busy was called %d times, want once", n)
	}
	if got := shown(t, w.ask("/mia/search\tkeeper")); !slices.Equal(got, keeper) {
		t.Errorf("a search once the cap has room = %q, want %q", got, keeper)
	}
}

// titlesOf returns the posts' lines of a menu's lines, as shown returns
// them, without their type and date.
func titlesOf(lines []string) []string {
	var out []string
	for _, l := range lines {
		if rest, ok := strings.CutPrefix(l, "0"); ok {
			_, title, _ := strings.Cut(rest, "  ")
			out = append(out, title)
		}
	}
	return out
}
