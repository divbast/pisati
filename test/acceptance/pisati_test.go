// SPDX-License-Identifier: AGPL-3.0-only
// SPDX-FileCopyrightText: 2026 Aryan Ameri <github@aryan.ameri.coffee>

package acceptance_test

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/divbast/ci/harness"
)

// What Pisati needs to serve, and where it keeps what it writes.
const (
	// stateDir is the state directory: the database, its lock and the
	// main key Pisati generates. The image holds it empty, as Pisati's
	// user's alone, so that a volume mounted there starts out the same.
	stateDir = "/var/lib/pisati"
	// baseURLVar is the variable of server.base_url, which every command
	// but version needs, and which has no default.
	baseURLVar = "PISATI_SERVER_BASE_URL"
	// baseURL is the site's address in every container here, as the
	// contract's Env gives it.
	baseURL = "http://localhost:8080"
)

// pisatiEnv returns the environment every serving container here runs
// with: the base URL, and nothing else.
func pisatiEnv() map[string]string {
	return map[string]string{baseURLVar: baseURL}
}

// Where a container here finds the setup token it is given: a file in a
// directory of the test's own, mounted read-only, which setup.token_file
// names in its variable.
const (
	setupTokenVar = "PISATI_SETUP_TOKEN_FILE"
	setupTokenDir = "/run/pisati-setup"
	setupTokenAt  = setupTokenDir + "/setup-token"
)

// withSetupToken returns spec with a new setup token: 32 random bytes in
// standard base64 and a newline, as openssl rand -base64 32 writes them,
// in a file of a directory tb removes when it ends, mounted read-only at
// setupTokenDir, which setup.token_file names. With a setup token, the
// site serves its pages while it has no owner. The container's user does
// not own the file, so it reads it, and enters its directory, as others
// do: the file is 0444, and the directory 0755.
func withSetupToken(tb testing.TB, spec harness.RunSpec) harness.RunSpec {
	tb.Helper()
	token := make([]byte, 32)
	if _, err := rand.Read(token); err != nil {
		tb.Fatal(err)
	}
	dir := tb.TempDir()
	file := filepath.Join(dir, "setup-token")
	if err := os.WriteFile(file, []byte(base64.StdEncoding.EncodeToString(token)+"\n"), 0o400); err != nil {
		tb.Fatal(err)
	}
	//nolint:gosec // G302: the container's user is not the file's owner, so it reads the file as others do; the token is this test's alone
	if err := os.Chmod(file, 0o444); err != nil {
		tb.Fatal(err)
	}
	//nolint:gosec // G302: the container's user enters the directory as others do; it holds the one file above
	if err := os.Chmod(dir, 0o755); err != nil {
		tb.Fatal(err)
	}
	spec.Env = maps.Clone(spec.Env)
	spec.Env[setupTokenVar] = setupTokenAt
	spec.Mounts = append(slices.Clone(spec.Mounts), harness.Mount{Source: dir, Target: setupTokenDir, ReadOnly: true})
	return spec
}

// cliOwner makes the site's owner name in s's container, as the operator
// does, with pisati user create name --role owner, beside the serve that
// runs there, and returns the path of the one-time link it prints, which
// sets the owner up.
func cliOwner(ctx context.Context, tb testing.TB, s *harness.Serving, name string) (string, error) {
	tb.Helper()
	res, err := s.C.Exec(ctx, nil, binary, "user", "create", name, "--role", "owner")
	if err != nil {
		return "", err
	}
	line := strings.TrimSpace(string(res.Stdout))
	at := strings.LastIndex(line, "/link/")
	if res.Code != 0 || at < 0 {
		return "", fmt.Errorf("pisati user create %s --role owner exited %d, printing %q: %s", name, res.Code, line,
			bytes.TrimSpace(res.Stderr))
	}
	return line[at:], nil
}

// stateMount makes a volume, which tb removes when it ends, and returns
// its mount at stateDir.
func stateMount(tb testing.TB, e harness.Engine) harness.Mount {
	tb.Helper()
	vol, err := e.Volume(tb.Context(), tb, "")
	if err != nil {
		tb.Fatal(err)
	}
	return harness.Mount{Source: vol, Target: stateDir, Volume: true}
}

// serving returns the spec of a container that serves image under the
// contract, with the base URL and state, a volume at stateDir.
func serving(image string, state harness.Mount) harness.RunSpec {
	return harness.RunSpec{
		Image:   image,
		Confine: harness.Contract(tmpfsSize),
		Env:     pisatiEnv(),
		Mounts:  []harness.Mount{state},
	}
}

// refuseWithin bounds a run that should refuse to start, so that a serve
// which starts instead fails the test rather than running until go test's
// own timeout.
const refuseWithin = harness.ServeWithin

// runToExit runs spec in the foreground, as harness.Engine.Run does, and
// returns its stdout, stderr and exit status, or an error when it could
// not be run or did not exit within refuseWithin.
func runToExit(ctx context.Context, tb testing.TB, e harness.Engine, spec *harness.RunSpec) (harness.Result, error) {
	tb.Helper()
	ctx, cancel := context.WithTimeout(ctx, refuseWithin)
	defer cancel()
	res, err := e.Run(ctx, tb, spec)
	if err != nil && ctx.Err() != nil {
		return res, fmt.Errorf("the container did not exit within %s: %w", refuseWithin, err)
	}
	return res, err
}

// stop stops c as a user does, with `<engine> stop`, and returns what the
// engine printed and how long it took.
func stop(ctx context.Context, e harness.Engine, c *harness.Container) (out []byte, took time.Duration, err error) {
	start := time.Now()
	out, err = exec.CommandContext(ctx, e.Name(), "stop", c.ID).CombinedOutput() //nolint:gosec // G204: the engine and the container are the harness's own
	return out, time.Since(start), err
}

// copied is one entry of what `<engine> cp` copies out of a container:
// its mode, and a regular file's content.
type copied struct {
	mode fs.FileMode
	data []byte
}

// What one copyOut may take: its bytes, and its time.
const (
	maxCopied  = 64 << 20
	copyWithin = time.Minute
)

// copyOut copies src, a path in c, out of c with `<engine> cp`, which
// reads a volume mounted in c too, and returns every entry it copied,
// keyed by its path below src: "." for src itself. A file's mode is the
// one it has in c. c may be running or stopped. The copy, and the engine
// command it runs, end within copyWithin.
func copyOut(ctx context.Context, e harness.Engine, c *harness.Container, src string) (map[string]copied, error) {
	ctx, cancel := context.WithTimeout(ctx, copyWithin)
	defer cancel()
	cmd := exec.CommandContext(ctx, e.Name(), "cp", c.ID+":"+src, "-") //nolint:gosec // G204: the engine and the container are the harness's own, and src a constant here
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	entries, readErr := readTar(io.LimitReader(stdout, maxCopied+1), path.Base(src))
	// Every read from the pipe must end before Wait. What the tar reader
	// left, the padding after the archive's end or the rest of a stream it
	// refused, is read to its end and dropped.
	_, drainErr := io.Copy(io.Discard, stdout)
	if err := cmd.Wait(); err != nil {
		drainErr = errors.Join(drainErr, fmt.Errorf("%s cp %s:%s: %w: %s", e.Name(), c, src, err, strings.TrimSpace(stderr.String())))
	}
	if err := errors.Join(readErr, drainErr); err != nil {
		return nil, err
	}
	return entries, nil
}

// readTar reads the tar stream r, as `<engine> cp` writes it, and keys
// each entry by its path below src, whose own name is base. Docker writes
// the entries under base, as "pisati/keys/main.key". Podman does too for a
// running container, but writes a stopped container's volume from src
// itself, as "/" and "/keys/main.key".
func readTar(r io.Reader, base string) (map[string]copied, error) {
	entries := make(map[string]copied)
	tr := tar.NewReader(r)
	total := 0
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return entries, nil
		}
		if err != nil {
			return nil, fmt.Errorf("reading what cp copied: %w", err)
		}
		rel, err := below(hdr.Name, base)
		if err != nil {
			return nil, err
		}
		var data []byte
		if hdr.Typeflag == tar.TypeReg {
			data, err = io.ReadAll(tr)
			if err != nil {
				return nil, fmt.Errorf("reading %s from what cp copied: %w", rel, err)
			}
		}
		total += len(data)
		if total > maxCopied {
			return nil, fmt.Errorf("cp copied more than %d bytes", maxCopied)
		}
		entries[rel] = copied{mode: hdr.FileInfo().Mode(), data: data}
	}
}

// below returns where name, an entry of what cp copied of src, whose own
// name is base, is below src: "." for src itself. A name that starts with
// "/" is from src itself; any other must be base or under it.
func below(name, base string) (string, error) {
	name = strings.TrimPrefix(name, "./")
	var rel string
	if strings.HasPrefix(name, "/") {
		rel = strings.TrimPrefix(path.Clean(name), "/")
	} else {
		under, ok := strings.CutPrefix(path.Clean(name), base)
		if !ok || (under != "" && !strings.HasPrefix(under, "/")) {
			return "", fmt.Errorf("cp copied %q, which is not under %q", name, base)
		}
		rel = strings.TrimPrefix(under, "/")
	}
	if rel == "" {
		return ".", nil
	}
	return rel, nil
}
