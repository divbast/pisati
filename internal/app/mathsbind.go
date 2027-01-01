// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"errors"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/maths"
)

// mathsOutcome says how a render's maths ended: every span drawn, or
// left undrawn for its own TeX, which drawing again would not change; or
// some span left undrawn for a reason that passes, so that drawing again
// later may draw it.
type mathsOutcome uint8

const (
	// mathsSettled is a render whose maths would draw the same again.
	mathsSettled mathsOutcome = iota
	// mathsTransient is a render with a span the engine did not draw
	// because its time, or the span's own, ran out, its context ended or
	// its runtime could not be replaced.
	mathsTransient
)

// transient reports whether err, a span's error, is one that passes:
// maths.ErrBudget, maths.ErrTimeout, maths.ErrStopped or
// maths.ErrRuntime. A span that ran past its own time under load may
// draw within it later; one that is slow for its TeX alone soon spends
// the call's budget, and the retries are bounded.
func transient(err error) bool {
	return errors.Is(err, maths.ErrBudget) || errors.Is(err, maths.ErrTimeout) || errors.Is(err, maths.ErrStopped) ||
		errors.Is(err, maths.ErrRuntime)
}

// mathsIn returns the core's Maths for one render of a post or blog: the
// engine drawing each span under ctx, which a closure holds, as the core
// takes no context. A span the engine gives no MathML is not drawn, and
// the core shows its TeX; one whose MathML the allow-list refused is
// logged at warn with key and id. A span not drawn for a reason that passes sets
// *outcome to mathsTransient.
func (r *Renderer) mathsIn(ctx context.Context, key string, id account.PublicID, outcome *mathsOutcome) render.MathsFunc {
	return func(spans []render.MathSpan) []render.MathResult {
		in := make([]maths.Span, len(spans))
		for i, s := range spans {
			in[i] = maths.Span{TeX: s.TeX, Mode: modeOf(s.Mode)}
		}
		results := r.engine.RenderAll(ctx, in)
		out := make([]render.MathResult, len(spans))
		logged := false
		for i, res := range results {
			if i >= len(out) {
				break
			}
			if res.Err != nil {
				if transient(res.Err) {
					*outcome = mathsTransient
				}
				if errors.Is(res.Err, maths.ErrRuntime) && !logged {
					// A fault of the server, not of the text: the error
					// holds why the runtime did not start, never the TeX.
					r.log.ErrorContext(ctx, "the maths engine could not start a runtime", key, id.String(), "error", res.Err)
					logged = true
				}
				if errors.Is(res.Err, maths.ErrUnchecked) {
					// The kind alone: the error names the element or
					// attribute, which the writer's TeX made.
					r.log.WarnContext(ctx, "a maths expression could not be checked", key, id.String(),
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
