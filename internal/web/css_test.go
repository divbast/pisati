// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	tdparse "github.com/tdewolff/parse/v2"
	"github.com/tdewolff/parse/v2/css"

	"github.com/pisati-platform/pisati/internal/web"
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

// writerScope is the scope every class rule of Pisati's own sits in: from
// the page down to the writer's content, the children of a post's body,
// of the blog's description and of the signature, which it never reaches.
const writerScope = "@scope (:root) to (.post-body > *, .blog-description > *, .post-signature > *)"

// classInSelector finds each class a selector names.
var classInSelector = regexp.MustCompile(`\.(-?[_a-zA-Z][_a-zA-Z0-9-]*)`)

// chromaSelector is the selector of one of code.css's rules: chroma's
// pre, or one of its token classes inside it, which blog CSS is promised
// with chroma's own names.
var chromaSelector = regexp.MustCompile(`^\.chroma(?: \.[a-z0-9]+)?$`)

// writerMayWear reports whether c is a class a writer's element may take
// Pisati's styles with: the classes blog CSS is promised and the width
// classes, which only style text, and the maths classes the render writes.
// chroma's token classes, promised too, are read apart, by chromaSelector.
func writerMayWear(c string) bool {
	switch {
	case slices.Contains(web.PromisedClasses(), c) && c != "blog-area":
		return true
	case strings.HasPrefix(c, "width-"), strings.HasPrefix(c, "m-"), c == "math-box", c == "math-failed":
		return true
	}
	return false
}

// TestPisatiClassesStopAtWriterContent: outside the reset, tokens and
// base layers, every rule that names a class of Pisati's own controls
// sits inside writerScope, so no writer's element takes their styles,
// whether in a post, the blog's description or its signature; only the
// classes writerMayWear allows, and code.css's rules for chroma's classes,
// are outside it.
func TestPisatiClassesStopAtWriterContent(t *testing.T) {
	t.Parallel()

	n := 0
	for _, d := range pisatiDeclarations(t) {
		if len(d.blocks) == 0 {
			continue
		}
		switch d.blocks[0] {
		case "@layer reset", "@layer tokens", "@layer base":
			continue
		}
		var own []string
		for _, b := range d.blocks {
			if strings.HasPrefix(b, "@") || chromaSelector.MatchString(b) {
				continue
			}
			for _, m := range classInSelector.FindAllStringSubmatch(b, -1) {
				if !writerMayWear(m[1]) {
					own = append(own, m[1])
				}
			}
		}
		if len(own) == 0 {
			continue
		}
		n++
		if !slices.Contains(d.blocks, writerScope) {
			t.Errorf("%s: %s inside %q, of the classes %q, is outside %s", d.file, d.prop, d.blocks, own, writerScope)
		}
	}
	if n == 0 {
		t.Error("no rule of Pisati's own classes read")
	}
}

// TestFrameRules: the blog's frame is its own stacking context that
// paints nothing outside itself, Pisati's preview bar sits above it in
// generic fonts alone, and each maths output paints only inside its box,
// with room for a glyph's overhang: a clip-path a little larger than the
// box, which, unlike overflow: clip, keeps an inline box's baseline in
// WebKit. A display box, a scroll box, clips at its own edges, and takes
// the focus, so it has no clip-path, which would cut its focus ring.
func TestFrameRules(t *testing.T) {
	t.Parallel()

	want := map[string]map[string]string{
		".blog-frame":  {"position": "relative", "z-index": "0", "contain": "paint"},
		".preview-bar": {"position": "relative", "z-index": "1", "font-family": "system-ui, sans-serif"},
		".math-box":    {"clip-path": "inset(-0.25em)"},
		`div.math-box, .math-box:has(> math[display="block"])`: {"clip-path": "none"},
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
	if _, ok := got[".math-box"]["overflow"]; ok {
		t.Error(".math-box sets overflow, which moves an inline box's baseline in WebKit")
	}
}
