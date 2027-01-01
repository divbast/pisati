// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/tink-crypto/tink-go/v2/keyset"
	tinkpb "github.com/tink-crypto/tink-go/v2/proto/tink_go_proto"
	"golang.org/x/crypto/chacha20poly1305"
	"google.golang.org/protobuf/proto"

	"github.com/pisati-platform/pisati/internal/store"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// The lines the keys commands print once they have done their work.
const (
	rewrapped = "The data keys are now encrypted with the new main key. Before you start pisati serve again, " +
		"set keys.main_key_file or PISATI_KEYS_MAIN_KEY_FILE to the new key file, " +
		"or put the new key in the credential pisati-main-key.\n"
	rotated = "A new data key is now in use.\n"
)

// mainKeyOf returns the bytes of the main key the site s uses: the file
// PISATI_KEYS_MAIN_KEY_FILE names, or else the one Pisati generated in its
// state directory. No failure prints them.
func mainKeyOf(t *testing.T, s *site) []byte {
	t.Helper()
	path, ok := s.env["PISATI_KEYS_MAIN_KEY_FILE"]
	if !ok {
		path = filepath.Join(s.state, "keys", "main.key")
	}
	// Read through a root, so that the path names a file in its directory
	// and nothing it might link out of it.
	dir, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	text, err := dir.ReadFile(filepath.Base(path))
	if err := errors.Join(err, dir.Close()); err != nil {
		t.Fatal(err)
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSuffix(string(text), "\n"))
	if err != nil || len(key) != chacha20poly1305.KeySize {
		t.Fatalf("%s does not hold a 32-byte key in base64", path)
	}
	return key
}

// keyStates returns each data key of the keyset in the site s's database,
// which it decrypts with the site's main key, as the row lists no key in
// the clear. They come in the order they were made: "primary" for the one
// that seals, "enabled" for each other key, which still opens what it
// sealed, and the status's own name for a key that is not enabled.
func keyStates(t *testing.T, s *site) []string {
	t.Helper()
	aead, err := chacha20poly1305.NewX(mainKeyOf(t, s))
	if err != nil {
		t.Fatal(err)
	}
	var states []string
	withStore(t, s.state, func(db *store.Store) {
		var row []byte
		if err := db.DB().QueryRowContext(t.Context(), `SELECT encrypted FROM keyset WHERE id = 1`).Scan(&row); err != nil {
			t.Fatalf("the keyset row: %v", err)
		}
		ek, err := keyset.NewBinaryReader(bytes.NewReader(row)).ReadEncrypted()
		if err != nil {
			t.Fatalf("the keyset row does not read as an EncryptedKeyset: %v", err)
		}
		wrapped := ek.GetEncryptedKeyset()
		if len(wrapped) < chacha20poly1305.NonceSizeX+chacha20poly1305.Overhead {
			t.Fatalf("the encrypted keyset is %d bytes long, shorter than a nonce and a tag", len(wrapped))
		}
		plain, err := aead.Open(nil, wrapped[:chacha20poly1305.NonceSizeX], wrapped[chacha20poly1305.NonceSizeX:],
			[]byte("pisati keyset"))
		if err != nil {
			t.Fatalf("the encrypted keyset does not open under the site's main key: %v", err)
		}
		ks := new(tinkpb.Keyset)
		if err := proto.Unmarshal(plain, ks); err != nil {
			t.Fatalf("the decrypted keyset is no Keyset: %v", err)
		}
		for _, k := range ks.GetKey() {
			switch {
			case k.GetStatus() != tinkpb.KeyStatusType_ENABLED:
				states = append(states, k.GetStatus().String())
			case k.GetKeyId() == ks.GetPrimaryKeyId():
				states = append(states, "primary")
			default:
				states = append(states, "enabled")
			}
		}
	})
	return states
}

func TestKeysRewrapAndRotate(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	if code := s.serve(t).stop(); code != 0 {
		t.Fatalf("serve exited %d", code)
	}
	if states := keyStates(t, s); strings.Join(states, " ") != "primary" {
		t.Errorf("the data keys are %v after the first start, want one, the primary", states)
	}

	// Rewrap from the generated key to a key file, named relative to the
	// working directory.
	dir := t.TempDir()
	t.Chdir(dir)
	newKey := writeKeyFile(t, dir, "new.key")
	if r := s.mustRun(t, "keys", "rewrap", "--new-main-key-file", "new.key"); r.stdout != rewrapped || r.stderr != "" {
		t.Errorf("pisati keys rewrap wrote %q and %q, want %q and nothing on stderr", r.stdout, r.stderr, rewrapped)
	}
	generated := filepath.Join(s.state, "keys", "main.key")
	if r := s.run(t, "serve"); r.code != 1 || !strings.HasPrefix(r.line(t), "pisati: the main key in "+generated+
		" cannot decrypt") {
		t.Errorf("serve with the old key = %d, %q; want 1, saying the key in %s cannot decrypt the data keys", r.code, r.stderr, generated)
	}

	// The new key serves, and neither command runs beside serve.
	s.env["PISATI_KEYS_MAIN_KEY_FILE"] = newKey
	v := s.serve(t)
	for _, args := range [][]string{{"keys", "rotate"}, {"keys", "rewrap", "--new-main-key-file", newKey}} {
		if r := s.run(t, args...); r.code != 1 || r.line(t) != lockedLine(s.state) {
			t.Errorf("pisati %q while serving = %d, %q; want 1, %q", args, r.code, r.stderr, lockedLine(s.state))
		}
	}
	if code := v.stop(); code != 0 {
		t.Fatalf("serve exited %d", code)
	}

	if r := s.mustRun(t, "keys", "rotate"); r.stdout != rotated || r.stderr != "" {
		t.Errorf("pisati keys rotate wrote %q and %q, want %q and nothing on stderr", r.stdout, r.stderr, rotated)
	}
	if states := keyStates(t, s); strings.Join(states, " ") != "enabled primary" {
		t.Errorf("the data keys are %v after the rotation, want the first enabled and the second the primary", states)
	}
	reencrypt := func() (state string) {
		withStore(t, s.state, func(db *store.Store) {
			if n := count(t, db, `SELECT count(*) FROM river_job WHERE kind = 'crypto.reencrypt'`); n != 1 {
				t.Errorf("%d re-encryption jobs, want 1", n)
			}
			if err := db.DB().QueryRowContext(t.Context(), `SELECT state FROM river_job WHERE kind = 'crypto.reencrypt'`).
				Scan(&state); err != nil {
				t.Fatal(err)
			}
		})
		return state
	}
	if state := reencrypt(); state != "available" {
		t.Errorf("the re-encryption job is %s after the rotation, want available", state)
	}

	// The next serve runs the re-encryption.
	v = s.serve(t)
	within(t, "the re-encryption job is completed", func() bool { return reencrypt() == "completed" })
	if code := v.stop(); code != 0 {
		t.Errorf("serve exited %d", code)
	}
}

func TestKeysMigrateFirst(t *testing.T) {
	// On a state directory nothing has used yet, rotate migrates the new
	// database, generates the main key, and makes the first data key and
	// then the second. Its log goes to stderr, its result to stdout.
	s := newEmptySite(t)
	h, stdout, stderr := s.host("keys", "rotate")
	if code := run(t.Context(), h); code != 0 {
		t.Fatalf("pisati keys rotate exited %d:\n%s", code, stderr.String())
	}
	if stdout.String() != rotated {
		t.Errorf("pisati keys rotate wrote %q to stdout, want %q", stdout.String(), rotated)
	}
	if n := len(stderr.logged(t, "main key generated on the data volume")); n != 1 {
		t.Errorf("pisati keys rotate logged %d records of the generated key to stderr, want 1:\n%s", n, stderr.String())
	}
	if states := keyStates(t, s); strings.Join(states, " ") != "enabled primary" {
		t.Errorf("the data keys are %v, want the first enabled and the second the primary", states)
	}
}

func TestKeysRewrapNeverShowsAKeyGivenAsItsFile(t *testing.T) {
	// A key pasted where the path of its file belongs. One that starts
	// with "/" reads as a full path already: this one does not, so that
	// the command would resolve it against the working directory.
	key := "/"
	for strings.HasPrefix(key, "/") {
		raw := make([]byte, 32)
		if _, err := rand.Read(raw); err != nil {
			t.Fatal(err)
		}
		key = base64.StdEncoding.EncodeToString(raw)
	}
	s := newEmptySite(t)
	t.Chdir(t.TempDir())
	r := s.run(t, "keys", "rewrap", "--new-main-key-file", key)
	want := "pisati: the value of --new-main-key-file reads as a key, not as the path of a file. Give the path of the " +
		"file that holds the new main key. Pisati does not show the value, because it may be the key itself."
	if r.code != 1 || r.line(t) != want || strings.Contains(r.stdout+r.stderr, key) {
		t.Errorf("pisati keys rewrap --new-main-key-file <a key> = %d, %q, %q; want 1, %q, and the key nowhere", r.code,
			r.stdout, r.stderr, want)
	}
	if entries, err := os.ReadDir(s.state); err != nil || len(entries) != 0 {
		t.Errorf("the state directory holds %v (%v), want nothing: the command refuses before anything else", entries, err)
	}
}

func TestKeyGivenAsAnArgumentNeverShown(t *testing.T) {
	// A key pasted with no flag before it, in place of
	// --new-main-key-file's value, which kong refuses as an argument it
	// did not expect; a key among the arguments of a command that takes
	// none; and a command line refused for another reason, which holds a
	// key as a flag's value.
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		t.Fatal(err)
	}
	key := base64.StdEncoding.EncodeToString(raw)
	for _, args := range [][]string{
		{"keys", "rewrap", key},
		{"keys", "rewrap", "--new-main-key-file", "/run/secrets/new.key", key},
		{"keys", "rotate", key + "\n"},
		// A flag's value after "=", which the parser's error may quote.
		{"keys", "rewrap", "--new-main-key-file=" + key, "and-more"},
	} {
		s := newSite(t)
		r := s.run(t, args...)
		const want = "pisati: the command line holds a value that reads as a key, where Pisati does not take one, so " +
			"Pisati does not show the command line's error. Give the path of a key file, never the key itself, as in: " +
			"pisati keys rewrap --new-main-key-file /path/to/new.key."
		if lines := strings.Split(r.stderr, "\n"); r.code != 2 || lines[0] != want || strings.Contains(r.stdout+r.stderr, strings.TrimSpace(key)) {
			t.Errorf("pisati %d arguments with a key among them = %d, %q, %q; want 2, %q first, and the key nowhere",
				len(args), r.code, r.stdout, r.stderr, want)
		}
	}
}
