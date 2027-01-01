// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"fmt"
	"net/http"
	"testing"

	"golang.org/x/net/html"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// listed writes n posts of bw's blog in state, straight into the
// database, each its own public ID from tag and its number, titled
// prefix and its number, saved and dated by its number.
func (p *pisati) listed(bw blogWriter, tag byte, state, prefix string, n int) {
	p.t.Helper()
	for i := 1; i <= n; i++ {
		var raw [16]byte
		raw[0], raw[1], raw[2] = 0x5A, tag, byte(i)
		id, err := account.NewPublicID(raw)
		if err != nil {
			p.t.Fatal(err)
		}
		var first any
		if state == "published" {
			first = int64(1)
		}
		p.exec(`INSERT INTO posts (public_id, blog_id, kind, state, slug, writer_date, first_public_at, title, lang, dir,
			created_at, updated_at)
			VALUES (?, (SELECT id FROM blogs WHERE public_id = ?), 'post', ?, ?, ?, ?, ?, 'en', 'auto', 1, ?)`,
			id.String(), bw.blog.PublicID.String(), state, fmt.Sprintf("%s%d", prefix, i), int64(1000+i), first,
			fmt.Sprintf("%s%d", prefix, i), int64(i))
	}
}

// groupOf returns the section of doc headed heading, failing the test
// for none.
func groupOf(t *testing.T, doc *html.Node, heading string) *html.Node {
	t.Helper()
	for _, s := range all(doc, "section") {
		if h := all(s, "h2"); len(h) > 0 && text(h[0]) == heading {
			return s
		}
	}
	t.Fatalf("no section is headed %q", heading)
	return nil
}

// groupLinks returns the titles of the posts group lists, and the
// addresses of its Newer and Older links, "" for none.
func groupLinks(t *testing.T, group *html.Node) (titles []string, newer, older string) {
	t.Helper()
	for _, s := range all(group, "strong") {
		titles = append(titles, text(s))
	}
	newer, _ = linkByText(group, msg.PostsNewer(msg.English))
	older, _ = linkByText(group, msg.PostsOlder(msg.English))
	return titles, newer, older
}

func TestPostsListTurnsEachGroupsPages(t *testing.T) {
	t.Parallel()

	en := msg.English
	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	p.listed(uma, 1, "draft", "d", 120)
	p.listed(uma, 2, "published", "p", 60)
	list := "/blogs/" + uma.blog.PublicID.String()
	for _, tc := range []struct {
		query                       string
		drafts, published           int
		draftsFirst, publishedFirst string
		draftsNewer, draftsOlder    string
		publishedNewer, pubOlder    string
	}{
		{
			query: "", drafts: 50, published: 50, draftsFirst: "d120", publishedFirst: "p60",
			draftsOlder: "?drafts=2", pubOlder: "?published=2",
		},
		{
			query: "?drafts=2&published=2", drafts: 50, published: 10, draftsFirst: "d70", publishedFirst: "p10",
			draftsNewer: "?published=2", draftsOlder: "?drafts=3&published=2", publishedNewer: "?drafts=2",
		},
		{
			query: "?published=2&drafts=3", drafts: 20, published: 10, draftsFirst: "d20", publishedFirst: "p10",
			draftsNewer: "?drafts=2&published=2", publishedNewer: "?drafts=3",
		},
	} {
		_, doc := p.page(list+tc.query, http.StatusOK, uma.cookie)
		for _, g := range []struct {
			heading, first, newer, older string
			n                            int
		}{
			{msg.DraftsHeading(en), tc.draftsFirst, tc.draftsNewer, tc.draftsOlder, tc.drafts},
			{msg.PublishedHeading(en), tc.publishedFirst, tc.publishedNewer, tc.pubOlder, tc.published},
		} {
			titles, newer, older := groupLinks(t, groupOf(t, doc, g.heading))
			if len(titles) != g.n || titles[0] != g.first {
				t.Errorf("%s, %s: %d posts from %v, want %d from %s", tc.query, g.heading, len(titles), titles[:1], g.n, g.first)
			}
			want := func(suffix string) string {
				if suffix == "" {
					return ""
				}
				return list + suffix
			}
			if newer != want(g.newer) || older != want(g.older) {
				t.Errorf("%s, %s: newer %q, older %q; want %q, %q", tc.query, g.heading, newer, older, want(g.newer),
					want(g.older))
			}
		}
	}
}

func TestPostsListPagePastTheLastIs404(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	p.listed(uma, 1, "draft", "d", 3)
	list := "/blogs/" + uma.blog.PublicID.String()
	p.page(list+"?drafts=1", http.StatusOK, uma.cookie)
	for _, q := range []string{"?drafts=2", "?pages=2", "?scheduled=2", "?published=2", "?drafts=0", "?drafts=x", "?drafts=02"} {
		p.page(list+q, http.StatusNotFound, uma.cookie)
	}
}
