// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/post"
	sitecfg "github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/embed"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/testtier"
)

func embedSite(t testing.TB, p *pisati) http.Handler {
	t.Helper()
	return embedSiteLogging(t, p, slog.New(slog.DiscardHandler))
}

func embedSiteLogging(t testing.TB, p *pisati, log *slog.Logger) http.Handler {
	t.Helper()
	h, err := embed.New(embed.Deps{Style: func() (embed.Style, bool) {
		return embed.Style{URL: "/static/assets/card.css", Integrity: "sha384-example"}, true
	}, Reading: p.reading, Single: p.blogs.Single, Mode: p.deps.Mode, Base: p.deps.Base, Log: log})
	if err != nil {
		t.Fatal(err)
	}
	return httpx.Chain(h, httpx.SecurityHeaders(p.deps.Base, config.HSTSHostOnly, config.Dev{}))
}

func embedGet(t testing.TB, h http.Handler, path string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil)
	for _, c := range cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Header().Get("Set-Cookie") != "" || w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal(w.Header())
	}
	return w
}

// TestEmbedFaultIsLogged: a fault of the server's is no missing post: both
// forms of an embed answer 500 and log its cause.
func TestEmbedFaultIsLogged(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	p, _, _ := publishedEmbed(t)
	var logs strings.Builder
	h := embedSiteLogging(t, p, slog.New(slog.NewTextHandler(&logs, nil)))
	p.exec(`ALTER TABLE revisions RENAME TO gone`)
	for _, path := range []string{oembedURL(helloURL), embed.CardPrefix + "/uma/hello"} {
		logs.Reset()
		if w := embedGet(t, h, path); w.Code != http.StatusInternalServerError || !strings.Contains(logs.String(), "revisions") {
			t.Errorf("%s = %d, logged %q", path, w.Code, logs.String())
		}
	}
}

// TestEmbedQuietWhenTheClientIsGone: a browser that leaves while an embed
// loads is no fault of the server's, and is not logged as one.
func TestEmbedQuietWhenTheClientIsGone(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	p, _, _ := publishedEmbed(t)
	var logs strings.Builder
	h := embedSiteLogging(t, p, slog.New(slog.NewTextHandler(&logs, nil)))
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	for _, path := range []string{oembedURL(helloURL), helloCard} {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(gone, http.MethodGet, path, nil))
	}
	if logs.Len() != 0 {
		t.Errorf("logged for requests whose client had gone:\n%s", logs.String())
	}
}

// TestEmbedOfAPostBeingDrawnIsBusy: a post whose render is stale, and can't
// be drawn at once, is no fault: both forms ask to be tried again.
func TestEmbedOfAPostBeingDrawnIsBusy(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	p, _, _ := publishedEmbed(t)
	var logs strings.Builder
	h := embedSiteLogging(t, p, slog.New(slog.NewTextHandler(&logs, nil)))
	p.exec(`UPDATE revisions SET renderer_version = 1, renderer_fingerprint = 'old', render_stamp = 'old'`)
	// A closed Reading draws nothing, so the answer waits for no draw.
	if err := p.reading.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{oembedURL(helloURL), embed.CardPrefix + "/uma/hello"} {
		w := embedGet(t, h, path)
		if w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") == "" || logs.Len() != 0 {
			t.Errorf("%s = %d %v, logged %q", path, w.Code, w.Header(), logs.String())
		}
	}
}

const helloURL = origin + "/uma/hello"

func oembedURL(raw string) string { return embed.OEmbedPath + "?url=" + url.QueryEscape(raw) }

func publishedEmbed(t testing.TB) (*pisati, blogWriter, account.PublicID) {
	t.Helper()
	p := newPisati(t, options{})
	u := p.writer("uma", account.RoleUser)
	p.setBlog(u, "Uma", nil)
	id := p.publish(u, "hello", app.Edit{Title: "Hello", Date: post.NoDate{}, Text: "Morning."})
	return p, u, id
}

func TestOEmbedForAPublicAndAnUnlistedBlog(t *testing.T) {
	t.Parallel()
	p, u, _ := publishedEmbed(t)
	p.changeSite(func(s *sitecfg.Settings) { s.Name = siteName(t, "Garden") })
	p.publish(u, "about", app.Edit{Title: "About", Date: post.NoDate{}, Kind: post.KindPage, Menu: "1", Text: "Me"})
	h := embedSite(t, p)
	for _, v := range []string{"public", "unlisted"} {
		p.setBlog(u, "Uma", func(f *app.SettingsForm) { f.Visibility = v })
		for _, title := range []string{"Hello", "About"} {
			path := "/uma/" + strings.ToLower(title)
			w := embedGet(t, h, oembedURL(origin+path))
			if w.Code != 200 || w.Header().Get("Content-Type") != "application/json" || w.Header().Get("Cache-Control") != "public, max-age=300" || w.Header().Get("Content-Security-Policy") != httpx.DataOnlyPolicy || w.Header().Get("X-Content-Type-Options") != "nosniff" {
				t.Fatal(w.Code, w.Header())
			}
			want := map[string]any{"type": "rich", "version": "1.0", "author_name": "Uma", "author_url": origin + "/uma/", "provider_name": "Garden", "provider_url": origin, "title": title, "width": 600.0, "height": 200.0, "cache_age": 300.0, "html": fmt.Sprintf(`<iframe src="%s/_/embed%s" width="600" height="200" sandbox="allow-popups allow-popups-to-escape-sandbox" loading="lazy" title="%s"></iframe>`, origin, path, title)}
			var got map[string]any
			if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("%s %s got %v (%v)", v, path, got, err)
			}
		}
	}
}

func missingEmbeds(t *testing.T, target func(string) string) *httptest.ResponseRecorder {
	t.Helper()
	p, u, _ := publishedEmbed(t)
	h := embedSite(t, p)
	get := func(path string) *httptest.ResponseRecorder { return embedGet(t, h, target(path), u.cookie) }
	missing := get("/uma/missing")
	if missing.Code != 404 {
		t.Fatal(missing.Code)
	}
	check := func(path string) {
		t.Helper()
		got := get(path)
		if got.Code != 404 || got.Body.String() != missing.Body.String() || !reflect.DeepEqual(got.Header(), missing.Header()) {
			t.Errorf("%s: %d %s %v", path, got.Code, got.Body, got.Header())
		}
	}
	p.newPost(u, app.Edit{Date: post.NoDate{}, Slug: "unfinished", Text: "Draft.", Lang: "en"}, app.HowSave)
	p.publish(u, "soon", app.Edit{Date: formDate("2099-01-01T09:30"), Text: "Soon."})
	for _, path := range []string{"/uma/unfinished", "/uma/soon", "/uma/", "/uma/tag/rain"} {
		check(path)
	}
	const path = "/uma/hello"
	p.changeSite(func(s *sitecfg.Settings) { s.MembersOnly = sitecfg.On })
	check(path)
	p.changeSite(func(s *sitecfg.Settings) { s.MembersOnly = sitecfg.Off })
	for _, v := range []string{"private", "password"} {
		p.setBlog(u, "Uma", func(f *app.SettingsForm) {
			f.Visibility = v
			if v == "password" {
				f.Password = phraseFor(u)
			}
		})
		check(path)
	}
	p.setBlog(u, "Uma", nil)
	p.setStanding(u, blog.StandingSuspended, "")
	check(path)
	p.setStanding(u, blog.StandingNormal, "")
	p.allowBlogs("2")
	u.blog = p.makeBlog(u, "notes")
	p.publish(u, "hello", edit("Hello"))
	if err := p.blogs.Delete(t.Context(), p.session(u.cookie), u.blog.PublicID, "notes"); err != nil {
		t.Fatal(err)
	}
	check("/notes/hello")
	return missing
}

func TestOEmbedOneNotFound(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	missing := missingEmbeds(t, func(path string) string { return oembedURL(origin + path) })
	if missing.Header().Get("Content-Type") != "application/json" {
		t.Fatal(missing.Header())
	}
	p, _, _ := publishedEmbed(t)
	h := embedSite(t, p)
	for _, path := range []string{embed.OEmbedPath, oembedURL("javascript:alert(1)"), oembedURL("https://else.example/uma/hello"), oembedURL("http://blog.example.org/uma/hello")} {
		w := embedGet(t, h, path)
		if w.Code != 404 || w.Body.String() != missing.Body.String() || !reflect.DeepEqual(w.Header(), missing.Header()) {
			t.Error(path, w.Code, w.Body)
		}
	}
}

func TestOEmbedURLForms(t *testing.T) {
	t.Parallel()
	p, u, id := publishedEmbed(t)
	v := p.view(u, id)
	e := v.Copy.Edit
	e.Slug = "renamed"
	p.save(u, id, v.Copy.Version, e, app.HowPublish)
	h := embedSite(t, p)
	for _, raw := range []string{helloURL, helloURL + "?a=b#c", strings.ToUpper(origin) + "/uma/hello"} {
		w := embedGet(t, h, oembedURL(raw))
		if w.Code != 200 || !strings.Contains(w.Body.String(), origin+"/_/embed/uma/renamed") {
			t.Error(raw, w.Code, w.Body)
		}
	}
}

func TestMaxWidthAndHeight(t *testing.T) {
	t.Parallel()
	p, _, _ := publishedEmbed(t)
	h := embedSite(t, p)
	for _, n := range []string{"300", "100", "2000", "0", "-1", "abc", strings.Repeat("9", 30)} {
		w := embedGet(t, h, oembedURL(helloURL)+"&maxwidth="+n+"&maxheight="+n)
		var got struct {
			Width  int    `json:"width"`
			Height int    `json:"height"`
			HTML   string `json:"html"`
		}
		width, height := 600, 200
		if n == "300" {
			width = 300
		}
		if n == "100" {
			width, height = 100, 100
		}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.Width != width || got.Height != height || !strings.Contains(got.HTML, fmt.Sprintf(`width="%d" height="%d"`, width, height)) {
			t.Error(n, got, err)
		}
	}
}

func TestFormat(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	p, _, _ := publishedEmbed(t)
	h := embedSite(t, p)
	for suffix, status := range map[string]int{"": 200, "&format=json": 200, "&format=xml": 501, "&format=yaml": 501} {
		if got := embedGet(t, h, oembedURL(helloURL)+suffix).Code; got != status {
			t.Errorf("%s: %d", suffix, got)
		}
	}
}

func TestTitleIsEscapedInTheIframe(t *testing.T) {
	t.Parallel()
	p, u, _ := publishedEmbed(t)
	const title = `"><script>`
	p.publish(u, "title", app.Edit{Date: post.NoDate{}, Title: title, Text: "Hello"})
	w := embedGet(t, embedSite(t, p), oembedURL(origin+"/uma/title"))
	var got struct {
		HTML string `json:"html"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || !strings.Contains(got.HTML, `title="&#34;&gt;&lt;script&gt;"`) {
		t.Error(got, err)
	}
}

func FuzzOEmbedURL(f *testing.F) {
	p, _, _ := publishedEmbed(f)
	h := embedSite(f, p)
	f.Add(helloURL)
	f.Add("https://else.example/uma/hello")
	f.Fuzz(func(t *testing.T, raw string) {
		w := embedGet(t, h, oembedURL(raw))
		if w.Code == 200 {
			u, err := url.Parse(raw)
			if err != nil || u.Scheme != "https" || !strings.EqualFold(u.Host, "blog.example.org") || u.User != nil {
				t.Fatalf("accepted %q", raw)
			}
		}
	})
}

func TestOEmbedSingle(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	p := newPisati(t, options{mode: sitecfg.ModeSingle})
	u := p.writer("solo", account.RoleOwner)
	p.setBlog(u, "Solo", nil)
	p.publish(u, "hello", edit("Hello"))
	w := embedGet(t, embedSite(t, p), oembedURL(origin+"/hello"))
	if w.Code != 200 || !strings.Contains(w.Body.String(), origin+"/_/embed/hello") {
		t.Error(w.Code, w.Body)
	}
}
