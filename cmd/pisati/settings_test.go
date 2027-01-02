// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/testtier"
)

// settingSet returns the record pisati settings set logs, at level, of
// setting set from old to now.
func settingSet(level, setting, old, now string) logged {
	return logged{level: level, msg: "a site setting was changed", fields: map[string]string{
		"setting": setting, "old": old, "new": now,
	}}
}

func TestSettingsShowSet(t *testing.T) {
	testtier.Slow(t)
	// show writes every setting: these two first, then the blogs'.
	shown := func(signup, invites string) string {
		return "signup-mode: " + signup + "\ninvites: " + invites + "\n" +
			strings.TrimPrefix(starterShow, "signup-mode: closed\ninvites: admins\n")
	}
	s := newSite(t)
	s.migrate(t)
	wantSaid(t, s.run(t, "settings", "show"), shown("closed", "admins"))

	// Each change is logged, with the value before and after: as a warning
	// when it opens the site more, to applications, to everyone, or to
	// everyone's invites.
	wantSaidLogging(t, s.run(t, "settings", "set", "signup-mode", "approval"), "The setting signup-mode is now approval.\n",
		settingSet("WARN", "signup-mode", "closed", "approval"))
	wantSaidLogging(t, s.run(t, "settings", "set", "invites", "everyone"), "The setting invites is now everyone.\n",
		settingSet("WARN", "invites", "admins", "everyone"))
	wantSaid(t, s.run(t, "settings", "show"), shown("approval", "everyone"))

	wantRefused(t, s.run(t, "settings", "set", "signup-mode", "Open"),
		`pisati: "Open" is not a value of signup-mode. Give closed, approval or open.`)
	wantRefused(t, s.run(t, "settings", "set", "invites", ""), `pisati: "" is not a value of invites. Give admins or everyone.`)
	wantRefused(t, s.run(t, "settings", "set", "colour", "blue"),
		`pisati: there is no setting named "colour". The settings are `+settingsListed+`.`)
	// Every account proves a second factor: no setting relaxes that.
	for _, value := range []string{"relaxed", "required"} {
		wantRefused(t, s.run(t, "settings", "set", "mfa", value),
			`pisati: there is no setting named "mfa". The settings are `+settingsListed+`.`)
	}
	wantSaid(t, s.run(t, "settings", "show"), shown("approval", "everyone"))

	wantSaidLogging(t, s.run(t, "settings", "set", "signup-mode", "open"), "The setting signup-mode is now open.\n",
		settingSet("WARN", "signup-mode", "approval", "open"))
	wantSaid(t, s.run(t, "settings", "show"), shown("open", "everyone"))
	// The same value again changes nothing, and logs nothing.
	wantSaid(t, s.run(t, "settings", "set", "signup-mode", "open"), "The setting signup-mode is now open.\n")
	wantSaidLogging(t, s.run(t, "settings", "set", "invites", "admins"), "The setting invites is now admins.\n",
		settingSet("INFO", "invites", "everyone", "admins"))
	// Closing the site more is no warning.
	wantSaidLogging(t, s.run(t, "settings", "set", "signup-mode", "approval"), "The setting signup-mode is now approval.\n",
		settingSet("INFO", "signup-mode", "open", "approval"))
	wantSaidLogging(t, s.run(t, "settings", "set", "signup-mode", "closed"), "The setting signup-mode is now closed.\n",
		settingSet("INFO", "signup-mode", "approval", "closed"))
	if r := s.run(t, "settings", "set", "invites"); r.code != 2 {
		t.Errorf("pisati settings set with no value exited %d, want 2", r.code)
	}
}

// starterShow is what pisati settings show writes of a new site's
// settings.
const starterShow = "signup-mode: closed\ninvites: admins\nblogs-per-account: 1\ndefault-visibility: unlisted\n" +
	starterSite + starterFederation + starterMail + starterGopher + "site.mode: multi (the default)\n" + "embed-hosts: open.spotify.com, player.vimeo.com, w.soundcloud.com, www.youtube-nocookie.com\n"

// TestSettingsBlogs: pisati settings sets how many blogs an account may
// have and the visibility a new one starts with, shows them, and refuses
// a value out of bounds with the line that says what to give.
func TestSettingsBlogs(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	s.migrate(t)
	wantSaid(t, s.run(t, "settings", "show"), starterShow)
	wantSaidLogging(t, s.run(t, "settings", "set", "blogs-per-account", "3"), "The setting blogs-per-account is now 3.\n",
		settingSet("INFO", "blogs-per-account", "1", "3"))
	wantSaidLogging(t, s.run(t, "settings", "set", "default-visibility", "public"),
		"The setting default-visibility is now public.\n", settingSet("WARN", "default-visibility", "unlisted", "public"))
	wantSaidLogging(t, s.run(t, "settings", "set", "default-visibility", "private"),
		"The setting default-visibility is now private.\n", settingSet("INFO", "default-visibility", "public", "private"))
	for _, n := range []string{"11", "0", "03", "ten"} {
		wantRefused(t, s.run(t, "settings", "set", "blogs-per-account", n),
			"pisati: "+n+" is not a value of blogs-per-account. Give a whole number from 1 to 10.")
	}
	wantRefused(t, s.run(t, "settings", "set", "default-visibility", "secret"),
		"pisati: secret is not a value of default-visibility. Give public, unlisted or private.")
	wantRefused(t, s.run(t, "settings", "set", "default-visibility", ""),
		`pisati: "" is not a value of default-visibility. Give public, unlisted or private.`)
	// A new blog has no password yet, so it cannot start as a password blog.
	wantRefused(t, s.run(t, "settings", "set", "default-visibility", "password"),
		"pisati: password is not a value of default-visibility. Give public, unlisted or private.")
	wantRefused(t, s.run(t, "settings", "set", "colour", "blue"), `pisati: there is no setting named "colour". The `+
		`settings are `+settingsListed+`.`)
	wantSaid(t, s.run(t, "settings", "show"), strings.Replace(strings.Replace(starterShow, "blogs-per-account: 1",
		"blogs-per-account: 3", 1), "default-visibility: unlisted", "default-visibility: private", 1))
}

// TestSettingsEmbedHosts: pisati settings adds and removes embed hosts,
// each change queueing the job that draws posts again, unless one waits
// already, and says the list it leaves; a URL is refused with the line
// that says what to give.
func TestSettingsEmbedHosts(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	s.migrate(t)
	s.servedOnce(t)
	jobs := func() int {
		t.Helper()
		return query(t, s.state, `SELECT count(*) FROM river_job WHERE kind = 'rerender' AND args->>'scope' = 'embeds'`)
	}
	const withPlayer = "open.spotify.com, player.example.org, player.vimeo.com, w.soundcloud.com, www.youtube-nocookie.com"
	wantSaidLogging(t, s.run(t, "settings", "add", "embed-hosts", "Player.Example.org"),
		"The setting embed-hosts now holds: "+withPlayer+". Posts are drawn again with the new list.\n",
		logged{
			level: "WARN", msg: "a host was added to embed-hosts",
			fields: map[string]string{"host": "player.example.org"},
		})
	if n := jobs(); n != 1 {
		t.Errorf("%d jobs queued after an add, want 1", n)
	}
	wantSaid(t, s.run(t, "settings", "add", "embed-hosts", "player.example.org"),
		"The setting embed-hosts holds player.example.org already. Nothing changed.\n")
	wantSaid(t, s.run(t, "settings", "show"), strings.Replace(starterShow,
		"open.spotify.com, player.vimeo.com, w.soundcloud.com, www.youtube-nocookie.com", withPlayer, 1))
	wantRefused(t, s.run(t, "settings", "add", "embed-hosts", "https://player.example.org/x"),
		"pisati: https://player.example.org/x is not a host name. Give a name such as player.example.org, with no "+
			"scheme, port or path.")
	wantRefused(t, s.run(t, "settings", "add", "colours", "blue"), `pisati: there is no setting named "colours" `+
		`that holds a list. The one that does is embed-hosts.`)
	wantRefused(t, s.run(t, "settings", "set", "embed-hosts", "player.example.org"), "pisati: embed-hosts is a list. "+
		"Change it with pisati settings add embed-hosts <host> or pisati settings remove embed-hosts <host>.")
	wantSaidLogging(t, s.run(t, "settings", "remove", "embed-hosts", "player.example.org"),
		"The setting embed-hosts now holds: open.spotify.com, player.vimeo.com, w.soundcloud.com, "+
			"www.youtube-nocookie.com. Posts are drawn again with the new list.\n",
		logged{
			level: "INFO", msg: "a host was removed from embed-hosts",
			fields: map[string]string{"host": "player.example.org"},
		})
	wantSaid(t, s.run(t, "settings", "remove", "embed-hosts", "player.example.org"),
		"The setting embed-hosts does not hold player.example.org. Nothing changed.\n")
	// The add's job waits still, as no pisati serve runs it, and draws
	// with the list as it is when it runs: the remove's is that job.
	if n := jobs(); n != 1 {
		t.Errorf("%d jobs queued after an add and a remove, want the one waiting", n)
	}
	wantSaid(t, s.run(t, "settings", "show"), starterShow)
}

// starterSite is what pisati settings show writes of a new site's own
// settings.
const starterSite = "site-name: Pisati\nsite-description: \nreader: off\nchorus: off\nmembers-only: off\n"

// starterFederation is what pisati settings show writes of a new site's
// federation settings.
const starterFederation = "federation: off\nfederation-mode: open\nnodeinfo-usage: off\n"

// starterMail is what pisati settings show writes of a new site's mail:
// its switches for subscriptions and the API, on, and that no smtp section is set.
const starterMail = "subscriptions: on\napi: on\napps: off\nmail: off (no smtp section)\n"

// starterGopher is what pisati settings show writes of a new site's Gopher:
// that no gopher section is set.
const starterGopher = "gopher: off (no gopher section)\n"

// settingsListed is how a refusal lists the settings pisati settings set
// changes.
const settingsListed = "signup-mode, invites, blogs-per-account, default-visibility, site-name, site-description, " +
	"reader, chorus, members-only, federation, federation-mode, nodeinfo-usage, subscriptions, api and apps"

// TestSettingsSetSite: pisati settings sets the site's name, description,
// reader, Chorus and members-only reading, shows them and the mode, logs
// each change, a warning when it opens the site more, and refuses, with
// the line that says why and what to do, a value out of bounds, Chorus
// without the reader, the reader off under Chorus, and in single mode
// either turned on.
func TestSettingsSetSite(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	s.migrate(t)
	wantSaidLogging(t, s.run(t, "settings", "set", "site-name", "  Our notes "), "The setting site-name is now Our notes.\n",
		settingSet("INFO", "site-name", "Pisati", "Our notes"))
	wantSaidLogging(t, s.run(t, "settings", "set", "site-description", "What we write"),
		"The setting site-description is now What we write.\n", settingSet("INFO", "site-description", "", "What we write"))
	wantSaidLogging(t, s.run(t, "settings", "set", "members-only", "on"), "The setting members-only is now on.\n",
		settingSet("INFO", "members-only", "off", "on"))
	wantSaidLogging(t, s.run(t, "settings", "set", "members-only", "off"), "The setting members-only is now off.\n",
		settingSet("WARN", "members-only", "on", "off"))
	wantRefused(t, s.run(t, "settings", "set", "chorus", "on"),
		`pisati: Chorus needs the reader. Run "pisati settings set reader on" first.`)
	wantSaidLogging(t, s.run(t, "settings", "set", "reader", "on"), "The setting reader is now on.\n",
		settingSet("WARN", "reader", "off", "on"))
	wantSaidLogging(t, s.run(t, "settings", "set", "chorus", "on"), "The setting chorus is now on.\n",
		settingSet("WARN", "chorus", "off", "on"))
	wantRefused(t, s.run(t, "settings", "set", "reader", "off"),
		`pisati: The reader stays on while Chorus is on. Run "pisati settings set chorus off" first.`)
	wantRefused(t, s.run(t, "settings", "set", "site-name", ""),
		`pisati: "" is not a value of site-name. Give one line of 1 to 60 characters.`)
	wantRefused(t, s.run(t, "settings", "set", "site-name", "two\nlines"),
		`pisati: "two\nlines" is not a value of site-name. Give one line of 1 to 60 characters.`)
	long := strings.Repeat("d", 201)
	wantRefused(t, s.run(t, "settings", "set", "site-description", long),
		`pisati: "`+long[:80]+`…" is not a value of site-description. Give one line of at most 200 characters.`)
	// A refused value is cut to 80 characters, never into a character.
	wantRefused(t, s.run(t, "settings", "set", "site-name", strings.Repeat("é", 81)),
		`pisati: "`+strings.Repeat("é", 80)+`…" is not a value of site-name. Give one line of 1 to 60 characters.`)
	wantRefused(t, s.run(t, "settings", "set", "reader", "yes"), `pisati: "yes" is not a value of reader. Give on or off.`)
	wantSaid(t, s.run(t, "settings", "show"), strings.Replace(starterShow, starterSite,
		"site-name: Our notes\nsite-description: What we write\nreader: on\nchorus: on\nmembers-only: off\n", 1))

	// In single mode, Chorus and the reader stay off: each may be turned
	// off, but neither on.
	s.env["PISATI_SITE_MODE"] = "single"
	wantSaidLogging(t, s.run(t, "settings", "set", "chorus", "off"), "The setting chorus is now off.\n",
		settingSet("INFO", "chorus", "on", "off"))
	wantRefused(t, s.run(t, "settings", "set", "chorus", "on"),
		"pisati: Chorus stays off: site.mode is single. Set site.mode to multi and restart Pisati to use it.")
	wantSaidLogging(t, s.run(t, "settings", "set", "reader", "off"), "The setting reader is now off.\n",
		settingSet("INFO", "reader", "on", "off"))
	wantRefused(t, s.run(t, "settings", "set", "reader", "on"), "pisati: The reader stays off: site.mode is single, and "+
		"the reader lists many blogs. Set site.mode to multi and restart Pisati to use it.")
	// What only a site in multi mode uses is shown, and said to be unused.
	const unused = " (not used while site.mode is single)\n"
	wantSaid(t, s.run(t, "settings", "show"), strings.NewReplacer(
		starterSite, "site-name: Our notes\nsite-description: What we write\nreader: off"+unused+"chorus: off"+unused+
			"members-only: off\n",
		"signup-mode: closed\n", "signup-mode: closed"+unused, "invites: admins\n", "invites: admins"+unused,
		"blogs-per-account: 1\n", "blogs-per-account: 1"+unused,
		"site.mode: multi (the default)", "site.mode: single (set by PISATI_SITE_MODE)",
	).Replace(starterShow))
	wantRefused(t, s.run(t, "settings", "set", "site.mode", "multi"),
		`pisati: there is no setting named "site.mode". The settings are `+settingsListed+`.`)
	// Set in the file, show says so.
	delete(s.env, "PISATI_SITE_MODE")
	if err := os.WriteFile(filepath.Join(s.env["CONFIGURATION_DIRECTORY"], "pisati.toml"),
		[]byte("[site]\nmode = \"single\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if r := s.mustRun(t, "settings", "show"); !strings.Contains(r.stdout, "site.mode: single (set in the file)\n") {
		t.Errorf("show with site.mode in the file says:\n%s", r.stdout)
	}
	help := strings.Join(strings.Fields(s.mustRun(t, "settings", "set", "--help").stdout), " ")
	if strings.Contains(help, "not here") || !strings.Contains(help, "site.mode is set in the file or by PISATI_SITE_MODE.") {
		t.Errorf("the help of settings set does not say where site.mode is set:\n%s", help)
	}
}

// TestSiteSwitch: pisati settings sets the site's switch for email
// subscriptions, which is on on a new site, in the approved words: off
// says that subscribers are kept and nothing is sent, and on is said as
// any switch is. Show writes the switch and, beside it, whether the site
// sends mail, through which relay and how it is secured. Turning it on or
// off is logged at info level, as it opens nothing.
func TestSiteSwitch(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	s.migrate(t)
	wantSaid(t, s.run(t, "settings", "show"), starterShow)
	wantSaidLogging(t, s.run(t, "settings", "set", "subscriptions", "off"),
		"Email subscriptions are off on this site. Subscribers are kept, and nothing is sent until they are on again.\n",
		settingSet("INFO", "subscriptions", "on", "off"))
	wantSaid(t, s.run(t, "settings", "show"), strings.Replace(starterShow, "subscriptions: on", "subscriptions: off", 1))
	wantRefused(t, s.run(t, "settings", "set", "subscriptions", "maybe"),
		`pisati: "maybe" is not a value of subscriptions. Give on or off.`)
	wantSaidLogging(t, s.run(t, "settings", "set", "subscriptions", "on"), "The setting subscriptions is now on.\n",
		settingSet("INFO", "subscriptions", "off", "on"))
	wantSaid(t, s.run(t, "settings", "show"), starterShow)

	// With an smtp section, show names the relay and how it is secured,
	// and never the password.
	s.env["PISATI_SMTP_HOST"] = "smtp.example.org"
	s.env["PISATI_SMTP_PORT"] = "2525"
	s.env["PISATI_SMTP_SECURITY"] = "starttls"
	s.env["PISATI_SMTP_USERNAME"] = mailTestUser
	s.env["PISATI_SMTP_SENDER"] = "noreply@blog.example"
	s.env["PISATI_SMTP_PASSWORD_FILE"] = writeSMTPPassword(t, smtpPasswordSeed+"\n", 0o400)
	r := s.mustRun(t, "settings", "show")
	if want := "subscriptions: on\napi: on\napps: off\nmail: on (relay smtp.example.org:2525, starttls)\n"; !strings.Contains(r.stdout, want) {
		t.Errorf("settings show with an smtp section wrote %q, want it to hold %q", r.stdout, want)
	}
	if n := strings.Count(r.stdout+r.stderr, smtpPasswordSeed); n != 0 {
		t.Errorf("settings show wrote the password %d times", n)
	}

	// An IPv6 relay prints with its address in brackets, so that the port
	// reads apart from it.
	s.env["PISATI_SMTP_HOST"] = "2001:db8::25"
	r = s.mustRun(t, "settings", "show")
	if want := "mail: on (relay [2001:db8::25]:2525, starttls)\n"; !strings.Contains(r.stdout, want) {
		t.Errorf("settings show with an IPv6 relay wrote %q, want it to hold %q", r.stdout, want)
	}
}

// TestSettingsShowGopher: with a gopher section, show names the address
// readers use and the public contact; the standard port is left out of
// the address, and any other is shown.
func TestSettingsShowGopher(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	s.migrate(t)
	s.env["PISATI_GOPHER_LISTEN"] = ":7070"
	s.env["PISATI_GOPHER_HOST"] = "example.org"
	s.env["PISATI_GOPHER_PORT"] = "70"
	s.env["PISATI_GOPHER_CONTACT"] = "me@example.org"
	want := "gopher: on (gopher://example.org, contact me@example.org)\n"
	if r := s.mustRun(t, "settings", "show"); !strings.Contains(r.stdout, "\n"+want) {
		t.Errorf("settings show with a gopher section wrote %q, want it to hold %q", r.stdout, want)
	}
	s.env["PISATI_GOPHER_PORT"] = "7070"
	want = "gopher: on (gopher://example.org:7070, contact me@example.org)\n"
	if r := s.mustRun(t, "settings", "show"); !strings.Contains(r.stdout, "\n"+want) {
		t.Errorf("settings show with port 7070 wrote %q, want it to hold %q", r.stdout, want)
	}
}
