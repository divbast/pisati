// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/pisati-platform/pisati/internal/core/access"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/federation"
	"github.com/pisati-platform/pisati/internal/core/mail"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// readTries is how many times a reader's page reads its blog when the
// blog's texts are stale each time, drawing them again between: a blog
// changed on every read is an error.
const readTries = 3

// ReadingDeps is what NewReading builds a Reading from: the database; the
// Renderer that draws stale renders again; the unlocks of password
// blogs; how a blog's time zone is loaded; and when this Pisati started,
// which every page's Last-Modified is at least.
type ReadingDeps struct {
	Store    *store.Store
	Renderer *Renderer
	Unlocks  *Unlocks
	Zones    Zones
	Started  time.Time
	// Federation names the handle a blog has on the fediverse, and its
	// settings, read with each page, decide whether the blog has one.
	Federation *Federation
	// MailOn is whether the site sends mail, without which no blog offers
	// subscriptions.
	MailOn bool
}

// Reading reads a blog's pages for its readers: its home, a post, a tag
// and its archive. Each asks the read rule (access) whether the asker may
// read the blog before it reads any post, and serves only renders that
// pass Fresh, drawing a stale one again first through a gate, so that
// readers asking together wait for one draw. It is safe for concurrent
// use.
type Reading struct {
	store    *store.Store
	renderer *Renderer
	unlocks  *Unlocks
	zones    Zones
	started  time.Time
	fed      *Federation
	mailOn   bool
	// group runs the draws of stale renders and texts, which gate and
	// texts start, by revision and by blog.
	group *draws
	gate  *onceFor[drawnRender]
	texts *onceFor[struct{}]
	// onDraw, nil but in tests, runs each time a stale render has been
	// drawn again, before it is stored.
	onDraw func(context.Context)
	// onBlogDraw, nil but in tests, runs each time a blog's stale texts
	// have been drawn again, before they are stored.
	onBlogDraw func(context.Context)
}

// Close stops r drawing stale renders for the requests after, and waits
// until each draw running ends, or ctx does.
// serve calls it as it stops.
func (r *Reading) Close(ctx context.Context) error {
	if err := r.Made(); err != nil {
		return err
	}
	return r.group.close(ctx)
}

// NewReading returns the Reading d describes, or an error naming each of
// d's fields that is missing.
func NewReading(d ReadingDeps) (*Reading, error) {
	var errs []error
	if d.Store.DB() == nil {
		errs = append(errs, errors.New("app.NewReading was given a store that store.Open did not return, "+bug))
	}
	if d.Renderer == nil {
		errs = append(errs, errors.New("app.NewReading was given no Renderer, "+bug))
	}
	if err := d.Unlocks.Made(); err != nil {
		errs = append(errs, err)
	}
	if d.Zones == nil {
		errs = append(errs, errors.New("app.NewReading was given nothing to load time zones with, "+bug))
	}
	if d.Started.IsZero() {
		errs = append(errs, errors.New("app.NewReading was given no time Pisati started, "+bug))
	}
	if d.Federation.Made() != nil {
		errs = append(errs, errors.New("app.NewReading was given no federation, "+bug))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	group := &draws{}
	return &Reading{
		store: d.Store, renderer: d.Renderer, unlocks: d.Unlocks, zones: d.Zones, started: d.Started.UTC(), fed: d.Federation,
		mailOn: d.MailOn, group: group, gate: newOnceFor[drawnRender](group, d.Renderer.log, "revision"),
		texts: newOnceFor[struct{}](group, d.Renderer.log, "blog"),
	}, nil
}

// Made returns nil for a Reading that NewReading made, and an error for
// any other, the zero Reading and a nil one among them.
func (r *Reading) Made() error {
	if r == nil || r.store == nil {
		return errors.New("app.Reading was used without app.NewReading, " + bug)
	}
	return nil
}

// readerBlog is a blog as a reader's request found it, once the read rule
// let the asker in: its row, the blog, its writer's role, its CSS file's
// row, the site's settings and when they changed, the rule's facts and
// answer, and the embed hosts now.
type readerBlog struct {
	row         readingBlogRow
	blog        blog.Blog
	role        account.Role
	site        site.Settings
	siteChanged time.Time
	facts       access.Blog
	allowed     access.Allowed
}

// readingBlogFields are a blog as ReadingBlogNamed and ReadingBlogByID
// return it.
type readingBlogFields = struct {
	Blog           storedb.Blog
	WriterState    string
	WriterRole     string
	WriterUsername string
	CSSHash        sql.NullString
	CSSRemoteFonts sql.NullInt64
	CSSRole        sql.NullString
}

// readingBlogRow is a blog's row as a reader's page reads it.
type readingBlogRow readingBlogFields

// decideIn reads, through q, the site's settings and the blog named b, and
// asks the read rule whether a may read it, in that order: Via SurfaceWeb
// access.ReadBlog, and Via SurfaceGopher access.ReadGopher, which reads
// neither a's asker nor its unlock. A blog that does not exist answers as a
// private one: ErrSignInNeeded for a Stranger on a members-only site, else
// *NotFoundError. The rule's Missing is *NotFoundError, SignIn
// ErrSignInNeeded and Password *LockedError. A password blog's unlock is
// looked up only once the rule asks for the password.
func (r *Reading) decideIn(ctx context.Context, q *storedb.Queries, a Asking, b blog.Name) (readerBlog, error) {
	who, err := a.asker()
	if err != nil {
		return readerBlog{}, err
	}
	set, changed, err := siteReadingIn(ctx, q)
	if err != nil {
		return readerBlog{}, err
	}
	row, err := q.ReadingBlogNamed(ctx, b.String())
	if errors.Is(err, sql.ErrNoRows) {
		switch access.ReadSite(set, who).(type) {
		case access.SignIn:
			return readerBlog{}, ErrSignInNeeded
		case access.Allowed:
			return readerBlog{}, &NotFoundError{}
		case access.Missing, access.Password:
		}
		return readerBlog{}, errors.New("access.ReadSite answered neither SignIn nor Allowed, " + bug)
	}
	if err != nil {
		return readerBlog{}, fmt.Errorf("a blog cannot be read from the database: %w", err)
	}
	rb, err := r.readerBlogOf(readingBlogRow(row), set, changed)
	if err != nil {
		return readerBlog{}, err
	}
	d := a.readBlog(set, rb.facts)
	if _, ok := d.(access.Password); ok {
		if rb.facts.Lock, err = r.unlocks.Holds(ctx, q, rb.blog.ID, a.Unlock); err != nil {
			return readerBlog{}, err
		}
		d = a.readBlog(set, rb.facts)
	}
	if rb.allowed, err = allowedOf(d, b); err != nil {
		return readerBlog{}, err
	}
	return rb, nil
}

// readerBlogOf returns the blog row as a readerBlog on a site of set,
// whose settings changed at changed, with no answer of the read rule yet.
func (r *Reading) readerBlogOf(row readingBlogRow, set site.Settings, changed time.Time) (readerBlog, error) {
	b, err := blogOf(row.Blog, r.zones)
	if err != nil {
		return readerBlog{}, err
	}
	role, err := account.ParseRole(row.WriterRole)
	if err != nil {
		return readerBlog{}, fmt.Errorf("a blog's writer's role in the database: %w", err)
	}
	state, err := account.ParseState(row.WriterState)
	if err != nil {
		return readerBlog{}, fmt.Errorf("a blog's writer's state in the database: %w", err)
	}
	standing, ok := blog.ParseStanding(row.Blog.Standing)
	if !ok {
		return readerBlog{}, errors.New("a blog in the database has a standing that is none of them")
	}
	writer := access.WriterOff
	if state == account.StateActive {
		writer = access.WriterActive
	}
	return readerBlog{
		row: row, blog: b, role: role, site: set, siteChanged: changed,
		facts: access.Blog{
			Owner: b.Owner, Writer: writer, Standing: standing, Visibility: b.Settings.Visibility,
			Gopher: b.Settings.Gopher,
		},
	}, nil
}

// asker returns who asks in a, as the read rule sees them: a Stranger
// Via SurfaceGopher, whoever a names, else a's asker, which must be
// named.
func (a Asking) asker() (access.Asker, error) {
	switch a.Via {
	case SurfaceGopher:
		return access.Stranger{}, nil
	case SurfaceWeb:
		if a.Who == nil {
			return nil, errors.New("a reader's request names no asker, " + bug)
		}
		return a.Who, nil
	}
	return nil, fmt.Errorf("a reader's request comes from surface %d, which is none of them, %s", a.Via, bug)
}

// readBlog is the read rule for a blog with facts b on a site of set, as
// a asks: access.ReadGopher Via SurfaceGopher, else access.ReadBlog for
// a's asker, which decideIn has checked.
func (a Asking) readBlog(set site.Settings, b access.Blog) access.Decision {
	if a.Via == SurfaceGopher {
		return access.ReadGopher(set, b)
	}
	return access.ReadBlog(set, b, a.Who)
}

// readPost is readBlog for a post of state st in the blog b.
func (a Asking) readPost(set site.Settings, b access.Blog, st post.State) access.Decision {
	if a.Via == SurfaceGopher {
		return access.ReadGopherPost(set, b, st)
	}
	return access.ReadPost(set, b, st, a.Who)
}

// allowedOf returns d, the read rule's answer for the blog named b, as
// what a reader's page does: the Allowed, or the error that answers it.
func allowedOf(d access.Decision, b blog.Name) (access.Allowed, error) {
	switch d := d.(type) {
	case access.Allowed:
		return d, nil
	case access.Missing:
		return access.Allowed{}, &NotFoundError{}
	case access.SignIn:
		return access.Allowed{}, ErrSignInNeeded
	case access.Password:
		return access.Allowed{}, &LockedError{Blog: b}
	}
	return access.Allowed{}, fmt.Errorf("the read rule answered %T, which is none of its answers, %s", d, bug)
}

// readerFrame is a Frame, with what a reader's page reads its posts by:
// the blog as the request found it, the embed hosts, and the
// fingerprint of the libraries a render made now has.
type readerFrame struct {
	Frame

	rb     readerBlog
	embeds render.EmbedHosts
	fp     render.Fingerprint
	loc    *time.Location
}

// frameOf reads, in one read transaction, the site's settings and the
// blog named b, asks the read rule whether a may read it (decideIn), and
// only then reads the rest of the frame and runs then, which reads the
// page's posts, through the same transaction. When the blog's
// description, signature or CSS fail FreshBlogTexts, it draws them again
// and stores them first, outside any transaction, and reads again, at
// most readTries times, each draw shared with the requests asking at the
// same time and waited for until limit ends (refreshTexts). A blog's search and feeds read their frame here
// too, so that no other code reads a blog for a reader.
func (r *Reading) frameOf(ctx, limit context.Context, a Asking, b blog.Name,
	then func(q *storedb.Queries, f readerFrame) error,
) (readerFrame, error) {
	return r.frameOfTx(ctx, limit, a, b, func(_ *sql.Tx, q *storedb.Queries, f readerFrame) error {
		if then == nil {
			return nil
		}
		return then(q, f)
	})
}

// frameOfTx is frameOf whose then is given the read transaction itself
// too, for a blog's search, whose full-text searches read in it.
func (r *Reading) frameOfTx(ctx, limit context.Context, a Asking, b blog.Name,
	then func(tx *sql.Tx, q *storedb.Queries, f readerFrame) error,
) (readerFrame, error) {
	for try := 1; ; try++ {
		var f readerFrame
		stale := false
		err := r.store.InReadSQLTx(ctx, func(tx *sql.Tx, q *storedb.Queries) error {
			var err error
			if f, stale, err = r.frameIn(ctx, q, a, b); err != nil || stale {
				return err
			}
			return then(tx, q, f)
		})
		switch {
		case err != nil:
			return readerFrame{}, err
		case !stale:
			return f, nil
		case try == readTries:
			return readerFrame{}, fmt.Errorf("a blog changed each of the %d times its texts were drawn", readTries)
		}
		if err := r.refreshTexts(ctx, limit, f.rb.row.Blog.ID); err != nil {
			return readerFrame{}, err
		}
	}
}

// frameIn is one read of frameOf, through q: the frame, or true when the
// blog's texts are stale, with only the blog read.
func (r *Reading) frameIn(ctx context.Context, q *storedb.Queries, a Asking, b blog.Name) (readerFrame, bool, error) {
	rb, err := r.decideIn(ctx, q, a, b)
	if err != nil {
		return readerFrame{}, false, err
	}
	f := readerFrame{rb: rb, fp: r.renderer.fingerprint()}
	if f.embeds, err = loadEmbeds(ctx, q); err != nil {
		return readerFrame{}, false, err
	}
	if !blogTextsFresh(rb.row.Blog, rb.row.CSSRole, rb.role, f.fp, f.embeds) {
		return f, true, nil
	}
	if f.loc, err = r.zones(rb.row.Blog.TimeZone); err != nil {
		return readerFrame{}, false, fmt.Errorf("a blog's time zone in the database, %q, cannot be loaded: %w",
			rb.row.Blog.TimeZone, err)
	}
	menu, changed, err := menuOf(ctx, q, rb.row.Blog.ID)
	if err != nil {
		return readerFrame{}, false, err
	}
	handle, err := r.handleIn(ctx, q, rb)
	if err != nil {
		return readerFrame{}, false, err
	}
	subscribe, err := r.subscribingIn(ctx, q, a, rb)
	if err != nil {
		return readerFrame{}, false, err
	}
	row := rb.row.Blog
	descText, err := r.renderer.descriptionText(rb.blog)
	if err != nil {
		return readerFrame{}, false, err
	}
	f.Frame = Frame{
		Blog: BlogPage{
			Blog: rb.blog, Description: StoredHTML{s: row.DescriptionHTML}, Signature: StoredHTML{s: row.SignatureHTML},
			DescriptionText: descText, Handle: handle, Subscribe: subscribe,
			DescriptionStyles: row.DescriptionNeedsStyles == 1, SignatureStyles: row.SignatureNeedsStyles == 1,
			SignatureFrames: strings.Fields(row.SignatureFrameOrigins), SignatureMedia: strings.Fields(row.SignatureMediaOrigins),
			CSS: rb.row.CSSHash.String, RemoteFonts: rb.row.CSSRemoteFonts.Int64 == 1, Menu: menu,
		},
		Facts: rb.facts, Site: rb.site, Allowed: rb.allowed,
		Modified: latest(r.started, rb.siteChanged, millisUTC(row.ChangedAt), changed),
		Changed:  latest(rb.siteChanged, millisUTC(row.ChangedAt), changed),
	}
	return f, false, nil
}

// handleIn returns the fediverse handle of the blog rb, through q, or ""
// when the blog is not on the fediverse now, by federation's rule.
func (r *Reading) handleIn(ctx context.Context, q *storedb.Queries, rb readerBlog) (string, error) {
	set, err := federationIn(ctx, q)
	if err != nil {
		return "", err
	}
	writer, err := account.ParseState(rb.row.WriterState)
	if err != nil {
		return "", fmt.Errorf("a blog's writer's state in the database: %w", err)
	}
	if !federation.Federates(set, rb.site, rb.blog.Settings.Visibility, writer, rb.facts.Standing) {
		return "", nil
	}
	return r.fed.Handle(rb.blog.Name), nil
}

// subscribingIn returns how the blog rb offers subscriptions to a, through
// q: by address to anyone; on a members-only site to a member alone, by
// whether their account has a confirmed address.
func (r *Reading) subscribingIn(ctx context.Context, q *storedb.Queries, a Asking, rb readerBlog) (Subscribing, error) {
	g, err := subscribeGate(r.mailOn, rb.site, rb.row.Blog, rb.row.WriterState)
	if err != nil {
		return Subscribing{}, err
	}
	out := Subscribing{Owner: rb.row.WriterUsername}
	switch mail.Offers(g) {
	case mail.OfferNone:
		return Subscribing{}, nil
	case mail.OfferByAddress:
		out.Offer = SubscribeByAddress
		return out, nil
	case mail.OfferToMembers:
	}
	who, err := a.asker()
	if err != nil {
		return Subscribing{}, err
	}
	m, ok := who.(access.Member)
	if !ok {
		return Subscribing{}, nil
	}
	switch _, err := q.AccountAddress(ctx, int64(m.User)); {
	case errors.Is(err, sql.ErrNoRows):
		out.Offer = SubscribeAddAddress
	case err != nil:
		return Subscribing{}, fmt.Errorf("an account's address cannot be read from the database: %w", err)
	default:
		out.Offer = SubscribeAsMember
	}
	return out, nil
}

// menuOf returns the menu of the blog id, through q, and when any page in
// it last changed: its public revision saved or drawn again.
func menuOf(ctx context.Context, q *storedb.Queries, id int64) ([]MenuPage, time.Time, error) {
	rows, err := q.MenuOfBlog(ctx, storedb.MenuOfBlogParams{BlogID: id, Most: post.MaxPages})
	if err != nil {
		return nil, time.Time{}, fmt.Errorf("a blog's pages cannot be read from the database: %w", err)
	}
	menu := make([]MenuPage, 0, len(rows))
	var changed time.Time
	for _, m := range rows {
		slug, err := post.ParseSlug(m.Slug)
		if err != nil {
			return nil, time.Time{}, fmt.Errorf("a page's slug in the database: %w", err)
		}
		dir, ok := render.ParseDir(m.Dir)
		if !ok {
			return nil, time.Time{}, fmt.Errorf("a page's direction in the database, %q, is not one", m.Dir)
		}
		menu = append(menu, MenuPage{Title: titleOr(m.Title, m.DisplayTitle), Slug: slug, Lang: m.Lang, Dir: dir})
		changed = latest(changed, millisUTC(m.SavedAt), millisUTC(m.RenderedAt))
	}
	return menu, changed, nil
}

// titleOr returns title, or display when title is "".
func titleOr(title, display string) string {
	if title == "" {
		return display
	}
	return title
}

// millisUTC returns n, milliseconds since the Unix epoch as the database
// holds a time, as a time in UTC.
func millisUTC(n int64) time.Time {
	return time.UnixMilli(n).UTC()
}

// latest returns the latest of times.
func latest(times ...time.Time) time.Time {
	var out time.Time
	for _, t := range times {
		if t.After(out) {
			out = t
		}
	}
	return out
}

// pageQuery is how many rows a page of size reads, one past its size to
// say whether an older page follows, and how many it skips.
func pageQuery(p address.PageNumber, size int) (most, skip int64) {
	return int64(size) + 1, int64(p.Number()-1) * int64(size)
}

// moreOf returns rows cut to size, and whether there were more.
func moreOf[T any](rows []T, size int) ([]T, More) {
	if len(rows) > size {
		return rows[:size], HasMore
	}
	return rows, NoMore
}

// pageOf reads the page p of the blog named b, for a, size rows to a
// page, through frameOf and read, which it gives the rows pageQuery says
// to read. It returns the frame, the rows cut to size and whether an older
// page follows. A page past the first that holds no row is *NotFoundError.
func pageOf[T any](ctx, limit context.Context, r *Reading, a Asking, b blog.Name, p address.PageNumber, size int,
	read func(ctx context.Context, q *storedb.Queries, f readerFrame, most, skip int64) ([]T, error),
) (readerFrame, []T, More, error) {
	var rows []T
	f, err := r.frameOf(ctx, limit, a, b, func(q *storedb.Queries, f readerFrame) error {
		most, skip := pageQuery(p, size)
		var err error
		rows, err = read(ctx, q, f, most, skip)
		return err
	})
	if err != nil {
		return readerFrame{}, nil, NoMore, err
	}
	rows, older := moreOf(rows, size)
	if len(rows) == 0 && p.Number() > 1 {
		return readerFrame{}, nil, NoMore, &NotFoundError{}
	}
	return f, rows, older, nil
}

// homeRows reads, through q, most rows of a home page of the blog f
// frames, skipping skip: the oldest first in a novel, and the newest first
// otherwise.
func homeRows(ctx context.Context, q *storedb.Queries, f readerFrame, most, skip int64) ([]postRead, error) {
	id := f.rb.row.Blog.ID
	if novel(f) {
		return postsOf(q.OldestPostsOfBlog(ctx, storedb.OldestPostsOfBlogParams{
			BlogID: id, Most: most, Skip: skip,
		}))
	}
	return postsOf(q.NewestPostsOfBlog(ctx, storedb.NewestPostsOfBlogParams{
		BlogID: id, Most: most, Skip: skip,
	}))
}

// archiveRows reads, through q, most rows of a page of the archive of the
// blog f frames, skipping skip: the oldest first in a novel, and the
// newest first otherwise.
func archiveRows(ctx context.Context, q *storedb.Queries, f readerFrame, most, skip int64) ([]archiveRead, error) {
	id := f.rb.row.Blog.ID
	if novel(f) {
		return archiveOf(q.OldestArchiveOfBlog(ctx, storedb.OldestArchiveOfBlogParams{
			BlogID: id, Most: most, Skip: skip,
		}))
	}
	return archiveOf(q.NewestArchiveOfBlog(ctx, storedb.NewestArchiveOfBlogParams{
		BlogID: id, Most: most, Skip: skip,
	}))
}

// Home returns the page p of the blog named b's home, for a: its
// published posts, not pages, HomePageSize to a page, the oldest first in
// a novel and the newest first otherwise, each render shown fresh. A page
// past the first that holds no post is *NotFoundError. It answers as frameOf,
// and ErrRenderBusy when a stale render is not drawn again in time.
func (r *Reading) Home(ctx context.Context, a Asking, b blog.Name, p address.PageNumber) (HomePage, error) {
	if err := r.Made(); err != nil {
		return HomePage{}, err
	}
	limit, cancel := context.WithTimeout(ctx, StaleRenderLimit)
	defer cancel()
	f, rows, older, err := pageOf(ctx, limit, r, a, b, p, HomePageSize, homeRows)
	if err != nil {
		return HomePage{}, err
	}
	posts, err := r.shown(ctx, limit, &f, rows)
	if err != nil {
		return HomePage{}, err
	}
	return HomePage{Frame: f.Frame, Posts: posts, Page: p, Older: older}, nil
}

// Tag returns the page p of the blog named b's posts whose public
// revision has the tag t, for a, as Home does. A tag no published post of
// the blog has is *NotFoundError, on every page.
func (r *Reading) Tag(ctx context.Context, a Asking, b blog.Name, t address.TagKey, p address.PageNumber) (TagPage,
	error,
) {
	if err := r.Made(); err != nil {
		return TagPage{}, err
	}
	limit, cancel := context.WithTimeout(ctx, StaleRenderLimit)
	defer cancel()
	var rows []postRead
	f, err := r.frameOf(ctx, limit, a, b, func(q *storedb.Queries, f readerFrame) error {
		if t == (address.TagKey{}) {
			return &NotFoundError{}
		}
		most, skip := pageQuery(p, HomePageSize)
		var err error
		if novel(f) {
			rows, err = postsOf(q.OldestTaggedPosts(ctx, storedb.OldestTaggedPostsParams{
				BlogID: f.rb.row.Blog.ID, TagKey: t.String(), Most: most, Skip: skip,
			}))
		} else {
			rows, err = postsOf(q.NewestTaggedPosts(ctx, storedb.NewestTaggedPostsParams{
				BlogID: f.rb.row.Blog.ID, TagKey: t.String(), Most: most, Skip: skip,
			}))
		}
		return err
	})
	if err != nil {
		return TagPage{}, err
	}
	rows, older := moreOf(rows, HomePageSize)
	if len(rows) == 0 {
		return TagPage{}, &NotFoundError{}
	}
	posts, err := r.shown(ctx, limit, &f, rows)
	if err != nil {
		return TagPage{}, err
	}
	return TagPage{Frame: f.Frame, Tag: t, Written: writtenOf(posts, t), Posts: posts, Page: p, Older: older}, nil
}

// writtenOf returns the tag t as the first of posts that has it writes
// it, or its key when none does.
func writtenOf(posts []PublicPost, t address.TagKey) string {
	for _, p := range posts {
		for _, w := range p.Render.Tags {
			if render.TagKey(w) == t.String() {
				return w
			}
		}
	}
	return t.String()
}

// novel reports whether f's blog reads as a novel, the oldest post first.
func novel(f readerFrame) bool {
	return f.Blog.Blog.Settings.Format == blog.FormatNovel
}

// Post returns the post or page whose slug is s in the blog named b, for
// a: its public revision, its render fresh, and, for a post in a novel,
// the posts before and after it. A draft or a scheduled post is
// *NotFoundError, to its writer too. A slug the post had before, in this blog,
// is *MovedError to where the post is now when the read rule lets a read it
// there, and *NotFoundError otherwise, so that an old address never names a
// blog a may not read. It answers as frameOf, and ErrRenderBusy as Home
// does.
func (r *Reading) Post(ctx context.Context, a Asking, b blog.Name, s post.Slug) (PostPage, error) {
	if err := r.Made(); err != nil {
		return PostPage{}, err
	}
	limit, cancel := context.WithTimeout(ctx, StaleRenderLimit)
	defer cancel()
	var shown postRead
	var counts reactionCounts
	var before, after []postRead
	f, err := r.frameOf(ctx, limit, a, b, func(q *storedb.Queries, f readerFrame) error {
		sl, err := q.SlugInBlog(ctx, storedb.SlugInBlogParams{BlogID: f.rb.row.Blog.ID, Slug: s.String()})
		if errors.Is(err, sql.ErrNoRows) {
			return &NotFoundError{}
		}
		if err != nil {
			return fmt.Errorf("a post's slug cannot be read from the database: %w", err)
		}
		if sl.Current != 1 || sl.BlogID != f.rb.row.Blog.ID {
			return r.moved(ctx, q, a, f.rb, sl)
		}
		if err := postReadable(f.rb, sl.State, a); err != nil {
			return err
		}
		if shown, err = onePost(q.PublicPostByID(ctx, sl.PostID)); err != nil {
			return err
		}
		if f.Blog.Handle != "" {
			if counts, err = r.countsOf(ctx, q, shown.ID); err != nil {
				return err
			}
		}
		before, after, err = novelNeighbours(ctx, q, f, shown)
		return err
	})
	if err != nil {
		return PostPage{}, err
	}
	posts, err := r.shown(ctx, limit, &f, []postRead{shown})
	if err != nil {
		return PostPage{}, err
	}
	posts[0].Likes, posts[0].Boosts, posts[0].Counted, posts[0].Object = counts.likes, counts.boosts, counts.at, counts.object
	f.Modified, f.Changed = latest(f.Modified, counts.at), latest(f.Changed, counts.at)
	page := PostPage{Frame: f.Frame, Post: posts[0]}
	if page.Previous, err = r.neighbour(ctx, limit, &f, before); err != nil {
		return PostPage{}, err
	}
	if page.Next, err = r.neighbour(ctx, limit, &f, after); err != nil {
		return PostPage{}, err
	}
	page.Frame = f.Frame
	return page, nil
}

// novelNeighbours reads, through q, the posts before and after shown in
// the blog of the frame f, for a post, not a page, in a novel; none for
// any other.
func novelNeighbours(ctx context.Context, q *storedb.Queries, f readerFrame, shown postRead) ([]postRead, []postRead,
	error,
) {
	if shown.Kind != post.KindPost.String() || !novel(f) {
		return nil, nil, nil
	}
	at := storedb.PostBeforeParams{BlogID: f.rb.row.Blog.ID, OrderedAt: shown.OrderedAt, ID: sql.NullInt64{Int64: shown.ID, Valid: true}}
	before, err := neighbourOf(q.PostBefore(ctx, at))
	if err != nil {
		return nil, nil, err
	}
	after, err := neighbourOf(q.PostAfter(ctx, storedb.PostAfterParams(at)))
	return before, after, err
}

// postReadable returns nil when the read rule lets a read a post in
// state, as the database spells it, in the blog rb, and the error that
// answers it otherwise. The rule needs only which state it is, so the
// state's times are left out.
func postReadable(rb readerBlog, state string, a Asking) error {
	var st post.State
	switch state {
	case post.StateName(post.Draft{}):
		st = post.Draft{}
	case post.StateName(post.Scheduled{}):
		st = post.Scheduled{}
	case post.StateName(post.Published{}):
		st = post.Published{}
	default:
		return fmt.Errorf("a post's state in the database, %q, is none of the states", state)
	}
	_, err := allowedOf(a.readPost(rb.site, rb.facts, st), rb.blog.Name)
	return err
}

// moved answers a slug sl the post had before in the blog rb: *MovedError to
// the post's address now when the read rule lets a read it there, read
// through q, and *NotFoundError for any other answer, so that the address
// names no blog a may not read. a's unlock is rb's alone, so a password
// blog the post moved to answers *NotFoundError.
func (r *Reading) moved(ctx context.Context, q *storedb.Queries, a Asking, rb readerBlog, sl storedb.SlugInBlogRow,
) error {
	there := rb
	if sl.BlogID != rb.row.Blog.ID {
		row, err := q.ReadingBlogByID(ctx, sl.BlogID)
		if err != nil {
			return fmt.Errorf("the blog a post moved to cannot be read from the database: %w", err)
		}
		if there, err = r.readerBlogOf(readingBlogRow(row), rb.site, rb.siteChanged); err != nil {
			return err
		}
	}
	if err := postReadable(there, sl.State, a); err != nil {
		return &NotFoundError{}
	}
	slug, err := post.ParseSlug(sl.Slug)
	if err != nil {
		return fmt.Errorf("a post's slug in the database: %w", err)
	}
	return &MovedError{To: address.Post{Blog: there.blog.Name, Slug: slug}}
}

// neighbour returns rows, at most one post next to another in a novel,
// as a Neighbour, its title drawn again when it shows a stale render's
// display title; the zero Neighbour for none.
func (r *Reading) neighbour(ctx, limit context.Context, f *readerFrame, rows []postRead) (Neighbour, error) {
	if len(rows) == 0 {
		return Neighbour{}, nil
	}
	posts, err := r.shown(ctx, limit, f, rows)
	if err != nil {
		return Neighbour{}, err
	}
	n := posts[0]
	return Neighbour{Title: titleOr(n.Title, n.Render.DisplayTitle), Slug: n.Slug, Lang: n.Lang, Dir: n.Dir}, nil
}

// Archive returns the page p of the blog named b's archive, for a: its
// published posts, not pages, ArchivePageSize to a page, by year in the
// blog's time zone, the oldest first in a novel and the newest first
// otherwise. An untitled post's display title comes from its render, and
// a stale one is drawn again, as Home's are. A page past the first that
// holds no post is *NotFoundError.
func (r *Reading) Archive(ctx context.Context, a Asking, b blog.Name, p address.PageNumber) (ArchivePage, error) {
	if err := r.Made(); err != nil {
		return ArchivePage{}, err
	}
	limit, cancel := context.WithTimeout(ctx, StaleRenderLimit)
	defer cancel()
	f, rows, older, err := pageOf(ctx, limit, r, a, b, p, ArchivePageSize, archiveRows)
	if err != nil {
		return ArchivePage{}, err
	}
	years, err := r.archiveYears(ctx, limit, &f, rows)
	if err != nil {
		return ArchivePage{}, err
	}
	return ArchivePage{Frame: f.Frame, Years: years, Page: p, Older: older}, nil
}

// Unlock decides the unlock form of the blog named b, for a: the blog's
// name, for the form, when it is a password blog a has not unlocked;
// *MovedError to its home when a may read it already, unlocked or its writer;
// ErrSignInNeeded for a Stranger on a members-only site; and *NotFoundError
// for a blog that is missing, that a may not read, or that is not a
// password blog.
func (r *Reading) Unlock(ctx context.Context, a Asking, b blog.Name) (blog.Name, error) {
	if err := r.Made(); err != nil {
		return blog.Name{}, err
	}
	var rb readerBlog
	err := r.store.InReadTx(ctx, func(q *storedb.Queries) error {
		var err error
		rb, err = r.decideIn(ctx, q, a, b)
		return err
	})
	if _, locked := errors.AsType[*LockedError](err); locked {
		return b, nil
	}
	if err != nil {
		return blog.Name{}, err
	}
	if !rb.blog.Settings.Visibility.NeedsPassword() {
		return blog.Name{}, &NotFoundError{}
	}
	return blog.Name{}, &MovedError{To: address.BlogHome{Blog: b}}
}

// reactionCounts are the likes and boosts of a post's object, and when
// either last changed.
type reactionCounts struct {
	likes, boosts int
	at            time.Time
	// object is the address of the post's current object, "" for none.
	object string
}

// countsOf returns the counts of the post whose database ID is id, through
// q: its object's likes and boosts, and its counts_changed_at.
func (r *Reading) countsOf(ctx context.Context, q *storedb.Queries, id int64) (reactionCounts, error) {
	obj, err := q.PostObject(ctx, id)
	if err != nil {
		return reactionCounts{}, fmt.Errorf("a post's object cannot be read from the database: %w", err)
	}
	rows, err := q.ReactionCounts(ctx, storedb.ReactionCountsParams{PostID: obj.ID, Number: obj.ObjectNumber})
	if err != nil {
		return reactionCounts{}, fmt.Errorf("a post's likes and boosts cannot be counted in the database: %w", err)
	}
	c := reactionCounts{at: millisUTC(obj.CountsChangedAt)}
	if r.fed.addrsErr != nil {
		return reactionCounts{}, fmt.Errorf("the site has no address its objects can be at: %w", r.fed.addrsErr)
	}
	blogID, okB := account.ParsePublicID(obj.BlogPublicID)
	postID, okP := account.ParsePublicID(obj.PublicID)
	if n, okN := federation.ParseObjectNumber(obj.ObjectNumber); okB && okP && okN {
		c.object = r.fed.addrs.Object(blogID, postID, n)
	}
	for _, row := range rows {
		switch row.Kind {
		case "like":
			c.likes = int(row.Total)
		case "boost":
			c.boosts = int(row.Total)
		}
	}
	return c, nil
}
