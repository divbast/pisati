// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/explain"
	"github.com/pisati-platform/pisati/internal/web"
)

// userCreateCmd is pisati user create.
type userCreateCmd struct {
	Username string `arg:"" help:"The new account's username."`
	Role     string `default:"user" help:"The new account's role: user, trusted, admin or owner. The role owner is given only while the site has no owner."`
}

// userResetCmd is pisati user reset.
type userResetCmd struct {
	Username string `arg:"" help:"The account's username."`
	Methods  bool   `help:"Reset every way the account signs in: its password, its authenticator app and recovery codes, its passkeys and its linked provider accounts. Without it, only the password is reset, and the account keeps its authenticator app and its passkeys."`
	Now      bool   `help:"Reset at once, rather than when the link is used: every session of the account ends, and the account can no longer sign in with what was reset. Use it when you think someone else can sign in to the account."`
}

// The operator's log records of the link commands, at info level, each
// with the account's public ID, never the link.
const (
	accountMadeWithLink = "account made with pisati user create, with a one-time link that sets it up"
	resetLinkMade       = "reset link made with pisati user reset; the account changes only once the link is used"
	resetAtOnce         = "sign-in reset at once with pisati user reset --now; the link sets it up again"
)

// parseNewUsername returns s, the username the command line gives a new
// account, as a Username, or an error that says why it cannot be one.
func parseNewUsername(s string) (account.Username, error) {
	u, err := account.ParseUsername(s)
	switch {
	case errors.Is(err, account.ErrUsernameLength):
		return account.Username{}, fmt.Errorf("%q cannot be a username: a username has 2 to 30 characters", s)
	case errors.Is(err, account.ErrUsernameForm):
		return account.Username{}, fmt.Errorf("%q cannot be a username: a username holds only the letters a to z, "+
			"digits and single hyphens, not at the start or end", s)
	case errors.Is(err, account.ErrUsernameReserved):
		return account.Username{}, fmt.Errorf("%s cannot be a username: Pisati keeps that name for itself. Choose another", s)
	case err != nil:
		return account.Username{}, err
	}
	return u, nil
}

// Run makes the account c names, with its role, and prints the one line
// with the link that sets it up.
func (c userCreateCmd) Run(ctx context.Context, h Host) error {
	return withAccounts(ctx, h, func(st *accountsState) error {
		u, err := parseNewUsername(c.Username)
		if err != nil {
			return err
		}
		r, err := account.ParseRole(c.Role)
		if err != nil {
			return fmt.Errorf("%q is not a role. Give user, trusted, admin or owner", c.Role)
		}
		a, link, err := st.accounts.CreateWithLink(ctx, app.ActorOperatorCLI, app.NewAccount{
			Username: u, Role: r, State: account.StateActive, Origin: app.OriginCLI,
		})
		if inv, ok := errors.AsType[*app.InvalidError](err); ok && inv.Field == app.FieldUsername && inv.Reason == app.Taken {
			return fmt.Errorf("the username %s is taken, or was used by an account that was deleted. Choose another", u)
		}
		switch {
		case errors.Is(err, app.ErrSingleHasAccount):
			return explain.New(err, "No account was made: site.mode is single, and the site has its one account.")
		case errors.Is(err, app.ErrOwnerExists):
			return fmt.Errorf("the site has an owner already, so %s cannot be made its owner. Make %s with another role. "+
				"Once it has set up how it signs in, pisati user transfer-owner %s makes it the owner", u, u, u)
		case err != nil:
			return err
		}
		st.log.InfoContext(ctx, accountMadeWithLink, "account", a.PublicID.String(), "role", r.String())
		_, err = fmt.Fprintf(h.Stdout, "Created the account %s (%s). Give this link to its user. It works once, until %s: %s\n",
			u, r, when(link.Expires), web.LinkURL(st.base, link.Token))
		return err
	})
}

// Run makes the link that resets how the account c names signs in, and
// prints the one line with it.
func (c userResetCmd) Run(ctx context.Context, h Host) error {
	return withAccounts(ctx, h, func(st *accountsState) error {
		u, err := parseUsernameArg(c.Username)
		if err != nil {
			return err
		}
		k := app.ResetPassword
		if c.Methods {
			k = app.ResetMethods
		}
		at := app.ResetWhenLinkUsed
		if c.Now {
			at = app.ResetAtOnce
		}
		a, link, err := st.accounts.Reset(ctx, app.ActorOperatorCLI, u, k, at)
		switch {
		case errors.Is(err, app.ErrResetSetsUpNothing):
			return fmt.Errorf("the password of %s cannot be reset alone, because password sign-in is off "+
				"(auth.password_sign_in) and %s still has a passkey or a link to the OIDC provider to sign in with, so "+
				"the link would set up nothing. Run pisati user reset %s --methods instead, which resets every way %s "+
				"signs in", u, u, u, u)
		case errors.Is(err, app.ErrResetNotSetUp):
			return fmt.Errorf("the account %s is not set up yet, so it has no password to reset. Run pisati user reset %s "+
				"--methods instead, which makes a new link to set it up", u, u)
		case errors.Is(err, app.ErrResetNoPassword):
			return fmt.Errorf("the password of %s cannot be reset alone, because %s has no password. Run pisati user "+
				"reset %s --methods instead, which resets every way %s signs in", u, u, u, u)
		case errors.Is(err, app.ErrResetNoSecondFactor):
			return fmt.Errorf("the password of %s cannot be reset alone, because %s has no authenticator app and no "+
				"passkey beside its password. Run pisati user reset %s --methods instead, which resets every way %s "+
				"signs in", u, u, u, u)
		case errors.Is(err, app.ErrResetTurnedOff):
			return fmt.Errorf("the account %s is turned off, so it could not use a reset link. Turn it on first, with "+
				"pisati user enable %s, then run this command again", u, u)
		case isNotFound(err):
			return notFound(u)
		case err != nil:
			return err
		}
		var made string
		switch {
		case c.Now && c.Methods:
			st.log.InfoContext(ctx, resetAtOnce, "account", a.PublicID.String(), "reset", k.String())
			made = fmt.Sprintf("Reset every way the account %s signs in at once, and made a link that sets them up again.", u)
		case c.Now:
			st.log.InfoContext(ctx, resetAtOnce, "account", a.PublicID.String(), "reset", k.String())
			made = fmt.Sprintf("Reset the password of the account %s at once, and made a link that sets a new one.", u)
		case c.Methods:
			st.log.InfoContext(ctx, resetLinkMade, "account", a.PublicID.String(), "reset", k.String())
			made = fmt.Sprintf("Made a link that resets every way the account %s signs in.", u)
		default:
			st.log.InfoContext(ctx, resetLinkMade, "account", a.PublicID.String(), "reset", k.String())
			made = fmt.Sprintf("Made a link that resets the password of the account %s.", u)
		}
		_, err = fmt.Fprintf(h.Stdout, "%s Give this link to its user. It works once, until %s: %s\n", made,
			when(link.Expires), web.LinkURL(st.base, link.Token))
		return err
	})
}
