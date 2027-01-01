// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render_test

import (
	"strings"
	"testing"

	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/pisati-platform/pisati/internal/core/render"
)

// firstMath returns the first math element of the fragment s.
func firstMath(t *testing.T, s string) *xhtml.Node {
	t.Helper()
	body := &xhtml.Node{Type: xhtml.ElementNode, Data: "body", DataAtom: atom.Body}
	nodes, err := xhtml.ParseFragment(strings.NewReader(s), body)
	if err != nil {
		t.Fatalf("ParseFragment(%q) = %v", s, err)
	}
	var find func(*xhtml.Node) *xhtml.Node
	find = func(n *xhtml.Node) *xhtml.Node {
		if n.Type == xhtml.ElementNode && n.Namespace == "math" && n.Data == "math" {
			return n
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if m := find(c); m != nil {
				return m
			}
		}
		return nil
	}
	for _, n := range nodes {
		if m := find(n); m != nil {
			return m
		}
	}
	t.Fatalf("no math element in %q", s)
	return nil
}

// TestMathTeX: a math element gives the text of its first TeX
// annotation, at any depth and in any case of the encoding, or else its
// text without annotations; and whether it is display maths.
func TestMathTeX(t *testing.T) {
	cases := []struct {
		name, in, tex string
		display       bool
	}{
		{
			"inline with an annotation",
			`<math display="inline"><semantics><msup><mi>x</mi><mn>2</mn></msup>` +
				`<annotation encoding="application/x-tex">x^2</annotation></semantics></math>`,
			"x^2", false,
		},
		{
			"display with an annotation",
			`<math display="block"><semantics><mi>y</mi>` +
				`<annotation encoding="Application/X-TeX">\sum y</annotation></semantics></math>`,
			`\sum y`, true,
		},
		{
			"display in upper case",
			`<math display="BLOCK"><mtext>z</mtext></math>`,
			"z", true,
		},
		{
			"no annotation gives the text",
			`<math><mtext>a&lt;b</mtext><mi>c</mi></math>`,
			"a<bc", false,
		},
		{
			"other annotations are left out",
			`<math><semantics><mi>q</mi><annotation encoding="text/plain">nope</annotation>` +
				`<annotation-xml encoding="MathML-Content"><ci>no</ci></annotation-xml></semantics></math>`,
			"q", false,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tex, display := render.MathTeX(firstMath(t, c.in))
			if tex != c.tex || display != c.display {
				t.Errorf("MathTeX = %q, %t; want %q, %t", tex, display, c.tex, c.display)
			}
		})
	}
}
