// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package sitemap_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/sitemap"
)

// plan is the list the plan approves, spelt as it is there.
var plan = []string{
	"/account", "/blogs", "/posts", "/enrol", "/invite", "/link", "/login",
	"/logout", "/oidc", "/setup", "/signup", "/share/", "/_/", "/read/search",
}

func TestDisallowedPathsMatchThePlan(t *testing.T) {
	if got := sitemap.DisallowedPaths(); !slices.Equal(got, plan) {
		t.Errorf("DisallowedPaths() = %q, want %q", got, plan)
	}
}

func TestDisallowedPathsAreACopy(t *testing.T) {
	sitemap.DisallowedPaths()[0] = "/changed"
	if got := sitemap.DisallowedPaths()[0]; got != "/account" {
		t.Errorf("a caller changed the list: first path is now %q", got)
	}
}

func TestRobotsListed(t *testing.T) {
	got := string(sitemap.Robots(sitemap.RobotsInput{
		Sitemap:  "https://site.example/sitemap.xml",
		Disallow: sitemap.DisallowedPaths(),
	}))
	const want = "User-agent: *\n" +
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
		"Sitemap: https://site.example/sitemap.xml\n"
	if got != want {
		t.Errorf("robots.txt =\n%s\nwant\n%s", got, want)
	}
}

func TestRobotsWithoutASitemap(t *testing.T) {
	got := string(sitemap.Robots(sitemap.RobotsInput{Disallow: []string{"/a"}}))
	if want := "User-agent: *\nDisallow: /a$\nDisallow: /a/\n"; got != want {
		t.Errorf("robots.txt = %q, want %q", got, want)
	}
}

func TestRobotsWithNothingListed(t *testing.T) {
	got := string(sitemap.Robots(sitemap.RobotsInput{Disallow: []string{""}}))
	if want := "User-agent: *\n"; got != want {
		t.Errorf("robots.txt = %q, want %q", got, want)
	}
}

func TestRobotsHideAll(t *testing.T) {
	got := string(sitemap.Robots(sitemap.RobotsInput{
		Sitemap: "https://site.example/sitemap.xml", Disallow: []string{"/a"}, All: sitemap.HideAll,
	}))
	if want := "User-agent: *\nDisallow: /\n"; got != want {
		t.Errorf("robots.txt = %q, want %q", got, want)
	}
}

func TestRobotsKeepsEveryValueOnItsOwnLine(t *testing.T) {
	got := string(sitemap.Robots(sitemap.RobotsInput{
		Sitemap:  "https://site.example/s.xml\r\nDisallow: /",
		Disallow: []string{"/a\nAllow: /b"},
	}))
	for line := range strings.SplitSeq(strings.TrimSuffix(got, "\n"), "\n") {
		switch {
		case line == "User-agent: *", strings.HasPrefix(line, "Disallow: /a"), strings.HasPrefix(line, "Sitemap: "):
		default:
			t.Errorf("a value made a line of its own: %q in\n%s", line, got)
		}
	}
}

// matches reports whether RFC 9309 section 2.2.2 and 2.2.3 make rule
// cover path: the rule is a prefix of the path, and a trailing $ pins
// its end.
func matches(rule, path string) bool {
	if exact, ok := strings.CutSuffix(rule, "$"); ok {
		return path == exact
	}
	return strings.HasPrefix(path, rule)
}

// disallowed reports whether any Disallow line of doc covers path.
func disallowed(doc, path string) bool {
	for line := range strings.SplitSeq(doc, "\n") {
		if rule, ok := strings.CutPrefix(line, "Disallow: "); ok && matches(rule, path) {
			return true
		}
	}
	return false
}

func TestRobotsLeavesPublicBlogsAlone(t *testing.T) {
	doc := string(sitemap.Robots(sitemap.RobotsInput{Disallow: sitemap.DisallowedPaths()}))
	for _, path := range []string{
		"/blogsmith/", "/blogsmith/post", "/linkage/", "/postscript/", "/accounting/",
		"/loginfo/", "/setups/", "/read/searching", "/_x", "/shared/", "/read/",
	} {
		if disallowed(doc, path) {
			t.Errorf("robots.txt hides %s", path)
		}
	}
	for _, path := range []string{
		"/blogs", "/blogs/", "/blogs/search", "/posts/x", "/link", "/link/abc",
		"/share/token", "/_/unlock", "/read/search", "/account", "/account/keys",
	} {
		if !disallowed(doc, path) {
			t.Errorf("robots.txt does not hide %s", path)
		}
	}
}
