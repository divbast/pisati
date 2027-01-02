// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app_test

import (
	"errors"
	"maps"
	"reflect"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/core/richdoc"
	"github.com/pisati-platform/pisati/internal/maths"
	"github.com/pisati-platform/pisati/internal/testtier"
)

func TestEditorDocument(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	s := w.sess(t, alice)
	id := alice.blog.PublicID
	// An empty Go fence gets the drawing wrapper without running lexer matches.
	const body = "$x$\n\n```go\n```"
	d, err := w.posts.EditorDocument(t.Context(), s, id, body, render.FontSerif)
	if err != nil || d.Maths || len(d.Doc.Blocks) != 2 {
		t.Fatalf("document with maths off = %+v, %v", d, err)
	}
	plain, ok := d.Doc.Blocks[0].(richdoc.Paragraph).Inlines[0].(richdoc.Text)
	if !ok || plain.Text != "$x$" {
		t.Errorf("maths with switch off = %+v, want literal text", d.Doc.Blocks[0])
	}
	code, ok := d.Doc.Blocks[1].(richdoc.CodeBlock)
	if !ok || !strings.Contains(code.HTML, `class="chroma"`) {
		t.Errorf("code with maths off = %+v, want a drawing", d.Doc.Blocks[1])
	}
	exec(t, w.s, `UPDATE blogs SET maths = 1 WHERE public_id = ?`, id.String())
	d, err = w.posts.EditorDocument(t.Context(), s, id, "$x$", render.FontSerif)
	if err != nil || !d.Maths || len(d.Doc.Blocks) != 1 {
		t.Fatalf("document with maths on = %+v, %v", d, err)
	}
	drawn, ok := d.Doc.Blocks[0].(richdoc.Paragraph).Inlines[0].(richdoc.Maths)
	if !ok || drawn.HTML == "" {
		t.Errorf("maths with switch on = %+v, want a drawing", d.Doc.Blocks[0])
	}
}

func TestEditorForAnotherBlog(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	s := w.sess(t, w.writer(t, "alice", account.RoleUser))
	other := w.writer(t, "bob", account.RoleUser).blog.PublicID
	absent := newPublicID(t)
	for name, call := range map[string]func(account.PublicID) error{
		"document": func(id account.PublicID) error {
			_, err := w.posts.EditorDocument(t.Context(), s, id, "text", render.FontSerif)
			return err
		},
		"kept": func(id account.PublicID) error {
			_, err := w.posts.EditorKept(t.Context(), s, id, "text", "text", render.FontSerif)
			return err
		},
		"draw": func(id account.PublicID) error {
			_, err := w.posts.EditorDraw(t.Context(), s, id, app.EditorDraw{Kind: app.DrawCode})
			return err
		},
	} {
		foreign, missing := call(other), call(absent)
		if _, ok := errors.AsType[*app.NotFoundError](foreign); !ok {
			t.Fatalf("%s for another writer = %v", name, foreign)
		}
		if _, ok := errors.AsType[*app.NotFoundError](missing); !ok || foreign.Error() != missing.Error() {
			t.Errorf("%s errors differ: %v and %v", name, foreign, missing)
		}
	}
}

// TestEditorWithoutTimeForMaths: a formula the engine has no time for
// never keeps a post out of the rich editor: the post opens with its TeX,
// and a rewrite is compared without a drawing. The editor asks again only
// when a later try may end otherwise.
func TestEditorWithoutTimeForMaths(t *testing.T) {
	testtier.Slow(t)
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	s, id := w.sess(t, alice), alice.blog.PublicID
	exec(t, w.s, `UPDATE blogs SET maths = 1 WHERE public_id = ?`, id.String())
	with := func(o maths.Options) *app.Posts {
		w.renderer, _ = newRendererOf(t, w.s, testFingerprint(), o)
		return w.newPosts(t, w.postJobs)
	}

	posts := with(noTimeEngineOptions())
	d, err := posts.EditorDocument(t.Context(), s, id, "$x$", render.FontSerif)
	want := richdoc.Doc{Blocks: []richdoc.Block{richdoc.Paragraph{Inlines: []richdoc.Inline{richdoc.Maths{TeX: "x"}}}}}
	if err != nil || !reflect.DeepEqual(d.Doc, want) {
		t.Errorf("document with maths = %+v, %v, want %+v", d.Doc, err, want)
	}
	for _, c := range []struct {
		text, written string
		want          bool
	}{{"$x$", "$x$", true}, {"$x$", "x", false}, {"x", "$x$", false}} {
		kept, err := posts.EditorKept(t.Context(), s, id, c.text, c.written, render.FontSerif)
		if err != nil || kept != c.want {
			t.Errorf("kept %q as %q = %t, %v, want %t", c.text, c.written, kept, err, c.want)
		}
	}
	if _, err := posts.EditorDraw(t.Context(), s, id, app.EditorDraw{Kind: app.DrawMaths, Source: "x"}); !errors.Is(err, app.ErrEditorBusy) {
		t.Errorf("drawing with no time for any formula = %v, want busy", err)
	}

	posts = with(noCallTimeEngineOptions())
	tex := strings.Trim(strings.TrimPrefix(longSpan, "Maths: "), "$")
	got, err := posts.EditorDraw(t.Context(), s, id, app.EditorDraw{Kind: app.DrawMaths, Source: tex})
	if err != nil || got.State != render.StatePlain {
		t.Errorf("drawing with no time for this formula = state %d, %v, want its TeX", got.State, err)
	}
}

// A blog whose CSS shows line breaks as written shows two lines here.
// Joining them would change the page, so the check must not pass.
func TestEditorKeptSeesTheBlogsLineBreaks(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	s, id := w.sess(t, alice), alice.blog.PublicID
	for _, tc := range []struct {
		css  string
		want bool
	}{{"p { color: red }", true}, {".post-body p { white-space: pre-line }", false}} {
		if err := w.blogs.SaveCSS(t.Context(), s, id, tc.css); err != nil {
			t.Fatal(err)
		}
		kept, err := w.posts.EditorKept(t.Context(), s, id, "Roses\nViolets", "Roses Violets", render.FontSerif)
		if err != nil || kept != tc.want {
			t.Errorf("with %q: kept %t, %v, want %t", tc.css, kept, err, tc.want)
		}
	}
}

// The page takes a refusal to mean "open in the plain editor" and any other
// failure to mean "try again", which would never help here.
func TestEditorRefusesTextNestedTooDeep(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	deep := strings.Repeat("> ", 513) + "a"
	_, err := w.posts.EditorDocument(t.Context(), w.sess(t, alice), alice.blog.PublicID, deep, render.FontSerif)
	want := app.InvalidError{Field: app.FieldText, Reason: app.Malformed}
	if got, ok := errors.AsType[*app.InvalidError](err); !ok || *got != want {
		t.Errorf("a text nested too deep = %v, want %v", err, &want)
	}
}

func TestEditorDrawRefuses(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	s, id := w.sess(t, alice), alice.blog.PublicID
	for _, c := range []struct {
		draw app.EditorDraw
		want app.InvalidError
	}{
		{app.EditorDraw{Kind: app.DrawMaths, Source: "x"}, app.InvalidError{Field: app.FieldDrawKind, Reason: app.NotAllowed}},
		{
			app.EditorDraw{Kind: app.DrawCode, Source: strings.Repeat("x", render.MaxTextBytes+1)},
			app.InvalidError{Field: app.FieldDrawSource, Reason: app.TooLong},
		},
	} {
		_, err := w.posts.EditorDraw(t.Context(), s, id, c.draw)
		if got, ok := errors.AsType[*app.InvalidError](err); !ok || *got != c.want {
			t.Errorf("draw kind %d with %d bytes = %v, want %v", c.draw.Kind, len(c.draw.Source), err, &c.want)
		}
	}
}

func TestEditorUncheckedMathsLogsBlog(t *testing.T) {
	t.Parallel()
	w := newPostWorld(t)
	alice := w.writer(t, "alice", account.RoleUser)
	s, id := w.sess(t, alice), alice.blog.PublicID
	exec(t, w.s, `UPDATE blogs SET maths = 1 WHERE public_id = ?`, id.String())
	d, err := w.posts.EditorDraw(t.Context(), s, id, app.EditorDraw{Kind: app.DrawMaths, Source: `\ref{x}`})
	if err != nil || d.State != render.StatePlain {
		t.Fatalf("drawing = %+v, %v, want plain", d, err)
	}
	records := logRecords(t, w.rendererLogs, "a maths expression could not be checked")
	want := map[string]any{
		"level": "WARN", "msg": "a maths expression could not be checked", "blog": id.String(),
		"reason": maths.ErrUnchecked.Error(),
	}
	if len(records) != 1 {
		t.Fatalf("logged %v, want one warning", records)
	}
	delete(records[0], "time")
	if !maps.Equal(records[0], want) {
		t.Errorf("logged %v, want %v", records[0], want)
	}
}
