// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/render"
	"github.com/divbast/pisati/internal/jobs"
	"github.com/divbast/pisati/internal/store/storedb"
)

// RerenderBatch is the most revisions and blogs one try of a rerender
// job draws again, in one transaction: the write lock is held briefly.
const RerenderBatch = 100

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
	// to another blog.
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
// waits or runs.
type RerenderArgs struct {
	Scope RerenderScope `json:"scope"`
	ID    int64         `json:"id"`
	After int64         `json:"after"`
	Part  RerenderPart  `json:"part,omitempty"`
}

// Kind returns rerender, the kind River runs RerenderWorker for.
func (RerenderArgs) Kind() string { return "rerender" }

// InsertOpts asks River to queue a job once by its arguments while one
// with the same is available, scheduled, pending, retryable or running.
func (RerenderArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: []rivertype.JobState{
		rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRetryable,
		rivertype.JobStateRunning, rivertype.JobStateScheduled,
	}}}
}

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
// its After, in order, and queues the next try, in the same transaction,
// while more remain. It renders outside the transaction, then, inside it,
// stores each render whose inputs are still those it was made from, so
// that the write lock is held only to write; a render whose inputs
// changed meanwhile is dropped, as the change queued its own job.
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
	return w.r.rerender(ctx, a)
}

// revisionFields are what renders a revision again, as the queries that
// find them return them.
type revisionFields = struct {
	ID           int64
	Body         string
	Font         string
	Lang         string
	Dir          string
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
	CssSource    sql.NullString
	CssRole      sql.NullString
	CssUpdatedAt sql.NullInt64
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

// revisionInputs returns at most most of a's revisions above after.
func revisionInputs(ctx context.Context, q *storedb.Queries, a RerenderArgs, after, most int64) ([]revisionInput, error) {
	switch a.Scope {
	case RerenderStale:
		return revisionsOf(q.StaleRevisionInputs(ctx, storedb.StaleRevisionInputsParams{
			Version: int64(render.CurrentVersion), After: after, Most: most,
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

// blogInputs returns at most most of a's blogs above after.
func blogInputs(ctx context.Context, q *storedb.Queries, a RerenderArgs, after, most int64) ([]blogInput, error) {
	switch a.Scope {
	case RerenderStale:
		return blogsOf(q.StaleBlogInputs(ctx, storedb.StaleBlogInputsParams{
			Version: int64(render.CurrentVersion), After: after, Most: most,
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
	blogs     []blogInput
	next      RerenderArgs
	more      bool
}

// readBatch reads the try of a's revisions and blogs, through q, at most
// RerenderBatch of them in all: the revisions above a.After first, then,
// with what is left of the batch, the blogs from the first.
func readBatch(ctx context.Context, q *storedb.Queries, a RerenderArgs) (batch, error) {
	var b batch
	left := int64(RerenderBatch)
	if a.Part == RerenderRevisions {
		revs, err := revisionInputs(ctx, q, a, a.After, left)
		if err != nil {
			return batch{}, err
		}
		b.revisions = revs
		if int64(len(revs)) == left {
			b.next, b.more = RerenderArgs{Scope: a.Scope, ID: a.ID, After: revs[len(revs)-1].ID}, true
			return b, nil
		}
		left -= int64(len(revs))
	}
	if !a.hasBlogs() {
		return b, nil
	}
	blogs, err := blogInputs(ctx, q, a, blogsAfter(a), left)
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
	in   revisionInput
	cols renderColumns
}

// renderedBlog is a blog's texts drawn again, and the input they were
// drawn from.
type renderedBlog struct {
	in               blogInput
	description, sig string
	css              render.BlogCSS
	rewrite          bool
}

// rerender runs one try of a rerender job with arguments a: see
// RerenderWorker.
func (r *Renderer) rerender(ctx context.Context, a RerenderArgs) error {
	var read batch
	var embeds render.EmbedHosts
	if err := r.store.InReadTx(ctx, func(q *storedb.Queries) error {
		var err error
		if embeds, err = loadEmbeds(ctx, q); err != nil {
			return err
		}
		read, err = readBatch(ctx, q, a)
		return err
	}); err != nil {
		return err
	}
	revs := make([]renderedRevision, 0, len(read.revisions))
	for _, in := range read.revisions {
		cols, err := r.rerenderRevision(ctx, in, embeds)
		if err != nil {
			return err
		}
		revs = append(revs, renderedRevision{in: in, cols: cols})
	}
	blogs := make([]renderedBlog, 0, len(read.blogs))
	for _, in := range read.blogs {
		done, err := r.rerenderBlog(ctx, in, embeds)
		if err != nil {
			return err
		}
		blogs = append(blogs, done)
	}
	if r.afterRender != nil {
		r.afterRender(ctx)
	}
	// A render under an ended context shows its maths as TeX: none of
	// them is stored.
	if err := ctx.Err(); err != nil {
		return err
	}
	return inSQLTx(ctx, r.store, func(tx *sql.Tx, q *storedb.Queries, ops *opLog) error {
		n, err := storeRenders(ctx, q, a, embeds, read, revs, blogs)
		if err != nil {
			return err
		}
		if read.more {
			if err := queueRerender(ctx, tx, jobs.Running{}, read.next); err != nil {
				return err
			}
		}
		log, scope, more := r.log, a.Scope, read.more
		ops.add(func(ctx context.Context) {
			log.InfoContext(ctx, "posts were drawn again", "scope", string(scope), "rendered", n, "left", more)
		})
		return nil
	})
}

// storeRenders stores, through q, each of revs and blogs whose inputs are
// still those it was drawn from, reading them again as read did for a, in
// the write transaction; and returns how many it stored.
func storeRenders(ctx context.Context, q *storedb.Queries, a RerenderArgs, embeds render.EmbedHosts, read batch,
	revs []renderedRevision, blogs []renderedBlog,
) (int, error) {
	now, err := loadEmbeds(ctx, q)
	if err != nil {
		return 0, err
	}
	// When the list changed after the batch was drawn, the change queued
	// the job that draws the safe set again, so only the rich set's
	// renders, which do not depend on it, are stored.
	listSame := now.Version() == embeds.Version()
	stored := 0
	if len(revs) > 0 {
		current, err := revisionInputs(ctx, q, a, a.After, int64(len(read.revisions)))
		if err != nil {
			return 0, err
		}
		same := make(map[int64]revisionInput, len(current))
		for _, c := range current {
			same[c.ID] = c
		}
		for _, rev := range revs {
			if same[rev.in.ID] != rev.in || (!listSame && trustOfRole(rev.in.WriterRole) != render.TrustRich) {
				continue
			}
			if err := setRevisionRender(ctx, q, rev.in.ID, rev.cols); err != nil {
				return 0, err
			}
			stored++
		}
	}
	if len(blogs) > 0 {
		current, err := blogInputs(ctx, q, a, blogsAfter(a), int64(len(read.blogs)))
		if err != nil {
			return 0, err
		}
		same := make(map[int64]blogInput, len(current))
		for _, c := range current {
			same[c.ID] = c
		}
		for _, b := range blogs {
			if same[b.in.ID] != b.in || (!listSame && trustOfRole(b.in.WriterRole) != render.TrustRich) {
				continue
			}
			if err := setBlogRender(ctx, q, b); err != nil {
				return 0, err
			}
			stored++
		}
	}
	return stored, nil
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

// blogBase returns where the blog named name sits on the site, which its
// posts' hashtag links start with: /name/.
func blogBase(name string) (render.BasePath, error) {
	base, err := render.ParseBasePath("/" + name + "/")
	if err != nil {
		return render.BasePath{}, fmt.Errorf("a blog's name in the database is not one: %w", err)
	}
	return base, nil
}

// revisionRenderInput returns the post a revision in is of, and what it
// is rendered from, under the embed hosts embeds, with its writer's role.
func revisionRenderInput(in revisionInput, embeds render.EmbedHosts) (account.PublicID, render.Input, account.Role, error) {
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
	base, err := blogBase(in.BlogName)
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
		IDs: render.NewIDPrefix(post), Embeds: embeds,
	}, role, nil
}

// rerenderRevision draws the revision in again under embeds.
func (r *Renderer) rerenderRevision(ctx context.Context, in revisionInput, embeds render.EmbedHosts) (renderColumns, error) {
	post, input, role, err := revisionRenderInput(in, embeds)
	if err != nil {
		return renderColumns{}, err
	}
	out, err := r.Render(ctx, post, input)
	if err != nil {
		return renderColumns{}, fmt.Errorf("a revision of the post %s cannot be drawn again: %w", post, err)
	}
	return columnsOf(out, role, RenderStamp(input.Trust, input.Maths, embeds))
}

// rerenderBlog draws the description and signature of the blog in again
// under embeds, and rewrites its CSS when its trust changed.
func (r *Renderer) rerenderBlog(ctx context.Context, in blogInput, embeds render.EmbedHosts) (renderedBlog, error) {
	id, ok := account.ParsePublicID(in.PublicID)
	if !ok {
		return renderedBlog{}, errors.New("a blog's public ID in the database is not one")
	}
	base, err := blogBase(in.Name)
	if err != nil {
		return renderedBlog{}, err
	}
	role, err := account.ParseRole(in.WriterRole)
	if err != nil {
		return renderedBlog{}, fmt.Errorf("a writer's role in the database: %w", err)
	}
	trust := render.TrustOf(role)
	desc, err := r.core.RenderLine(in.Description, base, trust)
	if err != nil {
		return renderedBlog{}, fmt.Errorf("the description of the blog %s cannot be drawn again: %w", id, err)
	}
	sig, err := r.Render(ctx, id, render.Input{
		Text: in.Signature, Base: base, Trust: trust, IDs: render.NewIDPrefix(id), Embeds: embeds,
	})
	if err != nil {
		return renderedBlog{}, fmt.Errorf("the signature of the blog %s cannot be drawn again: %w", id, err)
	}
	done := renderedBlog{in: in, description: desc.String(), sig: sig.Body.String()}
	if in.CssSource.Valid && trustOfRole(in.CssRole.String) != trust {
		css, err := render.RewriteCSS(in.CssSource.String, trust)
		if err != nil {
			return renderedBlog{}, fmt.Errorf("the CSS of the blog %s cannot be rewritten again: %w", id, err)
		}
		done.css, done.rewrite = css, true
	}
	return done, nil
}

// setBlogRender stores b's texts, through q, and its CSS when it was
// rewritten, keeping the time its writer last saved it.
func setBlogRender(ctx context.Context, q *storedb.Queries, b renderedBlog) error {
	if _, err := q.SetBlogRender(ctx, storedb.SetBlogRenderParams{
		DescriptionHtml: b.description, SignatureHtml: b.sig, RendererVersion: int64(render.CurrentVersion),
		RenderedRole: b.in.WriterRole, ID: b.in.ID,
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
		BlogID: b.in.ID, Source: b.in.CssSource.String, Rewritten: b.css.Text(), Hash: cssHash(file),
		RemoteFonts: remote, RewrittenRole: b.in.WriterRole, UpdatedAt: b.in.CssUpdatedAt.Int64,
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
		role: role.String(), stamp: stamp,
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

// setRevisionRender stores c as the render of the revision id, through q.
func setRevisionRender(ctx context.Context, q *storedb.Queries, id int64, c renderColumns) error {
	if _, err := q.SetRevisionRender(ctx, storedb.SetRevisionRenderParams{
		Html: c.html, ExcerptHtml: c.excerpt, Summary: c.summary, DisplayTitle: c.title, Tags: c.tags,
		NeedsMaths: c.maths, NeedsCode: c.code, NeedsStyles: c.styles, FrameOrigins: c.frames, MediaOrigins: c.media,
		SignatureHidden: c.signatureHidden, MathsFailed: c.mathsFailed, RendererVersion: int64(render.CurrentVersion),
		RenderedRole: c.role, RenderStamp: c.stamp.String(), ID: id,
	}); err != nil {
		return fmt.Errorf("a revision drawn again cannot be stored in the database: %w", err)
	}
	return nil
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
// older renderer made, when the database holds any, and logs how many.
// It is queued once by its arguments: a start while one waits or runs
// queues no second, and logs nothing.
func (r *Renderer) QueueStale(ctx context.Context, j Jobs) error {
	return inSQLTx(ctx, r.store, func(tx *sql.Tx, q *storedb.Queries, ops *opLog) error {
		stale, err := q.CountStaleRenders(ctx, int64(render.CurrentVersion))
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
