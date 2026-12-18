// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package web

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/admin"
	"github.com/divbast/pisati/internal/web/msg"
)

// The queries of the accounts list: the role and the state it is narrowed
// to, and the username the page starts after.
const (
	roleQuery  = "role"
	stateQuery = "state"
	afterQuery = "after"
)

// accountsView is what a page of the accounts list shows: its filter, as
// the page was asked for; its accounts; the path of the next page, "" for
// none; and whether it links to the page that moves the site's ownership,
// as it does for the owner.
type accountsView struct {
	filter   app.AccountFilter
	accounts []app.AccountRow
	next     string
	owner    bool
}

// adminAccountsPage serves a page of the accounts, app.AccountsShown at a
// time, in the order of their usernames, narrowed by the role and the
// state its query names, each linked to its page. A role, state or
// username that is none is 400.
func (s *Site) adminAccountsPage(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var f app.AccountFilter
	var err error
	if v := q.Get(roleQuery); v != "" {
		if f.Role, err = account.ParseRole(v); err != nil {
			s.WriteError(w, r, &app.InvalidError{Field: app.FieldRole, Reason: app.Malformed})
			return
		}
	}
	if v := q.Get(stateQuery); v != "" {
		if f.State, err = account.ParseState(v); err != nil {
			s.WriteError(w, r, &app.InvalidError{Field: stateQuery, Reason: app.Malformed})
			return
		}
	}
	after := ""
	if v := q.Get(afterQuery); v != "" {
		u, err := account.ParseUsername(v)
		if err != nil {
			s.WriteError(w, r, &app.InvalidError{Field: app.FieldUsername, Reason: app.Malformed})
			return
		}
		after = u.String()
	}
	o, ok := s.adminOverview(w, r)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	rows, err := s.panel.Accounts(r.Context(), sess, f, after)
	if err != nil {
		s.adminFailed(w, r, err)
		return
	}
	v := accountsView{filter: f, accounts: rows, owner: sess.Account().Role == account.RoleOwner}
	if len(rows) == app.AccountsShown {
		next := url.Values{afterQuery: {rows[len(rows)-1].Username.String()}}
		if f.Role != 0 {
			next.Set(roleQuery, f.Role.String())
		}
		if f.State != 0 {
			next.Set(stateQuery, f.State.String())
		}
		v.next = adminAccountsPath + "?" + next.Encode()
	}
	l := msg.English
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.renderAdmin(w, r, msg.AdminAccounts(l), adminAccountsPath, o, accountsContent(l, v))
}

// adminAccountView is what an account's page in the panel shows: the
// account, as app.Panel.Account reads it; the roles its form offers, none
// when the admin may change none; and the name of the site's OIDC
// provider, "" for none.
type adminAccountView struct {
	a        app.AccountView
	roles    []account.Role
	provider string
}

// may reports whether the admin may do act on the account.
func (v adminAccountView) may(act admin.Act) bool { return slices.Contains(v.a.May, act) }

// adminAccountPage serves the page of the account the path names: what
// it is, its blogs, with counts alone of what an admin may not read, and
// the forms of the changes the admin may make to it, as app.Panel.Account
// lists them. No account of that name is 404.
func (s *Site) adminAccountPage(w http.ResponseWriter, r *http.Request) {
	u, ok := usernameIn(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	o, ok := s.adminOverview(w, r)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	a, err := s.panel.Account(r.Context(), sess, u)
	if err != nil {
		s.adminFailed(w, r, err)
		return
	}
	v := adminAccountView{a: a, roles: rolesOffered(a)}
	if s.oidc.Offered() {
		v.provider = s.oidc.Name()
	}
	l := msg.English
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.renderAdmin(w, r, a.Username.String(), adminAccountsPath, o, adminAccountContent(l, v))
}

// rolesOffered returns the roles the role form of a's page offers, from
// the fewest rights: user, trusted and admin, while the admin may make
// or remove an admin; user and trusted, while it may only move an
// account between those; else none. The owner's role moves only with
// the ownership.
func rolesOffered(a app.AccountView) []account.Role {
	switch {
	case slices.Contains(a.May, admin.ActAdmins):
		return []account.Role{account.RoleUser, account.RoleTrusted, account.RoleAdmin}
	case slices.Contains(a.May, admin.ActTrust):
		return []account.Role{account.RoleUser, account.RoleTrusted}
	}
	return nil
}

// adminSetRole answers the form that gives the account the path names
// the role it posts, and sends the browser back to its page. A role that
// is none is 400.
func (s *Site) adminSetRole(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, app.FieldRole)
	if !ok {
		return
	}
	u, ok := usernameIn(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	role, err := account.ParseRole(form.Get(string(app.FieldRole)))
	if err != nil {
		s.WriteError(w, r, &app.InvalidError{Field: app.FieldRole, Reason: app.Malformed})
		return
	}
	sess, _ := SessionFrom(r.Context())
	if err := s.accounts.SetRole(r.Context(), app.ByAdmin{Session: sess}, u, role); err != nil {
		s.adminFailed(w, r, err)
		return
	}
	redirectDone(w, adminAccountPath(u), doneRole)
}

// adminAccountAct returns the handler of a form of an account's page that
// does what act does to the account the path names, and sends the
// browser back to its page, saying done.
func (s *Site) adminAccountAct(act func(context.Context, app.Changer, account.Username) error,
	done adminDone,
) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := s.readForm(w, r); !ok {
			return
		}
		u, ok := usernameIn(r)
		if !ok {
			s.notFound(w, r)
			return
		}
		sess, _ := SessionFrom(r.Context())
		if err := act(r.Context(), app.ByAdmin{Session: sess}, u); err != nil {
			s.adminFailed(w, r, err)
			return
		}
		redirectDone(w, adminAccountPath(u), done)
	}
}

// adminDeletePage serves the page that deletes the account the path
// names, which asks for its username to be typed. An admin who may not
// delete it is refused, as the page is not offered to them.
func (s *Site) adminDeletePage(w http.ResponseWriter, r *http.Request) {
	u, ok := usernameIn(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	o, ok := s.adminOverview(w, r)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	a, err := s.panel.Account(r.Context(), sess, u)
	if err != nil {
		s.adminFailed(w, r, err)
		return
	}
	if !slices.Contains(a.May, admin.ActAccount) {
		s.adminFailed(w, r, &app.ForbiddenError{})
		return
	}
	l := msg.English
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.renderAdmin(w, r, msg.AdminDeleteTitle(l, u.String()), adminAccountsPath, o, adminDeleteContent(l, u))
}

// adminDelete answers the delete page's form: it deletes the account the
// path names, as app.Accounts.Delete does for an admin, once its
// username, as typed, matches, and sends the browser to the accounts.
func (s *Site) adminDelete(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, app.FieldUsername)
	if !ok {
		return
	}
	u, ok := usernameIn(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	sess, _ := SessionFrom(r.Context())
	err := s.accounts.Delete(r.Context(), &app.DeleteByAdmin{
		Session: sess, Username: u, Typed: strings.TrimSpace(form.Get(string(app.FieldUsername))),
	})
	if err != nil {
		s.adminFailed(w, r, err)
		return
	}
	redirectDone(w, adminAccountsPath, doneDeleted)
}

// adminOwnershipPage serves the page that moves the site's ownership,
// which asks for the new owner's username to be typed: the owner's
// alone, and refused to an admin, as the page is not offered to them.
func (s *Site) adminOwnershipPage(w http.ResponseWriter, r *http.Request) {
	o, ok := s.adminOverview(w, r)
	if !ok {
		return
	}
	sess, _ := SessionFrom(r.Context())
	a, err := s.panel.Enter(r.Context(), sess)
	if err != nil {
		s.adminFailed(w, r, err)
		return
	}
	if a.Role != account.RoleOwner {
		s.adminFailed(w, r, &app.ForbiddenError{})
		return
	}
	l := msg.English
	//nolint:contextcheck // templ's generated components take their context from Render, which render passes; contextcheck reads the closures they are built from as functions that drop it
	s.renderAdmin(w, r, msg.AdminOwnership(l), adminOwnershipPath, o, ownershipContent(l))
}

// adminMoveOwnership answers the ownership page's form: it makes the
// account whose username was typed the site's owner, as
// app.Accounts.TransferOwner does, the owner who sent it becoming an
// admin, and sends the browser to the overview. A username that is none
// is 400.
func (s *Site) adminMoveOwnership(w http.ResponseWriter, r *http.Request) {
	form, ok := s.readForm(w, r, app.FieldUsername)
	if !ok {
		return
	}
	to, err := account.ParseUsername(strings.TrimSpace(form.Get(string(app.FieldUsername))))
	if err != nil {
		s.WriteError(w, r, &app.InvalidError{Field: app.FieldUsername, Reason: app.Malformed})
		return
	}
	sess, _ := SessionFrom(r.Context())
	if _, _, err := s.accounts.TransferOwner(r.Context(), app.ByAdmin{Session: sess}, to); err != nil {
		s.adminFailed(w, r, err)
		return
	}
	redirectDone(w, adminPath, doneOwnership)
}
