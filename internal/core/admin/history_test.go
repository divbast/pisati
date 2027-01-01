// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package admin_test

import (
	"testing"

	"github.com/pisati-platform/pisati/internal/core/admin"
)

// TestKindRoundTrip: each kind of history entry is spelt as the history
// holds it and reads back from that spelling; nothing else reads as a
// kind.
func TestKindRoundTrip(t *testing.T) {
	want := []struct {
		kind  admin.Kind
		spelt string
	}{
		{admin.KindAccountCreated, "account-created"},
		{admin.KindAccountReset, "account-reset"},
		{admin.KindEveryoneSignedOut, "everyone-signed-out"},
		{admin.KindRoleChanged, "role-changed"},
		{admin.KindAccountDisabled, "account-disabled"},
		{admin.KindAccountEnabled, "account-enabled"},
		{admin.KindSignedOut, "signed-out"},
		{admin.KindAccountDeleted, "account-deleted"},
		{admin.KindOwnershipMoved, "ownership-moved"},
		{admin.KindBlogsAllowed, "blogs-allowed"},
		{admin.KindSignupApproved, "signup-approved"},
		{admin.KindSignupDeclined, "signup-declined"},
		{admin.KindInviteWithdrawn, "invite-withdrawn"},
		{admin.KindBlogStanding, "blog-standing"},
		{admin.KindReportClosed, "report-closed"},
		{admin.KindReportReopened, "report-reopened"},
		{admin.KindSettingChanged, "setting-changed"},
		{admin.KindEmbedHostAdded, "embed-host-added"},
		{admin.KindEmbedHostRemoved, "embed-host-removed"},
		{admin.KindServerBlocked, "server-blocked"},
		{admin.KindServerUnblocked, "server-unblocked"},
		{admin.KindServerAllowed, "server-allowed"},
		{admin.KindServerDisallowed, "server-disallowed"},
		{admin.KindMessageSent, "message-sent"},
		{admin.KindPageSaved, "page-saved"},
	}
	for _, w := range want {
		if w.kind.String() != w.spelt {
			t.Errorf("%d spells %q, want %q", w.kind, w.kind.String(), w.spelt)
		}
		if got, ok := admin.ParseKind(w.spelt); !ok || got != w.kind {
			t.Errorf("ParseKind(%q) = %v, %t; want %v", w.spelt, got, ok, w.kind)
		}
	}
	// One past the last constant spells nothing, so the list above is
	// every kind there is.
	if past := want[len(want)-1].kind + 1; past.String() != "" {
		t.Errorf("Kind(%d) spells %q: a kind is missing from this test", past, past.String())
	}
	for _, s := range []string{"", "Role-changed", "role_changed", "deleted"} {
		if got, ok := admin.ParseKind(s); ok {
			t.Errorf("ParseKind(%q) = %v, want none", s, got)
		}
	}
	if s := admin.Kind(0).String(); s != "" {
		t.Errorf("the zero Kind spells %q, want \"\"", s)
	}
}
