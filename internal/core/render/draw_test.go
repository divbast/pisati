// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render_test

import (
	"errors"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/render"
)

func TestDrawMathsOneExpression(t *testing.T) {
	r := newRenderer(t)
	const inline, display, block = render.FormInline, render.FormInlineDisplay, render.FormBlock
	for _, tc := range []struct {
		tex   string
		form  render.MathsForm
		state render.DrawState
	}{
		{"x^2", inline, render.StateDrawn},
		{"x^2", display, render.StateDrawn},
		{"x^2", block, render.StateDrawn},
		{"a$b", inline, render.StateNotOne},
		{"a\n\nb", inline, render.StateNotOne},
		{" x", inline, render.StateNotOne},
		{"x ", inline, render.StateNotOne},
		{"$x$", inline, render.StateNotOne},
		{"a$$b", display, render.StateNotOne},
		{"  ", display, render.StateNotOne},
		{"a\n\nb", block, render.StateDrawn},
		{"a\n~~~\nb", block, render.StateDrawn},
		{"fail", inline, render.StatePlain},
	} {
		got, err := r.DrawMaths(tc.tex, tc.form, render.MathsFunc(fakeMaths))
		want := render.Drawing{State: tc.state}
		if tc.state == render.StateDrawn {
			mode := render.MathDisplay
			if tc.form == inline {
				mode = render.MathInline
			}
			want.HTML = fakeMaths([]render.MathSpan{{TeX: tc.tex, Mode: mode}})[0].MathML
		}
		if err != nil || got != want {
			t.Errorf("DrawMaths(%q, %d) = %+v, %v, want %+v", tc.tex, tc.form, got, err, want)
		}
	}
}

func TestDrawNeedsMaths(t *testing.T) {
	r := newRenderer(t)
	if _, err := r.DrawMaths("x", render.FormInline, render.MathsFunc(nil)); !errors.Is(err, render.ErrNoMaths) {
		t.Errorf("DrawMaths: %v", err)
	}
	if _, err := r.Document(render.DocumentInput{Draw: true, Maths: render.MathsOn}, nil); !errors.Is(err, render.ErrNoMaths) {
		t.Errorf("Document: %v", err)
	}
}

func TestDrawCode(t *testing.T) {
	r := newRenderer(t)
	for _, code := range []string{"package a\n", "package a\n```\n~~~\nvar x = \"<&\"\n"} {
		body := renderText(t, r, "````go\n"+code+"````\n", render.TrustSafe).Body.String()
		for _, info := range []string{"go", "go x=1"} {
			got := r.DrawCode(info, code)
			if got.State != render.StateDrawn || got.HTML != body {
				t.Errorf("DrawCode(%q, %q) = %+v, want %q", info, code, got, body)
			}
		}
	}
	if got := r.DrawCode("nolang", "a"); got != (render.Drawing{State: render.StatePlain}) {
		t.Errorf("unknown language: %+v", got)
	}
}
