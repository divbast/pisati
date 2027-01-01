// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/riverqueue/river"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/maths"
	"github.com/pisati-platform/pisati/internal/store"
)

// Jobs queues jobs in the transaction of the change that causes them, so
// that a job is queued exactly when its change commits: jobs.Client in
// Pisati, and jobs.Running inside a worker. InsertTx reports whether it
// queued the job, false when one with the same arguments is waiting
// already; InsertTxAt queues one to run no earlier than its time.
type Jobs interface {
	InsertTx(ctx context.Context, tx *sql.Tx, args river.JobArgs) (bool, error)
	InsertTxAt(ctx context.Context, tx *sql.Tx, args river.JobArgs, at time.Time) (bool, error)
}

// RendererDeps is what NewRenderer builds a Renderer from: the database
// whose renders it keeps, the core's renderer, the maths engine that
// draws maths, the operator's log, and the site's mode, config.Site.Mode,
// which says where each blog sits, and so where its posts' hashtags link
// to: its zero value is multi. The core's fingerprint must name the same
// mode, as main makes it, so that a change of mode makes every render
// stale.
type RendererDeps struct {
	Store  *store.Store
	Core   *render.Renderer
	Engine *maths.Engine
	Log    *slog.Logger
	Mode   site.Mode
	// Clock is when a blog drawn again records that it changed.
	Clock func() time.Time
}

// Renderer renders posts and blogs' texts in the shell: the core's
// renderer, with maths drawn by the engine under each call's context, and
// the renders kept in the database drawn again when what they were made
// from changes (RerenderWorker). It is safe for concurrent use.
type Renderer struct {
	store  *store.Store
	core   *render.Renderer
	engine *maths.Engine
	log    *slog.Logger
	mode   site.Mode
	clock  func() time.Time
	// afterRow, nil but in tests, runs each time a rerender try has drawn
	// a row, before it stores its batch: where a change made meanwhile,
	// or time passing, lands.
	afterRow func(context.Context)
}

// NewRenderer returns the Renderer d describes, or an error naming each
// of d's fields that is missing, and a Mode that is none of the modes.
func NewRenderer(d RendererDeps) (*Renderer, error) {
	var errs []error
	if d.Store.DB() == nil {
		errs = append(errs, errors.New("app.NewRenderer was given a store that store.Open did not return, "+bug))
	}
	if d.Core == nil {
		errs = append(errs, errors.New("app.NewRenderer was given no core renderer, "+bug))
	}
	if d.Engine == nil {
		errs = append(errs, errors.New("app.NewRenderer was given no maths engine, "+bug))
	}
	if d.Log == nil {
		errs = append(errs, errors.New("app.NewRenderer was given no logger, "+bug))
	}
	if d.Clock == nil {
		errs = append(errs, errors.New("app.NewRenderer was given no clock, "+bug))
	}
	if d.Mode.String() == "" {
		errs = append(errs, fmt.Errorf("app.NewRenderer was given the site mode %d, which is none of the modes, %s",
			d.Mode, bug))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &Renderer{store: d.Store, core: d.Core, engine: d.Engine, log: d.Log, mode: d.Mode, clock: d.Clock}, nil
}

// Render renders in, the text of the post whose public ID is post, as
// render.Renderer.Render does, drawing its maths with the engine under
// ctx: once ctx has ended, every span not yet drawn is shown as its TeX.
// MathML the engine's allow-list refuses is logged at warn, naming post
// and why, never the TeX.
func (r *Renderer) Render(ctx context.Context, post account.PublicID, in render.Input) (render.Output, error) {
	out, _, err := r.draw(ctx, post, in)
	return out, err
}

// draw is Render, also saying whether a span of maths was left undrawn
// for a reason that passes, so that the caller draws it again later.
func (r *Renderer) draw(ctx context.Context, post account.PublicID, in render.Input) (render.Output, mathsOutcome,
	error,
) {
	var outcome mathsOutcome
	out, err := r.core.Render(in, r.mathsIn(ctx, "post", post, &outcome))
	return out, outcome, err
}

// Stamp names the inputs a render was made from beyond its text: the
// renderer's version, the fingerprint of the libraries it renders with,
// the writer's trust, the blog's maths switch and, for the safe set, the
// version of the embed-host list. Two renders of one text with equal
// stamps are the same. The zero Stamp names none, and equals no stamp
// RenderStamp makes.
type Stamp struct {
	s string
}

// RenderStamp returns the stamp of a render this Pisati makes, with the
// libraries f names, for a writer of trust t, in a blog whose maths
// switch is m, under the embed hosts e. The rich set may embed from any
// https host, so its stamp does not name the list, and a change to the
// list leaves its renders as they are.
func RenderStamp(f render.Fingerprint, t render.Trust, m render.MathsSwitch, e render.EmbedHosts) Stamp {
	hosts := "any"
	if t != render.TrustRich {
		hosts = e.Version()
	}
	return Stamp{s: strconv.FormatUint(uint64(render.CurrentVersion), 10) + " " + f.String() + " " + t.String() + " " +
		m.String() + " " + hosts}
}

// String returns the stamp as the database keeps it.
func (s Stamp) String() string { return s.s }

// StoredHTML is HTML a render made and the database kept, read back as it
// was written. Only this package makes one, from a render it stored; a
// page writes it as it is, at one place. The zero StoredHTML is none.
type StoredHTML struct {
	s string
}

// String returns the HTML.
func (h StoredHTML) String() string { return h.s }

// WithoutSubscribe returns h without the subscribe placeholder
// (render.SubscribePlaceholder). A page that does not offer the
// subscribe form shows the post this way.
func (h StoredHTML) WithoutSubscribe() StoredHTML {
	return StoredHTML{s: render.RemoveSubscribe(h.s)}
}

// SplitSubscribe returns the part of h before its first subscribe
// placeholder (render.SubscribePlaceholder), the part after it, with any
// other placeholder taken out, and true; or h, nothing, and false when h
// holds none. A page that offers the subscribe form shows it between the
// two.
func (h StoredHTML) SplitSubscribe() (before, after StoredHTML, found bool) {
	b, a, ok := strings.Cut(h.s, render.SubscribePlaceholder)
	if !ok {
		return h, StoredHTML{}, false
	}
	return StoredHTML{s: b}, StoredHTML{s: render.RemoveSubscribe(a)}, true
}

// IsZero reports whether h holds nothing.
func (h StoredHTML) IsZero() bool { return h.s == "" }

// StoredRender is a render read back from the database: its HTML, and
// what it was made by and for: the renderer's version, the role its
// writer had, and the stamp of its other inputs.
type StoredRender struct {
	Body, Excerpt StoredHTML
	Version       render.Version
	Role          account.Role
	Stamp         Stamp
}

// Fresh reports whether stored may be served as it is to the readers of
// a writer whose role is now writer, where current is the stamp a render
// made now would have: false when this renderer's version or the stamp
// differ, or when stored was made with more trust than writer has now,
// whatever the stamps say. A render that is not fresh is made again, and
// stored, before it is served.
func Fresh(stored StoredRender, writer account.Role, current Stamp) bool {
	return fresh(stored.Version, stored.Role, stored.Stamp, writer, current)
}

// fresh is Fresh's rule, for a render made by the renderer of version
// for a writer of role under stamp.
func fresh(version render.Version, role account.Role, stamp Stamp, writer account.Role, current Stamp) bool {
	if version != render.CurrentVersion || stamp != current {
		return false
	}
	// TrustSafe is the zero Trust and TrustRich above it: more trust is a
	// larger value.
	return render.TrustOf(role) <= render.TrustOf(writer)
}

// BlogTextsStamp returns the stamp of a blog's description and signature
// as this Pisati renders them, with the libraries f names, for a writer
// of trust t under the embed hosts e: with maths off, which a blog's own
// texts never draw.
func BlogTextsStamp(f render.Fingerprint, t render.Trust, e render.EmbedHosts) Stamp {
	return RenderStamp(f, t, render.MathsOff, e)
}

// StoredBlogTexts are a blog's description and signature as the database
// keeps them rendered, and what they were made by and for, as a
// StoredRender's.
type StoredBlogTexts struct {
	Description, Signature StoredHTML
	Version                render.Version
	Role                   account.Role
	Stamp                  Stamp
}

// FreshBlogTexts reports whether stored may be served as it is, by
// Fresh's rule: current is BlogTextsStamp for the writer now.
func FreshBlogTexts(stored StoredBlogTexts, writer account.Role, current Stamp) bool {
	return fresh(stored.Version, stored.Role, stored.Stamp, writer, current)
}

// fingerprint returns the fingerprint of the libraries r renders with.
func (r *Renderer) fingerprint() render.Fingerprint { return r.core.Fingerprint() }

// descriptionText returns the plain text of b's description, for its
// pages' meta and preview cards, as the core renderer's LineText gives it.
func (r *Renderer) descriptionText(b blog.Blog) (string, error) {
	s, err := r.core.LineText(b.Settings.Description.String())
	if err != nil {
		return "", fmt.Errorf("a blog's description cannot be read as plain text: %w", err)
	}
	return s, nil
}
