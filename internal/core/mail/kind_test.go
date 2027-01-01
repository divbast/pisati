// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package mail_test

import (
	"testing"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/mail"
)

// kindList is the plan's list of message kinds, in its order, with each
// kind's group: account mail is security or service mail, then the blog's
// and the bulk kinds.
var kindList = []struct {
	name  string
	group mail.Group
}{
	{"method-changed", mail.GroupSecurity},
	{"recovery-used", mail.GroupSecurity},
	{"second-step-failed", mail.GroupSecurity},
	{"new-browser", mail.GroupSecurity},
	{"admin-reset", mail.GroupSecurity},
	{"reset", mail.GroupService},
	{"address-confirm", mail.GroupService},
	{"address-changing", mail.GroupSecurity},
	{"address-removed", mail.GroupSecurity},
	{"address-taken", mail.GroupSecurity},
	{"address-reported", mail.GroupService},
	{"blog-standing", mail.GroupService},
	{"subscribe-confirm", mail.GroupBlog},
	{"reply-to-confirm", mail.GroupBlog},
	{"test", mail.GroupBlog},
	{"newsletter", mail.GroupBulk},
	{"admin-message", mail.GroupBulk},
	{"admin-digest", mail.GroupService},
	{"token-made", mail.GroupSecurity},
}

// TestKindNames: the kinds are exactly the plan's list, in its order,
// each read back from its name and in its group.
func TestKindNames(t *testing.T) {
	var got []mail.Kind
	for k := mail.Kind(1); k.String() != ""; k++ {
		got = append(got, k)
	}
	if len(got) != len(kindList) {
		t.Fatalf("%d kinds, want %d", len(got), len(kindList))
	}
	for i, want := range kindList {
		k := got[i]
		if k.String() != want.name {
			t.Errorf("kind %d = %q, want %q", i+1, k.String(), want.name)
		}
		if back, ok := mail.ParseKind(want.name); !ok || back != k {
			t.Errorf("ParseKind(%q) = %v, %t; want %v", want.name, back, ok, k)
		}
		if k.Group() != want.group {
			t.Errorf("%s.Group() = %v, want %v", k, k.Group(), want.group)
		}
	}
	for _, s := range []string{"", "Reset", "notice", "reset "} {
		if _, ok := mail.ParseKind(s); ok {
			t.Errorf("ParseKind(%q) kept, want refused", s)
		}
	}
	if mail.Kind(0).Group() != 0 || mail.Kind(0).String() != "" {
		t.Error("the zero Kind has a name or a group, want neither")
	}
	if k := got[len(got)-1] + 1; k.Group() != 0 {
		t.Errorf("a Kind past the last has group %v, want none", k.Group())
	}
}

// kind reads a kind from the plan's list by name.
func kind(t *testing.T, name string) mail.Kind {
	t.Helper()
	k, ok := mail.ParseKind(name)
	if !ok {
		t.Fatalf("ParseKind(%q) refused", name)
	}
	return k
}

// TestReceivesTable: who receives which kind. A pending account receives
// nothing; a disabled one only security mail; an active one everything.
// Each needs a confirmed address, except the kinds whose mail asks an
// address to confirm itself.
func TestReceivesTable(t *testing.T) {
	// want[state][confirmation]: state 0 pending, 1 active, 2 disabled;
	// confirmation 0 Unconfirmed, 1 Confirmed.
	type want [3][2]bool
	var (
		security  = want{{false, false}, {false, true}, {false, true}}
		confirmed = want{{false, false}, {false, true}, {false, false}}
		toConfirm = want{{false, false}, {true, true}, {false, false}}
	)
	table := map[string]want{
		"method-changed":     security,
		"recovery-used":      security,
		"second-step-failed": security,
		"new-browser":        security,
		"admin-reset":        security,
		"reset":              confirmed,
		"address-confirm":    toConfirm,
		"address-changing":   security,
		"address-removed":    security,
		"address-taken":      security,
		"address-reported":   confirmed,
		"blog-standing":      confirmed,
		"subscribe-confirm":  toConfirm,
		"reply-to-confirm":   toConfirm,
		"test":               confirmed,
		"newsletter":         confirmed,
		"admin-message":      confirmed,
		"admin-digest":       confirmed,
		"token-made":         security,
	}
	if len(table) != len(kindList) {
		t.Fatalf("the table has %d kinds, want every one of %d", len(table), len(kindList))
	}
	for _, entry := range kindList {
		k := kind(t, entry.name)
		w, ok := table[entry.name]
		if !ok {
			t.Fatalf("no row for %s", entry.name)
		}
		for si, s := range states {
			for ci, c := range []mail.Confirmation{mail.Unconfirmed, mail.Confirmed} {
				if got := mail.Receives(k, s, c); got != w[si][ci] {
					t.Errorf("Receives(%s, %s, confirmation %d) = %t, want %t", k, s, c, got, w[si][ci])
				}
			}
		}
		if mail.Receives(k, account.State(0), mail.Confirmed) {
			t.Errorf("Receives(%s, no state) = true, want false", k)
		}
	}
	if mail.Receives(mail.Kind(0), account.StateActive, mail.Confirmed) {
		t.Error("Receives(the zero Kind) = true, want false")
	}
}
