// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/apitoken"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// parsedEdit is an Edit with each field parsed: the copy, the slug the
// writer typed (none: make one), the date, kind and menu place, and the
// blog the post is to be in (the zero PublicID: where it is). An
// autosave's holds the copy alone.
type parsedEdit struct {
	copy post.Copy
	slug post.Slug
	// slugBase is what a slug is made from when none is typed, before the
	// title: none for no Edit.SlugBase.
	slugBase post.Slug
	date     post.WriterDate
	kind     post.Kind
	menu     post.MenuPlace
	blog     account.PublicID
}

// parse parses e for a save done as h, its date read in loc, the zone of
// the blog the post is in, and returns every refusal as an *InvalidError of
// its field, wrapping the core's reason, joined. An autosave parses the
// copy alone, as it writes nothing else.
func (e Edit) parse(loc *time.Location, h How) (parsedEdit, error) {
	var p parsedEdit
	errs := e.parseCopy(&p)
	if h == HowAutosave {
		return p, errors.Join(errs...)
	}
	errs = append(errs, e.parsePlace(loc, &p)...)
	return p, errors.Join(errs...)
}

// parseCopy parses the copy of e into p, and returns each refusal as
// parse does.
func (e Edit) parseCopy(p *parsedEdit) []error {
	var errs []error
	refuse := func(f Field, r Reason, cause error) {
		errs = append(errs, fmt.Errorf("%w: %w", &InvalidError{Field: f, Reason: r}, cause))
	}
	var err error
	if p.copy.Title, err = post.ParseTitle(e.Title); err != nil {
		reason := Malformed
		if errors.Is(err, post.ErrTitleLength) {
			reason = TooLong
		}
		refuse(FieldPostTitle, reason, err)
	}
	if p.copy.Text, err = post.ParseText(e.Text); err != nil {
		reason := Malformed
		if errors.Is(err, post.ErrTextLength) {
			reason = TooLong
		}
		refuse(FieldText, reason, err)
	}
	if p.copy.Lang, err = render.ParseLang(e.Lang); err != nil {
		refuse(FieldLang, Malformed, err)
	}
	p.copy.Font, p.copy.Dir = e.Font, e.Dir
	if e.Font.String() == "" || e.Dir.String() == "" || e.Kind.String() == "" || e.Date == nil {
		errs = append(errs, fmt.Errorf("app.Posts was given a font, direction, kind or date that is none, %s", bug))
	}
	return errs
}

// parsePlace parses the slug, date, kind, menu place and blog of e into
// p, its date read in loc, and returns each refusal as parse does.
func (e Edit) parsePlace(loc *time.Location, p *parsedEdit) []error {
	var errs []error
	refuse := func(f Field, r Reason, cause error) {
		errs = append(errs, fmt.Errorf("%w: %w", &InvalidError{Field: f, Reason: r}, cause))
	}
	var err error
	if strings.TrimSpace(e.Slug) != "" {
		if p.slug, err = post.ParseSlug(e.Slug); err != nil {
			reason := NotAllowed
			if errors.Is(err, post.ErrSlugEmpty) {
				reason = Required
			}
			refuse(FieldSlug, reason, err)
		}
	} else {
		// A base is never refused: UniqueSlug moves it off a route of the
		// blog's, and one with no letters or digits is none. As a slug has
		// no space, SlugFrom reads all of it as the first of its words.
		p.slugBase, _ = post.SlugFrom(post.Title{}, e.SlugBase)
	}
	switch d := e.Date.(type) {
	case post.NoDate:
	case post.WallTime:
		at, err := d.In(loc)
		switch {
		case errors.Is(err, post.ErrTimeSkipped):
			refuse(FieldDate, NotAllowed, err)
		case err != nil:
			refuse(FieldDate, Malformed, err)
		default:
			p.date = post.NewWriterDate(at.UTC())
		}
	case post.At:
		p.date = post.NewWriterDate(d.Time())
	case nil:
		// parseCopy refuses it as a bug.
	}
	p.kind = e.Kind
	if e.Kind == post.KindPage {
		if p.menu, err = post.ParseMenuPlace(e.Menu); err != nil {
			refuse(FieldMenu, Malformed, err)
		}
	}
	p.blog = e.Blog
	return errs
}

// renders reports whether a save done as h keeps a revision, and so
// draws one before its transaction.
func (h How) renders() bool {
	return h == HowSave || h == HowPublish
}

// placed is what a save reads before its transaction, and again inside
// it: the blog the post is to be in, and the writer's role and the embed
// hosts its revision is drawn for.
type placed struct {
	target storedb.Blog
	role   account.Role
	embeds render.EmbedHosts
	// links are the links of the post's mentions found: none for a new
	// post.
	links mentionLinks
}

// place reads, through q, where a post of the blog current is to be when
// the form names blog, the zero PublicID or current's for none: current,
// or another blog of the account of c, found through ownedBlogAs for act.
// An autosave never moves a post. It reads the writer's role and the
// embed hosts too. Either blog suspended is a *ConflictError wrapping
// ErrBlogSuspended.
func place(ctx context.Context, q *storedb.Queries, c Caller, act apitoken.Action, current storedb.Blog,
	blog account.PublicID, h How,
) (placed, error) {
	acct, err := writerAs(c, act)
	if err != nil {
		return placed{}, err
	}
	pl := placed{target: current}
	if h != HowAutosave && blog != (account.PublicID{}) && blog.String() != current.PublicID {
		if pl.target, err = ownedBlogAs(ctx, q, c, act, blog); err != nil {
			return placed{}, err
		}
	}
	// A suspended blog is changed by no save: none in it, and no post
	// moved into it or out of it.
	if err := writable(current.Standing); err != nil {
		return placed{}, err
	}
	if err := writable(pl.target.Standing); err != nil {
		return placed{}, err
	}
	if pl.role, err = roleOf(ctx, q, acct.ID); err != nil {
		return placed{}, err
	}
	if pl.embeds, err = loadEmbeds(ctx, q); err != nil {
		return placed{}, err
	}
	return pl, nil
}

// blogOfPost returns, through q, the row of the blog the post row is in.
func blogOfPost(ctx context.Context, q *storedb.Queries, row storedb.OwnedPostRow) (storedb.Blog, error) {
	b, err := q.BlogByID(ctx, row.BlogID)
	if err != nil {
		return storedb.Blog{}, fmt.Errorf("a post's blog cannot be read from the database: %w", err)
	}
	return b, nil
}

// CreateAction returns the action Create checks, including on replay.
// Only HowSave requests a draft.
func (h How) CreateAction() apitoken.Action {
	if h == HowSave {
		return apitoken.ActDraft
	}
	return apitoken.ActCreate
}

// Create makes a post in the blog blogID of the account of c, or in the
// blog e names, another of the account's, from e, saved as h: its copy,
// its settings and, as Save does for h, the core's decision. Its date is
// read in the zone of blogID, the blog the form was sent from. Its slug
// is the one typed, or one made from its title, else the first words of
// its drawn summary, else its public ID, with -2 and on when another post
// in the blog has it. A post made with key, a CreateKey that is not zero, makes
// one post: a create with the same key again in the same blog answers
// that post's public ID and what a Save of it on version 0 answers, so
// the same form sent twice is *Saved, changing nothing, and another copy
// under the key is *Stale, as is one the rules refuse now, since they are
// not asked of a form sent again; either is Again. A new post is at
// version 1.
// It returns ownedBlogAs's errors for the creation action; a
// *ForbiddenError for a TokenCaller's autosave or move; Save's refusals;
// and a *ConflictError wrapping post.ErrPostLimit or post.ErrPageLimit
// for a blog with as many posts or pages as it may have.
func (p *Posts) Create(ctx context.Context, c Caller, blogID account.PublicID, key CreateKey, e Edit, h How) (
	Created, error,
) {
	if err := p.Made(); err != nil {
		return Created{}, err
	}
	if h.String() == "" {
		return Created{}, fmt.Errorf("app.Posts.Create was given the way to save %d, which is none, %s", h, bug)
	}
	acct, err := saverAs(c, h.CreateAction(), e, h)
	if err != nil {
		return Created{}, err
	}
	start, again, found, err := p.startCreate(ctx, c, blogID, key, e, h)
	if err != nil || found {
		return again, err
	}
	pl, pe := start.pl, start.pe
	public, err := drawPostID(p.rnd)
	if err != nil {
		return Created{}, err
	}
	// A new post makes its slug, from its drawn summary when it has no
	// title, whatever the save does: so it is always drawn.
	drawn, err := p.drawFor(ctx, public, pe, pl)
	if err != nil {
		return Created{}, err
	}
	p.hookBeforeWrite()
	now := p.clock()
	out := Created{ID: public}
	err = inSQLTx(ctx, p.store, func(tx *sql.Tx, q *storedb.Queries, _ *opLog) error {
		form, err := ownedBlogAs(ctx, q, c, h.CreateAction(), blogID)
		if err != nil {
			return err
		}
		inTx, err := place(ctx, q, c, h.CreateAction(), form, e.Blog, h)
		if err != nil {
			return err
		}
		if first, again, found, err := p.createSentAgain(ctx, q, c, inTx.target.ID, key, pe, h); err != nil || found {
			out = Created{ID: first, Result: again, Again: found}
			return err
		}
		if _, err := q.InsertPost(ctx, storedb.InsertPostParams{
			PublicID: public.String(), BlogID: inTx.target.ID, Kind: post.KindPost.String(),
			State: post.StateName(post.Draft{}), CreateKey: createKeyColumn(key), Title: pe.copy.Title.String(),
			Body: pe.copy.Text.String(), Font: pe.copy.Font.String(), Lang: pe.copy.Lang.String(),
			Dir: pe.copy.Dir.String(), Rich: e.richColumn(c), Version: 1, CreatedAt: now.UnixMilli(), UpdatedAt: now.UnixMilli(),
		}); err != nil {
			return fmt.Errorf("a new post cannot be stored in the database: %w", err)
		}
		row, err := ownedPostAs(ctx, q, c, h.CreateAction(), public)
		if err != nil {
			return err
		}
		out.Result, err = p.apply(ctx, tx, q, saveWork{
			acct: acct, row: row, placed: inTx, edit: pe, how: h, drawn: drawn, now: now, version: 1,
			created: true,
		})
		return err
	})
	if err != nil {
		return Created{}, err
	}
	return out, nil
}

// createStart is what Create reads and parses before it draws a post:
// where the post is to be, and the form parsed.
type createStart struct {
	pl placed
	pe parsedEdit
}

// startCreate returns, for Create, where the form e, sent from the blog
// blogID of the account of c, puts its post, and e parsed for h; or, for
// a form sent again under key, what Create answers it, and true. A form
// sent again is answered with the post made under its key before its own
// rules are asked, which may refuse now what they took before, and
// nothing is drawn for it. The check in Create's write transaction
// decides between two sends that both find no post here.
func (p *Posts) startCreate(ctx context.Context, c Caller, blogID account.PublicID, key CreateKey, e Edit, h How,
) (createStart, Created, bool, error) {
	form, pl, err := p.createPlaced(ctx, c, blogID, e, h)
	if err != nil {
		return createStart{}, Created{}, false, err
	}
	if again, found, err := p.createdBefore(ctx, c, form, pl, key, e, h); err != nil || found {
		return createStart{}, again, found, err
	}
	pe, err := p.parseIn(form.TimeZone, pl.target.Lang, e, h)
	if err != nil {
		return createStart{}, Created{}, false, err
	}
	return createStart{pl: pl, pe: pe}, Created{}, false, nil
}

// createPlaced reads, in one read transaction, the blog blogID of the
// account of c, which the form of a new post is on, and where the post is
// to be, for Create.
func (p *Posts) createPlaced(ctx context.Context, c Caller, blogID account.PublicID, e Edit, h How,
) (storedb.Blog, placed, error) {
	var form storedb.Blog
	var pl placed
	err := p.store.InReadTx(ctx, func(q *storedb.Queries) error {
		var err error
		if form, err = ownedBlogAs(ctx, q, c, h.CreateAction(), blogID); err != nil {
			return err
		}
		pl, err = place(ctx, q, c, h.CreateAction(), form, e.Blog, h)
		return err
	})
	return form, pl, err
}

// createdBefore finds, in one read transaction, the post the account of
// c made under key, the zero CreateKey for none, in the blog pl places
// the form e, sent from the blog form, and answers e, saved as h, as sent
// again: what createSentAgain answers when e reads as a form, and the
// post as *Stale when the rules refuse e, as they may refuse now what
// they took before; or false when no post was made under key.
func (p *Posts) createdBefore(ctx context.Context, c Caller, form storedb.Blog, pl placed, key CreateKey, e Edit,
	h How,
) (Created, bool, error) {
	var out Created
	var found bool
	err := p.store.InReadTx(ctx, func(q *storedb.Queries) error {
		row, ok, err := madeUnder(ctx, q, c, h.CreateAction(), pl.target.ID, key)
		if err != nil || !ok {
			return err
		}
		found, out = true, Created{ID: row.publicID, Again: true}
		pe, err := p.parseIn(form.TimeZone, pl.target.Lang, e, h)
		if _, refused := errors.AsType[*InvalidError](err); refused {
			out.Result, err = p.theirs(row.row)
			return err
		}
		if err != nil {
			return err
		}
		out.Result, err = p.notSaved(ctx, q, row.row, pe, h)
		return err
	})
	if err != nil {
		return Created{}, false, err
	}
	return out, found, nil
}

// createSentAgain finds, through q, the post the account of c made in the
// blog blogID under key, the zero CreateKey for none, and answers the
// form pe, saved as h, as sent again: the post's public ID, the result,
// and true; or false when no post was made under key.
func (p *Posts) createSentAgain(ctx context.Context, q *storedb.Queries, c Caller, blogID int64, key CreateKey,
	pe parsedEdit, h How,
) (account.PublicID, SaveResult, bool, error) {
	row, ok, err := madeUnder(ctx, q, c, h.CreateAction(), blogID, key)
	if err != nil || !ok {
		return account.PublicID{}, nil, false, err
	}
	res, err := p.notSaved(ctx, q, row.row, pe, h)
	return row.publicID, res, true, err
}

// keyedPost is a post made under a CreateKey: its public ID and its row.
type keyedPost struct {
	publicID account.PublicID
	row      storedb.OwnedPostRow
}

// madeUnder returns, through q, the post the account of c made in the
// blog blogID under key, and true; false for the zero CreateKey and when
// no post was made under key.
func madeUnder(ctx context.Context, q *storedb.Queries, c Caller, act apitoken.Action, blogID int64, key CreateKey,
) (keyedPost, bool, error) {
	if key == (CreateKey{}) {
		return keyedPost{}, false, nil
	}
	found, err := q.PostByCreateKey(ctx, storedb.PostByCreateKeyParams{BlogID: blogID, CreateKey: key[:]})
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return keyedPost{}, false, nil
	case err != nil:
		return keyedPost{}, false, fmt.Errorf("a post cannot be found by its key in the database: %w", err)
	}
	first, ok := account.ParsePublicID(found)
	if !ok {
		return keyedPost{}, false, errors.New("a post's public ID in the database is not one")
	}
	row, err := ownedPostAs(ctx, q, c, act, first)
	if err != nil {
		return keyedPost{}, false, err
	}
	return keyedPost{publicID: first, row: row}, true, nil
}

// createKeyColumn returns key as the database holds it: NULL for the zero
// CreateKey.
func createKeyColumn(key CreateKey) []byte {
	if key == (CreateKey{}) {
		return nil
	}
	return key[:]
}

// Save saves e as the working copy of the post id of the account of c, on
// the version base it was based on, as h says, in one write transaction.
// A base that is not the post's version is *Stale with the server's copy,
// unless e and h are what the server holds already, the same submit sent
// twice, which is *Saved at the current version; either changes nothing.
// Otherwise the copy is written, one version on. Before a rich edit
// replaces a copy that the rich editor did not write (the pad, a token,
// an import or a restore wrote it), that copy is kept as a saved
// revision unless it is already the newest. If it nests too deep to
// draw, Save returns a *RevisionNotKeptError and writes nothing.
// An autosave writes nothing else. Any other save then writes the
// post's settings: its slug
// (the one typed, refused when another post in the blog has it, or one
// made as Create makes one while the post has never been public, and
// kept once it has), its date as typed (a scheduled post publishes at its
// scheduled time until it is scheduled again or unpublished), its kind
// and menu place, and its blog, a move; and the core's decision and its effects: a
// revision kept, drawn for the writer before the transaction, and the
// revisions pruned to post.RevisionsKept saved ones; old slugs kept; the
// share link ended; the publish job queued; and the tags recorded. A
// move takes the post's slug in the new blog, -2 and on when taken,
// leaves a published post's slugs behind as old slugs and drops a
// draft's, and queues the job that draws the post again. A revision
// whose writer's trust or other inputs changed while it was drawn is
// stored, and the job that draws it again is queued. Every save queues
// the job that writes the post's writer's search document; a publish, an
// update, an unpublish and a move write its public one in the save's
// transaction.
//
// Every refusal changes nothing. Each field's is an *InvalidError of it,
// joined, wrapping the core's reason:
//   - FieldPostTitle: TooLong, Malformed for more than one line;
//   - FieldText: TooLong, Malformed for text that is not UTF-8 and for
//     text that nests too deep to show (render.ErrTooDeep);
//   - FieldLang and FieldMenu: Malformed;
//   - FieldDate: Malformed (post.ErrTimeForm), NotAllowed for a time the
//     clocks skip (post.ErrTimeSkipped) and for a page given a future
//     date (post.ErrPageScheduled);
//   - FieldSlug: Required for one with no letters or digits
//     (post.ErrSlugEmpty), NotAllowed for a route of the blog's
//     (post.ErrSlugReserved), Taken for one another post in the blog has,
//     and for one whose post.MaxSlugTries forms all are
//     (post.ErrSlugsExhausted).
//
// It also returns ownedPostAs's errors for apitoken.ActUpdate, and
// ownedBlogAs's for a move; a *ForbiddenError for a TokenCaller's
// autosave or move; a
// *ConflictError wrapping post.ErrIsDraft for a draft unpublished; and one
// wrapping post.ErrPostLimit or post.ErrPageLimit for a move or a kind
// that would take the blog past its limit.
func (p *Posts) Save(ctx context.Context, c Caller, id account.PublicID, base post.Version, e Edit, h How) (SaveResult, error) {
	if err := p.Made(); err != nil {
		return nil, err
	}
	if h.String() == "" {
		return nil, fmt.Errorf("app.Posts.Save was given the way to save %d, which is none, %s", h, bug)
	}
	acct, err := saverAs(c, apitoken.ActUpdate, e, h)
	if err != nil {
		return nil, err
	}
	start, err := p.saveRead(ctx, c, id, base, e, h)
	if err != nil {
		return nil, err
	}
	pe, err := p.parseIn(start.row.BlogTimeZone, start.pl.target.Lang, e, h)
	if err != nil {
		return nil, err
	}
	if err := p.drawSave(ctx, id, &start, pe, h); err != nil {
		return nil, err
	}
	p.hookBeforeWrite()
	now := p.clock()
	var res SaveResult
	err = inSQLTx(ctx, p.store, func(tx *sql.Tx, q *storedb.Queries, _ *opLog) error {
		row, inTx, err := savePlaced(ctx, q, c, id, e, h)
		if err != nil {
			return err
		}
		// A base reached only after the read had no revision prepared for it.
		// A base lost since the read must leave no revision behind.
		if !start.current || !saveOnCurrent(row, base) {
			res, err = p.notSaved(ctx, q, row, pe, h)
			return err
		}
		w := saveWork{acct: acct, row: row, placed: inTx, edit: pe, how: h, drawn: start.drawn, now: now, version: base + 1}
		if start.keep {
			if err := p.keepStored(ctx, tx, q, w, start.stored, start.previous); err != nil {
				return err
			}
		}
		if err := saveWorkingCopy(ctx, q, w, e.richColumnOver(c, row, pe.copy.Text.String())); err != nil {
			return err
		}
		res, err = p.apply(ctx, tx, q, w)
		return err
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// richColumn records only writes by the website's rich editor. A token
// may send an edit based on a copy read back with Rich set.
func (e Edit) richColumn(c Caller) int64 {
	if _, token := c.(TokenCaller); !token && e.Rich {
		return 1
	}
	return 0
}

// richColumnOver is richColumn for a save over the stored row, whose new
// text is text. The website's pad sends every save as its own, also one
// that changes only the title of a text the rich editor wrote. Such a
// save leaves the text's origin as it is: cleared, the rich editor's next
// save would keep its own text as if the pad had written it, once for
// every visit to the page.
func (e Edit) richColumnOver(c Caller, stored storedb.OwnedPostRow, text string) int64 {
	if _, token := c.(TokenCaller); !token && !e.Rich && text == stored.Body {
		return stored.Rich
	}
	return e.richColumn(c)
}

// saveWorkingCopy replaces the working copy after checking the base in
// this same write transaction. A missed update must roll back any revision.
func saveWorkingCopy(ctx context.Context, q *storedb.Queries, w saveWork, rich int64) error {
	c := w.edit.copy
	n, err := q.SaveWorkingCopy(ctx, storedb.SaveWorkingCopyParams{
		Title: c.Title.String(), Body: c.Text.String(), Font: c.Font.String(),
		Lang: c.Lang.String(), Dir: c.Dir.String(), UpdatedAt: w.now.UnixMilli(), ID: w.row.ID,
		Version: w.row.Version, Rich: rich,
	})
	if err != nil {
		return fmt.Errorf("a post's working copy cannot be saved in the database: %w", err)
	}
	if n != 1 {
		return fmt.Errorf("saving a working copy changed %d rows, want 1, %s", n, bug)
	}
	return nil
}

// saveStart ties both drawings to the version and the render inputs
// read together before the write transaction.
type saveStart struct {
	row      storedb.OwnedPostRow
	pl       placed
	current  bool
	drawn    drawnRevision
	keep     bool
	stored   post.Copy
	previous drawnRevision
}

// saveRead checks the base and, for a first rich edit, whether the newest
// revision already holds the stored working copy.
func (p *Posts) saveRead(ctx context.Context, c Caller, id account.PublicID, base post.Version, e Edit, h How,
) (saveStart, error) {
	var s saveStart
	err := p.store.InReadTx(ctx, func(q *storedb.Queries) error {
		var err error
		if s.row, s.pl, err = savePlaced(ctx, q, c, id, e, h); err != nil {
			return err
		}
		s.current = saveOnCurrent(s.row, base)
		if !s.current {
			return nil
		}
		if s.pl.links, err = linksOf(ctx, q, s.row.ID); err != nil {
			return err
		}
		if e.richColumn(c) == 0 || s.row.Rich != 0 {
			return nil
		}
		if _, s.stored, err = postOf(s.row); err != nil {
			return err
		}
		same, err := sameAsNewest(ctx, q, s.row.ID, s.stored)
		s.keep = !same
		return err
	})
	return s, err
}

// savePlaced reads, through q, the post id of the account of c, and
// where it is to be when saved as h with the form e.
func savePlaced(ctx context.Context, q *storedb.Queries, c Caller, id account.PublicID, e Edit, h How,
) (storedb.OwnedPostRow, placed, error) {
	row, err := ownedPostAs(ctx, q, c, apitoken.ActUpdate, id)
	if err != nil {
		return storedb.OwnedPostRow{}, placed{}, err
	}
	current, err := blogOfPost(ctx, q, row)
	if err != nil {
		return storedb.OwnedPostRow{}, placed{}, err
	}
	pl, err := place(ctx, q, c, apitoken.ActUpdate, current, e.Blog, h)
	if err != nil {
		return storedb.OwnedPostRow{}, placed{}, err
	}
	return row, pl, nil
}

// saveDraws reports whether a save as h of the form pe, of the post row,
// draws before its transaction: a save keeps a revision, drawn then, or,
// unpublishing a post never public with no slug typed, makes its slug
// from its drawn summary.
func saveDraws(h How, pe parsedEdit, row storedb.OwnedPostRow) bool {
	return h.renders() || (h == HowUnpublish && pe.slug == (post.Slug{}) && !row.FirstPublicAt.Valid)
}

// saveOnCurrent reports whether base, the version a save was based on, is
// the version of the post row.
func saveOnCurrent(row storedb.OwnedPostRow, base post.Version) bool {
	v, ok := versionOf(row.Version)
	return ok && v == base
}

// versionOf returns the version column n as a post.Version, and false
// for a value no post is at.
func versionOf(n int64) (post.Version, bool) {
	if n < 1 {
		return 0, false
	}
	return post.Version(n), true
}

// hookBeforeWrite runs the tests' hook, if any, before a save's write
// transaction.
func (p *Posts) hookBeforeWrite() {
	if p.beforeWrite != nil {
		p.beforeWrite()
	}
}

// parseIn parses e for h, its date read in the zone named zone, and its
// language, when it names none, the language blogLang of the blog the
// post is to be in.
func (p *Posts) parseIn(zone, blogLang string, e Edit, h How) (parsedEdit, error) {
	if e.Lang == "" {
		e.Lang = blogLang
	}
	loc, err := p.zones(zone)
	if err != nil {
		return parsedEdit{}, fmt.Errorf("a blog's time zone in the database, %q, cannot be loaded: %w", zone, err)
	}
	return e.parse(loc, h)
}

// drawPostID returns a new post's public ID, drawn from rnd.
func drawPostID(rnd io.Reader) (account.PublicID, error) {
	var b [16]byte
	if _, err := io.ReadFull(rnd, b[:]); err != nil {
		return account.PublicID{}, fmt.Errorf("the %d random bytes of a new post's public ID cannot be read: %w", len(b),
			err)
	}
	public, err := account.NewPublicID(b)
	if err != nil {
		return account.PublicID{}, fmt.Errorf("a new post's public ID cannot be made: %w", err)
	}
	return public, nil
}

// saveWork is a save whose working copy is written: the writer's
// account; the post as it was; where it is to be, and what its revision
// is drawn for, as read inside the transaction; the parsed edit; how it
// is saved; the revision drawn before the transaction, if any; the time;
// the post's version now; and whether the post was made by this save.
type saveWork struct {
	acct    account.Account
	row     storedb.OwnedPostRow
	placed  placed
	edit    parsedEdit
	how     How
	drawn   drawnRevision
	now     time.Time
	version post.Version
	created bool
}

// apply carries out w, through q, in tx: for any save but an autosave,
// the post's settings and the core's decision, with their effects; then,
// as the working copy was written, it queues the job that writes the
// post's writer's search document.
func (p *Posts) apply(ctx context.Context, tx *sql.Tx, q *storedb.Queries, w saveWork) (SaveResult, error) {
	res, err := p.decide(ctx, tx, q, w)
	if err != nil {
		return nil, err
	}
	if err := queueIndex(ctx, tx, p.jobs, w.row.ID); err != nil {
		return nil, err
	}
	return res, nil
}

// decide carries out w's settings and the core's decision, for apply.
func (p *Posts) decide(ctx context.Context, tx *sql.Tx, q *storedb.Queries, w saveWork) (SaveResult, error) {
	was, _, err := postOf(w.row)
	if err != nil {
		return nil, err
	}
	if err := decideCanAdd(ctx, q, w, was); err != nil {
		return nil, err
	}
	if w.how == HowAutosave && !w.created {
		return &Saved{Version: w.version, At: w.now, State: was.State}, nil
	}
	now := w.now
	before, err := p.send.postState(ctx, q, post.ID(w.row.ID))
	if err != nil {
		return nil, err
	}
	p1 := was
	p1.Kind, p1.Menu = w.edit.kind, w.edit.menu
	// A scheduled post's date is stored as typed; when it publishes moves
	// when the writer saves it with another future date, schedules it
	// again or unpublishes it, as its state says.
	p1.Date = w.edit.date
	_, wasPublic := was.FirstPublic.Time()
	slug, err := chooseSlug(ctx, q, slugChoice{
		post: w.row.ID, public: w.row.PublicID, blog: w.placed.target.ID, current: was.Slug, moving: w.moving(),
		wasPublic: wasPublic, typed: w.edit.slug, base: w.edit.slugBase, title: w.edit.copy.Title,
		summary: w.drawn.cols.summary,
	})
	if err != nil {
		return nil, err
	}
	// The rename is decided on the state the post had: a slug readers saw
	// is kept, whatever the save does to the post after.
	p1, effects := post.Rename(p1, slug)
	var decided []post.Effect
	if p1, decided, err = decideHow(ctx, q, w, p1); err != nil {
		return nil, err
	}
	effects = append(effects, decided...)
	kept, err := p.carryOut(ctx, tx, q, w, effects)
	if err != nil {
		return nil, err
	}
	if err := writeSlug(ctx, q, slugWrite{
		post: w.row.ID, public: w.row.PublicID, from: w.row.BlogID, to: w.placed.target.ID, old: was.Slug, new: slug,
		keepOld: w.keepsOld(effects, was), now: now,
	}); err != nil {
		return nil, err
	}
	if kept {
		if err := p.decideKeptRevision(ctx, tx, q, w); err != nil {
			return nil, err
		}
	}
	if err := storeState(ctx, q, w.row.ID, w.placed.target.ID, p1, now); err != nil {
		return nil, err
	}
	if err := p.decideForReaders(ctx, tx, q, w, was, p1, effects); err != nil {
		return nil, err
	}
	if err := p.decideSends(ctx, tx, q, w, before, wasPublic); err != nil {
		return nil, err
	}
	return &Saved{Version: w.version, At: now, State: p1.State}, nil
}

// decideCanAdd returns canAdd's refusal when w adds its post, which was
// was, to a blog as its kind: when the post is made, or, for any save but
// an autosave, moved, or made a page.
func decideCanAdd(ctx context.Context, q *storedb.Queries, w saveWork, was post.Post) error {
	if w.created || (w.how != HowAutosave && (w.moving() || (w.edit.kind == post.KindPage && was.Kind != post.KindPage))) {
		return canAdd(ctx, q, w, was)
	}
	return nil
}

// decideHow returns the core's decision on p1, w's post renamed, for the
// way w saves it, and the effects it decided; each refusal the core gives
// as the *InvalidError or *ConflictError the save answers with.
func decideHow(ctx context.Context, q *storedb.Queries, w saveWork, p1 post.Post) (post.Post, []post.Effect, error) {
	var decided []post.Effect
	var err error
	switch w.how {
	case HowSave:
		if _, scheduled := p1.State.(post.Scheduled); scheduled && p1.Kind == post.KindPage {
			return post.Post{}, nil, fmt.Errorf("%w: %w", &InvalidError{Field: FieldDate, Reason: NotAllowed}, post.ErrPageScheduled)
		}
		same, err := sameAsNewest(ctx, q, w.row.ID, w.edit.copy)
		if err != nil {
			return post.Post{}, nil, err
		}
		if !same {
			decided = []post.Effect{post.KeepRevision{As: post.RoleSaved}}
		}
		// A scheduled post saved with another future date publishes then.
		var moved []post.Effect
		p1, moved = post.Reschedule(p1, w.now)
		decided = append(decided, moved...)
	case HowPublish:
		p1, decided, err = post.Publish(p1, w.now)
		if errors.Is(err, post.ErrPageScheduled) {
			return post.Post{}, nil, fmt.Errorf("%w: %w", &InvalidError{Field: FieldDate, Reason: NotAllowed}, err)
		}
	case HowUnpublish:
		p1, decided, err = post.Unpublish(p1)
		if errors.Is(err, post.ErrIsDraft) {
			return post.Post{}, nil, fmt.Errorf("%w: %w", &ConflictError{}, err)
		}
	case HowAutosave:
	}
	if err != nil {
		return post.Post{}, nil, fmt.Errorf("the core refused a post's change for a reason app does not know, %s: %w", bug, err)
	}
	return p1, decided, nil
}

// decideKeptRevision prunes, through q, the revisions of w's post once
// one was kept, and queues it drawn again, in tx, when the inputs of the
// one kept changed while it was drawn.
func (p *Posts) decideKeptRevision(ctx context.Context, tx *sql.Tx, q *storedb.Queries, w saveWork) error {
	if err := prune(ctx, q, w.row.ID); err != nil {
		return err
	}
	return requeueIfChanged(ctx, tx, q, p.jobs, w)
}

// decideForReaders records, through q, in tx, what w, which made its
// post was into p1, with effects, changes for readers: the time its blogs
// changed, when readers see the change of a post published before or
// after; its public search document, for a publish, an update, an
// unpublish and a move, in this same transaction; and, for a move, the
// job that draws it again.
func (p *Posts) decideForReaders(ctx context.Context, tx *sql.Tx, q *storedb.Queries, w saveWork, was, p1 post.Post,
	effects []post.Effect,
) error {
	moving := w.moving()
	_, wasPublished := was.State.(post.Published)
	if _, published := p1.State.(post.Published); (published || wasPublished) && w.readersSee(was, p1, effects) {
		if err := blogsChanged(ctx, q, w.now, w.row.BlogID, w.placed.target.ID); err != nil {
			return err
		}
	}
	if _, published := p1.State.(post.Published); published || wasPublished || moving {
		if err := indexPublic(ctx, q, p.renderer, w.row.ID); err != nil {
			return err
		}
	}
	if moving {
		if err := queueRerender(ctx, tx, p.jobs, RerenderArgs{Scope: RerenderPost, ID: w.row.ID}); err != nil {
			return err
		}
	}
	return nil
}

// decideSends queues, through q, in tx, what w's save sends: its post's
// activities to other servers, from its federation state before, and its
// newsletter, by whether it had been public before, wasPublic.
func (p *Posts) decideSends(ctx context.Context, tx *sql.Tx, q *storedb.Queries, w saveWork, before postFed,
	wasPublic bool,
) error {
	if err := p.send.federatePost(ctx, tx, q, post.ID(w.row.ID), before, w.now); err != nil {
		return err
	}
	return p.send.queueNewsletter(ctx, tx, q, post.ID(w.row.ID), wasPublic, w.now)
}

// readersSee reports whether w, which made its post was into now, with
// effects, changes what readers see of it: its blog, state, kind, slug,
// menu place or date, or its public revision. A save of the working copy
// alone changes none of them.
func (w saveWork) readersSee(was, now post.Post, effects []post.Effect) bool {
	wasDate, wasDated := was.Date.Time()
	nowDate, nowDated := now.Date.Time()
	if w.moving() || post.StateName(was.State) != post.StateName(now.State) || was.Kind != now.Kind ||
		was.Slug != now.Slug || was.Menu != now.Menu || wasDated != nowDated || !wasDate.Equal(nowDate) {
		return true
	}
	for _, eff := range effects {
		switch e := eff.(type) {
		case post.KeepRevision:
			if e.As == post.RolePublic {
				return true
			}
		case post.RetireRevision:
			if e.Role == post.RolePublic {
				return true
			}
		case post.EndShareLink, post.QueuePublish, post.KeepOldSlug:
		}
	}
	return false
}

// canAdd returns a *ConflictError wrapping the core's reason when the blog w's
// post is to be in may not take it as its kind: counted without the post,
// when it is in that blog already.
func canAdd(ctx context.Context, q *storedb.Queries, w saveWork, was post.Post) error {
	n, err := q.CountPostsOfBlog(ctx, w.placed.target.ID)
	if err != nil {
		return fmt.Errorf("a blog's posts cannot be counted in the database: %w", err)
	}
	// The count's posts are posts and pages together, as the core's are
	// not.
	posts, pages := int(n.Posts-n.Pages), int(n.Pages)
	if !w.moving() {
		if was.Kind == post.KindPage {
			pages--
		} else {
			posts--
		}
	}
	kind := w.edit.kind
	if w.how == HowAutosave {
		kind = was.Kind
	}
	if err := post.CanAdd(kind, posts, pages); err != nil {
		return fmt.Errorf("%w: %w", &ConflictError{}, err)
	}
	return nil
}

// moving reports whether w moves its post to another blog.
func (w saveWork) moving() bool {
	return w.placed.target.ID != w.row.BlogID
}

// keepsOld reports whether w's post, which was was, keeps its current
// slug as an old one: as the core's rename decided, in effects, or, for a
// move, when it was published, so its old address in the blog it leaves
// can lead to it.
func (w saveWork) keepsOld(effects []post.Effect, was post.Post) bool {
	if w.moving() {
		_, published := was.State.(post.Published)
		return published
	}
	for _, e := range effects {
		if _, ok := e.(post.KeepOldSlug); ok {
			return true
		}
	}
	return false
}

// carryOut carries out effects for w's post, through q, in tx, but its
// old slugs, which writeSlug keeps, and reports whether a revision was
// kept.
func (p *Posts) carryOut(ctx context.Context, tx *sql.Tx, q *storedb.Queries, w saveWork, effects []post.Effect,
) (bool, error) {
	var kept bool
	for _, eff := range effects {
		switch e := eff.(type) {
		case post.KeepRevision:
			if err := keepRevision(ctx, q, w, e.As); err != nil {
				return false, err
			}
			kept = true
		case post.RetireRevision:
			if _, err := q.RetireRevision(ctx, storedb.RetireRevisionParams{PostID: w.row.ID, Role: e.Role.String()}); err != nil {
				return false, fmt.Errorf("a post's %s revision cannot be made a saved one in the database: %w", e.Role, err)
			}
		case post.EndShareLink:
			if _, err := q.DeleteShare(ctx, w.row.ID); err != nil {
				return false, fmt.Errorf("a post's share link cannot be deleted from the database: %w", err)
			}
		case post.QueuePublish:
			if _, err := p.jobs.InsertTxAt(ctx, tx, PublishArgs{Post: post.ID(w.row.ID)}, e.At); err != nil {
				return false, fmt.Errorf("the job that publishes a scheduled post cannot be queued: %w", err)
			}
		case post.KeepOldSlug:
		}
	}
	return kept, nil
}

// storeState stores p, decided at now, as the post id's, in the blog
// blog, through q: its kind, state, dates and menu place, and the tags
// its state records. Every change to a post's state goes through it: a
// writer's save and the publish job alike.
func storeState(ctx context.Context, q *storedb.Queries, id, blog int64, p post.Post, now time.Time) error {
	if err := setPostState(ctx, q, id, p, now); err != nil {
		return err
	}
	return recordTags(ctx, q, id, blog, p.State)
}

// setPostState stores p's kind, state, dates and menu place as the post id's,
// through q.
func setPostState(ctx context.Context, q *storedb.Queries, id int64, p post.Post, now time.Time) error {
	arg := storedb.SetPostStateParams{
		Kind: p.Kind.String(), State: post.StateName(p.State), UpdatedAt: now.UnixMilli(), ID: id,
	}
	if d, ok := p.Date.Time(); ok {
		arg.WriterDate = sql.NullInt64{Int64: d.UnixMilli(), Valid: true}
	}
	if f, ok := p.FirstPublic.Time(); ok {
		arg.FirstPublicAt = sql.NullInt64{Int64: f.UnixMilli(), Valid: true}
	}
	if s, ok := p.State.(post.Scheduled); ok {
		arg.ScheduledAt = sql.NullInt64{Int64: s.At.UnixMilli(), Valid: true}
	}
	if n, ok := p.Menu.Number(); ok {
		arg.MenuPlace = sql.NullInt64{Int64: int64(n), Valid: true}
	}
	switch n, err := q.SetPostState(ctx, arg); {
	case err != nil:
		return fmt.Errorf("a post's state cannot be saved in the database: %w", err)
	case n != 1:
		return fmt.Errorf("saving the state of the post %s, which the transaction read, changed %d rows, not 1, %s",
			p.PublicID, n, bug)
	}
	return nil
}

// blogsChanged records that what readers see of each of the blogs ids
// changed at now, through q: a published post left, joined or changed on
// their pages, which no time its rows hold may show, so that their pages'
// Last-Modified never moves back while what they show changes.
func blogsChanged(ctx context.Context, q *storedb.Queries, now time.Time, ids ...int64) error {
	for _, id := range ids {
		if err := q.SetBlogChangedAt(ctx, storedb.SetBlogChangedAtParams{ChangedAt: now.UnixMilli(), ID: id}); err != nil {
			return fmt.Errorf("when a blog changed cannot be saved in the database: %w", err)
		}
	}
	return nil
}

// siteChanged records that what the site's own pages list, the reader and
// the sitemap, changed at now, through q: a blog joined or left them,
// which no time its posts hold may show, so that their Last-Modified
// never moves back while what they list changes.
func siteChanged(ctx context.Context, q *storedb.Queries, now time.Time) error {
	if err := q.SiteChanged(ctx, now.UnixMilli()); err != nil {
		return fmt.Errorf("when the site's pages changed cannot be saved in the database: %w", err)
	}
	return nil
}
