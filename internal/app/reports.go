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
	"time"

	"github.com/pisati-platform/pisati/internal/core/access"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/admin"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/federation"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// ReportsShown is how many reports a page of the panel's reports shows.
const ReportsShown = 50

// The operator's log lines of reports, at most one of each for a report.
// Neither holds a report's comment or the account that sent it: the
// server's host, and the blogs or the count, alone.
const (
	reportStored  = "a server reported one or more blogs"
	reportDropped = "a report was dropped for some or all of its blogs: too many open reports from this server"
)

// ReportState is whether a report is open or closed. String spells each
// as the database holds it. The zero ReportState is none: Page refuses
// it.
type ReportState uint8

// The report states.
const (
	// ReportOpen is a report no admin has closed, or one opened again.
	ReportOpen ReportState = iota + 1
	// ReportClosed is a report an admin closed.
	ReportClosed
)

// String returns s as the database spells it, open or closed; "" for the
// zero ReportState and for any value that is not one of the constants.
func (s ReportState) String() string {
	switch s {
	case ReportOpen:
		return "open"
	case ReportClosed:
		return "closed"
	}
	return ""
}

// BlogRef is the blog a report is about, by its name and public ID.
type BlogRef struct {
	Name     blog.Name
	PublicID account.PublicID
}

// PostRef is a post a report names, by its public ID; Readable, whether
// an admin may read it, as access.AdminReads says; and Title, the title
// its readers see, "" unless Readable.
type PostRef struct {
	ID       account.PublicID
	Title    string
	Readable bool
}

// ReportItem is a report another server sent about a blog of the site:
// its public ID; Host, the server that sent it; Blog; Posts, those of
// the blog it names that are there still; Comment, the server's comment
// as plain text, which is that server's claim and never HTML; Made, when
// it arrived; and Open, whether it is open.
type ReportItem struct {
	ID      account.PublicID
	Host    string
	Blog    BlogRef
	Posts   []PostRef
	Comment string
	Made    time.Time
	Open    bool
}

// ReportPage is one page of the reports in one state: Reports, in the
// order they arrived, ReportsShown at most; and Next, which Page takes as
// after to give the next page, 0 when there are no more.
type ReportPage struct {
	Reports []ReportItem
	Next    int64
}

// ReportsDeps is what NewReports builds Reports from, each required: the
// store reports are kept in; Clock; Rand, which must be safe for
// concurrent use, as crypto/rand's Reader is, and from which a report's
// public ID is drawn; and Logger, the operator's log.
type ReportsDeps struct {
	Store  *store.Store
	Clock  func() time.Time
	Rand   io.Reader
	Logger *slog.Logger
}

// Reports keeps the reports other servers send about the site's blogs,
// for the site's admins: the inbox stores them, and the panel reads,
// closes and opens them again. Nothing is ever sent back to the server
// that reported. Its methods are safe for concurrent use. The zero
// Reports has no database: its methods return an error.
type Reports struct {
	db      *store.Store
	clock   func() time.Time
	rnd     io.Reader
	logger  *slog.Logger
	history *AdminHistory
}

// NewReports returns the Reports d describes, or an error naming each of
// d's fields that is missing.
func NewReports(d ReportsDeps) (*Reports, error) {
	if err := missingDeps("app.NewReports", "ReportsDeps",
		depNeed{"Store", "a store that store.Open returned", d.Store.DB() == nil},
		depNeed{"Clock", "a clock", d.Clock == nil},
		depNeed{"Rand", "a random source", d.Rand == nil},
		depNeed{"Logger", "the operator's log", d.Logger == nil},
	); err != nil {
		return nil, err
	}
	return &Reports{
		db: d.Store, clock: d.Clock, rnd: d.Rand, logger: d.Logger,
		history: newAdminHistory(d.Store, d.Clock, d.Logger),
	}, nil
}

// Made returns nil for Reports that NewReports made, and an error for
// any other, the zero Reports and a nil one among them.
func (r *Reports) Made() error {
	if r == nil || r.db == nil {
		return errors.New("app.Reports was used without app.NewReports, " + bug)
	}
	return nil
}

// store stores d, a report from the server at host, through q in the
// inbox's transaction, at now: one open report for each blog of d's that
// is there, with those of d's posts that are that blog's, read from each
// post itself, and d's comment. At the first blog past the
// admin.MaxOpenReportsPerServer open reports host may have, the rest of d
// is dropped. The operator's log is told, through ops, in one line of the
// blogs stored, and in one of the rest dropped, with the count.
func (r *Reports) store(ctx context.Context, q *storedb.Queries, ops *opLog, host string, d federation.StoreReport,
	now time.Time,
) error {
	if err := r.Made(); err != nil {
		return err
	}
	var stored []string
	for _, b := range d.Blogs {
		row, ok, err := inboxBlog(ctx, q, b)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		open, err := q.CountOpenReportsFrom(ctx, host)
		if err != nil {
			return fmt.Errorf("a server's open reports cannot be counted in the database: %w", err)
		}
		if open >= admin.MaxOpenReportsPerServer {
			ops.add(func(ctx context.Context) {
				r.logger.WarnContext(ctx, reportDropped, "host", host, "open", open)
			})
			break
		}
		public, err := newReportID(r.rnd)
		if err != nil {
			return err
		}
		id, err := q.InsertReport(ctx, storedb.InsertReportParams{
			PublicID: public.String(), BlogID: row.ID, Host: host, Comment: d.Comment, MadeAt: now.UnixMilli(),
		})
		if err != nil {
			return fmt.Errorf("a report cannot be saved in the database: %w", err)
		}
		if err := reportPosts(ctx, q, id, b, d.Posts); err != nil {
			return err
		}
		stored = append(stored, b.String())
	}
	if len(stored) > 0 {
		ops.add(func(ctx context.Context) {
			r.logger.WarnContext(ctx, reportStored, "host", host, "blogs", stored)
		})
	}
	return nil
}

// reportPosts stores, through q, that the report id names each of posts
// that is there and is, as the post itself says, of the blog b, whatever
// blog its address names.
func reportPosts(ctx context.Context, q *storedb.Queries, id int64, b account.PublicID, posts []federation.ObjectRef) error {
	for _, ref := range posts {
		p, ok, err := postByPublic(ctx, q, ref.Post)
		if err != nil {
			return err
		}
		if !ok || p.blog != b {
			continue
		}
		if err := q.InsertReportPost(ctx, storedb.InsertReportPostParams{ReportID: id, PostID: p.id}); err != nil {
			return fmt.Errorf("a post of a report cannot be saved in the database: %w", err)
		}
	}
	return nil
}

// newReportID returns a new report's public ID, drawn from rnd.
func newReportID(rnd io.Reader) (account.PublicID, error) {
	var b [16]byte
	if _, err := io.ReadFull(rnd, b[:]); err != nil {
		return account.PublicID{}, fmt.Errorf("the %d random bytes of a new report's public ID cannot be read: %w", len(b), err)
	}
	public, err := account.NewPublicID(b)
	if err != nil {
		return account.PublicID{}, fmt.Errorf("a new report's public ID cannot be made: %w", err)
	}
	return public, nil
}

// reportRow is what the panel reads of a report.
type reportRow = storedb.ReportsAfterRow

// Page returns the page of the reports in state that s's admin asks for:
// the ReportsShown that arrived after the report Next named, oldest
// first, or the oldest for after 0, read in one read transaction. The
// panel shows the open ones first. It returns panelAdmin's refusals of s.
// A state that is none of the constants is a bug, and an error.
func (r *Reports) Page(ctx context.Context, s Session, state ReportState, after int64) (ReportPage, error) {
	if err := r.Made(); err != nil {
		return ReportPage{}, err
	}
	if state.String() == "" {
		return ReportPage{}, fmt.Errorf("app.Reports.Page was given the state %d, which is none, %s", state, bug)
	}
	var page ReportPage
	err := r.db.InReadTx(ctx, func(q *storedb.Queries) error {
		if _, _, err := panelAdmin(ctx, q, s, r.clock()); err != nil {
			return err
		}
		rows, err := q.ReportsAfter(ctx, storedb.ReportsAfterParams{
			State: state.String(), After: max(after, 0), Batch: ReportsShown + 1,
		})
		if err != nil {
			return fmt.Errorf("the reports cannot be read from the database: %w", err)
		}
		if len(rows) > ReportsShown {
			rows = rows[:ReportsShown]
			page.Next = rows[ReportsShown-1].ID
		}
		page.Reports = make([]ReportItem, 0, len(rows))
		for _, row := range rows {
			item, err := reportItem(ctx, q, row)
			if err != nil {
				return err
			}
			page.Reports = append(page.Reports, item)
		}
		return nil
	})
	if err != nil {
		return ReportPage{}, err
	}
	return page, nil
}

// Get returns the report id, as s's admin reads it, in one read
// transaction. It returns panelAdmin's refusals of s first, and a
// *NotFoundError for no report id.
func (r *Reports) Get(ctx context.Context, s Session, id account.PublicID) (ReportItem, error) {
	if err := r.Made(); err != nil {
		return ReportItem{}, err
	}
	var item ReportItem
	err := r.db.InReadTx(ctx, func(q *storedb.Queries) error {
		if _, _, err := panelAdmin(ctx, q, s, r.clock()); err != nil {
			return err
		}
		row, err := q.ReportByPublicID(ctx, id.String())
		if errors.Is(err, sql.ErrNoRows) {
			return &NotFoundError{}
		}
		if err != nil {
			return fmt.Errorf("a report cannot be read from the database: %w", err)
		}
		item, err = reportItem(ctx, q, reportRow(row))
		return err
	})
	if err != nil {
		return ReportItem{}, err
	}
	return item, nil
}

// reportItem returns the report row holds, with its posts, read through
// q, or an error when row holds what this Pisati does not write.
func reportItem(ctx context.Context, q *storedb.Queries, row reportRow) (ReportItem, error) {
	var errs []error
	id, err := parsePublicID(row.PublicID)
	errs = append(errs, err)
	blogID, err := parsePublicID(row.BlogPublicID)
	errs = append(errs, err)
	name, err := blog.ParseName(row.BlogName)
	errs = append(errs, err)
	if err := errors.Join(errs...); err != nil {
		return ReportItem{}, fmt.Errorf("a report in the database cannot be read: %w", err)
	}
	posts, err := q.ReportPosts(ctx, row.ID)
	if err != nil {
		return ReportItem{}, fmt.Errorf("the posts of a report cannot be read from the database: %w", err)
	}
	item := ReportItem{
		ID: id, Host: row.Host, Blog: BlogRef{Name: name, PublicID: blogID}, Comment: row.Comment,
		Made: time.UnixMilli(row.MadeAt).UTC(), Open: row.State == ReportOpen.String(),
		Posts: make([]PostRef, 0, len(posts)),
	}
	for _, p := range posts {
		ref, err := postRefOf(p)
		if err != nil {
			return ReportItem{}, err
		}
		item.Posts = append(item.Posts, ref)
	}
	return item, nil
}

// postRefOf returns the PostRef of p, with its title only when an admin
// may read it, or an error when p holds what this Pisati does not write.
func postRefOf(p storedb.ReportPostsRow) (PostRef, error) {
	id, err := parsePublicID(p.PublicID)
	if err != nil {
		return PostRef{}, fmt.Errorf("a post of a report in the database cannot be read: %w", err)
	}
	readable, err := adminReads(p.Visibility, p.Standing, p.State)
	if err != nil {
		return PostRef{}, err
	}
	ref := PostRef{ID: id, Readable: readable}
	if ref.Readable {
		ref.Title = titleOr(p.Title, p.DisplayTitle)
	}
	return ref, nil
}

// adminReads applies access.AdminReads to a post in state, as the
// database spells each, of a blog of visibility vis and standing
// standing, or returns an error for a spelling this Pisati never writes.
func adminReads(vis, standing, state string) (bool, error) {
	// The read rule needs only which state it is, so its times are left
	// out.
	var st post.State
	switch state {
	case post.StateName(post.Draft{}):
		st = post.Draft{}
	case post.StateName(post.Scheduled{}):
		st = post.Scheduled{}
	case post.StateName(post.Published{}):
		st = post.Published{}
	default:
		return false, errors.New("a post in the database has a state that is none of them")
	}
	v, ok := blog.ParseVisibility(vis)
	if !ok {
		return false, errors.New("a blog in the database has a visibility that is none of them")
	}
	s, err := standingIn(standing)
	if err != nil {
		return false, err
	}
	return access.AdminReads(access.Blog{Visibility: v, Standing: s}, st), nil
}

// Close closes the report id, by, in one write transaction with one
// entry in the panel's history. For ByAdmin, the act is admin.ActReport
// on the account whose blog the report is about. A report closed already
// changes nothing, and records nothing. No report id is missing's answer.
func (r *Reports) Close(ctx context.Context, by Changer, id account.PublicID) error {
	return r.change(ctx, by, id, admin.KindReportClosed, func(q *storedb.Queries, row int64, who changeBy) (int64, error) {
		return q.CloseReport(ctx, storedb.CloseReportParams{
			At: sql.NullInt64{Int64: who.at.UnixMilli(), Valid: true},
			By: sql.NullInt64{Int64: int64(who.user), Valid: who.user > 0}, ID: row,
		})
	})
}

// Reopen opens the closed report id again, by, as Close closes it: a
// report open already changes nothing, and records nothing.
func (r *Reports) Reopen(ctx context.Context, by Changer, id account.PublicID) error {
	return r.change(ctx, by, id, admin.KindReportReopened, func(q *storedb.Queries, row int64, _ changeBy) (int64, error) {
		return q.ReopenReport(ctx, row)
	})
}

// change makes the change of kind to the report id, by: set, through q,
// on the report's row, by who begin let, which returns how many rows it
// changed.
func (r *Reports) change(ctx context.Context, by Changer, id account.PublicID, kind admin.Kind,
	set func(q *storedb.Queries, row int64, who changeBy) (int64, error),
) error {
	if err := r.Made(); err != nil {
		return err
	}
	return inTx(ctx, r.db, func(q *storedb.Queries, ops *opLog) error {
		now := r.clock()
		row, err := q.ReportByPublicID(ctx, id.String())
		if errors.Is(err, sql.ErrNoRows) {
			return missing(ctx, q, by, now)
		}
		if err != nil {
			return fmt.Errorf("a report cannot be read from the database: %w", err)
		}
		standing, err := q.UserStanding(ctx, row.Writer)
		if err != nil {
			return fmt.Errorf("the account of a reported blog cannot be read from the database: %w", err)
		}
		role, err := account.ParseRole(standing.Role)
		if err != nil {
			return fmt.Errorf("an account in the database cannot be read: %w", err)
		}
		who, err := begin(ctx, q, by, now, admin.ActReport,
			accountOn(by, account.Account{ID: auth.UserID(row.Writer), Role: role}))
		if err != nil {
			return err
		}
		n, err := set(q, row.ID, who)
		if err != nil {
			return fmt.Errorf("a report's state cannot be saved in the database: %w", err)
		}
		if n == 0 {
			return nil
		}
		return r.history.record(ctx, q, ops, who, Entry{
			Kind: kind, Target: EntryTarget{Kind: TargetReport, Name: row.Host, PublicID: row.PublicID},
		})
	})
}

// Sweep deletes every report closed admin.ClosedReportsKept or more
// before now, the earliest closed first, rowBatch in each write
// transaction, and returns how many it deleted. On an error it returns
// the error and how many it had deleted before it.
func (r *Reports) Sweep(ctx context.Context) (int, error) {
	if err := r.Made(); err != nil {
		return 0, err
	}
	before := r.clock().Add(-admin.ClosedReportsKept).UnixMilli()
	n, err := sweepInBatches(ctx, r.db, func(ctx context.Context, q *storedb.Queries, _ *opLog) (int64, error) {
		return q.SweepReports(ctx, storedb.SweepReportsParams{
			Before: sql.NullInt64{Int64: before + 1, Valid: true}, Batch: rowBatch,
		})
	})
	if err != nil {
		return n, fmt.Errorf("the closed reports past their time cannot be deleted from the database: %w", err)
	}
	return n, nil
}
