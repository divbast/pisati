// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/divbast/pisati/internal/core/access"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/auth"
	"github.com/divbast/pisati/internal/core/blog"
	"github.com/divbast/pisati/internal/core/render"
	"github.com/divbast/pisati/internal/core/site"
	"github.com/divbast/pisati/internal/store"
	"github.com/divbast/pisati/internal/store/storedb"
)

// blogDeleted is the operator's record of a blog deleted, naming the blog
// and its account by their public IDs, and who asked, never by its name.
const blogDeleted = "a blog was deleted"

// Zones loads a time zone by its IANA name, as time.LoadLocation does
// with the zone database built into Pisati: the shell's one way to turn a
// blog's blog.TimeZone into the *time.Location its dates are read in.
type Zones func(name string) (*time.Location, error)

// BlogsDeps is what NewBlogs builds Blogs from, each required: the store
// its transactions run in; Renderer, which draws a blog's description and
// signature; Hasher, which hashes a password blog's password, the Hasher
// in main; Jobs, which queues the job that draws a blog's posts again
// when its maths switch changes; Zones, which loads a blog's time zone;
// Clock and Rand, which must be safe for concurrent use, as crypto/rand's
// Reader is, and give new blogs' times and public IDs; Log, the
// operator's log; and Mode, the site's mode, config.Site.Mode, whose zero
// value is multi: in single mode an account has one blog.
type BlogsDeps struct {
	Store    *store.Store
	Renderer *Renderer
	Hasher   passwordMaker
	Jobs     Jobs
	Zones    Zones
	Clock    func() time.Time
	Rand     io.Reader
	Log      *slog.Logger
	Mode     site.Mode
}

// Blogs makes, reads, changes and deletes a writer's blogs, each change
// in one write transaction. Every method that names a blog by its public
// ID finds it through ownedBlog, so a blog of another account and no blog
// at all are the same *NotFoundError. Its methods are safe for concurrent use.
// The zero Blogs has no database: its methods return an error.
type Blogs struct {
	store    *store.Store
	renderer *Renderer
	hasher   passwordMaker
	jobs     Jobs
	zones    Zones
	clock    func() time.Time
	rnd      io.Reader
	log      *slog.Logger
	mode     site.Mode
	// afterDraw, nil but in tests, runs once a settings save has drawn the
	// blog's texts, before its write transaction begins.
	afterDraw func()
}

// NewBlogs returns the Blogs d describes, or an error naming each of d's
// fields that is missing.
func NewBlogs(d BlogsDeps) (*Blogs, error) {
	var errs []error
	if d.Store.DB() == nil {
		errs = append(errs, errors.New("app.NewBlogs was given a store that store.Open did not return, "+bug))
	}
	missing := func(what string) {
		errs = append(errs, fmt.Errorf("app.NewBlogs was given no %s, %s", what, bug))
	}
	if d.Renderer == nil {
		missing("Renderer")
	}
	if d.Hasher == nil {
		missing("Hasher")
	}
	if d.Jobs == nil {
		missing("Jobs")
	}
	if d.Zones == nil {
		missing("Zones")
	}
	if d.Clock == nil {
		missing("clock")
	}
	if d.Rand == nil {
		missing("random source")
	}
	if d.Log == nil {
		missing("logger")
	}
	if d.Mode.String() == "" {
		errs = append(errs, fmt.Errorf("app.NewBlogs was given the site mode %d, which is none of the modes, %s", d.Mode,
			bug))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return &Blogs{
		store: d.Store, renderer: d.Renderer, hasher: d.Hasher, jobs: d.Jobs, zones: d.Zones, clock: d.Clock,
		rnd: d.Rand, log: d.Log, mode: d.Mode,
	}, nil
}

// Made returns nil for Blogs that NewBlogs made, and an error for any
// other, the zero Blogs and a nil one among them.
func (b *Blogs) Made() error {
	if b == nil || b.store == nil {
		return errors.New("app.Blogs was used without app.NewBlogs, " + bug)
	}
	return nil
}

// writerOf returns the account of s, which writes: *UnauthenticatedError for
// the zero Session, and *ForbiddenError for a session that may do less than
// its account's role allows, as one that may only enrol.
func writerOf(s Session) (account.Account, error) {
	if _, ok := s.User(); !ok {
		return account.Account{}, &UnauthenticatedError{}
	}
	if s.Scope() != account.ScopeFull {
		return account.Account{}, &ForbiddenError{}
	}
	return s.Account(), nil
}

// ownedBlog returns the row of the blog whose public ID is id when the
// account of s owns it, through q: the one place a blog's ownership is
// checked, which every method that names a blog goes through. It returns
// writerOf's errors, and *NotFoundError for a blog of another account,
// whatever the caller's role, and for no blog at all, alike. blogOf reads
// the row as a blog.Blog.
func ownedBlog(ctx context.Context, q *storedb.Queries, s Session, id account.PublicID) (storedb.Blog, error) {
	acct, err := writerOf(s)
	if err != nil {
		return storedb.Blog{}, err
	}
	row, err := q.OwnedBlog(ctx, storedb.OwnedBlogParams{PublicID: id.String(), UserID: int64(acct.ID)})
	if errors.Is(err, sql.ErrNoRows) {
		return storedb.Blog{}, &NotFoundError{}
	}
	if err != nil {
		return storedb.Blog{}, fmt.Errorf("a blog cannot be read from the database: %w", err)
	}
	return row, nil
}

// ownedPost returns the post whose public ID is id, with its blog, when
// the account of s owns its blog, through q, by ownedBlog's rule: the
// blog's owner is the account. It returns writerOf's errors, and
// *NotFoundError for a post of another account's blog and for no post alike.
func ownedPost(ctx context.Context, q *storedb.Queries, s Session, id account.PublicID) (storedb.OwnedPostRow, error) {
	acct, err := writerOf(s)
	if err != nil {
		return storedb.OwnedPostRow{}, err
	}
	row, err := q.OwnedPost(ctx, storedb.OwnedPostParams{PublicID: id.String(), UserID: int64(acct.ID)})
	if errors.Is(err, sql.ErrNoRows) {
		return storedb.OwnedPostRow{}, &NotFoundError{}
	}
	if err != nil {
		return storedb.OwnedPostRow{}, fmt.Errorf("a post cannot be read from the database: %w", err)
	}
	return row, nil
}

// blogOf returns row as a blog.Blog, its time zone loaded with zones. A
// column that holds what this Pisati never writes is an error.
func blogOf(row storedb.Blog, zones Zones) (blog.Blog, error) {
	var errs []error
	note := func(err error) {
		if err != nil {
			errs = append(errs, err)
		}
	}
	public, ok := account.ParsePublicID(row.PublicID)
	if !ok {
		note(errors.New("its public ID is not one"))
	}
	name, err := blog.ParseName(row.Name)
	note(err)
	var s blog.Settings
	s.Title, err = blog.ParseTitle(row.Title)
	note(err)
	s.Description, err = blog.ParseDescription(row.Description)
	note(err)
	s.Signature, err = blog.ParseSignature(row.Signature)
	note(err)
	if s.Visibility, ok = blog.ParseVisibility(row.Visibility); !ok {
		note(errors.New("its visibility is not one"))
	}
	if s.Format, ok = blog.ParseFormat(row.Format); !ok {
		note(errors.New("its format is not one"))
	}
	s.Lang, err = render.ParseLang(row.Lang)
	note(err)
	if s.Dir, ok = render.ParseDir(row.Dir); !ok {
		note(errors.New("its direction is not one"))
	}
	loc, err := zones(row.TimeZone)
	note(err)
	s.Zone, err = blog.NewTimeZone(row.TimeZone, loc)
	note(err)
	switch row.Maths {
	case 0:
		s.Maths = render.MathsOff
	case 1:
		s.Maths = render.MathsOn
	default:
		note(errors.New("its maths switch is not one"))
	}
	s.Look.Accent, err = blog.ParseAccentHue(strconv.FormatInt(row.AccentHue, 10))
	note(err)
	if s.Look.Width, ok = blog.ParseWidth(row.Width); !ok {
		note(errors.New("its width is not one"))
	}
	if s.Look.Scheme, ok = blog.ParseScheme(row.Scheme); !ok {
		note(errors.New("its scheme is not one"))
	}
	s.Verification, err = blog.ParseVerification(row.VerificationURL.String)
	note(err)
	if s.Feed, ok = blog.ParseFeedContent(row.FeedContent); !ok {
		note(errors.New("its feed content is not one"))
	}
	switch row.GopherOn {
	case 0:
		s.Gopher = blog.GopherOff
	case 1:
		s.Gopher = blog.GopherOn
	default:
		note(errors.New("its Gopher switch is not one"))
	}
	if err := errors.Join(errs...); err != nil {
		return blog.Blog{}, fmt.Errorf("a blog in the database cannot be read: %w", err)
	}
	return blog.Blog{ID: blog.ID(row.ID), PublicID: public, Owner: auth.UserID(row.UserID), Name: name, Settings: s}, nil
}

// BlogSummary is a blog as the list of a writer's blogs shows it: its
// public ID, name, title and visibility, how many posts it has, not
// counting its pages, how many accounts follow it, whether it is on the
// fediverse, and if not, why; its Standing; and Note, what an admin of
// the site did to it, while it is hidden or suspended and for admin.LiftShown after it
// was made normal again, the zero StandingNote otherwise.
type BlogSummary struct {
	PublicID   account.PublicID
	Name       blog.Name
	Title      blog.Title
	Visibility blog.Visibility
	Posts      int
	Followers  int
	Fediverse  FediverseState
	Standing   blog.Standing
	Note       StandingNote
}

// List returns the blogs of the account of s, oldest first, each with
// what an admin of the site did to it, as BlogSummary's Note says. It
// returns writerOf's errors.
func (b *Blogs) List(ctx context.Context, s Session) ([]BlogSummary, error) {
	if err := b.Made(); err != nil {
		return nil, err
	}
	acct, err := writerOf(s)
	if err != nil {
		return nil, err
	}
	var list []BlogSummary
	now := b.clock()
	err = b.store.InReadTx(ctx, func(q *storedb.Queries) error {
		rows, err := q.BlogsOfUser(ctx, int64(acct.ID))
		if err != nil {
			return fmt.Errorf("the account's blogs cannot be read from the database: %w", err)
		}
		set, own, err := fediverseSettings(ctx, q)
		if err != nil {
			return err
		}
		list = make([]BlogSummary, 0, len(rows))
		for _, row := range rows {
			sum, err := summaryOf(row)
			if err != nil {
				return err
			}
			n, err := q.CountPostsOfBlog(ctx, row.ID)
			if err != nil {
				return fmt.Errorf("a blog's posts cannot be counted in the database: %w", err)
			}
			sum.Posts = int(n.Posts - n.Pages)
			followers, err := q.CountFollowersOfBlog(ctx, row.ID)
			if err != nil {
				return fmt.Errorf("a blog's followers cannot be counted in the database: %w", err)
			}
			sum.Followers = int(followers)
			standing, err := standingIn(row.Standing)
			if err != nil {
				return err
			}
			sum.Fediverse = fediverseOf(set, own, sum.Visibility, standing, acct.State)
			sum.Standing = standing
			sum.Note = noteOf(standing, row.StandingReason, row.StandingAt, now)
			list = append(list, sum)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return list, nil
}

// summaryOf returns row as a BlogSummary, with no posts counted.
func summaryOf(row storedb.BlogsOfUserRow) (BlogSummary, error) {
	public, ok := account.ParsePublicID(row.PublicID)
	name, nameErr := blog.ParseName(row.Name)
	title, titleErr := blog.ParseTitle(row.Title)
	v, known := blog.ParseVisibility(row.Visibility)
	if !ok || nameErr != nil || titleErr != nil || !known {
		return BlogSummary{}, errors.New("a blog in the database cannot be read: it holds a value this Pisati " +
			"never writes")
	}
	return BlogSummary{PublicID: public, Name: name, Title: title, Visibility: v}, nil
}

// Gone returns the name typed, read as Make reads one, and true when it
// is the name of a blog the account of s deleted: what a blog's deletion
// sent again names, which answers as the first did. Any other name, a
// blog another account deleted or a deleted account's username among
// them, is false, as a name never used is, so that no account learns
// which names another account's deletions keep. A name the rules refuse
// is an *InvalidError of FieldBlogName with Malformed; it returns writerOf's
// errors too.
func (b *Blogs) Gone(ctx context.Context, s Session, typed string) (blog.Name, bool, error) {
	if err := b.Made(); err != nil {
		return blog.Name{}, false, err
	}
	acct, err := writerOf(s)
	if err != nil {
		return blog.Name{}, false, err
	}
	n, err := blog.ParseName(strings.TrimSpace(typed))
	if err != nil {
		return blog.Name{}, false, fmt.Errorf("%w: %w", &InvalidError{Field: FieldBlogName, Reason: Malformed}, err)
	}
	var gone bool
	err = b.store.InReadTx(ctx, func(q *storedb.Queries) error {
		g, err := q.OwnBlogTombstoned(ctx, storedb.OwnBlogTombstonedParams{UserID: int64(acct.ID), Name: n.String()})
		if err != nil {
			return fmt.Errorf("whether a name was a blog the account deleted cannot be read from the database: %w", err)
		}
		gone = g == 1
		return nil
	})
	return n, gone, err
}

// ownBlogNamed returns the blog of the account user named n, through q,
// and false when it has none.
func ownBlogNamed(ctx context.Context, q *storedb.Queries, user auth.UserID, n blog.Name) (storedb.Blog, bool, error) {
	rows, err := q.BlogsOfUser(ctx, int64(user))
	if err != nil {
		return storedb.Blog{}, false, fmt.Errorf("the account's blogs cannot be read from the database: %w", err)
	}
	for _, r := range rows {
		if r.Name != n.String() {
			continue
		}
		row, err := q.BlogByID(ctx, r.ID)
		if err != nil {
			return storedb.Blog{}, false, fmt.Errorf("a blog cannot be read from the database: %w", err)
		}
		return row, true, nil
	}
	return storedb.Blog{}, false, nil
}

// Make makes a blog named name for the account of s: the name as typed,
// read by the username rules, with A to Z as a to z; the default settings,
// with the site's default visibility. It returns writerOf's errors; an
// *InvalidError of FieldBlogName with Malformed for a name the rules refuse,
// NotAllowed for a reserved one, and Taken for one an account, a blog or
// a tombstone holds, the account's own username aside; and a *ConflictError
// wrapping blog.ErrBlogLimit for an account with as many blogs as the
// site allows, and one wrapping ErrBlogsHeld for an account one of whose
// blogs is suspended, or was deleted while suspended. The name is checked, and the blog made, in one write
// transaction, so that no two takers both get it. A name of a blog of the
// account's own that Make made is Make sent again, as a second click
// sends it: it returns that blog, as the first did, and makes none.
func (b *Blogs) Make(ctx context.Context, s Session, name string) (blog.Blog, error) {
	if err := b.Made(); err != nil {
		return blog.Blog{}, err
	}
	acct, err := writerOf(s)
	if err != nil {
		return blog.Blog{}, err
	}
	n, err := blogNameToMake(name)
	if err != nil {
		return blog.Blog{}, err
	}
	var made blog.Blog
	err = inTx(ctx, b.store, func(q *storedb.Queries, _ *opLog) error {
		// A blog of the account's own with the name is this Make sent
		// again, as a second click sends it: it answers as the first did.
		// The blog named after the account was never made by Make, so its
		// name stays taken.
		own, ok, err := ownBlogNamed(ctx, q, acct.ID, n)
		if err != nil {
			return err
		}
		if ok && n != blog.NameOf(acct.Username) {
			made, err = blogOf(own, b.zones)
			return err
		}
		set, err := b.mayMake(ctx, q, acct.ID)
		if err != nil {
			return err
		}
		switch free, err := nameFreeFor(ctx, q, n, acct.ID); {
		case err != nil:
			return err
		case !free:
			return &InvalidError{Field: FieldBlogName, Reason: Taken}
		}
		role, err := roleOf(ctx, q, acct.ID)
		if err != nil {
			return err
		}
		made, err = insertBlog(ctx, q, b.rnd, newBlog{
			owner: acct.ID, role: role, name: n,
			settings: blog.DefaultSettings(n, set.StartVisibility()), now: b.clock(),
			fingerprint: b.renderer.fingerprint(),
		})
		return err
	})
	if err != nil {
		return blog.Blog{}, err
	}
	return made, nil
}

// mayMake returns the site's blog settings, through q, when the account
// user may make another blog: a *ConflictError wrapping ErrBlogsHeld
// while one of its blogs is suspended, or once one was deleted while
// suspended, and one wrapping blog.ErrBlogLimit when it has as many as
// the site allows.
func (b *Blogs) mayMake(ctx context.Context, q *storedb.Queries, user auth.UserID) (blog.SiteSettings, error) {
	set, err := blogSettingsIn(ctx, q)
	if err != nil {
		return blog.SiteSettings{}, err
	}
	if b.mode == site.ModeSingle {
		set.PerAccount = blog.OnePerAccount()
	}
	switch held, err := blogsHeld(ctx, q, user); {
	case err != nil:
		return blog.SiteSettings{}, err
	case held.Own == 1 || held.Suspended == 1:
		return blog.SiteSettings{}, fmt.Errorf("%w: %w", &ConflictError{}, ErrBlogsHeld)
	}
	have, err := q.CountBlogsOfUser(ctx, int64(user))
	if err != nil {
		return blog.SiteSettings{}, fmt.Errorf("the account's blogs cannot be counted in the database: %w", err)
	}
	if err := blog.CanMake(int(have), set); err != nil {
		return blog.SiteSettings{}, fmt.Errorf("%w: %w", &ConflictError{}, err)
	}
	return set, nil
}

// blogNameToMake reads name, as typed for a new blog, by the username
// rules: an *InvalidError of FieldBlogName with NotAllowed for a reserved
// name, and with Malformed for any other the rules refuse.
func blogNameToMake(name string) (blog.Name, error) {
	n, err := blog.ParseName(strings.TrimSpace(name))
	if err != nil {
		reason := Malformed
		if errors.Is(err, account.ErrUsernameReserved) {
			reason = NotAllowed
		}
		return blog.Name{}, fmt.Errorf("%w: %w", &InvalidError{Field: FieldBlogName, Reason: reason}, err)
	}
	return n, nil
}

// Single returns the name of the site owner's blog, whatever it is named,
// which a site in single mode serves at its root, in one indexed read; and
// false before the owner exists, as before the site is set up, or while
// the owner has no blog. Single mode allows an account one blog: of a
// multi site's owner with several, it names the first made.
func (b *Blogs) Single(ctx context.Context) (blog.Name, bool, error) {
	if err := b.Made(); err != nil {
		return blog.Name{}, false, err
	}
	raw, err := b.store.Queries().OwnersBlog(ctx)
	if errors.Is(err, sql.ErrNoRows) {
		return blog.Name{}, false, nil
	}
	if err != nil {
		return blog.Name{}, false, fmt.Errorf("the owner's blog cannot be read from the database: %w", err)
	}
	name, err := blog.ParseName(raw)
	if err != nil {
		return blog.Name{}, false, fmt.Errorf("the owner's blog in the database cannot be read: %w", err)
	}
	return name, true, nil
}

// roleOf returns the role the account user has now, through q.
func roleOf(ctx context.Context, q *storedb.Queries, user auth.UserID) (account.Role, error) {
	st, err := q.UserStanding(ctx, int64(user))
	if errors.Is(err, sql.ErrNoRows) {
		return 0, &UnauthenticatedError{}
	}
	if err != nil {
		return 0, fmt.Errorf("the account's role cannot be read from the database: %w", err)
	}
	r, err := account.ParseRole(st.Role)
	if err != nil {
		return 0, fmt.Errorf("the account's role in the database: %w", err)
	}
	return r, nil
}

// BlogView is a blog as its settings page shows it: the blog; whether a
// password is set for it; its custom CSS, as its writer wrote it, and the
// trust the writer's CSS is rewritten for now; how many posts and pages
// it has, together and the pages alone; whether it is the blog named
// after its account, which goes only with the account; how many accounts
// follow it; whether it is on the fediverse, and if not, why; its
// Standing; and whether the read rule lets Gopher serve it with its
// switch on.
type BlogView struct {
	Blog        blog.Blog
	PasswordSet bool
	CSS         string
	CSSTrust    render.Trust
	Posts       int
	Pages       int
	AccountBlog bool
	Followers   int
	Fediverse   FediverseState
	Standing    blog.Standing
	Gopher      GopherReach
}

// GopherReach says whether Gopher may serve a blog with its switch on, by
// access.ReadGopher, so that its settings page and Gopher never disagree.
// The zero GopherReach is none, which no blog has.
type GopherReach uint8

// The answers.
const (
	// GopherOpen is a blog the read rule lets Gopher serve: public or
	// unlisted, by an active writer, on a site that is not members-only.
	GopherOpen GopherReach = iota + 1
	// GopherClosed is any other blog: not everyone may read it.
	GopherClosed
)

// gopherReachOf returns whether Gopher may serve the blog b, in standing
// standing, of an account in state writer, on a site of own, were its
// switch on.
func gopherReachOf(own site.Settings, b blog.Blog, standing blog.Standing, writer account.State) GopherReach {
	w := access.WriterOff
	if writer == account.StateActive {
		w = access.WriterActive
	}
	facts := access.Blog{
		Owner: b.Owner, Writer: w, Standing: standing, Visibility: b.Settings.Visibility, Gopher: blog.GopherOn,
	}
	if _, ok := access.ReadGopher(own, facts).(access.Allowed); ok {
		return GopherOpen
	}
	return GopherClosed
}

// Get returns the blog id of the account of s, as its settings page shows
// it. It returns ownedBlog's errors.
func (b *Blogs) Get(ctx context.Context, s Session, id account.PublicID) (BlogView, error) {
	if err := b.Made(); err != nil {
		return BlogView{}, err
	}
	acct, err := writerOf(s)
	if err != nil {
		return BlogView{}, err
	}
	var v BlogView
	err = b.store.InReadTx(ctx, func(q *storedb.Queries) error {
		row, err := ownedBlog(ctx, q, s, id)
		if err != nil {
			return err
		}
		if v.Blog, err = blogOf(row, b.zones); err != nil {
			return err
		}
		css, err := q.BlogCSS(ctx, row.ID)
		switch {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return fmt.Errorf("a blog's CSS cannot be read from the database: %w", err)
		default:
			v.CSS = css.Source
		}
		n, err := q.CountPostsOfBlog(ctx, row.ID)
		if err != nil {
			return fmt.Errorf("a blog's posts cannot be counted in the database: %w", err)
		}
		v.Posts, v.Pages = int(n.Posts), int(n.Pages)
		v.PasswordSet = row.PasswordHash.Valid
		role, err := roleOf(ctx, q, acct.ID)
		if err != nil {
			return err
		}
		v.CSSTrust = render.TrustOf(role)
		followers, err := q.CountFollowersOfBlog(ctx, row.ID)
		if err != nil {
			return fmt.Errorf("a blog's followers cannot be counted in the database: %w", err)
		}
		v.Followers = int(followers)
		set, own, err := fediverseSettings(ctx, q)
		if err != nil {
			return err
		}
		standing, err := standingIn(row.Standing)
		if err != nil {
			return err
		}
		v.Standing = standing
		v.Fediverse = fediverseOf(set, own, v.Blog.Settings.Visibility, standing, acct.State)
		v.Gopher = gopherReachOf(own, v.Blog, standing, acct.State)
		return nil
	})
	if err != nil {
		return BlogView{}, err
	}
	v.AccountBlog = errors.Is(blog.CanDelete(v.Blog, acct.Username), blog.ErrAccountBlog)
	return v, nil
}

// Delete deletes the blog id of the account of s, at once, once typed,
// trimmed and read with A to Z as a to z, is its name: in one write
// transaction, the blog, and with it, by the database's cascades, its CSS,
// its posts and all that goes with them; its name, kept as a tombstone, so
// that no account or blog takes it again; and the time the site's pages
// changed, as it leaves the reader and the sitemap; for a suspended blog,
// the account's block on new blogs, which then outlives it (ErrBlogsHeld);
// and its actor departs
// (depart): its address answers as gone, and a blog on the fediverse sends
// its followers its Delete. Once it commits, the operator's log gets one
// record, at info, naming the blog and its account by their public IDs. It
// returns sensitive's errors, as it asks for a step-up; ownedBlog's; a
// *ConflictError wrapping blog.ErrAccountBlog for the blog named after its
// account, whatever was typed; and an *InvalidError of FieldBlogName with
// Mismatch when typed is not its name. Each refusal deletes nothing.
func (b *Blogs) Delete(ctx context.Context, s Session, id account.PublicID, typed string) error {
	if err := b.Made(); err != nil {
		return err
	}
	if err := sensitive(s, b.clock()); err != nil {
		return err
	}
	acct, err := writerOf(s)
	if err != nil {
		return err
	}
	name, nameErr := blog.ParseName(strings.TrimSpace(typed))
	return inSQLTx(ctx, b.store, func(tx *sql.Tx, q *storedb.Queries, ops *opLog) error {
		row, err := ownedBlog(ctx, q, s, id)
		if err != nil {
			return err
		}
		found, err := blogOf(row, b.zones)
		if err != nil {
			return err
		}
		if err := blogDeletable(found, acct.Username); err != nil {
			return err
		}
		if nameErr != nil || name.String() != row.Name {
			return &InvalidError{Field: FieldBlogName, Reason: Mismatch}
		}
		now := b.clock()
		if err := holdIfSuspended(ctx, q, row, acct.ID); err != nil {
			return err
		}
		if err := departBlog(ctx, tx, q, b.jobs, blog.ID(row.ID), now); err != nil {
			return err
		}
		if err := eraseBlog(ctx, q, row, acct.ID); err != nil {
			return err
		}
		// The blog leaves the reader and the sitemap, which no post's time
		// left there shows.
		if err := siteChanged(ctx, q, now); err != nil {
			return err
		}
		log, public, owner := b.log, row.PublicID, acct.PublicID.String()
		ops.add(func(ctx context.Context) {
			log.InfoContext(ctx, blogDeleted, "blog", public, "account", owner, "by", ActorAccount.String())
		})
		return nil
	})
}

// eraseBlog deletes the blog row of the account user, through q, with
// what its deletion leaves behind it, and keeps its name as tombstones.
func eraseBlog(ctx context.Context, q *storedb.Queries, row storedb.Blog, user auth.UserID) error {
	switch n, err := q.DeleteBlog(ctx, row.ID); {
	case err != nil:
		return fmt.Errorf("the blog cannot be deleted from the database: %w", err)
	case n != 1:
		return fmt.Errorf("deleting the blog %d, which the transaction read, deleted %d rows, not 1, %s", row.ID, n, bug)
	}
	if err := eraseOrphans(ctx, q); err != nil {
		return err
	}
	return blogDeletedTombstones(ctx, q, user, row.Name)
}

// holdIfSuspended keeps the account user from making new blogs, through
// q, when the blog row, which is being deleted, is suspended: the block a
// suspension puts on its account outlives the blog.
func holdIfSuspended(ctx context.Context, q *storedb.Queries, row storedb.Blog, user auth.UserID) error {
	if row.Standing != blog.StandingSuspended.String() {
		return nil
	}
	if err := q.SetBlogsHeld(ctx, storedb.SetBlogsHeldParams{Held: 1, ID: int64(user)}); err != nil {
		return fmt.Errorf("the account's block on new blogs cannot be saved in the database: %w", err)
	}
	return nil
}

// blogDeletable returns nil when the blog found may be deleted by the
// account username; a *ConflictError wrapping blog.ErrAccountBlog for the blog
// named after the account; and any other refusal of blog.CanDelete.
func blogDeletable(found blog.Blog, username account.Username) error {
	if err := blog.CanDelete(found, username); errors.Is(err, blog.ErrAccountBlog) {
		return fmt.Errorf("%w: %w", &ConflictError{}, err)
	} else if err != nil {
		return fmt.Errorf("the blog cannot be deleted: %w", err)
	}
	return nil
}

// blogDeletedTombstones keeps the name of a deleted blog of the account
// user as tombstones, through q: as a username, so that no account or
// blog takes it again, and as the account's blog name.
func blogDeletedTombstones(ctx context.Context, q *storedb.Queries, user auth.UserID, name string) error {
	if err := q.InsertUsernameTombstone(ctx, name); err != nil {
		return fmt.Errorf("the deleted blog's name cannot be kept as a tombstone: %w", err)
	}
	if err := q.InsertBlogTombstone(ctx, storedb.InsertBlogTombstoneParams{UserID: int64(user), Name: name}); err != nil {
		return fmt.Errorf("the deleted blog's name cannot be kept as the account's: %w", err)
	}
	return nil
}

// CSSFile returns the CSS file whose name is hash, the lower-case hex
// SHA-256 of its bytes, and true; or false when no blog's file has that
// name, or every blog whose file has it is suspended, as a suspended
// blog's file answers as missing. Two blogs whose files are the same
// bytes share the name. A file rewritten for more trust than its blog's
// owner has now, as after a demotion, is found first among those that
// share the name, and rewritten for the owner's trust, and stored, before
// anything is served: the name is then served only when a blog's file of
// that name is its owner's, and is otherwise no longer a file, as the
// bytes no longer fit it.
func (b *Blogs) CSSFile(ctx context.Context, hash string) (string, bool, error) {
	if err := b.Made(); err != nil {
		return "", false, err
	}
	if !cssHashForm(hash) {
		return "", false, nil
	}
	row, found, err := cssFileRow(ctx, b.store.Queries(), hash)
	if err != nil || !found {
		return "", false, err
	}
	if trustOfRole(row.RewrittenRole) > trustOfRole(row.OwnerRole) {
		if err := inTx(ctx, b.store, func(q *storedb.Queries, _ *opLog) error {
			return rewriteForOwner(ctx, q, row.BlogID, b.clock())
		}); err != nil {
			return "", false, err
		}
		// The rows that share the name, with that one rewritten: another
		// blog's file of the same bytes may still be its owner's.
		if row, found, err = cssFileRow(ctx, b.store.Queries(), hash); err != nil || !found {
			return "", false, err
		}
		if trustOfRole(row.RewrittenRole) > trustOfRole(row.OwnerRole) {
			return "", false, nil
		}
	}
	return cssFile(row.AccentHue, row.Rewritten), true, nil
}

// cssFileRow returns, through q, the row of a blog's CSS file named hash,
// one rewritten for more trust than its owner has first, and false when
// there is none, or when every blog whose file it is is suspended: the
// query gives a suspended blog's row last.
func cssFileRow(ctx context.Context, q *storedb.Queries, hash string) (storedb.CSSFileRow, bool, error) {
	row, err := q.CSSFile(ctx, hash)
	if errors.Is(err, sql.ErrNoRows) {
		return storedb.CSSFileRow{}, false, nil
	}
	if err != nil {
		return storedb.CSSFileRow{}, false, fmt.Errorf("a CSS file cannot be read from the database: %w", err)
	}
	standing, err := standingIn(row.Standing)
	if err != nil || !standing.Reaches() {
		return storedb.CSSFileRow{}, false, err
	}
	return row, true, nil
}

// rewriteForOwner rewrites the CSS of the blog id for its owner's trust
// now, through q, when it was rewritten for more, and stores it under the
// name of its new bytes, keeping when its writer saved it; the blog
// records that it changed at at.
func rewriteForOwner(ctx context.Context, q *storedb.Queries, id int64, at time.Time) error {
	blogRow, err := q.BlogByID(ctx, id)
	if err != nil {
		return fmt.Errorf("a blog cannot be read from the database: %w", err)
	}
	role, err := roleOf(ctx, q, auth.UserID(blogRow.UserID))
	if err != nil {
		return err
	}
	css, err := q.BlogCSS(ctx, id)
	if err != nil {
		return fmt.Errorf("a blog's CSS cannot be read from the database: %w", err)
	}
	if trustOfRole(css.RewrittenRole) <= render.TrustOf(role) {
		return nil
	}
	rewritten, err := render.RewriteCSS(css.Source, render.TrustOf(role))
	if err != nil {
		return fmt.Errorf("a blog's CSS, read once, cannot be read again: %w", err)
	}
	if err := storeCSS(ctx, q, id, cssRow{
		source: css.Source, hue: blogRow.AccentHue, role: role, saved: time.UnixMilli(css.UpdatedAt),
	}.rewrittenAs(rewritten)); err != nil {
		return err
	}
	if err := q.SetBlogChangedAt(ctx, storedb.SetBlogChangedAtParams{ChangedAt: at.UnixMilli(), ID: id}); err != nil {
		return fmt.Errorf("when a blog changed cannot be saved in the database: %w", err)
	}
	return nil
}

// cssHashForm reports whether s is written as a CSS file's name is: 64
// lower-case hex digits.
func cssHashForm(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
