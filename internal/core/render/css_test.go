// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render_test

import (
	"errors"
	"io"
	"io/fs"
	"iter"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tdewolff/parse/v2"
	"github.com/tdewolff/parse/v2/css"

	"github.com/pisati-platform/pisati/internal/core/render"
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
		{"nested under any element", ".a{* &{}}", ".blog-area .a{* &{}}"},
		{"media", "@media (width>=40rem){p{}}", "@media (width>=40rem){.blog-area p{}}"},
		{"media nested in media", "@media print{@media (x){:root{}}}", "@media print{@media (x){.blog-area{}}}"},
		{"container", "@container (width>1px){p{}}", "@container (width>1px){.blog-area p{}}"},
		{"supports", "@supports (x:y){p{}}", "@supports (x:y){.blog-area p{}}"},
		{"layer block", "@layer x{p{}}", "@layer x{.blog-area p{}}"},
		{"layer statement", "@layer a,b;", "@layer a,b;"},
		{"starting style", "@starting-style{p{}}", "@starting-style{.blog-area p{}}"},
		{"scope with a root and a limit", "@scope (.x) to (.y){p{}}", "@scope (.blog-area .x) to (.blog-area .y){& p{}}"},
		{"scope with no root", "@scope{p{color:red}}", "@scope (.blog-area){& p{color:red}}"},
		{"scope of the root", "@scope (:root){:scope>p{}}", "@scope (.blog-area){:scope>p{}}"},
		{"scope declarations", "@scope (.x){color:red}", "@scope (.blog-area .x){&{color:red}}"},
		{"is", ":is(.x) p{}", ".blog-area :is(.x) p{}"},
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
		{"--x:url(https://x/y.png)", drop, drop},
		{"-\\-x:url(https://x/y.png)", drop, drop},
		{"--x:\"url(x)\"", drop, drop},
		{"--x:image-set(\"a\" 1x)", drop, drop},
		{"fill:url(https://x/a.svg#p)", drop, keep},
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
	for _, open := range []string{"a{", "a:b{", "--a:b{", "@media x{", "@scope{", "@unknown{", "(", "a:is(", ":not(", "@container ("} {
		n := render.MaxCSSBytes / (len(open) + 1)
		in := strings.Repeat(open, n) + strings.Repeat("}", n)
		switch open {
		case "(":
			in = "p{x:" + strings.Repeat("(", n-4) + strings.Repeat(")", n-4) + "}"
		case "a:is(", ":not(", "@container (":
			in = strings.Repeat(open, n-1) + strings.Repeat(")", n-1) + "{}"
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
	"@media (width>=40rem){@supports (x:y){@layer a{@container (width>1px){@starting-style{p{}}}}}}",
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
	`p{}:is(html:has(meta[content^="a"]) *){background:url(https://x/a)}`,
	"body{&:has(~ .preview-bar){background:url(https://x/a)}&:nth-child(1 of .preview-bar ~ *){x:y}}",
	"@container style(--x: a){p{background:url(https://x/a)}}:host p::part(x),:where(a b){}",
	":root{&u+a{color:red}}@font-face{font-family:Charter;unicode-range:u+0-7f}@counter-style disc{}",
	".a{html[data-theme=dark] &{background:url(https://x/a)}body.dark &{}.x>&{}&{.x &{}}@media (x){.x &{}}}",
	"@scope (.x){html[data-theme=dark] :scope{}.y &{}}p{background:if(style(--x:a):url(https://x/a))}",
	"body{* ~ &{background:url(https://x/a)}* + &{}* || &{}&:nth-child(2){}&:empty{}}:root{* ~ &{}}html{&{* + &{}}}",
	"@scope{* + :scope{}}@scope (:root){* ~ :scope{}:scope:first-child{}}",
	"p{--u:url(https://x/a);background:light-dark(var(--u),none);--c:light-dark(red,blue);x:var(--u,url(https://x/a))}",
	"body{&:not(:first-child){background:url(https://x/a)}&:is(:nth-child(2)){background:url(https://x/a)}}",
	":root{&:not(:only-child){background:url(https://x/a)}}body{&:where(:last-child){background:url(https://x/a)}}",
	"body{&:not(:first-of-type) p{background:url(https://x/a)}&:-moz-first-node{background:url(https://x/a)}}",
	"@scope{:scope:not(:first-child){background:url(https://x/a)}}",
	"@scope (:root){:scope:is(:last-child) p{background:url(https://x/a)}}",
	"p{fill:light-dark(url(https://x/a),red);stroke:light-dark(red,url(https://x/a))}",
	"p{--u:url(https://x/a);background:var(--color-rule,var(--u))}",
	"p{--u:url(https://x/a);background:var(--color-rule) var(--u)}p{-\\-u:url(https://x/a);--v:image-set(\"a\" 1x)}",
	"p{background:url(https://x/a) var(--color-rule)}",
	"@container pisati-x (width>0){p{background:url(https://x/a)}}",
	"@container scroll-state(stuck:top){p{background:url(https://x/a)}}",
	"@container anchored(fallback:--a){p{background:url(https://x/a)}}",
	"@container (min-width:40rem) and (orientation:landscape){p{}}.a{@container not (aspect-ratio>16/9){color:red}}",
	"p:hover::before,a:not(.x):lang(de),p::-webkit-scrollbar,p:-webkit-any-link,p:is(:nth-child(2n+1)){}",
}

// FuzzRewriteCSS checks RewriteCSS's invariants on any input: it never
// panics; it returns CSS or one of its errors, with a line inside the
// input; the CSS it returns reads with no error in tdewolff's parser;
// every rule in it matches only inside the blog's area, and by nothing
// outside it: its selectors hold only the listed pseudo-classes and
// pseudo-elements, its @container rules ask for a size alone, and no
// custom property, light-dark() or var() goes with a URL; a safe
// writer's loads no URL; and none holds @import, @property or
// -moz-binding.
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
	checkSheet(t, out, out[len(open):len(out)-1], sheetPlace{kind: sheetTop})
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

// sheetPlace is where a stylesheet checkSheet reads sits: its kind, and
// whether the rule around it may match the blog's area itself.
type sheetPlace struct {
	kind sheetKind
	area bool
}

// checkSheet reads src, part of out, with tdewolff's parser, as a
// stylesheet that sits at at, and fails t on an error or a rule that
// breaks a promise.
func checkSheet(t *testing.T, out, src string, at sheetPlace) {
	t.Helper()
	p := css.NewParser(parse.NewInputString(src), false)
	stack := []sheetPlace{at}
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
				next.kind = sheetAsIs
			default:
				t.Fatalf("at-rule %s in %q", name, out)
			}
			stack = append(stack, next)
		case slices.Contains([]css.GrammarType{css.BeginRulesetGrammar}, gt):
			next := sheetPlace{kind: sheetNested, area: checkSelectors(t, out, p.Values(), here)}
			switch here.kind {
			case sheetScoped:
				next = sheetPlace{kind: sheetScoped, area: true}
			case sheetAsIs:
				next = here
			case sheetTop, sheetNested:
			}
			stack = append(stack, next)
		case slices.Contains([]css.GrammarType{css.EndAtRuleGrammar, css.EndRulesetGrammar}, gt):
			stack = stack[:len(stack)-1]
		case slices.Contains([]css.GrammarType{css.DeclarationGrammar}, gt):
			if n := render.UnescapeCSSForTest(name); n == "-moz-binding" || n == "behavior" {
				t.Fatalf("declaration %s in %q", n, out)
			}
			checkValue(t, out, name, p.Values())
		case slices.Contains([]css.GrammarType{css.CustomPropertyGrammar}, gt):
			checkValue(t, out, name, lexValue(tokensText(p.Values())))
		case slices.Contains([]css.GrammarType{css.CommentGrammar, css.TokenGrammar}, gt):
			t.Fatalf("%v %q in %q", gt, data, out)
		case slices.Contains([]css.GrammarType{css.QualifiedRuleGrammar}, gt):
		}
	}
	t.Fatalf("the parser did not end: %q", out)
}

// checkUnknown reads the block of the at-rule name, which tdewolff's
// parser p gives as plain tokens, and checks it as a stylesheet inside
// here.
func checkUnknown(t *testing.T, out string, p *css.Parser, name string, here sheetPlace) {
	t.Helper()
	prelude := p.Values()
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
		if !strings.HasPrefix(tokensText(prelude), "(.blog-area") || readsOutside(prelude) {
			t.Fatalf("@scope %s in %q", tokensText(prelude), out)
		}
		depth := 0
		for i, tk := range prelude {
			if tk.TokenType == css.LeftParenthesisToken && depth == 0 {
				for _, item := range splitTokens(argument(prelude, i)) {
					if stray := strayPseudo(item, pseudoTop); stray != "" {
						t.Fatalf("@scope %s holds %s in %q", tokensText(prelude), stray, out)
					}
				}
			}
			depth += tokenDepth(tk)
		}
		checkSheet(t, out, b.String(), sheetPlace{kind: sheetScoped, area: true})
	case "@counter-style", "@font-palette-values":
		if here.kind != sheetTop {
			t.Fatalf("%s inside a rule in %q", name, out)
		}
		checkDeclarations(t, out, b.String())
	default:
		if slices.ContainsFunc(prelude, func(tk css.Token) bool {
			return tk.TokenType == css.FunctionToken && strings.EqualFold(render.UnescapeCSSForTest(string(tk.Data)), "style(")
		}) {
			t.Fatalf("%s %s in %q", name, tokensText(prelude), out)
		}
		if name == "@container" && !sizeQuery(prelude) {
			t.Fatalf("@container %s asks for more than a size in %q", tokensText(prelude), out)
		}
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
			checkValue(t, out, string(data), p.Values())
		case slices.Contains([]css.GrammarType{css.CustomPropertyGrammar}, gt):
			checkValue(t, out, string(data), lexValue(tokensText(p.Values())))
		default:
			t.Fatalf("%v %q in declarations in %q", gt, data, out)
		}
	}
	t.Fatalf("the parser did not end: %q", out)
}

// checkSelectors fails t unless each selector in list, a rule's
// selector list as tdewolff's parser gives it, matches only inside the
// blog's area at here, and reads nothing outside it. It returns whether
// the rule may match the area itself. It works the selectors out on its
// own, from tdewolff's tokens, rather than trusting the rewriter's.
func checkSelectors(t *testing.T, out string, list []css.Token, here sheetPlace) bool {
	t.Helper()
	if here.kind == sheetAsIs {
		return false
	}
	area := false
	for _, item := range splitTokens(list) {
		text := tokensText(item)
		if readsOutside(item) {
			t.Fatalf("selector %q reads outside the area in %q", text, out)
		}
		if stray := strayPseudo(splitStar(item), pseudoTop); stray != "" {
			t.Fatalf("selector %q holds %s, which no blog CSS may, in %q", text, stray, out)
		}
		switch here.kind {
		case sheetTop:
			rest, found := strings.CutPrefix(text, "."+render.BlogAreaClass)
			if !found || rest != "" && rest[0] != ' ' && rest[0] != '>' {
				t.Fatalf("selector %q outside every rule in %q", text, out)
			}
			area = area || rest == ""
		case sheetNested, sheetScoped:
			area = checkRelative(t, out, item, here) || area
		case sheetAsIs:
		}
	}
	return area
}

// checkRelative fails t unless item, a selector inside a style rule or
// @scope, holds an anchor (&, or :scope inside @scope) outside every
// function, has no compound but * before its first one, and, when the
// parent may be the area, has no +, ~ or || after the compound of its
// last such anchor. It returns whether item may
// match the area itself: its subject is that compound and the parent may.
func checkRelative(t *testing.T, out string, item []css.Token, here sheetPlace) bool {
	t.Helper()
	item = splitStar(item)
	first, last := anchorBounds(item, here)
	if last < 0 {
		t.Fatalf("selector %q has no anchor outside a function in %q", tokensText(item), out)
	}
	// Before the first anchor's compound, only * and combinators: any
	// other compound is matched against ancestors outside the area. When
	// the parent may be the area, only descendant and child ones: a
	// sibling one reaches the area's siblings.
	for _, tk := range item[:first] {
		comb, isComb := combinator(tk)
		if !isComb && (tk.TokenType != css.DelimToken || string(tk.Data) != "*") {
			t.Fatalf("selector %q has a compound before its anchor in %q", tokensText(item), out)
		}
		if here.area && isComb && comb != " " && comb != ">" {
			t.Fatalf("selector %q reaches a sibling of the area before its anchor in %q", tokensText(item), out)
		}
	}
	if here.area && anchorStructural(item, here) {
		t.Fatalf("selector %q tests the area's place among its siblings in %q", tokensText(item), out)
	}
	// The first run of combinators after the anchor's compound decides:
	// a sibling one leaves the anchor's element; a descendant or child
	// one stays inside it; none leaves the subject that compound.
	if sibling, found := siblingAfterAnchor(item, last); found {
		if sibling && here.area {
			t.Fatalf("selector %q reaches a sibling of the area in %q", tokensText(item), out)
		}
		return false
	}
	return here.area
}

// anchorBounds returns the index of the first token of the compound that
// holds item's first anchor outside every function, and the index of its
// last such anchor, or -1 for both when it has none.
func anchorBounds(item []css.Token, here sheetPlace) (first, last int) {
	first, last = -1, -1
	depth, start := 0, 0
	for i, tk := range item {
		anchor := tk.TokenType == css.DelimToken && strings.Contains(string(tk.Data), "&") ||
			here.kind == sheetScoped && tk.TokenType == css.ColonToken && i+1 < len(item) &&
				strings.EqualFold(render.UnescapeCSSForTest(string(item[i+1].Data)), "scope") &&
				(i == 0 || item[i-1].TokenType != css.ColonToken)
		if _, ok := combinator(tk); ok && depth == 0 {
			start = i + 1
		}
		if anchor && depth == 0 {
			if first < 0 {
				first = start
			}
			last = i
		}
		depth += tokenDepth(tk)
	}
	return first, last
}

// siblingAfterAnchor reads the first run of combinators after the token
// last of item, outside every function. found is whether there is one,
// and sibling whether it holds a sibling combinator.
func siblingAfterAnchor(item []css.Token, last int) (sibling, found bool) {
	depth := 0
	for i := last + 1; i < len(item); i++ {
		if _, ok := combinator(item[i]); ok && depth == 0 {
			for ; i < len(item); i++ {
				comb, ok := combinator(item[i])
				if !ok {
					break
				}
				if comb == "+" || comb == "~" || comb == "||" {
					return true, true
				}
			}
			return false, true
		}
		depth += tokenDepth(item[i])
	}
	return false, false
}

// splitStar undoes tdewolff's parser's old-IE hack, which joins a
// nested selector's leading * to the token after it, as in "*~": it
// returns item with that * a token of its own.
func splitStar(item []css.Token) []css.Token {
	if len(item) == 0 || len(item[0].Data) < 2 || item[0].Data[0] != '*' {
		return item
	}
	rest := item[0].Data[1:]
	kind := item[0].TokenType
	if len(rest) == 1 && strings.ContainsAny(string(rest), "&>+~.") {
		kind = css.DelimToken
	}
	return append([]css.Token{{TokenType: css.DelimToken, Data: []byte("*")}, {TokenType: kind, Data: rest}}, item[1:]...)
}

// anchorStructural reports whether a compound of item holding an anchor
// outside every function also holds a pseudo-class that tests the
// element's place among its siblings or in the page, at any depth, as in
// &:not(:first-child). Inside @scope, the :scope that is the anchor is
// not counted.
func anchorStructural(item []css.Token, here sheetPlace) bool {
	names := strings.Fields(pseudoStructural)
	for _, part := range compounds(item) {
		anchored, structural := false, false
		depth := 0
		for j, tk := range part {
			scope := depth == 0 && here.kind == sheetScoped && j > 0 && part[j-1].TokenType == css.ColonToken &&
				(j < 2 || part[j-2].TokenType != css.ColonToken) &&
				strings.EqualFold(render.UnescapeCSSForTest(string(tk.Data)), "scope")
			switch {
			case scope, depth == 0 && tk.TokenType == css.DelimToken && strings.Contains(string(tk.Data), "&"):
				anchored = true
			case j > 0 && part[j-1].TokenType == css.ColonToken &&
				(tk.TokenType == css.IdentToken || tk.TokenType == css.FunctionToken):
				name := ":" + strings.ToLower(render.UnescapeCSSForTest(string(tk.Data)))
				structural = structural || slices.Contains(names, name) || slices.ContainsFunc(
					[]string{":nth-", ":first-child", ":first-of-", ":last-", ":only-"},
					func(p string) bool { return strings.HasPrefix(name, p) })
			}
			depth += tokenDepth(tk)
		}
		if anchored && structural {
			return true
		}
	}
	return false
}

// pseudoPlace is where the selector strayPseudo reads sits.
type pseudoPlace uint8

const (
	// pseudoTop is a selector of a rule, or of @scope's root or limit.
	pseudoTop pseudoPlace = iota
	// pseudoArgument is an argument of :is() and the like.
	pseudoArgument
)

// strayPseudo returns what sel, a selector at place, holds that no blog
// CSS may: a pseudo-class or pseudo-element off the lists above, one
// with an argument not of its kind, a combinator or a pseudo-element
// inside :is() and the like, or a function or parenthesis after no
// colon. It returns "" for none. It reads tdewolff's tokens, on its own.
func strayPseudo(sel []css.Token, place pseudoPlace) string {
	listed := func(list, name string) bool { return slices.Contains(strings.Fields(list), name) }
	for i := 0; i < len(sel); i++ {
		tk := sel[i]
		_, joins := combinator(tk)
		switch {
		case tk.TokenType == css.LeftBracketToken:
			inner := argument(sel, i)
			if slices.ContainsFunc(inner, func(x css.Token) bool { return x.TokenType == css.ColonToken || tokenDepth(x) != 0 }) {
				return "a colon or a block in " + tokensText(inner)
			}
			i += len(inner) + 1
			continue
		case tk.TokenType == css.FunctionToken || tk.TokenType == css.LeftParenthesisToken:
			return string(tk.Data) + " after no colon"
		case joins && place == pseudoArgument:
			return "a combinator inside a function"
		case tk.TokenType != css.ColonToken:
			continue
		case i+1 == len(sel):
			return "a colon with no name"
		}
		next := sel[i+1]
		name := ":" + strings.ToLower(render.UnescapeCSSForTest(string(next.Data)))
		if next.TokenType == css.ColonToken {
			if place != pseudoTop || i+2 >= len(sel) || sel[i+2].TokenType != css.IdentToken ||
				!listed(pseudoElements, "::"+strings.ToLower(render.UnescapeCSSForTest(string(sel[i+2].Data)))) {
				return "a pseudo-element after " + tokensText(sel[:i])
			}
			i += 2
			continue
		}
		if next.TokenType == css.IdentToken {
			if !listed(pseudoStates+" "+pseudoStructural, name) && (place != pseudoTop || !listed(pseudoLegacy, name)) {
				return name
			}
			i++
			continue
		}
		if next.TokenType != css.FunctionToken {
			return "a colon before " + string(next.Data)
		}
		inner := argument(sel, i+1)
		if stray := strayArgument(name, inner); stray != "" {
			return stray
		}
		i += len(inner) + 2
	}
	return ""
}

// strayArgument returns what inner, the argument of the functional
// pseudo-class name, holds that no blog CSS may, or name itself when it
// is off the lists, or "" for none.
func strayArgument(name string, inner []css.Token) string {
	listed := func(list string) bool { return slices.Contains(strings.Fields(list), name) }
	word := func(x css.Token) string { return strings.ToLower(render.UnescapeCSSForTest(string(x.Data))) }
	switch {
	case listed(pseudoLists):
		for _, part := range splitTokens(inner) {
			if stray := strayPseudo(part, pseudoArgument); stray != "" {
				return stray
			}
		}
	case listed(pseudoWords):
		for _, x := range inner {
			if !slices.Contains([]css.TokenType{css.IdentToken, css.StringToken, css.CommaToken, css.WhitespaceToken}, x.TokenType) {
				return name + string(x.Data)
			}
		}
	case listed(pseudoStructural):
		for _, x := range inner {
			switch {
			case slices.Contains([]css.TokenType{css.NumberToken, css.DimensionToken, css.WhitespaceToken}, x.TokenType),
				x.TokenType == css.DelimToken && (string(x.Data) == "+" || string(x.Data) == "-"),
				x.TokenType == css.IdentToken && word(x) != "of":
			default:
				return name + string(x.Data)
			}
		}
	default:
		return name
	}
	return ""
}

// sizeQuery reports whether prelude, a @container rule's as tdewolff's
// parser gives it, asks for the nearest container's size alone: every
// name outside parentheses is and, or or not, and inside them there are
// only the size features, numbers, lengths and comparisons.
func sizeQuery(prelude []css.Token) bool {
	inside := strings.Fields("and or not width height inline-size block-size aspect-ratio orientation min-width " +
		"max-width min-height max-height min-inline-size max-inline-size min-block-size max-block-size " +
		"min-aspect-ratio max-aspect-ratio portrait landscape")
	depth, groups := 0, 0
	for _, tk := range prelude {
		word := strings.ToLower(render.UnescapeCSSForTest(string(tk.Data)))
		is := func(kinds ...css.TokenType) bool { return slices.Contains(kinds, tk.TokenType) }
		switch {
		case is(css.WhitespaceToken, css.RightParenthesisToken):
		case is(css.LeftParenthesisToken):
			groups++
		case is(css.IdentToken):
			if depth == 0 && !slices.Contains([]string{"and", "or", "not"}, word) || !slices.Contains(inside, word) {
				return false
			}
		case is(css.NumberToken, css.DimensionToken, css.ColonToken):
			if depth == 0 {
				return false
			}
		case is(css.DelimToken):
			if depth == 0 || !slices.Contains([]string{"<", ">", "=", "/"}, word) {
				return false
			}
		default:
			return false
		}
		depth += tokenDepth(tk)
	}
	return groups > 0
}

// compounds returns item split at each combinator outside every block.
func compounds(item []css.Token) [][]css.Token {
	var parts [][]css.Token
	start, depth := 0, 0
	for i, tk := range item {
		if _, ok := combinator(tk); ok && depth == 0 {
			parts = append(parts, item[start:i])
			start = i + 1
		}
		depth += tokenDepth(tk)
	}
	return append(parts, item[start:])
}

// checkValue fails t unless value, the tokens of property name's value,
// holds no if() or style(), light-dark() only in a colour property and
// beside no URL, no var() beside a URL or with a fallback that loads
// one, and, in a custom property, no URL and no function that loads.
func checkValue(t *testing.T, out, name string, value []css.Token) {
	t.Helper()
	prop := strings.ToLower(render.UnescapeCSSForTest(name))
	custom := strings.HasPrefix(prop, "--")
	colour := !custom &&
		(prop == "color" || prop == "fill" || prop == "stroke" || strings.HasSuffix(prop, "-color"))
	text := strings.ToLower(render.UnescapeCSSForTest(tokensText(value)))
	loads := strings.Contains(text, "url(")
	if custom {
		for _, f := range []string{"url(", "image(", "image-set(", "cross-fade(", "element(", "src(", "paint("} {
			if strings.Contains(text, f) {
				t.Fatalf("the custom property %s holds %s in %q", prop, f, out)
			}
		}
	}
	for i, tk := range value {
		if tk.TokenType != css.FunctionToken {
			continue
		}
		switch fn := strings.ToLower(render.UnescapeCSSForTest(string(tk.Data))); {
		case fn == "if(" || fn == "style(":
			t.Fatalf("%s in %s in %q", fn, prop, out)
		case fn == "light-dark(" && !colour:
			t.Fatalf("light-dark() in %s in %q", prop, out)
		case fn == "light-dark(" && loads:
			t.Fatalf("light-dark() beside a URL in %s in %q", prop, out)
		case (fn == "var(" || fn == "attr(" || fn == "env(") && loads:
			t.Fatalf("%s beside a URL in %s in %q", fn, prop, out)
		case fn == "var(":
			parts := splitTokens(argument(value, i))
			for _, part := range parts[1:] {
				text := strings.ToLower(render.UnescapeCSSForTest(tokensText(part)))
				for _, f := range []string{"url(", "image(", "image-set(", "cross-fade(", "element(", "src(", "paint("} {
					if strings.Contains(text, f) {
						t.Fatalf("var() falling back to %s in %q", f, out)
					}
				}
			}
		}
	}
}

// lexValue returns s, a custom property's value, as its tokens.
func lexValue(s string) []css.Token {
	l := css.NewLexer(parse.NewInputString(s))
	var toks []css.Token
	for range len(s) + 1 {
		tt, data := l.Next()
		if tt == css.ErrorToken {
			break
		}
		toks = append(toks, css.Token{TokenType: tt, Data: slices.Clone(data)})
	}
	return toks
}

// combinator returns the combinator tk is, and true; or false.
func combinator(tk css.Token) (string, bool) {
	switch {
	case tk.TokenType == css.WhitespaceToken:
		return " ", true
	case tk.TokenType == css.ColumnToken:
		return "||", true
	case tk.TokenType == css.DelimToken && slices.Contains([]string{">", "+", "~"}, string(tk.Data)):
		return string(tk.Data), true
	}
	return "", false
}

// tokenDepth returns how tk changes the nesting of blocks: 1 for an
// opening token, -1 for a closing one, 0 for any other.
func tokenDepth(tk css.Token) int {
	switch {
	case slices.Contains([]css.TokenType{css.LeftParenthesisToken, css.LeftBracketToken, css.FunctionToken}, tk.TokenType):
		return 1
	case slices.Contains([]css.TokenType{css.RightParenthesisToken, css.RightBracketToken}, tk.TokenType):
		return -1
	}
	return 0
}

// splitTokens returns list split at each comma outside every block, each
// part without white space at either end.
func splitTokens(list []css.Token) [][]css.Token {
	var items [][]css.Token
	start, depth := 0, 0
	for i, tk := range list {
		if tk.TokenType == css.CommaToken && depth == 0 {
			items = append(items, trimTokens(list[start:i]))
			start = i + 1
		}
		depth += tokenDepth(tk)
	}
	return append(items, trimTokens(list[start:]))
}

// trimTokens returns list without white space at either end.
func trimTokens(list []css.Token) []css.Token {
	for len(list) > 0 && list[0].TokenType == css.WhitespaceToken {
		list = list[1:]
	}
	for len(list) > 0 && list[len(list)-1].TokenType == css.WhitespaceToken {
		list = list[:len(list)-1]
	}
	return list
}

// readsOutside reports whether item, a selector, holds a condition that
// no kept selector holds, worked out apart from the rewriter: :has(),
// :host, :host-context(), ::part(), :nth-…() with "of", or :is(),
// :where(), :not(), :matches() or :-webkit-any() / :-moz-any() whose
// argument holds a combinator.
func readsOutside(item []css.Token) bool {
	for i, tk := range item {
		name := strings.ToLower(render.UnescapeCSSForTest(string(tk.Data)))
		switch {
		case tk.TokenType == css.IdentToken && name == "host" && i > 0 && item[i-1].TokenType == css.ColonToken:
			return true
		case tk.TokenType != css.FunctionToken:
		case slices.Contains([]string{"has(", "host(", "host-context(", "part("}, name):
			return true
		case strings.HasPrefix(name, "nth-"):
			for _, x := range argument(item, i) {
				if x.TokenType == css.IdentToken && strings.EqualFold(render.UnescapeCSSForTest(string(x.Data)), "of") {
					return true
				}
			}
		case slices.Contains([]string{"is(", "where(", "not(", "matches(", "-webkit-any(", "-moz-any("}, name):
			for _, arg := range splitTokens(argument(item, i)) {
				depth := 0
				for _, x := range arg {
					if _, ok := combinator(x); ok && depth == 0 {
						return true
					}
					depth += tokenDepth(x)
				}
			}
		}
	}
	return false
}

// argument returns the tokens inside the function item[i] opens.
func argument(item []css.Token, i int) []css.Token {
	depth := 0
	for j := i; j < len(item); j++ {
		depth += tokenDepth(item[j])
		if depth == 0 {
			return item[i+1 : j]
		}
	}
	return item[i+1:]
}

// cssDeclarations yields each declaration in src, a stylesheet, as its
// property in lower case and its value, read with tdewolff's lexer: a
// name and a colon, then every token up to the ;, { or } that ends it.
// A nested rule's selector, such as a:hover, is yielded too, up to its
// {, which no caller's property names match.
func cssDeclarations(src string) iter.Seq2[string, string] {
	return func(yield func(string, string) bool) {
		l := css.NewLexer(parse.NewInputString(src))
		var prev []css.Token
		for {
			tt, data := l.Next()
			if tt == css.ErrorToken {
				return
			}
			if tt == css.WhitespaceToken || tt == css.CommentToken {
				continue
			}
			prev = append(prev, css.Token{TokenType: tt, Data: slices.Clone(data)})
			n := len(prev)
			if tt != css.ColonToken || n < 2 ||
				(prev[n-2].TokenType != css.IdentToken && prev[n-2].TokenType != css.CustomPropertyNameToken) {
				continue
			}
			name := strings.ToLower(string(prev[n-2].Data))
			var b strings.Builder
			depth := 0
			for {
				tt, data := l.Next()
				if tt == css.ErrorToken ||
					depth == 0 && (tt == css.SemicolonToken || tt == css.LeftBraceToken || tt == css.RightBraceToken) {
					break
				}
				depth += tokenDepth(css.Token{TokenType: tt})
				b.Write(data)
			}
			if !yield(name, b.String()) {
				return
			}
			prev = prev[:0]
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
		{".a{*.x &{}*#x &{}#x &{}:root &{}* &{}}", ".blog-area .a{* &{}}"},
		{"a || b{}.a{& || b{}}", ".blog-area a||b{}.blog-area .a{&||b{}}"},
		{"body{& || b{}}", ".blog-area{}"},
		{"p{--x:a{b}c}", ".blog-area p{}"},
		{"a{b:c}d:hover{}", ".blog-area a{b:c}.blog-area d:hover{}"},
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

// TestRewriteDropsSelectorsThatReadOutside checks that no writer keeps a
// selector whose condition is matched against elements outside the
// area, even when its subject stays inside: with url(), a rule that
// matches or not by what the page holds outside the area would send
// that to a server.
func TestRewriteDropsSelectorsThatReadOutside(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ in, want string }{
		{`p{}:is(html:has(meta[content^="a"]) *){background:url(https://x/a)}`, ".blog-area p{}"},
		{"body{&:has(~ .preview-bar){background:url(https://x/a)}}", ".blog-area{}"},
		{"body{&:nth-child(1 of .preview-bar ~ *){background:url(https://x/a)}}", ".blog-area{}"},
		{"@container style(--x: a){p{background:url(https://x/a)}}q{}", ".blog-area q{}"},
		{"@container x (width>1px) and style(--x: a){p{}}", ""},
		{"p:has(a){}", ""},
		{"p:HAS(a){}", ""},
		{"p:h\\61s(a){}", ""},
		{"p:nth-child(2 of .x){}", ""},
		{"p:nth-last-child(2 OF .x){}", ""},
		{"p:nth-child(2n+1){}", ".blog-area p:nth-child(2n+1){}"},
		{"p:nth-of-type(2){}", ".blog-area p:nth-of-type(2){}"},
		{":host{}", ""},
		{":host(.x){}", ""},
		{":host-context(.x) p{}", ""},
		{"p::part(x){}", ""},
		{":is(.a .b){}", ""},
		{":where(.a>.b){}", ""},
		{":not(.a + .b){}", ""},
		{":matches(.a ~ .b){}", ""},
		{":-webkit-any(.a .b){}", ""},
		{"p:not(:is(.a .b)){}", ""},
		{":is(.a, .b) p{}", ".blog-area :is(.a, .b) p{}"},
		{":is( .a , .b ){}", ".blog-area :is( .a , .b ){}"},
		{":is(+){}", ""},
		{":is(a >){}", ""},
		{":is(){}", ".blog-area :is(){}"},
		{"p:not(.a){}", ".blog-area p:not(.a){}"},
		{".a{&:not(.b .c){}}", ".blog-area .a{}"},
		{"a,p:has(b){}", ".blog-area a{}"},
		{"@scope (.x:has(.y)){p{}}", ""},
		{"@scope (.x) to (:is(.a .b)){p{}}", ""},
	} {
		t.Run(tc.in, func(t *testing.T) {
			t.Parallel()
			want := ""
			if tc.want != "" {
				want = layered(tc.want)
			}
			for _, tr := range []render.Trust{render.TrustSafe, render.TrustRich} {
				if got := rewrite(t, tc.in, tr).Text(); got != want {
					t.Errorf("RewriteCSS(%q, %v) = %q, want %q", tc.in, tr, got, want)
				}
			}
		})
	}
}

// TestRewriteDropsUnicodeRanges checks that a unicode-range token, which
// a browser now reads as an identifier, a + and more, is kept only in
// @font-face's unicode-range.
func TestRewriteDropsUnicodeRanges(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ in, want string }{
		{":root{&u+a{color:red}}", ".blog-area{}"},
		{"u+a{}", ""},
		{"p{margin:u+1}", ".blog-area p{}"},
		{"@media u+1{p{}}", ""},
		{"@font-face{font-family:a;unicode-range:U+0025-00FF,u+4??}", "@font-face{font-family:a;unicode-range:U+0025-00FF,u+4??}"},
		{"@font-face{font-family:u+1}", ""},
	} {
		want := ""
		if tc.want != "" {
			want = layered(tc.want)
		}
		if got := rewrite(t, tc.in, render.TrustRich).Text(); got != want {
			t.Errorf("RewriteCSS(%q) = %q, want %q", tc.in, got, want)
		}
	}
}

// TestRewriteRefusesPisatiNames checks a writer's @font-face can't take
// the name of a generic family, a CSS-wide keyword or a family Pisati's
// own CSS names, and their @counter-style can't take the name of a
// predefined counter style or a CSS-wide keyword: each would change
// Pisati's own text outside the area.
func TestRewriteRefusesPisatiNames(t *testing.T) {
	t.Parallel()
	for _, family := range []string{
		"serif", "SANS-SERIF", "system-ui", "ui-monospace", "math", "emoji", "inherit", "revert-layer",
		"Charter", "charter", `"SF Mono"`, `'Segoe UI'`, "Segoe UI", "Segoe  UI", `"Noto Serif"`, "Ch\\61 rter", "-apple-system",
	} {
		in := "@font-face{font-family:" + family + ";src:url(https://f/a.woff2)}q{}"
		got := rewrite(t, in, render.TrustRich)
		if got.Text() != layered(".blog-area q{}") || got.RemoteFonts() {
			t.Errorf("RewriteCSS(%q) = %q, %v; want the @font-face removed", in, got.Text(), got.RemoteFonts())
		}
	}
	for _, in := range []string{"@font-face{src:url(https://f/a.woff2)}", "@font-face{font-family:a,b}"} {
		if got := rewrite(t, in, render.TrustRich); !got.IsZero() || got.RemoteFonts() {
			t.Errorf("RewriteCSS(%q) = %q, want it removed", in, got.Text())
		}
	}
	for _, in := range []string{`@font-face{font-family:"My Serif"}`, "@font-face{font-family:Charter2}", "@font-face{font-family:Body Text}"} {
		if got := rewrite(t, in, render.TrustRich).Text(); got != layered(in) {
			t.Errorf("RewriteCSS(%q) = %q, want it kept", in, got)
		}
	}
	for _, name := range []string{"decimal", "DISC", "lower-roman", "upper-alpha", "cjk-decimal", "disclosure-open", "ethiopic-numeric", "none", "inherit", "lower-\\72 oman"} {
		in := "@counter-style " + name + "{system:cyclic;symbols:x}q{}"
		if got := rewrite(t, in, render.TrustRich).Text(); got != layered(".blog-area q{}") {
			t.Errorf("RewriteCSS(%q) = %q, want the @counter-style removed", in, got)
		}
	}
	if in := "@counter-style stars{system:cyclic;symbols:x}"; rewrite(t, in, render.TrustRich).Text() != layered(in) {
		t.Errorf("RewriteCSS(%q) removed it", in)
	}
}

// TestPisatiFontFamiliesMatchCSS checks the families blog CSS can't take
// are exactly those Pisati's own stylesheets name, and the counter
// styles they use are among those it can't take.
func TestPisatiFontFamiliesMatchCSS(t *testing.T) {
	t.Parallel()
	web := os.DirFS(filepath.Join("..", "..", "..", "web", "css"))
	sheets, err := fs.Glob(web, "*.css")
	if err != nil || len(sheets) == 0 {
		t.Fatalf("no stylesheets: %v", err)
	}
	families := map[string]bool{}
	var counters []string
	for _, path := range sheets {
		src, err := fs.ReadFile(web, path)
		if err != nil {
			t.Fatal(err)
		}
		for name, value := range cssDeclarations(string(src)) {
			switch {
			case name == "font-family" || strings.HasPrefix(name, "--font"):
				for f := range strings.SplitSeq(value, ",") {
					f = strings.ToLower(strings.Trim(strings.Join(strings.Fields(f), " "), `"'`))
					if f != "" && !strings.HasPrefix(f, "var(") {
						families[f] = true
					}
				}
			case strings.HasPrefix(name, "list-style") || name == "counter-reset" || name == "counter-increment":
				counters = append(counters, strings.Fields(strings.ToLower(value))...)
			}
		}
	}
	var found []string
	for f := range families {
		found = append(found, f)
	}
	slices.Sort(found)
	if got := render.PisatiFontFamiliesForTest(); !slices.Equal(got, found) {
		t.Errorf("the families blog CSS can't take are\n%q\nbut web/css names\n%q", got, found)
	}
	refused := render.RefusedCounterStylesForTest()
	for _, c := range counters {
		if css.IsIdent([]byte(c)) && !slices.Contains(refused, c) && c != "none" && c != "inside" && c != "outside" {
			t.Errorf("web/css uses the counter style %s, which blog CSS may redefine", c)
		}
	}
}

// TestRewriteDropsAncestorConditions checks that no writer keeps a
// nested or scoped selector with a compound before its first anchor:
// that compound is matched against the anchor's ancestors, which reach
// outside the area, such as html's data-theme, which the reader's theme
// sets.
func TestRewriteDropsAncestorConditions(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ in, want string }{
		{".a{html[data-theme=dark] &{background:url(https://x/a)}}", ".blog-area .a{}"},
		{".a{body.dark &{color:red}}", ".blog-area .a{}"},
		{".a{.x &{}}", ".blog-area .a{}"},
		{".a{.x>&{}}", ".blog-area .a{}"},
		{".a{.x ~ &{}}", ".blog-area .a{}"},
		{"body{html[data-theme=dark]>&{}}", ".blog-area{}"},
		{".a{html:lang(de) &{}}", ".blog-area .a{}"},
		{".a{&{html[data-theme=dark] &{}}}", ".blog-area .a{&{}}"},
		{".a{@media (x){.x &{}}}", ".blog-area .a{@media (x){}}"},
		{"@scope (.x){html[data-theme=dark] :scope{}}", "@scope (.blog-area .x){}"},
		{"@scope (.x){.y &{}}", "@scope (.blog-area .x){}"},
		{"@scope (.x){.y :scope{}}", "@scope (.blog-area .x){}"},
		{".a{.x &,b{}}", ".blog-area .a{& b{}}"},
		{".a{* &{}}", ".blog-area .a{* &{}}"},
		{".a{* > &{}}", ".blog-area .a{*>&{}}"},
		{".a{* 0&{}* #x&{}* :hover&{}* .x&{}}", ".blog-area .a{* .x&{}}"},
		{".a{& .x &{}}", ".blog-area .a{& .x &{}}"},
		{".a{&.x &{}}", ".blog-area .a{&.x &{}}"},
		{"@scope (.x){:scope .y{}& .y{}}", "@scope (.blog-area .x){:scope .y{}& .y{}}"},
	} {
		t.Run(tc.in, func(t *testing.T) {
			t.Parallel()
			for _, tr := range []render.Trust{render.TrustSafe, render.TrustRich} {
				if got := rewrite(t, tc.in, tr).Text(); got != layered(tc.want) {
					t.Errorf("RewriteCSS(%q, %v) = %q, want %q", tc.in, tr, got, layered(tc.want))
				}
			}
		})
	}
}

// TestRewriteDropsConditionalValues checks that no writer keeps a value
// chosen by a condition on the page, which with url() would tell a
// server how the page outside the area is: if(), style(), and
// light-dark() holding a URL, which follows the reader's theme.
func TestRewriteDropsConditionalValues(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		decl string
		rich bool
	}{
		{"background:if(style(--x:a):url(https://x/a))", false},
		{"color:if(style(--x:a):red;else:blue)", false},
		{"color:I\\66(media(print):red)", false},
		{"--x:style(--y)", false},
		{"background:light-dark(url(https://x/a),url(https://x/b))", false},
		{"background:LIGHT-DARK(red,url(https://x/b))", false},
		{"color:light-dark(red,blue)", true},
		{"background:url(\"https://x/gif(a)\")", true},
		{"background:url(https://x/a.gif)", true},
	} {
		want := layered(".blog-area p{}")
		if tc.rich {
			want = layered(".blog-area p{" + tc.decl + "}")
		}
		if got := rewrite(t, "p{"+tc.decl+"}", render.TrustRich).Text(); got != want {
			t.Errorf("RewriteCSS(%q) = %q, want %q", tc.decl, got, want)
		}
	}
}

// TestRewriteDropsSiblingsOfTheArea checks that, under a parent that
// may be the area itself, no nested or scoped selector reaches the
// area's siblings before its anchor, or tests the area's place among
// them, however deep in :not() and the like.
func TestRewriteDropsSiblingsOfTheArea(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ in, want string }{
		{"body{* ~ &{background:url(https://x/a)}}", ".blog-area{}"},
		{"body{* + &{color:red}}", ".blog-area{}"},
		{":root{* ~ &{}}", ".blog-area{}"},
		{"html{&{* + &{}}}", ".blog-area{&{}}"},
		{"body{* || &{}}", ".blog-area{}"},
		{"@scope{* + :scope{}}", "@scope (.blog-area){}"},
		{"@scope (:root){* ~ :scope{}}", "@scope (.blog-area){}"},
		{"body{&:nth-child(2){background:url(https://x/a)}}", ".blog-area{}"},
		{"body{&:first-child{}&:last-of-type{}&:only-child{}&:empty{}&:NTH-LAST-CHILD(1){}}", ".blog-area{}"},
		{"@scope (.x){:scope:first-child{}}", "@scope (.blog-area .x){}"},
		{"body{&:hover{}&.x{}* &{}* > &{}}", ".blog-area{&:hover{}&.x{}* &{}*>&{}}"},
		{".a{* ~ &{}* + &{}&:nth-child(2){}&:first-child{}}", ".blog-area .a{*~&{}*+&{}&:nth-child(2){}&:first-child{}}"},
		{"body{& > p:first-child{}}", ".blog-area{&>p:first-child{}}"},
		{"body{&:not(:first-child){background:url(https://x/a)}}", ".blog-area{}"},
		{"body{&:is(:nth-child(2)){background:url(https://x/a)}}", ".blog-area{}"},
		{":root{&:not(:only-child){background:url(https://x/a)}}", ".blog-area{}"},
		{"body{&:where(:last-child){background:url(https://x/a)}}", ".blog-area{}"},
		{"body{&:not(:first-of-type) p{background:url(https://x/a)}}", ".blog-area{}"},
		{"@scope{:scope:not(:first-child){background:url(https://x/a)}}", "@scope (.blog-area){}"},
		{"@scope (:root){:scope:is(:last-child) p{background:url(https://x/a)}}", "@scope (.blog-area){}"},
		{"body{&:-moz-first-node{background:url(https://x/a)}}", ".blog-area{}"},
		{"body{&:not(:is(:where(:empty))){}&:matches(.x,:NTH-CHILD(2)){}&:not(:f\\69rst-child){}}", ".blog-area{}"},
		{"body{&:root{}&:scope{}&:not(:root){}&:is(:scope){}}", ".blog-area{}"},
		{"@scope (.x){:scope:not(:scope){}:scope:is(:root){}&:not(:last-child){}}", "@scope (.blog-area .x){}"},
		{"body{&:not(.x):hover{}& p:not(:first-child){}&>:is(:last-child){}}", ".blog-area{&:not(.x):hover{}& p:not(:first-child){}&>:is(:last-child){}}"},
		{".a{&:not(:first-child){}&:is(:nth-child(2)) p{}}", ".blog-area .a{&:not(:first-child){}&:is(:nth-child(2)) p{}}"},
		{"p:not(:first-child){}", ".blog-area p:not(:first-child){}"},
		{"@scope (.x){:scope>p:not(:first-child){}}", "@scope (.blog-area .x){:scope>p:not(:first-child){}}"},
	} {
		t.Run(tc.in, func(t *testing.T) {
			t.Parallel()
			for _, tr := range []render.Trust{render.TrustSafe, render.TrustRich} {
				if got := rewrite(t, tc.in, tr).Text(); got != layered(tc.want) {
					t.Errorf("RewriteCSS(%q, %v) = %q, want %q", tc.in, tr, got, layered(tc.want))
				}
			}
		})
	}
}

// TestRewriteLightDarkAndFallbacks checks that light-dark() is kept only
// in a colour property and beside no URL, that var() is kept beside no
// URL, in its fallback or after it, and that no custom property holds
// one for var() to stand for.
func TestRewriteLightDarkAndFallbacks(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		decl string
		rich bool
	}{
		{"background:light-dark(var(--u),none)", false},
		{"--c:light-dark(red,blue)", false},
		{"background:light-dark(red,blue)", false},
		{"color:light-dark(red,blue)", true},
		{"background-color:light-dark(red,blue)", true},
		{"border-top-color:light-dark(red,blue)", true},
		{"outline-color:LIGHT-DARK(red,blue)", true},
		{"fill:light-dark(red,blue)", true},
		{"stroke:light-dark(red,blue)", true},
		{"fill:light-dark(url(https://x/a),red)", false},
		{"stroke:light-dark(red,url(https://x/a))", false},
		{"fill:LIGHT-DARK(red,blue) url(https://x/a)", false},
		{"color:light-dark(red,blue) url(https://x/a)", false},
		{"background:url(https://x/a) var(--color-rule)", false},
		{"background:var(--c,red) url(https://x/a)", false},
		{"background:attr(data-x) url(https://x/a)", false},
		{"background:env(x) url(https://x/a)", false},
		{"content:attr(title)", true},
		{"border-image:url(https://x/a) 30 VAR(--w)", false},
		{"--x:var(--y)", true},
		{"-\\-a-color:light-dark(red,blue)", false},
		{"accent-color:light-dark(red,blue)", true},
		{"background:var(--u,url(https://x/a))", false},
		{"background:var(--u, red, url(https://x/a))", false},
		{"background:var(--u,var(--v,url(https://x/a)))", false},
		{"--x:var(--u,url(https://x/a))", false},
		{"background:var(--u)", true},
		{"background:var(--u,red)", true},
		{"background:url(https://x/a)", true},
	} {
		want := layered(".blog-area p{}")
		if tc.rich {
			want = layered(".blog-area p{" + tc.decl + "}")
		}
		if got := rewrite(t, "p{"+tc.decl+"}", render.TrustRich).Text(); got != want {
			t.Errorf("RewriteCSS(%q) = %q, want %q", tc.decl, got, want)
		}
	}
	for _, tc := range []struct{ in, want string }{
		{"p{--u:url(https://x/a);background:light-dark(var(--u),none)}", ".blog-area p{}"},
		{"p{--u:url(https://x/a);background:var(--color-rule,var(--u))}", ".blog-area p{background:var(--color-rule,var(--u))}"},
		{"p{--u:url(https://x/a);background:var(--color-rule) var(--u)}", ".blog-area p{background:var(--color-rule) var(--u)}"},
		{"@keyframes a{from{--u:url(https://x/a)}}", "@keyframes a{from{}}"},
	} {
		if got := rewrite(t, tc.in, render.TrustRich).Text(); got != layered(tc.want) {
			t.Errorf("RewriteCSS(%q) = %q, want %q", tc.in, got, layered(tc.want))
		}
	}
}

// The pseudo-classes and pseudo-elements blog CSS may hold, as these
// tests and the fuzz target know them, apart from the rewriter's list:
// each as it is written, in lower case, a functional one with its (.
const (
	// pseudoStates test the element's own state.
	pseudoStates = ":hover :active :focus :focus-visible :focus-within :link :visited :any-link :target " +
		":checked :disabled :enabled :required :optional :valid :invalid :in-range :out-of-range " +
		":placeholder-shown :read-only :read-write :default :indeterminate :open"
	// pseudoWords take words: a language, or a direction.
	pseudoWords = ":lang( :dir("
	// pseudoLists take selectors, each with no combinator.
	pseudoLists = ":is( :where( :not( :matches("
	// pseudoStructural test the element's place in the page.
	pseudoStructural = ":nth-child( :nth-last-child( :nth-of-type( :nth-last-of-type( :first-child :last-child " +
		":only-child :first-of-type :last-of-type :only-of-type :empty :root :scope"
	// pseudoElements are the pseudo-elements.
	pseudoElements = "::before ::after ::marker ::placeholder ::selection ::first-line ::first-letter ::backdrop " +
		"::file-selector-button"
	// pseudoLegacy are the pseudo-elements CSS 2 wrote with one colon.
	pseudoLegacy = ":before :after :first-line :first-letter"
	// pseudoAll is every one of them.
	pseudoAll = pseudoStates + " " + pseudoWords + " " + pseudoLists + " " + pseudoStructural + " " +
		pseudoElements + " " + pseudoLegacy
)

// TestAllowedPseudos checks the rewriter's list of pseudo-classes and
// pseudo-elements is exactly the one above.
func TestAllowedPseudos(t *testing.T) {
	t.Parallel()
	want := strings.Fields(pseudoAll)
	slices.Sort(want)
	if got := render.AllowedPseudosForTest(); !slices.Equal(got, want) {
		t.Errorf("blog CSS may hold\n%q\nwant\n%q", got, want)
	}
}

// TestRewriteKeepsOnlyListedPseudos checks that a selector keeps a
// pseudo-class or pseudo-element only when it is on the list, and that
// one with any other, a vendor's own among them, is removed.
func TestRewriteKeepsOnlyListedPseudos(t *testing.T) {
	t.Parallel()
	arguments := map[string]string{
		":lang(": "de", ":dir(": "rtl", ":is(": ".a,:hover", ":where(": ":focus", ":not(": ".a", ":matches(": "a",
		":nth-child(": "2n+1", ":nth-last-child(": "-n + 3", ":nth-of-type(": "odd", ":nth-last-of-type(": "2",
	}
	for pseudo := range strings.FieldsSeq(pseudoAll) {
		sel := "p" + pseudo
		if strings.HasSuffix(pseudo, "(") {
			arg, ok := arguments[pseudo]
			if !ok {
				t.Fatalf("no argument to test %s with", pseudo)
			}
			sel += arg + ")"
		}
		for _, in := range []string{sel + "{}", strings.ToUpper(sel[:len("p"+pseudo)]) + sel[len("p"+pseudo):] + "{}"} {
			if got, want := rewrite(t, in, render.TrustSafe).Text(), layered(".blog-area "+in); got != want {
				t.Errorf("RewriteCSS(%q) = %q, want %q", in, got, want)
			}
		}
	}
	for _, tc := range []struct{ in, want string }{
		{"p:h\\6fver{}", ".blog-area p:h\\6fver{}"},
		{"p:hover::before,a:not(.x):lang(\"de-*\", fr){}", ".blog-area p:hover::before,.blog-area a:not(.x):lang(\"de-*\", fr){}"},
		{"p:not(:is(:hover,:where(.a:focus))){}", ".blog-area p:not(:is(:hover,:where(.a:focus))){}"},
		{"a[href$=\":x\"]:visited{}", ".blog-area a[href$=\":x\"]:visited{}"},
		{".a{&:hover::after{}&:is(.b,:focus){}}", ".blog-area .a{&:hover::after{}&:is(.b,:focus){}}"},
		{"a,p:-moz-first-node{}", ".blog-area a{}"},
		{".a{&:-moz-first-node{}b:-moz-last-node{}}", ".blog-area .a{}"},
		{"@scope (.x:-moz-first-node){p{}}", ""},
		{"@scope (.x) to (.y:current){p{}}", ""},
		{"@scope (.x){p:-moz-first-node{}:scope:fullscreen{}}", "@scope (.blog-area .x){}"},
	} {
		want := ""
		if tc.want != "" {
			want = layered(tc.want)
		}
		if got := rewrite(t, tc.in, render.TrustSafe).Text(); got != want {
			t.Errorf("RewriteCSS(%q) = %q, want %q", tc.in, got, want)
		}
	}
	for _, sel := range []string{
		"p:-moz-first-node", "p:-moz-last-node", "p:-moz-only-whitespace", "p:-webkit-any-link", "p:-moz-any(.a)",
		"p:-webkit-any(.a)", "p:-webkit-autofill", "p::-webkit-scrollbar", "p::-moz-selection", "p::-webkit-input-placeholder",
		"p:has(a)", "p:host", "p:host(.a)", "p:host-context(.a)", "p:current", "p:past", "p:future", "p:playing",
		"p:fullscreen", "p:modal", "p:popover-open", "p:defined", "p:autofill", "p:user-invalid", "p:state(x)",
		"p:local-link", "p:target-within", "p:blank", "p:nth-col(2)", "p:first", "p:last-node", "p:unknown",
		"p::part(x)", "p::slotted(a)", "p::highlight(x)", "p::view-transition", "p::view-transition-old(x)", "p::cue",
		"p::target-text", "p::spelling-error", "p::details-content", "p::scroll-marker", "p::unknown",
		"p::before(x)", "p:before(x)", "p:hover(x)", "p:lang", "p:not", "p:nth-child", "p:is(::before)", "p:not(:before)",
		"p:not(:-moz-first-node)", "p:is(.a,:where(:not(:current)))", "p:is(:has(a))", "p:lang(var(--x))", "p:lang(de(x))",
		"p:dir(1)", "p:nth-child(2 of .x)", "p:nth-child(var(--x))", "p:nth-child(2n+1, 3)", "p:nth-of-type(\"2\")",
		"p: hover", "p:::before", "p::", "p:", "p:hover:", "p::before::unknown", "p:is(.a .b)", "p:is(.a>.b)", "p:not(+ a)",
		"p:is(a,b c)", "p:where(.a||.b)", "p is(.a)", "p(.a)", "p:is((.a))", "p[x=(a)]", "p[x:hover]",
	} {
		for _, in := range []string{sel + "{}", "a{" + sel + "{}}", "body{&" + sel[1:] + "{}}", "@scope (.x){" + sel + "{}}", "@scope (" + sel + "){a{}}"} {
			got := rewrite(t, in+"q{}", render.TrustRich).Text()
			if strings.Contains(got, sel[1:]) || !strings.HasSuffix(got, ".blog-area q{}}") {
				t.Errorf("RewriteCSS(%q) = %q, want the selector removed", in, got)
			}
		}
	}
}

// TestRewriteContainerQueries checks that @container keeps a query of
// the nearest container's size alone: one that names a container, or
// asks for its style, its scroll state or its anchoring, is removed.
func TestRewriteContainerQueries(t *testing.T) {
	t.Parallel()
	for _, prelude := range []string{
		"(width>1px)", "(min-width:40rem)", "(max-height:10em)", "(inline-size>=30em)", "(block-size<=10em)",
		"(aspect-ratio>16/9)", "(min-aspect-ratio:1/1)", "(orientation:landscape)", "(ORIENTATION:Portrait)", "(width)",
		"(10em<width<=20em)", "not (height<10em)", "(width>1px) and (height>1px)", "(width>1px) or (orientation:portrait)",
		"((width>1px) and (height>1px)) or (not (inline-size>2em))", "(w\\69 dth>1px)",
	} {
		in := "@container " + prelude + "{p{color:red}}"
		if got, want := rewrite(t, in, render.TrustSafe).Text(), layered("@container "+prelude+"{.blog-area p{color:red}}"); got != want {
			t.Errorf("RewriteCSS(%q) = %q, want %q", in, got, want)
		}
		in = ".a{@container " + prelude + "{color:red}}"
		if got, want := rewrite(t, in, render.TrustSafe).Text(), layered(".blog-area .a{@container "+prelude+"{&{color:red}}}"); got != want {
			t.Errorf("RewriteCSS(%q) = %q, want %q", in, got, want)
		}
	}
	for _, prelude := range []string{
		"pisati-x (width>0)", "x (width>1px)", "sidebar", "scroll-state(stuck:top)", "anchored(fallback:--a)",
		"style(--x:a)", "(width>1px) and style(--x:a)", "(width>1px) and scroll-state(snapped:x)", "x scroll-state(stuck:top)",
		"(--x:a)", "(scroll-state:x)", "(color:red)", "(width>var(--x))", "(width>calc(1px + 1em))", "(width>1px),(height>1px)",
		"(width>50%)", "width>1px", "not", "", "(width>1px) x", "none (width>1px)", "(width>1px) and x (height>1px)",
		"[width>1px]", "(width:\"1px\")", "(width>1px) and (pisati-x)",
	} {
		for _, in := range []string{
			"@container " + prelude + "{p{background:url(https://x/a)}}q{}",
			"@media print{@container " + prelude + "{p{}}}q{}",
			"q{@container " + prelude + "{color:red}}",
		} {
			got := rewrite(t, in, render.TrustRich).Text()
			if strings.Contains(strings.ToLower(got), "@container") || !strings.Contains(got, ".blog-area q{") {
				t.Errorf("RewriteCSS(%q) = %q, want the @container removed", in, got)
			}
		}
	}
}
