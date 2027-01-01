// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/pisati-platform/pisati/internal/embed"
	"github.com/pisati-platform/pisati/internal/testtier"
	"github.com/pisati-platform/pisati/internal/web"
)

const helloCard = embed.CardPrefix + "/uma/hello"

func checkCardPolicy(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	doc := parse(t, w)
	style := text(one(t, all(doc, "style"), "style"))
	digest := sha256.Sum256([]byte(style))
	csp := w.Header().Get("Content-Security-Policy")
	if !strings.Contains(style, "--accent-hue") || !strings.Contains(csp, "'sha256-"+base64.StdEncoding.EncodeToString(digest[:])+"'") || !strings.Contains(csp, "frame-ancestors *") || strings.Contains(csp, "script-src") || !strings.Contains(csp, "default-src 'none'") {
		t.Error(style, csp)
	}
	if w.Header().Get("Cross-Origin-Resource-Policy") != "cross-origin" || w.Header().Get("X-Robots-Tag") != "noindex" {
		t.Error(w.Header())
	}
	one(t, byAttr(doc, "meta", "content", "noindex"), "robots")
	icon := one(t, byAttr(doc, "link", "rel", "icon"), "blank icon")
	if href, _ := attr(icon, "href"); href != "data:," {
		t.Error("card icon needs a request")
	}
}

func TestCardPolicy(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	p, _, _ := publishedEmbed(t)
	w := embedGet(t, embedSite(t, p), helloCard)
	if w.Code != 200 || w.Header().Get("Cache-Control") != "public, max-age=300" {
		t.Fatal(w.Code, w.Header())
	}
	checkCardPolicy(t, w)
}

func TestCardHoldsNothingForeign(t *testing.T) {
	t.Parallel()
	p, _, _ := publishedEmbed(t)
	doc := parse(t, embedGet(t, embedSite(t, p), helloCard))
	for n := range doc.Descendants() {
		switch n.Data {
		case "script", "form", "img", "iframe":
			t.Error(n.Data)
		}
		for _, a := range n.Attr {
			if n.Data == "link" && a.Key == "href" && a.Val == "data:," {
				continue
			}
			if strings.HasPrefix(a.Key, "on") || a.Key == "src" || a.Key == "href" && a.Val != helloURL && a.Val != "/static/assets/card.css" {
				t.Error(a)
			}
		}
	}
	link := one(t, all(doc, "a"), "post link")
	for k, want := range map[string]string{"href": helloURL, "rel": "noopener", "target": "_blank"} {
		if got, _ := attr(link, k); got != want {
			t.Error(k, got)
		}
	}
	for _, want := range []string{"Read post", "Morning.", "Hello", "Uma", "blog.example.org"} {
		if !strings.Contains(text(doc), want) {
			t.Error(want)
		}
	}
}

func TestCardNeverTouchesCookies(t *testing.T) {
	t.Parallel()
	p, u, _ := publishedEmbed(t)
	h := embedSite(t, p)
	for _, path := range []string{helloCard, oembedURL(helloURL)} {
		plain := embedGet(t, h, path)
		signed := embedGet(t, h, path, u.cookie, requestCookie("pisati-theme", "dark"))
		if plain.Code != 200 || plain.Body.String() != signed.Body.String() {
			t.Error(path)
		}
	}
}

func TestUnavailableCard(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := missingEmbeds(t, func(path string) string { return embed.CardPrefix + path })
	checkCardPolicy(t, w)
	if text(one(t, all(parse(t, w), "h1"), "heading")) != "This post isn't available." {
		t.Error(w.Body)
	}
}

func TestCardIgnoresCustomCSS(t *testing.T) {
	t.Parallel()
	p, u, _ := publishedEmbed(t)
	if err := p.blogs.SaveCSS(t.Context(), p.session(u.cookie), u.blog.PublicID, "p { color: red }"); err != nil {
		t.Fatal(err)
	}
	w := embedGet(t, embedSite(t, p), helloCard)
	style := one(t, byAttr(parse(t, w), "link", "rel", "stylesheet"), "stylesheet")
	for k, want := range map[string]string{"rel": "stylesheet", "href": "/static/assets/card.css", "integrity": "sha384-example", "crossorigin": "anonymous"} {
		if got, _ := attr(style, k); got != want {
			t.Error(k, got)
		}
	}
	if strings.Contains(w.Body.String(), "color: red") {
		t.Error(w.Body)
	}
}

func TestCardAsset(t *testing.T) {
	t.Parallel()
	fs := fstest.MapFS{
		".vite/manifest.json": {Data: []byte(`{"web/css/card.css":{"file":"assets/card.css","isEntry":true},"web/css/layers.css":{"file":"assets/site.css","isEntry":true}}`)},
		"assets/card.css":     {Data: []byte("body{}")},
		"assets/site.css":     {Data: []byte("p{}")},
	}
	dev, err := web.NewAssets(t.Context(), fs, baseURL(t, "http://localhost:8080"), devConfig(t, "http://localhost:5173"))
	if err != nil {
		t.Fatal(err)
	}
	if tag, ok := dev.CardTag(); ok {
		t.Errorf("development card loads %q", tag.URL())
	}
	a := production(t, fs)
	tag, ok := a.CardTag()
	if _, sri := tag.Integrity(); !ok || !tag.CrossOrigin() || !sri || tag.URL() != "/static/assets/card.css" {
		t.Fatal(tag)
	}
	for path, want := range map[string]string{tag.URL(): "*", "/static/assets/site.css": ""} {
		w := httptest.NewRecorder()
		a.Handler().ServeHTTP(w, httptest.NewRequestWithContext(t.Context(), "GET", path, nil))
		if w.Code != 200 || w.Header().Get("Access-Control-Allow-Origin") != want {
			t.Error(path, w.Code, w.Header())
		}
	}
}
