// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package admin_test

import (
	"bufio"
	"os"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/core/admin"
)

var (
	acts = map[string]admin.Act{
		"read":      admin.ActRead,
		"settings":  admin.ActSettings,
		"signups":   admin.ActSignups,
		"invites":   admin.ActInvites,
		"message":   admin.ActMessage,
		"report":    admin.ActReport,
		"trust":     admin.ActTrust,
		"account":   admin.ActAccount,
		"standing":  admin.ActStanding,
		"admins":    admin.ActAdmins,
		"ownership": admin.ActOwnership,
	}
	roles = map[string]account.Role{
		"owner":   account.RoleOwner,
		"admin":   account.RoleAdmin,
		"trusted": account.RoleTrusted,
		"user":    account.RoleUser,
	}
	selves = map[string]bool{"no": false, "yes": true}
)

// mayRow is one line of testdata/may.txt.
type mayRow struct {
	line   int
	name   string
	by     account.Role
	act    admin.Act
	on     admin.On
	answer string
}

// readMay returns the rows of testdata/may.txt, and fails the test
// unless they hold every act, asker, thing acted on and self exactly
// once.
func readMay(t *testing.T) []mayRow {
	t.Helper()
	f, err := os.Open("testdata/may.txt")
	if err != nil {
		t.Fatalf("open the table: %v", err)
	}
	defer func() {
		if err := f.Close(); err != nil {
			t.Errorf("close the table: %v", err)
		}
	}()
	var rows []mayRow
	seen := map[string]int{}
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 5 && len(fields) != 6 {
			t.Fatalf("line %d has %d fields, want 5 or 6: %q", n, len(fields), line)
		}
		key := strings.Join(fields[:4], "-")
		if first, ok := seen[key]; ok {
			t.Fatalf("line %d repeats line %d's case %s", n, first, key)
		}
		seen[key] = n
		r := mayRow{
			line:   n,
			name:   key,
			act:    word(t, n, acts, fields[0]),
			by:     word(t, n, roles, fields[1]),
			on:     target(t, n, fields[2], fields[3]),
			answer: fields[4],
		}
		if len(fields) == 6 {
			r.name = fields[5]
		}
		switch r.answer {
		case "yes", "no", "panic":
		default:
			t.Fatalf("line %d answers %q, want yes, no or panic", n, r.answer)
		}
		rows = append(rows, r)
	}
	if err := sc.Err(); err != nil {
		t.Fatalf("read the table: %v", err)
	}
	// On the site, or on an account of each role, as its own or not.
	if want := len(acts) * len(roles) * (1 + len(roles)*len(selves)); len(rows) != want {
		t.Fatalf("the table has %d cases, want every one of the %d", len(rows), want)
	}
	return rows
}

// target returns what a line's on and self fields name, or fails the
// test.
func target(t *testing.T, line int, on, self string) admin.On {
	t.Helper()
	if on == "site" {
		if self != "-" {
			t.Fatalf("line %d: the site's self is %q, want -", line, self)
		}
		return admin.Site{}
	}
	return admin.Account{Role: word(t, line, roles, on), Self: word(t, line, selves, self)}
}

// word returns the value w spells in m, or fails the test.
func word[T any](t *testing.T, line int, m map[string]T, w string) T {
	t.Helper()
	v, ok := m[w]
	if !ok {
		t.Fatalf("line %d: %q is not a known word", line, w)
	}
	return v
}

// TestMayTable: May answers every line of testdata/may.txt as the line
// says, panicking exactly where it says panic.
func TestMayTable(t *testing.T) {
	for _, r := range readMay(t) {
		t.Run(r.name, func(t *testing.T) {
			got, panicked := may(r.by, r.act, r.on)
			switch {
			case r.answer == "panic" && !panicked:
				t.Errorf("line %d: May = %t, want a panic", r.line, got)
			case r.answer != "panic" && panicked:
				t.Errorf("line %d: May panicked, want %s", r.line, r.answer)
			case r.answer != "panic" && got != (r.answer == "yes"):
				t.Errorf("line %d: May = %t, want %s", r.line, got, r.answer)
			}
		})
	}
}

// TestMayPanicsOnBugs: an act, a thing acted on or a role that is none
// of the constants is a bug in the caller, whoever asks.
func TestMayPanicsOnBugs(t *testing.T) {
	for _, tc := range []struct {
		name string
		act  admin.Act
		on   admin.On
	}{
		{"the zero act", 0, admin.Site{}},
		{"an act past the last", admin.ActOwnership + 1, admin.Account{Role: account.RoleUser}},
		{"nothing acted on", admin.ActRead, nil},
		{"an account with no role", admin.ActAccount, admin.Account{}},
		{"an account with a role past the last", admin.ActAccount, admin.Account{Role: account.RoleOwner + 1}},
	} {
		for _, by := range []account.Role{account.RoleOwner, account.RoleUser} {
			if got, panicked := may(by, tc.act, tc.on); !panicked {
				t.Errorf("%s, by %s: May = %t, want a panic", tc.name, by, got)
			}
		}
	}
}

// TestMayRefusesNoRole: an asker with no role, or one past the last, may
// do nothing.
func TestMayRefusesNoRole(t *testing.T) {
	for _, by := range []account.Role{0, account.RoleOwner + 1} {
		if admin.May(by, admin.ActRead, admin.Site{}) {
			t.Errorf("May(%d, read, site) = true, want false", by)
		}
		if admin.May(by, admin.ActReport, admin.Account{Role: account.RoleUser}) {
			t.Errorf("May(%d, report, user) = true, want false", by)
		}
	}
}

// may returns May's answer, or reports that it panicked.
func may(by account.Role, act admin.Act, on admin.On) (got, panicked bool) {
	defer func() {
		if recover() != nil {
			panicked = true
		}
	}()
	return admin.May(by, act, on), false
}
