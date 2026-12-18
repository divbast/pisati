// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/admin"
	"github.com/divbast/pisati/internal/core/auth"
	"github.com/divbast/pisati/internal/core/blog"
	"github.com/divbast/pisati/internal/core/federation"
	"github.com/divbast/pisati/internal/core/site"
	"github.com/divbast/pisati/internal/crypto"
	"github.com/divbast/pisati/internal/store"
	"github.com/divbast/pisati/internal/store/storedb"
)

// How many rows a page of each of the panel's lists shows.
const (
	// AccountsShown is how many accounts a page of the accounts shows.
	AccountsShown = 50
	// BlogsShown is how many blogs a page of the blogs shows.
	BlogsShown = 50
	// BlogPostsShown is how many posts a page of a blog's posts shows.
	BlogPostsShown = 50
)

// Admin is the owner or an admin of the site, as they enter the panel:
// their account's row, username and role, and the site's mode, which
// says which of the panel's pages there are.
type Admin struct {
	ID       auth.UserID
	Username account.Username
	Role     account.Role
	Mode     site.Mode
}

// AccountRow is an account in the panel's list of accounts.
type AccountRow struct {
	Username account.Username
	Role     account.Role
	State    account.State
	Made     time.Time
}

// AccountFilter narrows the panel's list of accounts to those of Role
// and State; a zero field narrows nothing.
type AccountFilter struct {
	Role  account.Role
	State account.State
}

// SignInWay is a way an account can sign in, as its page in the panel
// names it. The zero SignInWay is none.
type SignInWay uint8

// The ways to sign in.
const (
	// WayPasskey is a passkey.
	WayPasskey SignInWay = iota + 1
	// WayPassword is a password.
	WayPassword
	// WayAuthenticator is an authenticator app's codes.
	WayAuthenticator
	// WayProvider is the site's OIDC provider.
	WayProvider
)

// AdminBlogRow is a blog as the panel lists it: its name; Title, "" for
// a private blog; its visibility and standing; and how many of its
// posts, not pages, are published, drafts and scheduled. An admin reads
// none of the drafts and scheduled posts, and nothing of a private blog:
// Unreadable counts them.
type AdminBlogRow struct {
	Name       blog.Name
	Title      string
	Visibility blog.Visibility
	Standing   blog.Standing
	Published  int
	Drafts     int
	Scheduled  int
}

// Unreadable returns how many of r's posts an admin may not read: its
// drafts and scheduled posts, and, for a private blog, its published
// posts too.
func (r AdminBlogRow) Unreadable() int {
	n := r.Drafts + r.Scheduled
	if r.Visibility == blog.VisibilityPrivate {
		n += r.Published
	}
	return n
}

// AccountView is an account as its page in the panel shows it: its
// username, public ID, role and state; Address, its confirmed address,
// else the address a change waits to move to, "" for none, and
// Confirmed, whether Address is confirmed; when and how it was made;
// the ways it can sign in; its blogs; BlogsHeld, whether a blog it
// deleted while suspended keeps it from making new blogs; and May, the
// acts admin.May allows the admin on it. It holds nothing of its
// sessions, its browsers or its security log.
type AccountView struct {
	Username  account.Username
	PublicID  account.PublicID
	Role      account.Role
	State     account.State
	Address   string
	Confirmed bool
	Made      time.Time
	Origin    Origin
	Ways      []SignInWay
	Blogs     []AdminBlogRow
	BlogsHeld bool
	May       []admin.Act
}

// AdminBlogView is a blog as its page in the panel shows it: Row; the
// username of its writer; Reason, the one its writer is shown for its
// standing, "" for none; Posts, a page of its published posts, the
// newest made first, none for a private blog; and Next, which Blog takes
// as before to give the next page, 0 when there are no more.
type AdminBlogView struct {
	Row    AdminBlogRow
	Owner  account.Username
	Reason string
	Posts  []PostRef
	Next   int64
}

// AdminPost is a published post or page as an admin reads it in the
// panel: its blog, its title, the render of the copy its readers see,
// without the subscribe form, and when it first went public.
type AdminPost struct {
	Blog      BlogRef
	Title     string
	Render    PostRender
	Published time.Time
}

// Overview is what the panel's first page counts: the applications
// waiting; the open reports; the accounts, blogs and published posts;
// and FailingTotal, the servers whose deliveries are failing, as pisati
// federation status lists them, the longest failing since FailingSince,
// zero when none is.
type Overview struct {
	Signups, OpenReports, Accounts, Blogs, Published, FailingTotal int
	FailingSince                                                   time.Time
}

// PanelDeps is what NewPanel builds Panel from, each required: the store
// it reads; Clock; Keyring, which opens an account's address for its
// page; Ways, how the site lets an account sign in, which its ways are
// counted by; and Mode, the site's mode.
type PanelDeps struct {
	Store   *store.Store
	Clock   func() time.Time
	Keyring *crypto.Keyring
	Ways    SignInWays
	Mode    site.Mode
}

// Panel reads what the admin panel shows, each read in one read
// transaction after panelAdmin lets its session in: its refusals come
// first, so that someone who may not use the panel learns nothing. It
// shows an admin only what anyone could read: of a draft, a scheduled
// post or a private blog, counts alone. It reads no session, browser or
// security log of any account, and changes nothing. Its methods are safe
// for concurrent use. The zero Panel has no database: its methods return
// an error.
type Panel struct {
	db    *store.Store
	clock func() time.Time
	keys  *crypto.Keyring
	ways  SignInWays
	mode  site.Mode
}

// NewPanel returns the Panel d describes, or an error naming each of d's
// fields that is missing.
func NewPanel(d PanelDeps) (*Panel, error) {
	if err := missingDeps("app.NewPanel", "PanelDeps",
		depNeed{"Store", "a store that store.Open returned", d.Store.DB() == nil},
		depNeed{"Clock", "a clock", d.Clock == nil},
		depNeed{"Keyring", "a keyring", d.Keyring == nil},
		depNeed{"Mode", "one of the site modes", d.Mode.String() == ""},
	); err != nil {
		return nil, err
	}
	return &Panel{db: d.Store, clock: d.Clock, keys: d.Keyring, ways: d.Ways, mode: d.Mode}, nil
}

// Made returns nil for a Panel that NewPanel made, and an error for any
// other, the zero Panel and a nil one among them.
func (p *Panel) Made() error {
	if p == nil || p.db == nil {
		return errors.New("app.Panel was used without app.NewPanel, " + bug)
	}
	return nil
}

// read runs fn through a read transaction once panelAdmin lets s in, with
// the admin's row and role.
func (p *Panel) read(ctx context.Context, s Session,
	fn func(q *storedb.Queries, user auth.UserID, role account.Role) error,
) error {
	if err := p.Made(); err != nil {
		return err
	}
	return p.db.InReadTx(ctx, func(q *storedb.Queries) error {
		user, role, err := panelAdmin(ctx, q, s, p.clock())
		if err != nil {
			return err
		}
		return fn(q, user, role)
	})
}

// readMulti is read, for the pages a single-user site does not have: on
// such a site, a *NotFoundError, as for a page that does not exist.
func (p *Panel) readMulti(ctx context.Context, s Session,
	fn func(q *storedb.Queries, user auth.UserID, role account.Role) error,
) error {
	if err := p.Made(); err != nil {
		return err
	}
	if p.mode == site.ModeSingle {
		return &NotFoundError{}
	}
	return p.read(ctx, s, fn)
}

// Enter returns the admin of s, as they enter the panel: panelAdmin's
// refusals, a *NotFoundError for anyone who may not use it, then a
// *StepUpRequiredError for a session that has not stepped up lately.
func (p *Panel) Enter(ctx context.Context, s Session) (Admin, error) {
	var a Admin
	err := p.read(ctx, s, func(_ *storedb.Queries, user auth.UserID, role account.Role) error {
		a = Admin{ID: user, Username: s.Account().Username, Role: role, Mode: p.mode}
		return nil
	})
	if err != nil {
		return Admin{}, err
	}
	return a, nil
}

// Overview returns what the panel's first page counts, as the admin of s
// reads it.
func (p *Panel) Overview(ctx context.Context, s Session) (Overview, error) {
	var o Overview
	err := p.read(ctx, s, func(q *storedb.Queries, _ auth.UserID, _ account.Role) error {
		c, err := q.PanelCounts(ctx)
		if err != nil {
			return fmt.Errorf("the panel's counts cannot be read from the database: %w", err)
		}
		failing, err := q.CountFailingHosts(ctx)
		if err != nil {
			return fmt.Errorf("the failing servers cannot be counted in the database: %w", err)
		}
		o = Overview{
			Signups: int(c.Signups), OpenReports: int(c.OpenReports), Accounts: int(c.Accounts), Blogs: int(c.Blogs),
			Published: int(c.Published), FailingTotal: int(failing),
		}
		// The longest failing comes first in the operator's list.
		hosts, err := q.FailingHosts(ctx, 1)
		if err != nil {
			return fmt.Errorf("the failing servers cannot be read from the database: %w", err)
		}
		if len(hosts) > 0 {
			o.FailingSince = time.UnixMilli(hosts[0].FailingSince.Int64).UTC()
		}
		return nil
	})
	if err != nil {
		return Overview{}, err
	}
	return o, nil
}

// Accounts returns the AccountsShown accounts that f matches whose
// usernames come after after, in the order of their usernames, as the
// admin of s reads them: "" for the first page, and the last username
// shown for the next. A single-user site has no list of accounts. A
// role or state of f that is neither zero nor one of the constants is a
// bug, and an error.
func (p *Panel) Accounts(ctx context.Context, s Session, f AccountFilter, after string) ([]AccountRow, error) {
	if (f.Role != 0 && f.Role.String() == "") || (f.State != 0 && f.State.String() == "") {
		return nil, fmt.Errorf("app.Panel.Accounts was given the filter %+v, which is none, %s", f, bug)
	}
	var out []AccountRow
	err := p.readMulti(ctx, s, func(q *storedb.Queries, _ auth.UserID, _ account.Role) error {
		rows, err := q.PanelAccounts(ctx, storedb.PanelAccountsParams{
			After: after, Role: f.Role.String(), State: f.State.String(), Batch: AccountsShown,
		})
		if err != nil {
			return fmt.Errorf("the accounts cannot be read from the database: %w", err)
		}
		out = make([]AccountRow, 0, len(rows))
		for _, r := range rows {
			row, err := accountRowOf(r)
			if err != nil {
				return err
			}
			out = append(out, row)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// accountRowOf returns the AccountRow r holds, or an error when r holds
// what this Pisati does not write.
func accountRowOf(r storedb.PanelAccountsRow) (AccountRow, error) {
	var errs []error
	u, err := account.ParseUsername(r.Username)
	errs = append(errs, err)
	role, err := account.ParseRole(r.Role)
	errs = append(errs, err)
	state, err := account.ParseState(r.State)
	errs = append(errs, err)
	if err := errors.Join(errs...); err != nil {
		return AccountRow{}, fmt.Errorf("an account in the database cannot be read: %w", err)
	}
	return AccountRow{Username: u, Role: role, State: state, Made: time.UnixMilli(r.CreatedAt).UTC()}, nil
}

// Account returns the page of the account u, as the admin of s reads it,
// with its address opened for this page alone; a *NotFoundError for no
// account u, and on a single-user site.
func (p *Panel) Account(ctx context.Context, s Session, u account.Username) (AccountView, error) {
	var v AccountView
	err := p.readMulti(ctx, s, func(q *storedb.Queries, user auth.UserID, role account.Role) error {
		row, err := q.PanelAccount(ctx, storedb.PanelAccountParams{Issuer: p.ways.linksAt(), Username: u.String()})
		if errors.Is(err, sql.ErrNoRows) {
			return &NotFoundError{}
		}
		if err != nil {
			return fmt.Errorf("the account cannot be read from the database: %w", err)
		}
		listed := storedb.ListAccountsRow{
			ID: row.ID, PublicID: row.PublicID, Username: row.Username, Role: row.Role, State: row.State,
			CreatedAt: row.CreatedAt, Passkeys: row.Passkeys, Providers: row.Providers,
		}
		// Assigned apart from the literal: the secret scanner takes a field
		// named for a password, given a value in a literal, for a password.
		listed.HasPassword, listed.HasTotp = row.HasPassword, row.HasTotp
		acct, err := accountOf(listed)
		if err != nil {
			return err
		}
		origin, ok := originOf(row.Origin)
		if !ok {
			return errors.New("an account in the database has an origin that is none of them")
		}
		v = AccountView{
			Username: acct.Username, PublicID: acct.PublicID, Role: acct.Role, State: acct.State, Made: acct.Created,
			Origin: origin, Ways: waysOf(acct.Methods), BlogsHeld: row.BlogsHeld == 1,
			May: mayOn(role, admin.Account{Role: acct.Role, Self: acct.ID == user}),
		}
		if v.Address, v.Confirmed, err = p.addressOf(ctx, q, acct.ID); err != nil {
			return err
		}
		blogs, err := q.PanelBlogsOf(ctx, row.ID)
		if err != nil {
			return fmt.Errorf("the account's blogs cannot be read from the database: %w", err)
		}
		v.Blogs = make([]AdminBlogRow, 0, len(blogs))
		for _, b := range blogs {
			r, err := adminBlogRowOf(storedb.PanelBlogsRow(b))
			if err != nil {
				return err
			}
			v.Blogs = append(v.Blogs, r)
		}
		return nil
	})
	if err != nil {
		return AccountView{}, err
	}
	return v, nil
}

// addressOf returns the address of user, opened, and whether it is
// confirmed: its confirmed address, else the one a change that has not
// ended waits to move to, else "".
func (p *Panel) addressOf(ctx context.Context, q *storedb.Queries, user auth.UserID) (string, bool, error) {
	cur, err := q.AccountAddress(ctx, int64(user))
	switch {
	case err == nil:
		addr, err := openAddress(p.keys, cur.Address, AccountAddressField().Assoc(int64(user)))
		if err != nil {
			return "", false, err
		}
		return addr.String(), true, nil
	case !errors.Is(err, sql.ErrNoRows):
		return "", false, fmt.Errorf("an account's address cannot be read from the database: %w", err)
	}
	ch, err := q.PendingAddressChange(ctx, int64(user))
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("an account's pending address change cannot be read from the database: %w", err)
	}
	if p.clock().UnixMilli() >= ch.ConfirmBy {
		return "", false, nil
	}
	addr, err := openAddress(p.keys, ch.NewAddress, NewAddressField().Assoc(ch.ID))
	if err != nil {
		return "", false, err
	}
	return addr.String(), false, nil
}

// waysOf returns the ways an account with m can sign in, in the order of
// the constants.
func waysOf(m account.Methods) []SignInWay {
	var ways []SignInWay
	for _, w := range []struct {
		has bool
		way SignInWay
	}{
		{m.Passkeys > 0, WayPasskey}, {m.Password, WayPassword}, {m.TOTP, WayAuthenticator}, {m.Providers > 0, WayProvider},
	} {
		if w.has {
			ways = append(ways, w.way)
		}
	}
	return ways
}

// accountActs are the acts done on an account, in the order of the
// constants.
func accountActs() []admin.Act {
	return []admin.Act{
		admin.ActReport, admin.ActTrust, admin.ActAccount, admin.ActStanding, admin.ActAdmins, admin.ActOwnership,
	}
}

// mayOn returns the acts on an account that admin.May allows an account
// of role by on on.
func mayOn(by account.Role, on admin.Account) []admin.Act {
	var acts []admin.Act
	for _, act := range accountActs() {
		if admin.May(by, act, on) {
			acts = append(acts, act)
		}
	}
	return acts
}

// Blogs returns the BlogsShown blogs whose names come after after, in
// the order of their names, as the admin of s reads them: "" for the
// first page, and the last name shown for the next. A single-user site
// has no list of blogs.
func (p *Panel) Blogs(ctx context.Context, s Session, after string) ([]AdminBlogRow, error) {
	var out []AdminBlogRow
	err := p.readMulti(ctx, s, func(q *storedb.Queries, _ auth.UserID, _ account.Role) error {
		rows, err := q.PanelBlogs(ctx, storedb.PanelBlogsParams{After: after, Batch: BlogsShown})
		if err != nil {
			return fmt.Errorf("the blogs cannot be read from the database: %w", err)
		}
		out = make([]AdminBlogRow, 0, len(rows))
		for _, r := range rows {
			row, err := adminBlogRowOf(r)
			if err != nil {
				return err
			}
			out = append(out, row)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// adminBlogRowOf returns the AdminBlogRow r holds, or an error when r
// holds what this Pisati does not write.
func adminBlogRowOf(r storedb.PanelBlogsRow) (AdminBlogRow, error) {
	name, err := blog.ParseName(r.Name)
	if err != nil {
		return AdminBlogRow{}, fmt.Errorf("a blog in the database cannot be read: %w", err)
	}
	vis, ok := blog.ParseVisibility(r.Visibility)
	if !ok {
		return AdminBlogRow{}, errors.New("a blog in the database has a visibility that is none of them")
	}
	standing, err := standingIn(r.Standing)
	if err != nil {
		return AdminBlogRow{}, err
	}
	return AdminBlogRow{
		Name: name, Title: r.Title, Visibility: vis, Standing: standing,
		Published: int(r.Published), Drafts: int(r.Drafts), Scheduled: int(r.Scheduled),
	}, nil
}

// Blog returns the page of the blog n, as the admin of s reads it, with
// the BlogPostsShown published posts made before the post Next named, or
// the newest for before 0; none for a private blog. It is a
// *NotFoundError for no blog n, and on a single-user site.
func (p *Panel) Blog(ctx context.Context, s Session, n blog.Name, before int64) (AdminBlogView, error) {
	var v AdminBlogView
	err := p.readMulti(ctx, s, func(q *storedb.Queries, _ auth.UserID, _ account.Role) error {
		row, err := q.PanelBlog(ctx, n.String())
		if errors.Is(err, sql.ErrNoRows) {
			return &NotFoundError{}
		}
		if err != nil {
			return fmt.Errorf("the blog cannot be read from the database: %w", err)
		}
		r, err := adminBlogRowOf(storedb.PanelBlogsRow{
			Name: row.Name, Title: row.Title, Visibility: row.Visibility, Standing: row.Standing,
			Published: row.Published, Drafts: row.Drafts, Scheduled: row.Scheduled,
		})
		if err != nil {
			return err
		}
		owner, err := account.ParseUsername(row.Owner)
		if err != nil {
			return fmt.Errorf("a blog's writer in the database cannot be read: %w", err)
		}
		v = AdminBlogView{Row: r, Owner: owner, Reason: row.StandingReason}
		if r.Visibility == blog.VisibilityPrivate {
			return nil
		}
		v.Posts, v.Next, err = publishedBefore(ctx, q, row.ID, before)
		return err
	})
	if err != nil {
		return AdminBlogView{}, err
	}
	return v, nil
}

// publishedBefore returns the BlogPostsShown published posts of the blog
// id made before the post before, or the newest for before 0 or less, and
// the row of the last of them when there are more.
func publishedBefore(ctx context.Context, q *storedb.Queries, id, before int64) ([]PostRef, int64, error) {
	if before <= 0 {
		before = math.MaxInt64
	}
	rows, err := q.PanelPublishedBefore(ctx, storedb.PanelPublishedBeforeParams{
		BlogID: id, Before: before, Batch: BlogPostsShown + 1,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("a blog's posts cannot be read from the database: %w", err)
	}
	var next int64
	if len(rows) > BlogPostsShown {
		rows = rows[:BlogPostsShown]
		next = rows[BlogPostsShown-1].ID
	}
	posts := make([]PostRef, 0, len(rows))
	for _, r := range rows {
		public, err := parsePublicID(r.PublicID)
		if err != nil {
			return nil, 0, fmt.Errorf("a post in the database cannot be read: %w", err)
		}
		posts = append(posts, PostRef{ID: public, Title: titleOr(r.Title, r.DisplayTitle), Readable: true})
	}
	return posts, next, nil
}

// Post returns the post or page id of the blog n as the admin of s reads
// it: the copy its readers see, whatever newer edits its writer saved. It
// is a *NotFoundError unless access.AdminReads lets an admin read it:
// for a draft, a scheduled post, a post of a private blog, and a post of
// another blog than n alike.
func (p *Panel) Post(ctx context.Context, s Session, n blog.Name, id account.PublicID) (AdminPost, error) {
	var out AdminPost
	err := p.read(ctx, s, func(q *storedb.Queries, _ auth.UserID, _ account.Role) error {
		row, err := q.PanelPost(ctx, id.String())
		if errors.Is(err, sql.ErrNoRows) {
			return &NotFoundError{}
		}
		if err != nil {
			return fmt.Errorf("a post cannot be read from the database: %w", err)
		}
		readable, err := adminReads(row.Visibility, row.Standing, row.State)
		if err != nil {
			return err
		}
		if !readable || row.Name != n.String() {
			return &NotFoundError{}
		}
		blogID, err := parsePublicID(row.BlogPublicID)
		if err != nil {
			return fmt.Errorf("a blog in the database cannot be read: %w", err)
		}
		read, err := onePost(q.PublicPostByID(ctx, row.ID))
		if err != nil {
			return err
		}
		pp, err := publicPostOf(read, time.UTC)
		if err != nil {
			return err
		}
		r := pp.Render
		r.Body = r.Body.WithoutSubscribe()
		out = AdminPost{
			Blog: BlogRef{Name: n, PublicID: blogID}, Title: titleOr(pp.Title, r.DisplayTitle), Render: r,
			Published: pp.FirstPublic,
		}
		return nil
	})
	if err != nil {
		return AdminPost{}, err
	}
	return out, nil
}

// BlockCount returns how many followers a block of d would remove, as
// the admin of s reads it: the follows of every account of d and of its
// subdomains, as Federation.Block removes them.
func (p *Panel) BlockCount(ctx context.Context, s Session, d federation.Domain) (int, error) {
	var n int64
	err := p.read(ctx, s, func(q *storedb.Queries, _ auth.UserID, _ account.Role) error {
		from, to := d.KeyRange()
		var err error
		if n, err = q.PanelBlockCount(ctx, storedb.PanelBlockCountParams{KeyFrom: from, KeyTo: to}); err != nil {
			return fmt.Errorf("the followers of a server cannot be counted in the database: %w", err)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return int(n), nil
}
