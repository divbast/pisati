// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package embed

import (
	"bytes"
	"crypto/sha256"
	"net/http"
	"strings"

	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// Style identifies the built local card stylesheet and its SRI digest.
type Style struct{ URL, Integrity string }

type cardView struct {
	title, summary, blog, host, link string
	lang, dir, accent                string
	style                            Style
}

func (s *server) card(w http.ResponseWriter, r *http.Request) {
	v := cardView{title: msg.CardUnavailable(msg.English), lang: msg.English.Code(), dir: "ltr"}
	if s.deps.Style != nil {
		if style, ok := s.deps.Style(); ok {
			v.style = style
		}
	}
	hue := blog.DefaultAccentHue()
	page, err := s.public(r.Context(), strings.TrimPrefix(r.URL.EscapedPath(), CardPrefix))
	status := s.statusOf(w, r, err)
	if err == nil {
		v.title = displayTitle(page.Post)
		v.summary = page.Post.Summary
		v.blog = page.Blog.Blog.Settings.Title.String()
		v.host = s.origin.Host
		v.link = s.deps.Base.String() + s.path(page)
		v.lang, v.dir = page.Post.Lang, page.Post.Dir.String()
		hue = page.Blog.Blog.Settings.Look.Accent
	}
	// Only the decimal digits of a validated hue enter the style element.
	v.accent = ":root{--accent-hue:" + hue.String() + "}"
	var body bytes.Buffer
	if err := s.renderCard(v).Render(r.Context(), &body); err != nil {
		answer(w, r, s.statusOf(w, r, err), nil)
		return
	}
	httpx.WithCSP(r.Context(), func(c *httpx.CSP) { c.EmbedCard(sha256.Sum256([]byte(v.accent))) })
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Cross-Origin-Resource-Policy", "cross-origin")
	h.Set("X-Robots-Tag", "noindex")
	cache(h, status)
	w.WriteHeader(status)
	if _, err := body.WriteTo(w); err != nil {
		panic(http.ErrAbortHandler)
	}
}
