// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render_test

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tdewolff/parse/v2"
	"github.com/tdewolff/parse/v2/css"

	"github.com/divbast/pisati/internal/core/render"
)

// layered returns rules as RewriteCSS writes them: inside @layer custom.
func layered(rules string) string {
	return "@layer custom{" + rules + "}"
}

// rewrite returns RewriteCSS's text for src at trust tr, failing t on an
// error.
func rewrite(t *testing.T, src string, tr render.Trust) render.BlogCSS {
	t.Helper()
	got, err := render.RewriteCSS(src, tr)
	if err != nil {
		t.Fatalf("RewriteCSS(%q): %v", src, err)
	}
	return got
}

// TestRewriteScopesEverySelector checks that every rule a blog's CSS
// keeps matches only the blog's area or what is inside it.
func TestRewriteScopesEverySelector(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, in, want string }{
		{"a type", "p{color:red}", ".blog-area p{color:red}"},
		{"html", "html{}", ".blog-area{}"},
		{"body", "body{}", ".blog-area{}"},
		{"root", ":root{--a:1}", ".blog-area{--a:1}"},
		{"scope", ":scope{}", ".blog-area{}"},
		{"top-level nesting selector", "&{}", ".blog-area{}"},
		{"upper case and escapes", "HTML{} \\62 ody{}", ".blog-area{}.blog-area{}"},
		{"body then a child", "body>main{}", ".blog-area>main{}"},
		{"html then body then a class", "html body .x{}", ".blog-area .x{}"},
		{"a list", "a, :root b{}", ".blog-area a,.blog-area b{}"},
		{"nesting kept", ".a{&:hover{x:y}}", ".blog-area .a{&:hover{x:y}}"},
		{"a relative nested rule made explicit", ".a{b{x:y}}", ".blog-area .a{& b{x:y}}"},
		{"a nested child rule", ".a{> b{}}", ".blog-area .a{&>b{}}"},
		{"a nested rule after a declaration", ".a{color:red;.b{}}", ".blog-area .a{color:red;& .b{}}"},
		{"nested under an ancestor", ".a{.dark &{}}", ".blog-area .a{.dark &{}}"},
		{"media", "@media (width>=40rem){p{}}", "@media (width>=40rem){.blog-area p{}}"},
		{"media nested in media", "@media print{@media (x){:root{}}}", "@media print{@media (x){.blog-area{}}}"},
		{"container", "@container x (width>1px){p{}}", "@container x (width>1px){.blog-area p{}}"},
		{"supports", "@supports (x:y){p{}}", "@supports (x:y){.blog-area p{}}"},
		{"layer block", "@layer x{p{}}", "@layer x{.blog-area p{}}"},
		{"layer statement", "@layer a,b;", "@layer a,b;"},
		{"starting style", "@starting-style{p{}}", "@starting-style{.blog-area p{}}"},
		{"scope with a root and a limit", "@scope (.x) to (.y){p{}}", "@scope (.blog-area .x) to (.blog-area .y){& p{}}"},
		{"scope with no root", "@scope{p{color:red}}", "@scope (.blog-area){& p{color:red}}"},
		{"scope of the root", "@scope (:root){:scope>p{}}", "@scope (.blog-area){:scope>p{}}"},
		{"scope declarations", "@scope (.x){color:red}", "@scope (.blog-area .x){&{color:red}}"},
		{"has", ":has(.x) p{}", ".blog-area :has(.x) p{}"},
		{"Pisati's own parts", ".preview-bar{display:none}", ".blog-area .preview-bar{display:none}"},
		{"a sibling of html", "html~p{}", ".blog-area html~p{}"},
		{"a sibling of body after html", "html body+p{}", ".blog-area html body+p{}"},
		{"a nested sibling of an inner element", ".a{& ~ p{}}", ".blog-area .a{&~p{}}"},
		{"a nested media rule's declarations", ".a{@media (x){color:red;.b{}}}", ".blog-area .a{@media (x){&{color:red}& .b{}}}"},
		{"a pseudo-element", "p::first-line{}", ".blog-area p::first-line{}"},
		{"comments dropped", "/* a */p/* b */{/* c */color:/* d */red}", ".blog-area p{color:red}"},
		{"white space kept as one space", "p\n\n  em , a  >  b{margin : 1px   2px}", ".blog-area p em,.blog-area a>b{margin:1px 2px}"},
		{"keyframes kept as they are", "@keyframes spin{from{rotate:0}to{rotate:1turn}}", "@keyframes spin{from{rotate:0}to{rotate:1turn}}"},
		{"counter style kept", "@counter-style x{system:cyclic;symbols:a b}", "@counter-style x{system:cyclic;symbols:a b}"},
		{"font palette kept", "@font-palette-values --x{font-family:a}", "@font-palette-values --x{font-family:a}"},
		{"empty rules kept", "p{;;}", ".blog-area p{}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			for _, tr := range []render.Trust{render.TrustSafe, render.TrustRich} {
				if got := rewrite(t, tc.in, tr).Text(); got != layered(tc.want) {
					t.Errorf("RewriteCSS(%q, %v) = %q, want %q", tc.in, tr, got, layered(tc.want))
				}
			}
		})
	}
}

// TestRewriteDropsSelectorsThatLeaveTheArea checks the selectors that
// could match outside the blog's area are removed: a rule keeps the
// others in its list, and goes when none is left.
func TestRewriteDropsSelectorsThatLeaveTheArea(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, in, want string }{
		{"a leading sibling combinator", "+ p{} ~ p{} > p{}", ""},
		{"one item of a list", "+ p, a{}", ".blog-area a{}"},
		{"a sibling of the area itself", "body{& ~ p{}& + p{}}", ".blog-area{}"},
		{"a relative sibling of the area itself", "html{~ p{}}", ".blog-area{}"},
		{"a sibling of the area through nesting", "body{&:hover{& ~ p{}}}", ".blog-area{&:hover{}}"},
		{"a sibling of the area inside a nested media rule", ":root{@media (x){& + p{}}}", ".blog-area{@media (x){}}"},
		{"the parent inside a negation", ".a{:not(&){}}", ".blog-area .a{}"},
		{"the parent inside has", ".a{:has(&){}}", ".blog-area .a{}"},
		{"a nested sibling of the scope's root", "@scope (.x){:scope ~ p{}}", "@scope (.blog-area .x){}"},
		{"the scope's root inside a negation", "@scope (.x){:not(:scope){}}", "@scope (.blog-area .x){}"},
		{"a combinator first with the parent later", ".a{> .b &{}}", ".blog-area .a{}"},
		{"two combinators in a row", "a > > b{}", ""},
		{"a combinator last", "a >{}", ""},
		{"a selector that loads", "a[x=\"url(y)\"]{}", ""},
		{"an empty item", "a,{}", ".blog-area a{}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			want := ""
			if tc.want != "" {
				want = layered(tc.want)
			}
			if got := rewrite(t, tc.in, render.TrustRich).Text(); got != want {
				t.Errorf("RewriteCSS(%q) = %q, want %q", tc.in, got, want)
			}
		})
	}
}

// TestRewriteRemoves checks the at-rules blog CSS loses, wherever they
// are, and that the named rules it keeps are kept as they are.
func TestRewriteRemoves(t *testing.T) {
	t.Parallel()
	for _, in := range []string{
		"@import url(x);",
		"@import \"x\" layer(y);",
		"@charset \"x\";",
		"@namespace x;",
		"@namespace svg url(http://www.w3.org/2000/svg);",
		"@property --x{syntax:'*';inherits:false}",
		"@page{margin:0}",
		"@page :first{color:red}",
		"@keyframes pisati-a{}",
		"@keyframes PISATI-a{}",
		"@keyframes \"pisati-a\"{}",
		"@keyframes pisati\\-a{}",
		"@counter-style pisati-a{system:cyclic}",
		"@font-palette-values --pisati-a{font-family:a}",
		"@-moz-document url-prefix(){p{}}",
		"@-webkit-keyframes x{}",
		"@unknown{}",
		"@unknown x;",
		"@view-transition{navigation:auto}",
		"@position-try --x{top:0}",
		"@font-feature-values a{@swash{x:1}}",
		"@media print{@import x;}",
		"@layer x{@property --a{inherits:true}}",
		"@supports (x:y){@page{}}",
		"p{@import x;}",
		"p{@font-face{font-family:a}}",
		"p{@keyframes a{}}",
		"@font-face{font-family:a;@import x;}",
		"@keyframes a{@import x;}",
	} {
		t.Run(in, func(t *testing.T) {
			t.Parallel()
			got := rewrite(t, in+"q{}", render.TrustRich).Text()
			for _, gone := range []string{"@import", "@charset", "@namespace", "@property", "@page", "pisati", "PISATI", "@-", "@unknown", "@view", "@position", "@font-feature", "@font-face{font-family:a;"} {
				if strings.Contains(got, gone) {
					t.Errorf("RewriteCSS(%q) = %q, holding %s", in, got, gone)
				}
			}
			if !strings.Contains(got, ".blog-area q{}") {
				t.Errorf("RewriteCSS(%q) = %q, without the rule after it", in, got)
			}
		})
	}
	if got, want := rewrite(t, "@keyframes spin{}", render.TrustSafe).Text(), layered("@keyframes spin{}"); got != want {
		t.Errorf("RewriteCSS(@keyframes spin) = %q, want %q", got, want)
	}
	for _, in := range []string{"", " \n", "/* x */", "@import x;", "<!-- -->"} {
		if got := rewrite(t, in, render.TrustRich); !got.IsZero() || got.Text() != "" {
			t.Errorf("RewriteCSS(%q) = %q, want the zero BlogCSS", in, got.Text())
		}
	}
}

// TestRewriteValues checks which declarations each trust keeps.
func TestRewriteValues(t *testing.T) {
	t.Parallel()
	const keep, drop = true, false
	for _, tc := range []struct {
		decl       string
		safe, rich bool
	}{
		{"color:red", keep, keep},
		{"color:red!important", keep, keep},
		{"content:\"\\201C\"", keep, keep},
		{"background:url(https://x/y.png)", drop, keep},
		{"background:url( \"https://x/y.png\" )", drop, keep},
		{"background:URL(https://x/y.png)", drop, keep},
		{"background:url(HTTPS://x/y.png)", drop, keep},
		{"background:url(https://x/y.png),url(https://x/z.png)", drop, keep},
		{"background:url(https://x/y.png),url(x)", drop, drop},
		{"background:URL(x)", drop, drop},
		{"background:u\\72l(x)", drop, drop},
		{"background:u\\72l(https://x/y.png)", drop, drop},
		{"background:\\75 rl(https://x/y.png)", drop, drop},
		{"background:url(http://x)", drop, drop},
		{"background:url(//x)", drop, drop},
		{"background:url(/a)", drop, drop},
		{"background:url(a)", drop, drop},
		{"background:url(data:image/png;base64,AA)", drop, drop},
		{"background:url(\"javascript:alert(1)\")", drop, drop},
		{"background:url(javascript:void)", drop, drop},
		{"background:url(https:x)", drop, drop},
		{"background:url(https:///x)", drop, drop},
		{"background:url(\"https://x\\\\y\")", drop, drop},
		{"background:url(\" https://x\")", drop, drop},
		{"background:url(\"ht\\9tps://x\")", drop, drop},
		{"background:image-set(\"x.png\" 1x)", drop, drop},
		{"background:-webkit-image-set(\"x.png\" 1x)", drop, drop},
		{"background:image-set(url(https://x/y.png) 1x)", drop, drop},
		{"background:image(\"x.png\")", drop, drop},
		{"content:src(\"x\")", drop, drop},
		{"mask:cross-fade(url(x))", drop, drop},
		{"background:element(#x)", drop, drop},
		{"background:paint(x)", drop, drop},
		{"background:\\69 mage-set(\"x.png\" 1x)", drop, drop},
		{"--x:url(https://x/y.png)", drop, keep},
		{"--x:url(x)", drop, drop},
		{"--x:{a:b}", drop, drop},
		{"content:\"url(x)\"", drop, drop},
		{"width:expression(1)", drop, drop},
		{"width:EXPRESSION(1)", drop, drop},
		{"width:e\\78pression(1)", drop, drop},
		{"behavior:url(x)", drop, drop},
		{"behavior:none", drop, drop},
		{"\\62 ehavior:none", drop, drop},
		{"-moz-binding:url(x)", drop, drop},
		{"-moz-binding:none", drop, drop},
		{"width:a\\\n", drop, drop},
		{"color:", drop, drop},
	} {
		t.Run(tc.decl, func(t *testing.T) {
			t.Parallel()
			for _, c := range []struct {
				tr   render.Trust
				kept bool
			}{{render.TrustSafe, tc.safe}, {render.TrustRich, tc.rich}, {render.Trust(9), tc.safe}} {
				got := rewrite(t, "p{"+tc.decl+"}", c.tr).Text()
				want := layered(".blog-area p{}")
				if c.kept {
					want = layered(".blog-area p{" + tc.decl + "}")
				}
				if got != want {
					t.Errorf("RewriteCSS(%q, %v) = %q, want %q", tc.decl, c.tr, got, want)
				}
			}
		})
	}
}

// TestRewriteFontFace checks @font-face: a safe writer's loses its src,
// and a rich writer's keeps one that loads from https.
func TestRewriteFontFace(t *testing.T) {
	t.Parallel()
	const face = "@font-face{font-family:a;src:url(https://f/a.woff2) format(\"woff2\")}"
	safe := rewrite(t, face, render.TrustSafe)
	if got, want := safe.Text(), layered("@font-face{font-family:a}"); got != want || safe.RemoteFonts() {
		t.Errorf("safe: RewriteCSS = %q, %v; want %q, false", got, safe.RemoteFonts(), want)
	}
	rich := rewrite(t, face, render.TrustRich)
	if got, want := rich.Text(), layered(face); got != want || !rich.RemoteFonts() {
		t.Errorf("rich: RewriteCSS = %q, %v; want %q, true", got, rich.RemoteFonts(), want)
	}
	for _, in := range []string{
		"@font-face{font-family:a;src:local(a)}",
		"@font-face{font-family:a;src:url(http://f/a.woff2)}",
		"@media (x{}){@font-face{src:url(https://f/a.woff2)}}",
		"@media print{p{background:url(https://f/a.png)}}",
		"p{src:url(https://f/a.woff2)}",
	} {
		if got := rewrite(t, in, render.TrustRich); got.RemoteFonts() {
			t.Errorf("RewriteCSS(%q).RemoteFonts() = true, want false", in)
		}
	}
	if got := rewrite(t, "@media print{"+face+"}", render.TrustRich); !got.RemoteFonts() {
		t.Error("RemoteFonts() = false for a @font-face inside @media")
	}
}

// TestRewriteRefuses checks CSS that can't be read is refused with the
// line it fails on, and too much CSS is refused, never quoting either.
func TestRewriteRefuses(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, in string
		line     int
	}{
		{"an unclosed block", "p{color:red", 1},
		{"a stray brace", "p{}\n}\n", 2},
		{"an unclosed block on a later line", "a{}\n\np{\ncolor:red", 4},
		{"a declaration with no colon", "p{\ncolor}", 2},
		{"a declaration with no colon before a semicolon", "p{\n\ncolor red;}", 3},
		{"a rule with no block", "p;q{}", 1},
		{"an unclosed parenthesis", "p{color:rgb(1 2 3}", 1},
		{"a stray parenthesis", "p{\ncolor:red)}", 2},
		{"a mismatched bracket", "p{color:a(]}", 1},
		{"a bad string", "p{content:\"a\nb\"}", 1},
		{"a bad url", "p{background:url(a b)}", 1},
		{"an unclosed at-rule", "@media x{p{}", 1},
		{"an at-rule with no end", "@import x", 1},
		{"an unclosed comment", "p{}\n/* x", 2},
		{"a carriage return as a line break", "a{}\r\rb{\rc}", 4},
		{"a form feed as a line break", "a{}\fb{", 2},
		{"a stray brace in a removed at-rule", "@unknown{\n)}", 2},
		{"junk in a font face", "@font-face{\n\na b}", 3},
		{"a nested rule in a font face", "@font-face{a{}}", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := render.RewriteCSS(tc.in, render.TrustRich)
			if !errors.Is(err, render.ErrCSSSyntax) {
				t.Fatalf("RewriteCSS(%q) = %v, want ErrCSSSyntax", tc.in, err)
			}
			se, ok := errors.AsType[*render.CSSSyntaxError](err)
			if !ok || se.Line != tc.line {
				t.Errorf("RewriteCSS(%q) = %v, want line %d", tc.in, err, tc.line)
			}
		})
	}

	long := "p{content:\"" + strings.Repeat("ab", render.MaxCSSBytes) + "\"}"
	if _, err := render.RewriteCSS(long[:render.MaxCSSBytes+1], render.TrustSafe); !errors.Is(err, render.ErrCSSTooLong) {
		t.Errorf("RewriteCSS(%d bytes) = %v, want ErrCSSTooLong", render.MaxCSSBytes+1, err)
	}
	fits := "p{content:\"" + strings.Repeat("x", render.MaxCSSBytes-13) + "\"}"
	if len(fits) != render.MaxCSSBytes {
		t.Fatalf("the fitting CSS is %d bytes", len(fits))
	}
	if _, err := render.RewriteCSS(fits, render.TrustSafe); err != nil {
		t.Errorf("RewriteCSS(%d bytes) = %v, want no error", len(fits), err)
	}

	const secret = "p{content:\"sentinel-text\"\n"
	if _, err := render.RewriteCSS(secret, render.TrustSafe); err == nil || strings.Contains(err.Error(), "sentinel") {
		t.Errorf("RewriteCSS(%q) = %v, want an error that never quotes the CSS", secret, err)
	}
}

// TestRewriteIsStable checks that the same CSS always gives the same
// text.
func TestRewriteIsStable(t *testing.T) {
	t.Parallel()
	const in = "@media print{a,b{color:red;&:hover{x:y}}}@font-face{font-family:a;src:url(https://f/a)}"
	for _, tr := range []render.Trust{render.TrustSafe, render.TrustRich} {
		first := rewrite(t, in, tr)
		for range 3 {
			if again := rewrite(t, in, tr); again != first {
				t.Fatalf("RewriteCSS gave %q, then %q", first.Text(), again.Text())
			}
		}
	}
}

// TestRewriteNormalisesInput checks the bytes a browser reads otherwise
// than they are written: a NUL and bytes that are not UTF-8 become
// U+FFFD, as the browser makes them.
func TestRewriteNormalisesInput(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ in, want string }{
		{"p\x00{}", ".blog-area p\uFFFD{}"},
		{"p\xff{}", ".blog-area p\uFFFD{}"},
		{"p{content:\"\x00\"}", ".blog-area p{content:\"\uFFFD\"}"},
	} {
		if got := rewrite(t, tc.in, render.TrustSafe).Text(); got != layered(tc.want) {
			t.Errorf("RewriteCSS(%q) = %q, want %q", tc.in, got, layered(tc.want))
		}
	}
}

// TestRewriteGolden rewrites each stylesheet in testdata/css for both
// trusts and compares the result with its golden file.
func TestRewriteGolden(t *testing.T) {
	t.Parallel()
	sources, err := filepath.Glob(filepath.Join("testdata", "css", "*.css.in"))
	if err != nil || len(sources) == 0 {
		t.Fatalf("no golden stylesheets: %v", err)
	}
	dir := os.DirFS(filepath.Join("testdata", "css"))
	for _, src := range sources {
		name := strings.TrimSuffix(filepath.Base(src), ".css.in")
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			in, err := fs.ReadFile(dir, name+".css.in")
			if err != nil {
				t.Fatal(err)
			}
			var b strings.Builder
			for _, tr := range []render.Trust{render.TrustSafe, render.TrustRich} {
				got := rewrite(t, string(in), tr)
				b.WriteString("/* " + tr.String() + ", remote fonts: " + map[bool]string{true: "yes", false: "no"}[got.RemoteFonts()] + " */\n")
				b.WriteString(got.Text() + "\n")
			}
			path := filepath.Join("testdata", "css", name+".css.golden")
			if *update {
				if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := fs.ReadFile(dir, name+".css.golden")
			if err != nil {
				t.Fatal(err)
			}
			if b.String() != string(want) {
				t.Errorf("RewriteCSS(%s) =\n%s\nwant\n%s", name, b.String(), want)
			}
		})
	}
}

// TestRewriteDeepNestingIsBounded checks the deepest CSS that fits the
// cap is read in a bounded time and stack.
func TestRewriteDeepNestingIsBounded(t *testing.T) {
	t.Parallel()
	for _, open := range []string{"a{", "a:b{", "--a:b{", "@media x{", "@scope{", "@unknown{", "("} {
		n := render.MaxCSSBytes / (len(open) + 1)
		in := strings.Repeat(open, n) + strings.Repeat("}", n)
		if open == "(" {
			in = "p{x:" + strings.Repeat("(", n-4) + strings.Repeat(")", n-4) + "}"
		}
		if _, err := render.RewriteCSS(in, render.TrustRich); err != nil && !errors.Is(err, render.ErrCSSSyntax) {
			t.Errorf("RewriteCSS(%s nested %d deep) = %v", open, n, err)
		}
	}
}

// cssSeeds are the stylesheets FuzzRewriteCSS starts from: each way out
// of the blog's area the rewriter closes, and the forms of CSS it reads.
var cssSeeds = []string{
	"",
	"p{color:red}",
	"html body>main,:root .x,&,:scope{--a:1}",
	".a{&:hover{x:y}.b &{}> c{}~ d{}:not(&){}}",
	"body{& ~ p{}@media (x){& + p{color:red}}}",
	"@media (width>=40rem){@supports (x:y){@layer a{@container b (width>1px){@starting-style{p{}}}}}}",
	"@layer a,b;@scope (.x) to (.y){p{}:scope~q{}}@scope{color:red}",
	"@import url(x);@charset \"x\";@namespace x;@property --x{}@page{}",
	"@keyframes pisati-a{}@keyframes spin{from{x:url(y)}}@counter-style c{symbols:url(x)}",
	"@font-face{font-family:a;src:url(https://f/a.woff2)}@font-palette-values --p{font-family:a}",
	"p{background:u\\72l(x);x:image-set(\"a\" 1x);y:-moz-binding;behavior:url(x);width:expression(1)}",
	"p{background:url(https://x/y.png);--v:{a:b};content:\"url(\"}",
	"a[x=\"}\"],a:is(:has(&)),b\\{c{}",
	"p{x:\"a\\\n\"}/* x */<!-- -->",
	"p{color:red",
	"p{}\n}\n",
	"@-moz-document url-prefix(){p{}}@unknown{{}}",
}

// FuzzRewriteCSS checks RewriteCSS's invariants on any input: it never
// panics; it returns CSS or one of its errors, with a line inside the
// input; the CSS it returns reads with no error in tdewolff's parser;
// every rule in it matches only inside the blog's area; a safe writer's
// loads no URL; and none holds @import, @property or -moz-binding.
func FuzzRewriteCSS(f *testing.F) {
	for _, s := range cssSeeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, src string) {
		for _, tr := range []render.Trust{render.TrustSafe, render.TrustRich} {
			got, err := render.RewriteCSS(src, tr)
			if err != nil {
				checkRefusal(t, src, err)
				continue
			}
			checkRewritten(t, got.Text(), tr)
		}
	})
}

// checkRefusal fails t unless err is one RewriteCSS may give for src.
func checkRefusal(t *testing.T, src string, err error) {
	t.Helper()
	if errors.Is(err, render.ErrCSSTooLong) {
		if len(src) <= render.MaxCSSBytes {
			t.Fatalf("ErrCSSTooLong for %d bytes", len(src))
		}
		return
	}
	se, ok := errors.AsType[*render.CSSSyntaxError](err)
	if !ok {
		t.Fatalf("RewriteCSS(%q) = %v", src, err)
	}
	lines := 1 + strings.Count(strings.ReplaceAll(src, "\r\n", "\n"), "\n") +
		strings.Count(strings.ReplaceAll(src, "\r\n", ""), "\r") + strings.Count(src, "\f")
	if se.Line < 1 || se.Line > lines {
		t.Fatalf("RewriteCSS(%q): line %d of %d", src, se.Line, lines)
	}
}

// checkRewritten fails t unless out keeps each of RewriteCSS's promises.
func checkRewritten(t *testing.T, out string, tr render.Trust) {
	t.Helper()
	if out == "" {
		return
	}
	const open = "@layer custom{"
	if !strings.HasPrefix(out, open) || !strings.HasSuffix(out, "}") {
		t.Fatalf("output not inside @layer custom: %q", out)
	}
	if tr == render.TrustSafe {
		for _, s := range []string{out, render.UnescapeCSSForTest(out)} {
			if strings.Contains(strings.ToLower(s), "url(") {
				t.Fatalf("safe output loads a URL: %q", out)
			}
		}
	}
	checkSheet(t, out, out[len(open):len(out)-1], sheetTop)
}

// sheetKind is where a stylesheet checkSheet reads sits.
type sheetKind uint8

const (
	// sheetTop is outside every style rule, where a rule's selectors
	// start with the blog's area.
	sheetTop sheetKind = iota
	// sheetNested is inside a style rule, where a rule's selectors hold
	// the nesting selector.
	sheetNested
	// sheetScoped is inside @scope, where they hold it or :scope.
	sheetScoped
	// sheetAsIs is inside a rule kept as it is, such as @keyframes.
	sheetAsIs
)

// unknownToParser are the at-rules tdewolff's parser gives as plain
// tokens, whose blocks checkSheet reads again as a stylesheet.
var unknownToParser = []string{"@container", "@scope", "@starting-style", "@counter-style", "@font-palette-values"}

// checkSheet reads src, part of out, with tdewolff's parser, as a
// stylesheet that sits where kind says, and fails t on an error or a
// rule that breaks a promise.
func checkSheet(t *testing.T, out, src string, kind sheetKind) {
	t.Helper()
	p := css.NewParser(parse.NewInputString(src), false)
	stack := []sheetKind{kind}
	for range len(src) + 2 {
		gt, _, data := p.Next()
		name := strings.ToLower(string(data))
		here := stack[len(stack)-1]
		switch {
		case slices.Contains([]css.GrammarType{css.ErrorGrammar}, gt):
			if p.HasParseError() || !errors.Is(p.Err(), io.EOF) {
				t.Fatalf("output does not parse (%v): %q", p.Err(), out)
			}
			return
		case slices.Contains([]css.GrammarType{css.AtRuleGrammar}, gt):
			if name != "@layer" {
				t.Fatalf("at-rule %s in %q", name, out)
			}
		case slices.Contains([]css.GrammarType{css.BeginAtRuleGrammar}, gt):
			if slices.Contains(unknownToParser, name) {
				checkUnknown(t, out, p, name, here)
				continue
			}
			next := here
			switch name {
			case "@media", "@supports", "@layer":
			case "@keyframes", "@font-face":
				next = sheetAsIs
			default:
				t.Fatalf("at-rule %s in %q", name, out)
			}
			stack = append(stack, next)
		case slices.Contains([]css.GrammarType{css.BeginRulesetGrammar}, gt):
			checkSelectors(t, out, p.Values(), here)
			next := sheetNested
			if here == sheetScoped || here == sheetAsIs {
				next = here
			}
			stack = append(stack, next)
		case slices.Contains([]css.GrammarType{css.EndAtRuleGrammar, css.EndRulesetGrammar}, gt):
			stack = stack[:len(stack)-1]
		case slices.Contains([]css.GrammarType{css.DeclarationGrammar}, gt):
			if n := render.UnescapeCSSForTest(name); n == "-moz-binding" || n == "behavior" {
				t.Fatalf("declaration %s in %q", n, out)
			}
		case slices.Contains([]css.GrammarType{css.CommentGrammar, css.TokenGrammar}, gt):
			t.Fatalf("%v %q in %q", gt, data, out)
		case slices.Contains([]css.GrammarType{css.QualifiedRuleGrammar, css.CustomPropertyGrammar}, gt):
		}
	}
	t.Fatalf("the parser did not end: %q", out)
}

// checkUnknown reads the block of the at-rule name, which tdewolff's
// parser p gives as plain tokens, and checks it as a stylesheet inside
// here.
func checkUnknown(t *testing.T, out string, p *css.Parser, name string, here sheetKind) {
	t.Helper()
	prelude := tokensText(p.Values())
	var b strings.Builder
	for {
		gt, _, data := p.Next()
		if gt == css.EndAtRuleGrammar {
			break
		}
		if gt != css.TokenGrammar {
			t.Fatalf("%v inside %s in %q", gt, name, out)
		}
		b.Write(data)
	}
	switch name {
	case "@scope":
		if !strings.HasPrefix(prelude, "(.blog-area") {
			t.Fatalf("@scope %s in %q", prelude, out)
		}
		checkSheet(t, out, b.String(), sheetScoped)
	case "@counter-style", "@font-palette-values":
		if here != sheetTop {
			t.Fatalf("%s inside a rule in %q", name, out)
		}
		checkDeclarations(t, out, b.String())
	default:
		checkSheet(t, out, b.String(), here)
	}
}

// checkDeclarations reads src, a declaration list in out, with
// tdewolff's parser, and fails t on an error or a declaration no output
// holds.
func checkDeclarations(t *testing.T, out, src string) {
	t.Helper()
	p := css.NewParser(parse.NewInputString(src), true)
	for range len(src) + 2 {
		gt, _, data := p.Next()
		switch {
		case slices.Contains([]css.GrammarType{css.ErrorGrammar}, gt):
			if p.HasParseError() || !errors.Is(p.Err(), io.EOF) {
				t.Fatalf("declarations do not parse (%v): %q", p.Err(), out)
			}
			return
		case slices.Contains([]css.GrammarType{css.DeclarationGrammar}, gt):
			if n := render.UnescapeCSSForTest(string(data)); n == "-moz-binding" || n == "behavior" {
				t.Fatalf("declaration %s in %q", n, out)
			}
		case slices.Contains([]css.GrammarType{css.CustomPropertyGrammar}, gt):
		default:
			t.Fatalf("%v %q in declarations in %q", gt, data, out)
		}
	}
	t.Fatalf("the parser did not end: %q", out)
}

// checkSelectors fails t unless each selector in list, a rule's
// selector list as tdewolff's parser gives it, matches only inside the
// blog's area where kind says.
func checkSelectors(t *testing.T, out string, list []css.Token, kind sheetKind) {
	t.Helper()
	if kind == sheetAsIs {
		return
	}
	var items []string
	var b strings.Builder
	depth := 0
	for _, tk := range list {
		switch {
		case slices.Contains([]css.TokenType{css.LeftParenthesisToken, css.LeftBracketToken, css.FunctionToken}, tk.TokenType):
			depth++
		case slices.Contains([]css.TokenType{css.RightParenthesisToken, css.RightBracketToken}, tk.TokenType):
			depth--
		case slices.Contains([]css.TokenType{css.CommaToken}, tk.TokenType):
			if depth == 0 {
				items = append(items, b.String())
				b.Reset()
				continue
			}
		}
		b.Write(tk.Data)
	}
	items = append(items, b.String())
	for _, s := range items {
		var ok bool
		switch kind {
		case sheetTop:
			rest, found := strings.CutPrefix(s, "."+render.BlogAreaClass)
			ok = found && (rest == "" || rest[0] == ' ' || rest[0] == '>')
		case sheetScoped:
			ok = strings.Contains(s, "&") || strings.Contains(strings.ToLower(s), ":scope")
		case sheetNested:
			ok = strings.Contains(s, "&")
		case sheetAsIs:
			ok = true
		}
		if !ok {
			t.Fatalf("selector %q where %d in %q", s, kind, out)
		}
	}
}

// tokensText joins the tokens' text.
func tokensText(tokens []css.Token) string {
	var b strings.Builder
	for _, tk := range tokens {
		b.Write(tk.Data)
	}
	return b.String()
}

// TestRewriteEdges checks the rarer forms each part of the rewriter
// reads: keyframes, descriptors, @scope's prelude, nested selectors
// tdewolff's parser could not read back, and the column combinator.
func TestRewriteEdges(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ in, want string }{
		{"@keyframes a{#x{}50%,to{opacity:1;}}", "@keyframes a{50%,to{opacity:1}}"},
		{"@keyframes a{@import x;from{}}", "@keyframes a{from{}}"},
		{"@keyframes a{from{background:url(x)}}", "@keyframes a{from{}}"},
		{"@font-face{@import x;font-family:a}", "@font-face{font-family:a}"},
		{"@font-face x{}", ""},
		{"@counter-style a b{}", ""},
		{"@counter-style \"a\"{}", ""},
		{"@counter-style a{symbols:url(x)}", "@counter-style a{}"},
		{"@scope to (.y){p{}}", "@scope (.blog-area) to (.blog-area .y){& p{}}"},
		{"@scope to(.y){p{}}", "@scope (.blog-area) to (.blog-area .y){& p{}}"},
		{"@scope (.x) foo{p{}}", ""},
		{"@scope (.x) to .y{p{}}", ""},
		{"@scope (.x) to{p{}}", ""},
		{"@scope (+ a){p{}}", ""},
		{"@scope (.x) to (+ a){p{}}", ""},
		{"@scope (.x) to (.y) z{p{}}", ""},
		{"@scope (.x){@media (y){p{}color:red}}", "@scope (.blog-area .x){@media (y){& p{}&{color:red}}}"},
		{"@starting-style x{p{}}", ""},
		{".a{*.x &{}*#x &{}#x &{}:root &{}* &{}}", ".blog-area .a{*.x &{}* &{}}"},
		{"a || b{}.a{& || b{}}", ".blog-area a||b{}.blog-area .a{&||b{}}"},
		{"body{& || b{}}", ".blog-area{}"},
		{"p{--x:a{b}c}", ".blog-area p{}"},
		{"a{b:c}d:e{}", ".blog-area a{b:c}.blog-area d:e{}"},
		{"@layer;", ""},
		{"p{color:red;@import x;color:blue}", ".blog-area p{color:red;color:blue}"},
		{"p{@media (x){a:b;@import y;c:d}}", ".blog-area p{@media (x){&{a:b;c:d}}}"},
		{"p{@media (x){@media (y){a:b}}}", ".blog-area p{@media (x){@media (y){&{a:b}}}}"},
		{"p{a:b;@media (x){}c:d}", ".blog-area p{a:b;@media (x){}c:d}"},
	} {
		t.Run(tc.in, func(t *testing.T) {
			t.Parallel()
			want := ""
			if tc.want != "" {
				want = layered(tc.want)
			}
			if got := rewrite(t, tc.in, render.TrustSafe).Text(); got != want {
				t.Errorf("RewriteCSS(%q) = %q, want %q", tc.in, got, want)
			}
		})
	}
	for _, in := range []string{
		"@keyframes a{from;}", "@keyframes a{from{}", "@keyframes a", "@font-face{font-family:a",
		"@scope (.x){p{}", "@media x{@font-face{font-family:a}", "p{a:url('https://x/y\")}",
		"p{a:url(\"https://x/y)}", ".a{b{c{}", "@media x{a{}}}", "@layer a{p{}", "p{a:b",
	} {
		if _, err := render.RewriteCSS(in, render.TrustRich); !errors.Is(err, render.ErrCSSSyntax) {
			t.Errorf("RewriteCSS(%q) = %v, want ErrCSSSyntax", in, err)
		}
	}
}

// TestUnescapeCSS checks escapes are read as CSS Syntax reads them.
func TestUnescapeCSS(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ in, want string }{
		{`plain`, "plain"},
		{`\41 b`, "Ab"},
		{`\41  b`, "A b"},
		{`\41` + "\tb", "Ab"},
		{`\000041b`, "Ab"},
		{`\1234567`, "�7"},
		{`\D800`, "�"},
		{`\110000`, "�"},
		{`\0`, "�"},
		{"a\\\nb", "ab"},
		{`\é`, "é"},
		{`\"`, `"`},
		{`a\`, "a�"},
	} {
		if got := render.UnescapeCSSForTest(tc.in); got != tc.want {
			t.Errorf("unescape(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
