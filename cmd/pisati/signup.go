// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"

	"github.com/pisati-platform/pisati/internal/app"
	"github.com/pisati-platform/pisati/internal/core/account"
)

// signupCmd is pisati signup.
type signupCmd struct {
	List    signupListCmd    `cmd:"" help:"List the applications waiting for approval, the oldest first: each applicant's username, when it applied, and what it wrote. An applicant that has not finished setting up how it signs in is not listed yet."`
	Approve signupApproveCmd `cmd:"" help:"Approve an application: the account becomes active, and can sign in."`
	Decline signupDeclineCmd `cmd:"" help:"Decline an application: the account is deleted at once, with everything in it, and its username is free again."`
}

// signupListCmd is pisati signup list.
type signupListCmd struct{}

// signupApproveCmd is pisati signup approve.
type signupApproveCmd struct {
	Username string `arg:"" help:"The applicant's username."`
}

// signupDeclineCmd is pisati signup decline.
type signupDeclineCmd struct {
	Username string `arg:"" help:"The applicant's username."`
}

// The operator's log records of the application commands, at info level,
// each with the account's public ID.
const (
	applicationApproved = "application approved with pisati signup approve"
	applicationDeclined = "application declined with pisati signup decline; its account is deleted"
)

// Run lists the applications waiting, one a line, under a line that names
// the columns, as it reads them. A note is written in double quotes, its
// line breaks and any other character a terminal would act on written as
// Go writes them in a string, so that what an applicant wrote changes
// nothing of what the terminal shows.
func (signupListCmd) Run(ctx context.Context, h Host) error {
	return withAccounts(ctx, h, func(st *accountsState) error {
		listed := 0
		err := st.signups.List(ctx, func(a app.Application) error {
			if listed == 0 {
				if _, err := io.WriteString(h.Stdout, applicationLine("Username", "Applied", "Note")); err != nil {
					return err
				}
			}
			listed++
			_, err := io.WriteString(h.Stdout, applicationLine(a.Username.String(), when(a.Applied),
				strconv.Quote(a.Note.String())))
			return err
		})
		if err != nil || listed > 0 {
			return err
		}
		_, err = io.WriteString(h.Stdout, "There are no applications waiting.\n")
		return err
	})
}

// widestTime is the widest a time is as the commands write it: the
// longest month's name, with a day and an hour of two digits.
const widestTime = "30 September 2026, 23:59 UTC"

// applicationLine returns one line of pisati signup list: the username
// and the time, each padded to the widest its column can be, and the note.
func applicationLine(username, applied, note string) string {
	return fmt.Sprintf("%-*s  %-*s  %s\n", account.MaxUsernameChars, username, len(widestTime), applied, note)
}

// noApplication is the error for the account u, which has no application
// waiting.
func noApplication(u account.Username) error {
	return fmt.Errorf("the account %s has no application waiting for approval: it is not pending, or has not finished "+
		"setting up how it signs in. Run pisati signup list to see the applications", u)
}

// Run approves the application c names.
func (c signupApproveCmd) Run(ctx context.Context, h Host) error {
	return withAccounts(ctx, h, func(st *accountsState) error {
		a, err := st.lookup(ctx, c.Username)
		if err != nil {
			return err
		}
		err = st.signups.Approve(ctx, app.ByOperator{}, a.Username)
		switch {
		case errors.Is(err, app.ErrNoApplication):
			return noApplication(a.Username)
		case isNotFound(err):
			return notFound(a.Username)
		case err != nil:
			return err
		}
		st.log.InfoContext(ctx, applicationApproved, "account", a.PublicID.String())
		_, err = fmt.Fprintf(h.Stdout, "The application of %s is approved. The account is active, and can sign in.\n",
			a.Username)
		return err
	})
}

// Run declines the application c names.
func (c signupDeclineCmd) Run(ctx context.Context, h Host) error {
	return withAccounts(ctx, h, func(st *accountsState) error {
		a, err := st.lookup(ctx, c.Username)
		if err != nil {
			return err
		}
		err = st.signups.Decline(ctx, app.ByOperator{}, a.Username)
		switch {
		case errors.Is(err, app.ErrNoApplication):
			return noApplication(a.Username)
		case isNotFound(err):
			return notFound(a.Username)
		case err != nil:
			return err
		}
		st.log.InfoContext(ctx, applicationDeclined, "account", a.PublicID.String())
		_, err = fmt.Fprintf(h.Stdout, "The application of %s is declined. The account is deleted, and its username is "+
			"free again.\n", a.Username)
		return err
	})
}
