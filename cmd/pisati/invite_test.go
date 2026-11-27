// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/store"
)

// inviteMade matches the one line pisati invite create prints: what was
// made, and who to give it to, made, then when it stops working, and the
// link, at base.
func inviteMade(base, made string) *regexp.Regexp {
	return regexp.MustCompile(`^` + regexp.QuoteMeta(made) + ` It works until \d{1,2} [A-Z][a-z]+ \d{4}, \d{2}:\d{2} UTC: ` +
		regexp.QuoteMeta(base) + `/invite/([A-Za-z0-9_-]{43})\n$`)
}

// newestInvite returns the public ID of the invite last made in the
// database of state, how many accounts it can make, and how long it
// works, in hours.
func newestInvite(t *testing.T, state string) (string, int, int) {
	t.Helper()
	var id string
	var uses, hours int
	withStore(t, state, func(db *store.Store) {
		if err := db.DB().QueryRowContext(t.Context(), `SELECT public_id, max_uses, (expires_at - created_at) / 3600000
			FROM invites ORDER BY id DESC LIMIT 1`).Scan(&id, &uses, &hours); err != nil {
			t.Fatal(err)
		}
	})
	return id, uses, hours
}

// wantInviteMade fails the test unless r exited 0 with the one line made,
// at base, and the operator's one record of the invite, which holds no
// token; and returns the invite's token, its ID, how many accounts it can
// make and how long it works, in hours.
func wantInviteMade(t *testing.T, s *site, r result, made string) (string, string, int, int) {
	t.Helper()
	m := inviteMade(s.env["PISATI_SERVER_BASE_URL"], made).FindStringSubmatch(r.stdout)
	if r.code != 0 || m == nil {
		t.Fatalf("exit %d, stdout %q, stderr %q; want 0 and one line: %s ... /invite/<43 characters>", r.code, r.stdout,
			r.stderr, made)
	}
	id, uses, hours := newestInvite(t, s.state)
	wantSaidLogging(t, r, r.stdout, logged{level: "INFO", msg: "invite made with pisati invite create", fields: map[string]string{
		"invite": id,
	}})
	if strings.Contains(r.stderr, m[1]) {
		t.Errorf("stderr holds the token: %s", r.stderr)
	}
	return m[1], id, uses, hours
}

func TestInviteCommands(t *testing.T) {
	s := newSite(t)
	s.mustRun(t, "migrate")
	wantSaidLogging(t, s.run(t, "invite", "list"), "There are no invites made with pisati invite create.\n")

	tok, first, uses, hours := wantInviteMade(t, s, s.run(t, "invite", "create"),
		"Made an invite for 1 account. Give this link to the person it is for.")
	if uses != 1 || hours != 7*24 {
		t.Errorf("the invite makes %d accounts and works %d hours, want 1 and 7 days", uses, hours)
	}
	raw, err := base64.RawURLEncoding.DecodeString(tok)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(raw)
	if n := query(t, s.state, `SELECT count(*) FROM invites WHERE token_hash = ? AND made_by = 'operator' AND maker_id IS NULL`,
		digest[:]); n != 1 {
		t.Error("the invite is not stored by its token's hash, as the operator's")
	}
	_, second, uses, hours := wantInviteMade(t, s, s.run(t, "invite", "create", "--uses", "3", "--expires", "1d"),
		"Made an invite for 3 accounts. Give this link to the people it is for. Each use makes one account.")
	if uses != 3 || hours != 24 {
		t.Errorf("the invite makes %d accounts and works %d hours, want 3 and a day", uses, hours)
	}
	_, third, _, hours := wantInviteMade(t, s, s.run(t, "invite", "create", "--expires=30d", "--uses=100"),
		"Made an invite for 100 accounts. Give this link to the people it is for. Each use makes one account.")
	if hours != 30*24 {
		t.Errorf("the invite works %d hours, want 30 days", hours)
	}
	for _, tc := range []struct {
		args []string
		line string
	}{
		{[]string{"--uses", "0"}, "pisati: --uses is 0, but an invite can make 1 to 100 accounts. Give a number from 1 to 100."},
		{[]string{"--uses", "101"}, "pisati: --uses is 101, but an invite can make 1 to 100 accounts. Give a number from 1 to 100."},
		{[]string{"--expires", "2d"}, `pisati: --expires is "2d", but an invite works for 1d, 7d or 30d: one day, 7 days or ` +
			`30 days. Give one of those.`},
		{[]string{"--expires", "7"}, `pisati: --expires is "7", but an invite works for 1d, 7d or 30d: one day, 7 days or ` +
			`30 days. Give one of those.`},
	} {
		wantRefused(t, s.run(t, append([]string{"invite", "create"}, tc.args...)...), tc.line)
	}
	if n := query(t, s.state, `SELECT count(*) FROM invites`); n != 3 {
		t.Errorf("%d invites after the refusals, want 3", n)
	}

	r := s.run(t, "invite", "list")
	line := func(id, made, until string) string { return fmt.Sprintf("%-26s  %-13s  %s\n", id, made, until) }
	start := func(id, made string) string { return strings.TrimSuffix(line(id, made, ""), "\n") }
	lines := strings.SplitAfter(r.stdout, "\n")
	if r.code != 0 || len(lines) != 5 || lines[0] != line("ID", "Accounts made", "Works until") ||
		!strings.HasPrefix(lines[1], start(third, "0 of 100")) || !strings.HasPrefix(lines[2], start(second, "0 of 3")) ||
		!strings.HasPrefix(lines[3], start(first, "0 of 1")) {
		t.Errorf("invite list = %d, %q; want a line naming the columns, then the three, the newest first", r.code, r.stdout)
	}

	wantSaidLogging(t, s.run(t, "invite", "revoke", second), "The invite "+second+" no longer works. The accounts it made are kept.\n",
		logged{level: "INFO", msg: "invite withdrawn with pisati invite revoke", fields: map[string]string{"invite": second}})
	if r := s.run(t, "invite", "list"); !strings.Contains(r.stdout, line(second, "0 of 3", "no longer works")) {
		t.Errorf("invite list after the withdrawal = %q, want the invite as no longer working", r.stdout)
	}

	// An account's invite is the account's own to withdraw.
	ada := makeAccount(t, s.state, "ada", account.RoleAdmin, account.StateActive)
	var b [16]byte
	b[0] = 7
	adas, err := account.NewPublicID(b)
	if err != nil {
		t.Fatal(err)
	}
	execIn(t, s.state, `INSERT INTO invites (public_id, token_hash, maker_id, made_by, max_uses, expires_at, created_at)
		VALUES (?, x'07', ?, 'user', 1, 4102444800000, 1)`, adas.String(), ada.ID)
	b[0] = 8
	none, err := account.NewPublicID(b)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []account.PublicID{adas, none} {
		wantRefused(t, s.run(t, "invite", "revoke", id.String()), "pisati: there is no invite with the ID "+id.String()+
			" made with pisati invite create. Run pisati invite list to see them.")
	}
	wantRefused(t, s.run(t, "invite", "revoke", "nonsense"), `pisati: "nonsense" is not an invite's ID: an ID has 26 `+
		`letters and digits, as pisati invite list shows it.`)
	if n := query(t, s.state, `SELECT count(*) FROM invites WHERE revoked_at IS NOT NULL`); n != 1 {
		t.Errorf("%d invites withdrawn, want 1", n)
	}
	if r := s.run(t, "invite", "list"); strings.Contains(r.stdout, adas.String()) {
		t.Errorf("invite list names an account's invite: %q", r.stdout)
	}
}
