// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render_test

import (
	"errors"
	"flag"
	"fmt"
	stdhtml "html"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/pisati-platform/pisati/internal/core/render"
)

// update rewrites the golden files from what Render gives now:
// go test ./internal/core/render -run TestGolden -args -update.
var update = flag.Bool("update", false, "rewrite the golden files from what Render gives now")

// goldenInput returns the Input for golden case name: its name says the
// trust, the font, the direction and whether maths is on.
func goldenInput(t *testing.T, name, text string) (render.Input, render.MathsFunc) {
	t.Helper()
	in := input(t, text, render.TrustSafe)
	if strings.HasSuffix(name, "-rich") {
		in.Trust = render.TrustRich
	}
	var m render.MathsFunc
	if strings.HasPrefix(name, "maths") {
		in.Maths = render.MathsOn
		m = fakeMaths
	}
	switch name {
	case "code-font":
		in.Font = render.FontCode
	case "rtl":
		in.Dir = render.DirRTL
		lang, err := render.ParseLang("fa")
		if err != nil {
			t.Fatalf("ParseLang: %v", err)
		}
		in.Lang = lang
	}
	return in, m
}

// describe writes out as a golden file holds it: what Render found, as
// comments, then the body and, when there is one, the excerpt. The files
// are named .html.golden, not .html, so no formatter rewrites them.
func describe(out render.Output) string {
	var b strings.Builder
	tags := make([]string, 0, len(out.Tags))
	for _, tg := range out.Tags {
		tags = append(tags, tg.Written()+"="+tg.Key())
	}
	mentions := make([]string, 0, len(out.Mentions))
	for _, m := range out.Mentions {
		mentions = append(mentions, m.String())
	}
	origins := func(os []render.Origin) string {
		s := make([]string, 0, len(os))
		for _, o := range os {
			s = append(s, o.String())
		}
		return strings.Join(s, " ")
	}
	fmt.Fprintf(&b, "<!-- display title: %s -->\n", out.DisplayTitle)
	fmt.Fprintf(&b, "<!-- summary: %s -->\n", out.Summary)
	fmt.Fprintf(&b, "<!-- tags: %s -->\n", strings.Join(tags, " "))
	fmt.Fprintf(&b, "<!-- mentions: %s -->\n", strings.Join(mentions, " "))
	fmt.Fprintf(&b, "<!-- needs: maths=%t code=%t styles=%t frames=[%s] media=[%s] -->\n",
		out.Needs.Maths, out.Needs.Code, out.Needs.Styles, origins(out.Needs.Frames), origins(out.Needs.Media))
	fmt.Fprintf(&b, "<!-- signature hidden: %t; maths failed: %d -->\n",
		out.Signature == render.SignatureHidden, out.MathsFailed)
	b.WriteString(out.Body.String())
	if !out.Excerpt.IsZero() {
		b.WriteString("<!-- excerpt -->\n")
		b.WriteString(out.Excerpt.String())
	}
	return b.String()
}

func TestGolden(t *testing.T) {
	r := newRenderer(t)
	golden := os.DirFS(filepath.Join("testdata", "golden"))
	sources, err := filepath.Glob(filepath.Join("testdata", "golden", "*.md"))
	if err != nil {
		t.Fatalf("Glob: %v", err)
	}
	if len(sources) == 0 {
		t.Fatal("no golden cases")
	}
	for _, src := range sources {
		name := strings.TrimSuffix(filepath.Base(src), ".md")
		t.Run(name, func(t *testing.T) {
			text, err := fs.ReadFile(golden, name+".md")
			if err != nil {
				t.Fatalf("ReadFile: %v", err)
			}
			in, m := goldenInput(t, name, string(text))
			out, err := r.Render(in, m)
			if err != nil {
				t.Fatalf("Render: %v", err)
			}
			got := describe(out)
			path := strings.TrimSuffix(src, ".md") + ".html.golden"
			if *update {
				if err := os.WriteFile(path, []byte(got), 0o600); err != nil {
					t.Fatalf("WriteFile: %v", err)
				}
				return
			}
			want, err := fs.ReadFile(golden, name+".html.golden")
			if err != nil {
				t.Fatalf("ReadFile: %v", err)
			}
			if got != string(want) {
				t.Fatalf("%s renders as\n%s\nwant\n%s", name, got, want)
			}
		})
	}
}

// elements returns every element of the fragment h, parsed as the body of
// a post is.
func elements(t testing.TB, h string) []*html.Node {
	t.Helper()
	nodes, err := html.ParseFragment(strings.NewReader(h), &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div})
	if err != nil {
		t.Fatalf("ParseFragment: %v", err)
	}
	var all []*html.Node
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			all = append(all, n)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	for _, n := range nodes {
		walk(n)
	}
	return all
}

// attr returns n's attribute k and whether it has one.
func attr(n *html.Node, k string) (string, bool) {
	for _, a := range n.Attr {
		if a.Key == k {
			return a.Val, true
		}
	}
	return "", false
}

func TestSafeSetRefuses(t *testing.T) {
	r := newRenderer(t)
	for _, tc := range []struct {
		name, text string
		// absent must not be in the output, in any case.
		absent string
	}{
		{"script", "<script>alert(1)</script>", "<script"},
		{"style element", "<style>p{color:red}</style>", "<style"},
		{"form", "<form action=/x>x</form>", "<form"},
		{"input", `<input value="x">`, "<input"},
		{"button", "<button>x</button>", "<button"},
		{"textarea", "<textarea>x</textarea>", "<textarea"},
		{"select", "<select><option>x</option></select>", "<select"},
		{"object", `<object data="x"></object>`, "<object"},
		{"embed", `<embed src="https://e.org/x">`, "<embed"},
		{"base", `<base href="https://e.org/">`, "<base"},
		{"meta", `<meta http-equiv="refresh" content="0">`, "<meta"},
		{"link", `<link rel="stylesheet" href="https://e.org/x.css">`, "<link"},
		{"svg", "<svg><circle r=1></circle></svg>", "<svg"},
		{"math", "<math><mi>x</mi></math>", "<math"},
		{"event handler", `<img src="https://e.org/i.png" onerror="alert(1)">`, "onerror"},
		{"javascript link", `<a href="javascript:alert(1)">x</a>`, "javascript:"},
		{"javascript link in Markdown", `[x](javascript:alert(1))`, "javascript:"},
		{"data image", `<img src="data:image/png;base64,AAAA">`, "data:"},
		{"vbscript link", `<a href="vbscript:x">x</a>`, "vbscript:"},
		{"style attribute", `<p style="color:red">x</p>`, "style="},
		{"frame from another host", `<iframe src="https://example.org/x"></iframe>`, "example.org"},
		{"plain http image", `<img src="http://e.org/i.png">`, "http://e.org"},
		{"target top", `<a href="https://e.org" target="_top">x</a>`, "_top"},
		{"writer's rel", `<a href="https://e.org" rel="me">x</a>`, `"me"`},
		{"sandbox", `<iframe src="https://player.vimeo.com/v" sandbox="allow-forms"></iframe>`, "allow-forms"},
		{"allow", `<iframe src="https://player.vimeo.com/v" allow="camera"></iframe>`, "camera"},
		{"allowfullscreen", `<iframe src="https://player.vimeo.com/v" allowfullscreen></iframe>`, "allowfullscreen"},
		{"referrerpolicy", `<img src="https://e.org/i.png" referrerpolicy="unsafe-url">`, "unsafe-url"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := renderText(t, r, tc.text, render.TrustSafe)
			if containsFold(out.Body.String(), tc.absent) {
				t.Fatalf("%q renders as %q, which holds %q", tc.text, out.Body, tc.absent)
			}
		})
	}
}

func TestRichSetStyles(t *testing.T) {
	r := newRenderer(t)
	for _, tc := range []struct {
		name, text, want string
	}{
		{"colour kept", `<p style="color:red">x</p>`, `<p style="color: red">x</p>`},
		{"background with a URL", `<p style="background:url(x)">x</p>`, `<p>x</p>`},
		{"position dropped", `<p style="color:red;position:fixed">x</p>`, `<p style="color: red">x</p>`},
		{"frame from any https host", `<iframe src="https://example.org/x"></iframe>`, `<iframe src="https://example.org/x" sandbox=`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := renderText(t, r, tc.text, render.TrustRich)
			if !strings.Contains(out.Body.String(), tc.want) {
				t.Fatalf("%q renders as %q, want it to hold %q", tc.text, out.Body, tc.want)
			}
		})
	}
}

func TestFilterStyleBeforeBluemonday(t *testing.T) {
	r := newRenderer(t)
	for _, style := range []string{`color:red\9`, `color:/*x*/red`, `width:expression(1)`} {
		t.Run(style, func(t *testing.T) {
			out := renderText(t, r, `<p style="`+style+`">x</p>`, render.TrustRich)
			if strings.Contains(out.Body.String(), "style=") {
				t.Fatalf("style %q renders as %q", style, out.Body)
			}
			if got := render.FilterStyleForTest(style); got != "" {
				t.Fatalf("the style filter keeps %q of %q", got, style)
			}
		})
	}
}

func TestFilterStyle(t *testing.T) {
	for _, tc := range []struct {
		in, want string
	}{
		{"color:red", "color:red"},
		{"COLOR: Red ; margin : 0 auto", "color:Red;margin:0 auto"},
		{"color:red;position:fixed;z-index:9", "color:red"},
		{"-webkit-color:red", ""},
		{"--x:red", ""},
		{"color:red;color:blue", "color:red;color:blue"},
		{"font:12px/1.5 serif", "font:12px/1.5 serif"},
		{"aspect-ratio:16 / 9", "aspect-ratio:16/9"},
		{"background-color:image-set(x)", ""},
		{"background-color:cross-fade(red, blue)", ""},
		{"color:paint(x)", ""},
		{"width:calc(1px + 2px)", "width:calc(1px + 2px)"},
		{"color:red !important", ""},
		{"display:block}", ""},
		{"", ""},
	} {
		if got := render.FilterStyleForTest(tc.in); got != tc.want {
			t.Errorf("filterStyle(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// approved is the rich set's CSS properties, as the plan lists them.
const approved = "color background-color font font-family font-size font-style font-weight font-variant " +
	"line-height letter-spacing word-spacing text-align text-decoration text-decoration-line " +
	"text-decoration-color text-decoration-style text-decoration-thickness text-transform text-indent " +
	"white-space vertical-align margin margin-top margin-right margin-bottom margin-left margin-inline " +
	"margin-block padding padding-top padding-right padding-bottom padding-left padding-inline " +
	"padding-block border border-width border-style border-color border-radius width max-width " +
	"min-width height max-height min-height display float clear opacity list-style-type columns " +
	"column-count column-gap gap aspect-ratio object-fit writing-mode"

func TestRichPropertiesMatchThePlan(t *testing.T) {
	want := strings.Fields(approved)
	slices.Sort(want)
	if got := render.RichPropertiesForTest(); !slices.Equal(got, want) {
		t.Fatalf("RichProperties() = %v, want %v", got, want)
	}
}

func TestEveryRichPropertySurvives(t *testing.T) {
	r := newRenderer(t)
	values := map[string]string{
		"color": "red", "background-color": "#fff", "font": "12px serif", "font-family": "serif",
		"font-size": "12px", "font-style": "italic", "font-weight": "bold", "font-variant": "small-caps",
		"line-height": "1.5", "letter-spacing": "1px", "word-spacing": "1px", "text-align": "center",
		"text-decoration": "underline", "text-decoration-line": "underline", "text-decoration-color": "red",
		"text-decoration-style": "wavy", "text-decoration-thickness": "2px", "text-transform": "uppercase",
		"text-indent": "1em", "white-space": "pre", "vertical-align": "middle", "margin": "0 auto",
		"margin-top": "1px", "margin-right": "1px", "margin-bottom": "1px", "margin-left": "1px",
		"margin-inline": "1px 2px", "margin-block": "1px", "padding": "1px", "padding-top": "1px",
		"padding-right": "1px", "padding-bottom": "1px", "padding-left": "1px", "padding-inline": "1px",
		"padding-block": "1px 2px", "border": "1px solid red", "border-width": "1px", "border-style": "solid",
		"border-color": "red", "border-radius": "4px", "width": "10px", "max-width": "10px",
		"min-width": "10px", "height": "10px", "max-height": "10px", "min-height": "10px",
		"display": "block", "float": "left", "clear": "both", "opacity": "0.5",
		"list-style-type": "square", "columns": "2", "column-count": "2", "column-gap": "1em",
		"gap": "1em 2em", "aspect-ratio": "16 / 9", "object-fit": "cover", "writing-mode": "vertical-rl",
	}
	for p := range strings.FieldsSeq(approved) {
		v, ok := values[p]
		if !ok {
			t.Fatalf("no value for %s", p)
		}
		out := renderText(t, r, `<p style="`+p+`:`+v+`">x</p>`, render.TrustRich)
		if !strings.Contains(out.Body.String(), `style="`+p+`: `) {
			t.Errorf("%s: %s renders as %q", p, v, out.Body)
		}
	}
}

func TestLinksRel(t *testing.T) {
	r := newRenderer(t)
	text := "[a](https://e.org) <a href=\"https://e.org/b\">b</a> [c](/c) " +
		"<a href=\"https://e.org/d\" target=\"_blank\">d</a> #tag"
	for _, tc := range []struct {
		name    string
		tr      render.Trust
		wantUGC bool
	}{
		{"safe", render.TrustSafe, true},
		{"rich", render.TrustRich, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := renderText(t, r, text, tc.tr)
			links := 0
			for _, n := range elements(t, out.Body.String()) {
				if n.Data != "a" {
					continue
				}
				if _, ok := attr(n, "href"); !ok {
					continue
				}
				links++
				rel, _ := attr(n, "rel")
				hasUGC := strings.Contains(rel, "ugc") && strings.Contains(rel, "nofollow")
				if hasUGC != tc.wantUGC {
					t.Errorf("link %v has rel %q", n.Attr, rel)
				}
				if target, _ := attr(n, "target"); target == "_blank" && !strings.Contains(rel, "noopener") {
					t.Errorf("link %v opens a new window without noopener", n.Attr)
				}
			}
			if links != 5 {
				t.Fatalf("%d links in %q, want 5", links, out.Body)
			}
		})
	}
}

func TestImagesAndFrames(t *testing.T) {
	r := newRenderer(t)
	text := `![a](https://e.org/a.png) <img src="https://e.org/b.png"> ` + "\n\n" +
		`<iframe src="https://player.vimeo.com/video/1"></iframe>` + "\n\n" +
		`<iframe src="https://www.youtube-nocookie.com/embed/x" sandbox="allow-top-navigation"></iframe>`
	for _, tr := range []render.Trust{render.TrustSafe, render.TrustRich} {
		t.Run(tr.String(), func(t *testing.T) {
			out := renderText(t, r, text, tr)
			var images, frames int
			for _, n := range elements(t, out.Body.String()) {
				switch n.Data {
				case "img":
					images++
					if v, _ := attr(n, "referrerpolicy"); v != "no-referrer" {
						t.Errorf("image %v has referrerpolicy %q", n.Attr, v)
					}
				case "iframe":
					frames++
					if v, _ := attr(n, "sandbox"); v != "allow-scripts allow-same-origin allow-popups allow-popups-to-escape-sandbox" {
						t.Errorf("frame %v has sandbox %q", n.Attr, v)
					}
					if v, _ := attr(n, "allow"); v != "fullscreen; picture-in-picture; encrypted-media" {
						t.Errorf("frame %v has allow %q", n.Attr, v)
					}
				}
			}
			if images != 2 || frames != 2 {
				t.Fatalf("%d images and %d frames in %q, want 2 and 2", images, frames, out.Body)
			}
		})
	}
}

func TestIDsPrefixed(t *testing.T) {
	r := newRenderer(t)
	p := prefix(t)
	text := "# Heading\n\n<p id=\"main\">a</p>\n\n[x](#main) [y](/a#b) note[^1]\n\n[^1]: one"
	out := renderText(t, r, text, render.TrustSafe).Body.String()
	for _, want := range []string{
		`id="` + p + `heading"`, `id="` + p + `main"`, `href="#` + p + `main"`, `href="/a#b"`,
		`id="` + p + `fnref:1"`, `href="#` + p + `fn:1"`, `id="` + p + `fn:1"`, `href="#` + p + `fnref:1"`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("%q does not hold %q", out, want)
		}
	}
}

func TestNeeds(t *testing.T) {
	r := newRenderer(t)
	t.Run("maths", func(t *testing.T) {
		if out := renderMaths(t, r, "a $x$ b"); !out.Needs.Maths {
			t.Fatal("drawn maths does not need maths")
		}
		if out := renderMaths(t, r, "a $fail$ b"); out.Needs.Maths {
			t.Fatal("maths not drawn needs maths")
		}
		if out := renderText(t, r, "a $x$ b", render.TrustSafe); out.Needs.Maths {
			t.Fatal("maths off needs maths")
		}
	})
	t.Run("styles", func(t *testing.T) {
		if out := renderText(t, r, `<p style="color:red">x</p>`, render.TrustRich); !out.Needs.Styles {
			t.Fatal("a kept style does not need styles")
		}
		if out := renderText(t, r, `<p style="color:red">x</p>`, render.TrustSafe); out.Needs.Styles {
			t.Fatal("a dropped style needs styles")
		}
	})
	t.Run("code", func(t *testing.T) {
		if out := renderText(t, r, "```go\nfunc main() {}\n```\n", render.TrustSafe); !out.Needs.Code {
			t.Fatal("a highlighted block does not need code")
		}
		for _, text := range []string{"```\nplain\n```\n", "```no-such-language\nx\n```\n", "```math\nx\n```\n"} {
			if out := renderText(t, r, text, render.TrustSafe); out.Needs.Code {
				t.Fatalf("%q needs code", text)
			}
		}
		if out := renderMaths(t, r, "```math\nx\n```\n"); out.Needs.Code {
			t.Fatal("a maths fence needs code")
		}
		if out := renderText(t, r, `<pre class="chroma"><code>x</code></pre>`, render.TrustSafe); out.Needs.Code {
			t.Fatal("a writer's own chroma class needs code")
		}
	})
	embeds := `<iframe src="https://player.vimeo.com/video/1"></iframe>` + "\n\n" +
		`<iframe src="https://PLAYER.vimeo.com/video/2"></iframe>` + "\n\n" +
		`<video src="https://w.soundcloud.com/a.mp4"></video>` + "\n\n" +
		`<audio><source src="https://open.spotify.com/a.ogg"></audio>` + "\n\n" +
		`<iframe src="https://example.org/x"></iframe>` + "\n\n" +
		`<video src="https://media.example.org:8443/v.mp4"></video>`
	origins := func(os []render.Origin) []string {
		s := make([]string, 0, len(os))
		for _, o := range os {
			s = append(s, o.String())
		}
		return s
	}
	t.Run("safe embeds", func(t *testing.T) {
		out := renderText(t, r, embeds, render.TrustSafe)
		if got, want := origins(out.Needs.Frames), []string{"https://player.vimeo.com"}; !slices.Equal(got, want) {
			t.Errorf("frames %v, want %v", got, want)
		}
		if got, want := origins(out.Needs.Media), []string{"https://open.spotify.com", "https://w.soundcloud.com"}; !slices.Equal(got, want) {
			t.Errorf("media %v, want %v", got, want)
		}
	})
	t.Run("rich embeds", func(t *testing.T) {
		out := renderText(t, r, embeds, render.TrustRich)
		if got, want := origins(out.Needs.Frames), []string{"https://example.org", "https://player.vimeo.com"}; !slices.Equal(got, want) {
			t.Errorf("frames %v, want %v", got, want)
		}
		want := []string{"https://media.example.org:8443", "https://open.spotify.com", "https://w.soundcloud.com"}
		if got := origins(out.Needs.Media); !slices.Equal(got, want) {
			t.Errorf("media %v, want %v", got, want)
		}
	})
}

func TestRenderRefuses(t *testing.T) {
	r := newRenderer(t)
	long := input(t, strings.Repeat("a", render.MaxTextBytes+1), render.TrustSafe)
	if _, err := r.Render(long, nil); !errors.Is(err, render.ErrTextTooLong) {
		t.Fatalf("Render of %d bytes: %v, want ErrTextTooLong", render.MaxTextBytes+1, err)
	}
	most := input(t, strings.Repeat("a", render.MaxTextBytes), render.TrustSafe)
	if _, err := r.Render(most, nil); err != nil {
		t.Fatalf("Render of %d bytes: %v", render.MaxTextBytes, err)
	}
	on := input(t, "$x$", render.TrustSafe)
	on.Maths = render.MathsOn
	if _, err := r.Render(on, nil); !errors.Is(err, render.ErrNoMaths) {
		t.Fatalf("Render with maths on and no Maths: %v, want ErrNoMaths", err)
	}
	for _, deep := range []string{strings.Repeat(">", 600) + "x", strings.Repeat("<div>", 600)} {
		if _, err := r.Render(input(t, deep, render.TrustSafe), nil); !errors.Is(err, render.ErrTooDeep) {
			t.Fatalf("Render of %q…: %v, want ErrTooDeep", deep[:10], err)
		}
		if _, err := r.RenderLine(strings.Repeat("<b>", 600), basePath(t), render.TrustSafe); !errors.Is(err, render.ErrTooDeep) {
			t.Fatalf("RenderLine of nested elements: %v, want ErrTooDeep", err)
		}
	}
	if _, err := r.Render(input(t, strings.Repeat(">", 400)+"x", render.TrustSafe), nil); err != nil {
		t.Fatalf("Render of 400 quotes: %v", err)
	}
	if _, err := r.Render(on, render.MathsFunc(nil)); !errors.Is(err, render.ErrNoMaths) {
		t.Fatalf("Render with maths on and a nil MathsFunc: %v, want ErrNoMaths", err)
	}
	plain, err := render.New(render.Config{Clock: time.Now})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if _, err := plain.Render(on, render.MathsFunc(fakeMaths)); !errors.Is(err, render.ErrNoMaths) {
		t.Fatalf("Render with maths on and no parser: %v, want ErrNoMaths", err)
	}
}

func TestRenderLine(t *testing.T) {
	r := newRenderer(t)
	for _, tc := range []struct {
		name, text, want string
		tr               render.Trust
	}{
		{"inline Markdown", "a *b* [c](https://e.org)", `a <em>b</em> <a href="https://e.org" rel="ugc nofollow">c</a>`, render.TrustSafe},
		{"heading marker stays text", "# a", "# a", render.TrustSafe},
		{"list marker stays text", "- a", "- a", render.TrustSafe},
		{"block HTML dropped", "<div>a</div><p>b</p>", "ab", render.TrustSafe},
		{"rich link", "[c](https://e.org)", `<a href="https://e.org">c</a>`, render.TrustRich},
		{"rich style", `<span style="color:red">a</span>`, `<span style="color: red">a</span>`, render.TrustRich},
		{"no frame", `<iframe src="https://e.org/"></iframe>`, ``, render.TrustRich},
		{"two lines", "a\nb", "a\nb", render.TrustSafe},
		{"two paragraphs", "a\n\nb", "a\nb", render.TrustSafe},
		{"hashtag", "#go", `<a class="hashtag" href="/mira/tag/go">#go</a>`, render.TrustRich},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := r.RenderLine(tc.text, basePath(t), tc.tr)
			if err != nil {
				t.Fatalf("RenderLine: %v", err)
			}
			if got.String() != tc.want {
				t.Fatalf("RenderLine(%q) = %q, want %q", tc.text, got, tc.want)
			}
		})
	}
	if _, err := r.RenderLine(strings.Repeat("a", render.MaxTextBytes+1), basePath(t), render.TrustSafe); !errors.Is(err, render.ErrTextTooLong) {
		t.Fatalf("RenderLine of a long text: %v, want ErrTextTooLong", err)
	}
}

// TestLineText: the plain text of a line of inline Markdown, for a page's
// description, holds its words without their markup, a link's text
// without its address, on one tidy line.
func TestLineText(t *testing.T) {
	r := newRenderer(t)
	for _, tc := range []struct{ name, text, want string }{
		{"plain", "Notes on rain.", "Notes on rain."},
		{"emphasis", "a *b* **c** `d`", "a b c d"},
		{"link", "see [the docs](https://e.org/docs)", "see the docs"},
		{"hashtag stays", "#go and #rust", "#go and #rust"},
		{"raw HTML dropped", "a <b>b</b> <script>x</script>", "a b x"},
		{"two lines", "a\nb", "a b"},
		{"white space", "  a \t b  ", "a b"},
		{"bidi override dropped", "a\u202eb", "ab"},
		{"empty", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := r.LineText(tc.text)
			if err != nil {
				t.Fatalf("LineText: %v", err)
			}
			if got != tc.want {
				t.Fatalf("LineText(%q) = %q, want %q", tc.text, got, tc.want)
			}
		})
	}
	if _, err := r.LineText(strings.Repeat("a", render.MaxTextBytes+1)); !errors.Is(err, render.ErrTextTooLong) {
		t.Fatalf("LineText of a long text: %v, want ErrTextTooLong", err)
	}
}

func TestRenderIsDeterministic(t *testing.T) {
	r := newRenderer(t)
	text := "# T\n\n#a #b @x@e.org $y$ [^1]\n\n[^1]: n\n\n<iframe src=\"https://player.vimeo.com/v\"></iframe>"
	in := input(t, text, render.TrustRich)
	in.Maths = render.MathsOn
	first, err := r.Render(in, render.MathsFunc(fakeMaths))
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	for range 20 {
		again, err := r.Render(in, render.MathsFunc(fakeMaths))
		if err != nil {
			t.Fatalf("Render: %v", err)
		}
		if describe(again) != describe(first) {
			t.Fatalf("Render gave\n%s\nthen\n%s", describe(first), describe(again))
		}
	}
}

func TestRenderConcurrently(t *testing.T) {
	r := newRenderer(t)
	texts := []string{
		"# a\n\n#x $y$", "<p style=\"color:red\">b</p>", "- [ ] c\n- [x] d", "e[^1]\n\n[^1]: f",
		`<a href="https://e.org" target="_blank">g</a> <iframe src="https://example.org/h"></iframe>`,
	}
	// Every input is made here, before any goroutine starts, so no
	// goroutine calls t.Fatalf.
	var ins []render.Input
	var want []string
	for _, text := range texts {
		for _, tr := range []render.Trust{render.TrustSafe, render.TrustRich} {
			in := input(t, text, tr)
			in.Maths = render.MathsOn
			out, err := r.Render(in, render.MathsFunc(fakeMaths))
			if err != nil {
				t.Fatalf("Render: %v", err)
			}
			ins = append(ins, in)
			want = append(want, describe(out))
		}
	}
	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for g := range 16 {
		wg.Go(func() {
			for i := range 50 {
				k := (g + i) % len(ins)
				out, err := r.Render(ins[k], render.MathsFunc(fakeMaths))
				if err != nil {
					errs <- err
					return
				}
				if describe(out) != want[k] {
					errs <- fmt.Errorf("input %d rendered differently", k)
					return
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

func TestUnknownTrustIsSafe(t *testing.T) {
	r := newRenderer(t)
	text := `<p style="color:red">a</p> [b](https://e.org) <iframe src="https://example.org/x"></iframe>`
	want := renderText(t, r, text, render.TrustSafe)
	got := renderText(t, r, text, render.Trust(9))
	if describe(got) != describe(want) {
		t.Fatalf("an unknown trust renders as\n%s\nnot as the safe set's\n%s", describe(got), describe(want))
	}
	line, err := r.RenderLine(`<span style="color:red">a</span> [b](https://e.org)`, basePath(t), render.Trust(9))
	if err != nil {
		t.Fatalf("RenderLine: %v", err)
	}
	if want := `<span>a</span> <a href="https://e.org" rel="ugc nofollow">b</a>`; line.String() != want {
		t.Fatalf("RenderLine with an unknown trust = %q, want %q", line, want)
	}
}

func TestErrTextTooLongNamesTheLimit(t *testing.T) {
	if want := strconv.Itoa(render.MaxTextBytes); !strings.Contains(render.ErrTextTooLong.Error(), want) {
		t.Fatalf("ErrTextTooLong says %q, not %s", render.ErrTextTooLong, want)
	}
}

func TestModernStyleValues(t *testing.T) {
	r := newRenderer(t)
	for _, tc := range []struct {
		style string
		kept  bool
	}{
		{`font-family:"Times New Roman", serif`, true},
		{`font-family:'A B',Georgia,serif`, true},
		{`font:italic 12px "A B"`, true},
		{`font:bold 1.2em/1.5 "A B", serif`, true},
		{`color:rgb(1 2 3 / 50%)`, true},
		{`color:hsl(250 50% 50%)`, true},
		{`color:oklch(70% 0.1 250)`, true},
		{`background-color:oklch(0.7 0.1 250 / 0.5)`, true},
		{`text-decoration-color:rgb(1 2 3)`, true},
		{`border-color:oklch(70% 0.1 250)`, true},
		{`margin-inline:-1px auto`, true},
		{`padding-inline:-1px`, false},
		{`gap:auto`, false},
		{`width:calc(1px + 2px)`, false},
		{`color:revert`, false},
		{`font-family:"A\"B"`, false},
		{`font:12px url(x)`, false},
		{`color:oklch(70% 0.1 250) red`, false},
	} {
		t.Run(tc.style, func(t *testing.T) {
			out := renderText(t, r, `<p style="`+stdhtml.EscapeString(tc.style)+`">x</p>`, render.TrustRich)
			if got := strings.Contains(out.Body.String(), "style="); got != tc.kept {
				t.Fatalf("%s renders as %q", tc.style, out.Body)
			}
		})
	}
}

// safeElements is the safe set's elements, as the plan lists them: those
// CommonMark, GFM and the pipeline make, the extra ones, and those only
// the embed hosts may fill.
const safeElements = "a blockquote br code del div em h1 h2 h3 h4 h5 h6 hr img li ol p pre span strong sup " +
	"table tbody td th thead tr ul " +
	"abbr b bdi bdo caption cite col colgroup dd details dfn dl dt figcaption figure i ins kbd mark q " +
	"rp rt ruby s samp small sub summary tfoot time u var wbr " +
	"iframe audio video source"

func TestSafeElementsMatchThePlan(t *testing.T) {
	want := strings.Fields(safeElements)
	slices.Sort(want)
	if got := render.SafeElementsForTest(); !slices.Equal(got, want) {
		t.Fatalf("SafeElementsForTest() = %v, want %v", got, want)
	}
}

func TestNoEmbedHostsDropsEveryFrame(t *testing.T) {
	r := newRenderer(t)
	in := input(t, `<iframe src="https://player.vimeo.com/v"></iframe><video src="https://player.vimeo.com/v.mp4"></video>`, render.TrustSafe)
	in.Embeds = render.EmbedHosts{}
	out, err := r.Render(in, nil)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if strings.Contains(out.Body.String(), "iframe") || strings.Contains(out.Body.String(), "vimeo") {
		t.Fatalf("body %q", out.Body)
	}
	if len(out.Needs.Frames) != 0 || len(out.Needs.Media) != 0 {
		t.Fatalf("needs %+v", out.Needs)
	}
}

// TestFrameClassesStripped: a writer's class never names the blog's
// frame or area, whose rules are Pisati's, whatever else it names.
func TestFrameClassesStripped(t *testing.T) {
	r := newRenderer(t)
	for _, tc := range []struct {
		name, text, want string
	}{
		{"area beside another", `<p class="blog-area x">a</p>`, `<p class="x">a</p>`},
		{"frame alone", `<div class="blog-frame">a</div>`, `<div>a</div>`},
		{"both, in capitals", `<div class="BLOG-FRAME y Blog-Area">a</div>`, `<div class="y">a</div>`},
		{"a longer name stays", `<div class="blog-area-x">a</div>`, `<div class="blog-area-x">a</div>`},
	} {
		for _, tr := range []render.Trust{render.TrustSafe, render.TrustRich} {
			t.Run(tc.name+" "+tr.String(), func(t *testing.T) {
				out := renderText(t, r, tc.text, tr)
				if got := strings.TrimSpace(out.Body.String()); got != tc.want {
					t.Errorf("%q renders as %q, want %q", tc.text, got, tc.want)
				}
			})
		}
	}
	got, err := r.RenderLine(`<span class="blog-area blog-frame">a</span>`, basePath(t), render.TrustRich)
	if err != nil || got.String() != "<span>a</span>" {
		t.Errorf("RenderLine of a span of the frame's classes = %q, %v; want <span>a</span>", got, err)
	}
}

// TestCleaningTwiceChangesNothing: an element left with no attribute once
// the balancing pass takes out an empty class, or Pisati's own classes,
// is cleaned the same again, so the output is stable.
func TestCleaningTwiceChangesNothing(t *testing.T) {
	for _, h := range []string{
		`<A ClAss=" ">`,
		`<a class=" ">x</a>`,
		`<a class="blog-area">x</a>`,
		`<span class="BLOG-FRAME">x</span>`,
		`<img class="blog-area" alt="">`,
		`<abbr class=" ">x</abbr>`,
		"<iframe src=https://\v>",
		"<img src=\"https://\u00a0\" alt=\"\">",
		"<img src=\"https://\u2028x\" alt=\"\">",
	} {
		for _, tr := range []render.Trust{render.TrustSafe, render.TrustRich} {
			once := render.CleanForTest(h, tr, render.EmbedHosts{})
			if twice := render.CleanForTest(once, tr, render.EmbedHosts{}); twice != once {
				t.Errorf("%q (%v): cleaning gives %q, then %q", h, tr, once, twice)
			}
		}
	}
}
