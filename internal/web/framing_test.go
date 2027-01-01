// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"fmt"
	"net/http"
	"path"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/testtier"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
)

// TestNoResponseMayBeFramed: every response Pisati sends but an embed's
// card, which is made to be framed, its pages, the share page, its own
// files, a blog's CSS file, the maths files and the not-found page alike,
// tells the browser that no origin may frame it. A writer's frames may run
// scripts with their own origin, so a Pisati page framed by one would give
// it Pisati's.
func TestNoResponseMayBeFramed(t *testing.T) {
	t.Parallel()

	p := newPisati(t, options{})
	ida := p.writer("ida", account.RoleUser)
	p.exec(`UPDATE blogs SET maths = 1 WHERE public_id = ?`, ida.blog.PublicID.String())
	if err := p.blogs.SaveCSS(t.Context(), p.session(ida.cookie), ida.blog.PublicID, "p { color: red }"); err != nil {
		t.Fatalf("SaveCSS: %v", err)
	}
	id := p.newPost(ida, edit(`Maths: $\mathscr{A}$`), app.HowSave)
	targets := []request{
		{target: previewPath(id), cookies: []*http.Cookie{ida.cookie}},
		{target: "/blogs", cookies: []*http.Cookie{ida.cookie}},
		{target: p.share(ida, id)},
		{target: "/login"},
		{target: "/no-such-page"}, // the fifth, the one not found
	}
	_, doc := p.page(previewPath(id), http.StatusOK, ida.cookie)
	files := 0
	for _, l := range all(doc, "link") {
		href, _ := attr(l, "href")
		switch {
		case strings.HasPrefix(href, "/static/maths/"):
			dir := path.Dir(href) + "/"
			for _, name := range []string{"temml.css", "Temml.woff2", "latinmodernmath.woff2", "cancelto.svg"} {
				targets = append(targets, request{target: dir + name})
			}
			files++
		case strings.HasPrefix(href, "/_/blog-css/"), strings.HasPrefix(href, "/static/"):
			targets = append(targets, request{target: href})
			files++
		}
	}
	if files < 3 {
		t.Fatalf("the preview links %d of Pisati's files, its stylesheet, the blog's CSS and the maths files", files)
	}
	for i, req := range targets {
		w := p.do(req)
		if want := http.StatusOK; i != 4 && w.Code != want {
			t.Errorf("GET %s: %d, want %d", req.target, w.Code, want)
		}
		csp := w.Header().Get("Content-Security-Policy")
		if !hasFrameAncestors(w.Header(), "'none'") {
			t.Errorf("GET %s (%d): Content-Security-Policy %q lets an origin frame it", req.target, w.Code, csp)
		}
	}
}

// Site.Patterns is available only to this package's tests. The listener
// proof covers the protocol handlers mounted alongside the website.
func TestWebsitePatternsForbidFraming(t *testing.T) {
	testtier.Slow(t)
	p := newPisati(t, options{})
	for i, pat := range p.site.Patterns() {
		method, path := filled(pat)
		w := p.do(request{method: method, target: path, remote: fmt.Sprintf("10.0.%d.1:4000", i)})
		if !hasFrameAncestors(w.Header(), "'none'") {
			t.Error(pat, "allows framing")
		}
	}
}

func hasFrameAncestors(h http.Header, source string) bool {
	found := false
	for _, field := range h.Values("Content-Security-Policy") {
		for policy := range strings.SplitSeq(field, ",") {
			for directive := range strings.SplitSeq(policy, ";") {
				fields := strings.Fields(directive)
				if len(fields) == 0 || !strings.EqualFold(fields[0], "frame-ancestors") {
					continue
				}
				if found || len(fields) != 2 || fields[1] != source {
					return false
				}
				found = true
			}
		}
	}
	return found
}

func TestFrameAncestorsAcrossPolicies(t *testing.T) {
	t.Parallel()
	const first = "frame-ancestors 'none'; default-src 'none'"
	const second = "FRAME-ANCESTORS *"
	for name, fields := range map[string][]string{
		"combined": {first + ", " + second},
		"separate": {first, second},
	} {
		if hasFrameAncestors(http.Header{"Content-Security-Policy": fields}, "'none'") {
			t.Errorf("%s policies hid a second frame-ancestors directive", name)
		}
	}
}
