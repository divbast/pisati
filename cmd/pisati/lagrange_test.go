// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/divbast/pisati/internal/core/render"
	"github.com/divbast/pisati/internal/testtier"
)

// lagrangeLimit is how long one page may take to be dumped.
const lagrangeLimit = 30 * time.Second

// lagrangePost adds a published post to blog, with the tags it is tagged
// with, as the post's slug is looked up by.
func lagrangePost(t *testing.T, s *site, id byte, blog, slug, title, body string, tags ...string) {
	t.Helper()
	execIn(t, s.state, `INSERT INTO posts (public_id, blog_id, kind, state, slug, lang, dir, first_public_at,
		writer_date, created_at, updated_at)
		VALUES (?, (SELECT id FROM blogs WHERE name = ?), 'post', 'published', ?, 'und', 'auto', 3000, 3000, 3, 3)`,
		publicID(t, id), blog, slug)
	execIn(t, s.state, `INSERT INTO revisions (post_id, number, role, title, body, font, lang, dir, saved_at, html,
		summary, display_title, tags, needs_maths, needs_code, needs_styles, signature_hidden, maths_failed,
		renderer_version, renderer_fingerprint, rendered_role, render_stamp)
		VALUES ((SELECT id FROM posts WHERE slug = ? AND blog_id = (SELECT id FROM blogs WHERE name = ?)), 1, 'public',
		?, ?, 'serif', 'und', 'auto', 3, ?, ?, ?, '[]', 0, 0, 0, 0, 0, ?, '', 'user', '')`,
		slug, blog, title, body, "<p>"+body+"</p>", body, title, render.CurrentVersion)
	for _, tag := range tags {
		execIn(t, s.state, `INSERT INTO post_tags (post_id, blog_id, tag_key, written)
			SELECT id, blog_id, ?, ? FROM posts WHERE slug = ? AND blog_id = (SELECT id FROM blogs WHERE name = ?)`,
			strings.ToLower(tag), tag, slug, blog)
	}
}

// lagrangeSite fills s with the blogs and posts the Lagrange test reads:
// pat's blog, which gopherPosts made, with a post in Japanese, a tagged
// post, a page and a post's old address; and a blog its writer keeps off
// Gopher. The site's reader is on, so that the top menu lists blogs.
func lagrangeSite(t *testing.T, s *site) {
	t.Helper()
	gopherPosts(t, s)
	execIn(t, s.state, `UPDATE site_settings SET reader = 1`)
	lagrangePost(t, s, 4, "pat", "nihon", "灯台守", "港で灯台を見ました。")
	lagrangePost(t, s, 5, "pat", "harbour-day", "Harbour day", "Boats came in all morning.", "Harbour")
	lagrangePost(t, s, 6, "pat", "about", "About this blog", "Notes from the coast.")
	execIn(t, s.state, `UPDATE posts SET kind = 'page', menu_place = 1 WHERE slug = 'about'`)
	slugs(t, s)
	execIn(t, s.state, `INSERT INTO post_slugs (blog_id, slug, post_id, current, made_at)
		SELECT blog_id, 'old-p', id, 0, 0 FROM posts WHERE slug = 'p'`)

	execIn(t, s.state, `INSERT INTO blogs (public_id, user_id, name, title, visibility, renderer_version,
		renderer_fingerprint, rendered_role, render_stamp, created_at, gopher_on)
		SELECT ?, user_id, 'quiet', 'Quiet corner', 'public', ?, '', 'user', '', 1, 0 FROM blogs WHERE name = 'pat'`,
		publicID(t, 7), render.CurrentVersion)
}

// lagrangeMTimes returns the modification time of every file and folder
// under dir, which is nothing where dir does not exist.
func lagrangeMTimes(t *testing.T, dir string) map[string]time.Time {
	t.Helper()
	times := map[string]time.Time{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		times[p] = info.ModTime()
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return times
}

// lagrangeRunning reports whether the user has Lagrange open.
func lagrangeRunning(t *testing.T) bool {
	t.Helper()
	err := exec.CommandContext(t.Context(), "pgrep", "-x", "Lagrange").Run()
	if err == nil {
		return true
	}
	if _, ok := err.(*exec.ExitError); ok { //nolint:errorlint // pgrep's exit status 1 is the plain answer "none"
		return false
	}
	t.Fatalf("pgrep: %v", err)
	return false
}

// TestLagrange reads the site's pages with the Lagrange browser the
// LAGRANGE variable names, and is skipped without it, so that no CI job
// runs it: `just lagrange` runs it on a Mac that has the browser.
func TestLagrange(t *testing.T) {
	bin := os.Getenv("LAGRANGE")
	if bin == "" {
		t.Skip("LAGRANGE is not set: run `just lagrange` on a machine with Lagrange installed")
	}
	testtier.Slow(t)
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	userData := filepath.Join(home, "Library", "Application Support", "fi.skyjake.Lagrange")
	open := lagrangeRunning(t)
	var before map[string]time.Time
	if open {
		t.Log("Lagrange is open, so the check that its own data folder is unchanged is skipped")
	} else {
		before = lagrangeMTimes(t, userData)
	}

	s, port := newGopherSite(t)
	lagrangeSite(t, s)
	v := s.serve(t)

	dump := func(t *testing.T, path string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), lagrangeLimit)
		defer cancel()
		//nolint:gosec // G204, G702: bin is the program the maintainer names in LAGRANGE, and the address and path are the test's own
		cmd := exec.CommandContext(ctx, bin, "-U", t.TempDir(), "--dump", fmt.Sprintf("gopher://127.0.0.1:%d/%s", port, path))
		var out, errs bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errs
		if err := cmd.Run(); err != nil {
			t.Fatalf("lagrange %s: %v\n%s", path, err, errs.String())
		}
		return out.String()
	}
	const moved = "This post has moved. Its new address is:"
	for _, tc := range []struct {
		name, path string
		want       []string
		// absent is text the dump must not hold.
		absent string
	}{
		{"top menu", "1/", []string{"Visit this site on the web", "Search all blogs", "Blogs", "Pat's notes"}, "Quiet corner"},
		{"blog", "1/pat/", []string{"Pat's notes", "At dawn", "Archive", "Tags", "Search this blog", "Read this blog on the web", "About this blog"}, ""},
		{"post in Japanese", "0/pat/nihon", []string{"港で灯台を見ました。"}, ""},
		{"page", "0/pat/about", []string{"Notes from the coast."}, ""},
		{"tags", "1/pat/tags", []string{"Harbour (1)"}, ""},
		{"tag", "1/pat/tag/harbour", []string{"Posts tagged harbour", "Harbour day"}, ""},
		{"archive", "1/pat/archive", []string{"Archive", "At dawn", "Harbour day"}, ""},
		{"search", "7/pat/search%09" + url.PathEscape(indexedWord), []string{"At dawn"}, ""},
		{"caps.txt", "0/caps.txt", []string{"CapsVersion=1", "DefaultEncoding=utf-8"}, ""},
		{"moved post", "0/pat/old-p", []string{moved, fmt.Sprintf("gopher://127.0.0.1:%d/0/pat/p", port)}, ""},
		{"missing post", "0/pat/no-such-post", []string{"There is nothing at this address."}, ""},
		{"opted-out blog", "1/quiet/", []string{"There is nothing at this address."}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := dump(t, tc.path)
			for _, w := range tc.want {
				if !strings.Contains(got, w) {
					t.Errorf("Lagrange dumped %q for %s, want it to hold %q", got, tc.path, w)
				}
			}
			if tc.absent != "" && strings.Contains(got, tc.absent) {
				t.Errorf("Lagrange dumped %q for %s, want it not to hold %q", got, tc.path, tc.absent)
			}
		})
	}
	if code := v.stop(); code != 0 {
		t.Errorf("serve exited %d:\n%s", code, v.stderr.String())
	}

	if open {
		return
	}
	after := lagrangeMTimes(t, userData)
	for p, was := range before {
		if now, ok := after[p]; !ok || !now.Equal(was) {
			t.Errorf("%s changed while Lagrange was dumped pages", p)
		}
	}
	for p := range after {
		if _, ok := before[p]; !ok {
			t.Errorf("%s appeared while Lagrange was dumped pages", p)
		}
	}
}
