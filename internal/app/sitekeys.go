// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/admin"
	"github.com/pisati-platform/pisati/internal/core/blog"
	"github.com/pisati-platform/pisati/internal/core/federation"
	"github.com/pisati-platform/pisati/internal/core/site"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// siteValues are the site's settings the command line and the admin panel
// show and set, but the embed hosts: the accounts', the blogs', the
// site's own and its federation's.
type siteValues struct {
	accounts account.Settings
	blogs    blog.SiteSettings
	site     site.Settings
	fed      federation.Settings
}

// SettingPart is which of the site's settings a setting is one of, and so
// how it is saved. The zero SettingPart is none, which no setting has.
type SettingPart uint8

// The parts.
const (
	// PartAccounts is who may sign up and make invites.
	PartAccounts SettingPart = iota + 1
	// PartBlogs is how many blogs an account may have, and how a new one
	// starts.
	PartBlogs
	// PartSite is the site's own: its name and description, and its
	// reader, Chorus, members-only and subscriptions switches, which the
	// site's mode rules.
	PartSite
	// PartFederation is the site's federation: whether it is on, which
	// servers it takes, and whether NodeInfo shows its counts.
	PartFederation
)

// siteSetting is one of the settings the command line and the panel show
// and set: its name, what it may be, what is said of it, how it is read
// from and written to siteValues, which part it is saved with, how a
// value it refuses is shown, and opening, its values from the one that
// opens the site least to the one that opens it most: a change to a value
// later in it is a warning. multiOnly is SiteKey.MultiOnly.
type siteSetting struct {
	name    string
	values  string
	help    string
	get     func(siteValues) string
	set     func(*siteValues, string) error
	part    SettingPart
	spell   func(string) string
	opening []string

	multiOnly bool
}

// opens reports whether a change of s from old to now opens the site
// more: lets more people apply, join or invite, or lists more blogs.
func (s siteSetting) opens(old, now string) bool {
	return slices.Index(s.opening, now) > slices.Index(s.opening, old)
}

// SiteKey is one of the settings of the site, as the command line and the
// admin panel list them: a read-only view of the one table they share.
type SiteKey struct {
	// Name is the setting's name.
	Name string
	// Values says what it may be, as a sentence completes "Give ...".
	Values string
	// Help is a line on what the setting needs, "" for none.
	Help string
	// Part is which part of the settings it is saved with.
	Part SettingPart
	// MultiOnly is whether only a site in multi mode uses it.
	MultiOnly bool
}

// SiteKeys returns the site's settings, in the order pisati settings show
// writes them. The embed hosts are a list, and not among them.
func SiteKeys() []SiteKey {
	table := siteSettings()
	keys := make([]SiteKey, len(table))
	for i, s := range table {
		keys[i] = SiteKey{Name: s.name, Values: s.values, Help: s.help, Part: s.part, MultiOnly: s.multiOnly}
	}
	return keys
}

// settingNamed returns the setting named name in table, or false when
// there is none.
func settingNamed(table []siteSetting, name string) (siteSetting, bool) {
	for _, s := range table {
		if s.name == name {
			return s, true
		}
	}
	return siteSetting{}, false
}

// siteSettings returns the settings, in the order pisati settings show
// writes them.
func siteSettings() []siteSetting {
	return []siteSetting{
		{
			name: "signup-mode", values: "closed, approval or open", part: PartAccounts, spell: strconv.Quote, multiOnly: true,
			opening: []string{account.SignupClosed.String(), account.SignupApproval.String(), account.SignupOpen.String()},
			get:     func(s siteValues) string { return s.accounts.Signup.String() },
			set: func(s *siteValues, v string) (err error) {
				s.accounts.Signup, err = account.ParseSignupMode(v)
				return err
			},
		},
		{
			name: "invites", values: "admins or everyone", part: PartAccounts, spell: strconv.Quote, multiOnly: true,
			opening: []string{account.InvitesByAdmins.String(), account.InvitesByEveryone.String()},
			get:     func(s siteValues) string { return s.accounts.Invites.String() },
			set: func(s *siteValues, v string) (err error) {
				s.accounts.Invites, err = account.ParseInviteMakers(v)
				return err
			},
		},
		{
			name: "blogs-per-account", values: "a whole number from 1 to " + strconv.Itoa(blog.MaxPerAccount),
			part: PartBlogs, spell: AsGiven, multiOnly: true,
			get: func(s siteValues) string { return s.blogs.PerAccount.String() },
			set: func(s *siteValues, v string) (err error) {
				s.blogs.PerAccount, err = blog.ParsePerAccount(v)
				return err
			},
		},
		{
			name: "default-visibility", values: "public, unlisted or private", part: PartBlogs, spell: AsGiven,
			opening: []string{
				blog.VisibilityPrivate.String(), blog.VisibilityUnlisted.String(), blog.VisibilityPublic.String(),
			},
			get: func(s siteValues) string { return s.blogs.StartVisibility().String() },
			// A new blog has no password yet, so password is no default.
			set: func(s *siteValues, v string) error {
				vis, ok := blog.ParseDefaultVisibility(v)
				if !ok {
					return errors.New("not a visibility")
				}
				s.blogs.DefaultVisibility = vis
				return nil
			},
		},
		{
			name: "site-name", values: "one line of 1 to 60 characters", part: PartSite, spell: strconv.Quote,
			get: func(s siteValues) string { return s.site.Name.String() },
			set: func(s *siteValues, v string) (err error) {
				s.site.Name, err = site.ParseName(v)
				return err
			},
		},
		{
			name: "site-description", values: "one line of at most 200 characters", part: PartSite, spell: strconv.Quote,
			get: func(s siteValues) string { return s.site.Description.String() },
			set: func(s *siteValues, v string) (err error) {
				s.site.Description, err = site.ParseDescription(v)
				return err
			},
		},
		onlyInMulti(switchSetting("reader", func(s *siteValues) *site.Switch { return &s.site.Reader }, site.Off, site.On)),
		onlyInMulti(withHelp(switchSetting("chorus", func(s *siteValues) *site.Switch { return &s.site.Chorus }, site.Off, site.On),
			"Chorus needs the reader.")),
		// Members-only reading closes the site, so turning it off opens it.
		switchSetting("members-only", func(s *siteValues) *site.Switch { return &s.site.MembersOnly }, site.On, site.Off),
		// Turning federation on opens the site to other servers.
		withHelp(federationSwitch("federation", func(s *siteValues) *site.Switch { return &s.fed.Federation }),
			"Federation needs the site's address to be https, and members-only off."),
		{
			name: "federation-mode", values: "open or allow-list", part: PartFederation, spell: strconv.Quote,
			opening: []string{federation.ModeAllowList.String(), federation.ModeOpen.String()},
			get:     func(s siteValues) string { return s.fed.Mode.String() },
			set: func(s *siteValues, v string) error {
				m, ok := federation.ParseMode(v)
				if !ok {
					return errors.New("not a mode")
				}
				s.fed.Mode = m
				return nil
			},
		},
		// Showing the counts of use shows more of the site.
		federationSwitch("nodeinfo-usage", func(s *siteValues) *site.Switch { return &s.fed.Usage }),
		// Subscriptions open nothing to the reader, so neither value is
		// a warning.
		switchSetting("subscriptions", func(s *siteValues) *site.Switch { return &s.site.Subscriptions }),
		// Turning the API on lets programs with a token reach the site again.
		withHelp(switchSetting("api", func(s *siteValues) *site.Switch { return &s.site.API }, site.Off, site.On),
			"Whether programs can use the API at /api/v1 with a token. Turning it off stops every token from working on /api/v1; "+
				"turning it on again lets them work as before."),
		withHelp(switchSetting("apps", func(s *siteValues) *site.Switch { return &s.site.Apps }, site.Off, site.On),
			"Whether writers can let a writing app post to a blog (IndieAuth and Micropub). "+
				"While it is on, Pisati fetches an app's address when a writer is asked to approve the app. "+
				"Turning it off stops every app's token from working; turning it on again lets them work as before."),
	}
}

// withHelp returns s with the line help.
func withHelp(s siteSetting, help string) siteSetting {
	s.help = help
	return s
}

// onlyInMulti returns s as a setting only a site in multi mode uses.
func onlyInMulti(s siteSetting) siteSetting {
	s.multiOnly = true
	return s
}

// federationSwitch returns the federation switch named name, which field
// reaches in siteValues: on opens the site more than off does.
func federationSwitch(name string, field func(*siteValues) *site.Switch) siteSetting {
	st := switchSetting(name, field, site.Off, site.On)
	st.part = PartFederation
	return st
}

// switchSetting returns the site's switch named name, which field
// reaches in siteValues, with its values in opening's order, from the one
// that opens the site least.
func switchSetting(name string, field func(*siteValues) *site.Switch, opening ...site.Switch) siteSetting {
	order := make([]string, len(opening))
	for i, sw := range opening {
		order[i] = sw.String()
	}
	return siteSetting{
		name: name, values: "on or off", part: PartSite, spell: strconv.Quote, opening: order,
		get: func(s siteValues) string { return field(&s).String() },
		set: func(s *siteValues, v string) error {
			sw, ok := site.ParseSwitch(v)
			if !ok {
				return errors.New("not a switch")
			}
			*field(s) = sw
			return nil
		},
	}
}

// AsGiven returns v as a refusal shows it: as it is, or quoted when it is
// empty or holds a space or a character that does not print, which would
// be lost on the line.
func AsGiven(v string) string {
	if v == "" || strings.ContainsFunc(v, func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsPrint(r) }) {
		return strconv.Quote(v)
	}
	return v
}

// refusedRunes is the most characters of a refused value a refusal
// repeats, so that a value pasted by mistake does not fill the screen.
const refusedRunes = 80

// CutRefused returns v cut to its first refusedRunes characters, with an
// ellipsis after them, or v whole when it is no longer.
func CutRefused(v string) string {
	runes := []rune(v)
	if len(runes) <= refusedRunes {
		return v
	}
	return string(runes[:refusedRunes]) + "…"
}

// SettingRefusedError is what Settings.Apply returns for a value its
// setting does not take: Name is the setting, Value what it was given, and
// Values what it takes.
type SettingRefusedError struct {
	Name, Value, Values string
	spelled             string
}

// Error says which value of which setting is refused, and what to give,
// repeating at most refusedRunes characters of the value.
func (e *SettingRefusedError) Error() string {
	return fmt.Sprintf("%s is not a value of %s. Give %s", e.spelled, e.Name, e.Values)
}

// SettingChange is a setting to set, by its name in SiteKeys, to Value.
type SettingChange struct {
	Name, Value string
}

// Changed is a setting Apply changed, from Old to New, both as pisati
// settings show spells them. Opens says the change opens the site more:
// lets more people apply, join or invite, or lists more blogs.
type Changed struct {
	Name, Old, New string
	Opens          bool
}

// valuesIn reads the settings of every part through q.
func (s *Settings) valuesIn(ctx context.Context, q *storedb.Queries) (siteValues, error) {
	accounts, err := settingsIn(ctx, q)
	if err != nil {
		return siteValues{}, err
	}
	blogs, err := blogSettingsIn(ctx, q)
	if err != nil {
		return siteValues{}, err
	}
	own, err := siteSettingsIn(ctx, q)
	if err != nil {
		return siteValues{}, err
	}
	fed, err := federationIn(ctx, q)
	if err != nil {
		return siteValues{}, err
	}
	return siteValues{accounts: accounts, blogs: blogs, site: own, fed: fed}, nil
}

// Values returns each of SiteKeys' settings by its name, as pisati
// settings show spells it, as the database holds them now, read in one
// transaction.
func (s *Settings) Values(ctx context.Context) (map[string]string, error) {
	if err := s.Made(); err != nil {
		return nil, err
	}
	var vals siteValues
	err := s.store.InReadTx(ctx, func(q *storedb.Queries) (err error) {
		vals, err = s.valuesIn(ctx, q)
		return err
	})
	if err != nil {
		return nil, err
	}
	table := siteSettings()
	out := make(map[string]string, len(table))
	for _, st := range table {
		out[st.name] = st.get(vals)
	}
	return out, nil
}

// settingChanged is the message of the operator's record of each setting
// Apply changes, with the setting, and its value before and after.
const settingChanged = "a site setting was changed"

// Apply sets each of changes, by by, as admin.ActSettings on the site, in
// one write transaction: all or none. It returns each setting it changed,
// in the order of changes, and writes one entry of the panel's history for
// each, with its old and new value; once the transaction commits, it logs
// each to the operator's log, with the setting and its value before and
// after: as a warning when it opens the site more (SiteKey.Opens), and at
// info level otherwise. A setting set to the value it has is
// not changed, and has no entry. Each value a setting refuses is a
// *SettingRefusedError, and each rule of the site's mode or of federation
// the new settings break is the error Change, ChangeSite and
// Federation.Change give for it, all joined, and nothing is saved. A name
// that is not in SiteKeys is a bug, and an error, as are ByAdmin's refusals.
func (s *Settings) Apply(ctx context.Context, by Changer, changes []SettingChange) ([]Changed, error) {
	if err := s.Made(); err != nil {
		return nil, err
	}
	table := siteSettings()
	var done []Changed
	err := inTx(ctx, s.store, func(q *storedb.Queries, ops *opLog) error {
		done = nil
		who, err := begin(ctx, q, by, s.clock(), admin.ActSettings, admin.Site{})
		if err != nil {
			return err
		}
		vals, err := s.valuesIn(ctx, q)
		if err != nil {
			return err
		}
		var refused []error
		var parts [PartFederation + 1]bool
		for _, c := range changes {
			st, ok := settingNamed(table, c.Name)
			if !ok {
				return fmt.Errorf("app.Settings.Apply was given the setting %q, which SiteKeys does not list, %s", c.Name, bug)
			}
			// A set that refuses may leave its field zero.
			next := vals
			if err := st.set(&next, c.Value); err != nil {
				refused = append(refused, &SettingRefusedError{
					Name: c.Name, Value: c.Value, Values: st.values, spelled: st.spell(CutRefused(c.Value)),
				})
				continue
			}
			old, now := st.get(vals), st.get(next)
			vals = next
			if old != now {
				done = append(done, Changed{Name: c.Name, Old: old, New: now, Opens: st.opens(old, now)})
				parts[st.part] = true
			}
		}
		refused = append(refused, s.savePartsIn(ctx, q, ops, vals, parts)...)
		if err := errors.Join(refused...); err != nil {
			return err
		}
		for _, c := range done {
			if err := s.history.record(ctx, q, ops, who, Entry{
				Kind: admin.KindSettingChanged, Target: EntryTarget{Kind: TargetSetting, Name: c.Name}, Old: c.Old, New: c.New,
			}); err != nil {
				return err
			}
			ops.add(func(ctx context.Context) {
				level := slog.LevelInfo
				if c.Opens {
					level = slog.LevelWarn
				}
				s.logger.Log(ctx, level, settingChanged, "setting", c.Name, "old", c.Old, "new", c.New)
			})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return done, nil
}

// savePartsIn saves, through q, in Apply's transaction, each part of vals
// that parts marks, and returns the error of each it refuses. The site's
// part and the federation's check each other, so the one that is
// loosened is saved first: federation before the site's own when it is
// off, so that members-only turns on as federation turns off, else the
// site's before federation, so that federation turns on as members-only
// turns off.
func (s *Settings) savePartsIn(ctx context.Context, q *storedb.Queries, ops *opLog, vals siteValues,
	parts [PartFederation + 1]bool,
) []error {
	var errs []error
	saveFed := func() {
		if parts[PartFederation] {
			_, err := changeFederationIn(ctx, q, s.origin, func(f *federation.Settings) error { *f = vals.fed; return nil })
			errs = append(errs, err)
		}
	}
	if parts[PartAccounts] {
		_, err := s.changeIn(ctx, q, ops, func(a *account.Settings) error { *a = vals.accounts; return nil })
		errs = append(errs, err)
	}
	if parts[PartBlogs] {
		_, err := s.changeBlogsIn(ctx, q, func(b *blog.SiteSettings) error { *b = vals.blogs; return nil })
		errs = append(errs, err)
	}
	if vals.fed.Federation == site.Off {
		saveFed()
	}
	if parts[PartSite] {
		_, err := s.changeSiteIn(ctx, q, s.mode, func(o *site.Settings) error { *o = vals.site; return nil })
		errs = append(errs, err)
	}
	if vals.fed.Federation != site.Off {
		saveFed()
	}
	return errs
}
