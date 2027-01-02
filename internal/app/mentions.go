// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/riverqueue/river"

	"github.com/pisati-platform/pisati/internal/activitypub"
	"github.com/pisati-platform/pisati/internal/activitypub/webfinger"
	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

const (
	// maxMentionLookups is the most mentions of one post that are looked
	// up, the first ones written; more stay text, so that one post cannot
	// make Pisati notify a crowd.
	maxMentionLookups = 10
	// mentionLookupsAtOnce is how many of a post's mentions are looked up
	// at once.
	mentionLookupsAtOnce = 4
	// mentionLookupTimeout is how long the lookup of one mention may take,
	// its WebFinger lookup and the fetch of its account together.
	mentionLookupTimeout = 5 * time.Second
	// mentionWait is how long the federated copy of a post with mentions
	// waits for their lookups, at most: its fan-out is held that long.
	mentionWait = 30 * time.Second
	// maxMentionBytes is the longest mention post_mentions keeps; a longer
	// one is never found.
	maxMentionBytes = 512
)

// ResolveMentionsArgs are the arguments of the job that looks up the
// mentions of the post Post, queued when it becomes public with mentions,
// and when an edit of it while public adds one. It is queued once while
// one of it waits.
type ResolveMentionsArgs struct {
	Post post.ID `json:"post"`
}

// Kind returns resolve-mentions, the kind River runs
// ResolveMentionsWorker for.
func (ResolveMentionsArgs) Kind() string { return "resolve-mentions" }

// WaitingOnce marks the job as queued once while one of it waits.
func (ResolveMentionsArgs) WaitingOnce() {}

// ResolveMentionsDeps is what NewResolveMentionsWorker builds a
// ResolveMentionsWorker from, each required: the store the post is in;
// Fetcher, which looks up the accounts of other servers; Renderer, which
// draws the post again with its links, and whose core finds its mentions;
// Base, the site's address, whose host names the blogs of this site;
// Jobs, which queues the fan-out (jobs.Running in Pisati); and Clock.
type ResolveMentionsDeps struct {
	Store    *store.Store
	Fetcher  *Fetcher
	Renderer *Renderer
	Base     config.BaseURL
	Jobs     Jobs
	Clock    func() time.Time
}

// ResolveMentionsWorker runs the jobs that look up a post's mentions. Each
// takes the first maxMentionLookups mentions of the post's public
// revision; keeps, with no request, each account of another server that
// was found before; and looks the others up, mentionLookupsAtOnce at once,
// each within mentionLookupTimeout: a blog of this site that is on the
// fediverse from the database, with no request; an account of another
// server by WebFinger, then a signed fetch of its actor. A lookup that
// fails, for whatever reason, is a mention not found, which stays text;
// the job never fails for it. With federation off, nothing is looked up.
//
// It then draws the post's revisions again with the links of the mentions
// found, and, in one transaction, stores the mentions, the renders, and,
// while the post's Create has not fanned out, the inboxes of the accounts
// found in it, then queues its fan-out at once; so does an Update that
// waits for the mentions its edit added.
// A lookup that ends after the post was edited stores nothing, and is
// queued again for the post as it is now.
type ResolveMentionsWorker struct {
	river.WorkerDefaults[ResolveMentionsArgs]

	store    *store.Store
	fetcher  *Fetcher
	renderer *Renderer
	base     config.BaseURL
	jobs     Jobs
	clock    func() time.Time
}

// NewResolveMentionsWorker returns the worker d describes, or an error
// naming each of its fields that is missing.
func NewResolveMentionsWorker(d ResolveMentionsDeps) (*ResolveMentionsWorker, error) {
	var errs []error
	missing := func(what string) {
		errs = append(errs, fmt.Errorf("app.NewResolveMentionsWorker was given no %s, %s", what, bug))
	}
	if d.Store.DB() == nil {
		missing("store that store.Open returned")
	}
	if d.Fetcher.made() != nil {
		missing("Fetcher")
	}
	if d.Renderer == nil {
		missing("Renderer")
	}
	if d.Base == (config.BaseURL{}) {
		missing("base URL")
	}
	if d.Jobs == nil {
		missing("Jobs")
	}
	if d.Clock == nil {
		missing("clock")
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &ResolveMentionsWorker{
		store: d.Store, fetcher: d.Fetcher, renderer: d.Renderer, base: d.Base, jobs: d.Jobs, clock: d.Clock,
	}, nil
}

// Work runs the job j.
func (w *ResolveMentionsWorker) Work(ctx context.Context, j *river.Job[ResolveMentionsArgs]) error {
	id := j.Args.Post
	if id <= 0 {
		return river.JobCancel(fmt.Errorf("a lookup of mentions names the post %d, which is none, %s", id, bug))
	}
	mentions, blocked, rev, ok, err := w.mentionsOf(ctx, id)
	if err != nil || !ok {
		return err
	}
	known, err := w.foundBefore(ctx, id)
	if err != nil {
		return err
	}
	var found []foundMention
	var unknown []render.Mention
	for _, m := range mentions {
		if f, ok := known[strings.ToLower(m.String())]; ok {
			f.written = m.String()
			found = append(found, f)
			continue
		}
		unknown = append(unknown, m)
	}
	return w.keep(ctx, id, rev, append(found, w.lookUp(ctx, unknown, blocked)...))
}

// foundBefore returns the mentions of the post id that were found before
// and still name an account of another server, by what was written, in
// lower case, so that such a mention is not looked up again. A blog of
// this site is found again each time, with no request, so that one no
// longer on the fediverse is no longer linked.
func (w *ResolveMentionsWorker) foundBefore(ctx context.Context, id post.ID) (map[string]foundMention, error) {
	known := map[string]foundMention{}
	err := w.store.InReadTx(ctx, func(q *storedb.Queries) error {
		rows, err := q.PostMentions(ctx, int64(id))
		if err != nil {
			return fmt.Errorf("a post's mentions cannot be read from the database: %w", err)
		}
		for _, r := range rows {
			if r.ActorID.Valid {
				known[strings.ToLower(r.Written)] = foundMention{actor: r.ActorID, link: r.Link}
			}
		}
		return nil
	})
	return known, err
}

// blockedAccounts are the accounts a blog blocked: by handle, as
// exportHandle folds it, and by actor address.
type blockedAccounts struct{ handles, actors map[string]bool }

// blockedBy returns, through q, the accounts the blog blogID blocked.
func blockedBy(ctx context.Context, q *storedb.Queries, blogID int64) (blockedAccounts, error) {
	out := blockedAccounts{handles: map[string]bool{}, actors: map[string]bool{}}
	// One page holds them all: a blog cannot block more than MaxBlocks.
	blocks, err := q.BlocksOfBlog(ctx, storedb.BlocksOfBlogParams{BlogID: blogID, Max: MaxBlocks})
	if err != nil {
		return out, fmt.Errorf("a blog's blocks cannot be read from the database: %w", err)
	}
	for _, b := range blocks {
		out.handles[exportHandle(b.Handle)] = true
		out.actors[b.ActorIri] = true
	}
	return out, nil
}

// mentionsOf returns the mentions to look up of the post id, the first
// maxMentionLookups of its public revision, the accounts its blog blocked,
// which are not looked up, and that revision; and false when there is
// nothing to look up: federation is off, the post is not public, or the
// blog is not on the fediverse.
func (w *ResolveMentionsWorker) mentionsOf(ctx context.Context, id post.ID) ([]render.Mention, blockedAccounts, int64, bool, error) {
	var mentions []render.Mention
	var blocked blockedAccounts
	var rev int64
	ok := false
	err := w.store.InReadTx(ctx, func(q *storedb.Queries) error {
		set, err := federationIn(ctx, q)
		if err != nil || set.Federation != site.On {
			return err
		}
		row, err := q.PostFederationState(ctx, int64(id))
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("a post cannot be read from the database for its mentions: %w", err)
		}
		if row.Kind != post.KindPost.String() || row.State != post.StateName(post.Published{}) || row.PublicRevision == 0 {
			return nil
		}
		if on, err := federatesIn(ctx, q, row.Visibility, row.WriterState, row.Standing); err != nil || !on {
			return err
		}
		if mentions, err = publicMentions(ctx, q, w.renderer.core, row.PublicRevision); err != nil {
			return err
		}
		if blocked, err = blockedBy(ctx, q, row.BlogID); err != nil {
			return err
		}
		rev, ok = row.PublicRevision, true
		return nil
	})
	if len(mentions) > maxMentionLookups {
		mentions = mentions[:maxMentionLookups]
	}
	return mentions, blocked, rev, ok, err
}

// publicMentions returns, through q, the mentions core finds in the
// revision rev, as written.
func publicMentions(ctx context.Context, q *storedb.Queries, core *render.Renderer, rev int64) ([]render.Mention, error) {
	in, err := q.RevisionInputByID(ctx, rev)
	if err != nil {
		return nil, fmt.Errorf("a post's public revision cannot be read from the database: %w", err)
	}
	font, ok := render.ParseFont(in.Font)
	if !ok {
		return nil, errors.New("a revision's font in the database is not one")
	}
	mentions, err := core.Mentions(in.Body, font, mathsOf(in.Maths))
	if err != nil {
		return nil, fmt.Errorf("a post's mentions cannot be found: %w", err)
	}
	return mentions, nil
}

// mentionsWritten returns each of mentions as written.
func mentionsWritten(mentions []render.Mention) []string {
	out := make([]string, 0, len(mentions))
	for _, m := range mentions {
		out = append(out, m.String())
	}
	return out
}

// mentionsHeld returns the set of mentions, each as written, in lower
// case, as stored mentions are matched against those a text holds now.
func mentionsHeld(mentions []render.Mention) map[string]bool {
	out := make(map[string]bool, len(mentions))
	for _, m := range mentions {
		out[strings.ToLower(m.String())] = true
	}
	return out
}

// mentionsAdded reports whether mentions, those of a post's new public
// revision, hold one among the first maxMentionLookups that its previous
// public revision prev did not, in any case: an edit that added a mention
// to look up. When prev is no longer stored, every mention counts as
// added; the lookup then keeps those found before without a request.
func mentionsAdded(ctx context.Context, q *storedb.Queries, core *render.Renderer, prev int64,
	mentions []render.Mention,
) (bool, error) {
	mentions = mentions[:min(len(mentions), maxMentionLookups)]
	if len(mentions) == 0 {
		return false, nil
	}
	had, err := publicMentions(ctx, q, core, prev)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	held := mentionsHeld(had)
	for _, m := range mentions {
		if !held[strings.ToLower(m.String())] {
			return true, nil
		}
	}
	return false, nil
}

// foundMention is a mention that was found: as written, the remote
// account or the blog of this site it names, and its link.
type foundMention struct {
	written string
	actor   sql.NullInt64
	blog    sql.NullInt64
	link    string
}

// lookUp looks up each of mentions, mentionLookupsAtOnce at once, each
// within mentionLookupTimeout, and returns those found, in the order
// written. One that names an account of blocked is not found.
func (w *ResolveMentionsWorker) lookUp(ctx context.Context, mentions []render.Mention, blocked blockedAccounts) []foundMention {
	results := make([]foundMention, len(mentions))
	found := make([]bool, len(mentions))
	slots := make(chan struct{}, mentionLookupsAtOnce)
	var wg sync.WaitGroup
	for i, m := range mentions {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			limit, cancel := context.WithTimeout(ctx, mentionLookupTimeout)
			defer cancel()
			results[i], found[i] = w.find(limit, m.String(), blocked)
		})
	}
	wg.Wait()
	out := make([]foundMention, 0, len(mentions))
	for i, f := range results {
		if found[i] {
			out = append(out, f)
		}
	}
	return out
}

// find looks up the mention written, and returns it found, or false: a
// blog of this site that is on the fediverse, linked to its page, or the
// account of another server, linked to its actor. Any failure is a
// mention not found. An account of blocked is not fetched, and is not
// found: one named by the handle blocked is not looked up at all, and one
// named by another is known by its actor's address.
func (w *ResolveMentionsWorker) find(ctx context.Context, written string, blocked blockedAccounts) (foundMention, bool) {
	if len(written) > maxMentionBytes {
		return foundMention{}, false
	}
	h, err := webfinger.ParseHandle(written)
	if err != nil || blocked.handles[h.String()] {
		return foundMention{}, false
	}
	var f foundMention
	if h.Host() == strings.ToLower(w.base.Hostname()) {
		var ok bool
		if f, ok = w.findBlog(ctx, h); !ok {
			return foundMention{}, false
		}
	} else {
		// A lookup that fails is a mention not found, whatever the
		// reason: the account, or its server, is left as text.
		a, err := w.fetcher.Resolve(ctx, h, func(actor activitypub.IRI) bool { return blocked.actors[actor.String()] })
		if err != nil {
			return foundMention{}, false
		}
		f = foundMention{actor: sql.NullInt64{Int64: a.ID, Valid: true}, link: a.IRI.String()}
	}
	f.written = written
	// A link the renderer would refuse is a mention not found.
	if _, err := render.NewMentionLinks(map[string]string{written: f.link}); err != nil {
		return foundMention{}, false
	}
	return f, true
}

// findBlog returns the blog of this site the handle h names, linked to
// its page, when it is on the fediverse; the site's own actor is none.
func (w *ResolveMentionsWorker) findBlog(ctx context.Context, h webfinger.Handle) (foundMention, bool) {
	name, err := blog.ParseName(h.User())
	if err != nil {
		return foundMention{}, false
	}
	var f foundMention
	ok := false
	if err := w.store.InReadTx(ctx, func(q *storedb.Queries) error {
		row, err := q.FederationBlogByName(ctx, name.String())
		if err != nil {
			return err
		}
		if ok, err = federatesIn(ctx, q, row.Visibility, row.State, row.Standing); err != nil || !ok {
			return err
		}
		f = foundMention{
			blog: sql.NullInt64{Int64: row.ID, Valid: true},
			link: w.base.String() + address.Path(w.renderer.mode, address.BlogHome{Blog: name}),
		}
		return nil
	}); err != nil {
		return foundMention{}, false
	}
	return f, ok
}

// keep draws the revisions of the post id again with the links of found,
// outside any transaction, as drawing maths may take seconds; then, in
// one transaction, stores found as the post's mentions, in place of any
// it had, and each render whose inputs are still those it was drawn from;
// and adds the inboxes of the accounts found to the post's Create and
// Updates while they have not fanned out, queueing their fan-outs at
// once. A render dropped,
// or one whose maths was left undrawn for a reason that passes, has its
// post's rerender job draw it again, from the links stored. When the
// post's public revision is no longer rev, the one found was looked up
// in, as when it was edited meanwhile, it stores and sends nothing, and
// queues the lookup again, of the revision readers see now.
func (w *ResolveMentionsWorker) keep(ctx context.Context, id post.ID, rev int64, found []foundMention) error {
	links, err := linksOfFound(found)
	if err != nil {
		return err
	}
	r := w.renderer
	var read batch
	var embeds render.EmbedHosts
	if err := w.store.InReadTx(ctx, func(q *storedb.Queries) error {
		var err error
		if embeds, err = loadEmbeds(ctx, q); err != nil {
			return err
		}
		read, err = readBatch(ctx, q, r.fingerprint(), RerenderArgs{Scope: RerenderPost, ID: int64(id)})
		return err
	}); err != nil {
		return err
	}
	read.links[int64(id)] = links
	revs, _, err := r.drawBatch(ctx, read, embeds)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	now := w.clock()
	return inSQLTx(ctx, w.store, func(tx *sql.Tx, q *storedb.Queries, _ *opLog) error {
		switch row, err := q.PostFederationState(ctx, int64(id)); {
		case errors.Is(err, sql.ErrNoRows):
			return nil
		case err != nil:
			return fmt.Errorf("a post cannot be read from the database for its mentions: %w", err)
		case row.PublicRevision != rev:
			_, err := w.jobs.InsertTx(ctx, tx, ResolveMentionsArgs{Post: id})
			return err
		}
		if err := storeMentions(ctx, q, id, found, now); err != nil {
			return err
		}
		_, dropped, err := storeRenders(ctx, q, r, embeds, revs, nil, now)
		if err != nil {
			return err
		}
		if mentionsLeftUndrawn(dropped, revs, read) {
			if err := queueRerender(ctx, tx, w.jobs, RerenderArgs{Scope: RerenderPost, ID: int64(id)}); err != nil {
				return err
			}
		}
		return w.notify(ctx, tx, q, id)
	})
}

// mentionsLeftUndrawn reports whether keep leaves a revision of read
// undrawn, so that the post's rerender job draws it again: a render
// dropped, as dropped says, one of revs whose maths was left undrawn for
// a reason that passes, or a revision read but not drawn.
func mentionsLeftUndrawn(dropped bool, revs []renderedRevision, read batch) bool {
	return dropped || anyTransient(revs) || read.more || len(revs) < len(read.revisions)
}

// storeMentions stores found as the mentions of the post id, through q,
// found at now, in place of those it had.
func storeMentions(ctx context.Context, q *storedb.Queries, id post.ID, found []foundMention, now time.Time) error {
	if _, err := q.DeletePostMentions(ctx, int64(id)); err != nil {
		return fmt.Errorf("a post's mentions cannot be deleted from the database: %w", err)
	}
	for _, f := range found {
		if err := q.UpsertPostMention(ctx, storedb.UpsertPostMentionParams{
			PostID: int64(id), Written: f.written, ActorID: f.actor, BlogID: f.blog, Link: f.link, ResolvedAt: now.UnixMilli(),
		}); err != nil {
			return fmt.Errorf("a post's mention cannot be saved in the database: %w", err)
		}
	}
	return nil
}

// notify adds, through q, in tx, the inboxes of the remote accounts the
// post id mentions, but those its blog blocked, to each of its Create and
// Updates that has not fanned out, and queues each one's fan-out at once:
// the one held for the lookups then finds it fanned out, and stops. One
// that has fanned out already, as when the lookups ended after its wait,
// is sent as it went: the accounts found late get nothing more.
func (w *ResolveMentionsWorker) notify(ctx context.Context, tx *sql.Tx, q *storedb.Queries, id post.ID) error {
	waiting, err := q.WaitingActivitiesOfPost(ctx, sql.NullInt64{Int64: int64(id), Valid: true})
	if err != nil {
		return fmt.Errorf("a post's Create and Updates cannot be read from the outbox: %w", err)
	}
	if len(waiting) == 0 {
		return nil
	}
	row, err := q.PostFederationState(ctx, int64(id))
	if err != nil {
		return fmt.Errorf("a post cannot be read from the database for its mentions: %w", err)
	}
	for _, activity := range waiting {
		if _, err := q.InsertMentionRecipients(ctx, storedb.InsertMentionRecipientsParams{
			OutboxID: activity, PostID: int64(id), BlogID: row.BlogID,
		}); err != nil {
			return fmt.Errorf("the inboxes of a post's mentions cannot be saved in the outbox: %w", err)
		}
		if _, err := w.jobs.InsertTx(ctx, tx, FederateArgs{Outbox: activity}); err != nil {
			return err
		}
	}
	return nil
}

// mentionLinks are the links of the mentions of a post that were found,
// as the renderer takes them, and key, which names them all, so that two
// sets of links are equal exactly when their keys are.
type mentionLinks struct {
	links render.MentionLinks
	key   string
}

// linksOf returns, through q, the links of the mentions of the post id
// that were found.
func linksOf(ctx context.Context, q *storedb.Queries, id int64) (mentionLinks, error) {
	rows, err := q.PostMentions(ctx, id)
	if err != nil {
		return mentionLinks{}, fmt.Errorf("a post's mentions cannot be read from the database: %w", err)
	}
	found := make([]foundMention, len(rows))
	for i, r := range rows {
		found[i] = foundMention{written: r.Written, link: r.Link}
	}
	links, err := linksOfFound(found)
	if err != nil {
		return mentionLinks{}, fmt.Errorf("a post's mentions in the database are not ones Pisati stores: %w", err)
	}
	return links, nil
}

// linksOfFound returns the links of found, keyed in the order of what was
// written, as the database orders them.
func linksOfFound(found []foundMention) (mentionLinks, error) {
	sorted := slices.SortedFunc(slices.Values(found), func(a, b foundMention) int { return cmp.Compare(a.written, b.written) })
	m := make(map[string]string, len(sorted))
	var key strings.Builder
	for _, f := range sorted {
		m[f.written] = f.link
		// Neither holds a space: NewMentionLinks refuses one in either.
		key.WriteString(f.written + " " + f.link + " ")
	}
	links, err := render.NewMentionLinks(m)
	if err != nil {
		return mentionLinks{}, err
	}
	return mentionLinks{links: links, key: key.String()}, nil
}
