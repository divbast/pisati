// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	tdparse "github.com/tdewolff/parse/v2"
	"github.com/tdewolff/parse/v2/css"
)

// cssDecl is a declaration of one of Pisati's stylesheets: its file, its
// property and value, and the preludes of the blocks around it, the
// outermost first, each with its white space made one space.
type cssDecl struct {
	file, prop, value string
	blocks            []string
}

// pisatiDeclarations returns every declaration in web/css, reading each
// stylesheet's blocks by their braces: what comes before a { opens a
// block, and what ends with ; or } is a declaration. Pisati's own
// stylesheets hold no brace inside a value, so this is exact for them.
func pisatiDeclarations(t *testing.T) []cssDecl {
	t.Helper()
	dir := os.DirFS(filepath.Join("..", "..", "web", "css"))
	files, err := fs.Glob(dir, "*.css")
	if err != nil || len(files) == 0 {
		t.Fatalf("the stylesheets: %v", err)
	}
	var out []cssDecl
	for _, f := range files {
		src, err := fs.ReadFile(dir, f)
		if err != nil {
			t.Fatal(err)
		}
		l := css.NewLexer(tdparse.NewInputBytes(src))
		var stack []string
		var cur strings.Builder
		flush := func() {
			text := strings.Join(strings.Fields(cur.String()), " ")
			cur.Reset()
			if text == "" || strings.HasPrefix(text, "@") {
				return
			}
			prop, value, ok := strings.Cut(text, ":")
			if !ok {
				t.Errorf("%s: %q, inside %q, is neither a block nor a declaration", f, text, stack)
				return
			}
			out = append(out, cssDecl{
				file: f, prop: strings.TrimSpace(prop), value: strings.TrimSpace(value), blocks: slices.Clone(stack),
			})
		}
		for {
			tt, data := l.Next()
			if tt == css.ErrorToken {
				break
			}
			if tt == css.CommentToken {
				continue
			}
			if tt == css.LeftBraceToken {
				stack = append(stack, strings.Join(strings.Fields(cur.String()), " "))
				cur.Reset()
				continue
			}
			if tt == css.SemicolonToken || tt == css.RightBraceToken {
				flush()
				if tt == css.RightBraceToken {
					stack = stack[:len(stack)-1]
				}
				continue
			}
			cur.Write(data)
		}
		if len(stack) != 0 {
			t.Errorf("%s ends inside %q", f, stack)
		}
	}
	return out
}

// TestCustomPropertiesOnlyOnRoot: Pisati's stylesheets set a custom
// property only on :root, or, in the theme, on :root and the blog's area,
// whose accent the blog's CSS file sets; inside those, only under a
// media query. So no class of Pisati's moves a token where a post or a
// blog could take it.
func TestCustomPropertiesOnlyOnRoot(t *testing.T) {
	t.Parallel()

	decls := pisatiDeclarations(t)
	if len(decls) == 0 {
		t.Fatal("no declarations read")
	}
	for _, d := range decls {
		if !strings.HasPrefix(d.prop, "--") {
			continue
		}
		var rules []string
		for _, b := range d.blocks {
			switch {
			case strings.HasPrefix(b, "@layer"), strings.HasPrefix(b, "@media"):
			default:
				rules = append(rules, b)
			}
		}
		roots := []string{":root"}
		if d.file == "theme.css" {
			roots = append(roots, ":root, .blog-area")
		}
		if len(rules) != 1 || !slices.Contains(roots, rules[0]) {
			t.Errorf("%s sets %s inside %q, not on :root or under a media query there", d.file, d.prop, d.blocks)
		}
	}
}

// TestThemeSelectorsSetOnlyTheScheme: a rule chosen by the reader's theme
// (data-theme) or the blog's default scheme (data-scheme) sets
// color-scheme and nothing else.
func TestThemeSelectorsSetOnlyTheScheme(t *testing.T) {
	t.Parallel()

	seen := map[string]bool{}
	for _, d := range pisatiDeclarations(t) {
		for _, b := range d.blocks {
			for _, a := range []string{"[data-theme", "[data-scheme"} {
				if !strings.Contains(b, a) {
					continue
				}
				seen[a] = true
				if d.prop != "color-scheme" {
					t.Errorf("%s: the rule %q sets %s", d.file, b, d.prop)
				}
			}
		}
	}
	for _, a := range []string{"[data-theme", "[data-scheme"} {
		if !seen[a] {
			t.Errorf("no rule of %s found", a)
		}
	}
}

// TestNoViewTransitions: Pisati never opts into cross-document view
// transitions, which would carry a blog's page's look onto the next.
func TestNoViewTransitions(t *testing.T) {
	t.Parallel()

	dir := os.DirFS(filepath.Join("..", "..", "web", "css"))
	files, err := fs.Glob(dir, "*.css")
	if err != nil || len(files) == 0 {
		t.Fatalf("the stylesheets: %v", err)
	}
	for _, f := range files {
		src, err := fs.ReadFile(dir, f)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(strings.ToLower(string(src)), "@view-transition") {
			t.Errorf("%s opts into view transitions", f)
		}
	}
}

// TestPisatiClassesStopAtPosts: every rule of Pisati's components and
// utilities sits inside @scope (:root) to (.post-body), so no writer's
// class takes Pisati's styles.
func TestPisatiClassesStopAtPosts(t *testing.T) {
	t.Parallel()

	n := 0
	for _, d := range pisatiDeclarations(t) {
		if len(d.blocks) == 0 || (d.blocks[0] != "@layer components" && d.blocks[0] != "@layer utilities") {
			continue
		}
		n++
		if len(d.blocks) < 3 || d.blocks[1] != "@scope (:root) to (.post-body)" {
			t.Errorf("%s: %s inside %q is outside @scope (:root) to (.post-body)", d.file, d.prop, d.blocks)
		}
	}
	if n == 0 {
		t.Error("no component or utility rule read")
	}
}

// TestFrameRules: the blog's frame is its own stacking context that
// paints nothing outside itself, Pisati's preview bar sits above it in
// generic fonts alone, and each maths output paints only inside its box.
func TestFrameRules(t *testing.T) {
	t.Parallel()

	want := map[string]map[string]string{
		".blog-frame":  {"position": "relative", "z-index": "0", "contain": "paint"},
		".preview-bar": {"position": "relative", "z-index": "1", "font-family": "system-ui, sans-serif"},
		".math-box":    {"overflow": "clip", "contain": "paint"},
	}
	got := map[string]map[string]string{}
	for _, d := range pisatiDeclarations(t) {
		if len(d.blocks) == 0 {
			continue
		}
		sel := d.blocks[len(d.blocks)-1]
		if _, ok := want[sel]; ok {
			if got[sel] == nil {
				got[sel] = map[string]string{}
			}
			got[sel][d.prop] = d.value
		}
	}
	for sel, props := range want {
		for p, v := range props {
			if got[sel][p] != v {
				t.Errorf("%s { %s: %q }, want %q", sel, p, got[sel][p], v)
			}
		}
	}
	if _, ok := got[".math-box"]["overflow-clip-margin"]; !ok {
		t.Error(".math-box sets no overflow-clip-margin, so a glyph's overhang is cut")
	}
}
