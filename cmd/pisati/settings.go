// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/blog"
	"github.com/divbast/pisati/internal/core/render"
)

// settingsCmd is pisati settings.
type settingsCmd struct {
	Show   settingsShowCmd   `cmd:"" help:"Show the site's settings."`
	Set    settingsSetCmd    `cmd:"" help:"Change one of the site's settings: signup-mode (closed, approval or open), invites (admins or everyone), blogs-per-account (a whole number from 1 to 10) or default-visibility (public, unlisted or private). The change applies at once, also to a pisati serve that runs."`
	Add    settingsAddCmd    `cmd:"" help:"Add a host to embed-hosts, the hosts whose frames and media the posts of users may embed. Posts are drawn again with the new list."`
	Remove settingsRemoveCmd `cmd:"" help:"Remove a host from embed-hosts. Posts are drawn again with the new list."`
}

// settingsShowCmd is pisati settings show.
type settingsShowCmd struct{}

// settingsSetCmd is pisati settings set.
type settingsSetCmd struct {
	Name  string `arg:"" help:"The setting: signup-mode, invites, blogs-per-account or default-visibility."`
	Value string `arg:"" help:"Its new value: for signup-mode, closed, approval or open; for invites, admins or everyone; for blogs-per-account, a whole number from 1 to 10; for default-visibility, public, unlisted or private."`
}

// settingsAddCmd is pisati settings add.
type settingsAddCmd struct {
	Name string `arg:"" help:"The setting that holds a list: embed-hosts."`
	Host string `arg:"" help:"The host to add, such as player.example.org, with no scheme, port or path."`
}

// settingsRemoveCmd is pisati settings remove.
type settingsRemoveCmd struct {
	Name string `arg:"" help:"The setting that holds a list: embed-hosts."`
	Host string `arg:"" help:"The host to remove."`
}

// settingChanged is the message every pisati settings set logs, with the
// setting, and its value before and after.
const settingChanged = "a site setting was set with pisati settings set"

// The messages pisati settings add and remove log, with the host, when
// they change the list.
const (
	hostAdded   = "a host was added to embed-hosts with pisati settings add"
	hostRemoved = "a host was removed from embed-hosts with pisati settings remove"
)

// embedHosts is the name of the one setting that holds a list.
const embedHosts = "embed-hosts"

// siteValues are the site's settings pisati settings shows and sets, but
// the embed hosts: the accounts' and the blogs'.
type siteValues struct {
	accounts account.Settings
	blogs    blog.SiteSettings
}

// settingPart is which of the site's settings a setting is one of, and so
// how it is saved. The zero settingPart is the accounts'.
type settingPart uint8

// The parts.
const (
	// partAccounts is who may sign up and make invites.
	partAccounts settingPart = iota
	// partBlogs is how many blogs an account may have, and how a new one
	// starts.
	partBlogs
)

// siteSetting is one of the settings pisati settings shows and sets:
// its name on the command line, what it may be, how it is read from and
// written to siteValues, which part it is saved with, how a value it
// refuses is shown, and opening, its values from the one that opens the
// site least to the one that opens it most: a change to a value later in
// it is logged as a warning.
type siteSetting struct {
	name    string
	values  string
	get     func(siteValues) string
	set     func(*siteValues, string) error
	part    settingPart
	spell   func(string) string
	opening []string
}

// opens reports whether a change of s from old to now opens the site
// more: lets more people apply, join or invite, or lists more blogs.
func (s siteSetting) opens(old, now string) bool {
	return slices.Index(s.opening, now) > slices.Index(s.opening, old)
}

// siteSettings returns the settings, in the order pisati settings show
// writes them.
func siteSettings() []siteSetting {
	return []siteSetting{
		{
			name: "signup-mode", values: "closed, approval or open", spell: strconv.Quote,
			opening: []string{account.SignupClosed.String(), account.SignupApproval.String(), account.SignupOpen.String()},
			get:     func(s siteValues) string { return s.accounts.Signup.String() },
			set: func(s *siteValues, v string) (err error) {
				s.accounts.Signup, err = account.ParseSignupMode(v)
				return err
			},
		},
		{
			name: "invites", values: "admins or everyone", spell: strconv.Quote,
			opening: []string{account.InvitesByAdmins.String(), account.InvitesByEveryone.String()},
			get:     func(s siteValues) string { return s.accounts.Invites.String() },
			set: func(s *siteValues, v string) (err error) {
				s.accounts.Invites, err = account.ParseInviteMakers(v)
				return err
			},
		},
		{
			name: "blogs-per-account", values: "a whole number from 1 to " + strconv.Itoa(blog.MaxPerAccount),
			part: partBlogs, spell: asGiven,
			get: func(s siteValues) string { return s.blogs.PerAccount.String() },
			set: func(s *siteValues, v string) (err error) {
				s.blogs.PerAccount, err = blog.ParsePerAccount(v)
				return err
			},
		},
		{
			name: "default-visibility", values: "public, unlisted or private", part: partBlogs, spell: asGiven,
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
	}
}

// asGiven returns v as a refusal shows it: as it is, or quoted when it is
// empty or holds a space or a character that does not print, which would
// be lost on the line.
func asGiven(v string) string {
	if v == "" || strings.ContainsFunc(v, func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsPrint(r) }) {
		return strconv.Quote(v)
	}
	return v
}

// settingNames returns the names of the settings pisati settings set
// changes, as a sentence lists them.
func settingNames() string {
	var names []string
	for _, s := range siteSettings() {
		names = append(names, s.name)
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// readSettings returns the site's settings that pisati settings set
// changes, as the database holds them now.
func readSettings(ctx context.Context, settings *app.Settings) (siteValues, error) {
	accounts, err := settings.Get(ctx)
	if err != nil {
		return siteValues{}, err
	}
	blogs, err := settings.Blogs(ctx)
	if err != nil {
		return siteValues{}, err
	}
	return siteValues{accounts: accounts, blogs: blogs}, nil
}

// hostList returns list as pisati settings writes it: the hosts in
// order, separated by commas.
func hostList(list render.EmbedHosts) string {
	all := list.All()
	names := make([]string, len(all))
	for i, h := range all {
		names[i] = h.String()
	}
	return strings.Join(names, ", ")
}

// Run writes each setting, one a line, as name: value, the embed hosts
// last.
func (settingsShowCmd) Run(ctx context.Context, h Host) error {
	return withAccounts(ctx, h, func(st *accountsState) error {
		s, err := readSettings(ctx, st.settings)
		if err != nil {
			return err
		}
		hosts, err := st.settings.EmbedHosts(ctx)
		if err != nil {
			return err
		}
		for _, setting := range siteSettings() {
			if _, err := fmt.Fprintf(h.Stdout, "%s: %s\n", setting.name, setting.get(s)); err != nil {
				return err
			}
		}
		_, err = fmt.Fprintf(h.Stdout, "%s: %s\n", embedHosts, hostList(hosts))
		return err
	})
}

// Run changes the setting c names to the value c gives, reading and
// saving the settings in one transaction, and says so. It logs the
// change to the operator's log, with the setting and its value before
// and after, whatever they are: as a warning when it opens the site more,
// sign-up from closed to approval or open, or from approval to open,
// invites from admins to everyone, or new blogs' visibility towards
// public; and at info level otherwise. The command line acts as no
// account, so no account's security log records it.
func (c settingsSetCmd) Run(ctx context.Context, h Host) error {
	return withAccounts(ctx, h, func(st *accountsState) error {
		if c.Name == embedHosts {
			return errors.New("embed-hosts is a list. Change it with pisati settings add embed-hosts <host> or " +
				"pisati settings remove embed-hosts <host>")
		}
		setting, ok := settingNamed(c.Name)
		if !ok {
			return fmt.Errorf("there is no setting named %q. The settings are %s", c.Name, settingNames())
		}
		var old string
		change := func(v *siteValues) error {
			old = setting.get(*v)
			if err := setting.set(v, c.Value); err != nil {
				return fmt.Errorf("%s is not a value of %s. Give %s", setting.spell(c.Value), setting.name, setting.values)
			}
			return nil
		}
		var saved siteValues
		var err error
		switch setting.part {
		case partAccounts:
			saved.accounts, err = st.settings.Change(ctx, func(s *account.Settings) error {
				v := siteValues{accounts: *s}
				err := change(&v)
				*s = v.accounts
				return err
			})
		case partBlogs:
			saved.blogs, err = st.settings.ChangeBlogs(ctx, func(s *blog.SiteSettings) error {
				v := siteValues{blogs: *s}
				err := change(&v)
				*s = v.blogs
				return err
			})
		default:
			err = fmt.Errorf("the setting %s is saved with no part of the settings, which is a bug in Pisati",
				setting.name)
		}
		if err != nil {
			return err
		}
		now := setting.get(saved)
		level := slog.LevelInfo
		if setting.opens(old, now) {
			level = slog.LevelWarn
		}
		st.log.Log(ctx, level, settingChanged, "setting", setting.name, "old", old, "new", now)
		_, err = fmt.Fprintf(h.Stdout, "The setting %s is now %s.\n", setting.name, now)
		return err
	})
}

// settingNamed returns the setting named name, or false when there is
// none.
func settingNamed(name string) (siteSetting, bool) {
	for _, s := range siteSettings() {
		if s.name == name {
			return s, true
		}
	}
	return siteSetting{}, false
}

// listChange is a change pisati settings add or remove makes to the embed
// hosts: the use case that makes it, the record it logs when it changes
// the list, and the line said when it changes nothing.
type listChange struct {
	change    func(context.Context, *app.Settings, app.Jobs, render.EmbedHost) (render.EmbedHosts, bool, error)
	record    func(context.Context, *slog.Logger, render.EmbedHost)
	unchanged string
}

// Run adds the host c gives to the embed hosts, as changeHosts says.
func (c settingsAddCmd) Run(ctx context.Context, h Host) error {
	return changeHosts(ctx, h, c.Name, c.Host, listChange{
		change: func(ctx context.Context, s *app.Settings, j app.Jobs, h render.EmbedHost) (render.EmbedHosts, bool, error) {
			return s.AddEmbedHost(ctx, j, h)
		},
		record: func(ctx context.Context, log *slog.Logger, h render.EmbedHost) {
			log.WarnContext(ctx, hostAdded, "host", h.String())
		},
		unchanged: "The setting embed-hosts holds %s already. Nothing changed.\n",
	})
}

// Run removes the host c gives from the embed hosts, as changeHosts says.
func (c settingsRemoveCmd) Run(ctx context.Context, h Host) error {
	return changeHosts(ctx, h, c.Name, c.Host, listChange{
		change: func(ctx context.Context, s *app.Settings, j app.Jobs, h render.EmbedHost) (render.EmbedHosts, bool, error) {
			return s.RemoveEmbedHost(ctx, j, h)
		},
		record: func(ctx context.Context, log *slog.Logger, h render.EmbedHost) {
			log.InfoContext(ctx, hostRemoved, "host", h.String())
		},
		unchanged: "The setting embed-hosts does not hold %s. Nothing changed.\n",
	})
}

// changeHosts makes the change lc to the setting name, which must be
// embed-hosts, with the host raw: in one transaction with the job that
// draws posts again with the new list, which the jobs client queues. It
// says the list it leaves, and logs the change, with the host, when the
// list changed, and says so when it did not. A host that is not a host
// name, and an add to a full list, are refused, saying what to give.
// Adding a host lets the posts of users embed from one more site, so it
// is logged as a warning, and a removal at info level.
func changeHosts(ctx context.Context, h Host, name, raw string, lc listChange) error {
	if name != embedHosts {
		return fmt.Errorf("there is no setting named %q that holds a list. The one that does is %s", name, embedHosts)
	}
	host, err := render.ParseEmbedHost(raw)
	if err != nil {
		return fmt.Errorf("%s is not a host name. Give a name such as player.example.org, with no scheme, port or path",
			asGiven(raw))
	}
	return withQueueingAccounts(ctx, h, func(st *accountsState) error {
		list, changed, err := lc.change(ctx, st.settings, st.jobs, host)
		if errors.Is(err, render.ErrTooManyEmbedHosts) {
			return fmt.Errorf("embed-hosts holds %d hosts, as many as it may. Remove one with pisati settings remove "+
				"embed-hosts <host>, then add this one", render.MaxEmbedHosts)
		}
		if err != nil {
			return err
		}
		if !changed {
			_, err := fmt.Fprintf(h.Stdout, lc.unchanged, host)
			return err
		}
		lc.record(ctx, st.log, host)
		now := " no host"
		if len(list.All()) > 0 {
			now = ": " + hostList(list)
		}
		_, err = fmt.Fprintf(h.Stdout, "The setting embed-hosts now holds%s. Posts are drawn again with the new list.\n",
			now)
		return err
	})
}
