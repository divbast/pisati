// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/pisati-platform/pisati/internal/core/admin"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/render"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// Blogs returns the site's settings for blogs, as the database holds them
// now: how many an account may have, and the visibility a new one starts
// with. A value the database holds that this Pisati does not write is an
// error.
func (s *Settings) Blogs(ctx context.Context) (blog.SiteSettings, error) {
	if err := s.Made(); err != nil {
		return blog.SiteSettings{}, err
	}
	return blogSettingsIn(ctx, s.store.Queries())
}

// blogSettingsIn reads the site's settings for blogs through q.
func blogSettingsIn(ctx context.Context, q *storedb.Queries) (blog.SiteSettings, error) {
	row, err := q.SiteSettings(ctx)
	if err != nil {
		return blog.SiteSettings{}, fmt.Errorf("the site's settings cannot be read from the database: %w", err)
	}
	per, err := blog.ParsePerAccount(strconv.FormatInt(row.BlogsPerAccount, 10))
	if err != nil {
		return blog.SiteSettings{}, fmt.Errorf("the site's settings in the database cannot be read: %w", err)
	}
	v, ok := blog.ParseDefaultVisibility(row.DefaultVisibility)
	if !ok {
		return blog.SiteSettings{}, errors.New("the site's settings in the database cannot be read: the default " +
			"visibility is not one this Pisati writes")
	}
	return blog.SiteSettings{PerAccount: per, DefaultVisibility: v}, nil
}

// ChangeBlogs reads the site's settings for blogs, has change change
// them, and saves them, all in one write transaction, as Change does for
// the other settings, and returns the settings saved. An error change
// returns is returned as it is, and changes nothing; so does a default
// visibility change leaves that blog.ParseDefaultVisibility refuses,
// password among them, which is a bug.
func (s *Settings) ChangeBlogs(ctx context.Context, change func(*blog.SiteSettings) error) (blog.SiteSettings, error) {
	if err := s.Made(); err != nil {
		return blog.SiteSettings{}, err
	}
	var saved blog.SiteSettings
	err := inTx(ctx, s.store, func(q *storedb.Queries, _ *opLog) (err error) {
		saved, err = s.changeBlogsIn(ctx, q, change)
		return err
	})
	if err != nil {
		return blog.SiteSettings{}, err
	}
	return saved, nil
}

// changeBlogsIn is ChangeBlogs, through q, in the write transaction of its
// caller.
func (s *Settings) changeBlogsIn(ctx context.Context, q *storedb.Queries, change func(*blog.SiteSettings) error) (
	blog.SiteSettings, error,
) {
	set, err := blogSettingsIn(ctx, q)
	if err != nil {
		return blog.SiteSettings{}, err
	}
	if err := change(&set); err != nil {
		return blog.SiteSettings{}, err
	}
	v := set.DefaultVisibility.String()
	if _, ok := blog.ParseDefaultVisibility(v); !ok {
		return blog.SiteSettings{}, fmt.Errorf("app.Settings was given a default visibility that no new blog may start with, %s", bug)
	}
	n, err := q.SetBlogSiteSettings(ctx, storedb.SetBlogSiteSettingsParams{
		BlogsPerAccount: int64(set.PerAccount.Count()), DefaultVisibility: v,
	})
	if err != nil {
		return blog.SiteSettings{}, fmt.Errorf("the site's settings cannot be saved in the database: %w", err)
	}
	if n != 1 {
		return blog.SiteSettings{}, errors.New("the site's settings cannot be saved, as the database has no row for them: " +
			"the database's schema is damaged; restore a backup with pisati restore")
	}
	return set, nil
}

// EmbedHosts returns the hosts a safe-set post may embed frames and media
// from, as the database holds them now.
func (s *Settings) EmbedHosts(ctx context.Context) (render.EmbedHosts, error) {
	if err := s.Made(); err != nil {
		return render.EmbedHosts{}, err
	}
	return loadEmbeds(ctx, s.store.Queries())
}

// The messages of the operator's records of a change to the embed hosts,
// with the host.
const (
	hostAdded   = "a host was added to embed-hosts"
	hostRemoved = "a host was removed from embed-hosts"
)

// AddEmbedHost adds h to the embed hosts, by by, as admin.ActSettings on
// the site, draws the site's pages again in the same transaction (see
// NewSitePages), and queues through j, in the
// same transaction, the job that draws again every render the list is an
// input of (RerenderEmbeds). It returns the list saved, and whether it
// changed: a host the list holds already changes nothing, and queues
// nothing. Once the transaction commits, a change is logged to the
// operator's log as a warning, with the host, as it lets the posts of
// users embed from one more site. A list that holds render.MaxEmbedHosts hosts already is a
// *ConflictError wrapping render.ErrTooManyEmbedHosts, and changes nothing;
// so do ByAdmin's refusals.
func (s *Settings) AddEmbedHost(ctx context.Context, by Changer, j Jobs, h render.EmbedHost) (render.EmbedHosts, bool,
	error,
) {
	return s.changeEmbeds(ctx, by, j, h, admin.KindEmbedHostAdded, func(q *storedb.Queries) (int64, error) {
		return q.AddEmbedHost(ctx, h.String())
	})
}

// RemoveEmbedHost removes h from the embed hosts, by by, and queues the
// job as AddEmbedHost does. It returns the list saved, and whether it
// changed: a host the list does not hold changes nothing, and queues
// nothing. A change is logged at info level, with the host.
func (s *Settings) RemoveEmbedHost(ctx context.Context, by Changer, j Jobs, h render.EmbedHost) (render.EmbedHosts,
	bool, error,
) {
	return s.changeEmbeds(ctx, by, j, h, admin.KindEmbedHostRemoved, func(q *storedb.Queries) (int64, error) {
		return q.RemoveEmbedHost(ctx, h.String())
	})
}

// changeEmbeds runs change, which adds or removes h and says how many
// rows it changed, in one write transaction, and queues the job and
// records kind in the panel's history when it changed one: see
// AddEmbedHost.
func (s *Settings) changeEmbeds(ctx context.Context, by Changer, j Jobs, h render.EmbedHost, kind admin.Kind,
	change func(*storedb.Queries) (int64, error),
) (render.EmbedHosts, bool, error) {
	if err := s.Made(); err != nil {
		return render.EmbedHosts{}, false, err
	}
	if h == (render.EmbedHost{}) {
		return render.EmbedHosts{}, false, fmt.Errorf("app.Settings was given no embed host, %s", bug)
	}
	var saved render.EmbedHosts
	changed := false
	err := inSQLTx(ctx, s.store, func(tx *sql.Tx, q *storedb.Queries, ops *opLog) error {
		who, err := begin(ctx, q, by, s.clock(), admin.ActSettings, admin.Site{})
		if err != nil {
			return err
		}
		n, err := change(q)
		if err != nil {
			return fmt.Errorf("the embed hosts cannot be changed in the database: %w", err)
		}
		list, err := q.EmbedHosts(ctx)
		if err != nil {
			return fmt.Errorf("the embed hosts cannot be read from the database: %w", err)
		}
		if len(list) > render.MaxEmbedHosts {
			return fmt.Errorf("%w: %w", &ConflictError{}, render.ErrTooManyEmbedHosts)
		}
		if saved, err = loadEmbeds(ctx, q); err != nil {
			return err
		}
		if n == 0 {
			return nil
		}
		changed = true
		if err := s.history.record(ctx, q, ops, who, Entry{
			Kind: kind, Target: EntryTarget{Kind: TargetServer, Name: h.String()},
		}); err != nil {
			return err
		}
		ops.add(func(ctx context.Context) {
			if kind == admin.KindEmbedHostAdded {
				s.logger.WarnContext(ctx, hostAdded, "host", h.String())
				return
			}
			s.logger.InfoContext(ctx, hostRemoved, "host", h.String())
		})
		// The pages are drawn again here, not by the job, so that none
		// shows a host that has left the list once the change is made.
		if s.pages != nil {
			if err := s.pages.redrawIn(ctx, q, saved); err != nil {
				return err
			}
		}
		return queueRerender(ctx, tx, j, RerenderArgs{Scope: RerenderEmbeds})
	})
	if err != nil {
		return render.EmbedHosts{}, false, err
	}
	return saved, changed, nil
}

// Site returns the site's own settings, as the database holds them now:
// its name and description, and its reader, Chorus and members-only
// switches. A value the database holds that this Pisati does not write is
// an error.
func (s *Settings) Site(ctx context.Context) (site.Settings, error) {
	if err := s.Made(); err != nil {
		return site.Settings{}, err
	}
	return siteSettingsIn(ctx, s.store.Queries())
}

// SiteChanged returns the site's own settings, as Site does, and when
// they last changed, in UTC: the zero time while they never have.
func (s *Settings) SiteChanged(ctx context.Context) (site.Settings, time.Time, error) {
	if err := s.Made(); err != nil {
		return site.Settings{}, time.Time{}, err
	}
	return siteReadingIn(ctx, s.store.Queries())
}

// siteSettingsIn reads the site's own settings through q.
func siteSettingsIn(ctx context.Context, q *storedb.Queries) (site.Settings, error) {
	set, _, err := siteReadingIn(ctx, q)
	return set, err
}

// siteReadingIn reads the site's own settings through q, and when any of
// them last changed.
func siteReadingIn(ctx context.Context, q *storedb.Queries) (site.Settings, time.Time, error) {
	row, err := q.SiteReading(ctx)
	if err != nil {
		return site.Settings{}, time.Time{}, fmt.Errorf("the site's settings cannot be read from the database: %w", err)
	}
	var errs []error
	name, err := site.ParseName(row.SiteName)
	if err != nil {
		errs = append(errs, err)
	}
	desc, err := site.ParseDescription(row.SiteDescription)
	if err != nil {
		errs = append(errs, err)
	}
	switchOf := func(what string, v int64) site.Switch {
		switch v {
		case 0:
			return site.Off
		case 1:
			return site.On
		}
		errs = append(errs, fmt.Errorf("the %s switch is not one", what))
		return site.Off
	}
	subs, err := q.SiteSubscriptions(ctx)
	if err != nil {
		return site.Settings{}, time.Time{}, fmt.Errorf("the site's switch for subscriptions cannot be read from the database: %w", err)
	}
	api, err := q.SiteAPI(ctx)
	if err != nil {
		return site.Settings{}, time.Time{}, fmt.Errorf("the site's switch for the API cannot be read from the database: %w", err)
	}
	apps, err := q.SiteApps(ctx)
	if err != nil {
		return site.Settings{}, time.Time{}, fmt.Errorf("the site's switch for writing apps cannot be read from the database: %w", err)
	}
	set := site.Settings{
		Name: name, Description: desc, Reader: switchOf("reader", row.Reader), Chorus: switchOf("chorus", row.Chorus),
		MembersOnly: switchOf("members-only", row.MembersOnly), Subscriptions: switchOf("subscriptions", subs),
		API: switchOf("api", api), Apps: switchOf("apps", apps),
	}
	if err := errors.Join(errs...); err != nil {
		return site.Settings{}, time.Time{}, fmt.Errorf("the site's settings in the database cannot be read: %w", err)
	}
	return set, time.UnixMilli(row.ChangedAt).UTC(), nil
}

// switchColumn returns sw as the database holds it, 0 or 1, or false for
// a Switch that is not one of the constants.
func switchColumn(sw site.Switch) (int64, bool) {
	switch sw {
	case site.Off:
		return 0, true
	case site.On:
		return 1, true
	}
	return 0, false
}

// ChangeSite reads the site's own settings, has change change them, and
// saves them, with the time it saves them at, all in one write
// transaction, as Change does for the others, and returns the settings
// saved. The settings change leaves must keep each rule of the mode m,
// and of multi mode, that site.Settings.CheckWith says they keep before
// it, with the site's federation switch as it is saved, so that
// members-only reading stays off while federation is on: the rules they
// break that they did not break before are CheckWith's errors
// for them, returned as they are, joined when there are two, and change
// nothing. So a site that starts in single mode with the reader or Chorus
// on, as a multi site left them, may turn Chorus off, then the reader,
// and change its other settings, but turns neither on. An error change
// returns is returned as it is, and changes nothing; so does a name the
// change leaves empty, or a switch that is not one of the constants,
// which is a bug.
func (s *Settings) ChangeSite(ctx context.Context, m site.Mode, change func(*site.Settings) error) (site.Settings,
	error,
) {
	if err := s.Made(); err != nil {
		return site.Settings{}, err
	}
	var saved site.Settings
	err := inTx(ctx, s.store, func(q *storedb.Queries, _ *opLog) (err error) {
		saved, err = s.changeSiteIn(ctx, q, m, change)
		return err
	})
	if err != nil {
		return site.Settings{}, err
	}
	return saved, nil
}

// changeSiteIn is ChangeSite, through q, in the write transaction of its
// caller.
func (s *Settings) changeSiteIn(ctx context.Context, q *storedb.Queries, m site.Mode, change func(*site.Settings) error) (
	site.Settings, error,
) {
	set, err := siteSettingsIn(ctx, q)
	if err != nil {
		return site.Settings{}, err
	}
	fed, err := federationIn(ctx, q)
	if err != nil {
		return site.Settings{}, err
	}
	broken := checkIn(set, m, fed.Federation)
	before, apiBefore, appsBefore := set.Subscriptions, set.API, set.Apps
	if err := change(&set); err != nil {
		return site.Settings{}, err
	}
	if err := newlyBroken(broken, checkIn(set, m, fed.Federation)); err != nil {
		return site.Settings{}, err
	}
	cols, err := siteSwitchColumnsOf(set)
	if err != nil {
		return site.Settings{}, err
	}
	n, err := q.SetSiteReading(ctx, storedb.SetSiteReadingParams{
		SiteName: set.Name.String(), SiteDescription: set.Description.String(), Reader: cols.reader,
		Chorus: cols.chorus, MembersOnly: cols.members, ChangedAt: s.clock().UnixMilli(),
	})
	if err != nil {
		return site.Settings{}, fmt.Errorf("the site's settings cannot be saved in the database: %w", err)
	}
	if n != 1 {
		return site.Settings{}, errors.New("the site's settings cannot be saved, as the database has no row for them: " +
			"the database's schema is damaged; restore a backup with pisati restore")
	}
	if set.Subscriptions != before {
		if err := q.SetSiteSubscriptions(ctx, storedb.SetSiteSubscriptionsParams{
			Subscriptions: cols.subs, ChangedAt: s.clock().UnixMilli(),
		}); err != nil {
			return site.Settings{}, fmt.Errorf("the site's switch for subscriptions cannot be saved in the database: %w", err)
		}
	}
	if set.Apps != appsBefore {
		if err := q.SetSiteApps(ctx, storedb.SetSiteAppsParams{Apps: cols.apps, ChangedAt: s.clock().UnixMilli()}); err != nil {
			return site.Settings{}, fmt.Errorf("the site's switch for writing apps cannot be saved in the database: %w", err)
		}
	}
	if set.API != apiBefore {
		if err := q.SetSiteAPI(ctx, cols.api); err != nil {
			return site.Settings{}, fmt.Errorf("the site's switch for the API cannot be saved in the database: %w", err)
		}
	}
	return set, nil
}

// siteSwitchColumns are the site's switches as the database holds them.
type siteSwitchColumns struct {
	reader, chorus, members, subs, api, apps int64
}

// siteSwitchColumnsOf returns the switches of set as the database holds
// them, and an error, a bug, for a switch that is none of its values or
// an empty name.
func siteSwitchColumnsOf(set site.Settings) (siteSwitchColumns, error) {
	reader, okR := switchColumn(set.Reader)
	chorus, okC := switchColumn(set.Chorus)
	members, okM := switchColumn(set.MembersOnly)
	subs, okS := switchColumn(set.Subscriptions)
	api, okA := switchColumn(set.API)
	apps, okApps := switchColumn(set.Apps)
	if !okApps || !okR || !okC || !okM || !okS || !okA || set.Name == (site.Name{}) {
		return siteSwitchColumns{}, fmt.Errorf("app.Settings was given a site setting that is none of its values, %s", bug)
	}
	return siteSwitchColumns{reader: reader, chorus: chorus, members: members, subs: subs, api: api, apps: apps}, nil
}

// checkIn returns the rules set breaks in mode m, and those it breaks in
// multi mode, each once: Chorus needs the reader in every mode, so a
// single site that a multi site left with both on still keeps the reader
// on while Chorus is. Members-only reading breaks a rule while federation
// is on.
func checkIn(set site.Settings, m site.Mode, federating site.Switch) error {
	return errors.Join(set.CheckWith(m, federating), set.CheckWith(site.ModeMulti, federating))
}

// siteRules are the errors site.Settings.Check returns, one for each
// rule.
func siteRules() []error {
	return []error{
		site.ErrChorusNeedsReader, site.ErrSingleHasNoReader, site.ErrSingleHasNoChorus, site.ErrMembersOnlyFederates,
	}
}

// newlyBroken returns the rules after, Check's error for the settings
// changed, holds that before, the error for the settings as they were,
// does not: the one as it is, several joined, or nil for none.
func newlyBroken(before, after error) error {
	var broken []error
	for _, rule := range siteRules() {
		if errors.Is(after, rule) && !errors.Is(before, rule) {
			broken = append(broken, rule)
		}
	}
	if len(broken) == 1 {
		return broken[0]
	}
	return errors.Join(broken...)
}

// SingleHoldsManyError is CheckStart's refusal: a site in single mode whose
// database holds Accounts accounts and Blogs blogs, more than one of
// either. It wraps site.ErrSingleHoldsMany.
type SingleHoldsManyError struct {
	Accounts, Blogs int
}

func (e *SingleHoldsManyError) Error() string {
	return fmt.Sprintf("%v: the database holds %d accounts and %d blogs", site.ErrSingleHoldsMany, e.Accounts, e.Blogs)
}

func (e *SingleHoldsManyError) Unwrap() error { return site.ErrSingleHoldsMany }

// CheckStart counts the accounts and the blogs in s, of every state, and
// returns a *SingleHoldsManyError with the counts when site.StartCheck refuses
// them for the mode m; else nil. pisati serve calls it once, before it
// listens.
func CheckStart(ctx context.Context, s *store.Store, m site.Mode) error {
	if s.DB() == nil {
		return errors.New("app.CheckStart was given a store that store.Open did not return, " + bug)
	}
	n, err := s.Queries().CountAccountsAndBlogs(ctx)
	if err != nil {
		return fmt.Errorf("the accounts and blogs cannot be counted in the database: %w", err)
	}
	if site.StartCheck(m, int(n.Accounts), int(n.Blogs)) != nil {
		return &SingleHoldsManyError{Accounts: int(n.Accounts), Blogs: int(n.Blogs)}
	}
	return nil
}
