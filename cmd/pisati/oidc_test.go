// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pisati-platform/pisati/internal/config"
	"github.com/pisati-platform/pisati/internal/testtier"
)

// clientSecretSeed is the client secret the tests write: text, so that a
// leak of it is easy to see.
const clientSecretSeed = "cmd-client-secret-for-the-tests"

// writeClientSecret writes text to the file oidc-client-secret in a new
// directory, mode mode, and returns its path.
func writeClientSecret(t *testing.T, text string, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "oidc-client-secret")
	writeMode(t, path, text, mode)
	return path
}

// writeMode writes text to the file at path, then gives it mode, which
// the process's umask would narrow were it given to the write.
func writeMode(t *testing.T, path, text string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

// withProvider gives s an OIDC provider at issuer, its client secret in
// the file at secret.
func withProvider(s *site, issuer, secret string) {
	s.env["PISATI_OIDC_ISSUER"] = issuer
	s.env["PISATI_OIDC_CLIENT_ID"] = "pisati"
	s.env["PISATI_OIDC_CLIENT_SECRET_FILE"] = secret
	s.env["PISATI_OIDC_NAME"] = "Example ID"
}

// TestServeRefusesClientSecretFiles gives serve a client secret's file it
// cannot use: each refusal names the file and what to do, before the
// state directory is touched, and never shows what the file holds.
func TestServeRefusesClientSecretFiles(t *testing.T) {
	testtier.Slow(t)
	const named = "the client secret file %s, which oidc.client_secret_file (PISATI_OIDC_CLIENT_SECRET_FILE) names"
	for _, tc := range []struct {
		name string
		file func(t *testing.T) string
		want string
	}{
		{
			name: "empty",
			file: func(t *testing.T) string { return writeClientSecret(t, "\n", 0o400) },
			want: "pisati: Pisati cannot use " + named + ", because it is empty. Put the client secret the provider gave " +
				"Pisati in it",
		},
		{
			name: "two lines",
			file: func(t *testing.T) string { return writeClientSecret(t, clientSecretSeed+"\nmore\n", 0o400) },
			want: "pisati: Pisati cannot use " + named + ", because it holds a character that a client secret never " +
				"holds, such as a tab or a second line. Put the client secret alone in it, on one line. Pisati does not " +
				"show what it holds",
		},
		{
			name: "others may change it",
			file: func(t *testing.T) string { return writeClientSecret(t, clientSecretSeed, 0o620) },
			want: "pisati: Pisati cannot use " + named + ", because its mode, 0620, lets users other than its owner " +
				"change it. Give it mode 0400, or 0440 to let its group read it, and make the user or the group that runs " +
				"Pisati its owner",
		},
		{
			name: "missing",
			file: func(t *testing.T) string { return filepath.Join(t.TempDir(), "none") },
			want: "pisati: Pisati cannot read " + named + ", because there is no such file. Check that it names the file " +
				"that holds the client secret the provider gave Pisati",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newEmptySite(t)
			path := tc.file(t)
			withProvider(s, "https://id.example.org", path)
			holdPorts(t, s)
			r := s.run(t, "serve")
			mustRefuseBeforeState(t, r, s.state, fmt.Sprintf(tc.want, path)+".")
			if strings.Contains(r.stdout+r.stderr, clientSecretSeed) {
				t.Error("serve's output holds the client secret")
			}
		})
	}
}

// standIn is a listener on loopback standing in for the network: it
// counts the connections made to it, and closes each at once.
type standIn struct {
	ln    net.Listener
	conns atomic.Int64
}

// newStandIn starts one, closed when the test ends.
func newStandIn(t *testing.T) *standIn {
	t.Helper()
	var lc net.ListenConfig
	ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	s := &standIn{ln: ln}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			s.conns.Add(1)
			if err := c.Close(); err != nil {
				t.Error(err)
			}
		}
	}()
	t.Cleanup(func() {
		if err := ln.Close(); err != nil && !errors.Is(err, net.ErrClosed) {
			t.Error(err)
		}
		<-done
	})
	return s
}

// postForm posts an empty form to url, as the site's own page does, and
// returns the answer's status and body.
func postForm(t *testing.T, url string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url, strings.NewReader(""))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err := errors.Join(err, resp.Body.Close()); err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(body)
}

// TestNoProviderByDefault holds the default settings to make no provider,
// and nothing that could reach one: no client, which serve would close
// as it stops.
func TestNoProviderByDefault(t *testing.T) {
	s := newSite(t)
	h, _, _ := s.host()
	cfg, _, err := loadConfig(t.Context(), h)
	if err != nil {
		t.Fatal(err)
	}
	l := &life{}
	provider, err := newProvider(t.Context(), cfg, config.Secret{}, oidcUseCases{}, h, slog.New(slog.DiscardHandler), l)
	if err != nil || provider.Offered() {
		t.Errorf("newProvider with the default settings offers a provider: %t, %v; want none", provider.Offered(), err)
	}
	if n := len(l.closers); n != 0 {
		t.Errorf("newProvider with the default settings opened %d things for serve to close, want none", n)
	}
}

// TestNoOutboundWithoutOIDC serves with the default settings, and asks
// for every page that would reach a provider: a listener standing in for
// the network sees no connection, and nor does the proxy the test
// process's environment names, which TestMain stands in for. With a provider on that listener, the
// same request reaches it, so the test sees a connection where one is
// made.
func TestNoOutboundWithoutOIDC(t *testing.T) {
	testtier.Slow(t)
	t.Run("the default settings", func(t *testing.T) {
		stand := newStandIn(t)
		s := newSite(t)
		withSetupToken(t, s)
		// Any client that honours the proxy settings, as net/http's
		// default one does, sends its every request to TestMain's proxy.
		before := proxied.Load()
		t.Cleanup(func() {
			if n := proxied.Load() - before; n != 0 {
				t.Errorf("%d connections reached the proxy the environment names, want none", n)
			}
		})
		v := s.serve(t)
		base := fmt.Sprintf("http://127.0.0.1:%d", s.public)
		if status, body := get(t, http.MethodGet, base+"/login"); status != http.StatusOK || strings.Contains(body,
			"/oidc/start") {
			t.Errorf("GET /login = %d, offering a provider: %t; want 200 and none", status, strings.Contains(body, "/oidc/start"))
		}
		if status, _ := postForm(t, base+"/oidc/start"); status != http.StatusNotFound {
			t.Errorf("POST /oidc/start = %d, want 404", status)
		}
		if status, _ := get(t, http.MethodGet, base+"/oidc/callback?code=x&state=y"); status != http.StatusNotFound {
			t.Errorf("GET /oidc/callback = %d, want 404", status)
		}
		if code := v.stop(); code != 0 {
			t.Errorf("serve = %d, want 0", code)
		}
		if n := stand.conns.Load(); n != 0 {
			t.Errorf("%d connections reached the network, want none", n)
		}
	})

	t.Run("a provider on the stand-in", func(t *testing.T) {
		stand := newStandIn(t)
		s := newSite(t)
		withSetupToken(t, s)
		withProvider(s, "http://"+stand.ln.Addr().String(), writeClientSecret(t, clientSecretSeed+"\n", 0o400))
		v := s.serve(t)
		base := fmt.Sprintf("http://127.0.0.1:%d", s.public)
		// Nothing is reached until a flow begins.
		if n := stand.conns.Load(); n != 0 {
			t.Errorf("serve reached the provider %d times as it started, want none", n)
		}
		status, body := postForm(t, base+"/oidc/start")
		if status != http.StatusOK || !strings.Contains(body, "Example ID can&#39;t be reached right now") {
			t.Errorf("POST /oidc/start = %d, want 200 saying the provider cannot be reached:\n%s", status, body)
		}
		deadline := time.Now().Add(5 * time.Second)
		for stand.conns.Load() == 0 && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		if n := stand.conns.Load(); n == 0 {
			t.Error("the provider on the stand-in saw no connection")
		}
		if code := v.stop(); code != 0 {
			t.Errorf("serve = %d, want 0", code)
		}
		if strings.Contains(v.stdout.String()+v.stderr.String(), clientSecretSeed) {
			t.Error("serve's log holds the client secret")
		}
	})
}

// TestLoadClientSecret reads the client secret from each source it may
// come from, and refuses each file it cannot use, never showing what the
// file holds.
func TestLoadClientSecret(t *testing.T) {
	logs := &stream{}
	log := slog.New(slog.NewJSONHandler(logs, nil))

	got, err := loadClientSecret(t.Context(), config.NoSecret{}, nil, log)
	if err != nil || got.Reveal() != nil {
		t.Errorf("with no provider: %v; want the zero Secret", err)
	}
	for name, text := range map[string]string{
		"bare": clientSecretSeed, "LF": clientSecretSeed + "\n",
		"CR LF": clientSecretSeed + "\r\n",
	} {
		path := writeClientSecret(t, text, 0o400)
		got, err := loadClientSecret(t.Context(), config.FromFile{Path: path}, nil, log)
		if err != nil || string(got.Reveal()) != clientSecretSeed {
			t.Errorf("%s: %v; want the secret without its line break", name, err)
		}
	}

	creds := t.TempDir()
	writeMode(t, filepath.Join(creds, "pisati-oidc-client-secret"), clientSecretSeed+"\n", 0o444)
	got, err = loadClientSecret(t.Context(), config.FromCredential{Name: "pisati-oidc-client-secret"}, os.DirFS(creds), log)
	if err != nil || string(got.Reveal()) != clientSecretSeed {
		t.Errorf("from the credential: %v; want the secret", err)
	}
	if !strings.Contains(logs.String(), `"msg":"OIDC client secret file readable by others"`) ||
		!strings.Contains(logs.String(), `"credential":"pisati-oidc-client-secret"`) {
		t.Errorf("a credential others can read was not warned of: %s", logs.String())
	}
	if _, err := loadClientSecret(t.Context(), config.FromCredential{Name: "pisati-oidc-client-secret"}, nil, log); err == nil {
		t.Error("a credential with no credentials directory was read")
	}
	if _, err := loadClientSecret(t.Context(), config.Generated{}, nil, log); err == nil {
		t.Error("a generated client secret was taken")
	}

	for name, tc := range map[string]struct {
		path func(t *testing.T) string
		want string
	}{
		"too large": {
			path: func(t *testing.T) string {
				return writeClientSecret(t, clientSecretSeed+strings.Repeat("s", 1025-len(clientSecretSeed)), 0o400)
			},
			want: "because it holds more than 1,024 bytes, which is far more than a client secret needs. Check that " +
				"it is the right file. Pisati does not show what it holds",
		},
		"a directory": {
			path: func(t *testing.T) string { return t.TempDir() },
			want: "because it is not a regular file. Give the path of the regular file that holds the client secret",
		},
		"unreadable": {
			path: func(t *testing.T) string { return writeClientSecret(t, clientSecretSeed, 0o000) },
			want: "because the operating system does not let the user that runs Pisati read it",
		},
	} {
		_, err := loadClientSecret(t.Context(), config.FromFile{Path: tc.path(t)}, nil, log)
		// Every case's file holds the seed, but the directory's: no refusal
		// shows it.
		if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), clientSecretSeed) {
			t.Errorf("%s: %v; want an error saying %q", name, err, tc.want)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := loadClientSecret(ctx, config.FromFile{Path: writeClientSecret(t, clientSecretSeed, 0o400)}, nil, log); !errors.Is(err,
		context.Canceled) {
		t.Errorf("a stopped read: %v, want context.Canceled", err)
	}
	if strings.Contains(logs.String(), clientSecretSeed) {
		t.Error("the log holds the client secret")
	}
}

// TestServeReportsBothSecretFiles: a setup token file and a client secret
// file that serve cannot use are both refused at one start, before the
// state directory is touched, each on a line of its own.
func TestServeReportsBothSecretFiles(t *testing.T) {
	testtier.Slow(t)
	s := newSite(t)
	s.env["PISATI_SETUP_TOKEN_FILE"] = writeSetupToken(t, "\n", 0o400)
	withProvider(s, "https://id.example.org", writeClientSecret(t, "\n", 0o400))
	holdPorts(t, s)
	r := s.run(t, "serve")
	for _, want := range []string{"the setup token", "the client secret file"} {
		if !strings.Contains(r.stderr, want) {
			t.Errorf("serve's refusal does not tell of %s:\n%s", want, r.stderr)
		}
	}
	if r.code != 1 {
		t.Errorf("serve = %d, want 1", r.code)
	}
}
