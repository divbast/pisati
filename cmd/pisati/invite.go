// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/explain"
	"github.com/pisati-platform/pisati/internal/web"
)

// inviteCmd is pisati invite.
type inviteCmd struct {
	Create inviteCreateCmd `cmd:"" help:"Make an invite, and print its link, for you to give to the people it is for. Each use of the link makes one account, whatever the sign-up mode is, until the invite has made as many accounts as --uses says, or until it expires."`
	List   inviteListCmd   `cmd:"" help:"List every invite, the newest first, whoever made it: each one's ID, the account that made it, or the operator, how many accounts it has made and can make, and until when it works."`
	Revoke inviteRevokeCmd `cmd:"" help:"Withdraw an invite, whoever made it, by the ID that pisati invite list shows, so that its link no longer works. The accounts it made are kept."`
}

// inviteCreateCmd is pisati invite create.
type inviteCreateCmd struct {
	Uses    int    `default:"1" help:"How many accounts the invite can make: 1 to 100."`
	Expires string `default:"7d" help:"How long the invite works: 1d, 7d or 30d."`
}

// inviteListCmd is pisati invite list.
type inviteListCmd struct{}

// inviteRevokeCmd is pisati invite revoke.
type inviteRevokeCmd struct {
	ID string `arg:"" help:"The invite's ID, as pisati invite list shows it."`
}

// The operator's log records of the invite commands, at info level, each
// with the invite's public ID, never its link.
const (
	inviteMadeByCLI      = "invite made with pisati invite create"
	inviteWithdrawnByCLI = "invite withdrawn with pisati invite revoke"
)

// accountsCount is n accounts, as the invite commands count them.
func accountsCount(n int) string {
	if n == 1 {
		return "1 account"
	}
	return fmt.Sprintf("%d accounts", n)
}

// Run makes the invite c describes, and prints the one line with its link.
func (c inviteCreateCmd) Run(ctx context.Context, h Host) error {
	return withAccounts(ctx, h, func(st *accountsState) error {
		expiry, ok := app.ParseInviteExpiry(c.Expires)
		if !ok {
			return fmt.Errorf("--expires is %q, but an invite works for 1d, 7d or 30d: one day, 7 days or 30 days. Give "+
				"one of those", c.Expires)
		}
		inv, tok, err := st.invites.Make(ctx, &app.MakerOperator{}, app.InviteSpec{Expiry: expiry, Uses: c.Uses})
		if errors.Is(err, app.ErrSingleMode) {
			return explain.New(err, "No invite was made: site.mode is single, so the site has one account.")
		}
		if inv, ok := errors.AsType[*app.InvalidError](err); ok && inv.Field == app.FieldUses {
			return fmt.Errorf("--uses is %d, but an invite can make 1 to %d accounts. Give a number from 1 to %d", c.Uses,
				app.MaxInviteUses, app.MaxInviteUses)
		}
		if err != nil {
			return err
		}
		st.log.InfoContext(ctx, inviteMadeByCLI, "invite", inv.ID.String(), "uses", inv.MaxUses)
		who := "the person it is for"
		if inv.MaxUses > 1 {
			who = "the people it is for. Each use makes one account"
		}
		_, err = fmt.Fprintf(h.Stdout, "Made an invite for %s. Give this link to %s. It works until %s: %s\n",
			accountsCount(inv.MaxUses), who, when(inv.Expires), web.InviteURL(st.base, tok))
		return err
	})
}

// Run lists every invite, one a line, under a line that names the
// columns, as it reads them: the account that made each one, by its
// username, or the operator, who made it with pisati invite create.
func (inviteListCmd) Run(ctx context.Context, h Host) error {
	return withAccounts(ctx, h, func(st *accountsState) error {
		listed := 0
		err := st.invites.List(ctx, &app.MakerOperator{}, func(i app.Invite) error {
			if listed == 0 {
				if _, err := io.WriteString(h.Stdout, inviteLine("ID", "Made by", "Accounts made", "Works until")); err != nil {
					return err
				}
			}
			listed++
			until := when(i.Expires)
			if i.Ended {
				until = "no longer works"
			}
			by := "the operator"
			if i.Maker != (account.Username{}) {
				by = i.Maker.String()
			}
			_, err := io.WriteString(h.Stdout, inviteLine(i.ID.String(), by, fmt.Sprintf("%d of %d", i.Uses, i.MaxUses), until))
			return err
		})
		if err != nil || listed > 0 {
			return err
		}
		_, err = io.WriteString(h.Stdout, "There are no invites.\n")
		return err
	})
}

// inviteLine returns one line of pisati invite list: the ID, its maker
// and the count, each padded to the widest its column can be, the
// count's as wide as its heading, and when it ends.
func inviteLine(id, by, made, until string) string {
	const idWidth, madeWidth = 26, len("Accounts made")
	return fmt.Sprintf("%-*s  %-*s  %-*s  %s\n", idWidth, id, account.MaxUsernameChars, by, madeWidth, made, until)
}

// Run withdraws the invite c names.
func (c inviteRevokeCmd) Run(ctx context.Context, h Host) error {
	return withAccounts(ctx, h, func(st *accountsState) error {
		id, ok := account.ParsePublicID(c.ID)
		if !ok {
			return fmt.Errorf("%q is not an invite's ID: an ID has 26 letters and digits, as pisati invite list shows it",
				c.ID)
		}
		err := st.invites.Revoke(ctx, &app.MakerOperator{}, id)
		switch {
		case isNotFound(err):
			return fmt.Errorf("there is no invite with the ID %s. Run pisati invite list to see every invite", id)
		case err != nil:
			return err
		}
		st.log.InfoContext(ctx, inviteWithdrawnByCLI, "invite", id.String())
		_, err = fmt.Fprintf(h.Stdout, "The invite %s no longer works. The accounts it made are kept.\n", id)
		return err
	})
}
