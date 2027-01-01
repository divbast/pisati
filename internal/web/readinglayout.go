// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/a-h/templ"

	"github.com/pisati-platform/pisati/internal/httpx"
)

// pageMeta is what a reading page tells feed readers, search engines and
// the sites that show a preview of a link to it. Each part is written only
// when it is set, so the zero pageMeta writes nothing, as a password or
// private blog's page wants.
type pageMeta struct {
	// canonical is the page's own address, absolute; description its
	// summary in plain text.
	canonical, description string
	// feeds are the page's feeds, which feed readers find by their links.
	feeds []feedLink
	links []relLink
	// alternate is the address of the page's ActivityPub document, and
	// creator the handle of the account that wrote the page, "" for none.
	alternate, creator string
	// card is the page's preview card.
	card previewCard
	// ownerLinks are the links the blog's owner alone sees on the page,
	// as to edit a post.
	ownerLinks []ownerLink
}

type relLink struct{ rel, href, mime string }

func (l relLink) header() string {
	value := "<" + l.href + ">; rel=" + strconv.Quote(l.rel)
	if l.mime != "" {
		value += "; type=" + strconv.Quote(l.mime)
	}
	return value
}

// feedLink is a link to one of a page's feeds: its title, its address and
// its media type, as application/atom+xml.
type feedLink struct{ title, href, mime string }

// ownerLink is one of the owner's links: what it shows and where it goes.
type ownerLink struct{ text, href string }

// cardKind is what a preview card shows. The zero cardKind is cardNone:
// the page has no card.
type cardKind uint8

// The kinds of preview card.
const (
	cardNone cardKind = iota
	// cardWebsite is a page that is not a post: a blog's home, say.
	cardWebsite
	// cardArticle is a post, which has its dates.
	cardArticle
)

// String returns k as Open Graph's og:type spells it: website or
// article, and "" for cardNone. Any other k is a bug, and String panics.
func (k cardKind) String() string {
	switch k {
	case cardNone:
		return ""
	case cardWebsite:
		return "website"
	case cardArticle:
		return "article"
	}
	panic("web.cardKind " + strconv.Itoa(int(k)) + " is no kind of card, which is a bug in Pisati")
}

// previewCard is a basic preview card, with no image, as Pisati has no
// uploads: a page's title, its description and its address, and, for a
// post, when it was published and when it last changed.
type previewCard struct {
	kind                    cardKind
	title, description, url string
	published, modified     time.Time
}

// cardTime returns t as a card's dates take it: RFC 3339, in UTC.
func cardTime(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}

// readingPage returns what readingLayout shows around the answer to r,
// titled from heading as page titles it, and has the response load no script:
// its policy then names no nonce (httpx.CSP.NoScript), so that a shared
// cache may keep it. In dev mode, where Vite's client runs on every page
// with the nonce, no cache keeps it.
func (s *Site) readingPage(r *http.Request, heading string) page {
	p := s.page(r, heading)
	p.layout = scriptFree
	httpx.WithCSP(r.Context(), (*httpx.CSP).NoScript)
	return p
}

// renderReading answers 200 with the page content shows, inside
// readingLayout, which p describes, as serveDocument serves a document
// last changed at modified: with its ETag, and 304 to a request that
// already holds it. It draws the page whole before it writes anything, so
// that a failure to draw it is answered 500 rather than sent as half a
// page. A page answered with any other status goes through renderPage.
func (s *Site) renderReading(w http.ResponseWriter, r *http.Request, p page, content templ.Component, modified time.Time) {
	p.layout = scriptFree
	var b bytes.Buffer
	if err := s.draw(r.Context(), p, content, &b); err != nil {
		s.drawFailed(w, r, err)
		return
	}
	s.serveDocument(w, r, b.Bytes(), htmlType, modified)
}

// htmlType is the Content-Type of every page.
const htmlType = "text/html; charset=utf-8"

// draw writes to b the page content shows, inside the layout p names:
// with the response's nonce for layout's scripts, and none for
// readingLayout, whose response has none but in dev mode.
func (s *Site) draw(ctx context.Context, p page, content templ.Component, b *bytes.Buffer) error {
	if nonce, ok := httpx.Nonce(ctx); ok {
		ctx = templ.WithNonce(ctx, nonce)
	}
	drawn := layout
	if p.layout == scriptFree {
		drawn = readingLayout
	}
	return drawn(p).Render(templ.WithChildren(ctx, content), b)
}

// drawFailed answers a page that could not be drawn with a bare 500,
// logging err but for a request whose client has gone.
func (s *Site) drawFailed(w http.ResponseWriter, r *http.Request, err error) {
	if !errors.Is(err, context.Canceled) {
		s.log.ErrorContext(r.Context(), "page not rendered, so the request was answered with status 500", "error", err)
	}
	http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
}
