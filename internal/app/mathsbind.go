// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"errors"

	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/render"
	"github.com/divbast/pisati/internal/maths"
)

// mathsIn returns the core's Maths for one render of the post post: the
// engine drawing each span under ctx, which a closure holds, as the core
// takes no context. A span the engine gives no MathML is not drawn, and
// the core shows its TeX; one whose MathML the allow-list refused is
// logged at warn.
func (r *Renderer) mathsIn(ctx context.Context, post account.PublicID) render.MathsFunc {
	return func(spans []render.MathSpan) []render.MathResult {
		in := make([]maths.Span, len(spans))
		for i, s := range spans {
			in[i] = maths.Span{TeX: s.TeX, Mode: modeOf(s.Mode)}
		}
		results := r.engine.RenderAll(ctx, in)
		out := make([]render.MathResult, len(spans))
		for i, res := range results {
			if i >= len(out) {
				break
			}
			if res.Err != nil {
				if errors.Is(res.Err, maths.ErrUnchecked) {
					// The kind alone: the error names the element or
					// attribute, which the writer's TeX made.
					r.log.WarnContext(ctx, "a maths expression could not be checked", "post", post.String(),
						"reason", maths.ErrUnchecked.Error())
				}
				continue
			}
			out[i] = render.MathResult{MathML: res.MathML, Drawn: true}
		}
		return out
	}
}

// modeOf returns the engine's mode for m. A mode that is none of the
// core's is one the engine refuses, so the span is shown as its TeX.
func modeOf(m render.MathMode) maths.Mode {
	switch m {
	case render.MathInline:
		return maths.ModeInline
	case render.MathDisplay:
		return maths.ModeDisplay
	}
	return maths.Mode(-1)
}
