// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance_test

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"testing"

	"github.com/pisati-platform/ci/harness"
)

// atomFeed is what an Atom feed holds that the tests read: each entry's
// title and the addresses it links to.
type atomFeed struct {
	Entries []struct {
		Title string `xml:"title"`
		Links []struct {
			Href string `xml:"href,attr"`
		} `xml:"link"`
	} `xml:"entry"`
}

// rssFeed is what an RSS feed holds that the tests read: each item's
// title and address.
type rssFeed struct {
	Items []struct {
		Title string `xml:"title"`
		Link  string `xml:"link"`
	} `xml:"channel>item"`
}

// wellFormed reads the XML document body to its end, token by token, and
// returns the first thing in it that is not well formed.
func wellFormed(body []byte) error {
	dec := xml.NewDecoder(bytes.NewReader(body))
	for {
		_, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

// checkFeeds checks the blog sc's two feeds, as a stranger with no cookie
// gets them: each answers 200, is XML read to its end, and holds the post,
// by its title and its address.
func checkFeeds(ctx context.Context, tb testing.TB, checks *harness.Checks, get fetcher, sc scene) {
	tb.Helper()
	for _, f := range []struct {
		name string
		path string
		read func(body []byte) (title string, links []string, err error)
	}{
		{"Atom", sc.path("/feed/atom"), readAtom},
		{"RSS", sc.path("/feed/rss"), readRSS},
	} {
		what := "GET " + f.path + ", the blog's " + f.name + " feed,"
		resp, err := get(ctx, f.path, nil)
		harness.Answers(tb, what+" answers 200", http.StatusOK, resp, err)
		if err != nil || resp.Status != http.StatusOK {
			answered(tb, what, resp, err)
			continue
		}
		err = wellFormed(resp.Body)
		checks.True(what+" is XML, well formed to its end", err == nil, fmt.Sprint(err))
		title, links, err := f.read(resp.Body)
		checks.True(what+" decodes", err == nil, fmt.Sprint(err))
		if err != nil {
			continue
		}
		harness.Equal(checks, what+" holds the post's title", postTitle, title)
		checks.True(what+" links to the post's address", slices.Contains(links, sc.postURL()), fmt.Sprint(links))
	}
}

// readAtom returns the title of the first entry of the Atom feed body and
// each address it links to.
func readAtom(body []byte) (string, []string, error) {
	var f atomFeed
	if err := xml.Unmarshal(body, &f); err != nil {
		return "", nil, err
	}
	if len(f.Entries) != 1 {
		return "", nil, fmt.Errorf("the feed holds %d entries, not 1", len(f.Entries))
	}
	var links []string
	for _, l := range f.Entries[0].Links {
		links = append(links, l.Href)
	}
	return f.Entries[0].Title, links, nil
}

// readRSS returns the title of the first item of the RSS feed body and its
// address.
func readRSS(body []byte) (string, []string, error) {
	var f rssFeed
	if err := xml.Unmarshal(body, &f); err != nil {
		return "", nil, err
	}
	if len(f.Items) != 1 {
		return "", nil, fmt.Errorf("the feed holds %d items, not 1", len(f.Items))
	}
	return f.Items[0].Title, []string{f.Items[0].Link}, nil
}
