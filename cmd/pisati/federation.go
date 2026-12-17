// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/federation"
	"github.com/divbast/pisati/internal/explain"
)

// federationCmd is pisati federation.
type federationCmd struct {
	Block     federationBlockCmd     `cmd:"" help:"Block a server and every server under its domain: remove its followers, and its likes and boosts, and refuse what it sends."`
	Unblock   federationUnblockCmd   `cmd:"" help:"Take a domain off the block list."`
	Allow     federationAllowCmd     `cmd:"" help:"Put a domain on the allow-list, which federation-mode allow-list uses."`
	Disallow  federationDisallowCmd  `cmd:"" help:"Take a domain off the allow-list."`
	List      federationListCmd      `cmd:"" help:"Show both lists: the blocked domains and the allowed ones."`
	Status    federationStatusCmd    `cmd:"" help:"Show whether federation is on, how many blogs are on the fediverse, how many followers they have, and the servers that deliveries to are failing."`
	RotateKey federationRotateKeyCmd `cmd:"" name:"rotate-key" help:"Give a blog, or the site, a new key."`
}

// domainArgument is the argument of the commands that name a domain.
type domainArgument struct {
	Domain string `arg:"" help:"The server's domain, such as example.social: no scheme, port, path or spaces. It covers every server under it."`
}

// federationBlockCmd is pisati federation block.
type federationBlockCmd struct{ domainArgument }

// federationUnblockCmd is pisati federation unblock.
type federationUnblockCmd struct{ domainArgument }

// federationAllowCmd is pisati federation allow.
type federationAllowCmd struct{ domainArgument }

// federationDisallowCmd is pisati federation disallow.
type federationDisallowCmd struct{ domainArgument }

// federationListCmd is pisati federation list.
type federationListCmd struct{}

// federationStatusCmd is pisati federation status.
type federationStatusCmd struct{}

// federationRotateKeyCmd is pisati federation rotate-key.
type federationRotateKeyCmd struct {
	Target string `arg:"" help:"The name of the blog, or site for the site's own key."`
}

// The records the commands log, with the domain they changed.
const (
	serverBlocked   = "a server was blocked with pisati federation block"
	serverUnblocked = "a server was unblocked with pisati federation unblock"
	serverAllowed   = "a server was allowed with pisati federation allow"
	serverDisallow  = "a server was taken off the allow-list with pisati federation disallow"
	keyRotated      = "a fediverse key was replaced with pisati federation rotate-key"
)

// The records, each a function so that its message stays a constant: a
// change that opens the site more to a server is a warning, and one that
// closes it at info level.
func recordUnblocked(ctx context.Context, log *slog.Logger, d federation.Domain, changed bool) {
	log.WarnContext(ctx, serverUnblocked, "domain", d.String(), "changed", changed)
}

func recordAllowed(ctx context.Context, log *slog.Logger, d federation.Domain, changed bool) {
	log.WarnContext(ctx, serverAllowed, "domain", d.String(), "changed", changed)
}

func recordDisallowed(ctx context.Context, log *slog.Logger, d federation.Domain, changed bool) {
	log.InfoContext(ctx, serverDisallow, "domain", d.String(), "changed", changed)
}

// The lines the commands tell the operator, as the approved table words
// them.
const (
	blockedLine   = "%s is blocked, with every server under it. Its %d follower(s), and its likes and boosts, were removed.\n"
	unblockedLine = "%s is no longer blocked.\n"
	allowedLine   = "%s is on the allow-list. It is used while federation-mode is allow-list.\n"
	disallowLine  = "%s is off the allow-list.\n"
	badDomain     = "Type a domain such as example.social: no scheme, port, path or spaces."
	listsFull     = "The two lists hold 10,000 domains together. Remove one first."
	siteKeyLine   = "The site's key is new. Servers fetch it again when they next check a signature.\n"
	blogKeyLine   = "The blog %s has a new key. Its followers' servers are being told.\n"
	noKeyLine     = "No key was changed: %s is not a blog that is on the fediverse."
	noSiteKeyLine = "No key was changed: the site's address (server.base_url, PISATI_SERVER_BASE_URL) must be https, " +
		"with a host name and no port. Other servers find blogs as name@host."
)

// domainOf returns the domain the command line gives, or the line that
// says what to give.
func (a domainArgument) domainOf() (federation.Domain, error) {
	d, err := federation.ParseDomain(a.Domain)
	if err != nil {
		return federation.Domain{}, explain.New(err, "%s", badDomain)
	}
	return d, nil
}

// fullRefusal returns the line a full list is refused with, in place of
// err when it is that refusal.
func fullRefusal(err error) error {
	if errors.Is(err, app.ErrListFull) {
		return explain.New(err, "%s", listsFull)
	}
	return err
}

// Run blocks the domain, which removes the followers, likes and boosts of
// every server under it in one transaction, says how many followers went,
// and logs the same at info level: a block closes the site to a server.
func (c federationBlockCmd) Run(ctx context.Context, h Host) error {
	d, err := c.domainOf()
	if err != nil {
		return err
	}
	return withAccounts(ctx, h, func(st *accountsState) error {
		removed, err := st.fed.Block(ctx, app.ByOperator{}, d)
		if err != nil {
			return fullRefusal(err)
		}
		st.log.InfoContext(ctx, serverBlocked, "domain", d.String(), "followers", removed)
		_, err = fmt.Fprintf(h.Stdout, blockedLine, d, removed)
		return err
	})
}

// Run takes the domain off the block list, and logs it as a warning, as
// it opens the site to the server again; it says the same when the domain
// was not blocked.
func (c federationUnblockCmd) Run(ctx context.Context, h Host) error {
	return changeList(ctx, h, c.domainArgument, listChangeOf{
		change: (*app.Federation).Unblock, record: recordUnblocked, line: unblockedLine,
	})
}

// Run puts the domain on the allow-list, and logs it as a warning, as in
// allow-list mode it opens the site to the server.
func (c federationAllowCmd) Run(ctx context.Context, h Host) error {
	return changeList(ctx, h, c.domainArgument, listChangeOf{
		change: (*app.Federation).Allow, record: recordAllowed, line: allowedLine,
	})
}

// Run takes the domain off the allow-list.
func (c federationDisallowCmd) Run(ctx context.Context, h Host) error {
	return changeList(ctx, h, c.domainArgument, listChangeOf{
		change: (*app.Federation).Disallow, record: recordDisallowed, line: disallowLine,
	})
}

// listChangeOf is one of the commands that change a list: the use case,
// the record it logs, and the line it says.
type listChangeOf struct {
	change func(*app.Federation, context.Context, app.Changer, federation.Domain) (bool, error)
	record func(context.Context, *slog.Logger, federation.Domain, bool)
	line   string
}

// changeList runs the list change lc for the domain a gives. It logs the
// domain and whether the list changed, and says its line either way: the
// domain is where the operator wanted it.
func changeList(ctx context.Context, h Host, a domainArgument, lc listChangeOf) error {
	d, err := a.domainOf()
	if err != nil {
		return err
	}
	return withAccounts(ctx, h, func(st *accountsState) error {
		changed, err := lc.change(st.fed, ctx, app.ByOperator{}, d)
		if err != nil {
			return fullRefusal(err)
		}
		lc.record(ctx, st.log, d, changed)
		_, err = fmt.Fprintf(h.Stdout, lc.line, d)
		return err
	})
}

// Run writes the block list, then the allow-list, each as a heading and
// then its domains in order, one a line, indented.
func (federationListCmd) Run(ctx context.Context, h Host) error {
	return withAccounts(ctx, h, func(st *accountsState) error {
		blocked, allowed, err := st.fed.Listed(ctx)
		if err != nil {
			return err
		}
		if err := writeDomains(h.Stdout, "blocked", blocked); err != nil {
			return err
		}
		return writeDomains(h.Stdout, "allowed", allowed)
	})
}

// writeDomains writes the heading for a list and its domains, one a line.
func writeDomains(w io.Writer, heading string, domains []federation.Domain) error {
	if _, err := fmt.Fprintf(w, "%s: %d\n", heading, len(domains)); err != nil {
		return err
	}
	for _, d := range domains {
		if _, err := fmt.Fprintf(w, "  %s\n", d); err != nil {
			return err
		}
	}
	return nil
}

// Run writes the federation settings as pisati settings show does, then
// how many blogs are on the fediverse and how many followers they have,
// and each server whose deliveries are failing, with how long.
func (federationStatusCmd) Run(ctx context.Context, h Host) error {
	return withAccounts(ctx, h, func(st *accountsState) error {
		s, err := st.fed.Status(ctx)
		if err != nil {
			return err
		}
		values, err := st.settings.Values(ctx)
		if err != nil {
			return err
		}
		for _, key := range app.SiteKeys() {
			if key.Part != app.PartFederation {
				continue
			}
			if _, err := fmt.Fprintf(h.Stdout, "%s: %s\n", key.Name, values[key.Name]); err != nil {
				return err
			}
		}
		if _, err := fmt.Fprintf(h.Stdout, "blogs on the fediverse: %d\nfollowers: %d\nfollower servers: %d\n"+
			"blocked domains: %d\nallowed domains: %d\nservers failing: %d\n", s.Blogs, s.Followers, s.FollowerServers,
			s.Blocked, s.Allowed, s.FailingTotal); err != nil {
			return err
		}
		now := h.Clock()
		for _, f := range s.Failing {
			if _, err := fmt.Fprintf(h.Stdout, "  %s, for %s\n", f.Host, howLong(now.Sub(f.Since))); err != nil {
				return err
			}
		}
		return nil
	})
}

// howLong writes d as whole days, hours or minutes, the largest that is
// at least one, or "less than a minute".
func howLong(d time.Duration) string {
	switch {
	case d >= 24*time.Hour:
		return plural(int(d/(24*time.Hour)), "day")
	case d >= time.Hour:
		return plural(int(d/time.Hour), "hour")
	case d >= time.Minute:
		return plural(int(d/time.Minute), "minute")
	}
	return "less than a minute"
}

// plural writes n of the unit, with an s unless n is 1.
func plural(n int, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return fmt.Sprintf("%d %ss", n, unit)
}

// Run gives the site, or the blog named, a new key, and logs it. A name
// that is no blog, or a blog that is not on the fediverse, changes no
// key, and says so. On a database no pisati serve has used, no key
// changes, as serveFirstLine says.
func (c federationRotateKeyCmd) Run(ctx context.Context, h Host) error {
	return withQueueingAccounts(ctx, h, func(st *accountsState) error {
		if c.Target == siteTarget {
			if err := st.fed.RotateSiteKey(ctx); err != nil {
				if errors.Is(err, federation.ErrOrigin) {
					return explain.New(err, "%s", noSiteKeyLine)
				}
				return err
			}
			st.log.InfoContext(ctx, keyRotated, "actor", siteTarget)
			_, err := fmt.Fprint(h.Stdout, siteKeyLine)
			return err
		}
		refused := explain.New(app.ErrNotOnFediverse, noKeyLine, app.CutRefused(c.Target))
		b, ok, err := st.fed.BlogNamed(ctx, c.Target)
		if err != nil {
			return err
		}
		if !ok {
			return refused
		}
		if err := st.fed.RotateKey(ctx, st.jobs, b.ID); err != nil {
			if errors.Is(err, app.ErrNotOnFediverse) || errors.Is(err, federation.ErrOrigin) {
				return refused
			}
			return err
		}
		st.log.InfoContext(ctx, keyRotated, "actor", b.Public.String())
		_, err = fmt.Fprintf(h.Stdout, blogKeyLine, c.Target)
		return err
	})
}

// siteTarget is what rotate-key takes for the site's own key: no blog is
// named it, as the name is reserved.
const siteTarget = "site"
