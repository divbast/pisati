// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/riverqueue/river"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/jobs"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// RerenderBatch is the most revisions and blogs one try of a rerender
// job draws again, in one transaction: the write lock is held briefly.
const RerenderBatch = 100

// RerenderTryLimit is how long a try of a rerender job begins new rows:
// one begun before it has passed is finished, within the maths engine's
// 5 s a post, and the try then stores what it drew. It is well within
// River's 5 min a try, so a batch of slow posts is drawn over several
// tries rather than cut off and tried again whole.
const RerenderTryLimit = 2 * time.Minute

// The bounds on the retries of a rerender try that dropped a render whose
// inputs changed while it ran: the job is tried again from the same place
// after RerenderRetryDelay, doubling after each, at most RerenderMaxRetries
// times; then it goes on past the row, which the change's own job draws.
const (
	RerenderRetryDelay = 5 * time.Second
	RerenderMaxRetries = 5
)

// RerenderScope is which stored renders a rerender job draws again.
// Its values are spelt as a job's arguments hold them. The zero
// RerenderScope is none, which a job refuses.
type RerenderScope string

// The scopes.
const (
	// RerenderStale is every render an older renderer made: queued by
	// serve as it starts.
	RerenderStale RerenderScope = "stale"
	// RerenderUser is every render of an account's posts and blogs, ID:
	// queued when its trust changes.
	RerenderUser RerenderScope = "user"
	// RerenderBlog is every render of a blog's posts and its own texts,
	// ID: queued when its maths switch changes.
	RerenderBlog RerenderScope = "blog"
	// RerenderEmbeds is every render of the writers with the safe set:
	// queued when the embed-host list changes.
	RerenderEmbeds RerenderScope = "embeds"
	// RerenderPost is every revision of a post, ID: queued when it moves
	// to another blog, and when a save or another scope's try left a span
	// of its maths undrawn for a reason that passes.
	RerenderPost RerenderScope = "post"
)

// RerenderPart is which of a scope's renders a try draws: its revisions,
// then its blogs' descriptions, signatures and CSS. The zero RerenderPart
// is the revisions, where every job starts.
type RerenderPart string

// The parts.
const (
	// RerenderRevisions is the scope's revisions: the zero RerenderPart.
	RerenderRevisions RerenderPart = ""
	// RerenderBlogs is the scope's blogs, once its revisions are done.
	RerenderBlogs RerenderPart = "blogs"
)

// RerenderArgs are a rerender job's arguments: its scope, the ID of the
// account, blog or post the scope names (0 for stale and embeds), and
// where the try starts: the part, and After, the last ID the try before
// it drew. A job is queued once by its arguments while one with the same
// waits, and again while one runs.
type RerenderArgs struct {
	Scope RerenderScope `json:"scope"`
	ID    int64         `json:"id"`
	After int64         `json:"after"`
	Part  RerenderPart  `json:"part,omitempty"`
}

// Kind returns rerender, the kind River runs RerenderWorker for.
func (RerenderArgs) Kind() string { return "rerender" }

// WaitingOnce has the job queued once by its arguments while one with the
// same waits, but again while one runs: a change that commits as a job
// draws its rows gets a job of its own (jobs.WaitingOnce).
func (RerenderArgs) WaitingOnce() {}

// check returns an error, a bug, for arguments no rerender job takes.
func (a RerenderArgs) check() error {
	switch a.Scope {
	case RerenderStale, RerenderEmbeds:
		if a.ID != 0 {
			return fmt.Errorf("a rerender job of scope %s names the ID %d, which it takes none of, %s", a.Scope, a.ID, bug)
		}
	case RerenderUser, RerenderBlog, RerenderPost:
		if a.ID <= 0 {
			return fmt.Errorf("a rerender job of scope %s names no ID, %s", a.Scope, bug)
		}
	default:
		return fmt.Errorf("a rerender job has the scope %q, which is none, %s", a.Scope, bug)
	}
	switch a.Part {
	case RerenderRevisions:
	case RerenderBlogs:
		if a.Scope == RerenderPost {
			return fmt.Errorf("a rerender job of scope post asks for blogs, which it has none of, %s", bug)
		}
	default:
		return fmt.Errorf("a rerender job has the part %q, which is none, %s", a.Part, bug)
	}
	if a.After < 0 {
		return fmt.Errorf("a rerender job starts after %d, below every ID, %s", a.After, bug)
	}
	return nil
}

// hasBlogs reports whether the scope of a holds blogs' texts: every one
// but a post's.
func (a RerenderArgs) hasBlogs() bool { return a.Scope != RerenderPost }

// queueRerender queues a rerender job with a through j, in tx, the
// transaction of the change that causes it. A job with the same arguments
// waiting already is enough, and changes nothing.
func queueRerender(ctx context.Context, tx *sql.Tx, j Jobs, a RerenderArgs) error {
	if j == nil {
		return fmt.Errorf("a rerender job of scope %s must be queued, but nothing queues jobs here, %s", a.Scope, bug)
	}
	if err := a.check(); err != nil {
		return err
	}
	if _, err := j.InsertTx(ctx, tx, a); err != nil {
		return fmt.Errorf("the job that draws posts again cannot be queued: %w", err)
	}
	return nil
}

// RerenderWorker runs rerender jobs: each try draws again at most
// RerenderBatch of its scope's revisions and blogs, those with IDs above
// its After, in order, for at most RerenderTryLimit, and queues the next
// try, in the same transaction, while more remain. It renders outside the
// transaction, then, inside it, reads each row again by its ID and stores
// each render whose inputs still render the same: its text, its trust and
// its stamp. A row whose inputs changed meanwhile, and whose stored render
// is not fresh for them, has the try store the others and the job tried
// again from the same place, after RerenderRetryDelay, doubling, at most
// RerenderMaxRetries times; after that the job goes on past it, as the
// change queued a job of its own. A row whose stored render is fresh for
// its new inputs, as a save stores one, is done. A revision whose maths
// was left undrawn for a reason that passes is stored as drawn; a post's
// job is then tried again as for a changed row, and any other scope's
// queues that post's job.
// A blog's CSS is rewritten again when the role it was rewritten for gives
// another trust than its writer's.
type RerenderWorker struct {
	river.WorkerDefaults[RerenderArgs]

	r *Renderer
}

// NewRerenderWorker returns the worker of rerender jobs, which renders
// with r, or an error for a nil r.
func NewRerenderWorker(r *Renderer) (*RerenderWorker, error) {
	if r == nil {
		return nil, errors.New("app.NewRerenderWorker was given no Renderer, " + bug)
	}
	return &RerenderWorker{r: r}, nil
}

// Work runs one try of the job j. Arguments no rerender job takes cancel
// it, as no try would do better.
func (w *RerenderWorker) Work(ctx context.Context, j *river.Job[RerenderArgs]) error {
	a := j.Args
	if err := a.check(); err != nil {
		return river.JobCancel(err)
	}
	return w.r.rerender(ctx, a, retriesOf(j.Metadata))
}

// retriesOf returns how many times River has snoozed the job whose
// metadata is metadata: the count River keeps as snoozes, 0 when it has
// none or it cannot be read.
func retriesOf(metadata []byte) int {
	var m struct {
		Snoozes int `json:"snoozes"`
	}
	if err := json.Unmarshal(metadata, &m); err != nil {
		return 0
	}
	return m.Snoozes
}

// revisionFields are what renders a revision again, as the queries that
// find them return them.
type revisionFields = struct {
	ID           int64
	Body         string
	Font         string
	Lang         string
	Dir          string
	PostID       int64
	PostPublicID string
	BlogName     string
	Maths        int64
	WriterRole   string
}

// revisionInput is a revision to draw again, with every input of its
// render: two are equal exactly when their renders are.
type revisionInput revisionFields

// blogFields are what renders a blog's texts again, as the queries that
// find them return them.
type blogFields = struct {
	ID           int64
	PublicID     string
	Name         string
	Description  string
	Signature    string
	AccentHue    int64
	WriterRole   string
	CSSSource    sql.NullString
	CSSRole      sql.NullString
	CSSUpdatedAt sql.NullInt64
}

// blogInput is a blog whose texts are to be drawn again, with every
// input of their renders.
type blogInput blogFields

// revisionsOf returns rows as revisionInputs.
func revisionsOf[R ~revisionFields](rows []R, err error) ([]revisionInput, error) {
	if err != nil {
		return nil, fmt.Errorf("the revisions to draw again cannot be read from the database: %w", err)
	}
	out := make([]revisionInput, len(rows))
	for i, r := range rows {
		out[i] = revisionInput(r)
	}
	return out, nil
}

// blogsOf returns rows as blogInputs.
func blogsOf[R ~blogFields](rows []R, err error) ([]blogInput, error) {
	if err != nil {
		return nil, fmt.Errorf("the blogs to draw again cannot be read from the database: %w", err)
	}
	out := make([]blogInput, len(rows))
	for i, r := range rows {
		out[i] = blogInput(r)
	}
	return out, nil
}

// revisionInputs returns at most most of a's revisions above after; for
// the stale scope, those made by an older renderer, or with libraries
// other than fp names.
func revisionInputs(ctx context.Context, q *storedb.Queries, fp render.Fingerprint, a RerenderArgs, after,
	most int64,
) ([]revisionInput, error) {
	switch a.Scope {
	case RerenderStale:
		return revisionsOf(q.StaleRevisionInputs(ctx, storedb.StaleRevisionInputsParams{
			Version: int64(render.CurrentVersion), Fingerprint: fp.String(), After: after, Most: most,
		}))
	case RerenderUser:
		return revisionsOf(q.UserRevisionInputs(ctx, storedb.UserRevisionInputsParams{UserID: a.ID, After: after, Most: most}))
	case RerenderBlog:
		return revisionsOf(q.BlogRevisionInputs(ctx, storedb.BlogRevisionInputsParams{BlogID: a.ID, After: after, Most: most}))
	case RerenderEmbeds:
		return revisionsOf(q.SafeRevisionInputs(ctx, storedb.SafeRevisionInputsParams{After: after, Most: most}))
	case RerenderPost:
		return revisionsOf(q.PostRevisionInputs(ctx, storedb.PostRevisionInputsParams{PostID: a.ID, After: after, Most: most}))
	}
	return nil, fmt.Errorf("a rerender job has the scope %q, which is none, %s", a.Scope, bug)
}

// blogInputs returns at most most of a's blogs above after, the stale
// ones as revisionInputs reads them.
func blogInputs(ctx context.Context, q *storedb.Queries, fp render.Fingerprint, a RerenderArgs, after,
	most int64,
) ([]blogInput, error) {
	switch a.Scope {
	case RerenderStale:
		return blogsOf(q.StaleBlogInputs(ctx, storedb.StaleBlogInputsParams{
			Version: int64(render.CurrentVersion), Fingerprint: fp.String(), After: after, Most: most,
		}))
	case RerenderUser:
		return blogsOf(q.UserBlogInputs(ctx, storedb.UserBlogInputsParams{UserID: a.ID, After: after, Most: most}))
	case RerenderBlog:
		return blogsOf(q.BlogBlogInputs(ctx, storedb.BlogBlogInputsParams{BlogID: a.ID, After: after, Most: most}))
	case RerenderEmbeds:
		return blogsOf(q.SafeBlogInputs(ctx, storedb.SafeBlogInputsParams{After: after, Most: most}))
	case RerenderPost:
		return nil, nil
	}
	return nil, fmt.Errorf("a rerender job has the scope %q, which is none, %s", a.Scope, bug)
}

// batch is what one try reads: the revisions and blogs it draws again,
// and where the next try starts, if one is needed.
type batch struct {
	revisions []revisionInput
	// links are the links of the mentions found of each post of
	// revisions, by its ID.
	links map[int64]mentionLinks
	blogs []blogInput
	next  RerenderArgs
	more  bool
}

// readBatch reads the try of a's revisions and blogs, through q, at most
// RerenderBatch of them in all: the revisions above a.After first, then,
// with what is left of the batch, the blogs from the first. A render made
// with libraries other than fp names is stale.
func readBatch(ctx context.Context, q *storedb.Queries, fp render.Fingerprint, a RerenderArgs) (batch, error) {
	b := batch{links: map[int64]mentionLinks{}}
	left := int64(RerenderBatch)
	if a.Part == RerenderRevisions {
		revs, err := revisionInputs(ctx, q, fp, a, a.After, left)
		if err != nil {
			return batch{}, err
		}
		b.revisions = revs
		for _, r := range revs {
			if _, ok := b.links[r.PostID]; ok {
				continue
			}
			if b.links[r.PostID], err = linksOf(ctx, q, r.PostID); err != nil {
				return batch{}, err
			}
		}
		if int64(len(revs)) == left {
			b.next, b.more = RerenderArgs{Scope: a.Scope, ID: a.ID, After: revs[len(revs)-1].ID}, true
			return b, nil
		}
		left -= int64(len(revs))
	}
	if !a.hasBlogs() {
		return b, nil
	}
	blogs, err := blogInputs(ctx, q, fp, a, blogsAfter(a), left)
	if err != nil {
		return batch{}, err
	}
	b.blogs = blogs
	if int64(len(blogs)) == left {
		b.next, b.more = RerenderArgs{Scope: a.Scope, ID: a.ID, After: blogs[len(blogs)-1].ID, Part: RerenderBlogs}, true
	}
	return b, nil
}

// renderedRevision is a revision drawn again, and the input it was drawn
// from.
type renderedRevision struct {
	in    revisionInput
	links string
	cols  renderColumns
	maths mathsOutcome
}

// renderedBlog is a blog's texts drawn again, and the input they were
// drawn from.
type renderedBlog struct {
	in          blogInput
	texts       blogTextsDrawn
	css         render.BlogCSS
	rewrite     bool
	fingerprint render.Fingerprint
}

// rerender runs one try of a rerender job with arguments a: see
// RerenderWorker.
func (r *Renderer) rerender(ctx context.Context, a RerenderArgs, retries int) error {
	var read batch
	var embeds render.EmbedHosts
	if err := r.store.InReadTx(ctx, func(q *storedb.Queries) error {
		var err error
		if embeds, err = loadEmbeds(ctx, q); err != nil {
			return err
		}
		read, err = readBatch(ctx, q, r.fingerprint(), a)
		return err
	}); err != nil {
		return err
	}
	revs, blogs, err := r.drawBatch(ctx, read, embeds)
	if err != nil {
		return err
	}
	// A render under an ended context shows its maths as TeX: none of
	// them is stored.
	if err := ctx.Err(); err != nil {
		return err
	}
	next, more := nextTry(a, read, revs, blogs)
	again := false
	if err := inSQLTx(ctx, r.store, func(tx *sql.Tx, q *storedb.Queries, ops *opLog) error {
		n, stale, err := storeRenders(ctx, q, r, embeds, revs, blogs, r.clock())
		if err != nil {
			return err
		}
		if err := queueTransientPosts(ctx, tx, a, revs); err != nil {
			return err
		}
		again = rerenderAgain(a, retries, revs, stale, more, next)
		if more && !again {
			if err := queueRerender(ctx, tx, jobs.Running{}, next); err != nil {
				return err
			}
		}
		log, scope, left := r.log, a.Scope, more || again
		ops.add(func(ctx context.Context) {
			log.InfoContext(ctx, "posts were drawn again", "scope", string(scope), "rendered", n, "left", left)
		})
		return nil
	}); err != nil {
		return err
	}
	if again {
		return river.JobSnooze(RerenderRetryDelay << min(retries, RerenderMaxRetries))
	}
	return nil
}

// queueTransientPosts queues, in tx, the job of each post of revs whose
// maths was left undrawn for a reason that passes, for a job a of a scope
// wider than a post: such a render is stored as drawn, as a save stores
// one, and its post's own job draws it again, as a wider scope's next try
// would no longer find it, and would draw its whole batch again.
func queueTransientPosts(ctx context.Context, tx *sql.Tx, a RerenderArgs, revs []renderedRevision) error {
	if a.Scope == RerenderPost {
		return nil
	}
	for _, post := range transientPosts(revs) {
		if err := queueRerender(ctx, tx, jobs.Running{}, RerenderArgs{Scope: RerenderPost, ID: post}); err != nil {
			return err
		}
	}
	return nil
}

// rerenderAgain reports whether the job a, on its try after retries
// retries, which drew revs, runs again from the same place: a render
// dropped because its inputs changed, and stale for them, as stale says,
// or, in a post's job, one whose maths was left undrawn for a reason that
// passes, is drawn again by this same job a bounded number of times; past
// them, the change's own job, or the next change, draws it. A job whose
// next try, when there is more, as more says, is next, the same as a,
// runs again too.
func rerenderAgain(a RerenderArgs, retries int, revs []renderedRevision, stale, more bool, next RerenderArgs) bool {
	retry := stale || (a.Scope == RerenderPost && anyTransient(revs))
	return (retry && retries < RerenderMaxRetries) || (more && next == a)
}

// drawBatch draws read's revisions, then its blogs, in order, under
// embeds, until RerenderTryLimit has passed since it began: a row begun
// before then is finished, so that a try ends well within the time River
// gives it, and the next try goes on from the first row not drawn.
func (r *Renderer) drawBatch(ctx context.Context, read batch, embeds render.EmbedHosts) ([]renderedRevision,
	[]renderedBlog, error,
) {
	limit, cancel := context.WithTimeout(ctx, RerenderTryLimit)
	defer cancel()
	revs := make([]renderedRevision, 0, len(read.revisions))
	for _, in := range read.revisions {
		if limit.Err() != nil {
			return revs, nil, nil
		}
		links := read.links[in.PostID]
		cols, outcome, err := r.rerenderRevision(ctx, in, embeds, links.links)
		if err != nil {
			return nil, nil, err
		}
		revs = append(revs, renderedRevision{in: in, links: links.key, cols: cols, maths: outcome})
		r.rowDone(ctx)
	}
	blogs := make([]renderedBlog, 0, len(read.blogs))
	for _, in := range read.blogs {
		if limit.Err() != nil {
			break
		}
		done, err := r.rerenderBlog(ctx, in, embeds)
		if err != nil {
			return nil, nil, err
		}
		blogs = append(blogs, done)
		r.rowDone(ctx)
	}
	return revs, blogs, nil
}

// anyTransient reports whether any of revs left a span of its maths
// undrawn for a reason that passes.
func anyTransient(revs []renderedRevision) bool {
	for _, r := range revs {
		if r.maths == mathsTransient {
			return true
		}
	}
	return false
}

// transientPosts returns the internal IDs of the posts of revs whose
// maths was left undrawn for a reason that passes, each once, in order.
func transientPosts(revs []renderedRevision) []int64 {
	var out []int64
	for _, r := range revs {
		if r.maths == mathsTransient && !slices.Contains(out, r.in.PostID) {
			out = append(out, r.in.PostID)
		}
	}
	return out
}

// nextTry returns where the try after one with arguments a, which read
// read and drew revs and blogs, starts, and whether one is needed: after
// the last row drawn, or, with every row of a full batch drawn, after the
// batch. It is a itself when the try drew no row at all.
func nextTry(a RerenderArgs, read batch, revs []renderedRevision, blogs []renderedBlog) (RerenderArgs, bool) {
	switch {
	case len(revs) == len(read.revisions) && len(blogs) == len(read.blogs):
		return read.next, read.more
	case len(revs) < len(read.revisions):
		if len(revs) == 0 {
			return a, true
		}
		return RerenderArgs{Scope: a.Scope, ID: a.ID, After: revs[len(revs)-1].in.ID}, true
	case len(blogs) > 0:
		return RerenderArgs{Scope: a.Scope, ID: a.ID, After: blogs[len(blogs)-1].in.ID, Part: RerenderBlogs}, true
	}
	// Every revision drawn, and no blog.
	return RerenderArgs{Scope: a.Scope, ID: a.ID, After: blogsAfter(a), Part: RerenderBlogs}, true
}

// revisionKey is what a revision's render depends on: its text, where it
// sits, the links of its post's mentions, and the stamp of its other
// inputs. Two inputs with equal keys render the same, whatever the
// writer's role spells.
type revisionKey struct {
	body, font, lang, dir, post, blog string
	links                             string
	stamp                             Stamp
}

// keyOf returns in's key under embeds, with the mention links whose key
// is links, for renders made with the libraries fp names.
func (in revisionInput) keyOf(fp render.Fingerprint, embeds render.EmbedHosts, links string) revisionKey {
	m := render.MathsOff
	if in.Maths == 1 {
		m = render.MathsOn
	}
	return revisionKey{
		body: in.Body, font: in.Font, lang: in.Lang, dir: in.Dir, post: in.PostPublicID, blog: in.BlogName, links: links,
		stamp: RenderStamp(fp, trustOfRole(in.WriterRole), m, embeds),
	}
}

// blogKey is what a blog's rendered texts and CSS depend on.
type blogKey struct {
	public, name, description, signature string
	hue                                  int64
	stamp                                Stamp
	css                                  sql.NullString
	cssTrust                             render.Trust
	cssSaved                             sql.NullInt64
}

// keyOf returns in's key under embeds, for renders made with the
// libraries fp names.
func (in blogInput) keyOf(fp render.Fingerprint, embeds render.EmbedHosts) blogKey {
	return blogKey{
		public: in.PublicID, name: in.Name, description: in.Description, signature: in.Signature, hue: in.AccentHue,
		stamp: BlogTextsStamp(fp, trustOfRole(in.WriterRole), embeds), css: in.CSSSource,
		cssTrust: trustOfRole(in.CSSRole.String), cssSaved: in.CSSUpdatedAt,
	}
}

// storeRenders stores, through q, each of revs and blogs whose inputs
// still render as they did when it was drawn under embeds, reading each
// row again by its ID and the embed hosts again, in the write
// transaction. It returns how many it stored, and whether it dropped any
// whose inputs changed and whose stored render is not fresh for them. A
// row deleted since is neither. Each revision and blog it stores records
// that it changed at at. The renders are keyed by r's fingerprint, and
// a public revision's search document is written again with r.
func storeRenders(ctx context.Context, q *storedb.Queries, r *Renderer, embeds render.EmbedHosts,
	revs []renderedRevision, blogs []renderedBlog, at time.Time,
) (int, bool, error) {
	fp := r.fingerprint()
	now, err := loadEmbeds(ctx, q)
	if err != nil {
		return 0, false, err
	}
	revsStored, revsDropped, err := storeRevisionRenders(ctx, q, r, fp, embeds, now, revs, at)
	if err != nil {
		return 0, false, err
	}
	blogsStored, blogsDropped, err := storeBlogRenders(ctx, q, fp, embeds, now, blogs, at)
	if err != nil {
		return 0, false, err
	}
	return revsStored + blogsStored, revsDropped || blogsDropped, nil
}

// storeRevisionRenders stores the renders of revs for storeRenders, under
// the fingerprint fp, each drawn under embeds, with now the embed hosts
// read in the write transaction.
func storeRevisionRenders(ctx context.Context, q *storedb.Queries, r *Renderer, fp render.Fingerprint,
	embeds, now render.EmbedHosts, revs []renderedRevision, at time.Time,
) (int, bool, error) {
	stored, dropped := 0, false
	for _, rev := range revs {
		row, err := q.RevisionInputByID(ctx, rev.in.ID)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return 0, false, fmt.Errorf("a revision drawn again cannot be read from the database: %w", err)
		}
		links, err := linksOf(ctx, q, row.PostID)
		if err != nil {
			return 0, false, err
		}
		if key := revisionInput(row).keyOf(fp, now, links.key); key != rev.in.keyOf(fp, embeds, rev.links) {
			fresh, err := revisionFresh(ctx, q, rev.in.ID, row.WriterRole, key.stamp)
			if err != nil {
				return 0, false, err
			}
			dropped = dropped || !fresh
			continue
		}
		// What the render was made for, now: a role of the same trust is
		// the one stored.
		rev.cols.role = row.WriterRole
		if err := setRevisionRender(ctx, q, r, rev.in.ID, rev.cols, at); err != nil {
			return 0, false, err
		}
		stored++
	}
	return stored, dropped, nil
}

// storeBlogRenders stores the texts of blogs for storeRenders, under the
// fingerprint fp, each drawn under embeds, with now the embed hosts read
// in the write transaction.
func storeBlogRenders(ctx context.Context, q *storedb.Queries, fp render.Fingerprint, embeds, now render.EmbedHosts,
	blogs []renderedBlog, at time.Time,
) (int, bool, error) {
	stored, dropped := 0, false
	for _, b := range blogs {
		row, err := q.BlogInputByID(ctx, b.in.ID)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return 0, false, fmt.Errorf("a blog drawn again cannot be read from the database: %w", err)
		}
		if key := blogInput(row).keyOf(fp, now); key != b.in.keyOf(fp, embeds) {
			fresh, err := blogFresh(ctx, q, b.in.ID, row.WriterRole, key.stamp)
			if err != nil {
				return 0, false, err
			}
			dropped = dropped || !fresh
			continue
		}
		b.in.WriterRole = row.WriterRole
		if err := setBlogRender(ctx, q, b, BlogTextsStamp(fp, trustOfRole(row.WriterRole), now), at); err != nil {
			return 0, false, err
		}
		stored++
	}
	return stored, dropped, nil
}

// revisionFresh reports whether the render stored for the revision id is
// fresh, by Fresh's rule, for its writer's role now, writer, and the stamp
// a render made now would have, current.
func revisionFresh(ctx context.Context, q *storedb.Queries, id int64, writer string, current Stamp) (bool, error) {
	made, err := q.RevisionRenderMade(ctx, id)
	if err != nil {
		return false, fmt.Errorf("a revision's render cannot be read from the database: %w", err)
	}
	return freshAs(made.RendererVersion, made.RenderedRole, made.RenderStamp, writer, current), nil
}

// blogFresh reports whether the texts stored for the blog id are fresh,
// by Fresh's rule, for its writer's role now, writer, and the stamp texts
// made now would have, current, and its CSS, if any, rewritten for the
// writer's trust.
func blogFresh(ctx context.Context, q *storedb.Queries, id int64, writer string, current Stamp) (bool, error) {
	made, err := q.BlogRenderMade(ctx, id)
	if err != nil {
		return false, fmt.Errorf("a blog's render cannot be read from the database: %w", err)
	}
	if made.CSSRole.Valid && trustOfRole(made.CSSRole.String) != trustOfRole(writer) {
		return false, nil
	}
	return freshAs(made.RendererVersion, made.RenderedRole, made.RenderStamp, writer, current), nil
}

// freshAs is fresh for a render as the database spells what made it: a
// role it cannot read is never fresh.
func freshAs(version int64, role, stamp, writer string, current Stamp) bool {
	made, err := account.ParseRole(role)
	if err != nil {
		return false
	}
	now, err := account.ParseRole(writer)
	if err != nil {
		return false
	}
	if version < 0 || version > math.MaxUint32 {
		return false
	}
	return fresh(render.Version(version), made, Stamp{s: stamp}, now, current)
}

// blogsAfter returns the ID a try with arguments a reads its blogs
// after: a.After for a try of blogs alone, and 0 for blogs read after the
// revisions.
func blogsAfter(a RerenderArgs) int64 {
	if a.Part == RerenderBlogs {
		return a.After
	}
	return 0
}

// trustOfRole returns the trust of the role the database spells as s,
// TrustSafe for any other.
func trustOfRole(s string) render.Trust {
	r, err := account.ParseRole(s)
	if err != nil {
		return render.TrustSafe
	}
	return render.TrustOf(r)
}

// loadEmbeds returns the site's embed hosts, through q.
func loadEmbeds(ctx context.Context, q *storedb.Queries) (render.EmbedHosts, error) {
	rows, err := q.EmbedHosts(ctx)
	if err != nil {
		return render.EmbedHosts{}, fmt.Errorf("the embed hosts cannot be read from the database: %w", err)
	}
	hosts := make([]render.EmbedHost, 0, len(rows))
	for _, row := range rows {
		h, err := render.ParseEmbedHost(row)
		if err != nil {
			return render.EmbedHosts{}, fmt.Errorf("an embed host in the database is not one: %w", err)
		}
		hosts = append(hosts, h)
	}
	list, err := render.NewEmbedHosts(hosts)
	if err != nil {
		return render.EmbedHosts{}, fmt.Errorf("the embed hosts in the database are not a list Pisati keeps: %w", err)
	}
	return list, nil
}

// blogBase returns where the blog named name sits on a site in mode m,
// which its posts' hashtag links start with: /name/ in multi mode, and /
// in single mode, whose one blog is at the root.
func blogBase(m site.Mode, name string) (render.BasePath, error) {
	base, err := render.ParseBasePath("/" + name + "/")
	if err != nil {
		return render.BasePath{}, fmt.Errorf("a blog's name in the database is not one: %w", err)
	}
	if m == site.ModeSingle {
		return render.BasePath{}, nil
	}
	return base, nil
}

// base returns where the blog named name sits on r's site, as blogBase
// says.
func (r *Renderer) base(name string) (render.BasePath, error) { return blogBase(r.mode, name) }

// revisionRenderInput returns the post a revision in is of, and what it
// is rendered from on a site in mode, under the embed hosts embeds, with
// its post's mention links, with its writer's role.
func revisionRenderInput(mode site.Mode, in revisionInput, embeds render.EmbedHosts, links render.MentionLinks) (
	account.PublicID, render.Input, account.Role, error,
) {
	post, ok := account.ParsePublicID(in.PostPublicID)
	if !ok {
		return account.PublicID{}, render.Input{}, 0, errors.New("a post's public ID in the database is not one")
	}
	font, ok := render.ParseFont(in.Font)
	if !ok {
		return account.PublicID{}, render.Input{}, 0, errors.New("a revision's font in the database is not one")
	}
	lang, err := render.ParseLang(in.Lang)
	if err != nil {
		return account.PublicID{}, render.Input{}, 0, fmt.Errorf("a revision's language in the database: %w", err)
	}
	dir, ok := render.ParseDir(in.Dir)
	if !ok {
		return account.PublicID{}, render.Input{}, 0, errors.New("a revision's direction in the database is not one")
	}
	base, err := blogBase(mode, in.BlogName)
	if err != nil {
		return account.PublicID{}, render.Input{}, 0, err
	}
	role, err := account.ParseRole(in.WriterRole)
	if err != nil {
		return account.PublicID{}, render.Input{}, 0, fmt.Errorf("a writer's role in the database: %w", err)
	}
	m := render.MathsOff
	if in.Maths == 1 {
		m = render.MathsOn
	}
	return post, render.Input{
		Text: in.Body, Font: font, Lang: lang, Dir: dir, Base: base, Maths: m, Trust: render.TrustOf(role),
		IDs: render.NewIDPrefix(post), Embeds: embeds, Mentions: links,
	}, role, nil
}

// rerenderRevision draws the revision in again under embeds, with its
// post's mention links, and says how its maths ended.
func (r *Renderer) rerenderRevision(ctx context.Context, in revisionInput, embeds render.EmbedHosts,
	links render.MentionLinks,
) (renderColumns, mathsOutcome, error) {
	post, input, role, err := revisionRenderInput(r.mode, in, embeds, links)
	if err != nil {
		return renderColumns{}, mathsSettled, err
	}
	out, outcome, err := r.draw(ctx, post, input)
	if err != nil {
		return renderColumns{}, mathsSettled, fmt.Errorf("a revision of the post %s cannot be drawn again: %w", post, err)
	}
	cols, err := columnsOf(out, role, RenderStamp(out.Fingerprint, input.Trust, input.Maths, embeds))
	return cols, outcome, err
}

// rerenderBlog draws the description and signature of the blog in again
// under embeds, and rewrites its CSS when its trust changed.
func (r *Renderer) rerenderBlog(ctx context.Context, in blogInput, embeds render.EmbedHosts) (renderedBlog, error) {
	id, ok := account.ParsePublicID(in.PublicID)
	if !ok {
		return renderedBlog{}, errors.New("a blog's public ID in the database is not one")
	}
	base, err := r.base(in.Name)
	if err != nil {
		return renderedBlog{}, err
	}
	role, err := account.ParseRole(in.WriterRole)
	if err != nil {
		return renderedBlog{}, fmt.Errorf("a writer's role in the database: %w", err)
	}
	trust := render.TrustOf(role)
	texts, err := r.blogTexts(ctx, id, base, in.Description, in.Signature, trust, embeds)
	if err != nil {
		return renderedBlog{}, err
	}
	done := renderedBlog{in: in, texts: texts, fingerprint: r.fingerprint()}
	if in.CSSSource.Valid && trustOfRole(in.CSSRole.String) != trust {
		css, err := render.RewriteCSS(in.CSSSource.String, trust)
		if err != nil {
			return renderedBlog{}, fmt.Errorf("the CSS of the blog %s cannot be rewritten again: %w", id, err)
		}
		done.css, done.rewrite = css, true
	}
	return done, nil
}

// refreshBlog draws the texts of the blog id again for its writer's role
// and the embed hosts now, outside any transaction, as highlighting may
// take a second, and runs drawn, when it is not nil, with ctx, once they
// are drawn;
// then, in one write transaction, keeps them when the blog's inputs are
// still what they were drawn for, rewriting its CSS when it was rewritten
// for another trust, or making its CSS file when it has none. When an
// input changed between, it keeps nothing, and the caller's next read
// draws them again. A preview and a reader's page both call it.
func (r *Renderer) refreshBlog(ctx context.Context, id int64, drawn func(context.Context)) error {
	var in blogInput
	var embeds render.EmbedHosts
	if err := r.store.InReadTx(ctx, func(q *storedb.Queries) error {
		row, err := q.BlogInputByID(ctx, id)
		if err != nil {
			return fmt.Errorf("a blog cannot be read from the database: %w", err)
		}
		in = blogInput(row)
		embeds, err = loadEmbeds(ctx, q)
		return err
	}); err != nil {
		return err
	}
	texts, err := r.rerenderBlog(ctx, in, embeds)
	if err != nil {
		return err
	}
	if drawn != nil {
		drawn(ctx)
	}
	fp := r.fingerprint()
	return inTx(ctx, r.store, func(q *storedb.Queries, _ *opLog) error {
		row, err := q.BlogInputByID(ctx, id)
		if err != nil {
			return fmt.Errorf("a blog cannot be read from the database: %w", err)
		}
		now, err := loadEmbeds(ctx, q)
		if err != nil {
			return err
		}
		if blogInput(row).keyOf(fp, now) != in.keyOf(fp, embeds) {
			return nil
		}
		if err := setBlogRender(ctx, q, texts, BlogTextsStamp(fp, trustOfRole(in.WriterRole), embeds), r.clock()); err != nil {
			return err
		}
		if in.CSSSource.Valid {
			return nil
		}
		// Every blog has a CSS file, made with the blog; one that has
		// none is given its file, with no custom CSS.
		role, err := account.ParseRole(in.WriterRole)
		if err != nil {
			return fmt.Errorf("a writer's role in the database: %w", err)
		}
		return storeCSS(ctx, q, id, cssRow{hue: in.AccentHue, role: role, saved: r.clock()})
	})
}

// blogTextsDrawn are a blog's description and signature drawn, and what
// each needs of the page that shows it, as the database holds them: a
// description is one line, which holds no frame or media.
type blogTextsDrawn struct {
	description, sig      string
	descStyles, sigStyles int64
	sigFrames, sigMedia   string
}

// blogTexts renders the description and the signature of the blog id,
// which sits at base, for a writer of trust t under the embed hosts
// embeds: the description as one line, the signature as a post is, with
// maths off, which a blog's own texts never draw.
func (r *Renderer) blogTexts(ctx context.Context, id account.PublicID, base render.BasePath, description,
	signature string, t render.Trust, embeds render.EmbedHosts,
) (blogTextsDrawn, error) {
	desc, err := r.core.RenderLine(description, base, t)
	if err != nil {
		return blogTextsDrawn{}, fmt.Errorf("the description of the blog %s cannot be drawn: %w", id, err)
	}
	sig, err := r.Render(ctx, id, render.Input{
		Text: signature, Base: base, Trust: t, IDs: render.NewIDPrefix(id), Embeds: embeds,
	})
	if err != nil {
		return blogTextsDrawn{}, fmt.Errorf("the signature of the blog %s cannot be drawn: %w", id, err)
	}
	d := blogTextsDrawn{
		description: desc.String(), sig: sig.Body.String(), sigFrames: origins(sig.Needs.Frames),
		sigMedia: origins(sig.Needs.Media),
	}
	// The database holds each flag as 1 or 0.
	if render.NeedsOf(desc).Styles {
		d.descStyles = 1
	}
	if sig.Needs.Styles {
		d.sigStyles = 1
	}
	return d, nil
}

// setBlogRender stores b's texts, through q, made under stamp, and its CSS
// when it was rewritten, keeping the time its writer last saved it; the
// blog records that it changed at now, as its pages' bytes may have.
func setBlogRender(ctx context.Context, q *storedb.Queries, b renderedBlog, stamp Stamp, now time.Time) error {
	if _, err := q.SetBlogRender(ctx, storedb.SetBlogRenderParams{
		DescriptionHTML: b.texts.description, SignatureHTML: b.texts.sig, DescriptionNeedsStyles: b.texts.descStyles,
		SignatureNeedsStyles: b.texts.sigStyles, SignatureFrameOrigins: b.texts.sigFrames,
		SignatureMediaOrigins: b.texts.sigMedia, RendererVersion: int64(render.CurrentVersion),
		RendererFingerprint: b.fingerprint.String(), RenderedRole: b.in.WriterRole, RenderStamp: stamp.String(),
		ChangedAt: now.UnixMilli(), ID: b.in.ID,
	}); err != nil {
		return fmt.Errorf("a blog's texts drawn again cannot be stored in the database: %w", err)
	}
	if !b.rewrite {
		return nil
	}
	file := cssFile(b.in.AccentHue, b.css.Text())
	remote := int64(0)
	if b.css.RemoteFonts() {
		remote = 1
	}
	if err := q.SetBlogCSS(ctx, storedb.SetBlogCSSParams{
		BlogID: b.in.ID, Source: b.in.CSSSource.String, Rewritten: b.css.Text(), Hash: cssHash(file),
		RemoteFonts: remote, RewrittenRole: b.in.WriterRole, UpdatedAt: b.in.CSSUpdatedAt.Int64,
	}); err != nil {
		return fmt.Errorf("a blog's CSS rewritten again cannot be stored in the database: %w", err)
	}
	return nil
}

// renderColumns are a render as a revision's or a working copy's row
// holds it.
type renderColumns struct {
	html            string
	excerpt         sql.NullString
	summary, title  string
	tags            string
	maths, code     int64
	styles          int64
	frames, media   string
	signatureHidden int64
	mathsFailed     int64
	role            string
	stamp           Stamp
	fingerprint     render.Fingerprint
}

// columnsOf returns out, a render for a writer of role made under stamp,
// as the database holds it.
func columnsOf(out render.Output, role account.Role, stamp Stamp) (renderColumns, error) {
	written := make([]string, 0, len(out.Tags))
	for _, t := range out.Tags {
		written = append(written, t.Written())
	}
	tags, err := json.Marshal(written)
	if err != nil {
		return renderColumns{}, fmt.Errorf("a render's tags cannot be written as JSON: %w", err)
	}
	c := renderColumns{
		html: out.Body.String(), summary: out.Summary, title: out.DisplayTitle, tags: string(tags),
		frames: origins(out.Needs.Frames), media: origins(out.Needs.Media), mathsFailed: int64(out.MathsFailed),
		role: role.String(), stamp: stamp, fingerprint: out.Fingerprint,
	}
	if !out.Excerpt.IsZero() {
		c.excerpt = sql.NullString{String: out.Excerpt.String(), Valid: true}
	}
	if out.Signature == render.SignatureHidden {
		c.signatureHidden = 1
	}
	// The database holds each flag as 1 or 0.
	if out.Needs.Maths {
		c.maths = 1
	}
	if out.Needs.Code {
		c.code = 1
	}
	if out.Needs.Styles {
		c.styles = 1
	}
	return c, nil
}

// setRevisionRender stores c as the render of the revision id, through q,
// drawn again at at: the pages that show it record that it changed then.
// A post's public revision drawn again may show another display title
// or tags, so its tags are recorded again, and its public search document
// is written again, its text taken with r, in the same transaction.
func setRevisionRender(ctx context.Context, q *storedb.Queries, r *Renderer, id int64, c renderColumns,
	at time.Time,
) error {
	row, err := q.SetRevisionRender(ctx, storedb.SetRevisionRenderParams{
		HTML: c.html, ExcerptHTML: c.excerpt, Summary: c.summary, DisplayTitle: c.title, Tags: c.tags,
		NeedsMaths: c.maths, NeedsCode: c.code, NeedsStyles: c.styles, FrameOrigins: c.frames, MediaOrigins: c.media,
		SignatureHidden: c.signatureHidden, MathsFailed: c.mathsFailed, RendererVersion: int64(render.CurrentVersion),
		RendererFingerprint: c.fingerprint.String(), RenderedRole: c.role, RenderStamp: c.stamp.String(), RenderedAt: at.UnixMilli(), ID: id,
	})
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("a revision drawn again cannot be stored in the database: %w", err)
	}
	if row.Role != post.RolePublic.String() {
		return nil
	}
	blog, err := q.BlogIDOfPost(ctx, row.PostID)
	if err != nil {
		return fmt.Errorf("the blog of a post drawn again cannot be read from the database: %w", err)
	}
	if err := storeTags(ctx, q, row.PostID, blog, c.tags); err != nil {
		return err
	}
	return indexPublic(ctx, q, r, row.PostID)
}

// origins returns list as the database holds them: separated by spaces.
func origins(list []render.Origin) string {
	s := make([]string, len(list))
	for i, o := range list {
		s[i] = o.String()
	}
	return strings.Join(s, " ")
}

// QueueStale queues, through j, the job that draws again every render an
// older renderer made, or one with other libraries than this Pisati was
// built with (the core's Fingerprint), when the database holds any, and logs how many.
// It is queued once by its arguments while one waits: a start while one
// waits queues no second, and logs nothing.
func (r *Renderer) QueueStale(ctx context.Context, j Jobs) error {
	return inSQLTx(ctx, r.store, func(tx *sql.Tx, q *storedb.Queries, ops *opLog) error {
		stale, err := q.CountStaleRenders(ctx, storedb.CountStaleRendersParams{
			Version: int64(render.CurrentVersion), Fingerprint: r.fingerprint().String(),
		})
		if err != nil {
			return fmt.Errorf("the renders older than this Pisati's renderer cannot be counted in the database: %w", err)
		}
		if stale == 0 {
			return nil
		}
		if j == nil {
			return errors.New("app.Renderer.QueueStale was given nothing to queue jobs with, " + bug)
		}
		queued, err := j.InsertTx(ctx, tx, RerenderArgs{Scope: RerenderStale})
		if err != nil {
			return fmt.Errorf("the job that draws stale renders again cannot be queued: %w", err)
		}
		if !queued {
			return nil
		}
		log := r.log
		ops.add(func(ctx context.Context) {
			log.InfoContext(ctx, "renders older than this Pisati's renderer were queued to be drawn again",
				"renderer", int64(render.CurrentVersion), "stale", stale)
		})
		return nil
	})
}

// rowDone runs the tests' hook, if any, once a row of a try is drawn.
func (r *Renderer) rowDone(ctx context.Context) {
	if r.afterRow != nil {
		r.afterRow(ctx)
	}
}
