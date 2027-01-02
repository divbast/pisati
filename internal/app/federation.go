// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"crypto/rsa"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/admin"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/federation"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/crypto"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// The two lists of federation_domains, as the database spells them.
const (
	listBlock = "block"
	listAllow = "allow"
)

// removeBatch is how many follows, likes and boosts one statement of a
// block removes, inside the block's one transaction, so that no statement
// is larger than a batch of stage 3's size.
const removeBatch = 500

// StatusHosts is the most failing servers Status names.
const StatusHosts = 100

// ErrListFull is a domain refused because the block and allow lists hold
// federation.MaxListed domains together already.
var ErrListFull = errors.New("the block and allow lists are full")

// ErrNotOnFediverse is a key asked for a blog that is not on the
// fediverse: none by that name, or one that federation's rule does not
// let federate now.
var ErrNotOnFediverse = errors.New("the blog is not on the fediverse")

// FederationDeps is what NewFederation builds Federation from, each
// required: the store its transactions run in; the Keyring that seals
// the actors' private keys; Clock and Rand, which must be safe for
// concurrent use, as crypto/rand's Reader is; Log, the operator's log;
// and Base, the site's address, which every address of an actor is made
// from.
type FederationDeps struct {
	Store   *store.Store
	Keyring *crypto.Keyring
	Clock   func() time.Time
	Rand    io.Reader
	Log     *slog.Logger
	Base    config.BaseURL
	// NewKey makes the private key of a new actor key. Nil makes one of
	// federationKeyBits bits with Rand; a test gives a faster one, or one
	// that watches when it is asked.
	NewKey func() (*rsa.PrivateKey, error)
}

// Federation holds the site's federation switches and its block and allow
// lists, and makes and keeps the keys its actors sign with. It reads the
// database every time and keeps nothing, so that a change the CLI makes
// beside a running pisati serve applies at once. Its methods are safe for
// concurrent use. The zero Federation has no database: its methods return
// an error.
type Federation struct {
	store *store.Store
	keys  *crypto.Keyring
	clock func() time.Time
	rnd   io.Reader
	log   *slog.Logger
	// history is the panel's history, which records each change to a list.
	history *AdminHistory
	origin  string
	host    string
	// addrs are the addresses of the site's actors; addrsErr says why
	// there are none: a site that is not at an https name cannot turn
	// federation on, so it never needs one.
	addrs    federation.Addresses
	addrsErr error
	newKey   func() (*rsa.PrivateKey, error)
}

// NewFederation returns the Federation that deps describe, or an error
// naming each dependency that is missing.
func NewFederation(deps FederationDeps) (*Federation, error) {
	var errs []error
	if deps.Store.DB() == nil {
		errs = append(errs, errors.New("app.NewFederation was given a store that store.Open did not return, "+bug))
	}
	if deps.Keyring == nil {
		errs = append(errs, errors.New("app.NewFederation was given no keyring, "+bug))
	}
	if deps.Clock == nil {
		errs = append(errs, errors.New("app.NewFederation was given no clock, "+bug))
	}
	if deps.Rand == nil {
		errs = append(errs, errors.New("app.NewFederation was given no random source, "+bug))
	}
	if deps.Log == nil {
		errs = append(errs, errors.New("app.NewFederation was given no logger, "+bug))
	}
	if deps.Base.String() == "" {
		errs = append(errs, errors.New("app.NewFederation was given no base URL, "+bug))
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	origin := deps.Base.String()
	addrs, addrsErr := federation.NewAddresses(origin)
	newKey := deps.NewKey
	if newKey == nil {
		newKey = func() (*rsa.PrivateKey, error) { return rsa.GenerateKey(deps.Rand, federationKeyBits) }
	}
	return &Federation{
		newKey: newKey, store: deps.Store, keys: deps.Keyring, clock: deps.Clock, rnd: deps.Rand, log: deps.Log, origin: origin,
		history: newAdminHistory(deps.Store, deps.Clock, deps.Log),
		host:    deps.Base.Hostname(), addrs: addrs, addrsErr: addrsErr,
	}, nil
}

// Made returns nil for a Federation that NewFederation made, and an error
// for any other, the zero Federation and a nil one among them.
func (f *Federation) Made() error {
	if f == nil || f.store == nil {
		return errors.New("app.Federation was used without app.NewFederation, " + bug)
	}
	return nil
}

// Handle returns the handle the blog named n has on the fediverse, as
// people write one: @name@host, the host being the site's.
func (f *Federation) Handle(n blog.Name) string { return "@" + n.String() + "@" + f.host }

// Settings returns the site's federation settings, as the database holds
// them now. A value the database holds that this Pisati does not write is
// an error.
func (f *Federation) Settings(ctx context.Context) (federation.Settings, error) {
	if err := f.Made(); err != nil {
		return federation.Settings{}, err
	}
	return federationIn(ctx, f.store.Queries())
}

// federationIn reads the site's federation settings through q.
func federationIn(ctx context.Context, q *storedb.Queries) (federation.Settings, error) {
	row, err := q.FederationSettings(ctx)
	if err != nil {
		return federation.Settings{}, fmt.Errorf("the site's federation settings cannot be read from the database: %w", err)
	}
	var errs []error
	on := func(what string, v int64) site.Switch {
		switch v {
		case 0:
			return site.Off
		case 1:
			return site.On
		}
		errs = append(errs, fmt.Errorf("the %s switch is not one", what))
		return site.Off
	}
	set := federation.Settings{Federation: on("federation", row.Federation), Usage: on("nodeinfo-usage", row.NodeinfoUsage)}
	mode, ok := federation.ParseMode(row.FederationMode)
	if !ok {
		errs = append(errs, errors.New("the federation mode is not one this Pisati writes"))
	}
	set.Mode = mode
	if err := errors.Join(errs...); err != nil {
		return federation.Settings{}, fmt.Errorf("the site's federation settings in the database cannot be read: %w", err)
	}
	return set, nil
}

// Change reads the site's federation settings, has change change them,
// and saves them, all in one write transaction, so that a change made
// beside it is not lost, and returns the settings saved. Turning
// federation on from off is refused, changing nothing, by
// federation.CanTurnOn, against the site's address and its own settings:
// the error is its own, each rule it breaks joined. An error change
// returns is returned as it is, and changes nothing; so does a setting
// change leaves that is none of its values, which is a bug.
func (f *Federation) Change(ctx context.Context, change func(*federation.Settings) error) (federation.Settings, error) {
	if err := f.Made(); err != nil {
		return federation.Settings{}, err
	}
	var saved federation.Settings
	err := inTx(ctx, f.store, func(q *storedb.Queries, _ *opLog) (err error) {
		saved, err = changeFederationIn(ctx, q, f.origin, change)
		return err
	})
	if err != nil {
		return federation.Settings{}, err
	}
	return saved, nil
}

// changeFederationIn is Change, through q, in the write transaction of its
// caller, for the site at origin.
func changeFederationIn(ctx context.Context, q *storedb.Queries, origin string,
	change func(*federation.Settings) error,
) (federation.Settings, error) {
	set, err := federationIn(ctx, q)
	if err != nil {
		return federation.Settings{}, err
	}
	before := set
	if err := change(&set); err != nil {
		return federation.Settings{}, err
	}
	fed, okF := switchColumn(set.Federation)
	usage, okU := switchColumn(set.Usage)
	if !okF || !okU || set.Mode.String() == "" {
		return federation.Settings{}, fmt.Errorf("app.Federation was given a federation setting that is none of its values, %s", bug)
	}
	if before.Federation != site.On && set.Federation == site.On {
		own, err := siteSettingsIn(ctx, q)
		if err != nil {
			return federation.Settings{}, err
		}
		if err := federation.CanTurnOn(origin, own); err != nil {
			return federation.Settings{}, err
		}
	}
	n, err := q.SetFederationSettings(ctx, storedb.SetFederationSettingsParams{
		Federation: fed, FederationMode: set.Mode.String(), NodeinfoUsage: usage,
	})
	if err != nil {
		return federation.Settings{}, fmt.Errorf("the site's federation settings cannot be saved in the database: %w", err)
	}
	if n != 1 {
		return federation.Settings{}, errors.New("the site's federation settings cannot be saved, as the database has no row for them: " +
			"the database's schema is damaged; restore a backup with pisati restore")
	}
	return set, nil
}

// Listed returns the domains of the block list and of the allow list, each
// in order. Together they are at most federation.MaxListed.
func (f *Federation) Listed(ctx context.Context) (blocked, allowed []federation.Domain, err error) {
	if err := f.Made(); err != nil {
		return nil, nil, err
	}
	err = f.store.InReadTx(ctx, func(q *storedb.Queries) error {
		if blocked, err = domainsOf(ctx, q, listBlock); err != nil {
			return err
		}
		allowed, err = domainsOf(ctx, q, listAllow)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	return blocked, allowed, nil
}

// domainsOf returns the domains of the list through q, in order.
func domainsOf(ctx context.Context, q *storedb.Queries, list string) ([]federation.Domain, error) {
	rows, err := q.FederationDomainsOfList(ctx, storedb.FederationDomainsOfListParams{
		List: list, Max: federation.MaxListed,
	})
	if err != nil {
		return nil, fmt.Errorf("the %s list cannot be read from the database: %w", list, err)
	}
	out := make([]federation.Domain, 0, len(rows))
	for _, r := range rows {
		d, err := federation.ParseDomain(r.Domain)
		if err != nil {
			return nil, fmt.Errorf("the %s list in the database holds a domain this Pisati does not write: %w", list, err)
		}
		out = append(out, d)
	}
	return out, nil
}

// Lists returns the block and allow lists as federation reads them.
func (f *Federation) Lists(ctx context.Context) (federation.Lists, error) {
	blocked, allowed, err := f.Listed(ctx)
	if err != nil {
		return federation.Lists{}, err
	}
	return federation.NewLists(blocked, allowed), nil
}

// serverBlocked is the message of the operator's record of each Block,
// with the domain and how many followers it removed.
const serverBlocked = "a server was blocked"

// Block puts d on the block list, and removes the follows, likes and
// boosts of every account of d and of its subdomains, recording that the
// counts of each post they liked or boosted changed, all in one write
// transaction. It returns how many followers it removed, which it logs to
// the operator's log at info level, with d, once the transaction commits. A domain that is
// blocked already is not put there again, and the removal runs once more.
// A full list refuses a new domain with ErrListFull. It is done by by, as
// admin.ActSettings on the site.
func (f *Federation) Block(ctx context.Context, by Changer, d federation.Domain) (int, error) {
	if err := f.Made(); err != nil {
		return 0, err
	}
	removed := 0
	err := inTx(ctx, f.store, func(q *storedb.Queries, ops *opLog) error {
		who, err := begin(ctx, q, by, f.clock(), admin.ActSettings, admin.Site{})
		if err != nil {
			return err
		}
		listed, err := f.list(ctx, q, d, listBlock)
		if err != nil {
			return err
		}
		if listed {
			if err := f.recordList(ctx, q, ops, who, admin.KindServerBlocked, d); err != nil {
				return err
			}
		}
		if removed, err = f.dropDomain(ctx, q, d); err != nil {
			return err
		}
		n := removed
		ops.add(func(ctx context.Context) {
			f.log.InfoContext(ctx, serverBlocked, "domain", d.String(), "followers", n)
		})
		return nil
	})
	if err != nil {
		return 0, err
	}
	return removed, nil
}

// dropDomain removes, through q, in Block's transaction, the follows,
// likes and boosts of every account of d and of its subdomains, recording
// that the counts of each post they liked or boosted changed, and returns
// how many followers it removed.
func (f *Federation) dropDomain(ctx context.Context, q *storedb.Queries, d federation.Domain) (int, error) {
	removed := 0
	from, to := d.KeyRange()
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		n, err := q.DeleteFollowersOfDomain(ctx, storedb.DeleteFollowersOfDomainParams{
			KeyFrom: from, KeyTo: to, Max: removeBatch,
		})
		if err != nil {
			return 0, fmt.Errorf("the followers of a blocked server cannot be removed from the database: %w", err)
		}
		removed += int(n)
		if n < removeBatch {
			break
		}
	}
	if _, err := q.SetCountsChangedOfDomainReactions(ctx, storedb.SetCountsChangedOfDomainReactionsParams{
		ChangedAt: f.clock().UnixMilli(), KeyFrom: from, KeyTo: to,
	}); err != nil {
		return 0, fmt.Errorf("the counts of a blocked server's likes and boosts cannot be marked changed in the database: %w", err)
	}
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		n, err := q.DeleteReactionsOfDomain(ctx, storedb.DeleteReactionsOfDomainParams{
			KeyFrom: from, KeyTo: to, Max: removeBatch,
		})
		if err != nil {
			return 0, fmt.Errorf("the likes and boosts of a blocked server cannot be removed from the database: %w", err)
		}
		if n < removeBatch {
			return removed, nil
		}
	}
}

// Unblock takes d off the block list, by by, as Block is done, and reports
// whether it was on it.
func (f *Federation) Unblock(ctx context.Context, by Changer, d federation.Domain) (bool, error) {
	return f.unlist(ctx, by, d, listBlock, admin.KindServerUnblocked)
}

// Allow puts d on the allow list, by by, as Block is done, and reports
// whether it was not on it already. A full list refuses a new domain with
// ErrListFull.
func (f *Federation) Allow(ctx context.Context, by Changer, d federation.Domain) (bool, error) {
	if err := f.Made(); err != nil {
		return false, err
	}
	var changed bool
	err := inTx(ctx, f.store, func(q *storedb.Queries, ops *opLog) error {
		who, err := begin(ctx, q, by, f.clock(), admin.ActSettings, admin.Site{})
		if err != nil {
			return err
		}
		if changed, err = f.list(ctx, q, d, listAllow); err != nil || !changed {
			return err
		}
		return f.recordList(ctx, q, ops, who, admin.KindServerAllowed, d)
	})
	if err != nil {
		return false, err
	}
	return changed, nil
}

// Disallow takes d off the allow list, by by, as Block is done, and
// reports whether it was on it.
func (f *Federation) Disallow(ctx context.Context, by Changer, d federation.Domain) (bool, error) {
	return f.unlist(ctx, by, d, listAllow, admin.KindServerDisallowed)
}

// list puts d on the list through q, and reports whether it was not on it
// already. The two lists hold federation.MaxListed domains together at
// most, so a domain that is new to a full pair is refused.
func (f *Federation) list(ctx context.Context, q *storedb.Queries, d federation.Domain, list string) (bool, error) {
	if d == (federation.Domain{}) {
		return false, fmt.Errorf("app.Federation was given no domain, %s", bug)
	}
	listed, err := q.FederationDomainListed(ctx, storedb.FederationDomainListedParams{Domain: d.String(), List: list})
	if err != nil {
		return false, fmt.Errorf("the %s list cannot be read from the database: %w", list, err)
	}
	if listed == 1 {
		return false, nil
	}
	held := 0
	for _, l := range []string{listBlock, listAllow} {
		n, err := q.CountFederationDomainsOfList(ctx, l)
		if err != nil {
			return false, fmt.Errorf("the %s list cannot be counted in the database: %w", l, err)
		}
		held += int(n)
	}
	if held >= federation.MaxListed {
		return false, ErrListFull
	}
	n, err := q.InsertFederationDomain(ctx, storedb.InsertFederationDomainParams{
		Domain: d.String(), List: list, AddedAt: f.clock().UnixMilli(),
	})
	if err != nil {
		return false, fmt.Errorf("the %s list cannot be saved in the database: %w", list, err)
	}
	return n == 1, nil
}

// unlist takes d off the list, by by, records kind in the panel's
// history when it was on it, and reports whether it was.
func (f *Federation) unlist(ctx context.Context, by Changer, d federation.Domain, list string, kind admin.Kind) (bool,
	error,
) {
	if err := f.Made(); err != nil {
		return false, err
	}
	var changed bool
	err := inTx(ctx, f.store, func(q *storedb.Queries, ops *opLog) error {
		who, err := begin(ctx, q, by, f.clock(), admin.ActSettings, admin.Site{})
		if err != nil {
			return err
		}
		n, err := q.DeleteFederationDomain(ctx, storedb.DeleteFederationDomainParams{Domain: d.String(), List: list})
		if err != nil {
			return fmt.Errorf("the %s list cannot be saved in the database: %w", list, err)
		}
		if changed = n == 1; !changed {
			return nil
		}
		return f.recordList(ctx, q, ops, who, kind, d)
	})
	if err != nil {
		return false, err
	}
	return changed, nil
}

// recordList records kind, a change to a list of d, by who, in the panel's
// history, through q.
func (f *Federation) recordList(ctx context.Context, q *storedb.Queries, ops *opLog, who changeBy, kind admin.Kind,
	d federation.Domain,
) error {
	return f.history.record(ctx, q, ops, who, Entry{Kind: kind, Target: EntryTarget{Kind: TargetServer, Name: d.String()}})
}

// FailingHost is a server whose deliveries have been failing, and since
// when.
type FailingHost struct {
	Host  string
	Since time.Time
}

// FedStatus is what the operator is told of federation: its settings, how
// many blogs are on the fediverse (none while the settings keep every blog
// off it) and how many followers they hold together, on how many servers,
// how many domains each list holds, and the servers whose deliveries are
// failing, the longest first, at most StatusHosts of them.
type FedStatus struct {
	Settings  federation.Settings
	Blogs     int
	Followers int
	// FollowerServers is how many servers the followers are on.
	FollowerServers int
	// Blocked and Allowed are how many domains each list holds.
	Blocked, Allowed int
	// FailingTotal is how many servers are failing, of which Failing names
	// at most StatusHosts.
	FailingTotal int
	Failing      []FailingHost
}

// Status reads FedStatus in one read transaction, so that its counts agree.
func (f *Federation) Status(ctx context.Context) (FedStatus, error) {
	if err := f.Made(); err != nil {
		return FedStatus{}, err
	}
	var st FedStatus
	err := f.store.InReadTx(ctx, func(q *storedb.Queries) (err error) {
		if st.Settings, err = federationIn(ctx, q); err != nil {
			return err
		}
		own, err := siteSettingsIn(ctx, q)
		if err != nil {
			return err
		}
		// The blogs count is the blogs that are public and written by an
		// active account, and only while the settings let a blog federate:
		// federation's rule asked of such a blog, so that the settings' half
		// of the rule is not written a second time.
		if federation.WouldFederate(st.Settings, own, blog.VisibilityPublic) {
			blogs, err := q.CountFederatingBlogs(ctx)
			if err != nil {
				return fmt.Errorf("the blogs on the fediverse cannot be counted in the database: %w", err)
			}
			st.Blogs = int(blogs)
		}
		counts := []struct {
			into *int
			read func(context.Context) (int64, error)
			what string
		}{
			{&st.Followers, q.CountFollowers, "the followers"},
			{&st.FollowerServers, q.CountFollowerServers, "the servers of the followers"},
			{&st.FailingTotal, q.CountFailingHosts, "the failing servers"},
			{&st.Blocked, inList(q, listBlock), "the blocked domains"},
			{&st.Allowed, inList(q, listAllow), "the allowed domains"},
		}
		for _, c := range counts {
			n, err := c.read(ctx)
			if err != nil {
				return fmt.Errorf("%s cannot be counted in the database: %w", c.what, err)
			}
			*c.into = int(n)
		}
		hosts, err := q.FailingHosts(ctx, StatusHosts)
		if err != nil {
			return fmt.Errorf("the failing servers cannot be read from the database: %w", err)
		}
		for _, h := range hosts {
			st.Failing = append(st.Failing, FailingHost{Host: h.Host, Since: time.UnixMilli(h.FailingSince.Int64).UTC()})
		}
		return nil
	})
	if err != nil {
		return FedStatus{}, err
	}
	return st, nil
}

// inList returns the count of the domains of one list, through q.
func inList(q *storedb.Queries, list string) func(context.Context) (int64, error) {
	return func(ctx context.Context) (int64, error) { return q.CountFederationDomainsOfList(ctx, list) }
}

// FedBlog names a blog the operator asked for: its row and its public ID.
type FedBlog struct {
	ID     blog.ID
	Public account.PublicID
}

// BlogNamed returns the blog named name, and true; or false when there is
// none, or name is not the name of a blog.
func (f *Federation) BlogNamed(ctx context.Context, name string) (FedBlog, bool, error) {
	if err := f.Made(); err != nil {
		return FedBlog{}, false, err
	}
	n, err := blog.ParseName(name)
	if err != nil {
		return FedBlog{}, false, nil //nolint:nilerr // a name that is no blog's names no blog
	}
	row, err := f.store.Queries().FederationBlogByName(ctx, n.String())
	if errors.Is(err, sql.ErrNoRows) {
		return FedBlog{}, false, nil
	}
	if err != nil {
		return FedBlog{}, false, fmt.Errorf("the blog cannot be read from the database: %w", err)
	}
	public, ok := account.ParsePublicID(row.PublicID)
	if !ok {
		return FedBlog{}, false, errors.New("a blog's public ID in the database is not one this Pisati writes")
	}
	return FedBlog{ID: blog.ID(row.ID), Public: public}, true, nil
}

// Federating reports whether the blog b is on the fediverse now, by
// federation's rule over the stored blog, its writer and the settings: a
// blog that does not exist is not.
func (f *Federation) Federating(ctx context.Context, b blog.ID) (bool, error) {
	return f.federating(ctx, b, federatesIn)
}

// WouldFederate reports whether the blog b would be on the fediverse now
// but for its standing or its writer's account: the rule of a goodbye,
// the Delete of a blog or of a post of it, which a blog that a
// suspension or a turned-off writer kept from federating sends too. A
// blog that does not exist is not.
func (f *Federation) WouldFederate(ctx context.Context, b blog.ID) (bool, error) {
	return f.federating(ctx, b, func(ctx context.Context, q *storedb.Queries, vis, _, _ string) (bool, error) {
		return wouldFederateIn(ctx, q, vis)
	})
}

// federating reports whether the blog b is on the fediverse now, by rule.
func (f *Federation) federating(ctx context.Context, b blog.ID,
	rule func(ctx context.Context, q *storedb.Queries, vis, state, standing string) (bool, error),
) (bool, error) {
	if err := f.Made(); err != nil {
		return false, err
	}
	var on bool
	err := f.store.InReadTx(ctx, func(q *storedb.Queries) error {
		row, err := q.FederationBlogByID(ctx, int64(b))
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("the blog cannot be read from the database: %w", err)
		}
		on, err = rule(ctx, q, row.Visibility, row.State, row.Standing)
		return err
	})
	if err != nil {
		return false, err
	}
	return on, nil
}

// federatesIn applies federation's rule to a blog of visibility vis and
// standing standing, written by an account in state state, and the
// settings through q.
func federatesIn(ctx context.Context, q *storedb.Queries, vis, state, standing string) (bool, error) {
	set, err := federationIn(ctx, q)
	if err != nil {
		return false, err
	}
	own, err := siteSettingsIn(ctx, q)
	if err != nil {
		return false, err
	}
	return federatesBy(set, own, vis, state, standing)
}

// federatesBy applies federation's rule, by the settings set and own, to
// the blog federatesIn describes. It reads nothing.
func federatesBy(set federation.Settings, own site.Settings, vis, state, standing string) (bool, error) {
	v, ok := blog.ParseVisibility(vis)
	if !ok {
		return false, errors.New("a blog's visibility in the database is not one this Pisati writes")
	}
	st, err := account.ParseState(state)
	if err != nil {
		return false, fmt.Errorf("an account's state in the database cannot be read: %w", err)
	}
	s, err := standingIn(standing)
	if err != nil {
		return false, err
	}
	return federation.Federates(set, own, v, st, s), nil
}

// wouldFederateIn applies federation.WouldFederate to a blog of
// visibility vis and the settings through q.
func wouldFederateIn(ctx context.Context, q *storedb.Queries, vis string) (bool, error) {
	set, err := federationIn(ctx, q)
	if err != nil {
		return false, err
	}
	own, err := siteSettingsIn(ctx, q)
	if err != nil {
		return false, err
	}
	v, ok := blog.ParseVisibility(vis)
	if !ok {
		return false, errors.New("a blog's visibility in the database is not one this Pisati writes")
	}
	return federation.WouldFederate(set, own, v), nil
}

// standingIn returns the blog standing the database spells s, or an error
// for a spelling this Pisati never writes.
func standingIn(s string) (blog.Standing, error) {
	standing, ok := blog.ParseStanding(s)
	if !ok {
		return 0, errors.New("a blog in the database has a standing that is none of them")
	}
	return standing, nil
}
