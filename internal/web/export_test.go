// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"context"
	"html"
	"io"
	"net/http"
	"slices"
	"time"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// StoreNothing is storeNothing, for the tests: no route of the site marks
// a page a cache could otherwise keep.
func StoreNothing(h http.Handler) http.Handler { return storeNothing(h) }

// FlowToken is flowToken, for the tests.
func FlowToken(r *http.Request, flows *app.Flows) (auth.Token, bool) { return flowToken(r, flows) }

// ParseSecondCode is parseSecondCode, for the tests.
func ParseSecondCode(s string) (app.SecondCode, bool) { return parseSecondCode(s) }

// CachePolicy is cachePolicy, for the tests.
func CachePolicy(h http.Handler) http.Handler { return cachePolicy(h) }

// Seen counts r as SessionMiddleware counts a request whose session
// cookie names no session Pisati knows of, for the tests.
func (b *BadCookies) Seen(r *http.Request) { b.seen(r) }

// AgentChanges is the middleware's memory of changes of browser, for the
// tests.
type AgentChanges = agentChanges

// NewAgentChanges is newAgentChanges, for the tests.
func NewAgentChanges() *AgentChanges { return newAgentChanges() }

// Changed is changed, for the tests.
func (c *agentChanges) Changed(session account.PublicID, now auth.Agent) bool {
	return c.changed(session, now)
}

// Back is back, for the tests.
func (c *agentChanges) Back(session account.PublicID) { c.back(session) }

// Len is len, for the tests.
func (c *agentChanges) Len() int { return c.len() }

// QRSVG is qrSVG, for the tests, as the function that renders it.
func QRSVG(l msg.Lang, content string) (func(context.Context, io.Writer) error, error) {
	c, err := qrSVG(l, content)
	if err != nil {
		return nil, err
	}
	return c, nil
}

// ParseUses is parseUses, for the tests.
func ParseUses(s string) (int, bool) { return parseUses(s) }

// InvalidsOf is invalidsOf, for the tests.
func InvalidsOf(err error) []*app.InvalidError { return invalidsOf(err) }

// MarkHidden serves h, its response marked with markHidden, for the
// tests.
func MarkHidden(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		markHidden(r)
		h.ServeHTTP(w, r)
	})
}

// MarkPrivate serves h, its response marked with markPrivate, for the
// tests.
func MarkPrivate(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		markPrivate(r)
		h.ServeHTTP(w, r)
	})
}

// ReadingPage is a reading page a test draws: its title, the text its
// content shows in a paragraph, its meta, and when it last changed.
type ReadingPage struct {
	Title, Body string
	Meta        ReadingMeta
	Modified    time.Time
}

// ReadingMeta is pageMeta, for the tests. Card.Kind is "article",
// "website" or "" for none.
type ReadingMeta struct {
	Canonical, Description string
	Feeds                  []ReadingFeed
	Card                   ReadingCard
	OwnerLinks             []ReadingLink
}

// ReadingFeed is feedLink, ReadingCard previewCard and ReadingLink
// ownerLink, for the tests.
type (
	ReadingFeed struct{ Title, Href, Type string }
	ReadingCard struct {
		Kind, Title, Description, URL string
		Published, Modified           time.Time
	}
	ReadingLink struct{ Text, Href string }
)

// ReadingHandler draws the page next gives, on each request, as a
// reading page of the site, through readingPage and renderReading.
func (s *Site) ReadingHandler(next func() ReadingPage) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rp := next()
		p := s.readingPage(r, rp.Title)
		m := rp.Meta
		p.meta = pageMeta{canonical: m.Canonical, description: m.Description}
		for _, f := range m.Feeds {
			p.meta.feeds = append(p.meta.feeds, feedLink{title: f.Title, href: f.Href, mime: f.Type})
		}
		for _, l := range m.OwnerLinks {
			p.meta.ownerLinks = append(p.meta.ownerLinks, ownerLink{text: l.Text, href: l.Href})
		}
		c := m.Card
		p.meta.card = previewCard{
			title: c.Title, description: c.Description, url: c.URL, published: c.Published, modified: c.Modified,
		}
		switch c.Kind {
		case "article":
			p.meta.card.kind = cardArticle
		case "website":
			p.meta.card.kind = cardWebsite
		}
		s.renderReading(w, r, p, paragraph(rp.Body), rp.Modified)
	})
}

// paragraph is a page's content that shows its text, escaped, in a
// paragraph.
type paragraph string

func (t paragraph) Render(_ context.Context, w io.Writer) error {
	_, err := io.WriteString(w, "<p>"+html.EscapeString(string(t))+"</p>")
	return err
}

// Patterns returns the patterns of the site's own routes, for the tests.
func (s *Site) Patterns() []string { return slices.Clone(s.patterns) }

// AnswerReading answers every request as a reading page answers err, its
// use case's outcome, for the tests.
func (s *Site) AnswerReading(err error) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { s.readingFailed(w, r, err) })
}
