// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance_test

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/pisati-platform/ci/harness"
	"github.com/pisati-platform/pisati/internal/relay/relaytest"
)

// The browser suite's mail relay is the one pin of Mailpit in this
// repository: test/browser/mailpit.ts names its tag and digest, Renovate
// moves it there, and this suite reads it from that file when it runs, so
// that no second copy can drift from it.
const (
	mailpitPinFile = "../browser/mailpit.ts"
	// mailpitRegistry qualifies the image for Podman, which has no registry
	// to search for a short name.
	mailpitRegistry = "docker.io/"
)

// mailpitPin matches the pin in mailpitPinFile: the image by tag and digest.
var mailpitPin = regexp.MustCompile(`mailpitImage\s*=\s*"(axllent/mailpit:[^"@\s]+@sha256:[0-9a-f]{64})"`)

// mailpitImage returns the image Mailpit runs from, as mailpitPinFile
// pins it, and fails t, saying what is wrong, when the file or the pin in
// it cannot be read.
func mailpitImage(tb testing.TB) string {
	tb.Helper()
	text, err := os.ReadFile(mailpitPinFile)
	if err != nil {
		tb.Fatalf("the Mailpit pin cannot be read from %s: %v", mailpitPinFile, err)
	}
	found := mailpitPin.FindSubmatch(text)
	if found == nil {
		tb.Fatalf("%s holds no Mailpit image pinned as axllent/mailpit:<tag>@sha256:<digest> in mailpitImage: "+
			"the test reads the pin by that shape", mailpitPinFile)
	}
	return mailpitRegistry + string(found[1])
}

// Where each container here finds the files made for it, and the names
// those files have.
const (
	// pisatiMailDir is where Pisati finds the relay's authority and its own
	// password, in a volume mounted read-only.
	pisatiMailDir = "/run/pisati-mail"
	// relayDir is where Mailpit finds its certificate, key and sign-ins.
	relayDir = "/relay"
	// relayUser is the user name Pisati signs in to the relay with.
	relayUser = "pisati"
	// smtpPort is the port Mailpit listens on for STARTTLS, and so the one
	// Pisati's default for smtp.security = "starttls" names.
	smtpPort = 587
	// mailpitAPIPort is Mailpit's API.
	mailpitAPIPort = 8025
	// mailWithin bounds the wait for a message to reach the relay.
	mailWithin = time.Minute
)

// seedFile is one file seedVolume writes: its name, its content, its mode
// and the owner's user ID.
type seedFile struct {
	name string
	data []byte
	mode int64
	uid  int
}

// seedVolume makes a volume tb removes when it ends, puts files in it,
// and returns its mount at target, read-only. The files go in through a
// container of image, under the contract, that mounts it and has stopped,
// as withSetupTokenOf does: the engine's cp keeps a tar's owner on Docker,
// and on Podman gives each file to the container's user.
func seedVolume(ctx context.Context, tb testing.TB, e harness.Engine, image, target string, files []seedFile) harness.Mount {
	tb.Helper()
	vol, err := e.Volume(ctx, tb, "")
	if err != nil {
		tb.Fatal(err)
	}
	mount := harness.Mount{Source: vol, Target: target, Volume: true}
	copier, err := e.Start(ctx, tb, &harness.RunSpec{
		Image: image, Network: "none", Confine: harness.Contract(tmpfsSize), Mounts: []harness.Mount{mount},
		Entrypoint: []string{binary, "version"},
	})
	if err != nil {
		tb.Fatal(err)
	}
	if code, err := copier.WaitExit(ctx, harness.ServeWithin); err != nil || code != 0 {
		tb.Fatalf("the container that takes the files exited %d: %v", code, err)
	}
	var archive bytes.Buffer
	tw := tar.NewWriter(&archive)
	for _, f := range files {
		if err := tw.WriteHeader(&tar.Header{
			Typeflag: tar.TypeReg, Name: f.name, Mode: f.mode, Size: int64(len(f.data)), Uid: f.uid, Gid: f.uid,
		}); err != nil {
			tb.Fatal(err)
		}
		if _, err := tw.Write(f.data); err != nil {
			tb.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		tb.Fatal(err)
	}
	cpCtx, cancel := context.WithTimeout(ctx, copyWithin)
	defer cancel()
	cmd := exec.CommandContext(cpCtx, e.Name(), "cp", "-a", "-", copier.ID+":"+target) //nolint:gosec // G204: the engine and the container are the harness's own
	cmd.Stdin = &archive
	if out, err := cmd.CombinedOutput(); err != nil {
		tb.Fatalf("%s cp into %s: %v: %s", e.Name(), copier, err, bytes.TrimSpace(out))
	}
	mount.ReadOnly = true
	return mount
}

// logDriver returns the flags that keep a container's log whole: Podman
// in its VM logs to journald, which drops lines past a rate, and the
// checks here read the log for a password that must not be in it.
func logDriver(e harness.Engine) []string {
	if e.Name() == "podman" {
		return []string{"--log-driver", "k8s-file"}
	}
	return nil
}

// relay is a Mailpit that signs Pisati in with a password, and takes its
// mail through STARTTLS under a certificate of an authority made for the
// test.
type relay struct {
	// name is the host name Pisati reaches it by, and its certificate is for.
	name string
	// password is the one Mailpit takes, which Pisati reads from a file.
	password string
	// api is Mailpit's API from the host, empty when the network it is on
	// has no route from the host.
	api string
	c   *harness.Container
	// pisati is the mount of the files Pisati is given: the authority and
	// the password.
	pisati harness.Mount
}

// newPassword returns a new password for the relay, as long as the ones
// an operator makes.
func newPassword(tb testing.TB) string {
	tb.Helper()
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		tb.Fatal(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// startRelay starts Mailpit on network, as the relay of Pisati of image,
// with files made for the run: an authority and a certificate for the
// relay's name, and the password. Mailpit's API is not published, as on a
// network with no route out; startPublishedRelay publishes it.
func startRelay(ctx context.Context, tb testing.TB, e harness.Engine, image, network string) relay {
	tb.Helper()
	return launchRelay(ctx, tb, e, image, network, nil)
}

// startPublishedRelay is startRelay with Mailpit's API published on the
// host's loopback, at a port the engine picks, and waited for there.
func startPublishedRelay(ctx context.Context, tb testing.TB, e harness.Engine, image, network string) relay {
	tb.Helper()
	r := launchRelay(ctx, tb, e, image, network, []string{loopbackPort(mailpitAPIPort)})
	ins, err := r.c.Inspect(ctx)
	if err != nil {
		tb.Fatal(err)
	}
	addr, ok := ins.Ports[fmt.Sprintf("%d/tcp", mailpitAPIPort)]
	if !ok {
		tb.Fatalf("the engine reports no host port for Mailpit's API: %v", ins.Ports)
	}
	r.api = "http://" + addr
	err = harness.Poll(ctx, harness.ServeWithin, 200*time.Millisecond, func(ctx context.Context) error {
		_, err := r.get(ctx, "/livez")
		return harness.NotYet(err)
	})
	if err != nil {
		tb.Fatalf("Mailpit did not answer: %v", err)
	}
	return r
}

// launchRelay starts Mailpit on network, publishing the ports publish
// names.
func launchRelay(ctx context.Context, tb testing.TB, e harness.Engine, image, network string, publish []string) relay {
	tb.Helper()
	b := make([]byte, 5)
	if _, err := rand.Read(b); err != nil {
		tb.Fatal(err)
	}
	r := relay{name: fmt.Sprintf("relay-%x", b), password: newPassword(tb)}
	ca := relaytest.NewCA(tb, r.name)
	key, err := x509.MarshalPKCS8PrivateKey(ca.Cert.PrivateKey)
	if err != nil {
		tb.Fatal(err)
	}
	asPEM := func(kind string, der ...[]byte) []byte {
		var out []byte
		for _, d := range der {
			out = append(out, pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: d})...)
		}
		return out
	}
	// The authority's certificate is the second of the chain.
	r.pisati = seedVolume(ctx, tb, e, image, pisatiMailDir, []seedFile{
		{name: "ca.pem", data: asPEM("CERTIFICATE", ca.Cert.Certificate[1]), mode: 0o444, uid: containerUser},
		{name: "relay-password", data: []byte(r.password + "\n"), mode: 0o400, uid: containerUser},
	})
	files := seedVolume(ctx, tb, e, image, relayDir, []seedFile{
		{name: "cert.pem", data: asPEM("CERTIFICATE", ca.Cert.Certificate...), mode: 0o444},
		{name: "key.pem", data: asPEM("PRIVATE KEY", key), mode: 0o444},
		{name: "auth.txt", data: []byte(relayUser + ":" + r.password + "\n"), mode: 0o444},
	})
	spec := harness.RunSpec{
		Image: mailpitImage(tb), Name: r.name, Network: network, Confine: harness.Unconfined(),
		Mounts: []harness.Mount{files}, Extra: logDriver(e),
		Args: []string{
			"--smtp", fmt.Sprintf("0.0.0.0:%d", smtpPort),
			"--smtp-tls-cert", relayDir + "/cert.pem", "--smtp-tls-key", relayDir + "/key.pem",
			"--smtp-require-starttls", "--smtp-auth-file", relayDir + "/auth.txt", "--smtp-disable-rdns",
		},
	}
	spec.Publish = publish
	if r.c, err = e.Start(ctx, tb, &spec); err != nil {
		tb.Fatal(err)
	}
	return r
}

// loopbackPort returns the -p value that publishes port on the host's
// loopback at a port the engine picks.
func loopbackPort(port int) string { return fmt.Sprintf("127.0.0.1::%d", port) }

// envWithCA returns the settings that give Pisati the relay, and its
// authority as smtp.ca_file; env gives them without, so that Pisati checks
// the certificate against the system's roots alone.
func (r relay) envWithCA() map[string]string {
	env := r.env()
	env["PISATI_SMTP_CA_FILE"] = pisatiMailDir + "/ca.pem"
	return env
}

// env returns the settings that give Pisati the relay, with no authority.
func (r relay) env() map[string]string {
	return map[string]string{
		"PISATI_SMTP_HOST":          r.name,
		"PISATI_SMTP_PORT":          strconv.Itoa(smtpPort),
		"PISATI_SMTP_SECURITY":      "starttls",
		"PISATI_SMTP_USERNAME":      relayUser,
		"PISATI_SMTP_PASSWORD_FILE": pisatiMailDir + "/relay-password",
		"PISATI_SMTP_SENDER":        "site@example.org",
		"PISATI_SMTP_RATE":          "6000",
	}
}

// get returns the body of GET path of Mailpit's API.
func (r relay) get(ctx context.Context, path string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, r.api+path, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close() //nolint:errcheck // a body read to its end: closing it can change nothing read
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s answered %d", path, resp.StatusCode)
	}
	return body, nil
}

// mail is one message Mailpit holds, in full.
type mail struct {
	ID      string
	To      []string
	Subject string
	Text    string
	Headers http.Header
}

// messages returns the messages Mailpit holds, oldest first, as far as
// its list gives them: the IDs, addresses and subjects.
func (r relay) messages(ctx context.Context) ([]mail, error) {
	body, err := r.get(ctx, "/api/v1/messages?limit=500")
	if err != nil {
		return nil, err
	}
	var list struct {
		Messages []struct {
			ID      string `json:"ID"`
			Subject string `json:"Subject"`
			To      []struct {
				Address string `json:"Address"`
			} `json:"To"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("Mailpit's list is not JSON: %w", err)
	}
	var out []mail
	for _, m := range list.Messages {
		held := mail{ID: m.ID, Subject: m.Subject}
		for _, to := range m.To {
			held.To = append(held.To, strings.ToLower(to.Address))
		}
		out = append(out, held)
	}
	// Mailpit lists the newest first.
	slices.Reverse(out)
	return out, nil
}

// open returns m with its text and its headers.
func (r relay) open(ctx context.Context, m mail) (mail, error) {
	body, err := r.get(ctx, "/api/v1/message/"+m.ID)
	if err != nil {
		return m, err
	}
	var full struct {
		Text string `json:"Text"`
	}
	if err := json.Unmarshal(body, &full); err != nil {
		return m, fmt.Errorf("Mailpit's message is not JSON: %w", err)
	}
	m.Text = full.Text
	body, err = r.get(ctx, "/api/v1/message/"+m.ID+"/headers")
	if err != nil {
		return m, err
	}
	var headers map[string][]string
	if err := json.Unmarshal(body, &headers); err != nil {
		return m, fmt.Errorf("Mailpit's headers are not JSON: %w", err)
	}
	m.Headers = http.Header(headers)
	return m, nil
}

// arrives waits until a message to address whose subject holds subject is
// in Mailpit, and returns the newest in full.
func (r relay) arrives(ctx context.Context, address, subject string) (mail, error) {
	var found mail
	err := harness.Poll(ctx, mailWithin, 500*time.Millisecond, func(ctx context.Context) error {
		all, err := r.messages(ctx)
		if err != nil {
			return harness.NotYet(err)
		}
		for _, m := range slices.Backward(all) {
			if slices.Contains(m.To, address) && strings.Contains(m.Subject, subject) {
				found, err = r.open(ctx, m)
				return err
			}
		}
		return harness.NotYet(errors.New("no such message yet"))
	})
	if err != nil {
		return mail{}, fmt.Errorf("no message to %s about %q came within %s: %w", address, subject, mailWithin, err)
	}
	return found, nil
}
