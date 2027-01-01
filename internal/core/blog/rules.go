// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package blog

import (
	"errors"

	"github.com/pisati-platform/pisati/internal/core/account"
)

// The ways the rules on blogs refuse.
var (
	// ErrBlogLimit is an account asking for a blog when it has as many as
	// the site lets one account have.
	ErrBlogLimit = errors.New("the account has as many blogs as the site allows")
	// ErrAccountBlog is a request to delete the blog named after its
	// account, which goes only with the account.
	ErrAccountBlog = errors.New("the blog named after the account is deleted only with the account")
)

// CanMake returns nil when an account that has have blogs may make one
// more under the site's settings s, and ErrBlogLimit when have is
// s.PerAccount's count or more.
func CanMake(have int, s SiteSettings) error {
	if have >= s.PerAccount.Count() {
		return ErrBlogLimit
	}
	return nil
}

// CanDelete returns nil when b may be deleted on its own, and
// ErrAccountBlog when b is named after its owner, whose username is
// owner.
func CanDelete(b Blog, owner account.Username) error {
	if b.Name == NameOf(owner) {
		return ErrAccountBlog
	}
	return nil
}
