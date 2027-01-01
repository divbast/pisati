// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package interop_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/test/interop"
)

// reader is the account the lab made on the target's server, acting
// through the server's client API, which Mastodon and GoToSocial share.
type reader struct {
	target interop.Target
	host   string
	handle string
	token  string
	c      *http.Client
}

// newReader returns the lab's account on its target's server.
func newReader(t *testing.T, lab *interop.Lab) *reader {
	t.Helper()
	host := lab.Target().Host()
	acct, ok := lab.Account(host)
	if !ok {
		t.Fatalf("the lab made no account on %s", host)
	}
	return &reader{target: lab.Target(), host: host, handle: acct.Handle, token: acct.Token, c: lab.Client(host)}
}

// call sends method to the API's path with form, and decodes its answer
// into into, unless into is nil. It returns the answer's status; any
// status but 200 is the caller's to judge, and an error is a failure to
// reach the server or to decode.
func (r *reader) call(ctx context.Context, method, path string, form url.Values, into any) (int, error) {
	var (
		body io.Reader
		kind string
	)
	u := "https://" + r.host + path
	switch {
	case method == http.MethodGet && len(form) > 0:
		u += "?" + form.Encode()
	case form != nil:
		body, kind = formBody(form), "application/x-www-form-urlencoded"
	}
	a, err := exchange(ctx, r.c, method, u, r.token, kind, body, nil)
	if err != nil {
		return 0, err
	}
	if a.status == http.StatusOK && into != nil {
		if err := json.Unmarshal(a.body, into); err != nil {
			return a.status, fmt.Errorf("%s %s: the answer is not what it should be: %w: %s", method, path, err, a.body)
		}
	}
	return a.status, nil
}

// must is call, which must answer 200.
func (r *reader) must(t *testing.T, method, path string, form url.Values, into any) {
	t.Helper()
	status, err := r.call(t.Context(), method, path, form, into)
	if err != nil {
		t.Fatal(err)
	}
	if status != http.StatusOK {
		t.Fatalf("%s %s on %s answered %d", method, path, r.host, status)
	}
}

// remoteAccount is an account as the client API gives it.
type remoteAccount struct {
	ID   string `json:"id"`
	Acct string `json:"acct"`
	URL  string `json:"url"`
}

// status is a status as the client API gives it.
type status struct {
	ID              string  `json:"id"`
	URI             string  `json:"uri"`
	URL             string  `json:"url"`
	Content         string  `json:"content"`
	SpoilerText     string  `json:"spoiler_text"`
	EditedAt        *string `json:"edited_at"`
	FavouritesCount int     `json:"favourites_count"`
}

// searchResult is what a search finds.
type searchResult struct {
	Accounts []remoteAccount `json:"accounts"`
	Statuses []status        `json:"statuses"`
}

// search asks the server to find q, fetching it from its own server if
// need be, as the search field of an app does.
func (r *reader) search(ctx context.Context, q, kind string) (searchResult, error) {
	var found searchResult
	status, err := r.call(ctx, http.MethodGet, "/api/v2/search", url.Values{"q": {q}, "type": {kind}, "resolve": {"true"}}, &found)
	if err == nil && status != http.StatusOK {
		err = answered(status, "searching %s on %s answered %d", q, r.host, status)
	}
	return found, err
}

// findAccount returns the account with handle, as the server finds it by
// WebFinger, and false when it finds none.
func (r *reader) findAccount(t *testing.T, handle string) (remoteAccount, bool) {
	t.Helper()
	q := handle
	if r.target == interop.GoToSocial {
		q = "@" + handle
	}
	found, err := r.search(t.Context(), q, "accounts")
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range found.Accounts {
		if strings.EqualFold(a.Acct, handle) {
			return a, true
		}
	}
	return remoteAccount{}, false
}

// findStatus returns the status at the address object, as the server
// fetches it, and false when it finds none.
func (r *reader) findStatus(t *testing.T, object string) (status, bool) {
	t.Helper()
	found, err := r.search(t.Context(), object, "statuses")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range found.Statuses {
		if s.URI == object {
			return s, true
		}
	}
	return status{}, false
}

// relationship is how the account stands to another.
type relationship struct {
	Following bool `json:"following"`
	Requested bool `json:"requested"`
}

// relation returns how the reader stands to the account id.
func (r *reader) relation(ctx context.Context, id string) (relationship, error) {
	var rels []relationship
	status, err := r.call(ctx, http.MethodGet, "/api/v1/accounts/relationships", url.Values{"id[]": {id}}, &rels)
	switch {
	case err != nil:
		return relationship{}, err
	case status != http.StatusOK:
		return relationship{}, answered(status, "the relationship with %s answered %d", id, status)
	case len(rels) != 1:
		return relationship{}, fmt.Errorf("the relationship with %s answered %d with %d entries", id, status, len(rels))
	}
	return rels[0], nil
}

// act posts to the API's path, which must answer 200.
func (r *reader) act(t *testing.T, path string) {
	t.Helper()
	r.must(t, http.MethodPost, path, url.Values{}, nil)
}

// statusesOf returns the statuses of the account id the server holds,
// newest first.
func (r *reader) statusesOf(ctx context.Context, id string) ([]status, error) {
	var list []status
	code, err := r.call(ctx, http.MethodGet, "/api/v1/accounts/"+id+"/statuses", url.Values{"limit": {"40"}}, &list)
	if err == nil && code != http.StatusOK {
		err = answered(code, "the statuses of %s answered %d", id, code)
	}
	return list, err
}

// arrived waits until the server holds a status of the account id at
// the address object that ok, when not nil, accepts, and returns it.
func (r *reader) arrived(t *testing.T, what, id, object string, ok func(status) error) status {
	t.Helper()
	var got status
	await(t, what+" reaches "+r.host, func(ctx context.Context) error {
		list, err := r.statusesOf(ctx, id)
		if err != nil {
			return err
		}
		for _, s := range list {
			if s.URI == object {
				got = s
				if ok == nil {
					return nil
				}
				return ok(s)
			}
		}
		return notYet("%s holds no status %s", r.host, object)
	})
	return got
}

// notification is one of the account's notifications.
type notification struct {
	Type   string  `json:"type"`
	Status *status `json:"status"`
}

// notifications returns the account's notifications, newest first.
func (r *reader) notifications(ctx context.Context) ([]notification, error) {
	var list []notification
	code, err := r.call(ctx, http.MethodGet, "/api/v1/notifications", url.Values{"limit": {"40"}}, &list)
	if err == nil && code != http.StatusOK {
		err = answered(code, "the notifications answered %d", code)
	}
	return list, err
}
