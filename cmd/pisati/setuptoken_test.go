// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"encoding/base64"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/divbast/pisati/internal/config"

	"github.com/divbast/pisati/internal/core/account"
	"github.com/divbast/pisati/internal/testtier"
)

// The setup tokens the tests write: text, so that a leak of one is easy
// to see, spelt in base64 at run time, so that no spelling of a token sits
// in the source. shortSetupSeed is a byte too short.
const (
	setupSeed      = "cmd-setup-token-for-the-tests-32"
	shortSetupSeed = "thirty-one-bytes-of-setup-token"
)

// setupText is seed as openssl rand -base64 writes it: standard base64,
// padded, and a newline.
func setupText(seed string) string {
	return base64.StdEncoding.EncodeToString([]byte(seed)) + "\n"
}

// writeSetupToken writes text to the file setup-token in a new directory,
// mode mode, and returns its path.
func writeSetupToken(t *testing.T, text string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "setup-token")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
	return path
}

// withSetupToken gives s a setup token, in a file setup.token_file names,
// with which its pages serve while it has no owner.
func withSetupToken(t *testing.T, s *site) {
	t.Helper()
	s.env["PISATI_SETUP_TOKEN_FILE"] = writeSetupToken(t, setupText(setupSeed), 0o400)
}

// setupCredential writes text to the credential pisati-setup-token, mode
// 0400, in a new credentials directory, which s's environment names.
func setupCredential(t *testing.T, s *site, text string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "pisati-setup-token"), []byte(text), 0o400); err != nil {
		t.Fatal(err)
	}
	s.env["CREDENTIALS_DIRECTORY"] = dir
}

// mustHoldNoToken fails the test if what holds a spelling of seed.
func mustHoldNoToken(t *testing.T, what, got, seed string) {
	t.Helper()
	b := []byte(seed)
	for _, s := range []string{seed, base64.StdEncoding.EncodeToString(b), base64.RawURLEncoding.EncodeToString(b)} {
		if strings.Contains(got, s) {
			t.Errorf("%s holds the setup token as %q:\n%s", what, s, got)
		}
	}
}

// mustRefuseBeforeState fails the test unless serve, which ended with r,
// exited 1 with want as its one line on stderr, started nothing, and left
// the state directory state as it found it, empty.
func mustRefuseBeforeState(t *testing.T, r result, state, want string) {
	t.Helper()
	if r.code != 1 || r.line(t) != want {
		t.Errorf("serve = %d, %q; want 1, %q", r.code, r.stderr, want)
	}
	mustNotHaveStarted(t, r)
	if entries, err := os.ReadDir(state); err != nil || len(entries) != 0 {
		t.Errorf("the state directory holds %v (%v), want nothing: the token is read first", entries, err)
	}
}

// TestServeRefusesShortSetupToken gives serve a setup token of 31 bytes,
// from a file and from the credential: it exits 1 before it touches the
// state directory, naming where the token is and how to make one, never
// the token.
func TestServeRefusesShortSetupToken(t *testing.T) {
	testtier.Slow(t)
	t.Run("in a file", func(t *testing.T) {
		s := newEmptySite(t)
		s.env["PISATI_SETUP_TOKEN_FILE"] = writeSetupToken(t, setupText(shortSetupSeed), 0o400)
		holdPorts(t, s)
		r := s.run(t, "serve")
		// The approved line exactly, with no full stop after the command.
		mustRefuseBeforeState(t, r, s.state, "pisati: the setup token in the file that setup.token_file "+
			"(PISATI_SETUP_TOKEN_FILE) names is too short. It must hold at least 32 random bytes, written in base64. "+
			"Make one with: openssl rand -base64 32")
		mustHoldNoToken(t, "serve's output", r.stdout+r.stderr, shortSetupSeed)
	})
	t.Run("in the credential", func(t *testing.T) {
		s := newEmptySite(t)
		setupCredential(t, s, setupText(shortSetupSeed))
		holdPorts(t, s)
		r := s.run(t, "serve")
		mustRefuseBeforeState(t, r, s.state, "pisati: the setup token in the credential pisati-setup-token is too short. "+
			"It must hold at least 32 random bytes, written in base64. Make one with: openssl rand -base64 32")
		mustHoldNoToken(t, "serve's output", r.stdout+r.stderr, shortSetupSeed)
	})
}

// TestServeRefusesSetupTokenFiles gives serve a setup token's file it
// cannot use: each refusal names the file and what to do, before the state
// directory is touched, and never shows what the file holds.
func TestServeRefusesSetupTokenFiles(t *testing.T) {
	testtier.Slow(t)
	const named = "the setup token file %s, which setup.token_file (PISATI_SETUP_TOKEN_FILE) names"
	// 32 bytes whose base64 starts with "/", so that it reads as a path.
	asPath := base64.StdEncoding.EncodeToString(append([]byte{0xff}, "pisati-token-given-as-its-path!"...))
	for _, tc := range []struct {
		name string
		file func(t *testing.T) string
		want func(path string) string
		hide string
	}{
		{
			name: "not base64",
			file: func(t *testing.T) string { return writeSetupToken(t, "not base64!\n", 0o400) },
			want: func(string) string {
				return "pisati: the setup token in the file that setup.token_file (PISATI_SETUP_TOKEN_FILE) names is not " +
					"written in base64, on one line. Pisati does not show what it holds. It must hold at least 32 random " +
					"bytes, written in base64. Make one with: openssl rand -base64 32"
			},
			hide: "not base64!",
		},
		{
			name: "zero bytes",
			file: func(t *testing.T) string {
				return writeSetupToken(t, base64.StdEncoding.EncodeToString(make([]byte, 32))+"\n", 0o400)
			},
			want: func(string) string {
				return "pisati: the setup token in the file that setup.token_file (PISATI_SETUP_TOKEN_FILE) names holds " +
					"only zero bytes, which are not random. It must hold at least 32 random bytes, written in base64. " +
					"Make one with: openssl rand -base64 32"
			},
		},
		{
			name: "no such file",
			file: func(t *testing.T) string { return filepath.Join(t.TempDir(), "absent") },
			want: func(path string) string {
				return "pisati: Pisati cannot read " + fmt.Sprintf(named, path) + ", because there is no such file. Check " +
					"that it names the file that holds the setup token, or remove the setting once the site is set up."
			},
		},
		{
			name: "a directory",
			file: func(t *testing.T) string { return t.TempDir() },
			want: func(path string) string {
				return "pisati: Pisati cannot use " + fmt.Sprintf(named, path) + ", because it is not a regular file. " +
					"Give the path of the regular file that holds the setup token."
			},
		},
		{
			name: "its group may change it",
			file: func(t *testing.T) string { return writeSetupToken(t, setupText(setupSeed), 0o620) },
			want: func(path string) string {
				return "pisati: Pisati cannot use " + fmt.Sprintf(named, path) + ", because its mode, 0620, lets users " +
					"other than its owner change it. Give it mode 0400, or 0440 to let its group read it, and make the " +
					"user or the group that runs Pisati its owner."
			},
			hide: setupSeed,
		},
		{
			name: "too large",
			file: func(t *testing.T) string { return writeSetupToken(t, strings.Repeat("A", 1025), 0o400) },
			want: func(path string) string {
				return "pisati: Pisati cannot use " + fmt.Sprintf(named, path) + ", because it holds more than 1,024 " +
					"bytes, which is far more than a setup token needs. Check that it is the right file. Pisati does not " +
					"show what it holds."
			},
		},
		{
			name: "the token in the path's place",
			file: func(*testing.T) string { return asPath },
			want: func(string) string {
				return "pisati: setup.token_file (PISATI_SETUP_TOKEN_FILE) reads as a setup token, not as the path of a " +
					"file. Set it to the full path of the file that holds the setup token. Pisati does not show the " +
					"value, because it may be the token itself."
			},
			hide: asPath[1:],
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newEmptySite(t)
			path := tc.file(t)
			s.env["PISATI_SETUP_TOKEN_FILE"] = path
			holdPorts(t, s)
			r := s.run(t, "serve")
			mustRefuseBeforeState(t, r, s.state, tc.want(path))
			if tc.hide != "" && strings.Contains(r.stdout+r.stderr, tc.hide) {
				t.Errorf("serve's output shows what the file holds:\n%s%s", r.stdout, r.stderr)
			}
		})
	}
}

// TestNotSetUpPage serves a site with no setup token and no owner: serve
// warns, as it starts, that the site is not set up, naming the setting
// and the command that set it up; its pages answer 503, saying so, while
// a path no page has is the 404 page, as is the setup page; and the link
// that pisati user create prints for an owner is served all the same.
func TestNotSetUpPage(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	v := s.serve(t)
	found := v.stdout.logged(t, "site not set up")
	if len(found) != 1 || found[0]["level"] != "WARN" ||
		found[0]["fix"] != "set setup.token_file (PISATI_SETUP_TOKEN_FILE), or run pisati user create <name> --role owner" {
		t.Errorf("serve logged %v, want one warning naming the setting and the command", found)
	}
	if got := v.stdout.logged(t, "setup token no longer needed"); len(got) != 0 {
		t.Errorf("serve logged %v, with no token to need", got)
	}
	public := fmt.Sprintf("http://127.0.0.1:%d", s.public)
	for _, tc := range []struct {
		path   string
		status int
		holds  string
	}{
		{"/", http.StatusServiceUnavailable, "This site isn&#39;t set up yet"},
		{"/login", http.StatusServiceUnavailable, "This site isn&#39;t set up yet"},
		{"/nope", http.StatusNotFound, "Page not found"},
		{"/setup", http.StatusNotFound, "Page not found"},
	} {
		status, body := get(t, http.MethodGet, public+tc.path)
		if status != tc.status || !strings.Contains(body, tc.holds) {
			t.Errorf("GET %s = %d, want %d with %q:\n%s", tc.path, status, tc.status, tc.holds, body)
		}
	}

	made := s.mustRun(t, "user", "create", "oscar", "--role", "owner")
	_, tok, ok := strings.Cut(strings.TrimSpace(made.stdout), "/link/")
	if !ok {
		t.Fatalf("pisati user create printed %q, with no link", made.stdout)
	}
	if status, body := get(t, http.MethodGet, public+"/link/"+tok); status != http.StatusOK ||
		!strings.Contains(body, "Set up sign-in for oscar") {
		t.Errorf("GET of the owner's link = %d, want 200 with its page:\n%s", status, body)
	}
	if code := v.stop(); code != 0 {
		t.Errorf("serve exited %d", code)
	}

	// Started again with that owner not yet set up, serve names the fix
	// that works: a setup token would make no second owner, nor would
	// pisati user create.
	v = s.serve(t)
	found = v.stdout.logged(t, "site not set up")
	if len(found) != 1 || found[0]["level"] != "WARN" || found[0]["fix"] != "the site has an owner that has not set up "+
		"how it signs in. Run pisati user list to find the owner, then pisati user reset <name> --methods, which "+
		"prints a new link that sets it up" {
		t.Errorf("serve logged %v, want one warning naming pisati user list and pisati user reset --methods", found)
	}
	if code := v.stop(); code != 0 {
		t.Errorf("serve exited %d", code)
	}
}

// TestSetupGoneOnceOwner serves a site given a setup token: with no owner,
// its setup page is served, and serve says nothing of it as it starts;
// once an owner has set up how it signs in, serve says, as it starts, that
// the token is no longer needed, naming its setting, or its credential,
// and the setup page is the 404 page. Neither holds the token.
func TestSetupGoneOnceOwner(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	withSetupToken(t, s)
	public := fmt.Sprintf("http://127.0.0.1:%d", s.public)

	v := s.serve(t)
	for _, msg := range []string{"site not set up", "setup token no longer needed"} {
		if got := v.stdout.logged(t, msg); len(got) != 0 {
			t.Errorf("serve logged %v before the site is set up, with a token", got)
		}
	}
	if status, body := get(t, http.MethodGet, public+"/setup"); status != http.StatusOK || !strings.Contains(body, "Set up this site") {
		t.Errorf("GET /setup with a token = %d, want 200 with the setup page:\n%s", status, body)
	}
	if code := v.stop(); code != 0 {
		t.Errorf("serve exited %d", code)
	}
	mustHoldNoToken(t, "serve's output", v.stdout.String()+v.stderr.String(), setupSeed)

	owner := makeAccount(t, s, "olga", account.RoleOwner, account.StateActive)
	execIn(t, s.state, `UPDATE users SET enrolled_at = created_at WHERE id = ?`, owner.ID)
	for _, tc := range []struct {
		name      string
		configure func()
		key, want string
	}{
		{"the file", func() {}, "setting", "setup.token_file (PISATI_SETUP_TOKEN_FILE)"},
		{"the credential", func() {
			delete(s.env, "PISATI_SETUP_TOKEN_FILE")
			setupCredential(t, s, setupText(setupSeed))
		}, "credential", "pisati-setup-token"},
	} {
		tc.configure()
		v := s.serve(t)
		found := v.stdout.logged(t, "setup token no longer needed")
		if len(found) != 1 || found[0]["level"] != "INFO" || found[0][tc.key] != tc.want {
			t.Errorf("%s: serve logged %v, want one record naming %s %q", tc.name, found, tc.key, tc.want)
		}
		if status, _ := get(t, http.MethodGet, public+"/setup"); status != http.StatusNotFound {
			t.Errorf("%s: GET /setup once the owner is set up = %d, want 404", tc.name, status)
		}
		if code := v.stop(); code != 0 {
			t.Errorf("%s: serve exited %d", tc.name, code)
		}
		mustHoldNoToken(t, "serve's output", v.stdout.String()+v.stderr.String(), setupSeed)
	}
}

// TestServeWarnsOfASharedSetupToken gives serve a setup token's file that
// others can read: it serves, and warns, naming the file and the fix.
func TestServeWarnsOfASharedSetupToken(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	path := writeSetupToken(t, setupText(setupSeed), 0o444)
	s.env["PISATI_SETUP_TOKEN_FILE"] = path
	v := s.serve(t)
	found := v.stdout.logged(t, "setup token file readable by others")
	if len(found) != 1 || found[0]["level"] != "WARN" || found[0]["path"] != path ||
		!strings.Contains(fmt.Sprint(found[0]["fix"]), "Give it mode 0400") {
		t.Errorf("serve logged %v, want one warning naming the file and the fix", found)
	}
	if code := v.stop(); code != 0 {
		t.Errorf("serve exited %d", code)
	}
}

// TestServeTellsOfPasskeysOff: a site served at an IP address offers no
// passkeys, as a browser refuses a passkey's ceremony there, and serve
// says so once as it starts, naming the setting; a site served at a
// domain name says nothing of it.
func TestServeTellsOfPasskeysOff(t *testing.T) {
	testtier.Slow(t)
	for base, want := range map[string]int{"http://127.0.0.1:%d": 1, "http://localhost:%d": 0} {
		s := newSite(t)
		s.env["PISATI_SERVER_BASE_URL"] = fmt.Sprintf(base, s.public)
		v := s.serve(t)
		found := v.stdout.logged(t, "passkeys not offered")
		if len(found) != want {
			t.Errorf("serve at %s logged %v, want %d records of it", base, found, want)
			continue
		}
		if want == 1 && (found[0]["level"] != "INFO" || found[0]["setting"] != "server.base_url (PISATI_SERVER_BASE_URL)") {
			t.Errorf("serve at %s logged %v, want it at info, naming the setting", base, found)
		}
	}
}

// TestSetupTokenFileAtATokenLikePath: a setup token file whose path reads
// as a setup token, as a path of base64's letters alone may, is read when
// a file is there, and refused as the token itself only when none is.
func TestSetupTokenFileAtATokenLikePath(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	name := base64.StdEncoding.EncodeToString([]byte("a file name that reads as a token"))
	log := slog.New(slog.DiscardHandler)
	if _, err := loadSetupToken(t.Context(), config.FromFile{Path: name}, nil, log); err == nil ||
		!strings.Contains(err.Error(), "reads as a setup token") {
		t.Errorf("with no file there: %v, want it refused as the token itself", err)
	}
	writeMode(t, filepath.Join(dir, name), base64.StdEncoding.EncodeToString([]byte("a setup token of 32 bytes, at least"))+"\n",
		0o400)
	if tok, err := loadSetupToken(t.Context(), config.FromFile{Path: name}, nil, log); err != nil || !tok.Configured() {
		t.Errorf("with a file there: %t, %v; want the token it holds", tok.Configured(), err)
	}
}
