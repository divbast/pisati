// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"slices"
	"strconv"
	"strings"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/config"
	"github.com/divbast/pisati/internal/core/federation"
	"github.com/divbast/pisati/internal/core/render"
	coresite "github.com/divbast/pisati/internal/core/site"
	"github.com/divbast/pisati/internal/explain"
)

// settingsCmd is pisati settings.
type settingsCmd struct {
	Show   settingsShowCmd   `cmd:"" help:"Show the site's settings."`
	Set    settingsSetCmd    `cmd:"" help:"Change one of the site's settings: signup-mode (closed, approval or open), invites (admins or everyone), blogs-per-account (a whole number from 1 to 10), default-visibility (public, unlisted or private), site-name (one line of 1 to 60 characters), site-description (one line of at most 200 characters), reader, chorus, members-only, subscriptions, federation or nodeinfo-usage (on or off), federation-mode (open or allow-list). Chorus needs the reader. Federation needs the site's address to be https, and members-only off. The change applies at once, also to a pisati serve that runs. site.mode is set in the file or by PISATI_SITE_MODE."`
	Add    settingsAddCmd    `cmd:"" help:"Add a host to embed-hosts, the hosts whose frames and media the posts of users may embed. Posts are drawn again with the new list."`
	Remove settingsRemoveCmd `cmd:"" help:"Remove a host from embed-hosts. Posts are drawn again with the new list."`
}

// settingsShowCmd is pisati settings show.
type settingsShowCmd struct{}

// settingsSetCmd is pisati settings set.
type settingsSetCmd struct {
	Name  string `arg:"" help:"The setting: signup-mode, invites, blogs-per-account, default-visibility, site-name, site-description, reader, chorus, members-only, subscriptions, federation, federation-mode or nodeinfo-usage."`
	Value string `arg:"" help:"Its new value: for signup-mode, closed, approval or open; for invites, admins or everyone; for blogs-per-account, a whole number from 1 to 10; for default-visibility, public, unlisted or private; for site-name, one line of 1 to 60 characters; for site-description, one line of at most 200 characters; for reader, chorus, members-only, subscriptions, federation and nodeinfo-usage, on or off; for federation-mode, open or allow-list."`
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

// siteRefusal returns the line the operator is told when ChangeSite
// refuses to set the setting name because of err, which holds each rule
// of the site's mode the change would break: one line for each, saying
// why and what to do. Any other err is returned as it is.
func siteRefusal(name string, err error) error {
	var lines []error
	if errors.Is(err, coresite.ErrSingleHasNoReader) {
		lines = append(lines, explain.New(coresite.ErrSingleHasNoReader, "The reader stays off: site.mode is single, "+
			"and the reader lists many blogs. Set site.mode to multi and restart Pisati to use it."))
	}
	if errors.Is(err, coresite.ErrSingleHasNoChorus) {
		lines = append(lines, explain.New(coresite.ErrSingleHasNoChorus, "Chorus stays off: site.mode is single. "+
			"Set site.mode to multi and restart Pisati to use it."))
	}
	if errors.Is(err, coresite.ErrChorusNeedsReader) {
		if name == "reader" {
			lines = append(lines, explain.New(coresite.ErrChorusNeedsReader, `The reader stays on while Chorus is on. `+
				`Run "pisati settings set chorus off" first.`))
		} else {
			lines = append(lines, explain.New(coresite.ErrChorusNeedsReader, `Chorus needs the reader. Run "pisati `+
				`settings set reader on" first.`))
		}
	}
	if errors.Is(err, coresite.ErrMembersOnlyFederates) {
		lines = append(lines, explain.New(coresite.ErrMembersOnlyFederates, "%s", membersOnlyStays))
	}
	if len(lines) == 0 {
		return err
	}
	return errors.Join(lines...)
}

// The lines the operator is told when federation and members-only reading
// refuse each other, and when federation is refused for the site's
// address, and when it is turned on.
const (
	membersOnlyStays = `Members-only stays off while federation is on. Run "pisati settings set federation off" first.`
	federationStays  = `Federation stays off while the site is for members only. Run "pisati settings set members-only off" first.`
	needsAddress     = "Federation stays off: the site's address (server.base_url, PISATI_SERVER_BASE_URL) must be https, " +
		"with a host name and no port. Other servers find blogs as name@host."
	federationIsOn = "Federation is on. Public blogs can be followed from other servers. Posts already published are " +
		"not sent; new ones are."
)

// federationRefusal returns the lines the operator is told when
// federation refuses to turn on because of err, which holds each rule the
// site breaks: one line for each rule that has its own, the three of the
// site's address together. Any other err is returned as it is.
func federationRefusal(err error) error {
	var lines []error
	for _, rule := range []error{federation.ErrNeedsHTTPS, federation.ErrNeedsName, federation.ErrNeedsNoPort} {
		if errors.Is(err, rule) {
			lines = append(lines, explain.New(rule, "%s", needsAddress))
			break
		}
	}
	if errors.Is(err, federation.ErrMembersOnly) {
		lines = append(lines, explain.New(federation.ErrMembersOnly, "%s", federationStays))
	}
	if len(lines) == 0 {
		return err
	}
	return errors.Join(lines...)
}

// settingNames returns the names of the settings pisati settings set
// changes, as a sentence lists them.
func settingNames() string {
	var names []string
	for _, k := range app.SiteKeys() {
		names = append(names, k.Name)
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

// mailSetting is how pisati settings show names whether the site sends
// mail, which only the smtp section sets.
const mailSetting = "mail"

// gopherSetting is how pisati settings show names whether the site serves
// Gopher.
const gopherSetting = "gopher"

// subscriptionsOff is what pisati settings set says once it turns the
// site's email subscriptions off.
const subscriptionsOff = "Email subscriptions are off on this site. Subscribers are kept, and nothing is sent until they " +
	"are on again."

// modeSetting is how pisati settings show names the site's mode, which
// only the file or the environment sets.
const modeSetting = "site.mode"

// modeVariable is the variable that sets site.mode, over the file.
const modeVariable = "PISATI_SITE_MODE"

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

// Run writes each setting, one a line, as name: value, then the site's
// mode, saying where it is given: by PISATI_SITE_MODE, which overrides
// the file, in the file, or by default when neither gives it; and the
// embed hosts last.
func (settingsShowCmd) Run(ctx context.Context, h Host) error {
	return withAccounts(ctx, h, func(st *accountsState) error {
		values, err := st.settings.Values(ctx)
		if err != nil {
			return err
		}
		hosts, err := st.settings.EmbedHosts(ctx)
		if err != nil {
			return err
		}
		for _, key := range app.SiteKeys() {
			if _, err := fmt.Fprintf(h.Stdout, "%s: %s\n", key.Name, values[key.Name]); err != nil {
				return err
			}
		}
		if _, err := fmt.Fprintf(h.Stdout, "%s: %s\n%s: %s\n", mailSetting, st.mail, gopherSetting, st.gopher); err != nil {
			return err
		}
		var source string
		switch st.modeFrom {
		case config.GivenByDefault:
			source = "the default"
		case config.GivenInFile:
			source = "set in the file"
		case config.GivenByEnv:
			source = "set by " + modeVariable
		default:
			return fmt.Errorf("site.mode was given by %v, which pisati does not know, which is a bug in Pisati", st.modeFrom)
		}
		if _, err := fmt.Fprintf(h.Stdout, "%s: %s (%s)\n", modeSetting, st.mode, source); err != nil {
			return err
		}
		_, err = fmt.Fprintf(h.Stdout, "%s: %s\n", embedHosts, hostList(hosts))
		return err
	})
}

// Run changes the setting c names to the value c gives, through
// Settings.Apply, which reads and saves the settings in one transaction,
// and says so. It logs the change to the operator's log, with the setting
// and its value before and after, whatever they are: as a warning when it
// opens the site more, sign-up from closed to approval or open, or from
// approval to open, invites from admins to everyone, new blogs'
// visibility towards public, the reader or Chorus on, or members-only
// off; and at info level otherwise. The site's own settings are checked
// against the site's mode: a change that breaks one of its rules is
// refused, saying why and what to do. The command line acts as no
// account, so no account's security log records it.
func (c settingsSetCmd) Run(ctx context.Context, h Host) error {
	return withAccounts(ctx, h, func(st *accountsState) error {
		if c.Name == embedHosts {
			return errors.New("embed-hosts is a list. Change it with pisati settings add embed-hosts <host> or " +
				"pisati settings remove embed-hosts <host>")
		}
		if !slices.ContainsFunc(app.SiteKeys(), func(k app.SiteKey) bool { return k.Name == c.Name }) {
			return fmt.Errorf("there is no setting named %q. The settings are %s", c.Name, settingNames())
		}
		changed, err := st.settings.Apply(ctx, app.ByOperator{}, []app.SettingChange{{Name: c.Name, Value: c.Value}})
		if err != nil {
			return federationRefusal(siteRefusal(c.Name, err))
		}
		// A value the setting has already changes nothing, and is logged as
		// the setting it is.
		change := app.Changed{Name: c.Name}
		if len(changed) > 0 {
			change = changed[0]
		} else {
			values, err := st.settings.Values(ctx)
			if err != nil {
				return err
			}
			change.Old, change.New = values[c.Name], values[c.Name]
		}
		level := slog.LevelInfo
		if change.Opens {
			level = slog.LevelWarn
		}
		st.log.Log(ctx, level, settingChanged, "setting", change.Name, "old", change.Old, "new", change.New)
		if change.Name == "federation" && change.New == coresite.On.String() {
			_, err = fmt.Fprintln(h.Stdout, federationIsOn)
			return err
		}
		if change.Name == "subscriptions" && change.New == coresite.Off.String() {
			_, err = fmt.Fprintln(h.Stdout, subscriptionsOff)
			return err
		}
		_, err = fmt.Fprintf(h.Stdout, "The setting %s is now %s.\n", change.Name, change.New)
		return err
	})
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
			return s.AddEmbedHost(ctx, app.ByOperator{}, j, h)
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
			return s.RemoveEmbedHost(ctx, app.ByOperator{}, j, h)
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
			app.AsGiven(raw))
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

// mailLine returns smtp as pisati settings show words it: on, naming the
// relay's host and port and how the connection is secured, or off when no
// smtp section is set.
func mailLine(smtp config.SMTP) string {
	host, on := smtp.Host.Get()
	if !on {
		return "off (no smtp section)"
	}
	return fmt.Sprintf("on (relay %s, %s)", net.JoinHostPort(host, strconv.Itoa(smtp.Port)), smtp.Security)
}

// standardGopherPort is the port a gopher:// address leaves out.
const standardGopherPort = 70

// gopherLine returns gopher as pisati settings show words it: on, naming
// the address readers use and the public contact, or off when no gopher
// section is set.
func gopherLine(gopher config.Gopher) string {
	host, on := gopher.Host.Get()
	if !on {
		return "off (no gopher section)"
	}
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if gopher.Port != standardGopherPort {
		host += ":" + strconv.Itoa(gopher.Port)
	}
	return fmt.Sprintf("on (gopher://%s, contact %s)", host, gopher.Contact)
}
