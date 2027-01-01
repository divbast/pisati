// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package blog holds Pisati's rules for blogs, as pure functions that
// take values and return decisions. It reads no clock and does no I/O:
// the shell loads a blog's time zone and passes it in.
//
// A blog is named by a Name, which follows the username rules and shares
// their namespace, and shown in URLs by an account.PublicID. Its
// Settings hold what its writer sets: its Title, Description and
// Signature, its Visibility and Format, the language, direction and
// maths switch its posts start with, its TimeZone, its Look and its
// Verification link. Its Standing is what the site's admins decided of
// it, apart from those settings. The site's SiteSettings bound how many
// blogs an account may have (CanMake), and CanDelete keeps the blog
// named after its account.
//
// Its closed sets are defined types spelt by String as the database
// holds them and read back by a Parse function that returns false for
// anything else.
package blog

import (
	"github.com/pisati-platform/pisati/internal/core/account"
)

// Name is a blog's name: exactly what a username may be, since usernames
// and blog names share one namespace. It is held in lower case, so two
// Names name the same blog exactly when they are ==. The zero Name is no
// name, which ParseName never returns.
type Name struct {
	name string
}

// ParseName returns s as a Name by the username rules: it returns
// account.ParseUsername's result for s, and each of its errors as it is,
// account.ErrUsernameLength, account.ErrUsernameForm and
// account.ErrUsernameReserved.
func ParseName(s string) (Name, error) {
	u, err := account.ParseUsername(s)
	if err != nil {
		return Name{}, err
	}
	return NameOf(u), nil
}

// NameOf returns the name of the blog named after the account u: the
// username itself. NameOf of the zero Username is the zero Name.
func NameOf(u account.Username) Name {
	return Name{name: u.String()}
}

// String returns the name, in lower case; "" for the zero Name.
func (n Name) String() string {
	return n.name
}
