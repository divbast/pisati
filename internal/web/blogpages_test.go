// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/access"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	sitecfg "github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/testtier"
	"github.com/pisati-platform/pisati/internal/web"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// phraseFor returns the password of bw's blog, when it is a password
// blog: each blog's its own.
func phraseFor(bw blogWriter) string {
	return "a long password for " + bw.blog.Name.String()
}

// blogForm is the settings form of a public blog titled title in the
// blog format, as the settings page posts it, before change changes it.
func blogForm(title string, change func(*app.SettingsForm)) app.SettingsForm {
	f := app.SettingsForm{
		Title: title, Visibility: "public", Format: "blog", Lang: "en", Dir: "auto", Zone: "UTC", Accent: "250",
		Width: "medium", Scheme: "system", Feed: "full",
	}
	if change != nil {
		change(&f)
	}
	return f
}

// setBlog saves bw's blog's settings as blogForm gives them, titled
// title.
func (p *pisati) setBlog(bw blogWriter, title string, change func(*app.SettingsForm)) {
	p.t.Helper()
	if err := p.blogs.SaveSettings(p.t.Context(), p.session(bw.cookie), bw.blog.PublicID, blogForm(title, change)); err != nil {
		p.t.Fatalf("SaveSettings: %v", err)
	}
}

// publish publishes, in bw's blog, the post e, its slug slug, in English
// unless e says otherwise.
func (p *pisati) publish(bw blogWriter, slug string, e app.Edit) account.PublicID {
	p.t.Helper()
	e.Slug = slug
	if e.Lang == "" {
		e.Lang = "en"
	}
	return p.newPost(bw, e, app.HowPublish)
}

// unlockCookie unlocks bw's password blog and returns the cookie a
// browser keeps for it.
func (p *pisati) unlockCookie(bw blogWriter) *http.Cookie {
	p.t.Helper()
	res, err := p.unlocks.Try(p.t.Context(), access.Stranger{}, bw.blog.Name, phraseFor(bw))
	if err != nil {
		p.t.Fatalf("Try: %v", err)
	}
	u, ok := res.(*app.Unlocked)
	if !ok {
		p.t.Fatalf("Try = %#v, want *app.Unlocked", res)
	}
	return requestCookie("__Host-pisati-unlock-"+bw.blog.Name.String(), u.Token.Reveal())
}

// h1s returns the text of each h1 of doc.
func h1s(doc *html.Node) []string {
	var out []string
	for _, h := range all(doc, "h1") {
		out = append(out, strings.TrimSpace(text(h)))
	}
	return out
}

// classed returns each element of doc whose class attribute holds class.
func classed(doc *html.Node, class string) []*html.Node {
	var out []*html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if c, ok := attr(n, "class"); ok && slices.Contains(strings.Fields(c), class) {
			out = append(out, n)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)
	return out
}

// insideFrame reports whether n is inside the blog's frame.
func insideFrame(n *html.Node) bool {
	for a := n.Parent; a != nil; a = a.Parent {
		if c, ok := attr(a, "class"); ok && slices.Contains(strings.Fields(c), "blog-frame") {
			return true
		}
	}
	return false
}

// postTitles returns the text of each post title of a list on doc, in
// order.
func postTitles(doc *html.Node) []string {
	var out []string
	for _, h := range all(doc, "h2") {
		if c, _ := attr(h, "class"); strings.Contains(c, "post-title") {
			out = append(out, strings.TrimSpace(text(h)))
		}
	}
	return out
}

// pagedBlog makes uma's public blog, titled Uma's notes, with eleven
// posts, one more than a page holds: p01, dated first, tagged #rain, to
// p11, dated last.
func pagedBlog(p *pisati, r account.Role) {
	p.t.Helper()
	uma := p.writer("uma", r)
	p.setBlog(uma, "Uma's notes", nil)
	for i := 1; i <= 11; i++ {
		e := app.Edit{Title: fmt.Sprintf("Post %d", i), Text: "Words.", Date: formDate(fmt.Sprintf("2026-01-%02dT10:00", i))}
		if i == 1 {
			e.Text = "Words about #rain."
		}
		p.publish(uma, fmt.Sprintf("p%02d", i), e)
	}
}

func TestReadingAddressesReachTheirPages(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()

	for _, tt := range []struct {
		name string
		mode sitecfg.Mode
		base string
	}{
		{"multi", sitecfg.ModeMulti, "/uma"},
		{"single", sitecfg.ModeSingle, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p := newPisati(t, options{mode: tt.mode})
			pagedBlog(p, account.RoleOwner)
			l := msg.English
			for _, c := range []struct {
				target string
				h1     string
				posts  int
			}{
				{tt.base + "/", "Uma's notes", 10},
				{tt.base + "/page/2", "Uma's notes", 1},
				{tt.base + "/p01", "Post 1", 0},
				{tt.base + "/tag/rain", msg.TagHeading(l, "rain"), 1},
				{tt.base + "/archive", msg.ArchiveHeading(l), 0},
			} {
				w, doc := p.page(c.target, http.StatusOK)
				if got := h1s(doc); !slices.Equal(got, []string{c.h1}) {
					t.Errorf("%s: the h1s are %q, want only %q", c.target, got, c.h1)
				}
				if got := len(postTitles(doc)); got != c.posts {
					t.Errorf("%s lists %d posts, want %d", c.target, got, c.posts)
				}
				if w.Header().Get("ETag") == "" || w.Header().Get("Last-Modified") == "" {
					t.Errorf("%s: ETag %q, Last-Modified %q; want both", c.target, w.Header().Get("ETag"),
						w.Header().Get("Last-Modified"))
				}
				wantNoScript(t, w, c.target)
			}
			if archive := classed(parse(t, p.do(request{target: tt.base + "/archive"})), "archive-list"); len(archive) != 1 {
				t.Errorf("the archive holds %d lists, want one", len(archive))
			}
		})
	}
}

// wantMovedTo fails the test unless GET target answers status, sent to
// location.
func wantMovedTo(t *testing.T, p *pisati, target string, status int, location string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	w := p.do(request{target: target, cookies: cookies})
	if w.Code != status || w.Header().Get("Location") != location {
		t.Errorf("GET %s = %d to %q, want %d to %q", target, w.Code, w.Header().Get("Location"), status, location)
	}
	return w
}

func TestOneFormRedirects(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	p.setBlog(uma, "Uma", nil)
	p.publish(uma, "hello", app.Edit{Date: post.NoDate{}, Title: "Hello", Text: "About #Rain."})
	for target, location := range map[string]string{
		"/uma":          "/uma/",
		"/uma/hello/":   "/uma/hello",
		"/uma/page/1":   "/uma/",
		"/uma/tag/Rain": "/uma/tag/rain",
	} {
		w := wantMovedTo(t, p, target, http.StatusMovedPermanently, location)
		wantCache(t, w, noStore, target)
	}
	// And in single mode, at the root.
	s := newPisati(t, options{mode: sitecfg.ModeSingle})
	solo := s.writer("solo", account.RoleOwner)
	s.setBlog(solo, "Solo", nil)
	s.publish(solo, "hello", app.Edit{Date: post.NoDate{}, Title: "Hello", Text: "Text."})
	wantMovedTo(t, s, "/hello/", http.StatusMovedPermanently, "/hello")
	wantMovedTo(t, s, "/page/1", http.StatusMovedPermanently, "/")
}

func TestOldSlugRedirectsPermanently(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	p.setBlog(uma, "Uma", nil)
	id := p.publish(uma, "first", app.Edit{Date: post.NoDate{}, Title: "First", Text: "Text."})
	v := p.view(uma, id)
	e := v.Copy.Edit
	e.Slug = "renamed"
	p.save(uma, id, v.Copy.Version, e, app.HowPublish)
	wantMovedTo(t, p, "/uma/first", http.StatusMovedPermanently, "/uma/renamed")
	p.page("/uma/renamed", http.StatusOK)
}

func TestMetricsRecordThePatternNeverThePath(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name   string
		mode   sitecfg.Mode
		target map[string]string
	}{
		{"multi", sitecfg.ModeMulti, map[string]string{
			"/uma/hello": "/{blog}/{slug}", "/uma/": "/{blog}/", "/uma/tag/rain": "/{blog}/tag/{tag}",
			"/uma/archive": "/{blog}/archive", "/uma": "/", "/": "/{$}",
		}},
		{"single", sitecfg.ModeSingle, map[string]string{
			"/hello": "/{slug}", "/": "/{$}", "/tag/rain": "/tag/{tag}", "/archive": "/archive",
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p := newPisati(t, options{mode: tt.mode})
			uma := p.writer("uma", account.RoleOwner)
			p.setBlog(uma, "Uma", nil)
			p.publish(uma, "hello", app.Edit{Date: post.NoDate{}, Title: "Hello", Text: "About #rain."})
			p.h = httpx.Chain(p.h, p.tel.HTTP(time.Now, nil))
			for target := range tt.target {
				p.do(request{target: target})
			}
			r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/metrics", http.NoBody)
			m := httptest.NewRecorder()
			p.tel.Metrics().ServeHTTP(m, r)
			text := m.Body.String()
			for target, route := range tt.target {
				if !strings.Contains(text, `http_route="`+route+`"`) {
					t.Errorf("%s: no series of the route %s in:\n%s", target, route, text)
				}
			}
			for _, leak := range []string{"hello", "uma", "rain"} {
				if strings.Contains(text, leak) {
					t.Errorf("/metrics holds %q, of a request's path", leak)
				}
			}
		})
	}
}

// sameAnswer fails the test unless a and b are the same answer: their
// status, their body and every header.
func sameAnswer(t *testing.T, what string, a, b *httptest.ResponseRecorder) {
	t.Helper()
	if a.Code != b.Code {
		t.Errorf("%s: status %d, and %d for a blog that does not exist", what, a.Code, b.Code)
	}
	if a.Body.String() != b.Body.String() {
		t.Errorf("%s: the body differs from a missing blog's:\n%s\n---\n%s", what, a.Body, b.Body)
	}
	for k := range mergedKeys(a.Header(), b.Header()) {
		if !slices.Equal(a.Header().Values(k), b.Header().Values(k)) {
			t.Errorf("%s: the header %s is %q, and %q for a blog that does not exist", what, k, a.Header().Values(k),
				b.Header().Values(k))
		}
	}
}

// mergedKeys returns the keys of a and of b.
func mergedKeys(a, b http.Header) map[string]bool {
	out := map[string]bool{}
	for k := range a {
		out[k] = true
	}
	for k := range b {
		out[k] = true
	}
	return out
}

// TestPrivateBlogIsTheSame404: a private blog's pages answer a stranger
// exactly as the same addresses on a site with no such blog.
func TestPrivateBlogIsTheSame404(t *testing.T) {
	t.Parallel()

	private := newPisati(t, options{})
	uma := private.writer("uma", account.RoleUser)
	private.setBlog(uma, "Uma", func(f *app.SettingsForm) { f.Visibility = "private" })
	private.publish(uma, "hello", app.Edit{Date: post.NoDate{}, Title: "Hello", Text: "About #rain."})
	missing := newPisati(t, options{})
	for _, target := range []string{"/uma/", "/uma/hello", "/uma/tag/rain", "/uma/archive", "/uma/page/2"} {
		a, b := private.do(request{target: target}), missing.do(request{target: target})
		if a.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", target, a.Code)
		}
		sameAnswer(t, target, a, b)
	}
}

// asNemo returns w as the same answer for the blog nemo would be: the
// blog name in its Location and body, plain and escaped, made nemo, and
// every CSP nonce, which each response draws afresh, dropped.
func asNemo(w *httptest.ResponseRecorder, name string) *httptest.ResponseRecorder {
	swap := strings.NewReplacer("/"+name, "/nemo", "%2F"+name, "%2Fnemo")
	out := httptest.NewRecorder()
	out.Code = w.Code
	for k, vs := range w.Header() {
		for _, v := range vs {
			out.Header().Add(k, cspNonce.ReplaceAllString(swap.Replace(v), "nonce"))
		}
	}
	out.Body.WriteString(cspNonce.ReplaceAllString(swap.Replace(w.Body.String()), "nonce"))
	return out
}

// cspNonce matches a CSP nonce, in a policy or an attribute.
var cspNonce = regexp.MustCompile(`nonce(-|=")[A-Za-z0-9+/=_-]+`)

// TestMembersOnlyAnswersEveryAddressAlike: on a members-only site a
// visitor with no session is sent to sign in from every address of a
// blog, whether it is public, unlisted, private or missing, with the
// same status, headers and body but for the blog's name.
func TestMembersOnlyAnswersEveryAddressAlike(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	p.setBlog(uma, "Uma", nil)
	p.publish(uma, "hello", app.Edit{Date: post.NoDate{}, Title: "Hello", Text: "About #rain."})
	bob := p.writer("bob", account.RoleUser)
	p.setBlog(bob, "Bob", func(f *app.SettingsForm) { f.Visibility = "private" })
	p.publish(bob, "hello", app.Edit{Date: post.NoDate{}, Title: "Hello", Text: "Text."})
	una := p.writer("una", account.RoleUser)
	p.setBlog(una, "Una", func(f *app.SettingsForm) { f.Visibility = "unlisted" })
	p.publish(una, "hello", app.Edit{Date: post.NoDate{}, Title: "Hello", Text: "About #rain."})
	p.changeSite(func(s *sitecfg.Settings) { s.MembersOnly = sitecfg.On })
	for _, target := range []string{
		"/uma/", "/uma/hello", "/uma/tag/rain", "/uma/archive", "/bob/", "/bob/hello", "/nemo/", "/nemo/hello",
		"/nemo/archive", "/uma", "/nemo", "/uma/hello/", "/uma/page/1",
	} {
		w := wantMovedTo(t, p, target, http.StatusSeeOther, "/login?next="+url.QueryEscape(target))
		wantCache(t, w, noStore, target)
	}
	for _, path := range []string{"/", "/hello", "/tag/rain", "/archive", "", "/hello/", "/page/1"} {
		missing := asNemo(p.do(request{target: "/nemo" + path}), "nemo")
		for _, name := range []string{"uma", "bob", "una"} {
			sameAnswer(t, "/"+name+path, asNemo(p.do(request{target: "/" + name + path}), name), missing)
		}
	}
	// A member reads the public blog, and is kept from the private one.
	cleo := p.writer("cleo", account.RoleUser)
	w, _ := p.page("/uma/hello", http.StatusOK, cleo.cookie)
	wantCache(t, w, noStore, "a member's page on a members-only site")
	p.page("/bob/hello", http.StatusNotFound, cleo.cookie)
}

func TestLockedBlogSendsToItsUnlockForm(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	p.setBlog(uma, "Uma", func(f *app.SettingsForm) {
		f.Visibility = "password"
		f.Password = phraseFor(uma)
	})
	p.publish(uma, "hello", app.Edit{Date: post.NoDate{}, Title: "Hello", Text: "About #rain."})
	for _, target := range []string{"/uma/", "/uma/hello", "/uma/tag/rain", "/uma/archive", "/uma/hello?x=1", "/uma/nothing"} {
		w := wantMovedTo(t, p, target, http.StatusSeeOther, "/uma/unlock?next="+url.QueryEscape(target))
		wantCache(t, w, noStore, target)
	}
	// Unlocked, the reader reads it, kept by no cache; its owner needs no
	// password.
	w, _ := p.page("/uma/hello", http.StatusOK, p.unlockCookie(uma))
	wantCache(t, w, noStore, "an unlocked page")
	p.page("/uma/hello", http.StatusOK, uma.cookie)
}

func TestHomeDrawsEachFormat(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	for _, tt := range []struct {
		name, format string
		titles       []string
		dated        bool
	}{
		{"blogger", "blog", []string{"Three", "Two", "One"}, true},
		{"novelist", "novel", []string{"One", "Two", "Three"}, false},
		{"noter", "notebook", []string{"Three", "Two", "One"}, false},
	} {
		bw := p.writer(tt.name, account.RoleUser)
		p.setBlog(bw, tt.name, func(f *app.SettingsForm) { f.Format = tt.format })
		for i, title := range []string{"One", "Two", "Three"} {
			p.publish(bw, strings.ToLower(title), app.Edit{Title: title, Text: "Text.", Date: formDate(fmt.Sprintf("2026-01-0%dT10:00", i+1))})
		}
		_, doc := p.page("/"+tt.name+"/", http.StatusOK)
		if got := postTitles(doc); !slices.Equal(got, tt.titles) {
			t.Errorf("%s: the home lists %q, want %q", tt.format, got, tt.titles)
		}
		if got := len(all(doc, "time")); (got == 3) != tt.dated || (got != 0 && got != 3) {
			t.Errorf("%s: the home shows %d dates, want them: %t", tt.format, got, tt.dated)
		}
		if one(t, classed(doc, "post-list"), "the list").Data != "ol" {
			t.Errorf("%s: the list is not an ordered list", tt.format)
		}
	}
	empty := p.writer("empty", account.RoleUser)
	p.setBlog(empty, "Empty", nil)
	_, doc := p.page("/empty/", http.StatusOK)
	if !strings.Contains(text(doc), msg.NoPostsYet(msg.English)) {
		t.Errorf("an empty blog's home does not say %q", msg.NoPostsYet(msg.English))
	}
}

func TestExcerptHasANamedReadMoreLink(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	p.setBlog(uma, "Uma", nil)
	p.publish(uma, "rain", app.Edit{Date: post.NoDate{}, Title: "Rain", Text: "The start.\n\n<!--more-->\n\nThe hidden rest."})
	p.publish(uma, "sun", app.Edit{Date: post.NoDate{}, Title: "Sun", Text: "All of it."})
	_, doc := p.page("/uma/", http.StatusOK)
	excerpt := one(t, classed(doc, "post-excerpt"), "the excerpt")
	if got := text(excerpt); !strings.Contains(got, "The start.") || strings.Contains(got, "hidden rest") {
		t.Errorf("the excerpt reads %q", got)
	}
	if strings.Contains(text(doc), "hidden rest") {
		t.Error("the home shows the text after the mark")
	}
	link := one(t, classed(doc, "read-more"), "the read-more link")
	if href, _ := attr(link, "href"); href != "/uma/rain" {
		t.Errorf("the read-more link goes to %q", href)
	}
	if name, _ := attr(link, "aria-label"); name != msg.ReadMoreOf(msg.English, "Rain") {
		t.Errorf("the read-more link is named %q", name)
	}
	if got := strings.TrimSpace(text(link)); got != msg.ReadMore(msg.English) {
		t.Errorf("the read-more link reads %q", got)
	}
}

func TestPagingLinksAreNamed(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()

	p := newPisati(t, options{})
	pagedBlog(p, account.RoleUser)
	l := msg.English
	for _, c := range []struct {
		target, newer, older string
	}{
		{"/uma/", "", "/uma/page/2"},
		{"/uma/page/2", "/uma/", ""},
	} {
		_, doc := p.page(c.target, http.StatusOK)
		nav := one(t, classed(doc, "paging"), "the paging")
		if label, _ := attr(nav, "aria-label"); nav.Data != "nav" || label != msg.PagingLabel(l) {
			t.Errorf("%s: the paging is <%s aria-label=%q>", c.target, nav.Data, label)
		}
		for class, want := range map[string]struct{ href, name string }{
			"paging-newer": {c.newer, msg.NewerPosts(l)},
			"paging-older": {c.older, msg.OlderPosts(l)},
		} {
			links := classed(doc, class)
			if want.href == "" {
				if len(links) != 0 {
					t.Errorf("%s has a %s link", c.target, class)
				}
				continue
			}
			link := one(t, links, class)
			if href, _ := attr(link, "href"); href != want.href || strings.TrimSpace(text(link)) != want.name {
				t.Errorf("%s: the %s link is %q to %q", c.target, class, text(link), href)
			}
		}
	}
	p.page("/uma/page/3", http.StatusNotFound)
}

func TestNovelPostHasNeighbours(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	p.setBlog(uma, "Uma", func(f *app.SettingsForm) { f.Format = "novel" })
	for i, title := range []string{"One", "Two", "Three"} {
		p.publish(uma, strings.ToLower(title), app.Edit{Title: title, Text: "Text.", Date: formDate(fmt.Sprintf("2026-01-0%dT10:00", i+1))})
	}
	l := msg.English
	_, doc := p.page("/uma/two", http.StatusOK)
	nav := one(t, classed(doc, "post-nav"), "the post's neighbours")
	if label, _ := attr(nav, "aria-label"); nav.Data != "nav" || label != msg.PostNavLabel(l) {
		t.Errorf("the neighbours are <%s aria-label=%q>", nav.Data, label)
	}
	for class, want := range map[string]string{"post-nav-previous": "/uma/one", "post-nav-next": "/uma/three"} {
		if href, _ := attr(one(t, classed(doc, class), class), "href"); href != want {
			t.Errorf("the %s link goes to %q, want %q", class, href, want)
		}
	}
	_, doc = p.page("/uma/one", http.StatusOK)
	if len(classed(doc, "post-nav-previous")) != 0 || len(classed(doc, "post-nav-next")) != 1 {
		t.Error("the first post of a novel links other than to the next alone")
	}
	// A neighbour with no title of any kind is named Untitled.
	p.publish(uma, "four", app.Edit{Text: "![](https://example.com/a.png)", Date: formDate("2026-01-04T10:00")})
	_, doc = p.page("/uma/three", http.StatusOK)
	for class, want := range map[string]string{
		"post-nav-previous": msg.PreviousInNovel(l) + " Two", "post-nav-next": msg.NextInNovel(l) + " " + msg.Untitled(l),
	} {
		if got := strings.Join(strings.Fields(text(one(t, classed(doc, class), class))), " "); got != want {
			t.Errorf("the %s link reads %q, want %q", class, got, want)
		}
	}

	bob := p.writer("bob", account.RoleUser)
	p.setBlog(bob, "Bob", nil)
	p.publish(bob, "one", app.Edit{Title: "One", Text: "Text.", Date: formDate("2026-01-01T10:00")})
	p.publish(bob, "two", app.Edit{Title: "Two", Text: "Text.", Date: formDate("2026-01-02T10:00")})
	_, doc = p.page("/bob/two", http.StatusOK)
	if len(classed(doc, "post-nav")) != 0 {
		t.Error("a post of a blog that is not a novel links its neighbours")
	}
}

func TestSignatureOnPostPagesNotInLists(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	p.setBlog(uma, "Uma", func(f *app.SettingsForm) { f.Signature = "Signed by Uma." })
	p.publish(uma, "hello", app.Edit{Date: post.NoDate{}, Title: "Hello", Text: "About #rain."})
	_, doc := p.page("/uma/hello", http.StatusOK)
	if got := text(one(t, classed(doc, "post-signature"), "the signature")); !strings.Contains(got, "Signed by Uma.") {
		t.Errorf("the signature reads %q", got)
	}
	for _, target := range []string{"/uma/", "/uma/tag/rain"} {
		_, doc := p.page(target, http.StatusOK)
		if len(classed(doc, "post-signature")) != 0 {
			t.Errorf("%s shows the signature", target)
		}
	}
}

func TestEachPostCarriesItsOwnLangAndDir(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	p.setBlog(uma, "Uma", nil)
	p.publish(uma, "hallo", app.Edit{Title: "Hallo", Text: "Wörter.", Lang: "de", Date: formDate("2026-01-01T10:00")})
	p.publish(uma, "salam", app.Edit{Title: "سلام", Text: "واژه.", Lang: "fa", Dir: render.DirRTL, Date: formDate("2026-01-02T10:00")})
	_, doc := p.page("/uma/", http.StatusOK)
	articles := all(doc, "article")
	if len(articles) != 2 {
		t.Fatalf("the home holds %d articles, want 2", len(articles))
	}
	for i, want := range []struct{ lang, dir string }{{"fa", "rtl"}, {"de", "auto"}} {
		lang, _ := attr(articles[i], "lang")
		dir, _ := attr(articles[i], "dir")
		if lang != want.lang || dir != want.dir {
			t.Errorf("article %d: lang %q dir %q, want %q %q", i, lang, dir, want.lang, want.dir)
		}
	}
}

func TestDatesInTheBlogsZone(t *testing.T) {
	t.Parallel()

	sydney, err := time.LoadLocation("Australia/Sydney")
	if err != nil {
		t.Fatal(err)
	}
	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	p.setBlog(uma, "Uma", func(f *app.SettingsForm) { f.Zone = "Australia/Sydney" })
	p.publish(uma, "hello", app.Edit{Title: "Hello", Text: "Text.", Date: formDate("2026-11-26T14:05")})
	at := time.Date(2026, time.November, 26, 14, 5, 0, 0, sydney)
	for _, target := range []string{"/uma/", "/uma/hello", "/uma/archive"} {
		_, doc := p.page(target, http.StatusOK)
		tm := one(t, all(doc, "time"), "the date")
		if got := strings.TrimSpace(text(tm)); got != msg.DateTimeIn(msg.English, at) {
			t.Errorf("%s: the date reads %q, want %q", target, got, msg.DateTimeIn(msg.English, at))
		}
		if dt, _ := attr(tm, "datetime"); dt != at.Format(time.RFC3339) {
			t.Errorf("%s: datetime %q, want %q", target, dt, at.Format(time.RFC3339))
		}
	}
}

func TestPageOfManyPostsWidensForAllOfThem(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	tess := p.writer("tess", account.RoleTrusted)
	styled := `<span style="color: red">Red</span> notes.`
	p.setBlog(tess, "Tess", func(f *app.SettingsForm) { f.Maths, f.Description = render.MathsOn, styled })
	p.publish(tess, "film", app.Edit{Date: post.NoDate{}, Title: "Film", Text: `<iframe src="https://player.vimeo.com/video/1" title="A film"></iframe>`})
	p.publish(tess, "red", app.Edit{Date: post.NoDate{}, Title: "Red", Text: `<p style="color: red">Red.</p>`})
	p.publish(tess, "sums", app.Edit{Date: post.NoDate{}, Title: "Sums", Text: "Inline $x^2$ maths."})
	w, doc := p.page("/tess/", http.StatusOK)
	if got, want := w.Header().Get("Content-Security-Policy"),
		previewCSP("", "", "; frame-src https:", "; style-src-attr 'unsafe-inline'"); got != want {
		t.Errorf("Content-Security-Policy =\n%s\nwant\n%s", got, want)
	}
	if got := w.Header().Values("Permissions-Policy"); len(got) != 1 || got[0] != delegatedTo("https://player.vimeo.com") {
		t.Errorf("Permissions-Policy = %q", got)
	}
	maths := false
	for _, l := range all(doc, "link") {
		if href, _ := attr(l, "href"); strings.HasPrefix(href, "/static/maths/") {
			maths = true
		}
	}
	if !maths {
		t.Error("the page links no maths stylesheet")
	}
	wantNoScript(t, w, "the home")

	// A page that shows no post still shows the blog's description, drawn
	// for its writer's trust now: styled for a trusted writer, and with
	// its style dropped for any other.
	empty := p.writer("ella", account.RoleTrusted)
	p.setBlog(empty, "Ella", func(f *app.SettingsForm) { f.Description = styled })
	plain := p.writer("uma", account.RoleUser)
	p.setBlog(plain, "Uma", func(f *app.SettingsForm) { f.Description = styled })
	for target, want := range map[string]string{
		"/tess/archive": previewCSP("", "", "", "; style-src-attr 'unsafe-inline'"),
		"/ella/":        previewCSP("", "", "", "; style-src-attr 'unsafe-inline'"),
		"/ella/archive": previewCSP("", "", "", "; style-src-attr 'unsafe-inline'"),
		"/uma/":         previewCSP("", "", "", ""),
	} {
		w, _ := p.page(target, http.StatusOK)
		if got := w.Header().Get("Content-Security-Policy"); got != want {
			t.Errorf("%s: Content-Security-Policy =\n%s\nwant\n%s", target, got, want)
		}
	}
}

// metaContent returns the content of doc's meta element whose property
// is property, and whether it has one.
func metaContent(doc *html.Node, property string) (string, bool) {
	for _, m := range all(doc, "meta") {
		if p, _ := attr(m, "property"); p == property {
			return attr(m, "content")
		}
	}
	return "", false
}

func TestPublicPageMeta(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	p.setBlog(uma, "Uma's notes", func(f *app.SettingsForm) {
		f.Description = "Notes on *rain* and [storms](https://storms.example/) #weather"
		f.Verification = "https://mastodon.example/@uma"
	})
	p.publish(uma, "hello", app.Edit{Date: post.NoDate{}, Title: "Hello", Text: "A summary of rain."})
	l := msg.English
	for _, c := range []struct {
		target, kind, title string
	}{
		{"/uma/hello", "article", "Hello"},
		{"/uma/", "website", "Uma's notes"},
		{"/uma/archive", "website", "Uma's notes"},
	} {
		_, doc := p.page(c.target, http.StatusOK)
		if href, _ := attr(one(t, byAttr(doc, "link", "rel", "canonical"), "the canonical link"), "href"); href != origin+c.target {
			t.Errorf("%s: canonical %q", c.target, href)
		}
		feeds := slices.DeleteFunc(byAttr(doc, "link", "rel", "alternate"), func(n *html.Node) bool {
			mime, _ := attr(n, "type")
			return mime == "application/json+oembed"
		})
		want := [][3]string{
			{msg.FeedLinkAtom(l, "Uma's notes"), origin + "/uma/feed/atom", "application/atom+xml"},
			{msg.FeedLinkRSS(l, "Uma's notes"), origin + "/uma/feed/rss", "application/rss+xml"},
		}
		if len(feeds) != len(want) {
			t.Fatalf("%s: %d feed links, want 2", c.target, len(feeds))
		}
		for i, f := range feeds {
			title, _ := attr(f, "title")
			href, _ := attr(f, "href")
			typ, _ := attr(f, "type")
			if [3]string{title, href, typ} != want[i] {
				t.Errorf("%s: feed link %d is %q, want %q", c.target, i, [3]string{title, href, typ}, want[i])
			}
		}
		for property, want := range map[string]string{
			"og:type": c.kind, "og:title": c.title, "og:url": origin + c.target, "og:site_name": "Pisati",
		} {
			if got, _ := metaContent(doc, property); got != want {
				t.Errorf("%s: %s is %q, want %q", c.target, property, got, want)
			}
		}
		if _, ok := metaContent(doc, "og:image"); ok {
			t.Errorf("%s has an image in its card", c.target)
		}
		if href, _ := attr(one(t, byAttr(doc, "link", "rel", "me"), "the rel=me link"), "href"); href != "https://mastodon.example/@uma" {
			t.Errorf("%s: rel=me %q", c.target, href)
		}
		if c.kind == "article" {
			if got, ok := metaContent(doc, "article:published_time"); !ok || got == "" {
				t.Errorf("%s has no published time", c.target)
			}
			if got, _ := metaContent(doc, "og:description"); got != "A summary of rain." {
				t.Errorf("%s: og:description %q", c.target, got)
			}
		} else {
			checkBlogDescription(t, doc, c.target)
		}
	}
}

// checkBlogDescription fails t unless the card and the meta description
// of the blog's page doc at target hold its description's plain text: a
// blog's description is Markdown.
func checkBlogDescription(t *testing.T, doc *html.Node, target string) {
	t.Helper()
	const plain = "Notes on rain and storms #weather"
	if got, _ := metaContent(doc, "og:description"); got != plain {
		t.Errorf("%s: og:description %q, want %q", target, got, plain)
	}
	var named string
	for _, m := range byAttr(doc, "meta", "name", "description") {
		named, _ = attr(m, "content")
	}
	if named != plain {
		t.Errorf("%s: the meta description %q, want %q", target, named, plain)
	}
}

func TestUnlistedPageIsCacheableAndHidden(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	p.setBlog(uma, "Uma", func(f *app.SettingsForm) { f.Visibility = "unlisted" })
	p.publish(uma, "hello", app.Edit{Date: post.NoDate{}, Title: "Hello", Text: "Text."})
	bob := p.writer("bob", account.RoleUser)
	p.setBlog(bob, "Bob", nil)
	p.publish(bob, "hello", app.Edit{Date: post.NoDate{}, Title: "Hello", Text: "Text."})
	for _, target := range []string{"/uma/", "/uma/hello"} {
		w, _ := p.page(target, http.StatusOK)
		wantCache(t, w, publicPage, target)
		if got := w.Header().Get("X-Robots-Tag"); got != robotsHidden {
			t.Errorf("%s: X-Robots-Tag %q, want %q", target, got, robotsHidden)
		}
		wantNoScript(t, w, target)
	}
	w, _ := p.page("/bob/hello", http.StatusOK)
	wantCache(t, w, publicPage, "a public blog's post")
	if got := w.Header().Get("X-Robots-Tag"); got != "" {
		t.Errorf("a public blog's post: X-Robots-Tag %q", got)
	}
}

// TestHiddenAskedNotToIndex: a public blog an admin hid still answers at
// its own address, to any cache, with the meta of a public page, as an
// unlisted blog does; and asks search engines not to index it.
func TestHiddenAskedNotToIndex(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	p.setBlog(uma, "Uma", nil)
	p.publish(uma, "hello", app.Edit{Date: post.NoDate{}, Title: "Hello", Text: "Text."})
	p.exec(`UPDATE blogs SET standing = 'hidden' WHERE user_id = ?`, uma.acct.ID)
	for _, target := range []string{"/uma/", "/uma/hello"} {
		w, doc := p.page(target, http.StatusOK)
		wantCache(t, w, publicPage, target)
		if got := w.Header().Get("X-Robots-Tag"); got != robotsHidden {
			t.Errorf("%s: X-Robots-Tag %q, want %q", target, got, robotsHidden)
		}
		if len(byAttr(doc, "link", "rel", "canonical")) != 1 {
			t.Errorf("%s has no canonical address", target)
		}
	}
}

// wantNoMeta fails the test unless doc carries none of a public page's
// meta: no canonical address, no feed, no card and no rel=me.
func wantNoMeta(t *testing.T, doc *html.Node, what string) {
	t.Helper()
	for _, rel := range []string{"canonical", "alternate", "me"} {
		if len(byAttr(doc, "link", "rel", rel)) != 0 {
			t.Errorf("%s has a link rel=%s", what, rel)
		}
	}
	for _, m := range all(doc, "meta") {
		if p, _ := attr(m, "property"); p != "" && p != "csp-nonce" {
			t.Errorf("%s has the meta %s", what, p)
		}
		if n, _ := attr(m, "name"); n == "description" {
			t.Errorf("%s has a description", what)
		}
	}
}

func TestPasswordAndPrivatePagesCarryNoMeta(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	p.setBlog(uma, "Uma", func(f *app.SettingsForm) {
		f.Visibility = "password"
		f.Password = phraseFor(uma)
		f.Description, f.Verification = "Hidden.", "https://mastodon.example/@uma"
	})
	p.publish(uma, "hello", app.Edit{Date: post.NoDate{}, Title: "Hello", Text: "Text."})
	bob := p.writer("bob", account.RoleUser)
	p.setBlog(bob, "Bob", func(f *app.SettingsForm) {
		f.Visibility, f.Description, f.Verification = "private", "Hidden.", "https://mastodon.example/@bob"
	})
	p.publish(bob, "hello", app.Edit{Date: post.NoDate{}, Title: "Hello", Text: "Text."})
	unlocked := p.unlockCookie(uma)
	for _, c := range []struct {
		target string
		cookie *http.Cookie
	}{
		{"/uma/", unlocked}, {"/uma/hello", unlocked}, {"/bob/", bob.cookie}, {"/bob/hello", bob.cookie},
	} {
		w, doc := p.page(c.target, http.StatusOK, c.cookie)
		wantNoMeta(t, doc, c.target)
		wantCache(t, w, noStore, c.target)
		if got := w.Header().Get("X-Robots-Tag"); got != robotsHidden {
			t.Errorf("%s: X-Robots-Tag %q", c.target, got)
		}
	}
}

func TestSignedInAnswersAreNeverCached(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	p.setBlog(uma, "Uma", nil)
	p.publish(uma, "hello", app.Edit{Date: post.NoDate{}, Title: "Hello", Text: "About #rain."})
	cleo := p.writer("cleo", account.RoleUser)
	for _, c := range []struct {
		target string
		status int
	}{
		{"/uma/", http.StatusOK},
		{"/uma/hello", http.StatusOK},
		{"/uma/tag/rain", http.StatusOK},
		{"/uma/archive", http.StatusOK},
		{"/uma/nothing", http.StatusNotFound},
		{"/nemo/", http.StatusNotFound},
	} {
		for _, cookie := range []*http.Cookie{cleo.cookie, uma.cookie} {
			w, _ := p.page(c.target, c.status, cookie)
			wantCache(t, w, noStore, c.target)
			if got := w.Header().Get("X-Robots-Tag"); got != robotsHidden {
				t.Errorf("%s signed in: X-Robots-Tag %q", c.target, got)
			}
		}
	}
}

// ownerLinks returns each owner's link of doc, as its text and its
// address, failing the test when one is inside the blog's frame.
func ownerLinks(t *testing.T, doc *html.Node) [][2]string {
	t.Helper()
	var out [][2]string
	for _, list := range classed(doc, "owner-links") {
		if insideFrame(list) {
			t.Error("the owner's links are inside the blog's frame")
		}
		for _, a := range all(list, "a") {
			href, _ := attr(a, "href")
			out = append(out, [2]string{strings.TrimSpace(text(a)), href})
		}
	}
	return out
}

func TestOwnerSeesEditLinksOutsideTheFrame(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	p.setBlog(uma, "Uma", nil)
	id := p.publish(uma, "hello", app.Edit{Date: post.NoDate{}, Title: "Hello", Text: "About #rain."})
	l := msg.English
	posts := [2]string{msg.OpenPostsList(l), "/blogs/" + uma.blog.PublicID.String()}
	edit := [2]string{msg.EditThisPost(l), "/posts/" + id.String() + "/edit"}
	for target, want := range map[string][][2]string{
		"/uma/hello":    {edit, posts},
		"/uma/":         {posts},
		"/uma/tag/rain": {posts},
		"/uma/archive":  {posts},
	} {
		_, doc := p.page(target, http.StatusOK, uma.cookie)
		if got := ownerLinks(t, doc); !slices.Equal(got, want) {
			t.Errorf("%s: the owner's links are %q, want %q", target, got, want)
		}
	}
}

func TestStrangerSeesNoEditLinks(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	p.setBlog(uma, "Uma", nil)
	p.publish(uma, "hello", app.Edit{Date: post.NoDate{}, Title: "Hello", Text: "Text."})
	cleo := p.writer("cleo", account.RoleUser)
	for _, cookies := range [][]*http.Cookie{nil, {cleo.cookie}} {
		for _, target := range []string{"/uma/", "/uma/hello"} {
			_, doc := p.page(target, http.StatusOK, cookies...)
			if got := ownerLinks(t, doc); len(got) != 0 {
				t.Errorf("%s with %d cookies: owner's links %q", target, len(cookies), got)
			}
			if strings.Contains(text(doc), msg.EditThisPost(msg.English)) {
				t.Errorf("%s offers to edit the post", target)
			}
		}
	}
}

func TestBusyPageIs503WithRetryAfter(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	p.testRoutes(func(mux *http.ServeMux) {
		p.site.Route(mux, "GET /busy", &web.Public{}, httpx.NotIsolated, 0, p.site.AnswerReading(app.ErrRenderBusy))
		p.site.Route(mux, "GET /busy-wrapped", &web.Public{}, httpx.NotIsolated, 0,
			p.site.AnswerReading(fmt.Errorf("drawing: %w", app.ErrRenderBusy)))
	})
	l := msg.English
	for _, target := range []string{"/busy", "/busy-wrapped"} {
		w, doc := p.page(target, http.StatusServiceUnavailable)
		if got := w.Header().Get("Retry-After"); got != "5" {
			t.Errorf("%s: Retry-After %q, want 5", target, got)
		}
		wantCache(t, w, noStore, target)
		wantNoScript(t, w, target)
		if got := h1s(doc); !slices.Equal(got, []string{msg.BusyTitle(l)}) {
			t.Errorf("%s: the heading is %q", target, got)
		}
		if !strings.Contains(text(doc), msg.BusyBody(l)) {
			t.Errorf("%s does not say %q", target, msg.BusyBody(l))
		}
	}
	// Every other outcome a reading page may meet.
	p.testRoutes(func(mux *http.ServeMux) {
		for path, err := range map[string]error{
			"/missing": &app.NotFoundError{},
			"/sign-in": app.ErrSignInNeeded,
			"/failed":  errors.New("the database is gone"),
		} {
			p.site.Route(mux, "GET "+path, &web.Public{}, httpx.NotIsolated, 0, p.site.AnswerReading(err))
		}
	})
	p.page("/missing", http.StatusNotFound)
	wantMovedTo(t, p, "/sign-in", http.StatusSeeOther, "/login?next=%2Fsign-in")
	p.page("/failed", http.StatusInternalServerError)
}

func TestSingleModeBeforeSetupShowsSetup(t *testing.T) {
	t.Parallel()

	single := newPisati(t, options{mode: sitecfg.ModeSingle, notSetUp: true})
	multi := newPisati(t, options{notSetUp: true})
	a, b := single.do(request{target: "/"}), multi.do(request{target: "/"})
	if a.Code != http.StatusServiceUnavailable {
		t.Fatalf("GET / before setup = %d, want 503", a.Code)
	}
	if got, want := h1s(parse(t, a)), h1s(parse(t, b)); !slices.Equal(got, want) || len(got) != 1 ||
		got[0] != msg.NotSetUpTitle(msg.English) {
		t.Errorf("GET / before setup has the headings %q, want %q", got, want)
	}
	// Every other reading address finds nothing, as no blog exists yet.
	single.page("/hello", http.StatusNotFound)
}

func TestSingleModeServesTheBlogAtRoot(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{mode: sitecfg.ModeSingle})
	// Before the owner makes the blog, the root is the site's home.
	_, doc := p.page("/", http.StatusOK)
	if len(classed(doc, "blog-frame")) != 0 {
		t.Error("the root shows a blog before there is one")
	}
	uma := p.writer("uma", account.RoleOwner)
	p.setBlog(uma, "Uma", nil)
	p.publish(uma, "about", app.Edit{Date: post.NoDate{}, Title: "About", Text: "Me.", Kind: post.KindPage, Menu: "1"})
	p.publish(uma, "hello", app.Edit{Date: post.NoDate{}, Title: "Hello", Text: "About #rain."})
	for _, target := range []string{"/", "/hello", "/tag/rain", "/archive", "/about"} {
		_, doc := p.page(target, http.StatusOK)
		var hrefs []string
		for _, a := range all(one(t, classed(doc, "blog-header"), "the blog's header"), "a") {
			href, _ := attr(a, "href")
			hrefs = append(hrefs, href)
		}
		if want := []string{"/", "/about", "/archive"}; !slices.Equal(hrefs, want) {
			t.Errorf("%s: the header links to %q, want %q", target, hrefs, want)
		}
		if action, _ := attr(one(t, classed(doc, "search-form"), "the search form"), "action"); action != "/search" {
			t.Errorf("%s: the search form goes to %q", target, action)
		}
	}
	_, doc = p.page("/hello", http.StatusOK)
	for _, tag := range classed(doc, "hashtag") {
		if href, _ := attr(tag, "href"); href != "/tag/rain" {
			t.Errorf("the post's tag links to %q", href)
		}
	}
	p.page("/uma/hello", http.StatusNotFound)
}

func TestShareLinkOpensOnAMembersOnlySite(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	id := p.newPost(uma, edit("A draft to share."), app.HowSave)
	link := p.share(uma, id)
	p.changeSite(func(s *sitecfg.Settings) { s.MembersOnly = sitecfg.On })
	w, _ := p.page(link, http.StatusOK)
	wantBlogPage(t, w, "a share link on a members-only site")
	if got := w.Header().Get("Referrer-Policy"); got != "no-referrer" {
		t.Errorf("Referrer-Policy %q, want no-referrer", got)
	}
	wantNoScript(t, w, "a share link")
}

func TestBlogCSSReachesOnlyTheBlogArea(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	p.setBlog(uma, "Uma", nil)
	if err := p.blogs.SaveCSS(t.Context(), p.session(uma.cookie), uma.blog.PublicID, `.blog-title { color: red }`); err != nil {
		t.Fatalf("SaveCSS: %v", err)
	}
	p.publish(uma, "hello", app.Edit{Date: post.NoDate{}, Title: "Hello", Text: "About #rain."})
	p.changeSite(func(s *sitecfg.Settings) { s.Reader, s.Chorus = sitecfg.On, sitecfg.On })
	for _, target := range []string{"/uma/", "/uma/hello", "/uma/tag/rain", "/uma/archive"} {
		_, doc := p.page(target, http.StatusOK, uma.cookie)
		if _, ok := cssLink(doc); !ok {
			t.Errorf("%s links no blog stylesheet", target)
		}
		for _, class := range []string{"site-bar", "site-footer", "owner-links", "reading-header"} {
			if insideFrame(one(t, classed(doc, class), class)) {
				t.Errorf("%s: the %s is inside the blog's frame", target, class)
			}
		}
		for _, class := range []string{"blog-area", "blog-header", "search-form"} {
			if !insideFrame(one(t, classed(doc, class), class)) {
				t.Errorf("%s: the %s is outside the blog's frame", target, class)
			}
		}
	}
}

// TestEveryRootRouteIsReserved: the first segment of each of the site's
// own routes is one no slug may take, so that in single mode, where a
// blog's posts sit at the root beside them, no post can be one. A
// segment no slug is ever spelled as, such as .well-known, which no slug
// starts with a dot of, needs no reserving.
func TestEveryRootRouteIsReserved(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	patterns := p.site.Patterns()
	if len(patterns) < 50 {
		t.Fatalf("the site registers %d routes, want them all", len(patterns))
	}
	for _, pattern := range patterns {
		path := pattern[strings.IndexByte(pattern, '/')+1:]
		first, _, _ := strings.Cut(path, "/")
		if first == "" || strings.HasPrefix(first, "{") {
			continue
		}
		slug, err := post.ParseSlug(first)
		switch {
		case err == nil && slug.String() == first:
			t.Errorf("the route %s starts with %q, which a post's slug may take", pattern, first)
		case errors.Is(err, post.ErrSlugReserved) && !slices.Contains(post.RootRoutes(), first):
			t.Errorf("the route %s starts with %q, a blog's own route, not one of the root's", pattern, first)
		}
	}
}

// TestRootLastModifiedFollowsTheSettings: the site's front page is as
// new as the site's settings, and never older than when Pisati started.
func TestRootLastModifiedFollowsTheSettings(t *testing.T) {
	t.Parallel()

	start := time.Date(2030, time.January, 1, 9, 0, 0, 0, time.UTC)
	clock := newTestClock(start)
	p := newPisati(t, options{clock: clock.now})
	w, _ := p.page("/", http.StatusOK)
	if got := w.Header().Get("Last-Modified"); got != start.Format(http.TimeFormat) {
		t.Errorf("Last-Modified %q, want when Pisati started, %q", got, start.Format(http.TimeFormat))
	}
	later := start.Add(time.Hour)
	clock.set(later)
	p.changeSite(func(s *sitecfg.Settings) { s.Name = siteName(t, "Riverside") })
	w, _ = p.page("/", http.StatusOK)
	if got := w.Header().Get("Last-Modified"); got != later.Format(http.TimeFormat) {
		t.Errorf("Last-Modified %q, want when the settings changed, %q", got, later.Format(http.TimeFormat))
	}
}

// TestBlogPageLastModifiedIsItsNewestChange: a blog's page is as new as
// the newest change of what it shows, and answers a request that holds it
// already with 304.
func TestBlogPageLastModifiedIsItsNewestChange(t *testing.T) {
	t.Parallel()

	start := time.Date(2030, time.January, 1, 9, 0, 0, 0, time.UTC)
	clock := newTestClock(start)
	p := newPisati(t, options{clock: clock.now})
	uma := p.writer("uma", account.RoleUser)
	p.setBlog(uma, "Uma", nil)
	published := start.Add(time.Minute)
	clock.set(published)
	p.publish(uma, "hello", app.Edit{Date: post.NoDate{}, Title: "Hello", Text: "Text."})
	w, _ := p.page("/uma/hello", http.StatusOK)
	if got := w.Header().Get("Last-Modified"); got != published.Format(http.TimeFormat) {
		t.Errorf("Last-Modified %q, want when the post was published, %q", got, published.Format(http.TimeFormat))
	}
	again := p.do(request{target: "/uma/hello", header: map[string]string{"If-None-Match": w.Header().Get("ETag")}})
	if again.Code != http.StatusNotModified {
		t.Errorf("a request holding the page = %d, want 304", again.Code)
	}
	wantCache(t, again, publicPage, "the 304")
}

// TestReadingSurfacesAnswerAs404UntilServed: the reader, its feed and
// its search answer as missing while the reader is off.
func TestReadingSurfacesAnswerAs404UntilServed(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	p.setBlog(uma, "Uma", nil)
	for _, target := range []string{
		"/read", "/read/feed/rss", "/read/search",
	} {
		wantNotFoundPage(t, p, target)
	}
}

// TestPostPageDropsPlaceholder: a post that asks for the subscribe form
// shows neither the placeholder nor the form on its own page, in a list,
// in the preview or in its feeds, while its blog offers none.
func TestPostPageDropsPlaceholder(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	p.setBlog(uma, "Uma's notes", nil)
	id := p.publish(uma, "hello", app.Edit{Date: post.NoDate{}, Title: "Hello", Text: "Before.\n\n<!--emailsub-->\n\nAfter.\n\n<!--more-->\n\nEnd."})
	for _, target := range []string{"/uma/hello", "/uma/", "/uma/feed/atom", "/uma/feed/rss", previewPath(id)} {
		w := p.do(request{target: target, cookies: []*http.Cookie{uma.cookie}})
		if w.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", target, w.Code)
			continue
		}
		body := w.Body.String()
		// The placeholder is an element of its own, and the form a
		// section that posts to the subscribe route; a feed is no HTML
		// page, so each is looked for as text there.
		for _, s := range []string{`data-pisati="subscribe"`, "emailsub", `class="subscribe"`, "/_/subscribe/"} {
			if strings.Contains(body, s) {
				t.Errorf("GET %s holds %q", target, s)
			}
		}
		if strings.HasPrefix(w.Header().Get("Content-Type"), "text/html") {
			doc := parse(t, w)
			if n := len(byAttr(doc, "div", "data-pisati", "subscribe")) + len(subscribeForms(doc)); n != 0 {
				t.Errorf("GET %s holds %d placeholders and forms", target, n)
			}
		}
		if !strings.Contains(body, "Before.") {
			t.Errorf("GET %s lost the post's text", target)
		}
	}
}

func TestBlogPagesCarryAppLinks(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	discoveryPages(t, func(w *httptest.ResponseRecorder, doc *html.Node, path string, open, apps bool) {
		for rel, endpoint := range map[string]string{
			"indieauth-metadata":     "/.well-known/oauth-authorization-server",
			"authorization_endpoint": "/_/indieauth/authorize",
			"token_endpoint":         "/_/indieauth/token",
			"micropub":               "/_/micropub",
		} {
			checkDiscovery(t, w, byAttr(doc, "link", "rel", rel), rel, origin+endpoint, "", discoveryExpectation{apps})
		}
	})
}

func TestPostPagesCarryOEmbed(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	discoveryPages(t, func(w *httptest.ResponseRecorder, doc *html.Node, path string, open, apps bool) {
		const mime = "application/json+oembed"
		href := origin + "/_/oembed?url=" + url.QueryEscape(origin+path) + "&format=json"
		entry := path == "/uma/hello" || path == "/uma/about"
		checkDiscovery(t, w, byAttr(doc, "link", "type", mime), "alternate", href, mime, discoveryExpectation{open && entry})
	})
}

func TestLinkHeaderEqualsTags(t *testing.T) {
	t.Parallel()
	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	p.setBlog(uma, "Uma", func(f *app.SettingsForm) { f.Visibility = "public" })
	p.publish(uma, "hello", app.Edit{Date: post.NoDate{}, Title: "Hello", Text: "Text."})
	p.changeSite(func(s *sitecfg.Settings) { s.Apps = sitecfg.On })
	const path = "/uma/hello"
	w, doc := p.page(path, http.StatusOK)
	var tags []string
	for _, link := range all(doc, "link") {
		rel, _ := attr(link, "rel")
		mime, _ := attr(link, "type")
		switch rel {
		case "authorization_endpoint", "token_endpoint", "micropub", "indieauth-metadata":
		case "alternate":
			if mime != "application/json+oembed" {
				continue
			}
		default:
			continue
		}
		href, _ := attr(link, "href")
		h := fmt.Sprintf("<%s>; rel=%q", href, rel)
		if mime != "" {
			h += fmt.Sprintf("; type=%q", mime)
		}
		tags = append(tags, h)
	}
	if headers := w.Header().Values("Link"); len(tags) != 5 || !slices.Equal(tags, headers) {
		t.Errorf("%s tags %q, headers %q", path, tags, headers)
	}
}

func discoveryPages(t *testing.T, check func(*httptest.ResponseRecorder, *html.Node, string, bool, bool)) {
	t.Helper()
	p := newPisati(t, options{})
	uma := p.writer("uma", account.RoleUser)
	p.publish(uma, "hello", app.Edit{Date: post.NoDate{}, Title: "Hello", Text: "Text. #rain"})
	p.publish(uma, "about", app.Edit{Date: post.NoDate{}, Title: "About", Text: "Page", Kind: post.KindPage, Menu: "1"})
	for _, visibility := range []string{"public", "unlisted", "private", "password"} {
		p.setBlog(uma, "Uma", func(f *app.SettingsForm) {
			f.Visibility = visibility
			if visibility == "password" {
				f.Password = phraseFor(uma)
			}
		})
		cookie := uma.cookie
		if visibility == "password" {
			cookie = p.unlockCookie(uma)
		}
		for _, switches := range [][2]sitecfg.Switch{{sitecfg.On, sitecfg.Off}, {sitecfg.Off, sitecfg.Off}, {sitecfg.On, sitecfg.On}} {
			p.changeSite(func(s *sitecfg.Settings) { s.Apps, s.MembersOnly = switches[0], switches[1] })
			for _, path := range []string{"/uma/", "/uma/hello", "/uma/about", "/uma/archive", "/uma/tag/rain"} {
				open := (visibility == "public" || visibility == "unlisted") && switches[1] == sitecfg.Off
				var cookies []*http.Cookie
				switch {
				case switches[1] == sitecfg.On:
					cookies = []*http.Cookie{uma.cookie}
				case !open:
					cookies = []*http.Cookie{cookie}
				}
				w, doc := p.page(path, http.StatusOK, cookies...)
				check(w, doc, path, open, open && switches[0] == sitecfg.On)
			}
			p.changeSite(func(s *sitecfg.Settings) { s.MembersOnly = sitecfg.Off })
		}
	}
	p.setBlog(uma, "Uma", func(f *app.SettingsForm) { f.Visibility = "public" })
	p.changeSite(func(s *sitecfg.Settings) { s.Apps = sitecfg.On })
	p.setStanding(uma, blog.StandingSuspended, "")
	const path = "/uma/hello"
	w, doc := p.page(path, http.StatusNotFound, uma.cookie)
	check(w, doc, path, false, false)
}

type discoveryExpectation struct{ present bool }

func checkDiscovery(t *testing.T, w *httptest.ResponseRecorder, nodes []*html.Node, rel, href, mime string, want discoveryExpectation) {
	t.Helper()
	header := "<" + href + ">; rel=\"" + rel + "\""
	if mime != "" {
		header += "; type=\"" + mime + "\""
	}
	if slices.Contains(w.Header().Values("Link"), header) != want.present {
		t.Errorf("Link %q presence, want %t", header, want.present)
	}
	if (len(nodes) != 0) != want.present {
		t.Errorf("%s: found %d tags, wanted presence %t", rel, len(nodes), want.present)
	}
	if len(nodes) == 0 {
		return
	}
	node := one(t, nodes, rel)
	got, _ := attr(node, "href")
	if got != href {
		t.Errorf("%s href %q, want %q", rel, got, href)
	}
}
