// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

// Package interop is the lab Pisati meets other servers in: Pisati's image
// beside Mastodon or GoToSocial, each behind one TLS proxy, on a network
// with no route out, driven from the host through the proxy's port on
// 127.0.0.1. Up starts what a target needs and waits until it answers;
// Down removes it. Docker, with Compose, is the engine.
package interop

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	_ "embed" // the compose file and the proxy's configuration
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

//go:embed compose.yaml
var composeFile []byte

//go:embed Caddyfile
var caddyFile []byte

// The lab's time limits.
const (
	// HealthyWithin is how long every server of a lab may take to answer,
	// from the start of its containers; pulling their images comes
	// before, and is not counted.
	HealthyWithin = 3 * time.Minute
	// ArriveWithin is how long one thing may take to reach the other
	// server and show there: a follow, a post, an edit, a like.
	ArriveWithin = 60 * time.Second
)

// Target is the server Pisati is put beside.
type Target uint8

// The servers a lab can hold.
const (
	// Mastodon is Mastodon 5.0, its web and background processes, with
	// PostgreSQL and Redis.
	Mastodon Target = iota + 1
	// GoToSocial is GoToSocial 0.22.
	GoToSocial
)

// String returns the target's name, which is also its Compose profile.
func (t Target) String() string {
	switch t {
	case Mastodon:
		return "mastodon"
	case GoToSocial:
		return "gotosocial"
	}
	return "target(" + strconv.Itoa(int(t)) + ")"
}

// Host returns the name the target's server has in the lab.
func (t Target) Host() string {
	switch t {
	case Mastodon:
		return MastodonHost
	case GoToSocial:
		return GoToSocialHost
	}
	return ""
}

// services returns the Compose services that tell the target is up, and
// those that are waited for through the proxy's own answer instead.
func (t Target) services() (inCompose []string, overHTTP map[string]string) {
	switch t {
	case Mastodon:
		return []string{"pisati", "caddy", "postgres", "redis", "mastodon-web", "mastodon-sidekiq"},
			map[string]string{"capture": "https://" + CaptureHost + "/healthz"}
	case GoToSocial:
		return []string{"pisati", "caddy"}, map[string]string{
			"gotosocial": "https://" + GoToSocialHost + "/readyz", "capture": "https://" + CaptureHost + "/healthz",
		}
	}
	return nil, nil
}

// Options are what Up needs from its caller, who alone reads the clock and
// the environment.
type Options struct {
	// Image is the image of Pisati under test.
	Image string
	// Dir is an empty directory the run keeps its files in: the
	// authority, the certificates, the Compose file and capture's
	// program. It is not removed; the caller makes it and removes it.
	Dir string
	// Source is the directory of the lab's Go module, which holds
	// capture's source.
	Source string
	// Environ is the environment the docker command runs in, as
	// os.Environ gives it.
	Environ []string
	// Now reads the clock.
	Now func() time.Time
	// Logf reports progress. It may be nil.
	Logf func(format string, args ...any)
	// Measure has the lab read the memory of its containers from before
	// they start until Peaks or Down.
	Measure bool
}

// Lab is a running lab.
type Lab struct {
	target   Target
	project  string
	dir      string
	port     int
	env      []string
	now      func() time.Time
	logf     func(string, ...any)
	roots    *x509.CertPool
	started  time.Time
	healthy  map[string]time.Duration
	sampler  *Sampler
	memory   Memory
	peaksErr error
	stopOnce sync.Once
	accounts map[string]Account
	setup    string
}

// Up starts the lab for target, and returns it once every server it holds
// answers, or the first error. The caller removes it with Down, also after
// an error from Up that returns a lab.
func Up(ctx context.Context, target Target, opt *Options) (*Lab, error) {
	if opt.Image == "" || opt.Dir == "" || opt.Source == "" || opt.Now == nil {
		return nil, errors.New("interop.Up needs an image, a directory, the module's source and a clock")
	}
	if target.Host() == "" {
		return nil, fmt.Errorf("interop.Up was given %s, which is no target", target)
	}
	l, err := newLab(ctx, target, opt)
	if err != nil {
		return nil, err
	}
	if err := l.buildCapture(ctx, opt.Source); err != nil {
		return l, err
	}
	// What is pulled is not what is measured: the pull comes first, and a
	// failure of it is left to up, which names the image it cannot get.
	if _, err := l.compose(ctx, "pull", "--quiet", "--ignore-pull-failures"); err != nil {
		l.logf("pulling the images: %v", err)
	}
	if opt.Measure {
		l.sampler = l.StartSampling(ctx)
	}
	l.started = l.now()
	if err := l.composeUp(ctx); err != nil {
		return l, err
	}
	// Federation is switched on in the running site, which a first start
	// has made the database for.
	if _, err := l.Exec(ctx, "pisati", "/usr/local/bin/pisati", "settings", "set", "federation", "on"); err != nil {
		return l, err
	}
	if err := l.makeAccounts(ctx); err != nil {
		return l, err
	}
	return l, nil
}

// newLab writes the lab's certificates and files in opt.Dir, picks its
// port, and returns the Lab for target, which holds nothing running yet.
func newLab(ctx context.Context, target Target, opt *Options) (*Lab, error) {
	ca, err := newAuthority(opt.Now())
	if err != nil {
		return nil, err
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca.cert)
	if err := writeCerts(opt.Dir, ca, opt.Now()); err != nil {
		return nil, err
	}
	setup, err := writeFiles(opt.Dir)
	if err != nil {
		return nil, err
	}
	port, err := freePort(ctx)
	if err != nil {
		return nil, err
	}
	suffix := make([]byte, 4)
	if _, err := rand.Read(suffix); err != nil {
		return nil, fmt.Errorf("naming the lab: %w", err)
	}
	logf := opt.Logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	l := &Lab{
		target: target, project: "pisati-interop-" + hex.EncodeToString(suffix), dir: opt.Dir, port: port,
		now: opt.Now, logf: logf, setup: setup, roots: roots, healthy: map[string]time.Duration{}, accounts: map[string]Account{},
		env: append(slices.Clone(opt.Environ), "LAB_DIR="+opt.Dir, "LAB_PORT="+strconv.Itoa(port), "PISATI_IMAGE="+opt.Image),
	}
	return l, nil
}

// composeUp starts the lab's services and waits, until HealthyWithin, for
// every one to answer.
func (l *Lab) composeUp(ctx context.Context) error {
	// up returns only once every service that another waits for has
	// started: Mastodon's database setup, before its web and background
	// processes start. So it runs beside the polling, which notes each
	// service as it comes.
	upCtx, cancelUp := context.WithCancel(ctx)
	up := &upRun{done: make(chan struct{})}
	go func() {
		defer close(up.done)
		_, up.err = l.compose(upCtx, "up", "--detach", "--no-build")
	}()
	waitCtx, cancel := context.WithTimeout(ctx, HealthyWithin)
	err := l.waitHealthy(waitCtx, up)
	cancel()
	cancelUp()
	<-up.done
	if err == nil && up.err != nil && !errors.Is(up.err, context.Canceled) {
		err = up.err
	}
	return err
}

// Peaks stops reading the memory of the containers, and returns what was
// found, and the first reading that failed. The memory is empty when Up
// was not asked to measure.
func (l *Lab) Peaks() (Memory, error) {
	l.stopOnce.Do(func() {
		if l.sampler != nil {
			l.memory, l.peaksErr = l.sampler.Stop()
		}
	})
	return l.memory, l.peaksErr
}

// Down stops the lab and removes its containers, networks and volumes.
func (l *Lab) Down(ctx context.Context) error {
	if _, err := l.Peaks(); err != nil {
		l.logf("reading the containers' memory: %v", err)
	}
	_, err := l.compose(ctx, "down", "--volumes", "--remove-orphans", "--rmi", "local", "--timeout", "10")
	return err
}

// buildCapture builds capture's program from source, static, for the
// engine's own platform, and its image on scratch.
func (l *Lab) buildCapture(ctx context.Context, source string) error {
	arch, err := dockerOutput(ctx, l.env, "version", "--format", "{{.Server.Arch}}")
	if err != nil {
		return err
	}
	out := filepath.Join(l.dir, "capture")
	if err := os.MkdirAll(out, 0o755); err != nil { //nolint:gosec // G301: the engine reads it to build the image
		return fmt.Errorf("making capture's directory: %w", err)
	}
	cmd := exec.CommandContext(ctx, "go", "build", "-trimpath", "-o", filepath.Join(out, "capture"), "./capture") //nolint:gosec // G204: go, with arguments of the lab's own
	cmd.Dir = source
	cmd.Env = append(slices.Clone(l.env), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+strings.TrimSpace(arch))
	if msg, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("building capture: %w: %s", err, tail(string(msg), 2000))
	}
	_, err = l.compose(ctx, "build", "--quiet", "capture")
	return err
}

// Target returns the server Pisati is beside.
func (l *Lab) Target() Target { return l.target }

// TimeToHealthy returns how long after the start each service took to be
// healthy, and the longest of them.
func (l *Lab) TimeToHealthy() (each map[string]time.Duration, all time.Duration) {
	each = make(map[string]time.Duration, len(l.healthy))
	for name, d := range l.healthy {
		each[name] = d
		all = max(all, d)
	}
	return each, all
}

// Client returns a client that reaches the lab's server named host, such
// as pisati.interop.test, through the proxy's port on the host's loopback,
// and trusts the run's authority alone.
func (l *Lab) Client(host string) *http.Client {
	dialer := &net.Dialer{Timeout: 10 * time.Second}
	return &http.Client{
		Timeout: 60 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, network, net.JoinHostPort("127.0.0.1", strconv.Itoa(l.port)))
			},
			TLSClientConfig:       &tls.Config{RootCAs: l.roots, ServerName: host, MinVersion: tls.VersionTLS13},
			ResponseHeaderTimeout: 50 * time.Second,
			DisableKeepAlives:     true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// Exec runs args in the container of service, and returns what it printed
// to its standard output.
func (l *Lab) Exec(ctx context.Context, service string, args ...string) (string, error) {
	return l.compose(ctx, slices.Concat([]string{"exec", "-T", service}, args)...)
}

// compose runs docker compose with args, for this lab's project, and
// returns its standard output.
func (l *Lab) compose(ctx context.Context, args ...string) (string, error) {
	full := slices.Concat([]string{
		"compose", "--project-name", l.project, "--file", filepath.Join(l.dir, "compose.yaml"), "--profile", l.target.String(),
	}, args)
	cmd := exec.CommandContext(ctx, "docker", full...) //nolint:gosec // G204: docker, with arguments of the lab's own
	cmd.Env = l.env
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return stdout.String(), fmt.Errorf("docker compose %s: %w: %s", args[0], err, tail(stderr.String(), 2000))
	}
	return stdout.String(), nil
}

// tail returns the last n bytes of s.
func tail(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		return "..." + s[len(s)-n:]
	}
	return s
}

// psEntry is the part of one line of docker compose ps --format json that
// the lab reads.
type psEntry struct {
	Service  string `json:"Service"`
	State    string `json:"State"`
	Health   string `json:"Health"`
	ExitCode int    `json:"ExitCode"`
}

// upRun is a docker compose up that runs beside the polling: its error is
// read once done is closed.
type upRun struct {
	done chan struct{}
	err  error
}

// waitHealthy polls until every service of the target is healthy, noting
// when each first was.
func (l *Lab) waitHealthy(ctx context.Context, up *upRun) error {
	inCompose, overHTTP := l.target.services()
	want := len(inCompose) + len(overHTTP)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-up.done:
			if up.err != nil {
				return up.err
			}
		default:
		}
		out, err := l.compose(ctx, "ps", "--all", "--format", "json")
		if err != nil {
			return err
		}
		if err := l.notePs(ctx, out, inCompose); err != nil {
			return err
		}
		for service, url := range overHTTP {
			if l.answers(ctx, l.target.Host(), url) {
				l.note(service)
			}
		}
		if len(l.healthy) == want {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%d of %d services were healthy: %v: %w", len(l.healthy), want, l.unhealthy(), context.Cause(ctx))
		case <-tick.C:
		}
	}
}

// notePs notes each service of inCompose that out, the output of docker
// compose ps in JSON, shows healthy, and returns an error for output it
// cannot read, and for a service that stopped.
func (l *Lab) notePs(ctx context.Context, out string, inCompose []string) error {
	for line := range strings.Lines(out) {
		var e psEntry
		if err := json.Unmarshal([]byte(line), &e); err != nil {
			return fmt.Errorf("reading docker compose ps: %w", err)
		}
		switch {
		case e.State == "exited" && e.ExitCode != 0, e.State == "dead":
			return fmt.Errorf("%s stopped with exit status %d: %s", e.Service, e.ExitCode, l.logs(ctx, e.Service))
		case slices.Contains(inCompose, e.Service) && e.Health == "healthy":
			l.note(e.Service)
		}
	}
	return nil
}

// note records that service is healthy, if it was not noted before.
func (l *Lab) note(service string) {
	if _, ok := l.healthy[service]; !ok {
		l.healthy[service] = l.now().Sub(l.started)
		l.logf("%s is healthy after %s", service, l.healthy[service].Round(100*time.Millisecond))
	}
}

// unhealthy returns the services of the target not yet noted.
func (l *Lab) unhealthy() []string {
	inCompose, overHTTP := l.target.services()
	var names []string
	for _, s := range inCompose {
		if _, ok := l.healthy[s]; !ok {
			names = append(names, s)
		}
	}
	for s := range overHTTP {
		if _, ok := l.healthy[s]; !ok {
			names = append(names, s)
		}
	}
	slices.Sort(names)
	return names
}

// answers reports whether a GET of url, through the proxy, answers 200.
func (l *Lab) answers(ctx context.Context, host, url string) bool {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, http.NoBody)
	if err != nil {
		return false
	}
	resp, err := l.Client(host).Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close() //nolint:errcheck // a closed read of a status
	return resp.StatusCode == http.StatusOK
}

// logs returns the end of service's log.
func (l *Lab) logs(ctx context.Context, service string) string {
	return tail(l.Logs(ctx, service, 40), 3000)
}

// Logs returns the last lines of service's log, or why they could not be
// read.
func (l *Lab) Logs(ctx context.Context, service string, lines int) string {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	out, err := l.compose(ctx, "logs", "--no-color", "--tail", strconv.Itoa(lines), service)
	if err != nil {
		return err.Error()
	}
	return out
}

// The ports freePort draws from: below those Linux and macOS give to a
// listener on port 0 and to each outgoing connection, by default, so that
// no other process is given one between freePort and its use.
const firstPort, endPort = 20000, 32768

// freePort returns a port on 127.0.0.1, drawn at random, that nothing
// listens on.
func freePort(ctx context.Context) (int, error) {
	var lc net.ListenConfig
	for tries := 0; ; tries++ {
		nth, err := rand.Int(rand.Reader, big.NewInt(endPort-firstPort))
		if err != nil {
			return 0, fmt.Errorf("drawing a port: %w", err)
		}
		port := firstPort + int(nth.Int64())
		ln, err := lc.Listen(ctx, "tcp", fmt.Sprintf("127.0.0.1:%d", port))
		switch {
		case err == nil:
			if err := ln.Close(); err != nil {
				return 0, fmt.Errorf("giving port %d back: %w", port, err)
			}
			return port, nil
		case !errors.Is(err, syscall.EADDRINUSE) || tries == 100:
			return 0, fmt.Errorf("finding a free port: %w", err)
		}
	}
}

// SetupToken returns the token that sets Pisati's site up, as the setup
// page asks for it.
func (l *Lab) SetupToken() string { return l.setup }

// writeFiles writes the Compose file, the proxy's configuration, Mastodon's
// settings and Pisati's setup token under dir, and returns the token.
func writeFiles(dir string) (token string, err error) {
	env, err := mastodonEnv()
	if err != nil {
		return "", err
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("making the setup token: %w", err)
	}
	token = base64.StdEncoding.EncodeToString(raw)
	if err := os.MkdirAll(filepath.Join(dir, "pisati"), 0o755); err != nil { //nolint:gosec // G301: the container reads it as another user
		return "", fmt.Errorf("making the directory of the setup token: %w", err)
	}
	files := []struct {
		name string
		data []byte
		mode os.FileMode
	}{
		{"compose.yaml", composeFile, 0o644},
		{filepath.Join("caddy", "Caddyfile"), caddyFile, 0o644},
		{"mastodon.env", env, 0o600},
		// Pisati warns that others can read it: the container's user is
		// not the owner of a file the run made.
		{filepath.Join("pisati", "setup-token"), []byte(token + "\n"), 0o644},
	}
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(dir, f.name), f.data, f.mode); err != nil {
			return "", fmt.Errorf("writing %s: %w", f.name, err)
		}
	}
	return token, nil
}

// dockerOutput runs docker with args in env, and returns its standard
// output.
func dockerOutput(ctx context.Context, env []string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "docker", args...) //nolint:gosec // G204: docker, with arguments of the lab's own
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return stdout.String(), fmt.Errorf("docker %s: %w: %s", args[0], err, tail(stderr.String(), 2000))
	}
	return stdout.String(), nil
}
