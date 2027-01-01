// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mail

import "github.com/pisati-platform/pisati/internal/core/closed"

// Kind is what a message is for. The zero Kind is unspecified: String
// spells it "", and ParseKind never returns it.
type Kind uint8

// The kinds: account mail, then the blogs' mail, then bulk mail, then the
// account mail added after them.
const (
	// KindMethodChanged tells an account a sign-in method changed.
	KindMethodChanged Kind = iota + 1
	// KindRecoveryUsed tells an account a recovery code was used.
	KindRecoveryUsed
	// KindSecondStepFailed tells an account its password was typed right
	// but its second step was not.
	KindSecondStepFailed
	// KindNewBrowser tells an account it was signed in to from a browser
	// not seen before.
	KindNewBrowser
	// KindAdminReset tells an account an admin reset its sign-in.
	KindAdminReset
	// KindReset carries a link to reset an account's password.
	KindReset
	// KindAddressConfirm asks a new account address to confirm itself.
	KindAddressConfirm
	// KindAddressChanging tells an account's address that the account is
	// moving away from it.
	KindAddressChanging
	// KindAddressRemoved tells an address it is no longer its account's.
	KindAddressRemoved
	// KindAddressTaken tells an account's address that another account
	// tried to add it.
	KindAddressTaken
	// KindAddressReported tells an admin that an account reported a
	// change of its address it did not make.
	KindAddressReported
	// KindBlogStanding tells a writer an admin of the site hid one of
	// their blogs, suspended it, or made it normal again.
	KindBlogStanding
	// KindSubscribeConfirm asks an address to confirm its subscription to
	// a blog.
	KindSubscribeConfirm
	// KindReplyToConfirm asks an address to confirm it as a blog's
	// reply-to address.
	KindReplyToConfirm
	// KindTest is a post's newsletter sent to its writer as a test.
	KindTest
	// KindNewsletter is a post's newsletter to a blog's subscribers.
	KindNewsletter
	// KindAdminMessage is a service message from the site's admins to
	// its accounts.
	KindAdminMessage
	// KindAdminDigest tells an owner or an admin how many sign-ups and
	// reports are waiting, at most once a day.
	KindAdminDigest
	// KindTokenMade tells an account a token was made on it, by its writer
	// or for a writing app they approved.
	KindTokenMade
)

// String returns k as the database spells it, as in new-browser; "" for
// the zero Kind and for any value that is not one of the constants.
func (k Kind) String() string {
	switch k {
	case KindMethodChanged:
		return "method-changed"
	case KindRecoveryUsed:
		return "recovery-used"
	case KindSecondStepFailed:
		return "second-step-failed"
	case KindNewBrowser:
		return "new-browser"
	case KindAdminReset:
		return "admin-reset"
	case KindReset:
		return "reset"
	case KindAddressConfirm:
		return "address-confirm"
	case KindAddressChanging:
		return "address-changing"
	case KindAddressRemoved:
		return "address-removed"
	case KindAddressTaken:
		return "address-taken"
	case KindAddressReported:
		return "address-reported"
	case KindBlogStanding:
		return "blog-standing"
	case KindSubscribeConfirm:
		return "subscribe-confirm"
	case KindReplyToConfirm:
		return "reply-to-confirm"
	case KindTest:
		return "test"
	case KindNewsletter:
		return "newsletter"
	case KindAdminMessage:
		return "admin-message"
	case KindAdminDigest:
		return "admin-digest"
	case KindTokenMade:
		return "token-made"
	}
	return ""
}

// ParseKind returns the Kind that String spells as s and true, or the
// zero Kind and false for any other s, "" included.
func ParseKind(s string) (Kind, bool) {
	return closed.Parse(s, KindMethodChanged)
}

// Group is the family a Kind belongs to. The zero Group is unspecified.
type Group uint8

// The groups.
const (
	// GroupSecurity is account mail about the security of the
	// recipient's own account: its notices and alerts, which a disabled
	// account still receives.
	GroupSecurity Group = iota + 1
	// GroupService is the rest of account mail: a reset link, a new
	// address's confirmation, an admin's notice about another account,
	// a writer told what an admin did to one of their blogs, and an
	// admin told what waits for them.
	GroupService
	// GroupBlog is a blog's mail to one address: a confirmation, or a
	// test of a newsletter.
	GroupBlog
	// GroupBulk is mail sent to many in chunks: newsletters and admin
	// messages.
	GroupBulk
)

// Group returns the family k belongs to, or the zero Group for a value
// that is not one of the constants.
func (k Kind) Group() Group {
	switch k {
	case KindMethodChanged, KindRecoveryUsed, KindSecondStepFailed, KindNewBrowser, KindAdminReset,
		KindAddressChanging, KindAddressRemoved, KindAddressTaken, KindTokenMade:
		return GroupSecurity
	case KindReset, KindAddressConfirm, KindAddressReported, KindBlogStanding, KindAdminDigest:
		return GroupService
	case KindSubscribeConfirm, KindReplyToConfirm, KindTest:
		return GroupBlog
	case KindNewsletter, KindAdminMessage:
		return GroupBulk
	}
	return 0
}

// confirms reports whether k asks an address to confirm itself, and so
// goes to an address not yet confirmed.
func (k Kind) confirms() bool {
	switch k {
	case KindAddressConfirm, KindSubscribeConfirm, KindReplyToConfirm:
		return true
	case KindMethodChanged, KindRecoveryUsed, KindSecondStepFailed, KindNewBrowser, KindAdminReset,
		KindReset, KindAddressChanging, KindAddressRemoved, KindAddressTaken, KindAddressReported,
		KindBlogStanding, KindTest, KindNewsletter, KindAdminMessage, KindAdminDigest, KindTokenMade:
	}
	return false
}
