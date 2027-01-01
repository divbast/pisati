// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package admin

import "github.com/pisati-platform/pisati/internal/core/closed"

// Kind is what an entry in the panel's history records. The zero Kind is
// unspecified: String spells it "", and ParseKind never returns it.
type Kind uint8

// The kinds: accounts, then sign-ups and invites, then blogs and
// reports, then the site.
const (
	// KindAccountCreated is an account made on the command line.
	KindAccountCreated Kind = iota + 1
	// KindAccountReset is an account's sign-in reset on the command line.
	KindAccountReset
	// KindEveryoneSignedOut is every account signed out on the command
	// line.
	KindEveryoneSignedOut
	// KindRoleChanged is an account's role changed.
	KindRoleChanged
	// KindAccountDisabled is an account turned off.
	KindAccountDisabled
	// KindAccountEnabled is an account turned back on.
	KindAccountEnabled
	// KindSignedOut is an account signed out everywhere.
	KindSignedOut
	// KindAccountDeleted is an account deleted.
	KindAccountDeleted
	// KindOwnershipMoved is the site's ownership moved to another
	// account.
	KindOwnershipMoved
	// KindBlogsAllowed is an account allowed to make new blogs again.
	KindBlogsAllowed
	// KindSignupApproved is a sign-up approved.
	KindSignupApproved
	// KindSignupDeclined is a sign-up declined.
	KindSignupDeclined
	// KindInviteWithdrawn is an invite withdrawn.
	KindInviteWithdrawn
	// KindBlogStanding is a blog's standing changed.
	KindBlogStanding
	// KindReportClosed is a fediverse report closed.
	KindReportClosed
	// KindReportReopened is a closed report opened again.
	KindReportReopened
	// KindSettingChanged is one of the site's settings changed.
	KindSettingChanged
	// KindEmbedHostAdded is a host added to the embed hosts.
	KindEmbedHostAdded
	// KindEmbedHostRemoved is a host removed from the embed hosts.
	KindEmbedHostRemoved
	// KindServerBlocked is a server blocked.
	KindServerBlocked
	// KindServerUnblocked is a server's block lifted.
	KindServerUnblocked
	// KindServerAllowed is a server added to the allowed servers.
	KindServerAllowed
	// KindServerDisallowed is a server removed from the allowed servers.
	KindServerDisallowed
	// KindMessageSent is a message sent to every account or to one.
	KindMessageSent
	// KindPageSaved is the About or Privacy page saved.
	KindPageSaved
)

// String returns k as the history spells it, as in role-changed; "" for
// the zero Kind and for any value that is not one of the constants.
func (k Kind) String() string {
	switch k {
	case KindAccountCreated:
		return "account-created"
	case KindAccountReset:
		return "account-reset"
	case KindEveryoneSignedOut:
		return "everyone-signed-out"
	case KindRoleChanged:
		return "role-changed"
	case KindAccountDisabled:
		return "account-disabled"
	case KindAccountEnabled:
		return "account-enabled"
	case KindSignedOut:
		return "signed-out"
	case KindAccountDeleted:
		return "account-deleted"
	case KindOwnershipMoved:
		return "ownership-moved"
	case KindBlogsAllowed:
		return "blogs-allowed"
	case KindSignupApproved:
		return "signup-approved"
	case KindSignupDeclined:
		return "signup-declined"
	case KindInviteWithdrawn:
		return "invite-withdrawn"
	case KindBlogStanding:
		return "blog-standing"
	case KindReportClosed:
		return "report-closed"
	case KindReportReopened:
		return "report-reopened"
	case KindSettingChanged:
		return "setting-changed"
	case KindEmbedHostAdded:
		return "embed-host-added"
	case KindEmbedHostRemoved:
		return "embed-host-removed"
	case KindServerBlocked:
		return "server-blocked"
	case KindServerUnblocked:
		return "server-unblocked"
	case KindServerAllowed:
		return "server-allowed"
	case KindServerDisallowed:
		return "server-disallowed"
	case KindMessageSent:
		return "message-sent"
	case KindPageSaved:
		return "page-saved"
	}
	return ""
}

// ParseKind returns the Kind that String spells as s and true, or the
// zero Kind and false for any other s, "" included.
func ParseKind(s string) (Kind, bool) {
	return closed.Parse(s, KindAccountCreated)
}
