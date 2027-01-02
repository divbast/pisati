// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"

	"github.com/pisati-platform/pisati/internal/activitypub/webfinger"
	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/post"
	sitecfg "github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/httpx"
	"github.com/pisati-platform/pisati/internal/web/msg"
)

// blogHandle is the handle ann's blog has on the tests' site.
const blogHandle = "@ann@blog.example.org"

// follow posts the Follow form of the blog named blog, with typed in its
// field.
func (p *pisati) follow(blog, typed string) *httptest.ResponseRecorder {
	p.t.Helper()
	return p.post("/_/follow", url.Values{"blog": {blog}, "handle": {typed}})
}

// followLimiter returns a limiter of rate a second with burst, on the
// wall clock.
func followLimiter(t *testing.T, rate float64, burst int) *httpx.Limiter {
	t.Helper()
	l, err := httpx.NewLimiter(httpx.LimiterOptions{Rate: httpx.Rate(rate), Burst: burst, MaxEntries: 16, Idle: time.Hour}, time.Now)
	if err != nil {
		t.Fatalf("NewLimiter: %v", err)
	}
	return l
}

// wantContinue fails the test unless rec is the page that holds one link,
// "Continue to your server", to href, in the frame of ann's blog, under
// its title: 200, with no Location, no script and nothing kept by a cache.
func wantContinue(t *testing.T, rec *httptest.ResponseRecorder, href string) {
	t.Helper()
	if rec.Code != http.StatusOK || rec.Header().Get("Location") != "" {
		t.Fatalf("POST /_/follow = %d, Location %q; want 200 and none", rec.Code, rec.Header().Get("Location"))
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control %q, want no-store", got)
	}
	doc := parse(t, rec)
	if len(all(doc, "script")) != 0 {
		t.Error("the page holds a script")
	}
	var links []*html.Node
	for _, a := range all(mainOf(t, doc), "a") {
		if h, _ := attr(a, "href"); h == href {
			links = append(links, a)
		}
	}
	if link := one(t, links, "links to "+href); text(link) != msg.FollowContinue(msg.English) {
		t.Errorf("the link says %q, want %q", text(link), msg.FollowContinue(msg.English))
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "form-action 'self'") {
		t.Errorf("policy %q does not keep form-action 'self'", csp)
	}
	if h := text(one(t, all(doc, "h1"), "headings")); h != "Ann" {
		t.Errorf("the heading is %q, want the blog's title", h)
	}
	if n := len(classed(doc, "blog-frame")); n != 1 {
		t.Errorf("%d blog frames, want the page in the blog's", n)
	}
}

// TestFollowGoesToTheReadersServer: a server's FEP-3b86 Follow link is
// used before its OStatus one; with only the OStatus one, that is used;
// the blog's handle is filled in, escaped, and the answer is a page whose
// link goes there, which no cache keeps. The handle typed is folded to lower case.
func TestFollowGoesToTheReadersServer(t *testing.T) {
	t.Parallel()

	for name, c := range map[string]struct {
		links  []webfinger.Link
		typed  string
		wantTo string // %s is the blog's actor address, escaped
	}{
		"ostatus": {
			typed:  "@alice@social.example",
			wantTo: "https://social.example/authorize_interaction?uri=%40ann%40blog.example.org",
		},
		"fep first": {
			links: []webfinger.Link{
				{Rel: webfinger.RelSubscribe, Template: "https://social.example/old?uri={uri}"},
				{Rel: webfinger.RelFollowIntent, Template: "https://social.example/intent/follow?object={object}&on-success={on-success}&x=1"},
			},
			typed:  "alice@social.example",
			wantTo: "https://social.example/intent/follow?object=%s&on-success=&x=1",
		},
		"folded": {typed: "  @Alice@Social.Example ", wantTo: "https://social.example/authorize_interaction?uri=%40ann%40blog.example.org"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newFedWorld(t, options{})
			if c.links != nil {
				w.alice.FollowLinks(c.links...)
			}
			rec := w.follow("ann", c.typed)
			want := c.wantTo
			if strings.Contains(want, "%s") {
				want = fmt.Sprintf(want, url.QueryEscape(origin+actorPath(w.ann.blog.PublicID)))
			}
			wantContinue(t, rec, want)
			if got := rec.Header().Get("Cache-Control"); got != "no-store" {
				t.Errorf("Cache-Control %q, want no-store", got)
			}
		})
	}
}

// TestFollowFormRefusesBadTemplates: a template that is not https, is a
// script's, is relative, names no variable or makes its own host from one
// is never gone to: the reader gets the page that says to search for the
// blog's handle.
func TestFollowFormRefusesBadTemplates(t *testing.T) {
	t.Parallel()

	for name, tmpl := range map[string]string{
		"http":           "http://social.example/follow?uri={uri}",
		"javascript":     "javascript:alert({uri})",
		"relative":       "/authorize_interaction?uri={uri}",
		"protocol rel":   "//evil.example/x?uri={uri}",
		"no variable":    "https://social.example/authorize_interaction",
		"host variable":  "https://{uri}/x",
		"user variable":  "https://{uri}@evil.example/x",
		"user info":      "https://user@social.example/x?uri={uri}",
		"empty host":     "https:///x?uri={uri}",
		"only uri brace": "https://social.example/x?uri=%7Buri%7D",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newFedWorld(t, options{})
			w.alice.FollowLinks(webfinger.Link{Rel: webfinger.RelSubscribe, Template: tmpl})
			rec := w.follow("ann", "@alice@social.example")
			if rec.Code != http.StatusOK || rec.Header().Get("Location") != "" {
				t.Fatalf("POST /_/follow = %d, Location %q; want 200 and none", rec.Code, rec.Header().Get("Location"))
			}
			l := msg.English
			doc := parse(t, rec)
			if n := len(classed(doc, "blog-frame")); n != 1 {
				t.Errorf("%d blog frames, want the page in the blog's", n)
			}
			got := text(mainOf(t, doc))
			for _, want := range []string{msg.FollowManualTitle(l, "Ann"), msg.FollowManualBody(l, blogHandle), msg.FollowManualBack(l)} {
				if !strings.Contains(got, want) {
					t.Errorf("the fallback page = %q, lacks %q", got, want)
				}
			}
		})
	}
}

// TestFollowFormUsesFirstGoodTemplate: a bad FEP-3b86 template does not
// stop a good OStatus one from being used.
func TestFollowFormUsesFirstGoodTemplate(t *testing.T) {
	t.Parallel()

	w := newFedWorld(t, options{})
	w.alice.FollowLinks(
		webfinger.Link{Rel: webfinger.RelFollowIntent, Template: "http://social.example/x?o={object}"},
		webfinger.Link{Rel: webfinger.RelSubscribe, Template: "https://social.example/s?uri={uri}"},
	)
	rec := w.follow("ann", "@alice@social.example")
	wantContinue(t, rec, "https://social.example/s?uri=%40ann%40blog.example.org")
}

// TestFollowFormSaysWhatIsWrong: text that is no address, a server that is
// not there, and a server the site blocks, all give the blog's home again
// with the form's problem said first; the blocked server is never asked.
func TestFollowFormSaysWhatIsWrong(t *testing.T) {
	t.Parallel()

	l := msg.English
	for name, c := range map[string]struct{ typed, want string }{
		"no handle":    {"nobody", msg.FollowInvalid(l)},
		"empty":        {"", msg.FollowInvalid(l)},
		"unknown host": {"@a@unknown.example", msg.FollowNotFound(l)},
		"no account":   {"@zed@social.example", msg.FollowNotFound(l)},
		"blocked":      {"@eve@blocked.example", msg.FollowNotFound(l)},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newFedWorld(t, options{})
			w.eve()
			before := len(w.verse.Requests())
			rec := w.follow("ann", c.typed)
			if rec.Code != http.StatusOK {
				t.Fatalf("POST /_/follow = %d, want 200", rec.Code)
			}
			doc := parse(t, rec)
			alert := classedByID(doc, "follow-error")
			if len(alert) != 1 || text(alert[0]) != c.want {
				t.Fatalf("the problem = %v, want %q", alert, c.want)
			}
			if name == "blocked" && len(w.verse.Requests()) != before {
				t.Error("the site asked a server its lists block")
			}
			if got := rec.Header().Get("Cache-Control"); got != "no-store" {
				t.Errorf("Cache-Control %q, want no-store", got)
			}
		})
	}
}

// TestFollowFormLimits: a reader's address is held back after its burst,
// by the site's own too-many page; a target server is held back after its
// burst, with the form's own wait and Retry-After, whoever asks.
func TestFollowFormLimits(t *testing.T) {
	t.Parallel()

	t.Run("by address", func(t *testing.T) {
		t.Parallel()
		lims := limiters(t, time.Now)
		lims.Follow = followLimiter(t, 0.001, 2)
		w := newFedWorld(t, options{limiters: &lims})
		for i := range 2 {
			if rec := w.follow("ann", "@alice@social.example"); rec.Code != http.StatusOK {
				t.Fatalf("try %d = %d, want 200", i+1, rec.Code)
			}
		}
		rec := w.follow("ann", "@alice@social.example")
		if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
			t.Errorf("the third try = %d, Retry-After %q; want 429 with one", rec.Code, rec.Header().Get("Retry-After"))
		}
	})
	t.Run("by target host", func(t *testing.T) {
		t.Parallel()
		w := newFedWorld(t, options{followHosts: followLimiter(t, 0.001, 1)})
		if rec := w.follow("ann", "@alice@social.example"); rec.Code != http.StatusOK {
			t.Fatalf("first try = %d, want 200", rec.Code)
		}
		asked := len(w.verse.Requests())
		rec := w.follow("ann", "@bob@social.example")
		secs := rec.Header().Get("Retry-After")
		n, err := strconv.Atoi(secs)
		if rec.Code != http.StatusTooManyRequests || err != nil || n < 1 {
			t.Fatalf("second try = %d, Retry-After %q; want 429 with seconds", rec.Code, secs)
		}
		alert := classedByID(parse(t, rec), "follow-error")
		if len(alert) != 1 || text(alert[0]) != msg.FollowTooMany(msg.English, n) {
			t.Errorf("the problem = %v, want %q", alert, msg.FollowTooMany(msg.English, n))
		}
		if len(w.verse.Requests()) != asked {
			t.Error("a reader held back made the site ask the server")
		}
	})
}

// TestFollowFormSpendsNothingOnRefusedServers: a server the site's lists
// refuse takes no token of any server's limit.
func TestFollowFormSpendsNothingOnRefusedServers(t *testing.T) {
	t.Parallel()

	w := newFedWorld(t, options{followHosts: followLimiter(t, 0.001, 1)})
	for range 3 {
		w.follow("ann", "@eve@blocked.example")
	}
	if rec := w.follow("ann", "@eve@blocked.example"); rec.Code != http.StatusOK {
		t.Errorf("a refused server's answer = %d, want 200 with the problem, not a wait", rec.Code)
	}
}

// TestFollowFormNeedsFederation: with federation off, for a blog that is
// not public, and for a name that is no blog, the form is the 404 page and
// no request leaves the site.
func TestFollowFormNeedsFederation(t *testing.T) {
	t.Parallel()

	w := newFedWorld(t, options{})
	bob := w.writer("bob", account.RoleUser)
	w.setBlog(bob, "Bob", func(f *app.SettingsForm) { f.Visibility = "unlisted" })
	asked := len(w.verse.Requests())
	for name, blog := range map[string]string{"unlisted": "bob", "missing": "nobody", "not a name": "A B"} {
		if rec := w.follow(blog, "@alice@social.example"); rec.Code != http.StatusNotFound {
			t.Errorf("%s: POST /_/follow = %d, want 404", name, rec.Code)
		}
	}
	w.federate(sitecfg.Off)
	if rec := w.follow("ann", "@alice@social.example"); rec.Code != http.StatusNotFound {
		t.Errorf("federation off: POST /_/follow = %d, want 404", rec.Code)
	}
	if len(w.verse.Requests()) != asked {
		t.Error("a request left the site for a blog that is not on the fediverse")
	}
}

// TestBlogPagesShowTheHandle: a blog on the fediverse shows its handle
// and the Follow form on its home and on a post, with the field's label
// and hint; with federation off, or for a blog that is not public, a page
// shows neither.
func TestBlogPagesShowTheHandle(t *testing.T) {
	t.Parallel()

	l := msg.English
	w := newFedWorld(t, options{})
	for _, target := range []string{"/ann/", "/ann/hello"} {
		_, doc := w.page(target, http.StatusOK)
		handle := classed(doc, "fediverse-handle")
		if len(handle) != 1 || text(handle[0]) != msg.FediverseHandle(l, blogHandle) {
			t.Fatalf("%s: the handle = %v, want %q", target, handle, msg.FediverseHandle(l, blogHandle))
		}
		form := one(t, formsOf(doc, "/_/follow"), "Follow forms")
		if m, _ := attr(form, "method"); !strings.EqualFold(m, "post") {
			t.Errorf("%s: the form's method is %q", target, m)
		}
		if v, _ := attr(one(t, byAttr(form, "input", "name", "blog"), "blog fields"), "value"); v != "ann" {
			t.Errorf("%s: the blog field = %q, want ann", target, v)
		}
		field := one(t, byAttr(form, "input", "name", "handle"), "handle fields")
		id, _ := attr(field, "id")
		if label := one(t, byAttr(form, "label", "for", id), "labels"); text(label) != msg.FollowLabel(l) {
			t.Errorf("%s: the label = %q", target, text(label))
		}
		if !strings.Contains(text(form), msg.FollowHint(l)) {
			t.Errorf("%s: the form lacks its hint", target)
		}
		if b := one(t, all(form, "button"), "buttons"); text(b) != msg.FollowButton(l) {
			t.Errorf("%s: the button = %q", target, text(b))
		}
	}
	w.federate(sitecfg.Off)
	for _, target := range []string{"/ann/", "/ann/hello"} {
		rec, doc := w.page(target, http.StatusOK)
		if len(classed(doc, "fediverse")) != 0 || strings.Contains(rec.Body.String(), "/_/follow") {
			t.Errorf("%s: shows the handle or the form with federation off", target)
		}
	}
	w.federate(sitecfg.On)
	bob := w.writer("bob", account.RoleUser)
	w.setBlog(bob, "Bob", func(f *app.SettingsForm) { f.Visibility = "unlisted" })
	w.publish(bob, "hi", app.Edit{Date: post.NoDate{}, Title: "Hi", Text: "Hi."})
	for _, target := range []string{"/bob/", "/bob/hi"} {
		if rec, _ := w.page(target, http.StatusOK); strings.Contains(rec.Body.String(), "/_/follow") {
			t.Errorf("%s: an unlisted blog shows the form", target)
		}
	}
}

// reacted stores that n accounts liked and m boosted the post, and when
// its counts changed.
func (w *fedWorld) reacted(post account.PublicID, likes, boosts int, changed time.Time) {
	w.t.Helper()
	for i := range likes + boosts {
		kind := "like"
		if i >= likes {
			kind = "boost"
		}
		iri := fmt.Sprintf("https://far.example/users/r%d", i)
		w.exec(`INSERT INTO remote_actors (iri, host, host_key, handle, inbox, key_id, public_key, fetched_at, used_at)
			VALUES (?, 'far.example', 'example.far.', ?, ?, ?, 'pem', 1, 1)`, iri, fmt.Sprintf("r%d@far.example", i), iri+"/inbox", iri+"#k")
		w.exec(`INSERT INTO reactions (post_id, number, kind, actor_id, activity_iri, created_at)
			SELECT p.id, p.object_number, ?, a.id, ?, 1 FROM posts AS p, remote_actors AS a WHERE p.public_id = ? AND a.iri = ?`,
			kind, iri+"/act", post.String(), iri)
	}
	w.exec(`UPDATE posts SET counts_changed_at = ? WHERE public_id = ?`, changed.UnixMilli(), post.String())
}

// TestCountsOnlyOnThePostPage: a post's likes and boosts show under it on
// its own page, in the group the label names, and never in the home's
// list; a blog off the fediverse shows none.
func TestCountsOnlyOnThePostPage(t *testing.T) {
	t.Parallel()

	l := msg.English
	w := newFedWorld(t, options{})
	w.reacted(w.post, 3, 1, time.Now())
	_, doc := w.page("/ann/hello", http.StatusOK)
	group := one(t, classed(doc, "reactions"), "reaction groups")
	if lbl, _ := attr(group, "aria-label"); lbl != msg.ReactionsLabel(l) {
		t.Errorf("the group's label = %q", lbl)
	}
	likes, boosts := one(t, classed(doc, "reactions-likes"), "likes"), one(t, classed(doc, "reactions-boosts"), "boosts")
	if text(likes) != msg.LikesCount(l, 3) || text(boosts) != msg.BoostsCount(l, 1) {
		t.Errorf("counts = %q and %q, want %q and %q", text(likes), text(boosts), msg.LikesCount(l, 3), msg.BoostsCount(l, 1))
	}
	if _, home := w.page("/ann/", http.StatusOK); len(classed(home, "reactions")) != 0 {
		t.Error("the home shows counts")
	}
	w.federate(sitecfg.Off)
	if _, off := w.page("/ann/hello", http.StatusOK); len(classed(off, "reactions")) != 0 {
		t.Error("a blog off the fediverse shows counts")
	}
}

// TestZeroShowsNothing: a post nobody liked or boosted shows no counts;
// one only liked shows only likes.
func TestZeroShowsNothing(t *testing.T) {
	t.Parallel()

	w := newFedWorld(t, options{})
	if _, doc := w.page("/ann/hello", http.StatusOK); len(classed(doc, "reactions")) != 0 {
		t.Error("a post with no reactions shows counts")
	}
	w.reacted(w.post, 1, 0, time.Now())
	_, doc := w.page("/ann/hello", http.StatusOK)
	if len(classed(doc, "reactions-likes")) != 1 || len(classed(doc, "reactions-boosts")) != 0 {
		t.Error("a post only liked does not show only its likes")
	}
	if got := text(one(t, classed(doc, "reactions-likes"), "likes")); got != msg.LikesCount(msg.English, 1) {
		t.Errorf("the count = %q", got)
	}
}

// TestCountChangeMovesLastModified: the post's page is last modified when
// its counts last changed, so that its validators follow them.
func TestCountChangeMovesLastModified(t *testing.T) {
	t.Parallel()

	w := newFedWorld(t, options{})
	before := w.do(request{target: "/ann/hello"})
	changed := time.Now().Add(2 * time.Hour).Truncate(time.Second)
	w.reacted(w.post, 1, 0, changed)
	after := w.do(request{target: "/ann/hello"})
	if got := after.Header().Get("Last-Modified"); got != changed.UTC().Format(http.TimeFormat) {
		t.Errorf("Last-Modified %q, want when the counts changed, %q (it was %q)", got, changed.UTC().Format(http.TimeFormat),
			before.Header().Get("Last-Modified"))
	}
	if before.Header().Get("ETag") == after.Header().Get("ETag") {
		t.Error("the ETag did not change with the counts")
	}
}

// TestNoScriptOnFederatedPages: the pages that show the handle, the form
// and the counts, and the form's own answers, hold no script and their
// policy allows none.
func TestNoScriptOnFederatedPages(t *testing.T) {
	t.Parallel()

	w := newFedWorld(t, options{})
	w.reacted(w.post, 2, 2, time.Now())
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"home":    w.do(request{target: "/ann/"}),
		"post":    w.do(request{target: "/ann/hello"}),
		"invalid": w.follow("ann", "x"),
		"fallback": func() *httptest.ResponseRecorder {
			w.alice.FollowLinks()
			return w.follow("ann", "@alice@social.example")
		}(),
	} {
		if rec.Code != http.StatusOK {
			t.Errorf("%s = %d, want 200", name, rec.Code)
			continue
		}
		if doc := parse(t, rec); len(all(doc, "script")) != 0 || hasHandlerAttr(doc) {
			t.Errorf("%s holds a script or an event handler", name)
		}
		if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'none'") {
			t.Errorf("%s: policy %q allows a script", name, csp)
		}
	}
}

// hasHandlerAttr reports whether any element under n has an on* attribute.
func hasHandlerAttr(n *html.Node) bool {
	for _, a := range n.Attr {
		if strings.HasPrefix(strings.ToLower(a.Key), "on") {
			return true
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if hasHandlerAttr(c) {
			return true
		}
	}
	return false
}

// TestAlternateLinkAndCreator: a blog on the fediverse links its actor
// as the page's ActivityPub alternate on its home and its posts, and a
// post names its blog as its creator; a blog off the fediverse has none.
func TestAlternateLinkAndCreator(t *testing.T) {
	t.Parallel()

	w := newFedWorld(t, options{})
	actor := origin + actorPath(w.ann.blog.PublicID)
	for _, target := range []string{"/ann/", "/ann/hello"} {
		_, doc := w.page(target, http.StatusOK)
		var found []*html.Node
		for _, l := range all(doc, "link") {
			if ty, _ := attr(l, "type"); ty == "application/activity+json" {
				found = append(found, l)
			}
		}
		link := one(t, found, target+" alternate links")
		if rel, _ := attr(link, "rel"); rel != "alternate" {
			t.Errorf("%s: rel = %q", target, rel)
		}
		want := actor
		if target == "/ann/hello" {
			want = origin + objectPath(w.ann.blog.PublicID, w.post)
		}
		if href, _ := attr(link, "href"); href != want {
			t.Errorf("%s: href = %q, want %q", target, href, want)
		}
		creators := byAttr(doc, "meta", "name", "fediverse:creator")
		if target == "/ann/" && len(creators) != 0 {
			t.Error("the home names a creator")
		}
		if target == "/ann/hello" {
			if c, _ := attr(one(t, creators, "creators"), "content"); c != blogHandle {
				t.Errorf("creator = %q, want %q", c, blogHandle)
			}
		}
	}
	w.federate(sitecfg.Off)
	rec := w.do(request{target: "/ann/hello"})
	if strings.Contains(rec.Body.String(), "activity+json") || strings.Contains(rec.Body.String(), "fediverse:creator") {
		t.Error("a blog off the fediverse links its actor or names a creator")
	}
}

// TestFollowAnswerThemeComesBack: the theme form of the Follow form's
// answer comes back to the page the form was on, as its Referer names it,
// or to the home page when it names none, never to /_/follow, which no
// GET serves.
func TestFollowAnswerThemeComesBack(t *testing.T) {
	t.Parallel()
	w := newFedWorld(t, options{})
	body := url.Values{"blog": {"ann"}, "handle": {"nobody"}}.Encode()
	for referer, want := range map[string]string{origin + "/ann/": "/ann/", "": "/"} {
		rec := w.do(request{method: http.MethodPost, target: "/_/follow", body: body, header: map[string]string{"Referer": referer}})
		form := one(t, byAttr(parse(t, rec), "form", "data-theme-form", ""), "theme forms")
		if got := valueOfAttr(one(t, byAttr(form, "input", "name", "next"), "next fields"), "value"); got != want {
			t.Errorf("Referer %q: the theme form comes back to %q, want %q", referer, got, want)
		}
	}
}
