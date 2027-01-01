// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package render_test

import (
	"html"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/maths"
)

// newRenderer returns a Renderer that offers maths, with the maths
// library's parser, as the shell builds it.
func newRenderer(t testing.TB) *render.Renderer {
	t.Helper()
	r, err := render.New(render.Config{MathsParser: maths.NewParser(), Clock: time.Now})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return r
}

// postID is the public ID the tests' posts have.
func postID(t testing.TB) account.PublicID {
	t.Helper()
	id, err := account.NewPublicID([16]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16})
	if err != nil {
		t.Fatalf("NewPublicID: %v", err)
	}
	return id
}

// prefix is the ID prefix postID's post has: u-, its first 8
// characters, and a hyphen.
func prefix(t testing.TB) string {
	t.Helper()
	return "u-" + postID(t).String()[:8] + "-"
}

// basePath returns /mira/, the base path the tests' blog has.
func basePath(t testing.TB) render.BasePath {
	t.Helper()
	b, err := render.ParseBasePath("/mira/")
	if err != nil {
		t.Fatalf("ParseBasePath: %v", err)
	}
	return b
}

// input returns an Input for text: a post of the blog at /mira/, by a writer
// of trust tr, with the starter embed hosts and maths off.
func input(t testing.TB, text string, tr render.Trust) render.Input {
	t.Helper()
	hosts, err := render.NewEmbedHosts(render.StarterEmbedHosts())
	if err != nil {
		t.Fatalf("NewEmbedHosts: %v", err)
	}
	return render.Input{
		Text:   text,
		Base:   basePath(t),
		Trust:  tr,
		IDs:    render.NewIDPrefix(postID(t)),
		Embeds: hosts,
	}
}

// fakeMaths draws each span as MathML that holds its TeX, escaped, in an
// mtext: what a real engine might give, made by the test. A span whose
// TeX is "fail" is not drawn.
func fakeMaths(spans []render.MathSpan) []render.MathResult {
	out := make([]render.MathResult, len(spans))
	for i, s := range spans {
		if s.TeX == "fail" {
			continue
		}
		display := "inline"
		if s.Mode == render.MathDisplay {
			display = "block"
		}
		out[i] = render.MathResult{
			MathML: `<math display="` + display + `"><mtext>` + html.EscapeString(s.TeX) + `</mtext></math>`,
			Drawn:  true,
		}
	}
	return out
}

// renderText renders text with tr and maths off, and fails the test on
// an error.
func renderText(t testing.TB, r *render.Renderer, text string, tr render.Trust) render.Output {
	t.Helper()
	out, err := r.Render(input(t, text, tr), nil)
	if err != nil {
		t.Fatalf("Render(%q): %v", text, err)
	}
	return out
}

// renderMaths renders text with maths on, drawn by fakeMaths.
func renderMaths(t testing.TB, r *render.Renderer, text string) render.Output {
	t.Helper()
	in := input(t, text, render.TrustSafe)
	in.Maths = render.MathsOn
	out, err := r.Render(in, render.MathsFunc(fakeMaths))
	if err != nil {
		t.Fatalf("Render(%q): %v", text, err)
	}
	return out
}

// contains reports whether s holds sub, ignoring case.
func containsFold(s, sub string) bool {
	return strings.Contains(strings.ToLower(s), strings.ToLower(sub))
}
