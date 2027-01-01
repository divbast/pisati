// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/html"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/post"
	sitecfg "github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/web"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// robotsHidden is the X-Robots-Tag of a page no search engine should
// keep.
const robotsHidden = "noindex, nofollow"

// testRoutes has p serve, in place of the site's routes, those routes
// registers on a mux of their own, through Route, inside the cache policy
// and the chain newPisati gives the site.
func (p *pisati) testRoutes(routes func(mux *http.ServeMux)) {
	p.t.Helper()
	mux := http.NewServeMux()
	routes(mux)
	h := web.SessionMiddleware(p.sessions, p.bad, p.log)(web.CachePolicy(mux))
	p.h = httpx.Chain(h, httpx.SecurityHeaders(p.deps.Base, config.HSTSHostOnly, config.Dev{}), httpx.CrossOrigin(p.deps.Base, p.site, web.ServerPost))
}

// changeSite changes the site's own settings as change does.
func (p *pisati) changeSite(change func(*sitecfg.Settings)) {
	p.t.Helper()
	if _, err := p.settings.ChangeSite(p.t.Context(), sitecfg.ModeMulti, func(s *sitecfg.Settings) error {
		change(s)
		return nil
	}); err != nil {
		p.t.Fatalf("ChangeSite: %v", err)
	}
}

// siteName parses s as the site's name.
func siteName(t testing.TB, s string) sitecfg.Name {
	t.Helper()
	n, err := sitecfg.ParseName(s)
	if err != nil {
		t.Fatalf("ParseName(%q): %v", s, err)
	}
	return n
}

// wantNoScript fails the test unless w carries no script and no nonce:
// script-src 'none' in its policy, which names no nonce, and no script
// element and no nonce attribute in its body.
func wantNoScript(t testing.TB, w *httptest.ResponseRecorder, what string) {
	t.Helper()
	csp := w.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "; script-src 'none'; ") || strings.Contains(csp, "nonce-") {
		t.Errorf("%s: the policy %q allows a script or names a nonce", what, csp)
	}
	body := w.Body.String()
	if strings.Contains(body, "<script") || strings.Contains(body, "nonce") {
		t.Errorf("%s: the body holds a script or a nonce:\n%s", what, body)
	}
}

// bodyChildren returns the elements body holds, in order.
func bodyChildren(t *testing.T, doc *html.Node) []*html.Node {
	t.Helper()
	body := one(t, all(doc, "body"), "body elements")
	var out []*html.Node
	for c := body.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.ElementNode {
			out = append(out, c)
		}
	}
	return out
}

func TestReadingLayoutLoadsNoScript(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	w, doc := p.page("/", http.StatusOK)
	wantNoScript(t, w, "the home page")
	wantNoInlineCode(t, doc, w.Body.String())

	children := bodyChildren(t, doc)
	if len(children) != 4 {
		t.Fatalf("the body holds %d elements, want 4: the skip link, the header, main and the footer", len(children))
	}
	if href, _ := attr(children[0], "href"); children[0].Data != "a" || href != "#main" {
		t.Errorf("the body's first element is <%s href=%q>, want the skip link to #main", children[0].Data, href)
	}
	if children[1].Data != "header" || children[2].Data != "main" || children[3].Data != "footer" {
		t.Errorf("the body holds %s, %s, %s after the skip link, want header, main, footer",
			children[1].Data, children[2].Data, children[3].Data)
	}
	form := one(t, byAttr(children[1], "form", "action", "/_/theme"), "theme forms in the header")
	if method, _ := attr(form, "method"); method != "post" {
		t.Errorf("the theme form's method is %q, want post", method)
	}
	if id, _ := attr(children[2], "id"); id != "main" {
		t.Errorf("main's id is %q, want main", id)
	}
	if n := len(all(doc, "h1")); n != 1 {
		t.Errorf("%d h1 elements, want 1", n)
	}
}

func TestDevModeKeepsVitesClientAndStoresNothing(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{base: "http://localhost:8080", dev: devConfig(t, "http://localhost:5174")})
	for _, tt := range []struct {
		target string
		status int
	}{
		{target: "/", status: http.StatusOK},
		{target: "/no/such/page", status: http.StatusNotFound},
	} {
		w, doc := p.page(tt.target, tt.status)
		nonce := nonceOf(t, w)
		var srcs []string
		for _, s := range all(doc, "script") {
			src, _ := attr(s, "src")
			srcs = append(srcs, src)
			if got, _ := attr(s, "nonce"); got != nonce {
				t.Errorf("%s: <script src=%q> carries the nonce %q, want %q", tt.target, src, got, nonce)
			}
		}
		if got := strings.Join(srcs, " "); got != "http://localhost:5174/static/@vite/client" {
			t.Errorf("%s: the scripts are %q, want Vite's client alone", tt.target, got)
		}
		meta := one(t, byAttr(doc, "meta", "property", "csp-nonce"), "csp-nonce meta elements")
		if got, _ := attr(meta, "nonce"); got != nonce {
			t.Errorf("%s: the csp-nonce meta carries %q, want %q", tt.target, got, nonce)
		}
		wantCache(t, w, noStore, tt.target+" in dev mode")
	}
}

// TestNoCacheablePageCarriesANonce: no response a shared cache may keep
// carries a nonce, in its policy or its body, nor a script. Every GET the
// site serves is asked for by a visitor with no session, with a path
// nothing serves and each error page. Later tasks add their addresses to
// the table.
func TestNoCacheablePageCarriesANonce(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	id := p.newPost(uma, edit("A draft to share."), app.HowSave)
	p.newPost(uma, app.Edit{Date: post.NoDate{}, Title: "Hello", Text: "About #rain.", Slug: "hello", Lang: "en"}, app.HowPublish)
	p.changeSite(func(s *sitecfg.Settings) { s.Reader = sitecfg.On })
	reqs := []request{
		// The landing page and the reader, whole and by tag and page.
		{target: "/"},
		{target: "/read"},
		{target: "/read/tag/rain"},
		{target: "/read/page/2"},
		{method: http.MethodHead, target: "/read"},
		// A public blog's reading pages, and a redirect.
		{target: "/uma/"},
		{target: "/uma/hello"},
		{target: "/uma/tag/rain"},
		{target: "/uma/archive"},
		{target: "/uma/search"},
		{target: "/uma/search?q=rain"},
		{target: "/read/search"},
		{target: "/read/search?q=rain"},
		{target: "/uma/feed/atom"},
		{target: "/uma/feed/rss"},
		{target: "/uma/tag/rain/feed/atom"},
		{target: "/read/feed/atom"},
		{target: "/read/feed/rss"},
		{target: "/sitemap.xml"},
		{target: "/sitemap-1.xml"},
		{target: "/robots.txt"},
		{method: http.MethodHead, target: "/uma/feed/atom"},
		{target: "/uma/unlock"},
		{target: "/nemo/unlock"},
		{method: http.MethodPost, target: "/_/unlock", body: "blog=uma&password=none"},
		{method: http.MethodHead, target: "/uma/hello"},
		{target: "/uma/page/2"},
		{target: "/uma"},
		{method: http.MethodHead, target: "/"},
		{method: http.MethodHead, target: "/no/such/page"},
		{target: previewPath(id)},
		{target: p.share(uma, id)},
		{target: "/share/" + aToken},
		{target: "/_/blog-css/" + strings.Repeat("0", 64) + ".css"},
		{target: "/static/maths/none/none.css"},
		{target: "/no/such/page?q=1"},
		// The error pages.
		{method: http.MethodPost, target: "/no/such/page"},
		{target: "/", body: "x", length: 1},
		{method: http.MethodPost, target: "/_/theme", body: "next=%zz"},
		{method: http.MethodPost, target: "/_/theme", body: "theme=dark", header: map[string]string{"Sec-Fetch-Site": "cross-site"}},
	}
	for _, rt := range siteRoutes {
		if rt.method == http.MethodGet {
			reqs = append(reqs, request{target: rt.target})
		}
	}
	public := 0
	for _, req := range reqs {
		w := p.do(req)
		if !strings.HasPrefix(w.Header().Get("Cache-Control"), "public") {
			continue
		}
		public++
		what := req.method + " " + req.target
		if csp := w.Header().Get("Content-Security-Policy"); strings.Contains(csp, "nonce-") {
			t.Errorf("%s (%d, %s): the policy names a nonce: %s", what, w.Code, w.Header().Get("Cache-Control"), csp)
		}
		if body := w.Body.String(); strings.Contains(body, "nonce=") || strings.Contains(body, "<script") {
			t.Errorf("%s (%d, %s): the body holds a nonce or a script", what, w.Code, w.Header().Get("Cache-Control"))
		}
	}
	// The home page, its HEAD, the blog's pages, the 404s and the static
	// file at least.
	if public < 10 {
		t.Errorf("%d responses a shared cache may keep, want 10 or more", public)
	}
}

func TestNotFoundHasNoScriptAndIsStillCacheable(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	w, doc := p.page("/no/such/page", http.StatusNotFound)
	wantCache(t, w, publicPage, "a 404 with no session")
	wantNoScript(t, w, "a 404 with no session")
	if got := w.Header().Get("X-Robots-Tag"); got != "" {
		t.Errorf("a 404 with no session: X-Robots-Tag %q, want none", got)
	}
	if h1 := one(t, all(doc, "h1"), "h1 elements"); text(h1) != msg.NotFoundTitle(msg.English) {
		t.Errorf("the 404's heading is %q, want %q", text(h1), msg.NotFoundTitle(msg.English))
	}

	// A signed-in visitor's 404 is theirs alone.
	signedIn := p.signIn(p.account("uma", account.RoleUser), auth.MethodPasskey, firefoxOnMac)
	w = p.do(request{target: "/no/such/page", cookies: []*http.Cookie{signedIn}})
	if w.Code != http.StatusNotFound {
		t.Fatalf("a 404, signed in: %d", w.Code)
	}
	wantCache(t, w, noStore, "a 404, signed in")
	if got := w.Header().Get("X-Robots-Tag"); got != robotsHidden {
		t.Errorf("a 404, signed in: X-Robots-Tag %q, want %q", got, robotsHidden)
	}

	// A static file's miss runs no script, signed in too, so its page
	// loads none its policy would refuse.
	w = p.do(request{target: "/static/maths/none/none.css", cookies: []*http.Cookie{signedIn}})
	if w.Code != http.StatusNotFound {
		t.Fatalf("a static file's miss, signed in: %d", w.Code)
	}
	wantCache(t, w, noStore, "a static file's miss, signed in")
	wantNoScript(t, w, "a static file's miss, signed in")
}

// TestSettingsOutageLogsOnce: while the site's settings cannot be read, a
// page shows the defaults, no cache keeps it, and the failure is logged
// once a request, however many times the request draws a page.
func TestSettingsOutageLogsOnce(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	signedIn := p.signIn(p.account("uma", account.RoleUser), auth.MethodPasskey, firefoxOnMac)
	p.exec(hide("site_settings"))
	// The export page draws its page, then fails to read its notices, and
	// draws the 500 page.
	p.exec(hide("notices"))
	logged := func() int {
		n := 0
		for _, rec := range p.records() {
			if rec["msg"] == "the site's settings could not be read, so the page shows the defaults" {
				n++
			}
		}
		return n
	}
	for _, tt := range []struct {
		name   string
		req    request
		status int
	}{
		{name: "a 404", req: request{target: "/no/such/page"}, status: http.StatusNotFound},
		{
			name: "the export page", req: request{target: "/account/export", cookies: []*http.Cookie{signedIn}},
			status: http.StatusInternalServerError,
		},
	} {
		before := logged()
		w := p.do(tt.req)
		if w.Code != tt.status {
			t.Errorf("%s: %d, want %d", tt.name, w.Code, tt.status)
		}
		wantCache(t, w, noStore, tt.name)
		if !strings.Contains(w.Body.String(), msg.SiteName(msg.English)) {
			t.Errorf("%s: the page does not show the default name", tt.name)
		}
		if n := logged() - before; n != 1 {
			t.Errorf("%s: the outage was logged %d times, want once", tt.name, n)
		}
	}
}

func TestCachePolicyBySurface(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	signedIn := []*http.Cookie{p.signIn(p.account("uma", account.RoleUser), auth.MethodPasskey, firefoxOnMac)}
	page := p.site.ReadingHandler(func() web.ReadingPage { return web.ReadingPage{Title: "A page", Body: "Words."} })
	p.testRoutes(func(mux *http.ServeMux) {
		p.site.Route(mux, "GET /plain", &web.Public{}, httpx.NotIsolated, 0, page)
		p.site.Route(mux, "GET /hidden", &web.Public{}, httpx.NotIsolated, 0, web.MarkHidden(page))
		p.site.Route(mux, "GET /private", &web.Public{}, httpx.NotIsolated, 0, web.MarkPrivate(page))
	})

	for _, tt := range []struct {
		name, target string
		cookies      []*http.Cookie
		want, robots string
	}{
		{name: "unmarked", target: "/plain", want: publicPage},
		{name: "hidden", target: "/hidden", want: publicPage, robots: robotsHidden},
		{name: "private", target: "/private", want: noStore, robots: robotsHidden},
		{name: "unmarked, signed in", target: "/plain", cookies: signedIn, want: noStore, robots: robotsHidden},
		{name: "hidden, signed in", target: "/hidden", cookies: signedIn, want: noStore, robots: robotsHidden},
		{name: "private, signed in", target: "/private", cookies: signedIn, want: noStore, robots: robotsHidden},
	} {
		w := p.do(request{target: tt.target, cookies: tt.cookies})
		if w.Code != http.StatusOK {
			t.Errorf("%s: %d, want 200", tt.name, w.Code)
			continue
		}
		wantCache(t, w, tt.want, tt.name)
		if got := w.Header().Get("X-Robots-Tag"); got != tt.robots {
			t.Errorf("%s: X-Robots-Tag %q, want %q", tt.name, got, tt.robots)
		}
		// A 304 says the same of the page as its 200.
		again := p.do(request{target: tt.target, cookies: tt.cookies, header: map[string]string{"If-None-Match": w.Header().Get("ETag")}})
		if again.Code != http.StatusNotModified {
			t.Errorf("%s: with its ETag, %d, want 304", tt.name, again.Code)
			continue
		}
		wantCache(t, again, tt.want, tt.name+", 304")
		if got := again.Header().Get("X-Robots-Tag"); got != tt.robots {
			t.Errorf("%s, 304: X-Robots-Tag %q, want %q", tt.name, got, tt.robots)
		}
	}
}

// reading is a reading page a test changes between requests.
type reading struct {
	mu   sync.Mutex
	page web.ReadingPage
}

func (r *reading) get() web.ReadingPage {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.page
}

func (r *reading) set(change func(*web.ReadingPage)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	change(&r.page)
}

func TestETagFollowsEveryInput(t *testing.T) {
	t.Parallel()

	modified := time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)
	start := web.ReadingPage{Title: "A page", Body: "Words.", Modified: modified}
	// serve returns a site serving the page at /page, on the build b.
	serve := func(b map[string]string) (*pisati, *reading) {
		o := options{}
		if b != nil {
			o.build = build(b["manifest"])
			o.build[b["file"]] = o.build[stylesheet]
		}
		p := newPisati(t, o)
		pg := &reading{page: start}
		p.testRoutes(func(mux *http.ServeMux) {
			p.site.Route(mux, "GET /page", &web.Public{}, httpx.NotIsolated, 0, p.site.ReadingHandler(pg.get))
		})
		return p, pg
	}
	p, pg := serve(nil)
	get := func(p *pisati, req request) *httptest.ResponseRecorder {
		t.Helper()
		req.target = "/page"
		w := p.do(req)
		if w.Code != http.StatusOK || w.Header().Get("ETag") == "" {
			t.Fatalf("GET /page = %d with ETag %q, want 200 and one", w.Code, w.Header().Get("ETag"))
		}
		return w
	}
	first := get(p, request{})
	tag := first.Header().Get("ETag")
	if len(tag) != 34 || !strings.HasPrefix(tag, `"`) || strings.Trim(tag[1:33], "0123456789abcdef") != "" {
		t.Errorf("ETag %s, want a strong tag of 32 hex digits", tag)
	}
	if got := get(p, request{}).Header().Get("ETag"); got != tag {
		t.Errorf("the same page drawn again has the ETag %s, want %s", got, tag)
	}
	if got := first.Header().Get("Last-Modified"); got != modified.Format(http.TimeFormat) {
		t.Errorf("Last-Modified %q, want %q", got, modified.Format(http.TimeFormat))
	}

	seen := map[string]string{tag: "the first page"}
	differs := func(what, got string) {
		t.Helper()
		if was, ok := seen[got]; ok {
			t.Errorf("%s: the ETag %s is that of %s", what, got, was)
		}
		seen[got] = what
	}
	pg.set(func(r *web.ReadingPage) { r.Body = "Other words." })
	differs("a change of body", get(p, request{}).Header().Get("ETag"))
	pg.set(func(r *web.ReadingPage) { r.Body, r.Title = start.Body, "Another title" })
	differs("a change of title", get(p, request{}).Header().Get("ETag"))
	pg.set(func(r *web.ReadingPage) { r.Title = start.Title })
	if got := get(p, request{}).Header().Get("ETag"); got != tag {
		t.Errorf("the first page again has the ETag %s, want %s", got, tag)
	}
	dark := get(p, request{cookies: []*http.Cookie{requestCookie("pisati-theme", "dark")}})
	differs("a theme cookie", dark.Header().Get("ETag"))
	q, _ := serve(nil)
	if got := get(q, request{}).Header().Get("ETag"); got != tag {
		t.Errorf("the same page of a second site has the ETag %s, want %s", got, tag)
	}
	q.changeSite(func(s *sitecfg.Settings) { s.Name = siteName(t, "Riverside Notes") })
	differs("a change of the site's name", get(q, request{}).Header().Get("ETag"))
	other, _ := serve(map[string]string{
		"manifest": strings.Replace(manifest, stylesheet, "assets/layers-Ab12Cd34.css", 1),
		"file":     "assets/layers-Ab12Cd34.css",
	})
	differs("another stylesheet address", get(other, request{}).Header().Get("ETag"))

	// A request that names the ETag gets 304, with no body, kept as the
	// 200 is.
	w := p.do(request{target: "/page", header: map[string]string{"If-None-Match": tag}})
	if w.Code != http.StatusNotModified || w.Body.Len() != 0 || w.Header().Get("ETag") != tag {
		t.Errorf("If-None-Match: %d with %d bytes and ETag %q, want 304, none and %s", w.Code, w.Body.Len(), w.Header().Get("ETag"), tag)
	}
	wantCache(t, w, publicPage, "a 304")
	for _, tt := range []struct {
		name  string
		since time.Time
		want  int
	}{
		{name: "since it changed", since: modified, want: http.StatusNotModified},
		{name: "since later", since: modified.Add(time.Hour), want: http.StatusNotModified},
		{name: "since before it changed", since: modified.Add(-time.Second), want: http.StatusOK},
	} {
		w := p.do(request{target: "/page", header: map[string]string{"If-Modified-Since": tt.since.Format(http.TimeFormat)}})
		if w.Code != tt.want {
			t.Errorf("If-Modified-Since %s: %d, want %d", tt.name, w.Code, tt.want)
		}
	}

	head := p.do(request{method: http.MethodHead, target: "/page"})
	if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("ETag") != tag ||
		head.Header().Get("Content-Type") != "text/html; charset=utf-8" {
		t.Errorf("HEAD: %d with %d bytes, ETag %q, Content-Type %q; want 200, none, %s, HTML", head.Code, head.Body.Len(),
			head.Header().Get("ETag"), head.Header().Get("Content-Type"), tag)
	}
	wantCache(t, head, publicPage, "HEAD")
}

func TestPreviewUsesTheReadingLayout(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	id := p.newPost(uma, edit("A draft to look at."), app.HowSave)
	for _, tt := range []struct {
		name string
		req  request
	}{
		{name: "the preview", req: request{target: previewPath(id), cookies: []*http.Cookie{uma.cookie}}},
		{name: "the share view", req: request{target: p.share(uma, id)}},
	} {
		w := p.do(tt.req)
		wantBlogPage(t, w, tt.name)
		wantNoScript(t, w, tt.name)
		doc := parse(t, w)
		main := one(t, all(doc, "main"), "main elements")
		var classes []string
		for c := main.FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.ElementNode {
				classes = append(classes, attrOr(c, "class"))
			}
		}
		if strings.Join(classes, " ") != "preview-bar blog-frame" {
			t.Errorf("%s: main holds %q, want the preview bar, then the blog's frame", tt.name, classes)
		}
	}
}

// metaOf returns the head's elements that carry the page's meta: its
// canonical and alternate links, and its meta elements with a name or a
// property, each as "<tag> <rel|name|property> <the rest>".
func metaOf(t *testing.T, doc *html.Node) []string {
	t.Helper()
	head := one(t, all(doc, "head"), "head elements")
	var out []string
	for _, l := range all(head, "link") {
		rel := attrOr(l, "rel")
		if rel == "canonical" || rel == "alternate" {
			out = append(out, "link "+rel+" "+attrOr(l, "type")+" "+attrOr(l, "title")+" "+attrOr(l, "href"))
		}
	}
	for _, m := range all(head, "meta") {
		if name := attrOr(m, "name"); name != "" && name != "viewport" {
			out = append(out, "meta "+name+" "+attrOr(m, "content"))
		}
		if prop := attrOr(m, "property"); prop != "" {
			out = append(out, "meta "+prop+" "+attrOr(m, "content"))
		}
	}
	return out
}

func TestMetaIsWrittenOnlyWhenSet(t *testing.T) {
	t.Parallel()

	published := time.Date(2026, 11, 2, 8, 0, 0, 0, time.UTC)
	changed := time.Date(2026, 11, 3, 9, 15, 30, 0, time.UTC)
	full := web.ReadingMeta{
		Canonical:   origin + "/uma/a-post",
		Description: "A short summary.",
		Feeds: []web.ReadingFeed{
			{Title: "Uma (Atom)", Href: origin + "/uma/feed.atom", Type: "application/atom+xml"},
			{Title: "Uma (RSS)", Href: origin + "/uma/feed.rss", Type: "application/rss+xml"},
		},
		Card: web.ReadingCard{
			Kind: "article", Title: "A post", Description: "A short summary.", URL: origin + "/uma/a-post",
			Published: published, Modified: changed,
		},
		OwnerLinks: []web.ReadingLink{{Text: "Edit this post", Href: "/posts/x/edit"}, {Text: "Posts", Href: "/blogs/x"}},
	}
	website := web.ReadingMeta{
		Canonical: origin + "/uma/",
		// A card with no description writes none.
		Card: web.ReadingCard{Kind: "website", Title: "Uma", URL: origin + "/uma/"},
	}
	p := newPisati(t, options{})
	p.testRoutes(func(mux *http.ServeMux) {
		for path, m := range map[string]web.ReadingMeta{"/full": full, "/website": website, "/none": {}} {
			p.site.Route(mux, "GET "+path, &web.Public{}, httpx.NotIsolated, 0,
				p.site.ReadingHandler(func() web.ReadingPage { return web.ReadingPage{Title: "A post", Body: "Words.", Meta: m} }))
		}
	})

	for _, tt := range []struct {
		target string
		want   []string
		owner  []string
	}{
		{
			target: "/full",
			want: []string{
				"link canonical   " + origin + "/uma/a-post",
				"link alternate application/atom+xml Uma (Atom) " + origin + "/uma/feed.atom",
				"link alternate application/rss+xml Uma (RSS) " + origin + "/uma/feed.rss",
				"meta description A short summary.",
				"meta og:title A post",
				"meta og:description A short summary.",
				"meta og:url " + origin + "/uma/a-post",
				"meta og:site_name Pisati",
				"meta og:type article",
				"meta article:published_time 2026-11-02T08:00:00Z",
				"meta article:modified_time 2026-11-03T09:15:30Z",
			},
			owner: []string{"Edit this post /posts/x/edit", "Posts /blogs/x"},
		},
		{
			target: "/website",
			want: []string{
				"link canonical   " + origin + "/uma/",
				"meta og:title Uma",
				"meta og:url " + origin + "/uma/",
				"meta og:site_name Pisati",
				"meta og:type website",
			},
		},
		{target: "/none"},
	} {
		w, doc := p.page(tt.target, http.StatusOK)
		wantNoScript(t, w, tt.target)
		if got := metaOf(t, doc); strings.Join(got, "\n") != strings.Join(tt.want, "\n") {
			t.Errorf("%s: the meta is\n%s\nwant\n%s", tt.target, strings.Join(got, "\n"), strings.Join(tt.want, "\n"))
		}
		var owner []string
		for _, list := range byAttr(doc, "ul", "class", "owner-links") {
			for _, a := range all(list, "a") {
				owner = append(owner, text(a)+" "+attrOr(a, "href"))
			}
		}
		if strings.Join(owner, "\n") != strings.Join(tt.owner, "\n") {
			t.Errorf("%s: the owner's links are %q, want %q", tt.target, owner, tt.owner)
		}
	}
}

// siteBar returns the site bar of the page at target, as the visitor
// with cookies sees it, and whether it has one.
func (p *pisati) siteBar(t *testing.T, target string, cookies ...*http.Cookie) (*html.Node, bool) {
	t.Helper()
	_, doc := p.page(target, http.StatusOK, cookies...)
	bars := byAttr(doc, "nav", "aria-label", msg.SiteBarLabel(msg.English))
	if len(bars) > 1 {
		t.Fatalf("%s: %d site bars, want at most one", target, len(bars))
	}
	if len(bars) == 0 {
		return nil, false
	}
	return bars[0], true
}

func TestSiteBarOnlyInChorus(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	signedIn := p.signIn(p.account("uma", account.RoleUser), auth.MethodPasskey, firefoxOnMac)
	p.testRoutes(func(mux *http.ServeMux) {
		p.site.Route(mux, "GET /page", &web.Public{}, httpx.NotIsolated, 0,
			p.site.ReadingHandler(func() web.ReadingPage { return web.ReadingPage{Title: "A page", Body: "Words."} }))
	})
	if _, ok := p.siteBar(t, "/page"); ok {
		t.Error("a site bar with Chorus off")
	}
	p.changeSite(func(s *sitecfg.Settings) {
		s.Name, s.Reader, s.Chorus = siteName(t, "Riverside Notes"), sitecfg.On, sitecfg.On
	})
	links := func(bar *html.Node) string {
		var out []string
		for _, a := range all(bar, "a") {
			out = append(out, attrOr(a, "href")+" "+text(a))
		}
		return strings.Join(out, ", ")
	}
	bar, ok := p.siteBar(t, "/page")
	if !ok {
		t.Fatal("no site bar with Chorus on")
	}
	if got, want := links(bar), "/ Riverside Notes, /login "+msg.LandingSignIn(msg.English); got != want {
		t.Errorf("the site bar links %s, want %s", got, want)
	}
	bar, ok = p.siteBar(t, "/page", signedIn)
	if !ok {
		t.Fatal("no site bar with Chorus on, signed in")
	}
	if got, want := links(bar), "/ Riverside Notes, /account "+msg.SiteBarAccount(msg.English); got != want {
		t.Errorf("signed in, the site bar links %s, want %s", got, want)
	}
}

func TestBothLayoutsShowTheSitesName(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	const name = "Riverside Notes"
	p.changeSite(func(s *sitecfg.Settings) { s.Name = siteName(t, name) })

	en := msg.English
	for _, tt := range []struct {
		target string
		status int
		want   string
	}{
		{target: "/login", status: http.StatusOK, want: msg.PageTitle(en, msg.SignInTitle(en), name)},
		{target: "/no/such/page", status: http.StatusNotFound, want: msg.PageTitle(en, msg.NotFoundTitle(en), name)},
		{target: "/", status: http.StatusOK, want: name},
	} {
		_, doc := p.page(tt.target, tt.status)
		if got := text(one(t, all(doc, "title"), "titles")); got != tt.want {
			t.Errorf("%s: the title is %q, want %q", tt.target, got, tt.want)
		}
	}

	_, doc := p.page("/login", http.StatusOK)
	header := one(t, byAttr(doc, "a", "class", "site-name"), "the site's name in the header")
	if text(header) != name {
		t.Errorf("the layout's header names the site %q, want %q", text(header), name)
	}
	w, doc := p.page("/no/such/page", http.StatusNotFound)
	wantNoScript(t, w, "the 404")
	footer := one(t, all(doc, "footer"), "footers")
	home := one(t, all(footer, "a"), "links in the footer")
	if href, _ := attr(home, "href"); href != "/" || text(home) != msg.PoweredFooter(msg.English, name) {
		t.Errorf("the reading layout's footer links %q, reading %q; want / and %q", href, text(home),
			msg.PoweredFooter(msg.English, name))
	}
	if strings.Contains(w.Body.String(), ">"+msg.SiteName(msg.English)+"<") {
		t.Errorf("the 404 still names the site %s", msg.SiteName(msg.English))
	}
}
