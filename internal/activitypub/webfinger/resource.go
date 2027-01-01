// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package webfinger

import (
	"errors"
	"net/url"
	"strings"

	"github.com/pisati-platform/pisati/internal/activitypub"
)

// ErrResource is returned by ParseResource for a resource that is neither
// an acct: URI nor an https address.
var ErrResource = errors.New("webfinger: not a resource")

// Resource is what a WebFinger lookup asks about: an Account or an
// Address. Only this package makes one.
//
//sumtype:decl
type Resource interface {
	resource()
}

// Account is a resource that names an account by its handle.
type Account struct{ Handle Handle }

// Address is a resource that names a page by its https address.
type Address struct{ URL *url.URL }

func (Account) resource() {}
func (Address) resource() {}

// ParseResource reads the value of a lookup's resource parameter: an
// "acct:user@host" URI (the scheme in any case; no "@" before the user),
// or an https address as activitypub.ParseIRI accepts one. Anything else
// returns ErrResource, which never repeats s.
func ParseResource(s string) (Resource, error) {
	if len(s) >= len("acct:") && strings.EqualFold(s[:len("acct:")], "acct:") {
		h, ok := parseHandle(s[len("acct:"):])
		if !ok {
			return nil, ErrResource
		}
		return Account{Handle: h}, nil
	}
	i, err := activitypub.ParseIRI(s)
	if err != nil {
		return nil, ErrResource
	}
	u, err := url.Parse(i.String())
	if err != nil {
		return nil, ErrResource
	}
	return Address{URL: u}, nil
}
