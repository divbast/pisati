// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/address"
	"github.com/pisati-platform/pisati/internal/core/auth"
	"github.com/pisati-platform/pisati/internal/core/search"
	"github.com/pisati-platform/pisati/internal/mailkit"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/store/storedb"
)

// AccountsFound and BlogsFound are how many accounts and blogs a search
// of them returns at most.
const (
	// AccountsFound is the most accounts a search by name or address
	// returns.
	AccountsFound = 50
	// BlogsFound is the most blogs a search by name or title returns.
	BlogsFound = 50
)

// AdminSearchDeps is what NewAdminSearch builds AdminSearch from: Panel,
// which lets an admin in and reads the panel's rows; and Search, whose
// pages of results and snippets the search of posts shares, each
// required; and Keys, which look an address up, the zero MailKeys for a
// site that sends no mail, which has no address to find.
type AdminSearchDeps struct {
	Panel  *Panel
	Search *Search
	Keys   MailKeys
}

// AdminSearch is the admins' search of accounts, blogs and posts. Each
// method lets in only an admin, as Panel.Enter does, before it reads
// anything, and finds only what any reader could read: published posts
// and pages of public, unlisted and password blogs, whatever the blog's
// standing and its writer's state, with the snippet of the public
// version, and of a private blog its name alone. Nothing of what was
// searched for is logged. It is safe for concurrent use.
type AdminSearch struct {
	panel  *Panel
	search *Search
	keys   MailKeys
}

// NewAdminSearch returns the AdminSearch d describes, or an error naming
// each of d's fields that is missing.
func NewAdminSearch(d AdminSearchDeps) (*AdminSearch, error) {
	if err := missingDeps("app.NewAdminSearch", "AdminSearchDeps",
		depNeed{"Panel", "a panel that NewPanel returned", d.Panel.Made() != nil},
		depNeed{"Search", "a search that NewSearch returned", d.Search.Made() != nil},
	); err != nil {
		return nil, err
	}
	return &AdminSearch{panel: d.Panel, search: d.Search, keys: d.Keys}, nil
}

// Made returns nil for an AdminSearch that NewAdminSearch made, and an
// error for any other, the zero AdminSearch and a nil one among them.
func (a *AdminSearch) Made() error {
	if a == nil || a.panel == nil {
		return errors.New("app.AdminSearch was used without app.NewAdminSearch, " + bug)
	}
	return nil
}

// Accounts returns the AccountsFound accounts, in the order of their
// usernames, whose usernames hold text, whatever its case; or, when text
// holds an "@", the one account whose confirmed address is the whole of
// text. Part of an address finds nothing. Text of more than
// search.MaxQueryRunes characters is search.ErrQueryTooLong, as the
// web's search refuses it; text of spaces alone finds nothing. A
// single-user site has no accounts to search: a *NotFoundError.
func (a *AdminSearch) Accounts(ctx context.Context, s Session, text string) ([]AccountRow, error) {
	if err := a.Made(); err != nil {
		return nil, err
	}
	var out []AccountRow
	err := a.readText(ctx, s, text, func(q *storedb.Queries, text string) error {
		var rows []storedb.SearchAccountsByNameRow
		if strings.Contains(text, "@") {
			one, err := a.byAddress(ctx, q, text)
			if err != nil {
				return err
			}
			rows = one
		} else {
			var err error
			rows, err = q.SearchAccountsByName(ctx, storedb.SearchAccountsByNameParams{
				Pattern: likeAround(text), Batch: AccountsFound,
			})
			if err != nil {
				return fmt.Errorf("the accounts cannot be searched in the database: %w", err)
			}
		}
		out = make([]AccountRow, 0, len(rows))
		for _, r := range rows {
			row, err := accountRowOf(storedb.PanelAccountsRow(r))
			if err != nil {
				return err
			}
			out = append(out, row)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// byAddress returns the account whose confirmed address is text, as a
// slice of none or one; an address that cannot be one finds none.
func (a *AdminSearch) byAddress(ctx context.Context, q *storedb.Queries, text string) ([]storedb.SearchAccountsByNameRow, error) {
	if a.keys.lookup == nil {
		return nil, nil
	}
	addr, err := mailkit.ParseAddress(text)
	if err != nil {
		return nil, nil //nolint:nilerr // text that is no address names no account
	}
	row, err := q.SearchAccountByAddress(ctx, a.keys.AddressLookup(addr))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("an account cannot be searched for by address in the database: %w", err)
	}
	return []storedb.SearchAccountsByNameRow{storedb.SearchAccountsByNameRow(row)}, nil
}

// Blogs returns the BlogsFound blogs, in the order of their names, whose
// names hold text, or, for a blog that is not private, whose titles do,
// whatever the case. A private blog is found by its name alone, and its
// row holds no title. The limits on text are those of Accounts.
func (a *AdminSearch) Blogs(ctx context.Context, s Session, text string) ([]AdminBlogRow, error) {
	if err := a.Made(); err != nil {
		return nil, err
	}
	var out []AdminBlogRow
	err := a.readText(ctx, s, text, func(q *storedb.Queries, text string) error {
		rows, err := q.SearchBlogsByName(ctx, storedb.SearchBlogsByNameParams{Pattern: likeAround(text), Batch: BlogsFound})
		if err != nil {
			return fmt.Errorf("the blogs cannot be searched in the database: %w", err)
		}
		out = make([]AdminBlogRow, 0, len(rows))
		for _, r := range rows {
			row, err := adminBlogRowOf(storedb.PanelBlogsRow(r))
			if err != nil {
				return err
			}
			out = append(out, row)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// Posts returns the page p of the results of q among the published
// posts and pages of every public, unlisted and password blog, whatever
// its standing and its writer's state, by the same ranking, page size
// and limit as the site's search. Each hit's title and snippet are those
// of the public version. It answers ErrSearchSlow past SearchLimit.
func (a *AdminSearch) Posts(ctx context.Context, s Session, q search.Query, p address.PageNumber) (Results, error) {
	if err := a.Made(); err != nil {
		return Results{}, err
	}
	limit, cancel := context.WithTimeoutCause(ctx, SearchLimit, ErrSearchSlow)
	defer cancel()
	var res Results
	err := a.panel.db.InReadSQLTx(limit, func(tx *sql.Tx, dbq *storedb.Queries) error {
		if _, _, err := panelAdmin(limit, dbq, s, a.panel.clock()); err != nil {
			return err
		}
		res = Results{Query: q}
		searches := store.SearchesIn(tx)
		hits, err := a.search.page(p)(limit, q, &res, searches.SearchWordsAdmin, searches.SearchSubstringsAdmin)
		if err != nil {
			return err
		}
		res.Hits, err = a.search.hitsOf(limit, dbq, searches, q, audiencePublic, hits)
		return err
	})
	if err != nil {
		return Results{}, searchError(ctx, limit, err)
	}
	return res, nil
}

// readText runs fn, once the admin s is let in, with text trimmed, under
// SearchLimit, on a multi-user site. The text is checked only after the
// admin is, so that who is no admin learns nothing of it. Blank text runs
// nothing.
func (a *AdminSearch) readText(ctx context.Context, s Session, text string,
	fn func(q *storedb.Queries, text string) error,
) error {
	limit, cancel := context.WithTimeoutCause(ctx, SearchLimit, ErrSearchSlow)
	defer cancel()
	err := a.panel.readMulti(limit, s, func(q *storedb.Queries, _ auth.UserID, _ account.Role) error {
		text, err := searchText(text)
		if err != nil || text == "" {
			return err
		}
		return fn(q, text)
	})
	if err != nil {
		return searchError(ctx, limit, err)
	}
	return nil
}

// searchText returns text trimmed, or search.ErrQueryTooLong when it is
// of more than search.MaxQueryRunes characters.
func searchText(text string) (string, error) {
	text = strings.TrimSpace(text)
	if utf8.RuneCountInString(text) > search.MaxQueryRunes {
		return "", search.ErrQueryTooLong
	}
	return text, nil
}

// likeAround returns the LIKE pattern that matches the text part, its %,
// _ and backslash taken as they are, anywhere in a value: a backslash
// goes before each of those, which the queries name as LIKE's escape.
func likeAround(part string) string {
	return "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(part) + "%"
}
