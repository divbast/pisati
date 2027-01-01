// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// drawnRevision is the render of a revision a save keeps, drawn before
// its transaction, as its row holds it, with the trust it was drawn for;
// made is false when the save draws none.
type drawnRevision struct {
	cols  renderColumns
	trust render.Trust
	// links is the key of the mention links it was drawn with.
	links string
	made  bool
	maths mathsOutcome
}

// inStoredBlog uses the post's own render settings even when the edit
// names another destination. Both blogs belong to the same writer.
func (pl placed) inStoredBlog(row storedb.OwnedPostRow) placed {
	pl.target = storedb.Blog{ID: row.BlogID, PublicID: row.BlogPublicID, Name: row.BlogName, Maths: row.BlogMaths}
	return pl
}

// drawSave draws neither copy for a stale or repeated submission.
func (p *Posts) drawSave(ctx context.Context, id account.PublicID, s *saveStart, pe parsedEdit, h How) error {
	if !s.current {
		return nil
	}
	var err error
	if s.keep {
		s.previous, err = p.drawFor(ctx, id, parsedEdit{copy: s.stored}, s.pl.inStoredBlog(s.row))
		if errors.Is(err, render.ErrTooDeep) {
			return &RevisionNotKeptError{}
		}
		if err != nil {
			return err
		}
	}
	if saveDraws(h, pe, s.row) {
		s.drawn, err = p.drawFor(ctx, id, pe, s.pl)
	}
	return err
}

// keepStored uses the same pruning and render checks as an explicit
// save, without applying the incoming edit's settings or publication.
func (p *Posts) keepStored(ctx context.Context, tx *sql.Tx, q *storedb.Queries, w saveWork, stored post.Copy,
	drawn drawnRevision,
) error {
	w.edit, w.drawn, w.placed = parsedEdit{copy: stored}, drawn, w.placed.inStoredBlog(w.row)
	if err := keepRevision(ctx, q, w, post.RoleSaved); err != nil {
		return err
	}
	return p.decideKeptRevision(ctx, tx, q, w)
}

// drawFor draws e's copy as the post post would keep it in the blog pl
// names, for the writer's role, the embed hosts and the post's mention
// links pl holds. A text that
// nests too deep to show is an *InvalidError of FieldText with Malformed,
// wrapping render.ErrTooDeep.
func (p *Posts) drawFor(ctx context.Context, public account.PublicID, e parsedEdit, pl placed) (drawnRevision, error) {
	base, err := p.renderer.base(pl.target.Name)
	if err != nil {
		return drawnRevision{}, err
	}
	m := mathsOf(pl.target.Maths)
	trust := render.TrustOf(pl.role)
	out, outcome, err := p.renderer.draw(ctx, public, render.Input{
		Text: e.copy.Text.String(), Font: e.copy.Font, Lang: e.copy.Lang, Dir: e.copy.Dir, Base: base, Maths: m,
		Trust: trust, IDs: render.NewIDPrefix(public), Embeds: pl.embeds, Mentions: pl.links.links,
	})
	if errors.Is(err, render.ErrTooDeep) {
		return drawnRevision{}, fmt.Errorf("%w: %w", &InvalidError{Field: FieldText, Reason: Malformed}, err)
	}
	if err != nil {
		return drawnRevision{}, fmt.Errorf("a revision of the post %s cannot be drawn: %w", public, err)
	}
	cols, err := columnsOf(out, pl.role, RenderStamp(out.Fingerprint, trust, m, pl.embeds))
	if err != nil {
		return drawnRevision{}, err
	}
	return drawnRevision{cols: cols, trust: trust, links: pl.links.key, made: true, maths: outcome}, nil
}

// mathsOf returns the maths switch a blog's maths column holds.
func mathsOf(column int64) render.MathsSwitch {
	if column == 1 {
		return render.MathsOn
	}
	return render.MathsOff
}

// keepRevision keeps w's copy as a revision of role of w's post, through
// q, numbered next, with the render w drew; a scheduled or public one
// makes the post's earlier one of that role a saved one first.
func keepRevision(ctx context.Context, q *storedb.Queries, w saveWork, role post.RevisionRole) error {
	if !w.drawn.made {
		return fmt.Errorf("a revision of the post %s is to be kept, but none was drawn, %s", w.row.PublicID, bug)
	}
	if role != post.RoleSaved {
		if _, err := q.RetireRevision(ctx, storedb.RetireRevisionParams{PostID: w.row.ID, Role: role.String()}); err != nil {
			return fmt.Errorf("a post's %s revision cannot be made a saved one in the database: %w", role, err)
		}
	}
	c, d := w.edit.copy, w.drawn.cols
	if _, err := q.InsertRevision(ctx, storedb.InsertRevisionParams{
		PostID: w.row.ID, Role: role.String(), Title: c.Title.String(), Body: c.Text.String(), Font: c.Font.String(),
		Lang: c.Lang.String(), Dir: c.Dir.String(), SavedAt: w.now.UnixMilli(), HTML: d.html, ExcerptHTML: d.excerpt,
		Summary: d.summary, DisplayTitle: d.title, Tags: d.tags, NeedsMaths: d.maths, NeedsCode: d.code,
		NeedsStyles: d.styles, FrameOrigins: d.frames, MediaOrigins: d.media, SignatureHidden: d.signatureHidden,
		MathsFailed: d.mathsFailed, RendererVersion: int64(render.CurrentVersion),
		RendererFingerprint: d.fingerprint.String(), RenderedRole: d.role, RenderStamp: d.stamp.String(),
	}); err != nil {
		return fmt.Errorf("a revision cannot be stored in the database: %w", err)
	}
	return nil
}

// prune deletes, through q, the saved revisions of the post id beyond
// the post.RevisionsKept newest; its scheduled and public ones stay.
func prune(ctx context.Context, q *storedb.Queries, id int64) error {
	rows, err := q.PrunableRevisions(ctx, id)
	if err != nil {
		return fmt.Errorf("a post's revisions cannot be read from the database: %w", err)
	}
	infos := make([]post.RevisionInfo, 0, len(rows))
	for _, r := range rows {
		role, ok := post.ParseRevisionRole(r.Role)
		if !ok {
			return errors.New("a revision in the database cannot be read: its role is not one")
		}
		infos = append(infos, post.RevisionInfo{ID: post.RevisionID(r.ID), Role: role, Saved: time.UnixMilli(r.SavedAt)})
	}
	for _, gone := range post.Prune(infos, post.RevisionsKept) {
		if _, err := q.DeleteRevision(ctx, storedb.DeleteRevisionParams{ID: int64(gone), PostID: id}); err != nil {
			return fmt.Errorf("an old revision cannot be deleted from the database: %w", err)
		}
	}
	return nil
}

// requeueIfChanged queues, in tx, the job that draws w's revision again
// when what it was drawn for is no longer what a render made now is for:
// the writer's account's posts when the writer's trust changed meanwhile,
// and the post's when its blog's maths switch or the embed hosts did,
// when its mentions were found meanwhile, or when a span of its maths was
// left undrawn for a reason that passes. The
// revision is stored as drawn, its role and stamp saying what for, so a
// page never serves it past the serve-time check before the job has run.
func requeueIfChanged(ctx context.Context, tx *sql.Tx, q *storedb.Queries, j Jobs, w saveWork) error {
	now := RenderStamp(w.drawn.cols.fingerprint, render.TrustOf(w.placed.role), mathsOf(w.placed.target.Maths),
		w.placed.embeds)
	links, err := linksOf(ctx, q, w.row.ID)
	if err != nil {
		return err
	}
	if now == w.drawn.cols.stamp && w.drawn.maths == mathsSettled && links.key == w.drawn.links {
		return nil
	}
	if render.TrustOf(w.placed.role) != w.drawn.trust {
		return queueRerender(ctx, tx, j, RerenderArgs{Scope: RerenderUser, ID: int64(w.acct.ID)})
	}
	return queueRerender(ctx, tx, j, RerenderArgs{Scope: RerenderPost, ID: w.row.ID})
}
