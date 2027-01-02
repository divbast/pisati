// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/core/richdoc"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// ErrEditorBusy reports that the editor can ask again for a drawing the
// server had no time for.
var ErrEditorBusy = errors.New("the editor's drawing could not be made in time")

// EditorDocument is the document to edit and whether its blog has maths on.
type EditorDocument struct {
	Doc   richdoc.Doc
	Maths bool
}

// EditorDocument opens text in the writer's blog with maths and code
// drawings. What was not drawn in time has none, and the editor shows its
// source.
func (p *Posts) EditorDocument(ctx context.Context, s Session, blog account.PublicID, text string, f render.Font,
) (EditorDocument, error) {
	if err := p.Made(); err != nil {
		return EditorDocument{}, err
	}
	row, err := ownedBlog(ctx, p.store.Queries(), s, blog)
	if err != nil {
		return EditorDocument{}, err
	}
	m := mathsOf(row.Maths)
	d, err := p.renderer.core.Document(render.DocumentInput{Text: text, Font: f, Maths: m, Draw: true},
		p.renderer.mathsIn(ctx, "blog", blog, new(mathsOutcome)))
	if err != nil {
		return EditorDocument{}, editorTextError(err)
	}
	return EditorDocument{Doc: d, Maths: m == render.MathsOn}, nil
}

// EditorKept checks whether written preserves the page and the editor
// document the writer would get from text in the chosen blog.
func (p *Posts) EditorKept(ctx context.Context, s Session, blog account.PublicID, text, written string, f render.Font,
) (bool, error) {
	if err := p.Made(); err != nil {
		return false, err
	}
	var in render.Input
	err := p.store.InReadTx(ctx, func(q *storedb.Queries) error {
		row, err := ownedBlog(ctx, q, s, blog)
		if err != nil {
			return err
		}
		if len(text) > render.MaxTextBytes || len(written) > render.MaxTextBytes {
			return &InvalidError{Field: FieldText, Reason: TooLong}
		}
		in, err = p.editorInput(ctx, q, s, row)
		return err
	})
	if err != nil {
		return false, err
	}
	in.Text, in.Font = text, f
	kept, err := p.renderer.core.Kept(in, written)
	if err != nil {
		return false, editorTextError(err)
	}
	return kept, nil
}

// editorInput reads the settings a save uses, with the blog's own language
// and direction. The ID prefix and mention links use their zero values.
func (p *Posts) editorInput(ctx context.Context, q *storedb.Queries, s Session, row storedb.Blog) (render.Input, error) {
	role, err := roleOf(ctx, q, s.Account().ID)
	if err != nil {
		return render.Input{}, err
	}
	embeds, err := loadEmbeds(ctx, q)
	if err != nil {
		return render.Input{}, err
	}
	base, err := p.renderer.base(row.Name)
	if err != nil {
		return render.Input{}, err
	}
	lang, err := render.ParseLang(row.Lang)
	if err != nil {
		return render.Input{}, fmt.Errorf("a blog's language in the database: %w", err)
	}
	dir, ok := render.ParseDir(row.Dir)
	if !ok {
		return render.Input{}, errors.New("a blog's direction in the database is not one")
	}
	css, err := q.BlogCSS(ctx, row.ID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return render.Input{}, fmt.Errorf("a blog's CSS cannot be read from the database: %w", err)
	}
	return render.Input{
		Maths: mathsOf(row.Maths), Trust: render.TrustOf(role), Embeds: embeds, Base: base,
		Lang: lang, Dir: dir, Spaces: render.CSSSpaces(css.Rewritten),
	}, nil
}

// DrawKind identifies the kind of drawing the editor requests.
type DrawKind uint8

// The kinds of drawing supported by the editor.
const (
	DrawMaths        DrawKind = iota + 1 // Inline maths in single dollars.
	DrawMathsDisplay                     // Display maths in double dollars.
	DrawMathsBlock                       // Maths in a fence.
	DrawCode                             // Highlighted code in a fence.
)

// EditorDraw describes the original source and, for a code block, its info string.
type EditorDraw struct {
	Kind         DrawKind
	Source, Info string
}

// EditorDraw draws one expression or code block in the writer's blog. An
// expression too slow to draw is answered as plain, as asking again would
// not help; one there was no time for, with ErrEditorBusy.
func (p *Posts) EditorDraw(ctx context.Context, s Session, blog account.PublicID, d EditorDraw) (render.Drawing, error) {
	if err := p.Made(); err != nil {
		return render.Drawing{}, err
	}
	row, err := ownedBlog(ctx, p.store.Queries(), s, blog)
	if err != nil {
		return render.Drawing{}, err
	}
	if len(d.Source) > render.MaxTextBytes {
		return render.Drawing{}, &InvalidError{Field: FieldDrawSource, Reason: TooLong}
	}
	var form render.MathsForm
	switch d.Kind {
	case DrawCode:
		return p.renderer.core.DrawCode(d.Info, d.Source), nil
	case DrawMaths:
		form = render.FormInline
	case DrawMathsDisplay:
		form = render.FormInlineDisplay
	case DrawMathsBlock:
		form = render.FormBlock
	default:
		return render.Drawing{}, &InvalidError{Field: FieldDrawKind, Reason: Malformed}
	}
	if mathsOf(row.Maths) != render.MathsOn {
		return render.Drawing{}, &InvalidError{Field: FieldDrawKind, Reason: NotAllowed}
	}
	var outcome mathsOutcome
	drawing, err := p.renderer.core.DrawMaths(d.Source, form, p.renderer.mathsIn(ctx, "blog", blog, &outcome))
	if err != nil {
		return render.Drawing{}, err
	}
	if outcome == mathsTransient {
		return render.Drawing{}, ErrEditorBusy
	}
	return drawing, nil
}

// editorTextError returns err, the core's for a text, as the refusal of a
// text the editor can never open when it is one.
func editorTextError(err error) error {
	switch {
	case errors.Is(err, render.ErrTextTooLong), errors.Is(err, render.ErrDocumentTooLarge):
		return &InvalidError{Field: FieldText, Reason: TooLong}
	case errors.Is(err, render.ErrTooDeep):
		return fmt.Errorf("%w: %w", &InvalidError{Field: FieldText, Reason: Malformed}, err)
	default:
		return err
	}
}
