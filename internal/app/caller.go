// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/apitoken"
	"github.com/pisati-platform/pisati/internal/core/post"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// Caller is who calls a use case the website and the API share: a
// browser's Session, or a TokenCaller. Every other use case takes a
// Session, so a token cannot reach it.
//
//sumtype:decl
type Caller interface {
	caller()
}

func (Session) caller()     {}
func (TokenCaller) caller() {}

// TokenCaller is a call made with a personal or an app's token: its
// account, as the call's authentication read it, what the token may do and
// where, and the token's row ID, public ID and name, and, for one
// Tokens.Caller or CallerFor returned, the token as it read it, which
// Tokens.Info gives. The zero TokenCaller has no account: every use case
// refuses it, as it refuses the zero Session.
type TokenCaller struct {
	acct     account.Account
	grant    apitoken.Grant
	id       int64
	publicID account.PublicID
	name     apitoken.Name
	info     TokenInfo
	surface  TokenSurface
}

// newTokenCaller returns the TokenCaller of the token whose row ID is id,
// public ID publicID and name name, whose account acct is, as the call's
// authentication read it, and whose grant g is.
func newTokenCaller(acct account.Account, g apitoken.Grant, id int64, publicID account.PublicID, name apitoken.Name,
) TokenCaller {
	return TokenCaller{acct: acct, grant: g, id: id, publicID: publicID, name: name}
}

// Grant returns what the token may do, and on which blogs.
func (t TokenCaller) Grant() apitoken.Grant {
	return t.grant
}

// Account returns the token's account, as the call's authentication read
// it.
func (t TokenCaller) Account() account.Account {
	return t.acct
}

// writerAs returns the account of c, which writes, to do act. For a
// Session, act is not looked at: it is *UnauthenticatedError for the zero
// Session, and *ForbiddenError for a session that may do less than its
// account's role allows, as one that may only enrol. For a TokenCaller it
// is *UnauthenticatedError for the zero TokenCaller, and *ForbiddenError
// for a token without the scope act needs, decided from the token and act
// alone, before any blog is read.
func writerAs(c Caller, act apitoken.Action) (account.Account, error) {
	switch c := c.(type) {
	case Session:
		if _, ok := c.User(); !ok {
			return account.Account{}, &UnauthenticatedError{}
		}
		if c.Scope() != account.ScopeFull {
			return account.Account{}, &ForbiddenError{}
		}
		return c.Account(), nil
	case TokenCaller:
		if c.acct.ID <= 0 {
			return account.Account{}, &UnauthenticatedError{}
		}
		switch apitoken.May(c.grant, act, apitoken.AnyBlog{}) {
		case apitoken.Allowed:
			return c.acct, nil
		case apitoken.NoScope, apitoken.OutOfReach:
		}
		return account.Account{}, &ForbiddenError{}
	}
	return account.Account{}, fmt.Errorf("app was given the caller %T, which is none, %s", c, bug)
}

// reaches returns nil when c may do act on the blog whose row ID is blog,
// one its account owns: always for a Session, and for a TokenCaller when
// its grant reaches the blog. A blog the token does not reach is
// *NotFoundError, as a blog of another account is.
func reaches(c Caller, act apitoken.Action, blog int64) error {
	switch c := c.(type) {
	case Session:
		return nil
	case TokenCaller:
		switch apitoken.May(c.grant, act, apitoken.Blog{ID: blog}) {
		case apitoken.Allowed:
			return nil
		case apitoken.NoScope:
			return &ForbiddenError{}
		case apitoken.OutOfReach:
		}
		return &NotFoundError{}
	}
	return fmt.Errorf("app was given the caller %T, which is none, %s", c, bug)
}

// ownedBlogAs returns the row of the blog whose public ID is id when the
// account of c owns it and c may do act on it, through q: the one place a
// blog's ownership is checked, which every method that names a blog goes
// through. It returns writerAs's errors, before the blog is read; and
// *NotFoundError for a blog of another account, whatever the caller's
// role, for one a token does not reach, and for no blog at all, alike.
// blogOf reads the row as a blog.Blog.
func ownedBlogAs(ctx context.Context, q *storedb.Queries, c Caller, act apitoken.Action, id account.PublicID,
) (storedb.Blog, error) {
	acct, err := writerAs(c, act)
	if err != nil {
		return storedb.Blog{}, err
	}
	row, err := q.OwnedBlog(ctx, storedb.OwnedBlogParams{PublicID: id.String(), UserID: int64(acct.ID)})
	if errors.Is(err, sql.ErrNoRows) {
		return storedb.Blog{}, &NotFoundError{}
	}
	if err != nil {
		return storedb.Blog{}, fmt.Errorf("a blog cannot be read from the database: %w", err)
	}
	if err := reaches(c, act, row.ID); err != nil {
		return storedb.Blog{}, err
	}
	return row, nil
}

// ownedPostAs returns the post whose public ID is id, with its blog, when
// the account of c owns its blog and c may do act on that blog, through
// q, by ownedBlogAs's rule. It returns writerAs's errors, before the post
// is read; and *NotFoundError for a post of another account's blog, for
// one in a blog a token does not reach, and for no post, alike.
func ownedPostAs(ctx context.Context, q *storedb.Queries, c Caller, act apitoken.Action, id account.PublicID,
) (storedb.OwnedPostRow, error) {
	acct, err := writerAs(c, act)
	if err != nil {
		return storedb.OwnedPostRow{}, err
	}
	row, err := q.OwnedPost(ctx, storedb.OwnedPostParams{PublicID: id.String(), UserID: int64(acct.ID)})
	if errors.Is(err, sql.ErrNoRows) {
		return storedb.OwnedPostRow{}, &NotFoundError{}
	}
	if err != nil {
		return storedb.OwnedPostRow{}, fmt.Errorf("a post cannot be read from the database: %w", err)
	}
	// Check the kind in the same transaction as the change. A writer can
	// turn a post into a page after the client has read its address.
	if token, ok := c.(TokenCaller); ok && token.surface == SurfaceMicropub && row.Kind != post.KindPost.String() {
		return storedb.OwnedPostRow{}, &NotFoundError{}
	}
	if err := reaches(c, act, row.BlogID); err != nil {
		return storedb.OwnedPostRow{}, err
	}
	return row, nil
}

// saverAs returns the account of c, which writes, to do act with a save
// of the form e as h: writerAs's account and errors, and *ForbiddenError
// for a TokenCaller whose save is an autosave or names a blog for the
// post, a move, since a token does neither.
func saverAs(c Caller, act apitoken.Action, e Edit, h How) (account.Account, error) {
	acct, err := writerAs(c, act)
	if err != nil {
		return account.Account{}, err
	}
	if _, ok := c.(TokenCaller); ok && (h == HowAutosave || e.Blog != (account.PublicID{})) {
		return account.Account{}, &ForbiddenError{}
	}
	return acct, nil
}
