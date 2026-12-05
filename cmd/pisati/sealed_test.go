// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"bytes"
	"crypto/rand"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/divbast/pisati/internal/app"
	"github.com/divbast/pisati/internal/config"
	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/core/auth"
	"github.com/divbast/pisati/internal/crypto"
	"github.com/divbast/pisati/internal/store"
	"github.com/divbast/pisati/internal/testtier"
)

// withKeyring opens the database of the site s, stopped, and its keyring,
// with the main key in the file keyFile, and runs f on them.
func withKeyring(t *testing.T, s *site, keyFile string, f func(db *store.Store, k *crypto.Keyring)) {
	t.Helper()
	m, err := crypto.LoadMainKey(t.Context(), config.FromFile{Path: keyFile}, nil, nil, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatalf("LoadMainKey: %v", err)
	}
	withStore(t, s.state, func(db *store.Store) {
		k, err := crypto.OpenKeyring(t.Context(), db, m, app.SealedFields()...)
		if err != nil {
			t.Fatalf("OpenKeyring: %v", err)
		}
		f(db, k)
	})
}

// flowsOf returns the Flows of the site s's database db, sealed with k.
func flowsOf(t *testing.T, s *site, db *store.Store, k *crypto.Keyring) *app.Flows {
	t.Helper()
	base, err := config.ParseBaseURL(s.env["PISATI_SERVER_BASE_URL"])
	if err != nil {
		t.Fatal(err)
	}
	key, err := app.LoadLogKey(t.Context(), db, k, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	log, err := app.NewSecurityLog(app.SecurityLogDeps{
		Store: db, Key: key, Clock: time.Now, Rand: rand.Reader, Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		t.Fatal(err)
	}
	flows, err := app.NewFlows(db, k, log, base, time.Now, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return flows
}

// TestKeysRotateReencryptsSealedFields: after pisati keys rotate, the
// next serve re-seals every TOTP key and flow under the new data key, and
// each still opens.
func TestKeysRotateReencryptsSealedFields(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	keyFile := writeKeyFile(t, t.TempDir(), "main.key")
	s.env["PISATI_KEYS_MAIN_KEY_FILE"] = keyFile
	if code := s.serve(t).stop(); code != 0 {
		t.Fatalf("serve exited %d", code)
	}
	alice := makeAccount(t, s, "alice", account.RoleUser, account.StateActive)
	raw := make([]byte, 20)
	if _, err := rand.Read(raw); err != nil {
		t.Fatal(err)
	}
	var cookie http.Cookie
	var oldTOTP, oldFlow []byte
	withKeyring(t, s, keyFile, func(db *store.Store, k *crypto.Keyring) {
		sealed, err := k.Seal(raw, app.TOTPField().Assoc(int64(alice.ID)))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.DB().ExecContext(t.Context(), `UPDATE users SET totp_secret = ?, totp_last_step = 1 WHERE id = ?`,
			sealed, alice.ID); err != nil {
			t.Fatal(err)
		}
		if cookie, err = flowsOf(t, s, db, k).Start(t.Context(), auth.Token{}, app.FlowSecondStep, app.ForUser(alice.ID), auth.Agent{},
			&app.SecondStepState{First: app.FirstPassword}); err != nil {
			t.Fatal(err)
		}
		oldTOTP, oldFlow = sealedPair(t, db, alice.ID)
	})

	s.mustRun(t, "keys", "rotate")
	v := s.serve(t)
	within(t, "the re-encryption job is completed", func() bool {
		return query(t, s.state, `SELECT count(*) FROM river_job WHERE kind = 'crypto.reencrypt' AND state = 'completed'`) == 1
	})
	if code := v.stop(); code != 0 {
		t.Fatalf("serve exited %d", code)
	}

	withKeyring(t, s, keyFile, func(db *store.Store, k *crypto.Keyring) {
		probe, err := k.Seal([]byte("probe"), nil)
		if err != nil {
			t.Fatal(err)
		}
		totp, flow := sealedPair(t, db, alice.ID)
		for name, c := range map[string]struct{ before, after []byte }{
			"the TOTP key": {oldTOTP, totp}, "the flow": {oldFlow, flow},
		} {
			if !bytes.Equal(c.after[1:5], probe[1:5]) || bytes.Equal(c.after[1:5], c.before[1:5]) {
				t.Errorf("%s is sealed under the key %x, want the new one, %x, not the old, %x", name, c.after[1:5],
					probe[1:5], c.before[1:5])
			}
		}
		opened, err := k.Open(totp, app.TOTPField().Assoc(int64(alice.ID)))
		if err != nil || !bytes.Equal(opened, raw) {
			t.Errorf("the re-sealed TOTP key opens to other bytes, or not at all: %v", err)
		}
		tok, ok := auth.ParseToken(cookie.Value)
		if !ok {
			t.Fatal("the flow cookie holds no token")
		}
		if f, found, err := flowsOf(t, s, db, k).Load(t.Context(), tok, app.FlowSecondStep); err != nil || !found {
			t.Errorf("the re-sealed flow loads %+v, %t, %v; want it", f, found, err)
		}
	})
}

// sealedPair returns the sealed TOTP key of the account user and the
// payload of the one flow in db.
func sealedPair(t *testing.T, db *store.Store, user auth.UserID) (totp, flow []byte) {
	t.Helper()
	if err := db.DB().QueryRowContext(t.Context(), `SELECT totp_secret FROM users WHERE id = ?`, user).Scan(&totp); err != nil {
		t.Fatal(err)
	}
	if err := db.DB().QueryRowContext(t.Context(), `SELECT payload FROM flows`).Scan(&flow); err != nil {
		t.Fatal(err)
	}
	if len(totp) < 5 || len(flow) < 5 {
		t.Fatal("a sealed value shorter than its header")
	}
	return totp, flow
}

// TestServeRefusesLostDataKeys: a database that has lost its data keys,
// but holds values they sealed, is refused, naming each field, rather
// than given new keys that open none of them. The first serve has sealed
// the pepper already.
func TestServeRefusesLostDataKeys(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	if code := s.serve(t).stop(); code != 0 {
		t.Fatalf("serve exited %d", code)
	}
	alice := makeAccount(t, s, "alice", account.RoleUser, account.StateActive)
	execIn(t, s.state, `UPDATE users SET totp_secret = x'0102', totp_last_step = 1 WHERE id = ?`, alice.ID)
	execIn(t, s.state, `INSERT INTO flows (id_hash, kind, payload, agent_browser, agent_system, created_at, expires_at) VALUES (x'01', 'passkey', x'02', 'other', 'other', ?, ?)`,
		time.Now().UnixMilli(), time.Now().Add(time.Hour).UnixMilli())
	execIn(t, s.state, `DELETE FROM keyset`)

	path := store.DatabasePath(stateDir(t, s.state))
	for _, args := range [][]string{{"serve"}, {"keys", "rotate"}} {
		r := s.run(t, args...)
		if r.code != 1 {
			t.Errorf("pisati %s = %d, want 1", strings.Join(args, " "), r.code)
		}
		for _, want := range []string{
			"the database " + path + " holds values that data keys encrypted, in users.totp_secret, flows.payload, " +
				"password_pepper.sealed and security_log_key.sealed, but the row that holds those keys is gone, so the database is damaged.",
			"Restore the database from a backup, with the main key that encrypts its data keys",
		} {
			if !strings.Contains(r.stderr, want) {
				t.Errorf("pisati %s wrote %q, want it to say %q", strings.Join(args, " "), r.stderr, want)
			}
		}
		if n := query(t, s.state, `SELECT count(*) FROM keyset`); n != 0 {
			t.Errorf("pisati %s made %d keyset rows, want none", strings.Join(args, " "), n)
		}
	}
}
