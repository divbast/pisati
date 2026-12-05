// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/auth"
	sitecfg "github.com/divbast/pisati/internal/core/site"
)

// wellFormedXML fails the test unless body is XML that encoding/xml reads
// to its end.
func wellFormedXML(t testing.TB, body, what string) {
	t.Helper()
	d := xml.NewDecoder(strings.NewReader(body))
	for {
		if _, err := d.Token(); err != nil {
			if !errors.Is(err, io.EOF) {
				t.Errorf("%s: the body is not XML: %v", what, err)
			}
			return
		}
	}
}

// feedsSite returns a reader site with Uma's public blog, two posts, one
// tagged rain.
func feedsSite(t *testing.T, o options) (*pisati, blogWriter) {
	t.Helper()
	p := newPisati(t, o)
	uma := p.writer("uma", account.RoleUser)
	p.setBlog(uma, "Uma's notes", nil)
	p.publish(uma, "hello", app.Edit{Title: "Hello", Text: "About #rain.", Date: "2026-01-02T10:00"})
	p.publish(uma, "dry", app.Edit{Title: "Dry", Text: "Sunny days.", Date: "2026-01-03T10:00"})
	p.readerOn()
	return p, uma
}

func TestFeedRoutes(t *testing.T) {
	t.Parallel()

	p, _ := feedsSite(t, options{})
	for _, tt := range []struct{ target, mime string }{
		{"/uma/feed/atom", "application/atom+xml; charset=utf-8"},
		{"/uma/feed/rss", "application/rss+xml; charset=utf-8"},
		{"/uma/tag/rain/feed/atom", "application/atom+xml; charset=utf-8"},
		{"/uma/tag/rain/feed/rss", "application/rss+xml; charset=utf-8"},
		{"/read/feed/atom", "application/atom+xml; charset=utf-8"},
		{"/read/feed/rss", "application/rss+xml; charset=utf-8"},
	} {
		w := p.do(request{target: tt.target})
		if w.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", tt.target, w.Code)
			continue
		}
		if got := w.Header().Get("Content-Type"); got != tt.mime {
			t.Errorf("GET %s: Content-Type %q, want %q", tt.target, got, tt.mime)
		}
		wantCache(t, w, publicPage, tt.target)
		wellFormedXML(t, w.Body.String(), tt.target)
		if w.Header().Get("ETag") == "" || w.Header().Get("Last-Modified") == "" {
			t.Errorf("GET %s: ETag %q, Last-Modified %q, want both", tt.target, w.Header().Get("ETag"), w.Header().Get("Last-Modified"))
		}
		if got := w.Header().Get("X-Robots-Tag"); got != "" {
			t.Errorf("GET %s: X-Robots-Tag %q, want none", tt.target, got)
		}
	}
}

func TestFeedAnswers304(t *testing.T) {
	t.Parallel()

	p, _ := feedsSite(t, options{})
	for _, target := range []string{"/uma/feed/atom", "/read/feed/rss", "/sitemap.xml", "/robots.txt"} {
		first := p.do(request{target: target})
		etag := first.Header().Get("ETag")
		if first.Code != http.StatusOK || etag == "" {
			t.Fatalf("GET %s = %d, ETag %q", target, first.Code, etag)
		}
		w := p.do(request{target: target, header: map[string]string{"If-None-Match": etag}})
		if w.Code != http.StatusNotModified || w.Body.Len() != 0 {
			t.Errorf("GET %s with its ETag = %d with %d bytes, want 304 and none", target, w.Code, w.Body.Len())
		}
		wantCache(t, w, publicPage, target+" as 304")
		head := p.do(request{method: http.MethodHead, target: target})
		if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("ETag") != etag {
			t.Errorf("HEAD %s = %d with %d bytes, ETag %q", target, head.Code, head.Body.Len(), head.Header().Get("ETag"))
		}
	}
}

// missingFeed is a feed address no blog answers, whose 404 the others
// are compared with.
const missingFeed = "/nobody/feed/atom"

// same404 fails the test unless w, the answer to target, is what a
// missing address answers: status, every header and body, the target the
// theme form returns to apart.
func same404(t testing.TB, w, missing *httptest.ResponseRecorder, target string) {
	t.Helper()
	what := target
	if w.Code != http.StatusNotFound {
		t.Errorf("%s = %d, want 404", what, w.Code)
		return
	}
	if strings.ReplaceAll(w.Body.String(), target, missingFeed) != missing.Body.String() {
		t.Errorf("%s: the body differs from a missing address's", what)
	}
	for k, v := range missing.Header() {
		if strings.Join(w.Header().Values(k), ",") != strings.Join(v, ",") {
			t.Errorf("%s: header %s is %q, a missing address's is %q", what, k, w.Header().Values(k), v)
		}
	}
	for k := range w.Header() {
		if _, ok := missing.Header()[k]; !ok {
			t.Errorf("%s: header %s is not on a missing address's 404", what, k)
		}
	}
}

func TestFeedOfAPasswordOrPrivateBlogIsTheSame404(t *testing.T) {
	t.Parallel()

	p, _ := feedsSite(t, options{})
	pw := p.writer("pat", account.RoleUser)
	p.setBlog(pw, "Pat", func(f *app.SettingsForm) {
		f.Visibility = "password"
		f.Password = phraseFor(pw)
	})
	p.publish(pw, "x", app.Edit{Title: "X", Text: "About #rain."})
	priv := p.writer("cy", account.RoleUser)
	p.setBlog(priv, "Cy", func(f *app.SettingsForm) { f.Visibility = "private" })
	p.publish(priv, "x", app.Edit{Title: "X", Text: "About #rain."})
	missing := p.do(request{target: missingFeed})
	if missing.Code != http.StatusNotFound {
		t.Fatalf("a missing blog's feed = %d, want 404", missing.Code)
	}
	for _, target := range []string{
		"/pat/feed/atom", "/pat/feed/rss", "/pat/tag/rain/feed/atom", "/cy/feed/atom", "/cy/feed/rss",
		"/uma/tag/nothing/feed/atom",
	} {
		same404(t, p.do(request{target: target}), missing, target)
	}
	// An unlocked password blog's feed is still none.
	unlocked := []*http.Cookie{p.unlockCookie(pw)}
	same404(t, p.do(request{target: "/pat/feed/atom", cookies: unlocked}),
		p.do(request{target: missingFeed, cookies: unlocked}), "/pat/feed/atom")
}

func TestNoFeedsOrSitemapOnAMembersOnlySite(t *testing.T) {
	t.Parallel()

	p, _ := feedsSite(t, options{})
	p.changeSite(func(s *sitecfg.Settings) { s.MembersOnly = sitecfg.On })
	missing := p.do(request{target: missingFeed})
	for _, target := range []string{
		"/no/such/address", "/uma/feed/atom", "/uma/feed/rss", "/uma/tag/rain/feed/atom", "/read/feed/atom", "/read/feed/rss",
		"/sitemap.xml", "/sitemap-1.xml",
	} {
		w := p.do(request{target: target})
		if w.Header().Get("Location") != "" {
			t.Errorf("GET %s redirects to %q, want the 404 page", target, w.Header().Get("Location"))
		}
		if w.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", target, w.Code)
		}
		// A members-only site's 404 to a stranger is kept by no cache and
		// indexed by no search engine, as its every other answer is.
		wantCache(t, w, noStore, target)
		if got := w.Header().Get("X-Robots-Tag"); got != robotsHidden {
			t.Errorf("GET %s: X-Robots-Tag %q, want %q", target, got, robotsHidden)
		}
	}
	// Robots on this site is stated in TestRobotsRoute.
	same404(t, p.do(request{target: "/sitemap.xml"}), missing, "/sitemap.xml")
}

func TestUnlistedFeedIsHidden(t *testing.T) {
	t.Parallel()

	p, _ := feedsSite(t, options{})
	un := p.writer("una", account.RoleUser)
	p.setBlog(un, "Una", func(f *app.SettingsForm) { f.Visibility = "unlisted" })
	p.publish(un, "x", app.Edit{Title: "X", Text: "About #rain."})
	for _, target := range []string{"/una/feed/atom", "/una/feed/rss", "/una/tag/rain/feed/atom"} {
		w := p.do(request{target: target})
		if w.Code != http.StatusOK {
			t.Errorf("GET %s = %d, want 200", target, w.Code)
			continue
		}
		if got := w.Header().Get("X-Robots-Tag"); got != robotsHidden {
			t.Errorf("GET %s: X-Robots-Tag %q, want %q", target, got, robotsHidden)
		}
		wantCache(t, w, publicPage, target)
	}
}

func TestSitemapRoute(t *testing.T) {
	t.Parallel()

	p, _ := feedsSite(t, options{})
	w := p.do(request{target: "/sitemap.xml"})
	if w.Code != http.StatusOK {
		t.Fatalf("GET /sitemap.xml = %d, want 200", w.Code)
	}
	if got := w.Header().Get("Content-Type"); got != "application/xml; charset=utf-8" {
		t.Errorf("Content-Type %q, want application/xml; charset=utf-8", got)
	}
	wantCache(t, w, publicPage, "/sitemap.xml")
	wellFormedXML(t, w.Body.String(), "/sitemap.xml")
	if !strings.Contains(w.Body.String(), origin+"/uma/hello") {
		t.Errorf("the sitemap does not list Uma's post:\n%s", w.Body.String())
	}
}

func TestSitemapPartThatDoesNotExistIs404(t *testing.T) {
	t.Parallel()

	p, _ := feedsSite(t, options{})
	missing := p.do(request{target: missingFeed})
	for _, target := range []string{"/sitemap-1.xml", "/sitemap-2.xml", "/sitemap-99999.xml"} {
		same404(t, p.do(request{target: target}), missing, target)
	}
}

func TestRobotsRoute(t *testing.T) {
	t.Parallel()

	p, _ := feedsSite(t, options{})
	w := p.do(request{target: "/robots.txt"})
	if w.Code != http.StatusOK {
		t.Fatalf("GET /robots.txt = %d, want 200", w.Code)
	}
	if got := w.Header().Get("Content-Type"); got != "text/plain; charset=utf-8" {
		t.Errorf("Content-Type %q, want text/plain; charset=utf-8", got)
	}
	wantCache(t, w, publicPage, "/robots.txt")
	want := "User-agent: *\n" +
		"Disallow: /account$\nDisallow: /account/\n" +
		"Disallow: /blogs$\nDisallow: /blogs/\n" +
		"Disallow: /posts$\nDisallow: /posts/\n" +
		"Disallow: /enrol$\nDisallow: /enrol/\n" +
		"Disallow: /invite$\nDisallow: /invite/\n" +
		"Disallow: /link$\nDisallow: /link/\n" +
		"Disallow: /login$\nDisallow: /login/\n" +
		"Disallow: /logout$\nDisallow: /logout/\n" +
		"Disallow: /oidc$\nDisallow: /oidc/\n" +
		"Disallow: /setup$\nDisallow: /setup/\n" +
		"Disallow: /signup$\nDisallow: /signup/\n" +
		"Disallow: /share/\n" +
		"Disallow: /_/\n" +
		"Disallow: /read/search$\nDisallow: /read/search/\n" +
		"Sitemap: " + origin + "/sitemap.xml\n"
	if got := w.Body.String(); got != want {
		t.Errorf("robots.txt:\n%s\nwant:\n%s", got, want)
	}

	p.changeSite(func(s *sitecfg.Settings) { s.MembersOnly = sitecfg.On })
	w = p.do(request{target: "/robots.txt"})
	if w.Code != http.StatusOK || w.Body.String() != "User-agent: *\nDisallow: /\n" {
		t.Errorf("a members-only site's robots.txt = %d %q, want 200 and Disallow: /", w.Code, w.Body.String())
	}
	if w.Header().Get("Location") != "" {
		t.Errorf("a members-only site's robots.txt redirects to %q", w.Header().Get("Location"))
	}
}

func TestFeedsCarryNoCookieAndNoNonce(t *testing.T) {
	t.Parallel()

	p, _ := feedsSite(t, options{})
	for _, target := range []string{
		"/uma/feed/atom", "/uma/feed/rss", "/read/feed/atom", "/sitemap.xml", "/robots.txt", "/sitemap-9.xml",
	} {
		w := p.do(request{target: target})
		if got := w.Header().Values("Set-Cookie"); len(got) > 0 {
			t.Errorf("GET %s sets cookies %q", target, got)
		}
		csp := w.Header().Get("Content-Security-Policy")
		if strings.Contains(csp, "nonce-") || strings.Contains(w.Body.String(), "nonce") {
			t.Errorf("GET %s carries a nonce: %s", target, csp)
		}
	}
}

func TestFeedsOfASignedInVisitorAreNotPublic(t *testing.T) {
	t.Parallel()

	p, _ := feedsSite(t, options{})
	c := p.signIn(p.account("zed", account.RoleUser), auth.MethodPasskey, firefoxOnMac)
	for _, target := range []string{"/uma/feed/atom", "/read/feed/rss", "/sitemap.xml", "/robots.txt"} {
		w := p.do(request{target: target, cookies: []*http.Cookie{c}})
		if w.Code != http.StatusOK {
			t.Errorf("GET %s signed in = %d, want 200", target, w.Code)
		}
		wantCache(t, w, noStore, target+" signed in")
	}
}

func TestFeedEntryLinksAreAbsolute(t *testing.T) {
	t.Parallel()

	p, _ := feedsSite(t, options{})
	w := p.do(request{target: "/uma/feed/atom"})
	if !strings.Contains(w.Body.String(), origin+"/uma/hello") {
		t.Errorf("the feed does not link Uma's post by its absolute address:\n%s", w.Body.String())
	}
}
