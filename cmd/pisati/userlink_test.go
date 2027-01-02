// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/pisati-platform/pisati/internal/core/account"
	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// linkLine matches the one line pisati user create and pisati user reset
// print: what was made, the link's expiry, and the link, at base.
func linkLine(t *testing.T, base, made string) *regexp.Regexp {
	t.Helper()
	return regexp.MustCompile(`^` + regexp.QuoteMeta(made) + ` Give this link to its user\. It works once, until ` +
		`\d{1,2} [A-Z][a-z]+ \d{4}, \d{2}:\d{2} UTC: ` + regexp.QuoteMeta(base) + `/link/([A-Za-z0-9_-]{43})\n$`)
}

// wantLinkPrinted fails the test unless r exited 0 with the one line
// made, at base, on stdout, and on stderr the operator's one record, msg,
// with fields, which holds no token; and returns the token.
func wantLinkPrinted(t *testing.T, r result, base, made, msg string, fields map[string]string) string {
	t.Helper()
	m := linkLine(t, base, made).FindStringSubmatch(r.stdout)
	if r.code != 0 || m == nil {
		t.Fatalf("exit %d, stdout %q, stderr %q; want 0 and one line: %s ... %s/link/<43 characters>", r.code, r.stdout,
			r.stderr, made, base)
	}
	wantSaidLogging(t, r, r.stdout, logged{level: "INFO", msg: msg, fields: fields})
	if strings.Contains(r.stderr, m[1]) {
		t.Errorf("stderr holds the token: %s", r.stderr)
	}
	return m[1]
}

// storedLinks returns how many links the database of state holds, and
// how many of them are stored as the SHA-256 of tok's bytes.
func storedLinks(t *testing.T, state, tok string) (int, int) {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(tok)
	if err != nil {
		t.Fatalf("the token is not base64url: %v", err)
	}
	digest := sha256.Sum256(raw)
	return query(t, state, `SELECT count(*) FROM one_time_links`),
		query(t, state, `SELECT count(*) FROM one_time_links WHERE token_hash = ?`, digest[:])
}

// publicIDOf returns the public ID of the account name in the database of
// state.
func publicIDOf(t *testing.T, state, name string) string {
	t.Helper()
	var id string
	withStore(t, state, func(db *store.Store) {
		if err := db.DB().QueryRowContext(t.Context(), `SELECT public_id FROM users WHERE username = ?`, name).Scan(&id); err != nil {
			t.Fatal(err)
		}
	})
	return id
}

func TestUserCreatePrintsLink(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	s.migrate(t)
	base := s.env["PISATI_SERVER_BASE_URL"]

	r := s.run(t, "user", "create", "alice", "--role", "admin")
	tok := wantLinkPrinted(t, r, base, "Created the account alice (admin).",
		"account made with pisati user create, with a one-time link that sets it up", map[string]string{
			"account": publicIDOf(t, s.state, "alice"), "role": "admin",
		})
	if n := query(t, s.state, `SELECT count(*) FROM users WHERE username = 'alice' AND role = 'admin' AND state = 'active'
		AND origin = 'cli' AND password_hash IS NULL AND totp_secret IS NULL AND enrolled_at IS NULL`); n != 1 {
		t.Error("alice is not an active admin the CLI made, with no sign-in method, not yet set up")
	}
	if n := query(t, s.state, `SELECT count(*) FROM passkeys`) + query(t, s.state, `SELECT count(*) FROM oidc_identities`); n != 0 {
		t.Error("alice has a passkey or a provider")
	}
	if all, hashed := storedLinks(t, s.state, tok); all != 1 || hashed != 1 {
		t.Errorf("the database holds %d links, %d of them the token's SHA-256; want the one, by its hash", all, hashed)
	}
	raw, err := base64.RawURLEncoding.DecodeString(tok)
	if err != nil {
		t.Fatalf("the token is not base64url: %v", err)
	}
	digest := sha256.Sum256(raw)
	db := store.DatabasePath(stateDir(t, s.state))
	disk := readFile(t, db)
	if _, err := os.Stat(db + "-wal"); err == nil {
		disk = append(disk, readFile(t, db+"-wal")...)
	}
	if !bytes.Contains(disk, digest[:]) {
		t.Fatal("the search does not find the link's hash, so it proves nothing")
	}
	if bytes.Contains(disk, []byte(tok)) || bytes.Contains(disk, raw) {
		t.Error("the database holds the token itself")
	}

	r = s.run(t, "user", "create", "bob")
	wantLinkPrinted(t, r, base, "Created the account bob (user).",
		"account made with pisati user create, with a one-time link that sets it up", map[string]string{"role": "user"})
}

func TestUserCreateRefuses(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	s.mustRun(t, "migrate")
	s.mustRun(t, "user", "create", "olga", "--role", "owner")
	for _, tc := range []struct {
		args []string
		line string
	}{
		{[]string{"oscar", "--role", "owner"}, "pisati: the site has an owner already, so oscar cannot be made its owner. " +
			"Make oscar with another role. Once it has set up how it signs in, pisati user transfer-owner oscar makes it " +
			"the owner."},
		{[]string{"olga"}, "pisati: the username olga is taken, or was used by an account that was deleted. Choose another."},
		{[]string{"Bad_Name"}, `pisati: "Bad_Name" cannot be a username: a username holds only the letters a to z, ` +
			`digits and single hyphens, not at the start or end.`},
		{[]string{"x"}, `pisati: "x" cannot be a username: a username has 2 to 30 characters.`},
		{[]string{"admin"}, "pisati: admin cannot be a username: Pisati keeps that name for itself. Choose another."},
		{[]string{"rolf", "--role", "root"}, `pisati: "root" is not a role. Give user, trusted, admin or owner.`},
	} {
		wantRefused(t, s.run(t, append([]string{"user", "create"}, tc.args...)...), tc.line)
	}
	if n := query(t, s.state, `SELECT count(*) FROM users`); n != 1 {
		t.Errorf("%d accounts, want olga alone", n)
	}
	if n := query(t, s.state, `SELECT count(*) FROM one_time_links`); n != 1 {
		t.Errorf("%d links, want olga's alone", n)
	}
}

// TestUserCreateInSingleMode: on a single site, pisati user create makes
// the first account, and no other once one exists.
func TestUserCreateInSingleMode(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	s.mustRun(t, "migrate")
	s.env["PISATI_SITE_MODE"] = "single"
	s.mustRun(t, "user", "create", "olga", "--role", "owner")
	wantRefused(t, s.run(t, "user", "create", "alice"),
		"pisati: No account was made: site.mode is single, and the site has its one account.")
	if n := query(t, s.state, `SELECT count(*) FROM users`); n != 1 {
		t.Errorf("%d accounts in single mode, want olga alone", n)
	}
}

func TestUserReset(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	s.mustRun(t, "migrate")
	base := s.env["PISATI_SERVER_BASE_URL"]
	carl := makeAccount(t, s, "carl", account.RoleUser, account.StateActive)
	execIn(t, s.state, `UPDATE users SET password_hash = '$argon2id$v=19$m=65536,t=2,p=1$c2FsdA$aGFzaA',
		totp_secret = x'0102', enrolled_at = 1 WHERE id = ?`, carl.ID)

	r := s.run(t, "user", "reset", "carl")
	first := wantLinkPrinted(t, r, base, "Made a link that resets the password of the account carl.",
		"reset link made with pisati user reset; the account changes only once the link is used",
		map[string]string{"account": carl.PublicID.String(), "reset": "password"})
	if n := query(t, s.state, `SELECT count(*) FROM users WHERE id = ? AND password_hash IS NOT NULL AND totp_secret IS NOT NULL`,
		carl.ID); n != 1 {
		t.Error("the reset changed the account before its link was used")
	}
	if n := query(t, s.state, `SELECT count(*) FROM security_events WHERE user_id = ? AND kind = 'reset'`, carl.ID); n != 0 {
		t.Error("the reset is recorded before its link was used")
	}
	r = s.run(t, "user", "reset", "carl", "--methods")
	second := wantLinkPrinted(t, r, base, "Made a link that resets every way the account carl signs in.",
		"reset link made with pisati user reset; the account changes only once the link is used",
		map[string]string{"account": carl.PublicID.String(), "reset": "methods"})
	if all, hashed := storedLinks(t, s.state, second); all != 1 || hashed != 1 {
		t.Errorf("the database holds %d links, %d of them the second's; want the second alone", all, hashed)
	}
	if _, hashed := storedLinks(t, s.state, first); hashed != 0 {
		t.Error("the first link is still stored")
	}
}

// TestUserResetNow: --now resets at once, records the reset then, and
// prints the one line with the link, which sets the account up again;
// stderr holds the session ends and the reset's record alone, and no
// token; --methods with it removes every method.
func TestUserResetNow(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	s.mustRun(t, "migrate")
	base := s.env["PISATI_SERVER_BASE_URL"]
	carl := makeAccount(t, s, "carl", account.RoleUser, account.StateActive)
	execIn(t, s.state, `UPDATE users SET password_hash = '$argon2id$v=19$m=65536,t=2,p=1$c2FsdA$aGFzaA',
		totp_secret = x'0102', enrolled_at = 1 WHERE id = ?`, carl.ID)
	for i := range 2 {
		var b [16]byte
		b[0] = byte(i + 1)
		session, err := account.NewPublicID(b)
		if err != nil {
			t.Fatal(err)
		}
		execIn(t, s.state, `INSERT INTO sessions (public_id, id_hash, user_id, method, role_seen, agent_browser,
			agent_system, signed_in_at, created_at, last_seen_at, expires_at)
			VALUES (?, ?, ?, 'password+totp', 'user', 'other', 'other', 1, 1, 1, 9999999999999)`,
			session.String(), []byte{byte(i + 1)}, carl.ID)
	}
	execIn(t, s.state, `INSERT INTO device_cookies (token_hash, user_id, created_at, expires_at) VALUES (x'aa', ?, 1, 9999999999999)`,
		carl.ID)

	r := s.run(t, "user", "reset", "carl", "--now")
	m := linkLine(t, base, "Reset the password of the account carl at once, and made a link that sets a new one.").
		FindStringSubmatch(r.stdout)
	if r.code != 0 || m == nil {
		t.Fatalf("exit %d, stdout %q, stderr %q; want 0 and the one line", r.code, r.stdout, r.stderr)
	}
	wantSaidLogging(t, r, r.stdout, append(endedRecords(carl.PublicID, "the account's sign-in was reset at once by the operator", 2),
		logged{
			level: "INFO", msg: "sign-in reset at once with pisati user reset --now; the link sets it up again",
			fields: map[string]string{"account": carl.PublicID.String(), "reset": "password"},
		})...)
	if strings.Contains(r.stderr, m[1]) {
		t.Errorf("stderr holds the token: %s", r.stderr)
	}
	if n := query(t, s.state, `SELECT count(*) FROM users WHERE id = ? AND password_hash IS NULL AND totp_secret IS NOT NULL`,
		carl.ID); n != 1 {
		t.Error("the reset at once kept the password, or took the app")
	}
	if n := query(t, s.state, `SELECT count(*) FROM sessions WHERE user_id = ?`, carl.ID) +
		query(t, s.state, `SELECT count(*) FROM device_cookies WHERE user_id = ?`, carl.ID); n != 0 {
		t.Errorf("%d sessions or browsers of carl are left, want none", n)
	}
	if n := query(t, s.state, `SELECT count(*) FROM security_events WHERE user_id = ? AND kind = 'reset' AND detail = 'password'
		AND actor = 'operator-cli'`, carl.ID); n != 1 {
		t.Errorf("%d reset events of the password by the operator, want 1", n)
	}
	if all, hashed := storedLinks(t, s.state, m[1]); all != 1 || hashed != 1 {
		t.Errorf("the database holds %d links, %d of them the printed one's; want it alone", all, hashed)
	}

	r = s.run(t, "user", "reset", "carl", "--now", "--methods")
	m = linkLine(t, base, "Reset every way the account carl signs in at once, and made a link that sets them up again.").
		FindStringSubmatch(r.stdout)
	if r.code != 0 || m == nil {
		t.Fatalf("exit %d, stdout %q, stderr %q; want 0 and the one line", r.code, r.stdout, r.stderr)
	}
	wantSaidLogging(t, r, r.stdout, logged{
		level:  "INFO",
		msg:    "sign-in reset at once with pisati user reset --now; the link sets it up again",
		fields: map[string]string{"account": carl.PublicID.String(), "reset": "methods"},
	})
	if n := query(t, s.state, `SELECT count(*) FROM users WHERE id = ? AND password_hash IS NULL AND totp_secret IS NULL`,
		carl.ID); n != 1 {
		t.Error("the reset of every method at once kept the app")
	}
	if n := query(t, s.state, `SELECT count(*) FROM security_events WHERE user_id = ? AND kind = 'reset' AND detail = 'methods'`,
		carl.ID); n != 1 {
		t.Errorf("%d reset events of every method, want 1", n)
	}
}

// TestUserResetNowMails: with an smtp section, --now queues the
// admin-reset message to the account's address, naming what it reset,
// for the next sweep of pisati serve to send; with none, nothing.
func TestUserResetNowMails(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	s.mustRun(t, "migrate")
	carl := makeAccount(t, s, "carl", account.RoleUser, account.StateActive)
	execIn(t, s.state, `UPDATE users SET password_hash = '$argon2id$v=19$m=65536,t=2,p=1$c2FsdA$aGFzaA',
		totp_secret = x'0102', enrolled_at = 1 WHERE id = ?`, carl.ID)
	execIn(t, s.state, `INSERT INTO account_addresses (user_id, address, lookup, confirmed_at) VALUES (?, x'00', ?, 1)`,
		carl.ID, make([]byte, 32))
	queued := func() int {
		t.Helper()
		return query(t, s.state, `SELECT count(*) FROM mail_outbox WHERE user_id = ?`, carl.ID)
	}
	if r := s.run(t, "user", "reset", "carl", "--now"); r.code != 0 {
		t.Fatalf("mail off: exit %d, stderr %q; want 0", r.code, r.stderr)
	}
	if n := queued(); n != 0 {
		t.Errorf("mail off: %d messages queued for carl, want none", n)
	}
	s.env["PISATI_SMTP_HOST"] = "relay.example"
	s.env["PISATI_SMTP_USERNAME"] = "pisati"
	s.env["PISATI_SMTP_SENDER"] = "noreply@blog.example"
	s.env["PISATI_SMTP_PASSWORD_FILE"] = writeSMTPPassword(t, smtpPasswordSeed+"\n", 0o400)
	if r := s.run(t, "user", "reset", "carl", "--now", "--methods"); r.code != 0 {
		t.Fatalf("mail on: exit %d, stderr %q; want 0", r.code, r.stderr)
	}
	if n := query(t, s.state, `SELECT count(*) FROM mail_outbox WHERE user_id = ? AND kind = 'admin-reset'
		AND detail = 'methods'`, carl.ID); n != 1 || queued() != 1 {
		t.Errorf("mail on: %d admin-reset messages of every method queued for carl, of %d; want the one", n, queued())
	}
}

func TestUserResetRefused(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	s.mustRun(t, "migrate")
	dana := makeAccount(t, s, "dana", account.RoleUser, account.StateActive)
	execIn(t, s.state, `UPDATE users SET password_hash = '$argon2id$v=19$m=65536,t=2,p=1$c2FsdA$aGFzaA' WHERE id = ?`, dana.ID)
	erik := makeAccount(t, s, "erik", account.RoleUser, account.StateActive)
	execIn(t, s.state, `INSERT INTO passkeys (public_id, user_id, credential_id, credential, name, created_at)
		VALUES ('p1', ?, x'01', x'00', 'Passkey', 1)`, erik.ID)
	makeAccount(t, s, "fay", account.RoleUser, account.StateDisabled)
	makeAccount(t, s, "gus", account.RoleUser, account.StateActive)
	for _, tc := range []struct {
		args []string
		line string
	}{
		{[]string{"dana"}, "pisati: the password of dana cannot be reset alone, because dana has no authenticator app " +
			"and no passkey beside its password. Run pisati user reset dana --methods instead, which resets every way dana " +
			"signs in."},
		{[]string{"erik"}, "pisati: the password of erik cannot be reset alone, because erik has no password. Run " +
			"pisati user reset erik --methods instead, which resets every way erik signs in."},
		{[]string{"gus"}, "pisati: the account gus is not set up yet, so it has no password to reset. Run pisati user " +
			"reset gus --methods instead, which makes a new link to set it up."},
		{[]string{"fay", "--methods"}, "pisati: the account fay is turned off, so it could not use a reset link. Turn it " +
			"on first, with pisati user enable fay, then run this command again."},
		{[]string{"fay", "--now"}, "pisati: the account fay is turned off, so it could not use a reset link. Turn it " +
			"on first, with pisati user enable fay, then run this command again."},
		{[]string{"dana", "--now"}, "pisati: the password of dana cannot be reset alone, because dana has no authenticator app " +
			"and no passkey beside its password. Run pisati user reset dana --methods instead, which resets every way dana " +
			"signs in."},
		{[]string{"nobody-here"}, "pisati: there is no account with the username nobody-here. Run pisati user list to " +
			"see every account."},
	} {
		wantRefused(t, s.run(t, append([]string{"user", "reset"}, tc.args...)...), tc.line)
	}
	if n := query(t, s.state, `SELECT count(*) FROM one_time_links`); n != 0 {
		t.Errorf("the refusals made %d links", n)
	}
	if n := query(t, s.state, `SELECT count(*) FROM users WHERE id = ? AND password_hash IS NOT NULL`, dana.ID); n != 1 {
		t.Error("a refused reset at once removed dana's password")
	}
	r := s.run(t, "user", "reset", "dana", "--methods")
	if r.code != 0 {
		t.Errorf("a reset of every method of dana: exit %d, %q", r.code, r.stderr)
	}
}

// TestUserResetRefusedWhileAWayIsKept: while password sign-in is off, a
// reset of the password alone is refused for an account that keeps a way
// to sign in, a passkey or a link to the provider the site offers, as its
// link would set up nothing; a link to a provider the site no longer
// offers is no way in, and its reset is made.
func TestUserResetRefusedWhileAWayIsKept(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	s.env["PISATI_AUTH_PASSWORD_SIGN_IN"] = "off-passkeys-only"
	s.mustRun(t, "migrate")
	gil := makeAccount(t, s, "gil", account.RoleUser, account.StateActive)
	execIn(t, s.state, `UPDATE users SET password_hash = '$argon2id$v=19$m=65536,t=2,p=1$c2FsdA$aGFzaA' WHERE id = ?`, gil.ID)
	execIn(t, s.state, `INSERT INTO passkeys (public_id, user_id, credential_id, credential, name, created_at)
		VALUES ('p1', ?, x'01', x'00', 'Passkey', 1)`, gil.ID)
	want := "pisati: the password of gil cannot be reset alone, because password sign-in is off (auth.password_sign_in) " +
		"and gil still has a passkey or a link to the OIDC provider to sign in with, so the link would set up nothing. " +
		"Run pisati user reset gil --methods instead, which resets every way gil signs in."
	wantRefused(t, s.run(t, "user", "reset", "gil"), want)
	wantRefused(t, s.run(t, "user", "reset", "gil", "--now"), want)
	if n := query(t, s.state, `SELECT count(*) FROM one_time_links`); n != 0 {
		t.Errorf("the refusals made %d links", n)
	}
	if r := s.run(t, "user", "reset", "gil", "--methods"); r.code != 0 {
		t.Errorf("a reset of every method of gil: exit %d, %q", r.code, r.stderr)
	}

	hal := makeAccount(t, s, "hal", account.RoleUser, account.StateActive)
	execIn(t, s.state, `UPDATE users SET password_hash = '$argon2id$v=19$m=65536,t=2,p=1$c2FsdA$aGFzaA',
		totp_secret = x'00' WHERE id = ?`, hal.ID)
	execIn(t, s.state, `INSERT INTO oidc_identities (user_id, issuer, subject, created_at)
		VALUES (?, 'https://id.example', 'hal', 1)`, hal.ID)
	if r := s.run(t, "user", "reset", "hal"); r.code != 0 {
		t.Errorf("a reset of the password of hal, linked to a provider the site does not offer: exit %d, %q", r.code,
			r.stderr)
	}
}

// TestServeLogsNoToken: serve's access log names the pattern of a link's
// path, never its token, for an answer the routes never see, such as the
// refusal of a post with neither Sec-Fetch-Site nor Origin, as well as for
// the link's page.
func TestServeLogsNoToken(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	s.migrate(t)
	tok := wantLinkPrinted(t, s.run(t, "user", "create", "ruth"), s.env["PISATI_SERVER_BASE_URL"],
		"Created the account ruth (user).", "account made with pisati user create, with a one-time link that sets it up",
		map[string]string{"role": "user"})
	v := s.serve(t)
	page := fmt.Sprintf("http://127.0.0.1:%d/link/%s", s.public, tok)
	if status, _ := get(t, http.MethodPost, page); status != http.StatusForbidden {
		t.Errorf("a POST with no browser's headers = %d, want 403", status)
	}
	if status, _ := get(t, http.MethodGet, page); status != http.StatusOK {
		t.Errorf("the link's page = %d, want 200", status)
	}
	if code := v.stop(); code != 0 {
		t.Fatalf("serve exited %d", code)
	}
	answered := v.stdout.logged(t, "request answered")
	var paths []string
	for _, rec := range answered {
		if rec["path"] != "/healthz" {
			paths = append(paths, fmt.Sprint(rec["method"], " ", rec["path"], " ", rec["status"]))
		}
	}
	if want := []string{"POST /link/{token} 403", "GET /link/{token} 200"}; !slices.Equal(paths, want) {
		t.Errorf("serve logged %q, want %q", paths, want)
	}
	if strings.Contains(v.stdout.String(), tok) || strings.Contains(v.stderr.String(), tok) {
		t.Error("serve's log holds the token")
	}
}

// TestUserResetSeesTheOfferedIssuer: while password sign-in is off, a
// link to the provider at the issuer the site offers is a way in that a
// reset of the password alone would leave, so the reset is refused; a
// link to a provider at an issuer the site no longer offers is none, and
// the reset goes through.
func TestUserResetSeesTheOfferedIssuer(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	s.env["PISATI_AUTH_PASSWORD_SIGN_IN"] = "off-passkeys-only"
	withProvider(s, "https://new.example", writeClientSecret(t, clientSecretSeed+"\n", 0o400))
	s.mustRun(t, "migrate")
	for _, tc := range []struct {
		name, issuer string
		refused      bool
	}{
		{"ivy", "https://old.example", false},
		{"jon", "https://new.example", true},
	} {
		a := makeAccount(t, s, tc.name, account.RoleUser, account.StateActive)
		execIn(t, s.state, `UPDATE users SET password_hash = '$argon2id$v=19$m=65536,t=2,p=1$c2FsdA$aGFzaA',
			totp_secret = x'00' WHERE id = ?`, a.ID)
		execIn(t, s.state, `INSERT INTO oidc_identities (user_id, issuer, subject, created_at) VALUES (?, ?, ?, 1)`,
			a.ID, tc.issuer, tc.name)
		if r := s.run(t, "user", "reset", tc.name); (r.code != 0) != tc.refused {
			t.Errorf("a reset of the password of %s, linked at %s while the site offers https://new.example: "+
				"exit %d, %q; want refused %t", tc.name, tc.issuer, r.code, r.stderr, tc.refused)
		}
	}
}
