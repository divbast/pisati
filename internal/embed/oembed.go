// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package embed

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/httpx"
)

// CardWidth and CardHeight bound the frame's size in CSS pixels.
// CacheSeconds is the suggested lifetime of a public representation.
const (
	CardWidth    = 600
	CardHeight   = 200
	CacheSeconds = 300
)

const iframe = `<iframe src="{{.Source}}" width="{{.Width}}" height="{{.Height}}" sandbox="allow-popups allow-popups-to-escape-sandbox" loading="lazy" title="{{.Title}}"></iframe>`

type rich struct {
	Version      string `json:"version"`
	Type         string `json:"type"`
	Title        string `json:"title"`
	AuthorName   string `json:"author_name"`
	AuthorURL    string `json:"author_url"`
	ProviderName string `json:"provider_name"`
	ProviderURL  string `json:"provider_url"`
	CacheAge     int    `json:"cache_age"`
	Width        int    `json:"width"`
	Height       int    `json:"height"`
	HTML         string `json:"html"`
}

func dimension(raw string, limit int) int {
	n, err := strconv.ParseUint(raw, 10, 31)
	if err != nil || n == 0 {
		return limit
	}
	return min(int(n), limit)
}

func (s *server) oembed(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Has("format") && q.Get("format") != "json" {
		answer(w, r, http.StatusNotImplemented, nil)
		return
	}
	u, err := url.Parse(q.Get("url"))
	if err != nil || u.User != nil || u.Scheme != s.origin.Scheme || !strings.EqualFold(u.Host, s.origin.Host) {
		answer(w, r, http.StatusNotFound, nil)
		return
	}
	page, err := s.public(r.Context(), u.EscapedPath())
	if err != nil {
		answer(w, r, s.statusOf(w, r, err), nil)
		return
	}
	base := s.deps.Base.String()
	b := page.Blog.Blog
	data := rich{
		Type: "rich", Version: "1.0", Title: displayTitle(page.Post), AuthorName: b.Settings.Title.String(),
		AuthorURL: base + address.Path(s.deps.Mode, address.BlogHome{Blog: b.Name}), ProviderName: page.Site.Name.String(), ProviderURL: base, CacheAge: CacheSeconds,
		Width: dimension(q.Get("maxwidth"), CardWidth), Height: dimension(q.Get("maxheight"), CardHeight),
	}
	var frame strings.Builder
	if err := s.frame.Execute(&frame, struct {
		Source string
		rich
	}{base + CardPrefix + s.path(page), data}); err != nil {
		answer(w, r, s.statusOf(w, r, err), nil)
		return
	}
	data.HTML = frame.String()
	body, err := json.Marshal(data)
	if err != nil {
		answer(w, r, s.statusOf(w, r, err), nil)
		return
	}
	answer(w, r, http.StatusOK, body)
}

func answer(w http.ResponseWriter, r *http.Request, status int, data []byte) {
	httpx.WithCSP(r.Context(), (*httpx.CSP).DataOnly)
	h := w.Header()
	h.Set("Content-Security-Policy", httpx.DataOnlyPolicy)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Type", "application/json")
	cache(h, status)
	if data == nil {
		data = []byte("{}")
	}
	w.WriteHeader(status)
	if _, err := w.Write(data); err != nil {
		panic(http.ErrAbortHandler)
	}
}

func cache(h http.Header, status int) {
	h.Set("Cache-Control", "no-store")
	if status == http.StatusOK {
		h.Set("Cache-Control", "public, max-age="+strconv.Itoa(CacheSeconds))
	}
}
