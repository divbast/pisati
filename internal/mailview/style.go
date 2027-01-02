// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mailview

import (
	_ "embed"
	"strings"

	"github.com/pisati-platform/pisati/internal/core/mail"
)

// The colours of highlighted code in HTML mail, which cmd/genchroma
// writes from the styles web/css/code.css is written from: the light
// ones, with each weight, slant and underline, and the dark ones alone.
var (
	//go:embed code-light.css
	codeLight string
	//go:embed code-dark.css
	codeDark string
)

// The system's font stacks, as web/css/tokens.css gives them, so a
// message never names a font a reader lacks or loads one.
const (
	fontSans = `system-ui, -apple-system, "Segoe UI", Roboto, "Noto Sans", "Helvetica Neue", Arial, sans-serif`
	fontMono = `ui-monospace, "SF Mono", "Cascadia Code", "Segoe UI Mono", Menlo, Consolas, ` +
		`"DejaVu Sans Mono", "Liberation Mono", monospace`
)

// textElements are the elements whose text a stylesheet colours, since
// a mail client may not let them inherit the body's colour.
const textElements = "h1,h2,h3,h4,h5,h6,p,li,dt,dd,blockquote,figcaption,td,th,caption"

// stylesheet returns the stylesheet of an HTML message in p's colours, with
// light and dark, the rules of highlighted code in each, "" for a message
// that holds no code:
// rules for douceur's inliner to inline, then one prefers-color-scheme
// block with the dark colours, which the inliner leaves in the head,
// every declaration !important, so it wins over the inlined light ones.
// Every other rule is one the inliner inlines: no pseudo-class or
// pseudo-element and no other at-rule, which it would leave in the head
// too. The inliner copies text-align, vertical-align, float and
// backgrounds into the element's presentational attributes: the body
// gets bgcolor, and table cells get align="start", a value no client
// reads, so their inline text-align: start decides; th would centre
// without it.
func stylesheet(p mail.Palette, light, dark string) string {
	var b strings.Builder
	l, d := p.Light, p.Dark
	rule := func(selector string, declarations ...string) {
		b.WriteString(selector + "{" + strings.Join(declarations, ";") + "}\n")
	}
	inDark := func(selector string, declarations ...string) {
		rule(selector, strings.Join(declarations, " !important;")+" !important")
	}
	rule("html", "color-scheme:light dark")
	rule("body", "margin:0", "padding:0", "background-color:"+l.Canvas, "color:"+l.Text, "font-family:"+fontSans)
	rule("main,footer", "display:block", "max-width:640px", "margin:0 auto", "padding:16px")
	rule(textElements, "font-family:"+fontSans, "color:"+l.Text)
	// A long link, such as a confirmation's, breaks where it must, so it
	// stays inside its paragraph.
	rule("p,li,dt,dd", "word-wrap:break-word")
	rule("p,li,dt,dd,td,th", "font-size:16px", "line-height:1.5")
	rule("p,ul,ol,dl,table,figure", "margin:0 0 16px")
	rule("h1", "font-size:28px", "line-height:1.25", "margin:0 0 16px")
	rule("h2", "font-size:22px", "line-height:1.3", "margin:24px 0 12px")
	rule("h3,h4,h5,h6", "font-size:18px", "line-height:1.35", "margin:24px 0 8px")
	rule("a", "color:"+l.Accent, "text-decoration:underline")
	rule("blockquote", "margin:0 0 16px", "padding:0 0 0 16px", "border-left:3px solid "+l.Rule)
	rule("pre", "margin:0 0 16px", "padding:12px", "border:1px solid "+l.Rule, "font-family:"+fontMono,
		"font-size:14px", "line-height:1.45", "white-space:pre-wrap", "word-wrap:break-word")
	rule("code", "font-family:"+fontMono, "font-size:0.9em")
	rule("pre code", "font-size:inherit")
	rule("td,th", "padding:4px 8px", "border-bottom:1px solid "+l.Rule, "text-align:start")
	rule("hr", "border:0", "border-top:1px solid "+l.Rule, "margin:24px 0")
	rule("img", "max-width:100%", "height:auto")
	rule("footer p", "font-size:14px", "color:"+l.Muted)
	b.WriteString(light)
	b.WriteString("@media (prefers-color-scheme: dark){\n")
	inDark("body", "background-color:"+d.Canvas, "color:"+d.Text)
	inDark(textElements, "color:"+d.Text)
	inDark("a", "color:"+d.Accent)
	inDark("blockquote", "border-left-color:"+d.Rule)
	inDark("pre", "border-color:"+d.Rule)
	inDark("td,th", "border-bottom-color:"+d.Rule)
	inDark("hr", "border-top-color:"+d.Rule)
	inDark("footer p", "color:"+d.Muted)
	b.WriteString(dark)
	b.WriteString("}\n")
	return b.String()
}
